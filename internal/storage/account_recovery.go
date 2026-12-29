package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const passwordResetLifetime = 30 * time.Minute

const clearPasswordReset = "token_digest=NULL,expires_at=NULL,credential_version=NULL,mail_id=NULL"

func (s *Store) clearAccountPasswordReset(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
		` WHERE site_id=? AND user_id=? AND token_digest IS NOT NULL`), s.id(siteID), s.id(userID))
	return err
}

// SetRecoveryEmail enrolls an operator-verified mailbox for a trusted local
// operator command (pressprout user recovery-email). Removing or replacing the
// address invalidates any outstanding token in the same transaction; the
// change is audited with a nil actor and the previous address is told.
func (s *Store) SetRecoveryEmail(ctx context.Context, siteID uuid.UUID, username, email string) error {
	if siteID == uuid.Nil || username == "" || len(username) > 64 || (email != "" && !ValidMailAddress(email)) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		userID, _, err := s.lockRecoveryAccount(ctx, tx, siteID, username)
		if err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		var current string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery
			WHERE site_id=? AND user_id=? FOR UPDATE`), site, user).Scan(&current)
		action := AuditRecoveryEmailConfirmed
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if email == "" {
				return nil
			}
			_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_recovery(site_id,user_id,email) VALUES (?,?,?)`), site, user, email)
		case err != nil || current == email:
			return err
		case email == "":
			action = AuditRecoveryEmailRemoved
			_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery WHERE site_id=? AND user_id=?`), site, user)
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
		return s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, action, userID, "", nil)
	})
}

func (s *Store) lockRecoveryAccount(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, username string) (uuid.UUID, int64, error) {
	var userID uuid.UUID
	var version int64
	err := tx.QueryRowContext(ctx, s.bind(`SELECT user_id,credential_version FROM site_users
		WHERE site_id=? AND username=? AND erased_at IS NULL FOR UPDATE`), s.id(siteID), username).Scan(&userID, &version)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return userID, version, err
}

// RequestPasswordReset commits the challenge and its message together. An
// outstanding challenge is left usable until expiry, even if another request
// arrives. The mail builder may be called again on a transaction retry.
func (s *Store) RequestPasswordReset(ctx context.Context, siteID uuid.UUID, username string, digest [32]byte, makeMail func(email string) (MailIntent, error)) error {
	if siteID == uuid.Nil || username == "" || len(username) > 64 || makeMail == nil {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		userID, version, err := s.lockRecoveryAccount(ctx, tx, siteID, username)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		var email string
		var active bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email,COALESCE(credential_version=? AND expires_at>`+s.databaseClock()+`,FALSE)
			FROM site_user_recovery WHERE site_id=? AND user_id=? FOR UPDATE`), version, site, user).Scan(&email, &active)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && active) {
			return nil
		}
		if err != nil {
			return err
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
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET token_digest=?,expires_at=?,credential_version=?,mail_id=?
			WHERE site_id=? AND user_id=?`), digest[:], mail.CreatedAt.Add(s.Limits().PasswordResetLifetime()), version, s.id(mail.ID), site, user)
		return err
	})
}

func (s *Store) activePasswordReset() string {
	return ` FROM site_user_recovery r JOIN site_users u
		ON u.site_id=r.site_id AND u.user_id=r.user_id AND u.credential_version=r.credential_version
		WHERE r.site_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL AND r.expires_at>` + s.databaseClock()
}

// PasswordResetValid checks the challenge before the caller hashes a password.
func (s *Store) PasswordResetValid(ctx context.Context, siteID uuid.UUID, digest [32]byte) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1"+s.activePasswordReset()+" AND r.token_digest=?)"),
		s.id(siteID), digest[:]).Scan(&exists)
	return exists, err
}

// PasswordResetMailCurrent reports whether a queued reset message still has
// a usable challenge. The worker can discard obsolete mail before delivery.
func (s *Store) PasswordResetMailCurrent(ctx context.Context, siteID, mailID uuid.UUID) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, s.bind("SELECT EXISTS (SELECT 1"+s.activePasswordReset()+" AND r.mail_id=?)"),
		s.id(siteID), s.id(mailID)).Scan(&exists)
	return exists, err
}

// ConsumePasswordReset replaces the verifier exactly once and revokes all
// existing sessions and their preview grants.
func (s *Store) ConsumePasswordReset(ctx context.Context, siteID uuid.UUID, digest [32]byte, verifier string, makeNotice func(email string) (MailIntent, error)) error {
	if siteID == uuid.Nil || verifier == "" {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		site := s.id(siteID)
		var userID uuid.UUID
		err := tx.QueryRowContext(ctx, s.bind("SELECT r.user_id"+s.activePasswordReset()+" AND r.token_digest=?"),
			site, digest[:]).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Use the normal grant-writer lock order. Recheck after the lock waits
		// so an intervening credential/contact change or expiry wins the race.
		if err = s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		user := s.id(userID)
		var version int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT credential_version FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL FOR UPDATE`),
			site, user).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		updated, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_recovery SET `+clearPasswordReset+
			` WHERE site_id=? AND user_id=? AND token_digest=? AND credential_version=? AND expires_at>`+s.databaseClock()),
			site, user, digest[:], version)
		if err != nil {
			return err
		}
		if count, err := updated.RowsAffected(); err != nil {
			return err
		} else if count != 1 {
			return ErrNotFound
		}
		if makeNotice != nil {
			var email string
			if err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery WHERE site_id=? AND user_id=?`), site, user).
				Scan(&email); err != nil {
				return err
			}
			intent, err := makeNotice(email)
			if err != nil {
				return err
			}
			if intent.SiteID != siteID || intent.To != email {
				return ErrInvalid
			}
			if _, err = s.enqueueMailTx(ctx, tx, intent); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET password_verifier=?,credential_version=credential_version+1
			WHERE site_id=? AND user_id=?`), verifier, site, user); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind("DELETE FROM user_sessions WHERE site_id=? AND user_id=?"), site, user)
		return err
	})
}

// ClearRestoredAccountAccess invalidates copied sessions, their preview links,
// and recovery enrollments for every site in a restored database. Confirmed
// authenticator factors and their replay counters survive. The guard
// keeps a retry safe and prevents the scrub from running on a live installation.
func (s *Store) ClearRestoredAccountAccess(ctx context.Context) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		var phase string
		err := tx.QueryRowContext(ctx, "SELECT phase FROM "+s.restoreTable()+" WHERE singleton=1 FOR UPDATE").Scan(&phase)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && phase != "restoring") {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		// Restored measurement must be explicitly re-enabled; advance its policy once.
		if _, err = tx.ExecContext(ctx, "UPDATE measurement_settings SET enabled=FALSE,settings_version=settings_version+1 WHERE enabled=TRUE"); err != nil {
			return err
		}
		// A restored consent banner must be explicitly turned on again: the
		// consent module goes off and its policy advances once.
		consentOff, err := tx.ExecContext(ctx, "UPDATE module_states SET enabled=FALSE,generation=generation+1 WHERE module_id='consent' AND enabled=TRUE")
		if err != nil {
			return err
		}
		if changed, err := consentOff.RowsAffected(); err != nil {
			return err
		} else if changed > 0 {
			if _, err = tx.ExecContext(ctx, "UPDATE consent_settings SET settings_version=settings_version+1"); err != nil {
				return err
			}
		}
		// A restored OAuth configuration must be explicitly re-enabled with a new generation.
		if _, err = tx.ExecContext(ctx, "UPDATE remote_mcp_admission SET enabled=FALSE,config_digest=NULL,generation=generation+1 WHERE enabled=TRUE"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM user_sessions"); err != nil {
			return err
		}
		// Agent connections and their waiting requests belong to the original
		// installation; users connect their agents again.
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE agent_connections SET revoked_at=?,revoked_reason=?,access_digest=NULL,access_expires_at=NULL,code_consumed=FALSE WHERE revoked_at IS NULL"), s.now().UTC(), AgentRevokedRestore); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind("UPDATE agent_requests SET status='expired',decided_at=?,outcome='restore' WHERE status='pending'"), s.now().UTC()); err != nil {
			return err
		}
		// A saved provider callback belongs to the original installation.
		// Keep the user's binding but require a new browser sign-in ceremony.
		if _, err = tx.ExecContext(ctx, "DELETE FROM federated_attempts"); err != nil {
			return err
		}
		// Pending recovery addresses and their links belong to the original
		// installation as well; holders request a new link after restore.
		if _, err = tx.ExecContext(ctx, "DELETE FROM site_user_recovery_confirmations"); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM site_user_recovery")
		if err != nil {
			return err
		}
		return s.disarmPersonalKeysTx(ctx, tx, uuid.Nil, uuid.Nil, "restore", false)
	})
}

// VerifyPasswordRecovery checks recovery state before backup or restore release.
func (s *Store) VerifyPasswordRecovery(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT r.email,
		(u.user_id IS NULL OR u.username IS NULL OR u.erased_at IS NOT NULL
		OR (r.credential_version IS NOT NULL AND r.credential_version<>u.credential_version)
		OR (r.mail_id IS NOT NULL AND m.mail_id IS NULL))
		FROM site_user_recovery r
		LEFT JOIN site_users u ON u.site_id=r.site_id AND u.user_id=r.user_id
		LEFT JOIN mail_intents m ON m.site_id=r.site_id AND m.mail_id=r.mail_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var email string
		var invalid bool
		if err = rows.Scan(&email, &invalid); err != nil {
			return err
		}
		if invalid || !ValidMailAddress(email) {
			return errors.New("invalid site user recovery state")
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var invalid bool
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM site_user_recovery_confirmations c
		LEFT JOIN site_users u ON u.site_id=c.site_id AND u.user_id=c.user_id
		WHERE u.user_id IS NULL OR u.username IS NULL OR u.erased_at IS NOT NULL)`).Scan(&invalid)
	if err == nil && invalid {
		return errors.New("invalid site user recovery confirmation state")
	}
	return err
}
