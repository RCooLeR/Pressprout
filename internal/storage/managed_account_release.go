package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/google/uuid"
)

// FenceManagedAccountRelease serializes with account erasure before checking
// the issuing authority and each returned, site-owned account. The access
// generation precedes user locks, matching EraseSiteAccount.
func (s *Store) FenceManagedAccountRelease(ctx context.Context, release OperationRelease, ids []uuid.UUID) error {
	maxTargets := 100
	if release.operation == "listAccountActivity" {
		maxTargets = 200
	}
	if release.store != s || len(ids) > maxTargets || release.operation != "listManagedUsers" && release.operation != "getManagedUser" && release.operation != "listAccountActivity" && release.operation != "listManagedUserGrantHistory" {
		return ErrEditorialCredentials
	}
	targets := slices.Clone(ids)
	slices.SortFunc(targets, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	for i, id := range targets {
		if id == uuid.Nil || i > 0 && id == targets[i-1] {
			return ErrInvalid
		}
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockManagedAccessGeneration(ctx, tx, release.authority.SiteID); err != nil {
			return err
		}
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, release.authority, release.operation)
		if err != nil {
			return err
		}
		if !grant.Access().Equal(release.access) || key != release.key || oauth != release.oauth {
			return ErrEditorialCredentials
		}
		lock := " FOR SHARE"
		if s.engine != PostgreSQL {
			lock = " LOCK IN SHARE MODE"
		}
		for _, id := range targets {
			var present int
			err = tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM site_users WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL"+lock), s.id(release.authority.SiteID), s.id(id)).Scan(&present)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
		}
		if err = s.siteOperationEvent(ctx, tx, release, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
