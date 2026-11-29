package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MailLogFilter narrows the desk's mail log. Query matches a mail ID exactly
// or an outcome code such as smtp_550; the log never searches addresses,
// subjects or message text.
type MailLogFilter struct {
	State, Action, Query string
	// Recipient finds messages to one address through its keyed digest, for
	// messages queued within the retention window by a process with the
	// server's mail search key. The address is never stored or returned.
	Recipient string
	After     uuid.UUID
	Limit     int
}

// MailLogItem is a redacted status with the notification that queued it.
type MailLogItem struct {
	MailStatus
	MailNotice
}

// MailNotice names a message's notification without its contents.
type MailNotice struct {
	Action   string `json:"action"`
	Template string `json:"template"`
	Locale   string `json:"locale"`
}

// MailLogPage is one page of the mail log, newest first.
type MailLogPage struct {
	Items []MailLogItem `json:"items"`
	Next  string        `json:"next,omitempty"`
}

// ListMailLog returns redacted statuses with their notification, newest ID first.
func (s *Store) ListMailLog(ctx context.Context, siteID uuid.UUID, filter MailLogFilter) (MailLogPage, error) {
	if siteID == uuid.Nil || filter.Limit < 1 || filter.Limit > 100 || len(filter.Action) > 64 || len(filter.Query) > 64 || len(filter.Recipient) > 254 {
		return MailLogPage{}, ErrInvalid
	}
	switch filter.State {
	case "", "queued", "leased", "unknown", "accepted", "failed":
	default:
		return MailLogPage{}, ErrInvalid
	}
	page := MailLogPage{Items: make([]MailLogItem, 0, filter.Limit)}
	query, args := `WHERE site_id=?`, []any{s.id(siteID)}
	if filter.State != "" {
		query += " AND state=?"
		args = append(args, filter.State)
	}
	if filter.Action != "" {
		query += " AND initiating_action=?"
		args = append(args, filter.Action)
	}
	if search := strings.ToLower(strings.TrimSpace(filter.Query)); search != "" {
		if id, err := uuid.Parse(search); err == nil {
			query += " AND mail_id=?"
			args = append(args, s.id(id))
		} else if len(search) <= 32 && outboxKey.MatchString(search) {
			query += " AND outcome_code=?"
			args = append(args, search)
		} else {
			return page, nil
		}
	}
	if filter.Recipient != "" {
		key := s.mailSearchKey.Load()
		if key == nil {
			return MailLogPage{}, ErrMailSearchUnavailable
		}
		if !ValidMailAddress(strings.TrimSpace(filter.Recipient)) && !ValidMailAddress(NormalizeMailRecipient(filter.Recipient)) {
			return MailLogPage{}, ErrInvalid
		}
		query += " AND recipient_digest=? AND retain_until>?"
		args = append(args, key.Digest(siteID, filter.Recipient), s.now().UTC())
	}
	if filter.After != uuid.Nil {
		query += " AND mail_id<?"
		args = append(args, s.id(filter.After))
	}
	table := "mail_intents"
	if filter.State != "" && filter.Action == "" && filter.Query == "" && filter.Recipient == "" && (s.engine == MySQL || s.engine == MariaDB) {
		// As in ListMail: keep filtered pages bounded when matches are far apart.
		table += " FORCE INDEX (mail_intents_state_listing)"
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT mail_id,state,attempts,outcome_code,created_at,available_at,retain_until,
		initiating_action,template_version,locale FROM `+table+" "+query+" ORDER BY mail_id DESC LIMIT ?"), append(args, filter.Limit+1)...)
	if err != nil {
		return MailLogPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == filter.Limit {
			page.Next = page.Items[filter.Limit-1].ID.String()
			break
		}
		var m MailLogItem
		if err := rows.Scan(&m.ID, &m.State, &m.Attempts, &m.Code, &m.CreatedAt, &m.AvailableAt, &m.RetainUntil,
			&m.Action, &m.Template, &m.Locale); err != nil {
			return MailLogPage{}, err
		}
		m.CreatedAt, m.AvailableAt, m.RetainUntil = m.CreatedAt.UTC(), m.AvailableAt.UTC(), m.RetainUntil.UTC()
		page.Items = append(page.Items, m)
	}
	return page, rows.Err()
}

// MailHealth summarizes the queue and each connection's recent attempts.
type MailHealth struct {
	CheckedAt time.Time      `json:"checked_at"`
	Counts    map[string]int `json:"counts"`
	// OldestDueAt is when the longest-waiting due message became due.
	OldestDueAt *time.Time `json:"oldest_due_at,omitempty"`
	// Since is the start of the attempt window, the queue's retention.
	Since       time.Time              `json:"since"`
	Connections []MailConnectionHealth `json:"connections"`
	Workers     []MailWorkerReport     `json:"workers"`
	// AddressSearch says this server records and searches recipient digests.
	AddressSearch bool `json:"address_search"`
}

// MailConnectionHealth counts one connection's attempts since MailHealth.Since.
// Key is empty for attempts made with the individual SMTP settings.
type MailConnectionHealth struct {
	Key           string         `json:"key"`
	Outcomes      map[string]int `json:"outcomes"`
	LastAttemptAt time.Time      `json:"last_attempt_at"`
	LastOutcome   string         `json:"last_outcome"`
	LastCode      string         `json:"last_code,omitempty"`
}

// MailWorkerReport is the configuration a worker last reported.
type MailWorkerReport struct {
	WorkerID   uuid.UUID       `json:"worker_id"`
	StartedAt  time.Time       `json:"started_at"`
	ReportedAt time.Time       `json:"reported_at"`
	Transport  json.RawMessage `json:"transport"`
}

const (
	maxMailWorkerReport = 16 << 10
	mailWorkerRetention = mailRetention
)

// MailHealth reads queue counts, connection outcomes over the retention
// window and the workers that reported within it.
func (s *Store) MailHealth(ctx context.Context, siteID uuid.UUID) (MailHealth, error) {
	if siteID == uuid.Nil {
		return MailHealth{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return MailHealth{}, err
	}
	defer tx.Rollback()
	var health MailHealth
	if err = tx.QueryRowContext(ctx, "SELECT "+s.databaseClock()).Scan(&health.CheckedAt); err != nil {
		return MailHealth{}, err
	}
	health.CheckedAt = health.CheckedAt.UTC().Truncate(time.Microsecond)
	health.Since = health.CheckedAt.Add(-mailRetention)
	health.Counts = map[string]int{"queued": 0, "leased": 0, "accepted": 0, "failed": 0, "unknown": 0}
	health.AddressSearch = s.MailSearchAvailable()
	site := s.id(siteID)
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT state,COUNT(*) FROM mail_intents WHERE site_id=? GROUP BY state`), site)
	if err != nil {
		return MailHealth{}, err
	}
	for rows.Next() {
		var state string
		var count int
		if err = rows.Scan(&state, &count); err != nil {
			rows.Close()
			return MailHealth{}, err
		}
		health.Counts[state] = count
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return MailHealth{}, err
	}
	var oldest sql.NullTime
	if err = tx.QueryRowContext(ctx, s.bind(`SELECT MIN(available_at) FROM mail_intents WHERE site_id=? AND state='queued' AND available_at<=?`),
		site, health.CheckedAt).Scan(&oldest); err != nil {
		return MailHealth{}, err
	}
	if oldest.Valid {
		due := oldest.Time.UTC()
		health.OldestDueAt = &due
	}
	if health.Connections, err = s.mailConnectionHealth(ctx, tx, site, health.Since); err != nil {
		return MailHealth{}, err
	}
	if health.Workers, err = s.mailWorkers(ctx, tx, site, health.Since); err != nil {
		return MailHealth{}, err
	}
	return health, tx.Commit()
}

func (s *Store) mailConnectionHealth(ctx context.Context, tx *sql.Tx, site any, since time.Time) ([]MailConnectionHealth, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT COALESCE(connection_key,''),outcome,COUNT(*),MAX(started_at) FROM mail_attempts
		WHERE site_id=? AND started_at>=? GROUP BY COALESCE(connection_key,''),outcome ORDER BY 1,2`), site, since)
	if err != nil {
		return nil, err
	}
	connections := make([]MailConnectionHealth, 0)
	index := map[string]int{}
	for rows.Next() {
		var key, outcome string
		var count int
		var latest time.Time
		if err = rows.Scan(&key, &outcome, &count, &latest); err != nil {
			rows.Close()
			return nil, err
		}
		i, seen := index[key]
		if !seen {
			i = len(connections)
			index[key] = i
			connections = append(connections, MailConnectionHealth{Key: key, Outcomes: map[string]int{}})
		}
		connections[i].Outcomes[outcome] = count
		if latest = latest.UTC(); latest.After(connections[i].LastAttemptAt) {
			connections[i].LastAttemptAt = latest
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range connections {
		key := connections[i].Key
		filter, args := "connection_key IS NULL", []any{site, since}
		if key != "" {
			filter = "connection_key=?"
			args = append(args, key)
		}
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT outcome,outcome_code FROM mail_attempts WHERE site_id=? AND started_at>=? AND `+filter+
			` ORDER BY started_at DESC,mail_id DESC,attempt DESC LIMIT 1`), args...).Scan(&connections[i].LastOutcome, &connections[i].LastCode); err != nil {
			return nil, err
		}
	}
	return connections, nil
}

func (s *Store) mailWorkers(ctx context.Context, tx *sql.Tx, site any, since time.Time) ([]MailWorkerReport, error) {
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT worker_id,started_at,reported_at,transport FROM mail_worker_reports
		WHERE site_id=? AND reported_at>=? ORDER BY reported_at DESC,worker_id LIMIT 20`), site, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workers := make([]MailWorkerReport, 0)
	for rows.Next() {
		var w MailWorkerReport
		var transport string
		if err = rows.Scan(&w.WorkerID, &w.StartedAt, &w.ReportedAt, &transport); err != nil {
			return nil, err
		}
		w.StartedAt, w.ReportedAt, w.Transport = w.StartedAt.UTC(), w.ReportedAt.UTC(), json.RawMessage(transport)
		workers = append(workers, w)
	}
	return workers, rows.Err()
}

// ReportMailWorker records a worker's redacted transport description (a JSON
// object) at database time and forgets reports older than the queue's retention.
func (s *Store) ReportMailWorker(ctx context.Context, siteID, workerID uuid.UUID, startedAt time.Time, transport []byte) error {
	var object map[string]json.RawMessage
	if siteID == uuid.Nil || workerID == uuid.Nil || startedAt.IsZero() || len(transport) > maxMailWorkerReport ||
		json.Unmarshal(transport, &object) != nil || object == nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		site, worker := s.id(siteID), s.id(workerID)
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM mail_worker_reports WHERE site_id=? AND reported_at<?`), site, now.Add(-mailWorkerRetention)); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_worker_reports SET reported_at=?,transport=? WHERE site_id=? AND worker_id=?`),
			now, string(transport), site, worker)
		if err != nil {
			return err
		}
		// MySQL counts only changed rows; reported_at always changes.
		if count, err := result.RowsAffected(); err != nil || count == 1 {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO mail_worker_reports(site_id,worker_id,started_at,reported_at,transport) VALUES (?,?,?,?,?)`),
			site, worker, startedAt.UTC().Truncate(time.Microsecond), now, string(transport))
		if uniqueViolation(err) {
			return ErrConflict
		}
		return err
	})
}
