package storage

import (
	"bytes"
	"context"
	"database/sql"
	"slices"

	"github.com/google/uuid"
)

type MediaSelectionsRelease struct {
	OperationRelease
	versions []uuid.UUID
}
type MediaSelectionsResult struct {
	Items   []EditorialMediaVersion
	Next    uuid.UUID
	Release MediaSelectionsRelease
}

// ReadOperationMediaSelections takes a bounded picker snapshot under the same
// actor and sharing rules as Desk. The release rechecks each returned version.
func (s *Store) ReadOperationMediaSelections(ctx context.Context, a OperationAuthority, operation string, before uuid.UUID, limit int, prefix, kind string, ids []uuid.UUID) (MediaSelectionsResult, error) {
	return s.ReadOperationMediaSelectionsInGarden(ctx, a, operation, uuid.Nil, before, limit, prefix, kind, ids)
}

// ReadOperationMediaSelectionsInGarden scopes media picker listings to gardenID
// (files owned by gardenID or shared across all gardens) when gardenID != uuid.Nil.
func (s *Store) ReadOperationMediaSelectionsInGarden(ctx context.Context, a OperationAuthority, operation string, gardenID, before uuid.UUID, limit int, prefix, kind string, ids []uuid.UUID) (MediaSelectionsResult, error) {
	return s.ReadOperationMediaSelectionsWithSearch(ctx, a, operation, gardenID, before, limit, prefix, "", kind, ids)
}

// ReadOperationMediaSelectionsWithSearch adds case-insensitive substring search
// across file name, alt text, caption, and description to media picker queries.
func (s *Store) ReadOperationMediaSelectionsWithSearch(ctx context.Context, a OperationAuthority, operation string, gardenID, before uuid.UUID, limit int, prefix, search, kind string, ids []uuid.UUID) (MediaSelectionsResult, error) {
	if operation != "listMediaSelections" && operation != "mediaSelectionSummaries" {
		return MediaSelectionsResult{}, ErrInvalid
	}
	if operation == "listMediaSelections" && (limit < 1 || limit > 100) {
		return MediaSelectionsResult{}, ErrInvalid
	}
	var result MediaSelectionsResult
	var release MediaSelectionsRelease
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, a, operation)
		if err != nil {
			return err
		}
		release = MediaSelectionsRelease{OperationRelease: OperationRelease{store: s, authority: a, operation: operation, access: grant, key: key, oauth: oauth, correlation: uuid.New()}}
		var allPrivate bool
		var privateGardens []uuid.UUID
		if gardenID != uuid.Nil {
			allPrivate = grant.MediaIn(PlaceIn(gardenID))
		} else {
			allPrivate, privateGardens = grant.MediaGardens()
		}
		var items []EditorialMediaVersion
		if operation == "listMediaSelections" {
			items, err = s.editorialMediaVersionsForAccess(ctx, tx, a.SiteID, gardenID, before, limit+1, prefix, search, kind, allPrivate, privateGardens)
		} else {
			items, err = s.editorialMediaSummariesForAccess(ctx, tx, a.SiteID, ids, allPrivate, privateGardens)
		}
		if err != nil {
			return err
		}
		result = MediaSelectionsResult{Items: items}
		if operation == "listMediaSelections" && len(items) > limit {
			result.Items = items[:limit]
			result.Next = result.Items[limit-1].VersionID
		}
		release.versions = make([]uuid.UUID, 0, len(result.Items))
		for _, item := range result.Items {
			release.versions = append(release.versions, item.VersionID)
		}
		slices.SortFunc(release.versions, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, id := range release.versions {
			if err = s.lockMediaTextsVisibility(ctx, tx, a.SiteID, id, grant); err != nil {
				return err
			}
		}
		if err = s.siteOperationEvent(ctx, tx, release.OperationRelease, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result.Release = release
		return nil
	})
	if err != nil {
		if release.store == s {
			if fence := s.fenceMediaSelections(ctx, release, false); fence != nil {
				return MediaSelectionsResult{}, fence
			}
		}
		return MediaSelectionsResult{}, err
	}
	return result, nil
}
func (s *Store) FenceMediaSelections(ctx context.Context, release MediaSelectionsRelease) error {
	return s.fenceMediaSelections(ctx, release, true)
}
func (s *Store) fenceMediaSelections(ctx context.Context, release MediaSelectionsRelease, audit bool) error {
	if release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		grant, expiry, key, oauth, err := s.lockSiteOperation(ctx, tx, release.authority, release.operation)
		if err != nil {
			return err
		}
		if !grant.Equal(release.access) || key != release.key || oauth != release.oauth {
			return ErrEditorialCredentials
		}
		if audit {
			for _, id := range release.versions {
				if err = s.lockMediaTextsVisibility(ctx, tx, release.authority.SiteID, id, grant); err != nil {
					return err
				}
			}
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
