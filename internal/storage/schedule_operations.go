package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
)

// ScheduleAccess pins the article authority and the observed schedule generation.
type ScheduleAccess struct {
	Publication PublicationAccess
	Schedule    PublicationSchedule
}
type ScheduleOperationResult struct {
	Access   ScheduleAccess
	Schedule PublicationSchedule
}

// The schedule row is always locked before credentials, type and article, as
// in both the native scheduler and its worker.
func (s *Store) lockScheduleOperation(ctx context.Context, tx *sql.Tx, a OperationAuthority, op string, id uuid.UUID, item, write bool) (ScheduleAccess, time.Time, error) {
	if op != "getSchedule" && op != "schedule" && op != "cancelSchedule" {
		return ScheduleAccess{}, time.Time{}, ErrEditorialCredentials
	}
	prior, err := s.scheduleBase(ctx, tx, a.SiteID, id)
	if err != nil {
		return ScheduleAccess{}, time.Time{}, err
	}
	if write && op == "schedule" && prior.ID == uuid.Nil {
		if err := s.provisionPoint("schedule-operation:absent-before-lock"); err != nil {
			return ScheduleAccess{}, time.Time{}, err
		}
	}
	access, expiry, err := s.lockPublicationAccess(ctx, tx, a, op, id, item)
	if err != nil {
		return ScheduleAccess{}, time.Time{}, err
	}
	return ScheduleAccess{Publication: access, Schedule: prior}, expiry, nil
}
func (s *Store) PrepareScheduleOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID) (ScheduleAccess, error) {
	var result ScheduleAccess
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var expiry time.Time
		var err error
		result, expiry, err = s.lockScheduleOperation(ctx, tx, a, op, id, true, false)
		if err != nil {
			return err
		}
		if err = s.siteOperationEvent(ctx, tx, result.Publication.Release, "operation_prepared", "prepared"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		return nil
	})
	if err != nil {
		return ScheduleAccess{}, err
	}
	return result, nil
}
func (s *Store) FenceScheduleRelease(ctx context.Context, old ScheduleAccess) error {
	return s.fenceSchedule(ctx, old, true)
}
func (s *Store) FenceScheduleAuthority(ctx context.Context, old ScheduleAccess) error {
	return s.fenceSchedule(ctx, old, false)
}
func (s *Store) fenceSchedule(ctx context.Context, old ScheduleAccess, matchSchedule bool) error {
	if old.Publication.Release.store != s {
		return ErrEditorialCredentials
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		r := old.Publication.Release
		current, expiry, err := s.lockScheduleOperation(ctx, tx, r.authority, r.operation, r.content, true, false)
		if err != nil {
			return err
		}
		c := current.Publication.Release
		if !c.access.Equal(r.access) || c.key != r.key || c.oauth != r.oauth || c.typ != r.typ || c.locale != r.locale || current.Publication.Schema != old.Publication.Schema || matchSchedule && (current.Schedule.ID != old.Schedule.ID || current.Schedule.Generation != old.Schedule.Generation || current.Schedule.State != old.Schedule.State) {
			return ErrEditorialCredentials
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
func (s *Store) ReadScheduleOperation(ctx context.Context, access ScheduleAccess) (ScheduleOperationResult, error) {
	if access.Schedule.ID == uuid.Nil {
		return ScheduleOperationResult{}, ErrNotFound
	}
	schedule, err := s.PublicationSchedule(ctx, access.Publication.Release.authority.SiteID, access.Publication.Release.content)
	if err != nil {
		return ScheduleOperationResult{}, err
	}
	return ScheduleOperationResult{Access: access, Schedule: schedule}, nil
}
func (s *Store) WriteScheduleOperation(ctx context.Context, a OperationAuthority, op string, id uuid.UUID, in ScheduleInput, expectedGeneration int64) (ScheduleOperationResult, error) {
	var result ScheduleOperationResult
	err := s.runWriteWithoutCommitRetry(ctx, func(tx *sql.Tx) error {
		result = ScheduleOperationResult{}
		access, expiry, err := s.lockScheduleOperation(ctx, tx, a, op, id, op == "cancelSchedule", true)
		if err != nil {
			return err
		}
		actor := a.ActorID
		if a.Kind == EditorialOAuth {
			actor = access.Publication.Release.oauth.grant.actor
		}
		var value PublicationSchedule
		if op == "schedule" {
			in.SiteID, in.ContentID, in.ActorID = a.SiteID, id, actor
			if err = s.normalizeSchedule(&in); err != nil {
				return err
			}
			value, err = s.schedulePublication(ctx, tx, in, access.Schedule, access.Publication.Release.access)
		} else if op == "cancelSchedule" {
			value = access.Schedule
			if value.ID == uuid.Nil {
				return ErrNotFound
			}
			value, err = s.cancelScheduleLocked(ctx, tx, value, expectedGeneration)
		} else {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		// schedulePublication acquires the article lock after the credential.
		// Recheck the exact target under that lock before releasing or committing.
		status, err := s.contentStatus(ctx, tx, a.SiteID, id)
		if err != nil {
			return err
		}
		if status.Trashed || status.TypeID != access.Publication.Status.TypeID || status.Locale != access.Publication.Status.Locale {
			return ErrNotFound
		}
		access.Publication.Status = status
		access.Schedule = value
		access.Publication.Release.committed = true
		if err = s.siteOperationEvent(ctx, tx, access.Publication.Release, "operation_committed", "committed"); err != nil {
			return err
		}
		if err = s.provisionPoint("schedule-operation:before-commit"); err != nil {
			return err
		}
		if !s.now().Before(expiry) {
			return ErrEditorialCredentials
		}
		result = ScheduleOperationResult{Access: access, Schedule: value}
		return nil
	})
	if err != nil {
		return ScheduleOperationResult{}, err
	}
	return result, nil
}
