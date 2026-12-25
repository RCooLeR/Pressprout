package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
)

// The self-service sign-in changes an account holder makes from the desk. Each
// write is pinned to the credential version the caller verified with the current
// password, and every change to how the account signs in ends all its sessions.

// ReplaceSiteUserPassword stores a new verifier for an account whose credential
// still has the verified version and revokes all of its sessions.
func (s *Store) ReplaceSiteUserPassword(ctx context.Context, siteID, userID uuid.UUID, version int64, verifier string) error {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 || verifier == "" {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		// Acquire the site's access-generation row before the user row, as account recovery does.
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET password_verifier=? WHERE site_id=? AND user_id=?`),
			verifier, s.id(siteID), s.id(userID)); err != nil {
			return err
		}
		return s.revokeAfterFactorChange(ctx, tx, siteID, userID)
	})
}

// UserSession is one live session of an account. The digest identifies the
// session to the server only; it is never a credential.
type UserSession struct {
	Digest    [sha256.Size]byte
	ExpiresAt time.Time
}

// UserSessions lists all live sessions for a local account operation.
func (s *Store) UserSessions(ctx context.Context, siteID, userID uuid.UUID) ([]UserSession, error) {
	sessions := []UserSession{}
	err := s.VisitUserSessions(ctx, siteID, userID, [sha256.Size]byte{}, func(session UserSession) bool {
		sessions = append(sessions, session)
		return true
	})
	return sessions, err
}

// VisitUserSessions streams live sessions until visit returns false. A digest
// stays server-side even when multiple sessions expire in the same instant.
func (s *Store) VisitUserSessions(ctx context.Context, siteID, userID uuid.UUID, current [sha256.Size]byte, visit func(UserSession) bool) error {
	if siteID == uuid.Nil || userID == uuid.Nil || visit == nil {
		return ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT sess.token_digest,sess.expires_at FROM user_sessions sess
		JOIN site_users u ON u.site_id=sess.site_id AND u.user_id=sess.user_id AND u.credential_version=sess.credential_version
			AND u.username IS NOT NULL AND u.erased_at IS NULL
		WHERE sess.site_id=? AND sess.user_id=? AND sess.expires_at>?
		ORDER BY CASE WHEN sess.token_digest=? THEN 0 ELSE 1 END, sess.expires_at DESC, sess.token_digest`), s.id(siteID), s.id(userID), s.now().UTC(), current[:])
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var session UserSession
		var digest []byte
		if err := rows.Scan(&digest, &session.ExpiresAt); err != nil {
			return err
		}
		if len(digest) != sha256.Size {
			return errors.New("invalid stored session digest")
		}
		session.Digest = [sha256.Size]byte(digest)
		session.ExpiresAt = session.ExpiresAt.UTC()
		if !visit(session) {
			break
		}
	}
	return rows.Err()
}

// RevokeOtherUserSessions ends every session of the account except the live
// session it keeps, and reports how many live sessions it ended.
func (s *Store) RevokeOtherUserSessions(ctx context.Context, siteID, userID uuid.UUID, keep [sha256.Size]byte) (int64, error) {
	if siteID == uuid.Nil || userID == uuid.Nil || keep == ([sha256.Size]byte{}) {
		return 0, ErrInvalid
	}
	var ended int64
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		version, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		site, user, now := s.id(siteID), s.id(userID), s.now().UTC()
		var kept bool
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM user_sessions
			WHERE site_id=? AND user_id=? AND token_digest=? AND credential_version=? AND expires_at>?)`),
			site, user, keep[:], version, now).Scan(&kept); err != nil {
			return err
		}
		if !kept {
			return ErrNotFound
		}
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM user_sessions
			WHERE site_id=? AND user_id=? AND token_digest<>? AND credential_version=? AND expires_at>?`),
			site, user, keep[:], version, now).Scan(&ended); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=? AND token_digest<>?`), site, user, keep[:]); err != nil {
			return err
		}
		// Signing out everywhere ends the account's agent connections too.
		return s.revokeUserAgentConnections(ctx, tx, siteID, userID)
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

// FederatedIdentityLinked reports whether a provider identity is linked to the
// account. The link stores only a digest, so the provider stays unnamed.
func (s *Store) FederatedIdentityLinked(ctx context.Context, siteID, userID uuid.UUID) (bool, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return false, ErrInvalid
	}
	var linked bool
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM federated_identities WHERE site_id=? AND user_id=?)`),
		s.id(siteID), s.id(userID)).Scan(&linked)
	return linked, err
}

// UnlinkUserFederatedIdentity removes the account's provider link for its holder
// and revokes its sessions. An account without a link is a conflict; a changed
// credential is not found.
func (s *Store) UnlinkUserFederatedIdentity(ctx context.Context, siteID, userID uuid.UUID, version int64) error {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM federated_identities WHERE site_id=? AND user_id=?`), s.id(siteID), s.id(userID))
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count == 0 {
			return ErrConflict
		}
		if err = s.revokeAfterFactorChange(ctx, tx, siteID, userID); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditFederationUnlinked, userID, "", nil)
	})
}

// DisableUserTOTPWithCode removes the account's authenticator after its holder
// confirmed the password and a code newer than the last one used, then revokes
// its sessions. A replayed code or a changed credential is not found.
func (s *Store) DisableUserTOTPWithCode(ctx context.Context, siteID, userID uuid.UUID, version, counter int64) error {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 || counter < 0 {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_totp WHERE site_id=? AND user_id=? AND last_counter<?`),
			s.id(siteID), s.id(userID), counter)
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		return s.revokeAfterFactorChange(ctx, tx, siteID, userID)
	})
}

// ErrStaleCredential means the credential an operator confirmed changed before the write.
var ErrStaleCredential = errors.New("the confirmed credential changed")

// ErrIdentityTaken means the provider identity is already linked to another account.
var ErrIdentityTaken = errors.New("provider identity is linked to another account")

// ResetManagedUserTOTP removes another account's authenticator for a current
// site-wide operator who confirmed their own password (at actorVersion) and a
// fresh code from their own authenticator (actorCounter, newer than the last
// code they used). The account's sessions end, a notice is queued to its
// recovery mailbox when it has one, and the change is audited, all in one
// transaction. It reports whether a notice was queued.
func (s *Store) ResetManagedUserTOTP(ctx context.Context, siteID, actorID uuid.UUID, actorVersion, actorCounter int64, userID uuid.UUID, makeNotice func(email string) (MailIntent, error)) (bool, error) {
	if siteID == uuid.Nil || actorID == uuid.Nil || userID == uuid.Nil || actorID == userID || actorVersion < 1 || actorCounter < 0 {
		return false, ErrInvalid
	}
	var notified bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		notified = false
		actor, err := s.lockManagedActor(ctx, tx, siteID, actorID)
		if err != nil {
			return err
		}
		if err := s.requireManagedAccount(ctx, tx, siteID, actor, userID); err != nil {
			return err
		}
		// The operator's own factor: same credential, and a code not used before.
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, actorID, actorVersion); errors.Is(err, ErrNotFound) {
			return ErrStaleCredential
		} else if err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_totp SET last_counter=?
			WHERE site_id=? AND user_id=? AND last_counter<?`), actorCounter, s.id(siteID), s.id(actorID), actorCounter)
		if err := requireTOTPWrite(result, err); errors.Is(err, ErrNotFound) {
			return ErrStaleCredential
		} else if err != nil {
			return err
		}
		version, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		result, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_totp WHERE site_id=? AND user_id=?`), site, user)
		if err := requireTOTPWrite(result, err); errors.Is(err, ErrNotFound) {
			return ErrConflict
		} else if err != nil {
			return err
		}
		if err = s.revokeAfterFactorChange(ctx, tx, siteID, userID); err != nil {
			return err
		}
		var email string
		err = tx.QueryRowContext(ctx, s.bind(`SELECT email FROM site_user_recovery WHERE site_id=? AND user_id=?`), site, user).Scan(&email)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case makeNotice != nil:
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
			notified = true
		}
		if err = s.notifyAuthenticatorResetTx(ctx, tx, siteID, actorID, userID, strconv.FormatInt(version, 10)); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, actorID, AuditAuthenticatorReset, userID, "", AuthenticatorResetDetails{Notified: notified})
	})
	if err != nil {
		return false, err
	}
	return notified, nil
}

// LinkHolderFederatedIdentity binds a verified provider identity to the account
// whose holder started the link from the desk after checking their password.
// The write happens only while the account still has the verified credential
// version and the session that started the link is still live, so it completes
// for that account alone. The account must have no link yet, and the identity
// must not belong to another account. Like every change to how the account
// signs in, it ends all the account's sessions.
func (s *Store) LinkHolderFederatedIdentity(ctx context.Context, siteID, userID uuid.UUID, version int64, session [sha256.Size]byte, issuer, subject string) error {
	digest, err := federatedIdentityDigest(siteID, issuer, subject)
	if err != nil || userID == uuid.Nil || version < 1 || session == ([sha256.Size]byte{}) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
		if err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		if current != version {
			return ErrNotFound
		}
		site, user := s.id(siteID), s.id(userID)
		var live bool
		if err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM user_sessions
			WHERE site_id=? AND user_id=? AND token_digest=? AND credential_version=? AND expires_at>?)`),
			site, user, session[:], version, s.now().UTC()).Scan(&live); err != nil {
			return err
		}
		if !live {
			return ErrNotFound
		}
		var owner uuid.UUID
		err = tx.QueryRowContext(ctx, s.bind(`SELECT user_id FROM federated_identities WHERE site_id=? AND (user_id=? OR identity_digest=?)
			ORDER BY CASE WHEN user_id=? THEN 0 ELSE 1 END LIMIT 1`), site, user, digest[:], user).Scan(&owner)
		switch {
		case err == nil && owner == userID:
			return ErrConflict
		case err == nil:
			return ErrIdentityTaken
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO federated_identities (site_id,user_id,identity_digest) VALUES (?,?,?)`),
			site, user, digest[:])
		if uniqueViolation(err) {
			return ErrIdentityTaken
		}
		if err != nil {
			return err
		}
		if err = s.revokeAfterFactorChange(ctx, tx, siteID, userID); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditFederationLinked, userID, "", nil)
	})
}
