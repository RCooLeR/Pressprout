package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
)

// History results retain the native response data and an opaque release fence.
// A missing revision is represented explicitly so its absence is fenced too.
type EditorialHistoryResult struct {
	Items   []RevisionSummary
	Next    int64
	Release EditorialRelease
}
type EditorialRevisionResult struct {
	Snapshot      Snapshot
	Found         bool
	PurgedSection bool
	Release       EditorialRelease
}
type editorialHistoryScope struct {
	authority EditorialAuthority
	grant     UserGrant
	key       personalKeyProof
	oauth     remoteMCPEditorialProof
	expiry    time.Time
	status    ContentStatus
	schema    int64
}

func (s *Store) lockEditorialHistory(ctx context.Context, tx *sql.Tx, a EditorialAuthority, id uuid.UUID) (editorialHistoryScope, error) {
	if !a.valid() || a.Kind != EditorialSession && a.Operation != PersonalKeyHistory {
		return editorialHistoryScope{}, ErrEditorialCredentials
	}
	if id == uuid.Nil {
		return editorialHistoryScope{}, ErrNotFound
	}
	grant, expiry, key, oauth, err := s.lockEditorialAuthority(ctx, tx, a)
	if err != nil {
		return editorialHistoryScope{}, err
	}
	initial, schema, err := s.editorialTarget(ctx, tx, a, id, grant, key, oauth, false)
	if err != nil {
		return editorialHistoryScope{}, err
	}
	if err := s.lockEditorialItem(ctx, tx, a.SiteID, id); err != nil {
		return editorialHistoryScope{}, err
	}
	current, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return editorialHistoryScope{}, err
	}
	if current.Trashed || current.TypeID != initial.TypeID || current.Locale != initial.Locale {
		return editorialHistoryScope{}, ErrNotFound
	}
	if oauth.grant.id != uuid.Nil && !oauth.grant.matchesDraft(current) {
		return editorialHistoryScope{}, ErrEditorialCredentials
	}
	return editorialHistoryScope{authority: a, grant: grant, key: key, oauth: oauth, expiry: expiry, status: current, schema: schema}, nil
}
func (s *Store) historyRelease(ctx context.Context, tx *sql.Tx, scope editorialHistoryScope, snapshot Snapshot) (EditorialDraftResult, error) {
	return s.editorialResult(ctx, tx, scope.authority, scope.grant, scope.key, scope.oauth, scope.expiry, scope.status, scope.schema, snapshot, true)
}

// ReadEditorialRevisions authorizes the exact article before selecting history.
// The immutable page is prepared under shared authority, schema and item locks.
func (s *Store) ReadEditorialRevisions(ctx context.Context, a EditorialAuthority, id uuid.UUID, before int64, limit int) (EditorialHistoryResult, error) {
	if !a.valid() || a.Kind != EditorialSession && a.Operation != PersonalKeyHistory {
		return EditorialHistoryResult{}, ErrEditorialCredentials
	}
	if before < 0 || limit < 1 || limit > 100 {
		return EditorialHistoryResult{}, ErrInvalid
	}
	var result EditorialHistoryResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		scope, err := s.lockEditorialHistory(ctx, tx, a, id)
		if err != nil {
			return err
		}
		items, err := s.editorialRevisions(ctx, tx, EditorialScope{SiteID: a.SiteID, Reach: EverythingReach()}, id, before, limit+1)
		if err != nil {
			return err
		}
		next := int64(0)
		if len(items) > limit {
			items = items[:limit]
			next = items[limit-1].Revision
		}
		prepared, err := s.historyRelease(ctx, tx, scope, Snapshot{})
		if err != nil {
			return err
		}
		result = EditorialHistoryResult{Items: items, Next: next, Release: prepared.Release}
		return nil
	})
	if err != nil {
		return EditorialHistoryResult{}, err
	}
	return result, nil
}

// ReadEditorialRevision decodes the retained schema, then applies TODAY's live
// private field-role policy, matching native historical Desk behavior. It adds
// no private media delivery or referenced-article read capability.
func (s *Store) ReadEditorialRevision(ctx context.Context, a EditorialAuthority, id uuid.UUID, revision int64) (EditorialRevisionResult, error) {
	if !a.valid() || a.Kind != EditorialSession && a.Operation != PersonalKeyHistory {
		return EditorialRevisionResult{}, ErrEditorialCredentials
	}
	if revision < 1 {
		return EditorialRevisionResult{}, ErrInvalid
	}
	var result EditorialRevisionResult
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		scope, err := s.lockEditorialHistory(ctx, tx, a, id)
		if err != nil {
			return err
		}
		snapshot, err := s.readRevision(ctx, tx, id, scope.status.TypeID, revision)
		found := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		prepared, err := s.historyRelease(ctx, tx, scope, snapshot)
		if err != nil {
			return err
		}
		var purged bool
		if found {
			_, purged, err = s.historicalSectionImages(ctx, tx, a.SiteID, id, scope.status.Locale, snapshot.Body)
			if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, content.ErrInvalidSection) {
				return err
			}
		}
		result = EditorialRevisionResult{PurgedSection: purged, Snapshot: prepared.Snapshot, Found: found, Release: prepared.Release}
		return nil
	})
	if err != nil {
		return EditorialRevisionResult{}, err
	}
	return result, nil
}
