package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrMailSearchUnavailable means the server has no mail search key, so it
// neither records recipient digests nor searches by address.
var ErrMailSearchUnavailable = errors.New("mail search by address is not configured")

// MailSearchKey derives the keyed digest of a recipient address that lets an
// operator find a message by address. Only the digest is kept beside the
// status, and only for the queue's retention window; the address itself is
// dropped when the message settles. Without the key a digest reveals nothing
// about the address, even for common addresses.
type MailSearchKey struct {
	key [32]byte
}

// NewMailSearchKey wraps 32 random bytes from the server's key file.
func NewMailSearchKey(raw [32]byte) *MailSearchKey {
	return &MailSearchKey{key: raw}
}

// NormalizeMailRecipient is the form of an address that the digest covers:
// trimmed and lower-cased, so a search matches however the address was typed.
func NormalizeMailRecipient(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

// Digest returns the hexadecimal HMAC-SHA256 of a site's normalized address.
func (k *MailSearchKey) Digest(site uuid.UUID, address string) string {
	mac := hmac.New(sha256.New, k.key[:])
	mac.Write([]byte("pressprout-mail-recipient-v1\x00"))
	mac.Write([]byte(site.String()))
	mac.Write([]byte{0})
	mac.Write([]byte(NormalizeMailRecipient(address)))
	return hex.EncodeToString(mac.Sum(nil))
}

// UseMailSearchKey makes this store record recipient digests for new mail and
// accept searches by address. Every process that queues mail (serve, worker,
// the mail commands) should use the same key, or its messages cannot be found.
func (s *Store) UseMailSearchKey(key *MailSearchKey) {
	s.mailSearchKey.Store(key)
}

// MailSearchAvailable reports whether this store can search mail by address.
func (s *Store) MailSearchAvailable() bool {
	return s.mailSearchKey.Load() != nil
}

func (s *Store) recipientDigest(site uuid.UUID, address string) any {
	key := s.mailSearchKey.Load()
	if key == nil || address == "" {
		return nil
	}
	return key.Digest(site, address)
}

// ResendFailedMail queues a failed message again while its body is retained
// (until retain_until). An attempt the relay refused may still have reached
// the recipient by another path, so the operator must accept a duplicate. The
// expected attempt count is the one the operator reviewed; the decision is
// recorded with the operator, nil for a local command.
func (s *Store) ResendFailedMail(ctx context.Context, siteID, mailID, actorID uuid.UUID, expected int, acceptDuplicate bool) (MailStatus, error) {
	if siteID == uuid.Nil || mailID == uuid.Nil || expected < 0 || !acceptDuplicate {
		return MailStatus{}, ErrInvalid
	}
	var status MailStatus
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		m, err := s.lockMail(ctx, tx, siteID, mailID)
		if err != nil {
			return err
		}
		now, err := s.outboxNow(ctx, tx)
		if err != nil {
			return err
		}
		if m.State != "failed" || m.Attempts != expected || m.Intent.Body == "" || !m.RetainUntil.After(now) {
			return ErrConflict
		}
		// A fresh retry budget; earlier attempts and the Message-ID stay.
		m.State, m.Code, m.AvailableAt, m.retryBase = "queued", "operator_resend", now, m.Attempts
		if err = s.writeMail(ctx, tx, m); err != nil {
			return err
		}
		if err = s.recordMailDecision(ctx, tx, siteID, mailID, actorID, m.Attempts, "resend", now); err != nil {
			return err
		}
		status = m.MailStatus
		return nil
	})
	return status, err
}

// PruneMail forgets, one batch at a time, what the queue keeps only for its
// retention window: the bodies and addresses of failed and unknown messages
// and every recipient digest. A full batch signals that more work may remain.
func (s *Store) PruneMail(ctx context.Context, siteID uuid.UUID) (bool, error) {
	const batchSize = 128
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
		for _, step := range []struct{ selection, change string }{
			{`state IN ('failed','unknown') AND message_body<>'' AND retain_until<=?`, `sender='',recipient='',subject='',message_body=''`},
			{`recipient_digest IS NOT NULL AND retain_until<=?`, `recipient_digest=NULL`},
		} {
			rows, err := tx.QueryContext(ctx, s.bind(`SELECT mail_id FROM mail_intents WHERE site_id=? AND `+step.selection+
				` ORDER BY mail_id LIMIT ? FOR UPDATE SKIP LOCKED`), site, now, batchSize)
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
			args := append([]any{site}, ids...)
			if _, err = tx.ExecContext(ctx, s.bind(`UPDATE mail_intents SET `+step.change+` WHERE site_id=? AND mail_id IN (?`+
				strings.Repeat(",?", len(ids)-1)+`)`), args...); err != nil {
				return err
			}
		}
		pruned, err := s.pruneMailReceipts(ctx, tx, siteID, now)
		if err != nil {
			return err
		}
		more = more || pruned
		return nil
	})
	return more, err
}

// mailResendable reports whether an operator could queue this message again.
func mailResendable(state, body string, retainUntil, now time.Time) bool {
	return (state == "failed" || state == "unknown") && body != "" && retainUntil.After(now)
}
