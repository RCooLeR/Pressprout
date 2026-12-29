package storage

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Security event kinds: a request the site's block list refused, a sign-in or
// recovery attempt refused by a per-address limit, and one refused by a
// per-account limit (a lockout).
const (
	SecurityEventBlocked     = "ip_blocked"
	SecurityEventRateLimited = "rate_limited"
	SecurityEventLockedOut   = "locked_out"
)

// SecurityEventRetention is how long the full addresses of refused requests
// are kept. The worker forgets older events.
const SecurityEventRetention = 14 * 24 * time.Hour

// SecurityEvent is one run of refusals of one kind from one address. Each
// process coalesces repeated refusals into one event for a few minutes, so a
// flood from one address stays a handful of rows. Scope names what refused
// the request: the block entry's network, or the limit's scope ("source",
// "account", "reset-source", ...).
type SecurityEvent struct {
	ID              uuid.UUID `json:"id"`
	Kind            string    `json:"kind"`
	Address         string    `json:"address"`
	Scope           string    `json:"scope"`
	Attempts        int       `json:"attempts"`
	FirstAt         time.Time `json:"first_at"`
	LastAt          time.Time `json:"last_at"`
	SampleMethod    string    `json:"sample_method,omitempty"`
	SamplePath      string    `json:"sample_path,omitempty"`
	SampleUserAgent string    `json:"sample_user_agent,omitempty"`
}

var securityScope = regexp.MustCompile(`^[0-9A-Za-z:./_-]{0,64}$`)

func validSecurityEvent(e SecurityEvent) bool {
	address, err := netip.ParseAddr(e.Address)
	return e.ID != uuid.Nil && (e.Kind == SecurityEventBlocked || e.Kind == SecurityEventRateLimited || e.Kind == SecurityEventLockedOut) &&
		err == nil && address.Zone() == "" && address.String() == e.Address && securityScope.MatchString(e.Scope) &&
		e.Attempts > 0 && !e.FirstAt.IsZero() && !e.LastAt.Before(e.FirstAt) &&
		len(e.SampleMethod) <= 16 && len(e.SamplePath) <= 256 && len(e.SampleUserAgent) <= 256
}

// RecordSecurityEvents adds a batch of refusals: an event whose ID is already
// stored gains the batch's attempts and its last time; a new one is inserted.
func (s *Store) RecordSecurityEvents(ctx context.Context, siteID uuid.UUID, events []SecurityEvent) error {
	if siteID == uuid.Nil || len(events) > 1024 {
		return ErrInvalid
	}
	for _, e := range events {
		if !validSecurityEvent(e) {
			return ErrInvalid
		}
	}
	if len(events) == 0 {
		return nil
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		site := s.id(siteID)
		for _, e := range events {
			first, last := e.FirstAt.UTC().Truncate(time.Microsecond), e.LastAt.UTC().Truncate(time.Microsecond)
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE security_events SET attempts=attempts+?,last_at=?,
				sample_method=CASE WHEN ?<>'' THEN ? ELSE sample_method END,
				sample_path=CASE WHEN ?<>'' THEN ? ELSE sample_path END,
				sample_user_agent=CASE WHEN ?<>'' THEN ? ELSE sample_user_agent END
				WHERE site_id=? AND event_id=? AND kind=? AND address=?`),
				e.Attempts, last,
				e.SampleMethod, e.SampleMethod,
				e.SamplePath, e.SamplePath,
				e.SampleUserAgent, e.SampleUserAgent,
				site, s.id(e.ID), e.Kind, e.Address)
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil {
				return err
			} else if count > 0 {
				continue
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO security_events(site_id,event_id,kind,address,scope,attempts,first_at,last_at,sample_method,sample_path,sample_user_agent)
				VALUES (?,?,?,?,?,?,?,?,?,?,?)`), site, s.id(e.ID), e.Kind, e.Address, e.Scope, e.Attempts, first, last, e.SampleMethod, e.SamplePath, e.SampleUserAgent)
			if uniqueViolation(err) {
				// Another kind or address reused the ID: drop the batch entry.
				continue
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// SecurityEventQuery narrows the events page to one kind or one address.
// Before continues after the last event of a previous page.
type SecurityEventQuery struct {
	Kind, Address string
	Before        *SecurityEventCursor
	Limit         int
}

// SecurityEventCursor is the position of an event in the newest-first order.
type SecurityEventCursor struct {
	LastAt time.Time
	ID     uuid.UUID
}

// SecurityEvents lists the site's events within the retention, newest first.
func (s *Store) SecurityEvents(ctx context.Context, siteID uuid.UUID, q SecurityEventQuery) ([]SecurityEvent, error) {
	if siteID == uuid.Nil || q.Limit < 1 || q.Limit > 201 {
		return nil, ErrInvalid
	}
	query, args := `WHERE site_id=? AND last_at>?`, []any{s.id(siteID), s.now().UTC().Add(-s.Limits().SecurityEventRetention())}
	switch q.Kind {
	case "":
	case SecurityEventBlocked, SecurityEventRateLimited, SecurityEventLockedOut:
		query += " AND kind=?"
		args = append(args, q.Kind)
	default:
		return nil, ErrInvalid
	}
	if q.Address != "" {
		address, err := netip.ParseAddr(strings.TrimSpace(q.Address))
		if err != nil || address.Zone() != "" {
			return nil, ErrInvalid
		}
		query += " AND address=?"
		args = append(args, address.Unmap().String())
	}
	if q.Before != nil {
		query += " AND (last_at<? OR (last_at=? AND event_id<?))"
		at := q.Before.LastAt.UTC()
		args = append(args, at, at, s.id(q.Before.ID))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT event_id,kind,address,scope,attempts,first_at,last_at,sample_method,sample_path,sample_user_agent FROM security_events `+query+
		` ORDER BY last_at DESC,event_id DESC LIMIT ?`), append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []SecurityEvent{}
	for rows.Next() {
		var e SecurityEvent
		if err := rows.Scan(&e.ID, &e.Kind, &e.Address, &e.Scope, &e.Attempts, &e.FirstAt, &e.LastAt, &e.SampleMethod, &e.SamplePath, &e.SampleUserAgent); err != nil {
			return nil, err
		}
		e.FirstAt, e.LastAt = e.FirstAt.UTC(), e.LastAt.UTC()
		events = append(events, e)
	}
	return events, rows.Err()
}

// SecurityEventTotals sums the refused attempts per kind since an instant.
func (s *Store) SecurityEventTotals(ctx context.Context, siteID uuid.UUID, since time.Time) (map[string]int, error) {
	if siteID == uuid.Nil {
		return nil, ErrInvalid
	}
	totals := map[string]int{SecurityEventBlocked: 0, SecurityEventRateLimited: 0, SecurityEventLockedOut: 0}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT kind,SUM(attempts) FROM security_events WHERE site_id=? AND last_at>? GROUP BY kind`),
		s.id(siteID), since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var total int
		if err := rows.Scan(&kind, &total); err != nil {
			return nil, err
		}
		totals[kind] = total
	}
	return totals, rows.Err()
}

// PruneSecurityEvents forgets one batch of events older than the retention,
// and one batch of temporary IP blocks that expired. A full batch signals that
// more work may remain.
func (s *Store) PruneSecurityEvents(ctx context.Context, siteID uuid.UUID) (bool, error) {
	const batchSize = 256
	if siteID == uuid.Nil {
		return false, ErrInvalid
	}
	var more bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		site := s.id(siteID)
		for _, step := range []struct{ table, key, selection string }{
			{"security_events", "event_id", "last_at<=?"},
			{"security_ip_rules", "rule_id", "expires_at<=?"},
		} {
			cutoff := now
			if step.table == "security_events" {
				cutoff = now.Add(-s.Limits().SecurityEventRetention())
			}
			rows, err := tx.QueryContext(ctx, s.bind(`SELECT `+step.key+` FROM `+step.table+` WHERE site_id=? AND `+step.selection+
				` ORDER BY `+step.key+` LIMIT ? FOR UPDATE SKIP LOCKED`), site, cutoff, batchSize)
			if err != nil {
				return err
			}
			var ids []any
			for rows.Next() {
				var id uuid.UUID
				if err = rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, s.id(id))
			}
			if err = errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
			if len(ids) == 0 {
				continue
			}
			more = more || len(ids) == batchSize
			if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM `+step.table+` WHERE site_id=? AND `+step.key+` IN (?`+
				strings.Repeat(",?", len(ids)-1)+`)`), append([]any{site}, ids...)...); err != nil {
				return err
			}
		}
		return nil
	})
	return more, err
}
