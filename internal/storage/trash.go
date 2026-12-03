package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
)

var errScheduleAppeared = errors.New("schedule created before trash acquired the item lock")

// Trash withdraws an item and closes preview and schedule access atomically.
// Like Publish, it expects the caller to authorize the actor for the item.
func (s *Store) Trash(ctx context.Context, change PublicationChange) (ContentStatus, error) {
	result, _, err := s.TrashWithEvent(ctx, change)
	return result, err
}

// TrashWithEvent returns the committed withdrawal event ID when the item
// was published. Trashing an unpublished item returns uuid.Nil.
func (s *Store) TrashWithEvent(ctx context.Context, change PublicationChange) (ContentStatus, uuid.UUID, error) {
	return s.setTrash(ctx, change, true)
}

// RestoreTrash reopens the retained draft without restoring earlier access.
func (s *Store) RestoreTrash(ctx context.Context, change PublicationChange) (ContentStatus, error) {
	result, _, err := s.setTrash(ctx, change, false)
	return result, err
}

func (s *Store) setTrash(ctx context.Context, change PublicationChange, trashed bool) (ContentStatus, uuid.UUID, error) {
	if change.SiteID == uuid.Nil || change.ContentID == uuid.Nil || change.ActorID == uuid.Nil || change.ExpectedVersion < 1 {
		return ContentStatus{}, uuid.Nil, ErrInvalid
	}
	var result ContentStatus
	var eventID uuid.UUID
	for attempt := 0; ; attempt++ {
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			schedule, err := s.lockSchedule(ctx, tx, change.SiteID, change.ContentID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			return s.setTrashTx(ctx, tx, change, trashed, schedule, &result, &eventID)
		})
		if err == nil {
			return result, eventID, nil
		}
		// Once installed, the schedule row persists. One fresh transaction
		// can claim it using the normal schedule-before-item lock order.
		if !errors.Is(err, errScheduleAppeared) || attempt > 0 || ctx.Err() != nil {
			return ContentStatus{}, uuid.Nil, err
		}
	}
}

// setTrashTx shares the native transition after the caller has obtained the
// schedule row. Its caller controls credential locks and transaction retries.
func (s *Store) setTrashTx(ctx context.Context, tx *sql.Tx, change PublicationChange, trashed bool, schedule PublicationSchedule, result *ContentStatus, eventID *uuid.UUID) error {
	t, err := s.lockPublicationVersion(ctx, tx, change, false)
	if err != nil {
		return err
	}
	if t.trashed == trashed {
		return ErrConflict
	}
	when := s.now().UTC().Truncate(time.Microsecond)
	action := "content.restored"
	if trashed {
		action = "content.trashed"
		*eventID, err = s.withdrawForTrash(ctx, tx, t, schedule, when)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_items SET trashed=?,publication_generation=?,concurrency_version=concurrency_version+1
		WHERE site_id=? AND content_id=?`), trashed, t.generation, s.id(t.SiteID), s.id(t.ContentID))
	if err != nil {
		return err
	}
	if err := s.recordPublicationAudit(ctx, tx, t, t.draftRevision, action, when); err != nil {
		return err
	}
	if t.generation == 1 && t.isCorePost() {
		if err := s.retainNewsDate(ctx, tx, t, sql.NullTime{}, true); err != nil {
			return err
		}
	}
	if !trashed {
		if err := s.enqueueContentQuality(ctx, tx, t.SiteID, t.ContentID, t.draftRevision, t.ExpectedVersion+1); err != nil {
			return err
		}
	}
	*result = ContentStatus{ContentID: t.ContentID, TypeID: t.typeID, Locale: t.locale, Version: t.ExpectedVersion + 1,
		DraftRevision: t.draftRevision, Generation: t.generation, Trashed: trashed}
	return nil
}

func (s *Store) withdrawForTrash(ctx context.Context, tx *sql.Tx, t transition, schedule PublicationSchedule, when time.Time) (uuid.UUID, error) {
	if schedule.ID == uuid.Nil {
		// READ COMMITTED sees a first schedule that won the item lock after
		// our initial miss. Do not wait on a schedule while holding the item.
		var exists int
		err := tx.QueryRowContext(ctx, s.bind("SELECT 1 FROM publication_schedules WHERE site_id=? AND content_id=?"),
			s.id(t.SiteID), s.id(t.ContentID)).Scan(&exists)
		if err == nil {
			return uuid.Nil, errScheduleAppeared
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, err
		}
	} else if schedule.State == "pending" {
		if schedule.Generation == math.MaxInt64 {
			return uuid.Nil, ErrInvalid
		}
		schedule.Generation++
		schedule.State = "canceled"
		if err := s.recordScheduleOutcome(ctx, tx, schedule); err != nil {
			return uuid.Nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind("DELETE FROM preview_grants WHERE site_id=? AND content_id=?"),
		s.id(t.SiteID), s.id(t.ContentID)); err != nil {
		return uuid.Nil, err
	}
	var publishedRevision int64
	err := tx.QueryRowContext(ctx, s.bind("SELECT revision FROM published_items WHERE site_id=? AND content_id=?"),
		s.id(t.SiteID), s.id(t.ContentID)).Scan(&publishedRevision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, err
	}
	if err := s.removePublication(ctx, tx, t.PublicationChange); err != nil {
		return uuid.Nil, err
	}
	if publishedRevision != 0 {
		return s.recordPublicationEvent(ctx, tx, t, publishedRevision, "content.unpublished", "", when)
	}
	return uuid.Nil, nil
}
