package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
)

const restoreMailBatch = 250

// HoldRestoredMail quarantines snapshot deliveries whose outcome may have
// changed on the source after the backup. It runs once from RestoreIntoEmpty's
// recovery callback, after verification and before the restore is released.
func (s *Store) HoldRestoredMail(ctx context.Context) error {
	if err := s.disarmPostmarkForRestore(ctx); err != nil {
		return err
	}
	for {
		var count int
		err := s.runWrite(ctx, func(tx *sql.Tx) error {
			var phase string
			err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && phase != "restoring") {
				return ErrConflict
			}
			if err != nil {
				return err
			}

			count, err = s.holdRestoredMailBatch(ctx, tx)
			return err
		})
		if err != nil || count < restoreMailBatch {
			return err
		}
	}
}

func (s *Store) holdRestoredMailBatch(ctx context.Context, tx *sql.Tx) (int, error) {
	now, err := s.outboxNow(ctx, tx)
	if err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT site_id,mail_id,state,attempts FROM mail_intents
		WHERE state IN ('queued','leased') ORDER BY state,site_id,mail_id LIMIT ? FOR UPDATE`), restoreMailBatch)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pendingMail struct {
		siteID, mailID uuid.UUID
		state          string
		attempt        int
	}
	var pending []pendingMail
	for rows.Next() {
		var mail pendingMail
		if err := rows.Scan(&mail.siteID, &mail.mailID, &mail.state, &mail.attempt); err != nil {
			return 0, err
		}
		pending = append(pending, mail)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	if len(pending) == 0 {
		return 0, nil
	}
	intents := make([]any, 0, 2*len(pending))
	attempts := make([]any, 0, 3*len(pending))
	for _, mail := range pending {
		siteID, mailID := s.id(mail.siteID), s.id(mail.mailID)
		intents = append(intents, siteID, mailID)
		if mail.state == "leased" {
			attempts = append(attempts, siteID, mailID, mail.attempt)
		}
	}
	if leased := len(attempts) / 3; leased > 0 {
		// The current attempt may already have reached the recipient. Keep its
		// recorded route and close precisely the selected unfinished attempts.
		query := `UPDATE mail_attempts SET finished_at=?,outcome='unknown',outcome_code='restore_snapshot'
			WHERE outcome='started' AND finished_at IS NULL AND (site_id,mail_id,attempt) IN (` +
			strings.Repeat("(?,?,?),", leased-1) + "(?,?,?))"
		if err := s.updateRestoredMailRows(ctx, tx, query, leased, append([]any{now}, attempts...)...); err != nil {
			return 0, err
		}
	}
	query := `UPDATE mail_intents SET state='unknown',outcome_code='restore_snapshot',
		available_at=?,lease_token=NULL,submission_started=false WHERE state IN ('queued','leased') AND (site_id,mail_id) IN (` +
		strings.Repeat("(?,?),", len(pending)-1) + "(?,?))"
	if err := s.updateRestoredMailRows(ctx, tx, query, len(pending), append([]any{now}, intents...)...); err != nil {
		return 0, err
	}
	return len(pending), nil
}

func (s *Store) updateRestoredMailRows(ctx context.Context, tx *sql.Tx, query string, expected int, args ...any) error {
	result, err := tx.ExecContext(ctx, s.bind(query), args...)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != int64(expected) {
		return errors.New("restored mail records changed or have inconsistent attempts")
	}
	return err
}

// VerifyMailState checks the delivery history after a native database restore.
func (s *Store) VerifyMailState(ctx context.Context) error {
	var inconsistent bool
	err := s.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM mail_intents m LEFT JOIN mail_attempts a
			ON a.site_id=m.site_id AND a.mail_id=m.mail_id AND a.attempt=m.attempts
			WHERE m.state='leased' AND (a.attempt IS NULL OR a.outcome<>'started' OR a.finished_at IS NOT NULL))
		OR EXISTS (SELECT 1 FROM mail_attempts a LEFT JOIN mail_intents m
			ON a.site_id=m.site_id AND a.mail_id=m.mail_id
			WHERE m.mail_id IS NULL OR a.attempt<=0 OR a.attempt>m.attempts
				OR (a.outcome='started' AND (a.finished_at IS NOT NULL OR m.state<>'leased' OR a.attempt<>m.attempts))
				OR (a.outcome<>'started' AND a.finished_at IS NULL))
		OR EXISTS (SELECT 1 FROM mail_reconciliations d LEFT JOIN mail_intents m
			ON d.site_id=m.site_id AND d.mail_id=m.mail_id
			WHERE m.mail_id IS NULL OR d.attempt<0 OR d.attempt>m.attempts)`).Scan(&inconsistent)
	if err == nil && inconsistent {
		return errors.New("mail delivery history contains inconsistent attempts or decisions")
	}
	if err != nil {
		return err
	}
	if err := s.verifyMailReceipts(ctx); err != nil {
		return err
	}
	if err := s.VerifyPostmarkState(ctx); err != nil {
		return err
	}
	return s.VerifyMailFailureAlerts(ctx)
}

func (s *Store) verifyMailReceipts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT provider,provider_receipt,outcome FROM mail_attempts WHERE provider IS NOT NULL OR provider_receipt IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var provider, id sql.NullString
		var outcome string
		if err := rows.Scan(&provider, &id, &outcome); err != nil {
			return err
		}
		if !provider.Valid || !id.Valid || provider.String == "" || id.String == "" || outcome != "accepted" || !validMailReceipt(MailReceipt{Provider: provider.String, ID: id.String}) {
			return errors.New("mail delivery history contains invalid provider receipts")
		}
	}
	return rows.Err()
}

func (s *Store) disarmPostmarkForRestore(ctx context.Context) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var phase string
		err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && phase != "restoring") {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE postmark_event_sources SET enabled=false,generation=generation+1 WHERE enabled=true`)
		return err
	})
}
