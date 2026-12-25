package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

type SEOWriteInput struct {
	Patch          content.EditorialSEOPatch
	Focus          SEOFocusGroups
	ReplaceRelated bool
	Settings       content.SiteSEO
}
type SEOWriteResult struct {
	Data              any
	Version           int64
	Conflict, Changed bool
	Release           OperationRelease
}

func (s *Store) lockSEOWrite(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, target uuid.UUID, write bool) (OperationRelease, time.Time, error) {
	if op == "setSiteSEOSettings" {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, op)
		return OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New()}, expiry, err
	}
	if op != "saveEditorialSEO" && op != "setArticleSEOFocus" {
		return OperationRelease{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	if !allowsOperationAccess(grant, op) {
		return OperationRelease{}, expiry, ErrForbidden
	}
	if target == uuid.Nil {
		return OperationRelease{}, expiry, ErrNotFound
	}
	initial, err := s.contentStatus(ctx, tx, a.SiteID, target)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	if initial.Trashed || initial.TypeID == SectionTypeID(a.SiteID) || initial.DraftRevision == 0 || !grant.Item(CapReadDraft, initial.Target()) || key.id != uuid.Nil && !key.policy.covers(initial) {
		return OperationRelease{}, expiry, ErrNotFound
	}
	if !grant.Item(CapSEO, initial.Target()) {
		return OperationRelease{}, expiry, ErrForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, initial.TypeID); err != nil {
		return OperationRelease{}, expiry, err
	}
	if write {
		// The reference rebuild cursor precedes item locks while cloning claims.
		if op == "saveEditorialSEO" {
			if err = s.lockSEOReferenceRebuild(ctx, tx, a.SiteID); err != nil {
				return OperationRelease{}, expiry, err
			}
		}
		var found uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE FOR UPDATE"), s.id(a.SiteID), s.id(target)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
	} else {
		err = s.lockEditorialItem(ctx, tx, a.SiteID, target)
	}
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, target)
	if err != nil {
		return OperationRelease{}, expiry, err
	}
	if current.Trashed || current.TypeID != initial.TypeID || current.Locale != initial.Locale || current.GardenID != initial.GardenID || current.OwnerID != initial.OwnerID {
		return OperationRelease{}, expiry, ErrNotFound
	}
	var schema int64
	if err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(current.TypeID)).Scan(&schema); err != nil {
		return OperationRelease{}, expiry, err
	}
	return OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: target, typ: current.TypeID, locale: current.Locale, seoWriteSchema: schema}, expiry, nil
}

// FenceSEOWriteAuthority protects errors produced before a target proof exists.
func (s *Store) FenceSEOWriteAuthority(ctx context.Context, a OperationAuthority, op string) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, _, _, err := s.lockOperationCredential(ctx, tx, a, op)
		if err != nil {
			return err
		}
		if !allowsOperationAccess(grant, op) {
			return ErrForbidden
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
func (s *Store) PrepareSEOWrite(ctx context.Context, a OperationAuthority, op string, target uuid.UUID) (OperationRelease, error) {
	var result OperationRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockSEOWrite(ctx, tx, a, op, target, false)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if fence := s.FenceSEOWriteAuthority(ctx, a, op); fence != nil {
			return OperationRelease{}, fence
		}
		return OperationRelease{}, err
	}
	return result, nil
}

// WriteSEOOperation holds issuing authority through the native mutation,
// audit/queue/cache work and expiry check. Uncertain COMMIT is never replayed.
func (s *Store) WriteSEOOperation(ctx context.Context, a OperationAuthority, op string, target uuid.UUID, expected int64, input SEOWriteInput) (SEOWriteResult, error) {
	if expected < 0 || expected == math.MaxInt64 || op == "saveEditorialSEO" && expected < 1 {
		return SEOWriteResult{}, ErrInvalid
	}
	var result SEOWriteResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = SEOWriteResult{}
		release, expiry, err := s.lockSEOWrite(ctx, tx, a, op, target, true)
		if err != nil {
			return err
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = release.oauth.grant.actor
		}
		result.Release = release
		switch op {
		case "saveEditorialSEO":
			saved, e := s.saveEditorialSEO(ctx, tx, a.SiteID, actor, target, expected, input.Patch)
			if errors.Is(e, ErrConflict) {
				result.Conflict = true
				e = nil
			}
			if e != nil {
				return e
			}
			result.Data = saved
			result.Version = saved.Version
		case "setArticleSEOFocus":
			saved, e := s.articleSEOFocusTx(ctx, tx, a.SiteID, target, actor, &expected, input.Focus, input.ReplaceRelated)
			if errors.Is(e, ErrConflict) {
				result.Conflict = true
				e = nil
			}
			if e != nil {
				return e
			}
			result.Data = saved
			result.Version = saved.Version
		case "setSiteSEOSettings":
			saved, e := s.setSiteSEOSettingsTx(ctx, tx, a.SiteID, expected, input.Settings)
			if errors.Is(e, ErrConflict) {
				result.Conflict = true
				saved, e = scanSiteSEO(tx.QueryRowContext(ctx, s.bind("SELECT version,definition FROM site_seo_settings WHERE site_id=? FOR UPDATE"), s.id(a.SiteID)))
			}
			if e != nil {
				return e
			}
			result.Version = saved.Version
			if result.Conflict {
				result.Data = SiteSEOSettings{Version: saved.Version}
			} else {
				result.Data = saved
			}
		default:
			return ErrEditorialCredentials
		}
		result.Changed = !result.Conflict && result.Version != expected
		if result.Changed {
			result.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_committed", "committed"); err != nil {
				return err
			}
		}
		if err = s.provisionPoint("seo-write-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return SEOWriteResult{}, err
	}
	return result, nil
}
