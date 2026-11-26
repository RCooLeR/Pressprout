package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
)

const mailFailureAlertLease = 45 * time.Second
const maxMailAlertBackoff = 9

// MailFailureAlert contains safe event metadata. A receiver deduplicates the
// same event ID even when a response is lost or an older backup is restored.
type MailFailureAlert struct {
	ID         uuid.UUID `json:"event_id"`
	SiteID     uuid.UUID `json:"site_id"`
	MailID     uuid.UUID `json:"mail_id"`
	Outcome    string    `json:"outcome"`
	Attempt    int       `json:"mail_attempt"`
	DetectedAt time.Time `json:"detected_at"`
}

type MailFailureAlertClaim struct {
	Alert       MailFailureAlert
	LeaseToken  uuid.UUID
	DeliveryTry int
}

func mailFailureAlertID(site, mail uuid.UUID, attempt int) uuid.UUID {
	return uuid.NewSHA1(site, []byte("pressprout:mail-failure:v1:"+mail.String()+":"+strconv.Itoa(attempt)))
}

func (s *Store) recordMailFailureAlert(ctx context.Context, tx *sql.Tx, prior string, m mailRecord) error {
	if prior == m.State || (m.State != "failed" && m.State != "unknown") {
		return nil
	}
	query := `INSERT INTO mail_failure_alerts
		(site_id,mail_id,mail_attempt,event_id,outcome,detected_at,delivery_state,delivery_attempts,available_at)
		VALUES (?,?,?,?,?,?,'ready',0,?)`
	if s.engine == PostgreSQL {
		query += " ON CONFLICT (site_id,mail_id,mail_attempt) DO NOTHING"
	} else {
		query += " ON DUPLICATE KEY UPDATE event_id=mail_failure_alerts.event_id"
	}
	id := mailFailureAlertID(m.Intent.SiteID, m.ID, m.Attempts)
	_, err := tx.ExecContext(ctx, s.bind(query), s.id(m.Intent.SiteID), s.id(m.ID), m.Attempts, s.id(id),
		m.State, m.AvailableAt, m.AvailableAt)
	return err
}

// ClaimMailFailureAlert leases one due event independently of the mail queue.
func (s *Store) ClaimMailFailureAlert(ctx context.Context, site uuid.UUID) (MailFailureAlertClaim, error) {
	if site == uuid.Nil {
		return MailFailureAlertClaim{}, ErrInvalid
	}
	var claim MailFailureAlertClaim
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		claim.Alert.SiteID = site
		err = tx.QueryRowContext(ctx, s.bind(`SELECT event_id,mail_id,outcome,mail_attempt,detected_at,delivery_attempts
			FROM mail_failure_alerts WHERE site_id=? AND delivery_state IN ('ready','leased') AND available_at<=?
			ORDER BY available_at,event_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(site), now).Scan(&claim.Alert.ID, &claim.Alert.MailID,
			&claim.Alert.Outcome, &claim.Alert.Attempt, &claim.Alert.DetectedAt, &claim.DeliveryTry)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		claim.Alert.DetectedAt = claim.Alert.DetectedAt.UTC()
		claim.LeaseToken, err = s.newID()
		if err != nil {
			return err
		}
		// Once the delay reaches its ceiling, preserve the bounded retry stage.
		claim.DeliveryTry = min(claim.DeliveryTry+1, maxMailAlertBackoff)
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_failure_alerts SET delivery_state='leased',
			delivery_attempts=?,available_at=?,lease_token=? WHERE site_id=? AND event_id=?`),
			claim.DeliveryTry, now.Add(mailFailureAlertLease), s.id(claim.LeaseToken), s.id(site), s.id(claim.Alert.ID))
		return err
	})
	if err != nil {
		return MailFailureAlertClaim{}, err
	}
	return claim, nil
}

// FinishMailFailureAlert records the receiver acknowledgement or defers a retry.
func (s *Store) FinishMailFailureAlert(ctx context.Context, claim MailFailureAlertClaim, acknowledged bool) error {
	if claim.Alert.SiteID == uuid.Nil || claim.Alert.ID == uuid.Nil || claim.LeaseToken == uuid.Nil ||
		claim.DeliveryTry < 1 || claim.DeliveryTry > maxMailAlertBackoff {
		return ErrInvalid
	}
	delay := time.Duration(0)
	state := "delivered"
	if !acknowledged {
		state = "ready"
		delay = min(time.Minute<<(claim.DeliveryTry-1), time.Hour)
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE mail_failure_alerts SET delivery_state=?,available_at=?,lease_token=NULL
			WHERE site_id=? AND event_id=? AND delivery_state='leased' AND lease_token=? AND available_at>?`),
			state, now.Add(delay), s.id(claim.Alert.SiteID), s.id(claim.Alert.ID), s.id(claim.LeaseToken), now)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return ErrConflict
		}
		return err
	})
}

// VerifyMailFailureAlerts checks the stable provenance after a native restore.
func (s *Store) VerifyMailFailureAlerts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT a.site_id,a.mail_id,a.event_id,a.mail_attempt,m.attempts,a.delivery_attempts
		FROM mail_failure_alerts a LEFT JOIN mail_intents m ON m.site_id=a.site_id AND m.mail_id=a.mail_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var site, mail, event uuid.UUID
		var attempt, retries int
		var total sql.NullInt64
		if err := rows.Scan(&site, &mail, &event, &attempt, &total, &retries); err != nil {
			return err
		}
		if site == uuid.Nil || mail == uuid.Nil || !total.Valid || attempt < 0 || int64(attempt) > total.Int64 ||
			retries < 0 || retries > maxMailAlertBackoff || event != mailFailureAlertID(site, mail, attempt) {
			return errors.New("invalid retained mail failure alert provenance")
		}
	}
	return rows.Err()
}
