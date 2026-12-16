package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// An account holder sets their own recovery mailbox from the desk. The new
// address waits in site_user_recovery_confirmations until the holder opens the
// single-use link mailed to it. A pending address is pinned to the credential
// version its holder verified with the current password, so any later change to
// how the account signs in (or a grant change) cancels it.

const recoveryEmailConfirmationLifetime = 24 * time.Hour

// RecoveryEmailConfirmationHours is how long a confirmation link stays valid, for mail texts.
const RecoveryEmailConfirmationHours = int(recoveryEmailConfirmationLifetime / time.Hour)

// RecoveryEmailStatus is the holder's view of their recovery mailbox.
type RecoveryEmailStatus struct {
	Email            string
	Pending          string
	PendingExpiresAt time.Time
}

func (s *Store) activeRecoveryConfirmation() string {
	return ` FROM site_user_recovery_confirmations c JOIN site_users u
		ON u.site_id=c.site_id AND u.user_id=c.user_id AND u.credential_version=c.credential_version
		WHERE c.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL AND c.expires_at>` + s.databaseClock()
}

// RecoveryEmailStatus reads the confirmed address and a still usable pending one.
func (s *Store) RecoveryEmailStatus(ctx context.Context, siteID, userID uuid.UUID) (RecoveryEmailStatus, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return RecoveryEmailStatus{}, ErrInvalid
	}
	var status RecoveryEmailStatus
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT r.email FROM site_user_recovery r JOIN site_users u
		ON u.site_id=r.site_id AND u.user_id=r.user_id AND u.username IS NOT NULL AND u.erased_at IS NULL
		WHERE r.site_id=? AND r.user_id=?`), s.id(siteID), s.id(userID)).Scan(&status.Email)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RecoveryEmailStatus{}, err
	}
	err = s.db.QueryRowContext(ctx, s.bind("SELECT c.email,c.expires_at"+s.activeRecoveryConfirmation()+" AND c.user_id=?"),
		s.id(siteID), s.id(userID)).Scan(&status.Pending, &status.PendingExpiresAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RecoveryEmailStatus{}, err
	}
	status.PendingExpiresAt = status.PendingExpiresAt.UTC()
	if status.Pending == "" {
		status.PendingExpiresAt = time.Time{}
	}
	return status, nil
}

// RequestRecoveryEmailChange stores a pending address for an account whose
// credential still has the verified version, replacing an earlier pending one,
// and queues the confirmation mail in the same transaction. The address that is
// already confirmed is a conflict. It returns when the link expires.
func (s *Store) RequestRecoveryEmailChange(ctx context.Context, siteID, userID uuid.UUID, version int64, email string, digest [32]byte, makeMail func(email string) (MailIntent, error)) (time.Time, error) {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 || !ValidMailAddress(email) || digest == ([32]byte{}) || makeMail == nil {
		return time.Time{}, ErrInvalid
	}
	var expires time.Time
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		site, user := s.id(siteID), s.id(userID)
		var confirmed string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery WHERE site_id=? AND user_id=? FOR UPDATE`), site, user).Scan(&confirmed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if confirmed == email {
			return ErrConflict
		}
		intent, err := makeMail(email)
		if err != nil {
			return err
		}
		if intent.SiteID != siteID || intent.To != email {
			return ErrInvalid
		}
		mail, err := s.enqueueMailTx(ctx, tx, intent)
		if err != nil {
			return err
		}
		expires = mail.CreatedAt.Add(recoveryEmailConfirmationLifetime).UTC()
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery_confirmations WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_recovery_confirmations
			(site_id,user_id,email,token_digest,credential_version,expires_at,mail_id) VALUES (?,?,?,?,?,?,?)`),
			site, user, email, digest[:], version, expires, s.id(mail.ID)); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditRecoveryEmailRequested, userID, "", nil)
	})
	if err != nil {
		return time.Time{}, err
	}
	return expires, nil
}

// RecoveryEmailConfirmationValid checks a link before the caller spends more work on it.
func (s *Store) RecoveryEmailConfirmationValid(ctx context.Context, siteID uuid.UUID, digest [32]byte) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1"+s.activeRecoveryConfirmation()+" AND c.token_digest=?)"),
		s.id(siteID), digest[:]).Scan(&exists)
	return exists, err
}

// RecoveryEmailMailCurrent reports whether a queued confirmation message still
// belongs to a usable link, so the worker can drop a superseded one.
func (s *Store) RecoveryEmailMailCurrent(ctx context.Context, siteID, mailID uuid.UUID) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1"+s.activeRecoveryConfirmation()+" AND c.mail_id=?)"),
		s.id(siteID), s.id(mailID)).Scan(&exists)
	return exists, err
}

// ConfirmRecoveryEmail redeems a confirmation link exactly once: the pending
// address becomes the account's recovery mailbox and any outstanding password
// reset link for the previous address stops working.
func (s *Store) ConfirmRecoveryEmail(ctx context.Context, siteID uuid.UUID, digest [32]byte) error {
	if siteID == uuid.Nil || digest == ([32]byte{}) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		site := s.id(siteID)
		var userID uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT c.user_id"+s.activeRecoveryConfirmation()+" AND c.token_digest=?"),
			site, digest[:]).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Lock the account, then recheck the link under the lock so a
		// concurrent credential change, replacement or redemption wins.
		version, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		user := s.id(userID)
		var email string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery_confirmations
			WHERE site_id=? AND user_id=? AND token_digest=? AND credential_version=? AND expires_at>`+s.databaseClock()+` FOR UPDATE`),
			site, user, digest[:], version).Scan(&email)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery_confirmations WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		var current string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery WHERE site_id=? AND user_id=? FOR UPDATE`), site, user).Scan(&current)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_recovery(site_id,user_id,email) VALUES (?,?,?)`), site, user, email)
		case err != nil:
		default:
			_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET email=?,`+clearPasswordReset+
				` WHERE site_id=? AND user_id=?`), email, site, user)
		}
		if err != nil {
			return err
		}
		if err = s.notifyRecoveryEmailChangedTx(ctx, tx, siteID, userID, current, email); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditRecoveryEmailConfirmed, userID, "", nil)
	})
}

// RemoveRecoveryEmail clears both addresses or just the pending confirmation.
// Canceling a pending change preserves any active password reset link.
func (s *Store) RemoveRecoveryEmail(ctx context.Context, siteID, userID uuid.UUID, version int64, pendingOnly bool) error {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		site, user := s.id(siteID), s.id(userID)
		var previous string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery WHERE site_id=? AND user_id=? FOR UPDATE`), site, user).Scan(&previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		tables := []string{"site_user_recovery_confirmations"}
		if !pendingOnly {
			tables = append(tables, "site_user_recovery")
		}
		var removed int64
		for _, table := range tables {
			result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM `+table+` WHERE site_id=? AND user_id=?`), site, user)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			removed += count
		}
		if removed == 0 {
			return ErrConflict
		}
		if pendingOnly {
			return nil
		}
		if err = s.notifyRecoveryEmailChangedTx(ctx, tx, siteID, userID, previous, ""); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditRecoveryEmailRemoved, userID, "", nil)
	})
}
