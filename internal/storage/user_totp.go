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

// UserTOTP reads the sealed seed for an active site account. The caller opens
// it with the site and account identifiers as associated data.
func (s *Store) UserTOTP(ctx context.Context, siteID, userID uuid.UUID) ([]byte, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT t.sealed_seed FROM site_user_totp t
		JOIN site_users u ON u.site_id=t.site_id AND u.user_id=t.user_id
		WHERE t.site_id=? AND t.user_id=? AND u.username IS NOT NULL AND u.erased_at IS NULL`),
		s.id(siteID), s.id(userID)).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sealed, err
}

// VerifyUserTOTP checks account ownership and stored factor shape before a
// backup or restore release. The installation key is needed to open a seed.
func (s *Store) VerifyUserTOTP(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM site_user_totp t
		LEFT JOIN site_users u ON u.site_id=t.site_id AND u.user_id=t.user_id
		WHERE u.user_id IS NULL OR u.username IS NULL OR u.erased_at IS NOT NULL
			OR OCTET_LENGTH(t.sealed_seed) NOT BETWEEN 1 AND 512 OR t.last_counter<0
	)`).Scan(&invalid)
	if err == nil && invalid {
		return errors.New("invalid site user TOTP state")
	}
	if err != nil {
		return err
	}
	return s.verifyRecoveryCodes(ctx)
}

// EnableUserTOTP enrolls a confirmed factor with its recovery codes and
// records the confirmation counter so that its code cannot immediately be
// reused for sign-in.
func (s *Store) EnableUserTOTP(ctx context.Context, siteID, userID uuid.UUID, version int64, sealed []byte, counter int64, recoveryCodes [][sha256.Size]byte) error {
	if len(sealed) == 0 || len(sealed) > 512 || counter < 0 || !validRecoveryDigests(recoveryCodes) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_totp(site_id,user_id,sealed_seed,last_counter)
			VALUES (?,?,?,?)`), s.id(siteID), s.id(userID), sealed, counter)
		if uniqueViolation(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if err = s.insertRecoveryCodes(ctx, tx, siteID, userID, recoveryCodes); err != nil {
			return err
		}
		return s.revokeAfterFactorChange(ctx, tx, siteID, userID)
	})
}

// DisableUserTOTP removes a factor for a trusted local operator command
// (pressprout user authenticator-reset). The change is audited with a nil
// actor and reported to the site's administration address.
func (s *Store) DisableUserTOTP(ctx context.Context, siteID, userID uuid.UUID, version int64) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_totp WHERE site_id=? AND user_id=?`),
			s.id(siteID), s.id(userID))
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		if err = s.revokeAfterFactorChange(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if err = s.writeAccountAudit(ctx, tx, siteID, uuid.Nil, AuditAuthenticatorReset, userID, "", AuthenticatorResetDetails{}); err != nil {
			return err
		}
		return s.notifyAuthenticatorResetTx(ctx, tx, siteID, uuid.Nil, userID, strconv.FormatInt(version, 10))
	})
}

// CreateUserSessionWithTOTP consumes an already verified counter and issues a
// session in one transaction. All factor operations share the account lock.
func (s *Store) CreateUserSessionWithTOTP(ctx context.Context, siteID, userID uuid.UUID, version int64, digest [32]byte, expiresAt time.Time, counter int64) error {
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_totp SET last_counter=?
			WHERE site_id=? AND user_id=? AND last_counter<?`), counter, s.id(siteID), s.id(userID), counter)
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		return s.insertUserSession(ctx, tx, siteID, userID, version, digest, expiresAt)
	})
}

func (s *Store) lockUserTOTPVersion(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, version int64) error {
	current, err := s.lockSessionAccount(ctx, tx, siteID, userID)
	if err == nil && current != version {
		return ErrNotFound
	}
	return err
}

func (s *Store) requireNoUserTOTP(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID) error {
	var enabled bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_user_totp WHERE site_id=? AND user_id=?)`),
		s.id(siteID), s.id(userID)).Scan(&enabled)
	if err == nil && enabled {
		return ErrNotFound
	}
	return err
}

func (s *Store) revokeAfterFactorChange(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID) error {
	site, user := s.id(siteID), s.id(userID)
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE site_users SET credential_version=credential_version+1 WHERE site_id=? AND user_id=?`),
		site, user); err != nil {
		return err
	}
	if err := s.clearAccountPasswordReset(ctx, tx, siteID, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user)
	return err
}

func requireTOTPWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrNotFound
	}
	return err
}
