package storage

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PublicationJournalConsumer records committed publication events locally.
const PublicationJournalConsumer = "publication-journal"

const (
	outboxLease       = 30 * time.Second
	outboxMaxAttempts = 5
)

var outboxKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var outboxConsumer = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*$`)

func validOutboxConsumer(consumer string) bool {
	return len(consumer) <= 64 && outboxConsumer.MatchString(consumer)
}

// OutboxDelivery tracks a single consumer's work for an immutable event.
// AvailableAt is the next eligible attempt time or a live lease's expiry.
type OutboxDelivery struct {
	SiteID        uuid.UUID `json:"site_id"`
	EventID       uuid.UUID `json:"event_id"`
	Consumer      string    `json:"consumer"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	AvailableAt   time.Time `json:"available_at"`
	LeaseOwner    uuid.UUID `json:"lease_owner"`
	LeaseToken    uuid.UUID `json:"-"`
	FailureReason string    `json:"failure_reason,omitempty"`
	activation    moduleActivation
}

// JournalEntry presents the immutable publication transition recorded locally.
type JournalEntry struct {
	EventID               uuid.UUID `json:"event_id"`
	ContentID             uuid.UUID `json:"content_id"`
	Name                  string    `json:"name"`
	EventVersion          int64     `json:"event_version"`
	Revision              int64     `json:"revision"`
	PublicationGeneration int64     `json:"publication_generation"`
	OccurredAt            time.Time `json:"occurred_at"`
	RecordedAt            time.Time `json:"recorded_at"`
}

const deliveryColumns = `site_id,event_id,consumer,state,attempts,available_at,lease_owner,lease_token,failure_reason`

func readDelivery(row *sql.Row) (OutboxDelivery, error) {
	var d OutboxDelivery
	var owner, token uuid.NullUUID
	err := row.Scan(&d.SiteID, &d.EventID, &d.Consumer, &d.State, &d.Attempts, &d.AvailableAt,
		&owner, &token, &d.FailureReason)
	if errors.Is(err, sql.ErrNoRows) {
		return OutboxDelivery{}, ErrNotFound
	}
	d.AvailableAt = d.AvailableAt.UTC()
	d.LeaseOwner, d.LeaseToken = owner.UUID, token.UUID
	return d, err
}

func (s *Store) outboxNow(ctx context.Context, tx *sql.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRowContext(ctx, "SELECT "+s.databaseClock()).Scan(&now)
	return now.UTC().Truncate(time.Microsecond), err
}

func (s *Store) databaseClock() string {
	if s.engine == PostgreSQL {
		return "clock_timestamp()"
	}
	return "CURRENT_TIMESTAMP(6)"
}

// ClaimOutboxDelivery leases one eligible event and advances its attempt count.
// An exhausted lease is made observably failed without invoking a consumer.
func (s *Store) ClaimOutboxDelivery(ctx context.Context, siteID, workerID uuid.UUID, consumer string) (OutboxDelivery, error) {
	return s.claimOutboxDelivery(ctx, "", siteID, workerID, consumer, consumer == PublicationJournalConsumer)
}

// ClaimPublicationOutboxDelivery consumes the two version 1 publication events.
func (s *Store) ClaimPublicationOutboxDelivery(ctx context.Context, siteID, workerID uuid.UUID, consumer string) (OutboxDelivery, error) {
	return s.claimOutboxDelivery(ctx, "", siteID, workerID, consumer, true)
}

// ClaimOwnedPublicationOutboxDelivery leases publication work in an active phase.
func (s *Store) ClaimOwnedPublicationOutboxDelivery(ctx context.Context, owner string, siteID, workerID uuid.UUID, consumer string) (OutboxDelivery, error) {
	if !validInstalledModuleID(owner) {
		return OutboxDelivery{}, ErrInvalid
	}
	return s.claimOutboxDelivery(ctx, owner, siteID, workerID, consumer, true)
}

func (s *Store) claimOutboxDelivery(ctx context.Context, owner string, siteID, workerID uuid.UUID, consumer string, publicTransitions bool) (OutboxDelivery, error) {
	if siteID == uuid.Nil || workerID == uuid.Nil || !validOutboxConsumer(consumer) {
		return OutboxDelivery{}, ErrInvalid
	}
	var result OutboxDelivery
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var activation moduleActivation
		if owner != "" {
			var err error
			activation, err = s.requireModuleEnabled(ctx, tx, owner, moduleActivation{})
			if err != nil {
				return err
			}
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		d, err := s.lockDueDelivery(ctx, tx, siteID, consumer, now)
		if errors.Is(err, ErrNotFound) {
			// Materialize a delivery on demand. Each consumer can read existing
			// events without a shared cursor that would miss late commits.
			if err = s.discoverOutboxDelivery(ctx, tx, siteID, consumer, now, publicTransitions); err != nil {
				return err
			}
			d, err = s.lockDueDelivery(ctx, tx, siteID, consumer, now)
		}
		if err != nil {
			return err
		}
		if d.Attempts >= outboxMaxAttempts {
			d.State, d.FailureReason, d.AvailableAt = "failed", "lease_exhausted", now
			d.LeaseOwner, d.LeaseToken = uuid.Nil, uuid.Nil
		} else {
			token, err := s.newID()
			if err != nil {
				return err
			}
			d.State, d.AvailableAt = "leased", now.Add(outboxLease)
			d.LeaseOwner, d.LeaseToken = workerID, token
			d.Attempts++
		}
		if err = s.writeDelivery(ctx, tx, d); err != nil {
			return err
		}
		d.activation = activation
		result = d
		return nil
	})
	if err != nil {
		return OutboxDelivery{}, err
	}
	return result, nil
}

func (s *Store) lockDueDelivery(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, consumer string, now time.Time) (OutboxDelivery, error) {
	return readDelivery(tx.QueryRowContext(ctx, s.bind("SELECT "+deliveryColumns+`
		FROM outbox_deliveries WHERE site_id=? AND consumer=? AND state IN ('ready','leased') AND available_at<=?
		ORDER BY available_at,event_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(siteID), consumer, now))
}

func (s *Store) discoverOutboxDelivery(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, consumer string, now time.Time, publicTransitions bool) error {
	var eventID uuid.UUID
	events := ""
	if publicTransitions {
		events = " AND e.event_version=1 AND e.event_name IN ('content.published','content.unpublished')"
	}
	err := tx.QueryRowContext(ctx, s.bind(`SELECT e.event_id FROM outbox e WHERE e.site_id=?`+events+` AND NOT EXISTS (
		SELECT 1 FROM outbox_deliveries d WHERE d.site_id=e.site_id AND d.event_id=e.event_id AND d.consumer=?)
		ORDER BY e.event_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(siteID), consumer).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	insert := `INSERT INTO outbox_deliveries(site_id,event_id,consumer,state,attempts,available_at,failure_reason)
		VALUES (?,?,?,'ready',0,?,'')`
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT(site_id,consumer,event_id) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE attempts=attempts"
	}
	_, err = tx.ExecContext(ctx, s.bind(insert), s.id(siteID), s.id(eventID), consumer, now)
	return err
}

func (s *Store) writeDelivery(ctx context.Context, tx *sql.Tx, d OutboxDelivery) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE outbox_deliveries SET state=?,attempts=?,available_at=?,
		lease_owner=?,lease_token=?,failure_reason=? WHERE site_id=? AND consumer=? AND event_id=?`),
		d.State, d.Attempts, d.AvailableAt, s.nullableID(d.LeaseOwner), s.nullableID(d.LeaseToken),
		d.FailureReason, s.id(d.SiteID), d.Consumer, s.id(d.EventID))
	return err
}

// OutboxDeliveryStatus reads the durable state of one consumer and event.
func (s *Store) OutboxDeliveryStatus(ctx context.Context, siteID, eventID uuid.UUID, consumer string) (OutboxDelivery, error) {
	return s.outboxDelivery(ctx, s.db, siteID, eventID, consumer, "")
}

func (s *Store) outboxDelivery(ctx context.Context, db rowQueryer, siteID, eventID uuid.UUID, consumer, lock string) (OutboxDelivery, error) {
	return readDelivery(db.QueryRowContext(ctx, s.bind("SELECT "+deliveryColumns+
		" FROM outbox_deliveries WHERE site_id=? AND consumer=? AND event_id=?"+lock), s.id(siteID), consumer, s.id(eventID)))
}

// JournalOutboxDelivery records a site-local event and completes the lease in
// the same transaction. An event ID can be recorded only once.
func (s *Store) JournalOutboxDelivery(ctx context.Context, claim OutboxDelivery) (OutboxDelivery, error) {
	if claim.Consumer != PublicationJournalConsumer {
		return OutboxDelivery{}, ErrInvalid
	}
	return s.finishOutboxDelivery(ctx, claim, func(tx *sql.Tx, d *OutboxDelivery, now time.Time) error {
		insert := "INSERT INTO publication_event_journal(site_id,event_id,recorded_at) VALUES (?,?,?)"
		if s.engine == PostgreSQL {
			insert += " ON CONFLICT(site_id,event_id) DO NOTHING"
		} else {
			insert += " ON DUPLICATE KEY UPDATE recorded_at=recorded_at"
		}
		if _, err := tx.ExecContext(ctx, s.bind(insert), s.id(d.SiteID), s.id(d.EventID), now); err != nil {
			return err
		}
		d.State, d.FailureReason, d.AvailableAt = "completed", "", now
		return nil
	})
}

// FailOutboxDelivery records a bounded retry or a terminal failure. Reason is a
// stable error code, never a handler's diagnostic text or an event payload.
func (s *Store) FailOutboxDelivery(ctx context.Context, claim OutboxDelivery, reason string) (OutboxDelivery, error) {
	return s.failOutboxDelivery(ctx, "", claim, reason)
}

// FailOwnedOutboxDelivery charges a failure only in the phase that leased it.
func (s *Store) FailOwnedOutboxDelivery(ctx context.Context, owner string, claim OutboxDelivery, reason string) (OutboxDelivery, error) {
	if !validInstalledModuleID(owner) || claim.activation.owner != owner {
		return OutboxDelivery{}, ErrModuleDisabled
	}
	return s.failOutboxDelivery(ctx, owner, claim, reason)
}

func (s *Store) failOutboxDelivery(ctx context.Context, owner string, claim OutboxDelivery, reason string) (OutboxDelivery, error) {
	if len(reason) > 32 || !outboxKey.MatchString(reason) {
		return OutboxDelivery{}, ErrInvalid
	}
	return s.finishOwnedOutboxDelivery(ctx, owner, claim, func(_ *sql.Tx, d *OutboxDelivery, now time.Time) error {
		d.State, d.FailureReason, d.AvailableAt = "failed", reason, now
		if d.Attempts < outboxMaxAttempts {
			d.State = "ready"
			d.AvailableAt = now.Add(5 * time.Second << (d.Attempts - 1))
		}
		return nil
	})
}

// ReleaseDisabledModuleClaim refunds an interrupted module attempt and clears
// the live lease. It remains safe if the module is re-enabled before release.
func (s *Store) ReleaseDisabledModuleClaim(ctx context.Context, claim OutboxDelivery) error {
	if claim.activation.owner == "" {
		return ErrInvalid
	}
	_, err := s.finishOutboxDelivery(ctx, claim, func(_ *sql.Tx, d *OutboxDelivery, now time.Time) error {
		if d.Attempts < 1 {
			return ErrConflict
		}
		d.State, d.AvailableAt = "ready", now
		d.Attempts--
		return nil
	})
	return err
}

func (s *Store) finishOutboxDelivery(ctx context.Context, claim OutboxDelivery,
	apply func(*sql.Tx, *OutboxDelivery, time.Time) error) (OutboxDelivery, error) {
	return s.finishOwnedOutboxDelivery(ctx, "", claim, apply)
}

func (s *Store) finishOwnedOutboxDelivery(ctx context.Context, owner string, claim OutboxDelivery,
	apply func(*sql.Tx, *OutboxDelivery, time.Time) error) (OutboxDelivery, error) {
	var result OutboxDelivery
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if owner != "" {
			if _, err := s.requireModuleEnabled(ctx, tx, owner, claim.activation); err != nil {
				return err
			}
		}
		d, err := s.outboxDelivery(ctx, tx, claim.SiteID, claim.EventID, claim.Consumer, " FOR UPDATE")
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		// A worker may have lost its lease while executing. Guard both the
		// local journal effect and completion before any writes.
		if d.State != "leased" || d.LeaseOwner != claim.LeaseOwner || d.LeaseToken != claim.LeaseToken ||
			!d.AvailableAt.After(now) {
			return ErrConflict
		}
		if err = apply(tx, &d, now); err != nil {
			return err
		}
		d.LeaseOwner, d.LeaseToken = uuid.Nil, uuid.Nil
		if err = s.writeDelivery(ctx, tx, d); err != nil {
			return err
		}
		result = d
		return nil
	})
	if err != nil {
		return OutboxDelivery{}, err
	}
	return result, nil
}

// ReplayOutboxDelivery resets a failed consumer delivery for a trusted operator.
func (s *Store) ReplayOutboxDelivery(ctx context.Context, siteID, eventID uuid.UUID, consumer string) (OutboxDelivery, error) {
	return s.replayOutboxDelivery(ctx, "", siteID, eventID, consumer)
}

// ReplayOwnedOutboxDelivery requires the consumer owner to be enabled.
func (s *Store) ReplayOwnedOutboxDelivery(ctx context.Context, owner string, siteID, eventID uuid.UUID, consumer string) (OutboxDelivery, error) {
	if !validInstalledModuleID(owner) {
		return OutboxDelivery{}, ErrInvalid
	}
	return s.replayOutboxDelivery(ctx, owner, siteID, eventID, consumer)
}

func (s *Store) replayOutboxDelivery(ctx context.Context, owner string, siteID, eventID uuid.UUID, consumer string) (OutboxDelivery, error) {
	var result OutboxDelivery
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if owner != "" {
			if _, err := s.requireModuleEnabled(ctx, tx, owner, moduleActivation{}); err != nil {
				return err
			}
		}
		d, err := s.outboxDelivery(ctx, tx, siteID, eventID, consumer, " FOR UPDATE")
		if err != nil {
			return err
		}
		if d.State != "failed" {
			return ErrConflict
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		d.State, d.Attempts, d.AvailableAt, d.FailureReason = "ready", 0, now, ""
		if err = s.writeDelivery(ctx, tx, d); err != nil {
			return err
		}
		result = d
		return nil
	})
	if err != nil {
		return OutboxDelivery{}, err
	}
	return result, nil
}

// PublicationJournal lists the latest recorded publication transitions for a site.
func (s *Store) PublicationJournal(ctx context.Context, siteID uuid.UUID, limit int) ([]JournalEntry, error) {
	return s.PublicationJournalAfter(ctx, siteID, "", limit)
}

// PublicationJournalAfter continues in descending order after recorded_at,event_id.
func (s *Store) PublicationJournalAfter(ctx context.Context, siteID uuid.UUID, after string, limit int) ([]JournalEntry, error) {
	if siteID == uuid.Nil || limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	query := `SELECT e.event_id,e.content_id,e.event_name,e.event_version,e.revision,
		e.publication_generation,e.created_at,j.recorded_at FROM publication_event_journal j
		JOIN outbox e ON e.site_id=j.site_id AND e.event_id=j.event_id
		WHERE j.site_id=?`
	args := []any{s.id(siteID)}
	if after != "" {
		stamp, key, ok := strings.Cut(after, ",")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		id, idErr := uuid.Parse(key)
		if !ok || err != nil || idErr != nil || id == uuid.Nil || at.Year() < 1000 || at.Location() != time.UTC || id.String() != key {
			return nil, ErrInvalid
		}
		query += " AND (j.recorded_at < ? OR (j.recorded_at = ? AND j.event_id < ?))"
		args = append(args, at, at, s.id(id))
	}
	query += " ORDER BY j.recorded_at DESC,j.event_id DESC LIMIT ?"
	rows, err := s.db.QueryContext(ctx, s.bind(query), append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]JournalEntry, 0, limit)
	for rows.Next() {
		var entry JournalEntry
		if err := rows.Scan(&entry.EventID, &entry.ContentID, &entry.Name, &entry.EventVersion,
			&entry.Revision, &entry.PublicationGeneration, &entry.OccurredAt, &entry.RecordedAt); err != nil {
			return nil, err
		}
		entry.OccurredAt, entry.RecordedAt = entry.OccurredAt.UTC(), entry.RecordedAt.UTC()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
