package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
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

// UserSessions lists an account's live sessions, latest expiry first, at most 100.
func (s *Store) UserSessions(ctx context.Context, siteID, userID uuid.UUID) ([]UserSession, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT sess.token_digest,sess.expires_at FROM user_sessions sess
		JOIN site_users u ON u.site_id=sess.site_id AND u.user_id=sess.user_id AND u.credential_version=sess.credential_version
			AND u.username IS NOT NULL AND u.erased_at IS NULL
		WHERE sess.site_id=? AND sess.user_id=? AND sess.expires_at>?
		ORDER BY sess.expires_at DESC LIMIT 100`), s.id(siteID), s.id(userID), s.now().UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []UserSession{}
	for rows.Next() {
		var session UserSession
		var digest []byte
		if err := rows.Scan(&digest, &session.ExpiresAt); err != nil {
			return nil, err
		}
		if len(digest) != sha256.Size {
			return nil, errors.New("invalid stored session digest")
		}
		session.Digest = [sha256.Size]byte(digest)
		session.ExpiresAt = session.ExpiresAt.UTC()
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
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
		_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=? AND token_digest<>?`), site, user, keep[:])
		return err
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
		return s.revokeAfterFactorChange(ctx, tx, siteID, userID)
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
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_totp WHERE site_id=? AND user_id=? AND last_counter<?`),
			s.id(siteID), s.id(userID), counter)
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		return s.revokeAfterFactorChange(ctx, tx, siteID, userID)
	})
}
