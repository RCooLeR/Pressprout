package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type OutboxFailure struct {
	EventID       uuid.UUID `json:"event_id"`
	Consumer      string    `json:"consumer"`
	Attempts      int       `json:"attempts"`
	FailureReason string    `json:"failure_reason"`
}

type OutboxFailurePage struct {
	Deliveries []OutboxFailure `json:"deliveries"`
	NextAfter  string          `json:"next_after,omitempty"`
}

// FailedOutboxDeliveries lists failures independently of journal writes.
// The cursor remains valid when the operator replays a previous page.
func (s *Store) FailedOutboxDeliveries(ctx context.Context, siteID uuid.UUID, after string, limit int) (OutboxFailurePage, error) {
	page := OutboxFailurePage{Deliveries: []OutboxFailure{}}
	if siteID == uuid.Nil || limit < 1 || limit > 100 {
		return page, ErrInvalid
	}
	query := `SELECT event_id,consumer,attempts,failure_reason FROM outbox_deliveries WHERE site_id=? AND state='failed'`
	args := []any{s.id(siteID)}
	if after != "" {
		raw, consumer, _ := strings.Cut(after, ":")
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil || !validOutboxConsumer(consumer) {
			return page, ErrInvalid
		}
		query += ` AND (event_id>? OR (event_id=? AND consumer>?))`
		args = append(args, s.id(id), s.id(id), consumer)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+` ORDER BY event_id,consumer LIMIT ?`), append(args, limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Deliveries) == limit {
			last := page.Deliveries[limit-1]
			page.NextAfter = last.EventID.String() + ":" + last.Consumer
			break
		}
		var failure OutboxFailure
		if err := rows.Scan(&failure.EventID, &failure.Consumer, &failure.Attempts, &failure.FailureReason); err != nil {
			return page, err
		}
		page.Deliveries = append(page.Deliveries, failure)
	}
	return page, rows.Err()
}

const publicationEventDeliveryPageSize = 32

// PublicationEventStatus reports an immutable outbox event and a page of
// its materialized consumer deliveries.
type PublicationEventStatus struct {
	EventID               uuid.UUID                  `json:"event_id"`
	EventName             string                     `json:"event_name"`
	ContentID             uuid.UUID                  `json:"content_id"`
	Revision              int64                      `json:"revision"`
	PublicationGeneration int64                      `json:"publication_generation"`
	OccurredAt            time.Time                  `json:"occurred_at"`
	Deliveries            []PublicationEventDelivery `json:"deliveries"`
	NextAfter             string                     `json:"next_after,omitempty"`
}

// PublicationEventDelivery exposes durable consumer progress and timing.
type PublicationEventDelivery struct {
	Consumer      string    `json:"consumer"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	AvailableAt   time.Time `json:"available_at"`
	FailureReason string    `json:"failure_reason,omitempty"`
}

// PublicationEventStatus reads a version 1 publication event by site and ID.
// The optional after cursor is the last consumer on the preceding page.
func (s *Store) PublicationEventStatus(ctx context.Context, siteID, eventID uuid.UUID, after string) (PublicationEventStatus, error) {
	if siteID == uuid.Nil || eventID == uuid.Nil || (after != "" && !validOutboxConsumer(after)) {
		return PublicationEventStatus{}, ErrInvalid
	}
	var status PublicationEventStatus
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT event_id,event_name,content_id,revision,publication_generation,created_at
		FROM outbox WHERE site_id=? AND event_id=? AND event_version=1
		AND event_name IN ('content.published','content.unpublished')`), s.id(siteID), s.id(eventID)).
		Scan(&status.EventID, &status.EventName, &status.ContentID, &status.Revision, &status.PublicationGeneration, &status.OccurredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicationEventStatus{}, ErrNotFound
	}
	if err != nil {
		return PublicationEventStatus{}, err
	}
	status.OccurredAt = status.OccurredAt.UTC()
	indexHint := ""
	if s.engine != PostgreSQL {
		// InnoDB may favor a covering site/consumer index on later pages,
		// which can scan unrelated events before finding enough matches.
		indexHint = " FORCE INDEX (outbox_deliveries_event_listing)"
	}
	// Select page keys before reading delivery state. Consumer comparisons
	// use the bytewise collation of the indexed column.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT d.consumer,d.state,d.attempts,d.available_at,d.failure_reason
		FROM (SELECT site_id,event_id,consumer FROM outbox_deliveries`+indexHint+`
			WHERE site_id=? AND event_id=? AND consumer>? ORDER BY consumer LIMIT ?) page_keys
		JOIN outbox_deliveries d ON d.site_id=page_keys.site_id AND d.event_id=page_keys.event_id AND d.consumer=page_keys.consumer
		ORDER BY page_keys.consumer`),
		s.id(siteID), s.id(eventID), after, publicationEventDeliveryPageSize+1)
	if err != nil {
		return PublicationEventStatus{}, err
	}
	defer rows.Close()
	status.Deliveries = make([]PublicationEventDelivery, 0)
	for rows.Next() {
		if len(status.Deliveries) == publicationEventDeliveryPageSize {
			status.NextAfter = status.Deliveries[publicationEventDeliveryPageSize-1].Consumer
			break
		}
		var delivery PublicationEventDelivery
		if err := rows.Scan(&delivery.Consumer, &delivery.State, &delivery.Attempts, &delivery.AvailableAt, &delivery.FailureReason); err != nil {
			return PublicationEventStatus{}, err
		}
		delivery.AvailableAt = delivery.AvailableAt.UTC()
		status.Deliveries = append(status.Deliveries, delivery)
	}
	if err := rows.Err(); err != nil {
		return PublicationEventStatus{}, err
	}
	return status, nil
}
