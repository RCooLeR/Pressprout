package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
)

// MediaTextsReadRelease carries version visibility separately from article
// identity: library text belongs to a file version, not to an article.
type MediaTextsReadRelease struct {
	OperationRelease
	version uuid.UUID
}

func CanReadMediaTexts(grant UserGrant) bool {
	acc := grant.Access()
	return acc.AnyPlace(CapMedia) || acc.Anywhere(CapReadDraft)
}

func (s *Store) lockMediaTextsVisibility(ctx context.Context, tx *sql.Tx, site, version uuid.UUID, grant Access) error {
	lock := " FOR SHARE"
	if s.engine != PostgreSQL {
		lock = " LOCK IN SHARE MODE"
	}
	var editorial, allGardens bool
	var gardenID uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind("SELECT editorial,garden_id,all_gardens FROM private_file_versions WHERE site_id=? AND version_id=?"+lock), s.id(site), s.id(version)).Scan(&editorial, &gardenID, &allGardens)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !editorial && !grant.Place(CapMedia, PlaceIn(gardenID)) && !(allGardens && grant.AnyPlace(CapMedia)) {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReadOperationMediaTexts(ctx context.Context, a OperationAuthority, version uuid.UUID, locale string) (MediaTexts, MediaTextsReadRelease, error) {
	if version == uuid.Nil {
		return MediaTexts{}, MediaTextsReadRelease{}, ErrInvalid
	}
	var result MediaTexts
	var release MediaTextsReadRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, "getMediaTexts")
		if err != nil {
			return err
		}
		release = MediaTextsReadRelease{OperationRelease: OperationRelease{store: s, authority: a, operation: "getMediaTexts", access: grant, key: key, oauth: oauth, correlation: uuid.New()}, version: version}
		if err = s.lockMediaTextsVisibility(ctx, tx, a.SiteID, version, grant); err != nil {
			return err
		}
		result, err = s.getMediaTexts(ctx, tx, a.SiteID, version, locale)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		if release.store == s {
			if fence := s.fenceMediaTextsRead(ctx, release, false); fence != nil {
				return MediaTexts{}, MediaTextsReadRelease{}, fence
			}
		}
		return MediaTexts{}, MediaTextsReadRelease{}, err
	}
	return result, release, nil
}

func (s *Store) FenceMediaTextsRead(ctx context.Context, release MediaTextsReadRelease) error {
	return s.fenceMediaTextsRead(ctx, release, true)
}

func (s *Store) fenceMediaTextsRead(ctx context.Context, release MediaTextsReadRelease, audit bool) error {
	if release.store != s || release.version == uuid.Nil {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, release.authority, "getMediaTexts")
		if err != nil {
			return err
		}
		if !grant.Equal(release.access) || key != release.key || oauth != release.oauth {
			return ErrEditorialCredentials
		}
		if err = s.lockMediaTextsVisibility(ctx, tx, release.authority.SiteID, release.version, grant); err != nil {
			return err
		}
		if audit {
			if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "release_authorized", "authorized"); err != nil {
				return err
			}
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
