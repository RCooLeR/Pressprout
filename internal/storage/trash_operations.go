package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

type LifecycleAccess struct {
	Release OperationRelease
	Status  ContentStatus
	Schema  int64
}
type LifecycleOperationResult struct {
	Access            LifecycleAccess
	Snapshot          Snapshot
	EventID           uuid.UUID
	WithdrawnRevision int64
}

// The schedule row always precedes issuing credentials, schema and item locks.
// Trashed targets remain resolvable only to current draft readers/publishers.
func (s *Store) lockLifecycleAccess(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, item bool) (LifecycleAccess, PublicationSchedule, time.Time, error) {
	if op != "trashArticle" && op != "restoreTrashedArticle" || id == uuid.Nil {
		return LifecycleAccess{}, PublicationSchedule{}, time.Time{}, ErrEditorialCredentials
	}
	schedule, err := s.scheduleBase(ctx, tx, a.SiteID, id)
	if err != nil {
		return LifecycleAccess{}, schedule, time.Time{}, err
	}
	if !item && op == "trashArticle" && schedule.ID == uuid.Nil {
		if err = s.provisionPoint("trash-operation:absent-schedule"); err != nil {
			return LifecycleAccess{}, schedule, time.Time{}, err
		}
	}
	grant, expiry, key, oauth, err := s.lockOperationCredential(ctx, tx, a, op)
	if err != nil {
		return LifecycleAccess{}, schedule, expiry, err
	}
	status, err := s.contentStatus(ctx, tx, a.SiteID, id)
	if err != nil {
		return LifecycleAccess{}, schedule, expiry, err
	}
	if !grant.Item(CapReadDraft, status.Target()) || key.id != uuid.Nil && !key.policy.covers(status) {
		return LifecycleAccess{}, schedule, expiry, ErrNotFound
	}
	// Trashing a currently published article takes it offline and requires
	// publication rights. Trashing an unpublished draft or restoring from Trash
	// requires trash (which publish implies).
	need := CapTrash
	if op == "trashArticle" && status.PublishedRevision != nil && *status.PublishedRevision > 0 {
		need = CapPublish
	}
	if !grant.Item(need, status.Target()) {
		if status.Trashed {
			return LifecycleAccess{}, schedule, expiry, ErrNotFound
		}
		return LifecycleAccess{}, schedule, expiry, ErrForbidden
	}
	if err = s.lockActiveDraftType(ctx, tx, a.SiteID, status.TypeID); err != nil {
		return LifecycleAccess{}, schedule, expiry, err
	}
	if item {
		lock := " FOR SHARE"
		if s.engine != PostgreSQL {
			lock = " LOCK IN SHARE MODE"
		}
		var found uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind("SELECT content_id FROM content_items WHERE site_id=? AND content_id=?"+lock), s.id(a.SiteID), s.id(id)).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if err != nil {
			return LifecycleAccess{}, schedule, expiry, err
		}
		current, err := s.contentStatus(ctx, tx, a.SiteID, id)
		if err != nil {
			return LifecycleAccess{}, schedule, expiry, err
		}
		if current.TypeID != status.TypeID || current.Locale != status.Locale || current.GardenID != status.GardenID || current.OwnerID != status.OwnerID {
			return LifecycleAccess{}, schedule, expiry, ErrNotFound
		}
		status = current
	}
	var schema int64
	err = tx.QueryRowContext(ctx, s.bind("SELECT active_schema_version FROM content_types WHERE site_id=? AND type_id=?"), s.id(a.SiteID), s.id(status.TypeID)).Scan(&schema)
	if err != nil {
		return LifecycleAccess{}, schedule, expiry, err
	}
	release := OperationRelease{store: s, authority: a, operation: op, access: grant, key: key, oauth: oauth, correlation: uuid.New(), content: id, typ: status.TypeID, locale: status.Locale}
	return LifecycleAccess{release, status, schema}, schedule, expiry, nil
}
func (s *Store) PrepareLifecycleOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID) (LifecycleAccess, error) {
	var access LifecycleAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, _, expiry, err := s.lockLifecycleAccess(ctx, tx, a, op, id, true)
		if err != nil {
			return err
		}
		access = current
		if err = s.siteOperationEvent(ctx, tx, access.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return LifecycleAccess{}, err
	}
	return access, nil
}
func (s *Store) FenceLifecycleAuthority(ctx context.Context, old LifecycleAccess) error {
	return s.fenceLifecycle(ctx, old, false)
}
func (s *Store) FenceLifecycleRelease(ctx context.Context, old LifecycleAccess) error {
	return s.fenceLifecycle(ctx, old, true)
}
func (s *Store) fenceLifecycle(ctx context.Context, old LifecycleAccess, receipt bool) error {
	if old.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		r := old.Release
		current, _, expiry, err := s.lockLifecycleAccess(ctx, tx, r.authority, r.operation, r.content, true)
		if err != nil {
			return err
		}
		c := current.Release
		if !c.access.Equal(r.access) || c.key != r.key || c.oauth != r.oauth || c.typ != r.typ || c.locale != r.locale || current.Schema != old.Schema {
			return ErrEditorialCredentials
		}
		if receipt && (current.Status.Version != old.Status.Version || current.Status.DraftRevision != old.Status.DraftRevision || current.Status.Trashed != old.Status.Trashed || current.Status.Generation != old.Status.Generation) {
			return ErrConflict
		}
		if err = s.siteOperationEvent(ctx, tx, r, "release_authorized", "authorized"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
}
func retryLifecycleSchedule(ctx context.Context, attempt int, err error) bool {
	return attempt == 0 && ctx.Err() == nil && !errors.Is(err, ErrWriteOutcomeUnknown) && errors.Is(err, errScheduleAppeared)
}
func (s *Store) WriteLifecycleOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID, expected int64) (LifecycleOperationResult, error) {
	if id == uuid.Nil || expected < 1 || op != "trashArticle" && op != "restoreTrashedArticle" {
		return LifecycleOperationResult{}, ErrInvalid
	}
	var result LifecycleOperationResult
	for attempt := 0; ; attempt++ {
		err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
			result = LifecycleOperationResult{}
			access, schedule, expiry, err := s.lockLifecycleAccess(ctx, tx, a, op, id, false)
			if err != nil {
				return err
			}
			// Load and project the retained immutable revision before any mutation. The
			// schema lock keeps the native role projection stable through this commit.
			snap, err := s.readRevision(ctx, tx, id, access.Status.TypeID, access.Status.DraftRevision)
			if err != nil {
				return err
			}
			actor := a.ActorID
			if a.Kind == EditorialOAuth {
				actor = access.Release.oauth.grant.actor
			}
			var status ContentStatus
			var event uuid.UUID
			change := PublicationChange{SiteID: a.SiteID, ContentID: id, ActorID: actor, ExpectedVersion: expected}
			if err = s.setTrashTx(ctx, tx, change, op == "trashArticle", schedule, &status, &event); err != nil {
				return err
			}
			if status.TypeID != access.Status.TypeID || status.Locale != access.Status.Locale || status.DraftRevision != access.Status.DraftRevision {
				return ErrConflict
			}
			var withdrawn int64
			if access.Status.PublishedRevision != nil {
				withdrawn = *access.Status.PublishedRevision
			}
			access.Status = status
			access.Release.committed = true
			if err = s.siteOperationEvent(ctx, tx, access.Release, "operation_committed", "committed"); err != nil {
				return err
			}
			if err = s.provisionPoint("trash-operation:before-commit"); err != nil {
				return err
			}
			if !s.now().Before(expiry) {
				return ErrEditorialCredentials
			}
			result = LifecycleOperationResult{Access: access, Snapshot: snap, EventID: event, WithdrawnRevision: withdrawn}
			return nil
		})
		if err == nil {
			return result, nil
		}
		if !retryLifecycleSchedule(ctx, attempt, err) {
			return LifecycleOperationResult{}, err
		}
	}
}
