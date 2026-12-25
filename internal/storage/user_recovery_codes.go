package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// RecoveryCodeCount is how many single-use recovery codes an authenticator has
// after it is enabled or its codes are replaced.
const RecoveryCodeCount = 10

// Audit actions for recovery codes. Entries hold only the count left.
const (
	AuditRecoveryCodesGenerated = "account.recovery_codes_generated"
	AuditRecoveryCodeUsed       = "account.recovery_code_used"
)

// RecoveryCodeDetails records how many unused codes remain after the change.
type RecoveryCodeDetails struct {
	Remaining int `json:"remaining"`
}

// Recovery codes are stored as keyed digests that the caller computes; the
// store never sees a code. They belong to the account's authenticator and go
// with it: every path that removes the authenticator removes them too.
func validRecoveryDigests(digests [][sha256.Size]byte) bool {
	if len(digests) != RecoveryCodeCount {
		return false
	}
	seen := make(map[[sha256.Size]byte]bool, len(digests))
	for _, digest := range digests {
		if digest == ([sha256.Size]byte{}) || seen[digest] {
			return false
		}
		seen[digest] = true
	}
	return true
}

func (s *Store) insertRecoveryCodes(ctx context.Context, tx *sql.Tx, siteID, userID uuid.UUID, digests [][sha256.Size]byte) error {
	for _, digest := range digests {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO site_user_recovery_codes(site_id,user_id,code_digest) VALUES (?,?,?)`),
			s.id(siteID), s.id(userID), digest[:]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) countRecoveryCodes(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, siteID, userID uuid.UUID) (int, error) {
	var count int
	err := q.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM site_user_recovery_codes WHERE site_id=? AND user_id=?`),
		s.id(siteID), s.id(userID)).Scan(&count)
	return count, err
}

// UserRecoveryCodesRemaining counts the account's unused recovery codes.
func (s *Store) UserRecoveryCodesRemaining(ctx context.Context, siteID, userID uuid.UUID) (int, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return 0, ErrInvalid
	}
	return s.countRecoveryCodes(ctx, s.db, siteID, userID)
}

// ReplaceUserRecoveryCodes gives the account a new set of codes after its
// holder confirmed the password (at version) and a code from the
// authenticator newer than the last one used (counter). The old codes stop
// working. A replayed code or a changed credential is not found.
func (s *Store) ReplaceUserRecoveryCodes(ctx context.Context, siteID, userID uuid.UUID, version, counter int64, digests [][sha256.Size]byte) error {
	if siteID == uuid.Nil || userID == uuid.Nil || version < 1 || counter < 0 || !validRecoveryDigests(digests) {
		return ErrInvalid
	}
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		if err := s.proveIssuer(ctx, tx); err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE site_user_totp SET last_counter=?
			WHERE site_id=? AND user_id=? AND last_counter<?`), counter, site, user, counter)
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery_codes WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if err = s.insertRecoveryCodes(ctx, tx, siteID, userID, digests); err != nil {
			return err
		}
		return s.writeAccountAudit(ctx, tx, siteID, userID, AuditRecoveryCodesGenerated, userID, "", RecoveryCodeDetails{Remaining: len(digests)})
	})
}

// CreateUserSessionWithRecoveryCode spends one recovery code in place of an
// authenticator code and issues a session in one transaction. A code that is
// unknown or already spent is not found. It returns the codes left.
func (s *Store) CreateUserSessionWithRecoveryCode(ctx context.Context, siteID, userID uuid.UUID, version int64, digest [32]byte, expiresAt time.Time, code [sha256.Size]byte) (int, error) {
	if code == ([sha256.Size]byte{}) {
		return 0, ErrInvalid
	}
	var remaining int
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		if err := s.lockUserTOTPVersion(ctx, tx, siteID, userID, version); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery_codes WHERE site_id=? AND user_id=? AND code_digest=?`),
			s.id(siteID), s.id(userID), code[:])
		if err := requireTOTPWrite(result, err); err != nil {
			return err
		}
		if remaining, err = s.countRecoveryCodes(ctx, tx, siteID, userID); err != nil {
			return err
		}
		if err = s.writeAccountAudit(ctx, tx, siteID, userID, AuditRecoveryCodeUsed, userID, "", RecoveryCodeDetails{Remaining: remaining}); err != nil {
			return err
		}
		return s.insertUserSession(ctx, tx, siteID, userID, version, digest, expiresAt)
	})
	if err != nil {
		return 0, err
	}
	return remaining, nil
}

// RevokeOwnUserSession ends one of the account's sessions, named by its
// digest. Ending a session that is not the account's is not found.
// RevokeOwnUserSession deletes one live session of the account. Sign-out runs
// directly outside runWrite so it still completes if the session already ended.
func (s *Store) RevokeOwnUserSession(ctx context.Context, siteID, userID uuid.UUID, digest [sha256.Size]byte) error {
	if siteID == uuid.Nil || userID == uuid.Nil || digest == ([sha256.Size]byte{}) {
		return ErrInvalid
	}
	result, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=? AND token_digest=?`),
		s.id(siteID), s.id(userID), digest[:])
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrNotFound
	}
	return err
}

// verifyRecoveryCodes checks that every stored code belongs to an enrolled
// authenticator and has the digest shape, before a backup or restore release.
func (s *Store) verifyRecoveryCodes(ctx context.Context) error {
	var invalid bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM site_user_recovery_codes c
		LEFT JOIN site_user_totp t ON t.site_id=c.site_id AND t.user_id=c.user_id
		WHERE t.user_id IS NULL OR OCTET_LENGTH(c.code_digest)<>32
	)`).Scan(&invalid)
	if err == nil && invalid {
		return errors.New("invalid authenticator recovery codes")
	}
	return err
}
