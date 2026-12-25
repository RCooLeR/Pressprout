package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
)

type seoTypeState struct {
	ID      uuid.UUID
	Version sql.NullInt64
	Key     string
}
type seoItemState struct {
	ID, TypeID        uuid.UUID
	Locale            string
	Version, Revision int64
}
type SEOReadAccess struct {
	Scope   EditorialScope
	ActorID uuid.UUID
	Empty   bool
	Release OperationRelease
}

func (s *Store) lockSEORead(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, target uuid.UUID) (SEOReadAccess, time.Time, error) {
	if op != "listEditorialSEODrafts" && op != "getSEOOverview" && op != "getArticleSEOFocus" {
		return SEOReadAccess{}, time.Time{}, ErrEditorialCredentials
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return SEOReadAccess{}, time.Time{}, err
	}
	if !allowsOperationAccess(grant, op) {
		return SEOReadAccess{}, time.Time{}, ErrForbidden
	}
	acc := grant
	need := CapSEO
	if op == "getArticleSEOFocus" {
		need = CapReadDraft
	}
	reach := acc.Reach(need)
	if key.id != uuid.Nil {
		reach = reach.Narrow(key.policy.locale)
	}
	result := SEOReadAccess{Scope: EditorialScope{SiteID: a.SiteID, Reach: reach}, ActorID: a.ActorID, Empty: reach.Empty()}
	if a.Kind == EditorialOAuth {
		result.ActorID = oauth.grant.actor
	}
	result.Release = OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New()}
	if op == "getArticleSEOFocus" {
		if target == uuid.Nil {
			return SEOReadAccess{}, time.Time{}, ErrNotFound
		}
		initial, e := s.contentStatus(ctx, tx, a.SiteID, target)
		if e != nil {
			return SEOReadAccess{}, time.Time{}, e
		}
		if initial.Trashed || initial.DraftRevision == 0 || initial.TypeID == SectionTypeID(a.SiteID) || !grant.Item(CapReadDraft, initial.Target()) || key.id != uuid.Nil && !key.policy.covers(initial) {
			return SEOReadAccess{}, time.Time{}, ErrNotFound
		}
		if err = s.lockActiveDraftType(ctx, tx, a.SiteID, initial.TypeID); err != nil {
			return SEOReadAccess{}, time.Time{}, err
		}
		if err = s.lockEditorialItem(ctx, tx, a.SiteID, target); err != nil {
			return SEOReadAccess{}, time.Time{}, err
		}
		current, e := s.contentStatus(ctx, tx, a.SiteID, target)
		if e != nil {
			return SEOReadAccess{}, time.Time{}, e
		}
		if current.TypeID != initial.TypeID || current.Locale != initial.Locale || current.GardenID != initial.GardenID || current.OwnerID != initial.OwnerID || current.Trashed || current.DraftRevision == 0 || current.TypeID == SectionTypeID(a.SiteID) || !grant.Item(CapReadDraft, current.Target()) || key.id != uuid.Nil && !key.policy.covers(current) {
			return SEOReadAccess{}, time.Time{}, ErrNotFound
		}
		result.Release.content, result.Release.typ, result.Release.locale = target, current.TypeID, current.Locale
		result.Scope.ContentID = target
	}
	// Retain active schema versions, including the empty set, for final release.
	query := "SELECT type_id,active_schema_version,api_key FROM content_types WHERE site_id=? AND provisioning_state='active'"
	args := []any{s.id(a.SiteID)}
	if result.Release.typ != uuid.Nil {
		query += " AND type_id=?"
		args = append(args, s.id(result.Release.typ))
	}
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	rows, e := tx.QueryContext(ctx, s.bind(query+" ORDER BY type_id"+lock), args...)
	if e != nil {
		return SEOReadAccess{}, time.Time{}, e
	}
	defer rows.Close()
	for rows.Next() {
		var state seoTypeState
		if e = rows.Scan(&state.ID, &state.Version, &state.Key); e != nil {
			return SEOReadAccess{}, time.Time{}, e
		}
		result.Release.seoTypes = append(result.Release.seoTypes, state)
	}
	if e = rows.Err(); e != nil {
		return SEOReadAccess{}, time.Time{}, e
	}
	return result, expiry, nil
}
func (s *Store) PrepareSEORead(ctx context.Context, a OperationAuthority, op string, target uuid.UUID) (SEOReadAccess, error) {
	var result SEOReadAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockSEORead(ctx, tx, a, op, target)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		// A missing target, schema failure or query error is private too.
		// Recheck issuing authority after the failed data transaction.
		if fence := s.runWrite(ctx, func(tx *sql.Tx) error {
			grant, expiry, _, _, e := s.lockOperationCredential(ctx, tx, a, op)
			if e != nil {
				return e
			}
			if !allowsOperationAccess(grant, op) {
				return ErrForbidden
			}
			if !s.now().Before(expiry) {
				return ErrEditorialCredentials
			}
			return nil
		}); fence != nil {
			return SEOReadAccess{}, fence
		}
		return SEOReadAccess{}, err
	}
	return result, nil
}
func (s *Store) fenceSEORead(ctx context.Context, tx *sql.Tx, release OperationRelease) (OperationRelease, time.Time, error) {
	current, expiry, err := s.lockSEORead(ctx, tx, release.authority, release.operation, release.content)
	if err != nil {
		return OperationRelease{}, time.Time{}, err
	}
	if current.Release.typ != release.typ || current.Release.locale != release.locale || !slices.Equal(current.Release.seoTypes, release.seoTypes) {
		return OperationRelease{}, time.Time{}, ErrEditorialCredentials
	}
	for _, item := range release.seoItems {
		if err = s.lockEditorialItem(ctx, tx, release.authority.SiteID, item.ID); err != nil {
			return OperationRelease{}, time.Time{}, err
		}
		status, e := s.contentStatus(ctx, tx, release.authority.SiteID, item.ID)
		if e != nil {
			return OperationRelease{}, time.Time{}, e
		}
		if status.Trashed || status.TypeID != item.TypeID || status.Locale != item.Locale || status.Version != item.Version || status.DraftRevision != item.Revision {
			return OperationRelease{}, time.Time{}, ErrEditorialCredentials
		}
	}
	return current.Release, expiry, nil
}

// ReadSEOFocus uses the same native private metadata reader and actual actor.
func (s *Store) ReadSEOFocus(ctx context.Context, a SEOReadAccess) (SEOFocus, error) {
	result, err := s.ArticleSEOFocus(ctx, a.Scope.SiteID, a.Scope.ContentID, a.ActorID)
	if errors.Is(err, ErrForbidden) {
		return SEOFocus{}, ErrNotFound
	}
	return result, err
}

// SealSEOReadItems retains exactly the draft versions projected by the page.
func (s *Store) SealSEOReadItems(ctx context.Context, release OperationRelease, items []EditorialSEODraft) (OperationRelease, error) {
	if release.store != s || release.operation != "listEditorialSEODrafts" {
		return OperationRelease{}, ErrEditorialCredentials
	}
	for _, item := range items {
		typ := item.typeID
		found := false
		for _, state := range release.seoTypes {
			if state.ID == typ && state.Key == item.TypeKey {
				found = true
				break
			}
		}
		if !found {
			return OperationRelease{}, ErrEditorialCredentials
		}
		if typ == uuid.Nil {
			return OperationRelease{}, ErrEditorialCredentials
		}
		release.seoItems = append(release.seoItems, seoItemState{item.ContentID, typ, item.Locale, item.Version, item.DraftRevision})
	}
	if err := s.FenceOperationRelease(ctx, release); err != nil {
		return OperationRelease{}, err
	}
	return release, nil
}
