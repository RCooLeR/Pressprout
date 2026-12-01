package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const postmarkEventLimit = 10000
const postmarkTraceLimit = 8
const postmarkEventRetention = 7 * 24 * time.Hour

var ErrPostmarkEventCapacity = errors.New("Postmark event capacity reached")

// PostmarkEvent contains only fields needed for correlation and event identity.
// It must not be logged or serialized: Recipient and MessageID are private.
type PostmarkEvent struct {
	Kind       string    `json:"-"`
	MessageID  string    `json:"-"`
	Recipient  string    `json:"-"`
	Stream     string    `json:"-"`
	TraceID    string    `json:"-"`
	ServerID   int64     `json:"-"`
	BounceID   int64     `json:"-"`
	BounceType int       `json:"-"`
	OccurredAt time.Time `json:"-"`
}

type PostmarkEventResult struct {
	Duplicate   bool
	Quarantined bool
}

func (k *PostmarkEventKey) eventDigest(domain, value string) string {
	mac := hmac.New(sha256.New, k.key[:])
	mac.Write([]byte(domain))
	mac.Write([]byte{0})
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// IngestPostmarkEvent stores authenticated, minimized event data before an HTTP
// handler acknowledges it. Authentication is the caller's responsibility.
func (s *Store) IngestPostmarkEvent(ctx context.Context, site uuid.UUID, generation int64, authFingerprint string, key *PostmarkEventKey, event PostmarkEvent) (PostmarkEventResult, error) {
	id, err := uuid.Parse(event.MessageID)
	if site == uuid.Nil || generation <= 0 || !hexDigest(authFingerprint) || key == nil || err != nil || id == uuid.Nil || id.String() != event.MessageID || !ValidMailAddress(event.Recipient) ||
		event.ServerID <= 0 || !postmarkEventStream.MatchString(event.Stream) || event.OccurredAt.IsZero() || event.OccurredAt.UTC().Year() < 1000 || event.OccurredAt.UTC().Year() > 9998 ||
		(event.Kind != "delivery" && event.Kind != "bounce" && event.Kind != "complaint") ||
		(event.Kind != "delivery" && (event.BounceID <= 0 || event.BounceType < 0)) || len(event.TraceID) > 128 || strings.ContainsFunc(event.TraceID, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return PostmarkEventResult{}, ErrInvalid
	}
	recipient := key.recipient(site, event.Recipient)
	semantic := key.eventDigest("pressprout-postmark-event-v1", fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d", event.Kind, event.ServerID, event.Stream, event.MessageID, recipient, event.OccurredAt.UTC().Format(time.RFC3339Nano), event.BounceID, event.BounceType))
	trace := ""
	if event.TraceID != "" {
		trace = key.eventDigest("pressprout-postmark-trace-v1", event.TraceID)
	}
	var result PostmarkEventResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForPostmarkTx(ctx, tx); err != nil {
			return err
		}
		source, err := s.postmarkSource(ctx, tx, site, true)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrPostmarkEventConfiguration
		}
		if err != nil {
			return err
		}
		if !source.Enabled || source.Generation != generation || source.AuthFingerprint != authFingerprint || source.ServerID != event.ServerID || source.Stream != event.Stream || source.KeyFingerprint != key.Fingerprint() {
			return ErrPostmarkEventConfiguration
		}
		var existing uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT event_id FROM postmark_events WHERE site_id=? AND generation=? AND semantic_key=?`), s.id(site), source.Generation, semantic).Scan(&existing)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		found := err == nil
		if !found {
			var count int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM postmark_events WHERE site_id=?`), s.id(site)).Scan(&count); err != nil {
				return err
			}
			if count >= postmarkEventLimit {
				return ErrPostmarkEventCapacity
			}
			existing, err = s.newID()
			if err != nil {
				return err
			}
			now, err := s.outboxNow(ctx, tx)
			if err != nil {
				return err
			}
			state := "pending"
			if event.OccurredAt.Before(source.UpdatedAt) || event.OccurredAt.After(now.Add(5*time.Minute)) {
				state = "ambiguous"
				result.Quarantined = true
			}
			var bounce any
			if event.Kind != "delivery" {
				bounce = event.BounceType
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO postmark_events(site_id,event_id,generation,semantic_key,kind,provider_receipt,recipient_digest,bounce_type,occurred_at,received_at,next_attempt_at,expires_at,state) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`), s.id(site), s.id(existing), source.Generation, semantic, event.Kind, event.MessageID, recipient, bounce, event.OccurredAt.UTC(), now, now, now.Add(postmarkEventRetention), state)
			if err != nil {
				return err
			}
		} else {
			result.Duplicate = true
		}
		if trace == "" {
			return nil
		}
		var prior uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT event_id FROM postmark_event_traces WHERE site_id=? AND generation=? AND trace_digest=?`), s.id(site), source.Generation, trace).Scan(&prior)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if prior != existing {
				_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='ambiguous' WHERE site_id=? AND event_id IN (?,?)`), s.id(site), s.id(prior), s.id(existing))
				if err != nil {
					return err
				}
				result.Quarantined = true
			}
			return nil
		}
		var aliases int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM postmark_event_traces WHERE site_id=? AND event_id=?`), s.id(site), s.id(existing)).Scan(&aliases); err != nil {
			return err
		}
		if aliases >= postmarkTraceLimit {
			return ErrPostmarkEventCapacity
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO postmark_event_traces(site_id,generation,trace_digest,event_id) VALUES(?,?,?,?)`), s.id(site), source.Generation, trace, s.id(existing))
		return err
	})
	return result, err
}

// CorrelateNextPostmarkEvent projects one event only after matching one current,
// unexpired accepted attempt and its immutable source and recipient binding.
func (s *Store) CorrelateNextPostmarkEvent(ctx context.Context, site uuid.UUID) error {
	if site == uuid.Nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.readyForPostmarkTx(ctx, tx); err != nil {
			return err
		}
		source, err := s.postmarkSource(ctx, tx, site, false)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !source.Enabled {
			return ErrNotFound
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		var eventID uuid.UUID
		var occurred time.Time
		var receipt, recipient string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT event_id,provider_receipt,recipient_digest,occurred_at FROM postmark_events WHERE site_id=? AND generation=? AND state IN ('pending','unmatched') AND next_attempt_at<=? AND expires_at>? ORDER BY next_attempt_at,event_id LIMIT 1`), s.id(site), source.Generation, now, now).Scan(&eventID, &receipt, &recipient, &occurred)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT a.mail_id,a.attempt FROM mail_attempts a JOIN mail_intents m ON m.site_id=a.site_id AND m.mail_id=a.mail_id WHERE a.site_id=? AND a.provider='postmark' AND a.provider_receipt=? AND a.outcome='accepted' AND a.postmark_generation=? AND a.postmark_server_id=? AND a.postmark_stream=? AND a.postmark_recipient_digest=? AND m.retain_until>? AND a.started_at<=? ORDER BY a.mail_id,a.attempt LIMIT 2`), s.id(site), receipt, source.Generation, source.ServerID, source.Stream, recipient, now, occurred)
		if err != nil {
			return err
		}
		type match struct {
			mail    uuid.UUID
			attempt int
		}
		var matches []match
		for rows.Next() {
			var m match
			if err := rows.Scan(&m.mail, &m.attempt); err != nil {
				rows.Close()
				return err
			}
			matches = append(matches, m)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		var matchExpiry time.Time
		if len(matches) == 1 {
			lockedMail, err := s.lockMail(ctx, tx, site, matches[0].mail)
			if err != nil {
				return err
			}
			matchExpiry = lockedMail.RetainUntil
		}
		locked, err := s.postmarkSource(ctx, tx, site, true)
		if err != nil {
			return err
		}
		if !locked.Enabled || locked.Generation != source.Generation {
			return ErrNotFound
		}
		var state string
		var next time.Time
		err = tx.QueryRowContext(ctx, s.bind(`SELECT state,next_attempt_at FROM postmark_events WHERE site_id=? AND event_id=? AND generation=? FOR UPDATE`), s.id(site), s.id(eventID), source.Generation).Scan(&state, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if (state != "pending" && state != "unmatched") || next.After(now) {
			return ErrNotFound
		}
		if len(matches) == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='unmatched',next_attempt_at=? WHERE site_id=? AND event_id=?`), now.Add(30*time.Second), s.id(site), s.id(eventID))
			return err
		}
		if len(matches) > 1 {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='ambiguous' WHERE site_id=? AND event_id=?`), s.id(site), s.id(eventID))
			return err
		}
		// Recheck after acquiring both the mail and source locks. Receipt
		// finalization uses the same source lock and quarantines late collisions.
		var candidates int
		err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM mail_attempts a JOIN mail_intents m ON m.site_id=a.site_id AND m.mail_id=a.mail_id WHERE a.site_id=? AND a.provider='postmark' AND a.provider_receipt=? AND a.outcome='accepted' AND a.postmark_generation=? AND a.postmark_server_id=? AND a.postmark_stream=? AND a.postmark_recipient_digest=? AND m.retain_until>? AND a.started_at<=?`), s.id(site), receipt, source.Generation, source.ServerID, source.Stream, recipient, now, occurred).Scan(&candidates)
		if err != nil {
			return err
		}
		if candidates > 1 {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='ambiguous' WHERE site_id=? AND event_id=?`), s.id(site), s.id(eventID))
			return err
		}
		if candidates == 0 {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='unmatched',next_attempt_at=? WHERE site_id=? AND event_id=?`), now.Add(30*time.Second), s.id(site), s.id(eventID))
			return err
		}
		var valid bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS(SELECT 1 FROM mail_attempts a JOIN mail_intents m ON m.site_id=a.site_id AND m.mail_id=a.mail_id WHERE a.site_id=? AND a.mail_id=? AND a.attempt=? AND a.provider='postmark' AND a.provider_receipt=? AND a.outcome='accepted' AND a.postmark_generation=? AND a.postmark_server_id=? AND a.postmark_stream=? AND a.postmark_recipient_digest=? AND m.retain_until>? AND a.started_at<=?)`), s.id(site), s.id(matches[0].mail), matches[0].attempt, receipt, source.Generation, source.ServerID, source.Stream, recipient, now, occurred).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='unmatched',next_attempt_at=? WHERE site_id=? AND event_id=?`), now.Add(30*time.Second), s.id(site), s.id(eventID))
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='matched',mail_id=?,attempt=?,expires_at=CASE WHEN expires_at>? THEN ? ELSE expires_at END WHERE site_id=? AND event_id=?`), s.id(matches[0].mail), matches[0].attempt, matchExpiry, matchExpiry, s.id(site), s.id(eventID))
		return err
	})
}

// PrunePostmarkEvents removes a bounded batch of expired facts and trace aliases.
func (s *Store) PrunePostmarkEvents(ctx context.Context, site uuid.UUID) (bool, error) {
	if site == uuid.Nil {
		return false, ErrInvalid
	}
	var more bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		source, err := s.postmarkSource(ctx, tx, site, true)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = source
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT event_id FROM postmark_events WHERE site_id=? AND expires_at<=? ORDER BY expires_at,event_id LIMIT 128 FOR UPDATE SKIP LOCKED`), s.id(site), now)
		if err != nil {
			return err
		}
		var ids []any
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, s.id(id))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		args := append([]any{s.id(site)}, ids...)
		in := `(?` + strings.Repeat(",?", len(ids)-1) + `)`
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM postmark_event_traces WHERE site_id=? AND event_id IN `+in), args...); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM postmark_events WHERE site_id=? AND event_id IN `+in), args...); err != nil {
			return err
		}
		more = len(ids) == 128
		return nil
	})
	return more, err
}

// VerifyPostmarkState checks private event bindings and facts after restore.
func (s *Store) VerifyPostmarkState(ctx context.Context) error {
	var inconsistent bool
	err := s.db.QueryRowContext(ctx, `SELECT
      EXISTS (SELECT 1 FROM postmark_events e LEFT JOIN postmark_event_sources p ON p.site_id=e.site_id WHERE p.site_id IS NULL OR e.generation>p.generation)
      OR EXISTS (SELECT 1 FROM postmark_event_traces t LEFT JOIN postmark_events e ON e.site_id=t.site_id AND e.event_id=t.event_id WHERE e.event_id IS NULL OR e.generation<>t.generation)
      OR EXISTS (SELECT 1 FROM postmark_events GROUP BY site_id HAVING COUNT(*)>10000)
      OR EXISTS (SELECT 1 FROM postmark_event_traces GROUP BY site_id,event_id HAVING COUNT(*)>8)
      OR EXISTS (SELECT 1 FROM postmark_events e LEFT JOIN mail_intents m ON m.site_id=e.site_id AND m.mail_id=e.mail_id LEFT JOIN mail_attempts a ON a.site_id=e.site_id AND a.mail_id=e.mail_id AND a.attempt=e.attempt WHERE e.state='matched' AND e.expires_at>CURRENT_TIMESTAMP AND
       (m.mail_id IS NULL OR (m.retain_until>CURRENT_TIMESTAMP AND (a.mail_id IS NULL OR a.outcome<>'accepted' OR a.provider IS NULL OR a.provider<>'postmark' OR a.provider_receipt IS NULL OR a.provider_receipt<>e.provider_receipt OR a.postmark_generation IS NULL OR a.postmark_generation<>e.generation OR a.postmark_server_id IS NULL OR a.postmark_stream IS NULL OR a.postmark_recipient_digest IS NULL OR a.postmark_recipient_digest<>e.recipient_digest OR a.started_at>e.occurred_at OR
         (SELECT COUNT(*) FROM mail_attempts x JOIN mail_intents i ON i.site_id=x.site_id AND i.mail_id=x.mail_id WHERE x.site_id=e.site_id AND x.provider='postmark' AND x.provider_receipt=e.provider_receipt AND x.outcome='accepted' AND x.postmark_generation=e.generation AND x.postmark_server_id=a.postmark_server_id AND x.postmark_stream=a.postmark_stream AND x.postmark_recipient_digest=e.recipient_digest AND i.retain_until>CURRENT_TIMESTAMP)<>1))))`).Scan(&inconsistent)
	if err != nil {
		return err
	}
	if inconsistent {
		return errors.New("Postmark event history contains inconsistent bindings")
	}
	// Page by stable primary keys. No restore verification page retains more
	// than 128 rows, even when a site has the maximum permitted event quota.
	var lastSite, lastEvent uuid.UUID
	first := true
	for {
		query := `SELECT site_id,event_id,generation,semantic_key,provider_receipt,recipient_digest,kind,bounce_type,occurred_at,received_at,next_attempt_at,expires_at,state,mail_id,attempt FROM postmark_events`
		var args []any
		if !first {
			query += ` WHERE (site_id>? OR (site_id=? AND event_id>?))`
			args = []any{s.id(lastSite), s.id(lastSite), s.id(lastEvent)}
		}
		query += ` ORDER BY site_id,event_id LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var site, event uuid.UUID
			var semantic, receipt, recipient, kind, state string
			var generation int64
			var bounce, attempt sql.NullInt64
			var mail uuid.NullUUID
			var occurred, received, next, expires time.Time
			if err := rows.Scan(&site, &event, &generation, &semantic, &receipt, &recipient, &kind, &bounce, &occurred, &received, &next, &expires, &state, &mail, &attempt); err != nil {
				rows.Close()
				return err
			}
			id, err := uuid.Parse(receipt)
			if site == uuid.Nil || event == uuid.Nil || generation <= 0 || !hexDigest(semantic) || !hexDigest(recipient) || err != nil || id == uuid.Nil || id.String() != receipt || !expires.After(received) || expires.After(received.Add(postmarkEventRetention)) || occurred.UTC().Year() < 1000 || occurred.UTC().Year() > 9998 || next.IsZero() ||
				(state != "pending" && state != "unmatched" && state != "matched" && state != "ambiguous") || (mail.Valid != attempt.Valid) || (mail.Valid && (mail.UUID == uuid.Nil || attempt.Int64 <= 0)) || (state == "matched" && !mail.Valid) ||
				(kind != "delivery" && kind != "bounce" && kind != "complaint") || (kind == "delivery" && bounce.Valid) || (kind != "delivery" && !bounce.Valid) {
				rows.Close()
				return errors.New("Postmark event history contains invalid facts")
			}
			lastSite, lastEvent = site, event
			count++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if count < 128 {
			break
		}
		first = false
	}
	return s.verifyPostmarkSourcesAndBindings(ctx)
}

func (s *Store) verifyPostmarkSourcesAndBindings(ctx context.Context) error {
	var lastSite uuid.UUID
	first := true
	for {
		query := `SELECT site_id,generation,server_id,stream,recipient_key_fingerprint,auth_fingerprint FROM postmark_event_sources`
		var args []any
		if !first {
			query += ` WHERE site_id>?`
			args = []any{s.id(lastSite)}
		}
		query += ` ORDER BY site_id LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var site uuid.UUID
			var generation, server int64
			var stream, key, auth string
			if err := rows.Scan(&site, &generation, &server, &stream, &key, &auth); err != nil {
				rows.Close()
				return err
			}
			if site == uuid.Nil || generation <= 0 || server <= 0 || !postmarkEventStream.MatchString(stream) || !hexDigest(key) || !hexDigest(auth) {
				rows.Close()
				return errors.New("Postmark source configuration is invalid")
			}
			lastSite = site
			count++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if count < 128 {
			break
		}
		first = false
	}
	var lastMail uuid.UUID
	var lastAttempt int
	lastSite = uuid.Nil
	first = true
	for {
		query := `SELECT a.site_id,a.mail_id,a.attempt,a.postmark_generation,a.postmark_server_id,a.postmark_stream,a.postmark_recipient_digest,p.generation FROM mail_attempts a LEFT JOIN postmark_event_sources p ON p.site_id=a.site_id WHERE (a.postmark_generation IS NOT NULL OR a.postmark_server_id IS NOT NULL OR a.postmark_stream IS NOT NULL OR a.postmark_recipient_digest IS NOT NULL)`
		var args []any
		if !first {
			query += ` AND (a.site_id>? OR (a.site_id=? AND a.mail_id>?) OR (a.site_id=? AND a.mail_id=? AND a.attempt>?))`
			args = []any{s.id(lastSite), s.id(lastSite), s.id(lastMail), s.id(lastSite), s.id(lastMail), lastAttempt}
		}
		query += ` ORDER BY a.site_id,a.mail_id,a.attempt LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var site, mail uuid.UUID
			var attempt int
			var generation, server, current sql.NullInt64
			var stream, digest sql.NullString
			if err := rows.Scan(&site, &mail, &attempt, &generation, &server, &stream, &digest, &current); err != nil {
				rows.Close()
				return err
			}
			if site == uuid.Nil || mail == uuid.Nil || attempt <= 0 || !generation.Valid || !server.Valid || !stream.Valid || !digest.Valid || !current.Valid || generation.Int64 <= 0 || generation.Int64 > current.Int64 || server.Int64 <= 0 || !postmarkEventStream.MatchString(stream.String) || !hexDigest(digest.String) {
				rows.Close()
				return errors.New("Postmark attempt binding is invalid")
			}
			lastSite, lastMail, lastAttempt = site, mail, attempt
			count++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if count < 128 {
			break
		}
		first = false
	}
	var lastGeneration int64
	var lastTrace string
	lastSite = uuid.Nil
	first = true
	for {
		query := `SELECT site_id,generation,trace_digest,event_id FROM postmark_event_traces`
		var args []any
		if !first {
			query += ` WHERE (site_id>? OR (site_id=? AND generation>?) OR (site_id=? AND generation=? AND trace_digest>?))`
			args = []any{s.id(lastSite), s.id(lastSite), lastGeneration, s.id(lastSite), lastGeneration, lastTrace}
		}
		query += ` ORDER BY site_id,generation,trace_digest LIMIT 128`
		rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var site, event uuid.UUID
			var generation int64
			var trace string
			if err := rows.Scan(&site, &generation, &trace, &event); err != nil {
				rows.Close()
				return err
			}
			if site == uuid.Nil || event == uuid.Nil || generation <= 0 || !hexDigest(trace) {
				rows.Close()
				return errors.New("Postmark event trace is invalid")
			}
			lastSite, lastGeneration, lastTrace = site, generation, trace
			count++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if count < 128 {
			break
		}
		first = false
	}
	return nil
}

// quarantinePostmarkReceiptCollision serializes with correlation under the
// source lock; a later second accepted match invalidates previously matched facts.
func (s *Store) quarantinePostmarkReceiptCollision(ctx context.Context, tx *sql.Tx, m mailRecord, receipt MailReceipt, now time.Time) error {
	if receipt.Provider != "postmark" {
		return nil
	}
	var generation, server sql.NullInt64
	var stream, digest sql.NullString
	err := tx.QueryRowContext(ctx, s.bind(`SELECT postmark_generation,postmark_server_id,postmark_stream,postmark_recipient_digest FROM mail_attempts WHERE site_id=? AND mail_id=? AND attempt=?`), s.id(m.Intent.SiteID), s.id(m.ID), m.Attempts).Scan(&generation, &server, &stream, &digest)
	if err != nil {
		return err
	}
	if !generation.Valid {
		return nil
	}
	if !server.Valid || !stream.Valid || !digest.Valid {
		return ErrConflict
	}
	if _, err := s.postmarkSource(ctx, tx, m.Intent.SiteID, true); err != nil {
		return err
	}
	var count int
	err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM mail_attempts a JOIN mail_intents i ON i.site_id=a.site_id AND i.mail_id=a.mail_id WHERE a.site_id=? AND a.provider='postmark' AND a.provider_receipt=? AND a.outcome='accepted' AND a.postmark_generation=? AND a.postmark_server_id=? AND a.postmark_stream=? AND a.postmark_recipient_digest=? AND i.retain_until>?`), s.id(m.Intent.SiteID), receipt.ID, generation.Int64, server.Int64, stream.String, digest.String, now).Scan(&count)
	if err != nil {
		return err
	}
	if count < 2 {
		return nil
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE postmark_events SET state='ambiguous' WHERE site_id=? AND generation=? AND provider_receipt=? AND recipient_digest=? AND state<>'ambiguous'`), s.id(m.Intent.SiteID), generation.Int64, receipt.ID, digest.String)
	return err
}
