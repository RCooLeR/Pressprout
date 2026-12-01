package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// pruneMailReceipts clears at most 128 attempt receipts while holding the parent
// intent lock first, matching delivery's lock order. It requests another pass
// whenever it made progress so additional expired parents are not stranded.
func (s *Store) pruneMailReceipts(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, now time.Time) (bool, error) {
	var mailID uuid.UUID
	err := tx.QueryRowContext(ctx, s.bind(`SELECT m.mail_id FROM mail_intents m WHERE m.site_id=? AND m.retain_until<=?
        AND EXISTS (SELECT 1 FROM mail_attempts a WHERE a.site_id=m.site_id AND a.mail_id=m.mail_id AND (a.provider_receipt IS NOT NULL OR a.postmark_generation IS NOT NULL))
        ORDER BY m.mail_id LIMIT 1 FOR UPDATE SKIP LOCKED`), s.id(siteID), now).Scan(&mailID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT attempt FROM mail_attempts WHERE site_id=? AND mail_id=? AND (provider_receipt IS NOT NULL OR postmark_generation IS NOT NULL)
        ORDER BY attempt LIMIT 128 FOR UPDATE`), s.id(siteID), s.id(mailID))
	if err != nil {
		return false, err
	}
	var attempts []any
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return false, err
		}
		attempts = append(attempts, n)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, err
	}
	if len(attempts) == 0 {
		return false, nil
	}
	args := append([]any{s.id(siteID), s.id(mailID)}, attempts...)
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_attempts SET provider=NULL,provider_receipt=NULL,postmark_generation=NULL,postmark_server_id=NULL,postmark_stream=NULL,postmark_recipient_digest=NULL WHERE site_id=? AND mail_id=? AND attempt IN (?`+strings.Repeat(",?", len(attempts)-1)+`)`), args...)
	return err == nil, err
}
