package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	netmail "net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"
)

const (
	mailRetention   = 7 * 24 * time.Hour
	mailLease       = time.Minute
	mailMaxAttempts = 5
)

var mailConnectionKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// ValidMailConnectionKey checks the syntax of a redacted SMTP connection alias.
func ValidMailConnectionKey(key string) bool {
	return mailConnectionKey.MatchString(key)
}

// MailIntent is the minimum payload needed for an idempotent SMTP send.
type MailIntent struct {
	SiteID                                                 uuid.UUID
	Key, From, To, Subject, Body, Locale, Template, Action string
}

// MaxMailBodyBytes bounds the persisted and rendered plain-text message body.
const MaxMailBodyBytes = 64 << 10

// ValidateMailIntent checks an intent without sending or persisting its contents.
func ValidateMailIntent(in MailIntent) error {
	if in.SiteID == uuid.Nil || !mailLine(in.Key, 128) || !ValidMailAddress(in.From) || !ValidMailAddress(in.To) ||
		!mailLine(in.Subject, 512) || !mailLine(in.Action, 64) || !mailLine(in.Template, 64) ||
		len(in.Body) == 0 || len(in.Body) > MaxMailBodyBytes || !utf8.ValidString(in.Body) ||
		strings.ContainsRune(in.Body, 0) || !mailLine(in.Locale, 35) {
		return ErrInvalid
	}
	if tag, err := language.Parse(in.Locale); err != nil || tag == language.Und {
		return ErrInvalid
	}
	return nil
}

func mailLine(value string, limit int) bool {
	return len(value) > 0 && len(value) <= limit && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) == -1
}

// ValidMailAddress checks for a bare ASCII SMTP mailbox.
func ValidMailAddress(value string) bool {
	if !mailLine(value, 254) || strings.IndexFunc(value, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		return false
	}
	address, err := netmail.ParseAddress(value)
	return err == nil && address.Name == "" && address.Address == value
}

// MailStatus exposes queue and outcome state without message contents.
type MailStatus struct {
	ID          uuid.UUID `json:"mail_id"`
	State       string    `json:"state"`
	Attempts    int       `json:"attempts"`
	Code        string    `json:"outcome_code,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	AvailableAt time.Time `json:"available_at"`
	RetainUntil time.Time `json:"retain_until"`
}

// MailPage contains redacted mail statuses and a cursor for the next page.
type MailPage struct {
	Items []MailStatus `json:"items"`
	Next  string       `json:"next,omitempty"`
}

// MailClaim supplies the sensitive message data to the transport only.
type MailClaim struct {
	MailStatus
	Intent        MailIntent `json:"-"`
	Token         uuid.UUID  `json:"-"`
	ConnectionKey string     `json:"-"`
}

// MailReceipt is an internal provider acknowledgement, never returned as raw API data.
type MailReceipt struct {
	Provider string `json:"-"`
	ID       string `json:"-"`
}

func validMailReceipt(receipt MailReceipt) bool {
	if receipt.Provider == "" && receipt.ID == "" {
		return true
	}
	if len(receipt.ID) == 0 || len(receipt.ID) > 256 {
		return false
	}
	for _, c := range receipt.ID {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	switch receipt.Provider {
	case "ses", "mailgun", "sendgrid":
		return true
	case "postmark":
		id, err := uuid.Parse(receipt.ID)
		return err == nil && id != uuid.Nil && id.String() == receipt.ID
	default:
		return false
	}
}

// MailAttempt is a redacted durable outcome for one transport attempt.
type MailAttempt struct {
	Number           int        `json:"number"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
	Outcome          string     `json:"outcome"`
	Code             string     `json:"outcome_code,omitempty"`
	ConnectionKey    string     `json:"connection_key,omitempty"`
	Provider         string     `json:"provider,omitempty"`
	ReceiptAvailable bool       `json:"receipt_available,omitempty"`
}

type mailRecord struct {
	MailClaim
	fingerprint       string
	retryBase         int
	submissionStarted bool
}

const mailColumns = `mail_id,site_id,state,attempts,outcome_code,created_at,available_at,retain_until,
	sender,recipient,subject,message_body,locale,template_version,initiating_action,lease_token,
	fingerprint,retry_base,submission_started`

func readMail(row *sql.Row) (mailRecord, error) {
	var m mailRecord
	var token uuid.NullUUID
	err := row.Scan(&m.ID, &m.Intent.SiteID, &m.State, &m.Attempts, &m.Code, &m.CreatedAt, &m.AvailableAt, &m.RetainUntil,
		&m.Intent.From, &m.Intent.To, &m.Intent.Subject, &m.Intent.Body, &m.Intent.Locale, &m.Intent.Template, &m.Intent.Action, &token,
		&m.fingerprint, &m.retryBase, &m.submissionStarted)
	if errors.Is(err, sql.ErrNoRows) {
		return mailRecord{}, ErrNotFound
	}
	m.Token = token.UUID
	m.CreatedAt, m.AvailableAt, m.RetainUntil = m.CreatedAt.UTC(), m.AvailableAt.UTC(), m.RetainUntil.UTC()
	return m, err
}

// EnqueueMail creates an intent, or returns the existing outcome for the same
// site, key and message. A different payload for the same key is a conflict.
func (s *Store) EnqueueMail(ctx context.Context, in MailIntent) (MailStatus, error) {
	var status MailStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var err error
		status, err = s.enqueueMailTx(ctx, tx, in)
		return err
	})
	return status, err
}

// enqueueMailTx lets a submission and its notification commit together. A
// retry can recover one mail intent even after its message body is erased.
func (s *Store) enqueueMailTx(ctx context.Context, tx *sql.Tx, in MailIntent) (MailStatus, error) {
	if err := ValidateMailIntent(in); err != nil {
		return MailStatus{}, err
	}
	id, err := s.newID()
	if err != nil {
		return MailStatus{}, err
	}
	key := sha256.Sum256([]byte(in.Key))
	payload, err := json.Marshal(in)
	if err != nil {
		return MailStatus{}, err
	}
	digest := sha256.Sum256(payload)
	// Keep the digest so a replay can be compared after message data is erased.
	keyDigest, fingerprint := hex.EncodeToString(key[:]), hex.EncodeToString(digest[:])
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return MailStatus{}, err
	}
	args := []any{s.id(in.SiteID), s.id(id), keyDigest, fingerprint,
		in.From, in.To, in.Subject, in.Body, in.Locale, in.Template, in.Action, now, now.Add(mailRetention), now}
	// The recipient digest is named only when the store has a search key, so
	// a store without one also queues into a schema from before version 251.
	digestColumn, digestValue := "", ""
	if digest := s.recipientDigest(in.SiteID, in.To); digest != nil {
		digestColumn, digestValue = ",recipient_digest", ",?"
		args = append(args, digest)
	}
	insert := `INSERT INTO mail_intents(site_id,mail_id,key_digest,fingerprint,sender,recipient,subject,message_body,
		locale,template_version,initiating_action,created_at,retain_until,available_at,state,attempts,
		retry_base,submission_started,outcome_code` + digestColumn + `) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,'queued',0,0,false,''` + digestValue + `)`
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT(site_id,key_digest) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE attempts=attempts"
	}
	if _, err = tx.ExecContext(ctx, s.bind(insert), args...); err != nil {
		return MailStatus{}, err
	}
	m, err := readMail(tx.QueryRowContext(ctx, s.bind("SELECT "+mailColumns+" FROM mail_intents WHERE site_id=? AND key_digest=?"),
		s.id(in.SiteID), keyDigest))
	if err != nil {
		return MailStatus{}, err
	}
	if m.fingerprint != fingerprint {
		return MailStatus{}, ErrConflict
	}
	return m.MailStatus, nil
}

// ListMail returns redacted mail statuses for one site, newest ID first.
// A nonzero after value excludes that ID and all newer IDs.
func (s *Store) ListMail(ctx context.Context, siteID uuid.UUID, state string, after uuid.UUID, limit int) (MailPage, error) {
	if siteID == uuid.Nil || limit < 1 || limit > 100 {
		return MailPage{}, ErrInvalid
	}
	switch state {
	case "", "queued", "leased", "unknown", "accepted", "failed":
	default:
		return MailPage{}, ErrInvalid
	}
	table := "mail_intents"
	if state != "" && (s.engine == MySQL || s.engine == MariaDB) {
		// Keep filtered pages bounded when matching mail IDs are far apart.
		table += " FORCE INDEX (mail_intents_state_listing)"
	}
	query := `SELECT mail_id,state,attempts,outcome_code,created_at,available_at,retain_until FROM ` +
		table + " WHERE site_id=?"
	args := []any{s.id(siteID)}
	if state != "" {
		query += " AND state=?"
		args = append(args, state)
	}
	if after != uuid.Nil {
		query += " AND mail_id<?"
		args = append(args, s.id(after))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query+" ORDER BY mail_id DESC LIMIT ?"), append(args, limit+1)...)
	if err != nil {
		return MailPage{}, err
	}
	defer rows.Close()
	page := MailPage{Items: make([]MailStatus, 0, limit)}
	for rows.Next() {
		if len(page.Items) == limit {
			page.Next = page.Items[limit-1].ID.String()
			break
		}
		var m MailStatus
		if err := rows.Scan(&m.ID, &m.State, &m.Attempts, &m.Code, &m.CreatedAt, &m.AvailableAt, &m.RetainUntil); err != nil {
			return MailPage{}, err
		}
		m.CreatedAt, m.AvailableAt, m.RetainUntil = m.CreatedAt.UTC(), m.AvailableAt.UTC(), m.RetainUntil.UTC()
		page.Items = append(page.Items, m)
	}
	return page, rows.Err()
}

// MailStatus reads an intent and its recent redacted attempt history.
func (s *Store) MailStatus(ctx context.Context, siteID, mailID uuid.UUID) (MailStatus, []MailAttempt, error) {
	return s.readMailStatus(ctx, s.db, siteID, mailID)
}

type mailQueryer interface {
	rowQueryer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) readMailStatus(ctx context.Context, q mailQueryer, siteID, mailID uuid.UUID) (MailStatus, []MailAttempt, error) {
	var m MailStatus
	m.ID = mailID
	err := q.QueryRowContext(ctx, s.bind(`SELECT state,attempts,outcome_code,created_at,available_at,retain_until
		FROM mail_intents WHERE site_id=? AND mail_id=?`), s.id(siteID), s.id(mailID)).
		Scan(&m.State, &m.Attempts, &m.Code, &m.CreatedAt, &m.AvailableAt, &m.RetainUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return MailStatus{}, nil, ErrNotFound
	}
	if err != nil {
		return MailStatus{}, nil, err
	}
	rows, err := q.QueryContext(ctx, s.bind(`SELECT attempt,started_at,finished_at,outcome,outcome_code,connection_key FROM mail_attempts
		WHERE site_id=? AND mail_id=? ORDER BY attempt DESC LIMIT 20`), s.id(siteID), s.id(mailID))
	if err != nil {
		return MailStatus{}, nil, err
	}
	defer rows.Close()
	attempts := make([]MailAttempt, 0)
	for rows.Next() {
		var attempt MailAttempt
		var key sql.NullString
		if err = rows.Scan(&attempt.Number, &attempt.StartedAt, &attempt.FinishedAt, &attempt.Outcome, &attempt.Code, &key); err != nil {
			return MailStatus{}, nil, err
		}
		attempt.ConnectionKey = key.String
		attempts = append(attempts, attempt)
	}
	return m, attempts, rows.Err()
}

// ClaimMail leases one due message, or records an expired lease's durable
// disposition without making a second attempt. A nonzero mailID restricts work
// to that message.
func (s *Store) ClaimMail(ctx context.Context, siteID, mailID uuid.UUID) (MailClaim, error) {
	return s.ClaimMailWithRoute(ctx, siteID, mailID, nil)
}

// ClaimMailWithRoute selects and records a connection alias when starting an
// attempt. The selector must be pure because the transaction can be retried.
// A nil selector keeps legacy attempts without a connection alias.
func (s *Store) ClaimMailWithRoute(ctx context.Context, siteID, mailID uuid.UUID, selectRoute func(sender string, attemptInCycle int) string) (MailClaim, error) {
	if siteID == uuid.Nil {
		return MailClaim{}, ErrInvalid
	}
	var claim MailClaim
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		filter := ""
		args := []any{s.id(siteID), now, now}
		if mailID != uuid.Nil {
			filter = " AND mail_id=?"
			args = append(args, s.id(mailID))
		}
		// Unknown and failed messages keep their data for an operator resend
		// until retain_until; a claim then drops it.
		m, err := readMail(tx.QueryRowContext(ctx, s.bind("SELECT "+mailColumns+`
			FROM mail_intents WHERE site_id=? AND ((state IN ('queued','leased') AND available_at<=?)
				OR (state IN ('unknown','failed') AND retain_until<=? AND message_body<>''))`+filter+
			" ORDER BY available_at,mail_id LIMIT 1 FOR UPDATE SKIP LOCKED"), args...))
		if err != nil {
			return err
		}
		prior := m.State
		if err = s.prepareMailClaim(ctx, tx, &m, now, selectRoute); err != nil {
			return err
		}
		if err = s.writeMail(ctx, tx, m); err != nil {
			return err
		}
		if err = s.recordMailFailureAlert(ctx, tx, prior, m); err != nil {
			return err
		}
		claim = m.MailClaim
		return nil
	})
	return claim, err
}

func (s *Store) prepareMailClaim(ctx context.Context, tx *sql.Tx, m *mailRecord, now time.Time, selectRoute func(string, int) string) error {
	switch {
	case m.State == "unknown" || m.State == "failed":
		m.dropMessage()
	case m.State == "leased":
		outcome := "transient"
		if m.submissionStarted {
			// A crash after the durable marker could have happened after the
			// remote server accepted the message. Quarantine it for review.
			outcome = "unknown"
			s.resolveMail(m, outcome, "lease_after_data", now)
		} else {
			s.resolveMail(m, outcome, "lease_before_data", now)
		}
		return s.finishMailAttempt(ctx, tx, *m, outcome, now)
	case !m.RetainUntil.After(now):
		s.resolveMail(m, "failed", "retention_expired", now)
	default:
		token, err := s.newID()
		if err != nil {
			return err
		}
		m.State, m.Code, m.Token, m.AvailableAt = "leased", "", token, now.Add(mailLease)
		m.Attempts++
		var key sql.NullString
		if selectRoute != nil {
			m.ConnectionKey = selectRoute(m.Intent.From, m.Attempts-m.retryBase)
			if !ValidMailConnectionKey(m.ConnectionKey) {
				return ErrInvalid
			}
			key = sql.NullString{String: m.ConnectionKey, Valid: true}
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO mail_attempts(site_id,mail_id,attempt,started_at,outcome,outcome_code,connection_key)
			VALUES (?,?,?,?,'started','',?)`), s.id(m.Intent.SiteID), s.id(m.ID), m.Attempts, now, key)
		return err
	}
	return nil
}

func (m *mailRecord) dropMessage() {
	m.Intent.From, m.Intent.To, m.Intent.Subject, m.Intent.Body = "", "", "", ""
}

func (s *Store) resolveMail(m *mailRecord, outcome, code string, now time.Time) {
	m.State, m.Code, m.AvailableAt = outcome, code, now
	m.Token, m.submissionStarted = uuid.Nil, false
	if outcome == "transient" {
		m.State = "failed"
		if count := m.Attempts - m.retryBase; count > 0 && count < mailMaxAttempts && m.RetainUntil.After(now) {
			m.State, m.AvailableAt = "queued", now.Add(15*time.Second<<(count-1))
		}
	}
	// A failed message keeps its data until retain_until so an operator can
	// resend it; an accepted one settles at once. Only the recipient digest
	// (when the server has a search key) stays for the retention window.
	if m.State == "accepted" || !m.RetainUntil.After(now) {
		m.dropMessage()
	}
}

func (s *Store) writeMail(ctx context.Context, tx *sql.Tx, m mailRecord) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_intents SET state=?,attempts=?,retry_base=?,available_at=?,
		lease_token=?,submission_started=?,outcome_code=?,sender=?,recipient=?,subject=?,message_body=?
		WHERE site_id=? AND mail_id=?`), m.State, m.Attempts, m.retryBase, m.AvailableAt, s.nullableID(m.Token),
		m.submissionStarted, m.Code, m.Intent.From, m.Intent.To, m.Intent.Subject, m.Intent.Body, s.id(m.Intent.SiteID), s.id(m.ID))
	return err
}

func (s *Store) finishMailAttempt(ctx context.Context, tx *sql.Tx, m mailRecord, outcome string, now time.Time) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET finished_at=?,outcome=?,outcome_code=?
		WHERE site_id=? AND mail_id=? AND attempt=?`), now, outcome, m.Code, s.id(m.Intent.SiteID), s.id(m.ID), m.Attempts)
	return err
}

// BeginMailSubmission records that a final SMTP reply may become unknowable.
// The transport calls this before it writes the DATA terminator.
func (s *Store) BeginMailSubmission(ctx context.Context, claim MailClaim) error {
	_, err := s.changeMailClaim(ctx, claim, func(_ *sql.Tx, m *mailRecord, now time.Time) error {
		if m.submissionStarted || !m.RetainUntil.After(now) {
			return ErrConflict
		}
		m.submissionStarted = true
		return nil
	})
	return err
}

// FinishMail applies a definitive transport result or a recorded uncertainty.
func (s *Store) FinishMail(ctx context.Context, claim MailClaim, outcome, code string) (MailStatus, error) {
	return s.FinishMailWithReceipt(ctx, claim, outcome, code, MailReceipt{})
}

// FinishMailWithReceipt atomically records a validated acceptance receipt with the attempt.
// A receipt is private correlation data and may only accompany an accepted outcome.
func (s *Store) FinishMailWithReceipt(ctx context.Context, claim MailClaim, outcome, code string, receipt MailReceipt) (MailStatus, error) {
	if !validMailReceipt(receipt) || (receipt.Provider != "" && outcome != "accepted") {
		return MailStatus{}, ErrInvalid
	}
	if (outcome != "accepted" && outcome != "failed" && outcome != "transient" && outcome != "unknown") ||
		len(code) > 32 || !outboxKey.MatchString(code) {
		return MailStatus{}, ErrInvalid
	}
	return s.changeMailClaim(ctx, claim, func(tx *sql.Tx, m *mailRecord, now time.Time) error {
		if (outcome == "accepted" || outcome == "unknown") && !m.submissionStarted {
			return ErrConflict
		}
		s.resolveMail(m, outcome, code, now)
		if err := s.finishMailAttempt(ctx, tx, *m, outcome, now); err != nil {
			return err
		}
		if receipt.Provider != "" {
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET provider=?,provider_receipt=? WHERE site_id=? AND mail_id=? AND attempt=?`),
				receipt.Provider, receipt.ID, s.id(m.Intent.SiteID), s.id(m.ID), m.Attempts)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count != 1 {
				return ErrConflict
			}
			return s.quarantinePostmarkReceiptCollision(ctx, tx, *m, receipt, now)
		}
		return nil
	})
}

func (s *Store) changeMailClaim(ctx context.Context, claim MailClaim, change func(*sql.Tx, *mailRecord, time.Time) error) (MailStatus, error) {
	var status MailStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		m, err := s.lockMail(ctx, tx, claim.Intent.SiteID, claim.ID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if m.State != "leased" || m.Token != claim.Token || !m.AvailableAt.After(now) {
			return ErrConflict
		}
		if err = change(tx, &m, now); err != nil {
			return err
		}
		if err = s.writeMail(ctx, tx, m); err != nil {
			return err
		}
		if err = s.recordMailFailureAlert(ctx, tx, "leased", m); err != nil {
			return err
		}
		status = m.MailStatus
		return nil
	})
	return status, err
}

func (s *Store) lockMail(ctx context.Context, tx *sql.Tx, siteID, mailID uuid.UUID) (mailRecord, error) {
	return readMail(tx.QueryRowContext(ctx, s.bind("SELECT "+mailColumns+
		" FROM mail_intents WHERE site_id=? AND mail_id=? FOR UPDATE"), s.id(siteID), s.id(mailID)))
}

// ReconcileMail resolves an uncertain send. Resend is possible during the
// retention window and must be authorized with acknowledgment of duplication.
func (s *Store) ReconcileMail(ctx context.Context, siteID, mailID uuid.UUID, resolution string, acceptDuplicate bool) (MailStatus, error) {
	return s.reconcileMail(ctx, siteID, mailID, uuid.Nil, nil, resolution, acceptDuplicate)
}

// ReconcileMailAttempt also checks the attempt count the operator reviewed.
func (s *Store) ReconcileMailAttempt(ctx context.Context, siteID, mailID uuid.UUID, expected int, resolution string, acceptDuplicate bool) (MailStatus, error) {
	return s.ReconcileMailAs(ctx, siteID, mailID, uuid.Nil, expected, resolution, acceptDuplicate)
}

// ReconcileMailAs checks the reviewed attempt count and records the operator.
// A nil actor ID represents a local operator.
func (s *Store) ReconcileMailAs(ctx context.Context, siteID, mailID, actorID uuid.UUID, expected int, resolution string, acceptDuplicate bool) (MailStatus, error) {
	if expected < 0 {
		return MailStatus{}, ErrInvalid
	}
	return s.reconcileMail(ctx, siteID, mailID, actorID, &expected, resolution, acceptDuplicate)
}

func (s *Store) reconcileMail(ctx context.Context, siteID, mailID, actorID uuid.UUID, expected *int, resolution string, acceptDuplicate bool) (MailStatus, error) {
	if resolution != "accepted" && resolution != "failed" && (resolution != "resend" || !acceptDuplicate) {
		return MailStatus{}, ErrInvalid
	}
	var status MailStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		m, err := s.lockMail(ctx, tx, siteID, mailID)
		if err != nil {
			return err
		}
		if m.State != "unknown" || (expected != nil && m.Attempts != *expected) {
			return ErrConflict
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if resolution == "resend" {
			if !m.RetainUntil.After(now) || m.Intent.Body == "" {
				return ErrConflict
			}
			// Start a fresh retry budget while preserving prior attempts and
			// the Message-ID used on the first delivery.
			m.State, m.Code, m.AvailableAt, m.retryBase = "queued", "operator_resend", now, m.Attempts
		} else {
			s.resolveMail(&m, resolution, "operator_reconciled", now)
		}
		if err = s.writeMail(ctx, tx, m); err != nil {
			return err
		}
		if err = s.recordMailDecision(ctx, tx, siteID, mailID, actorID, m.Attempts, resolution, now); err != nil {
			return err
		}
		status = m.MailStatus
		return nil
	})
	return status, err
}
