package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrLastAdministrator indicates that an action would leave a site without an operator.
var ErrLastAdministrator = errors.New("cannot remove the last site administrator")

// ErrScheduledWithdrawal indicates that the account owns a pending protective withdrawal.
var ErrScheduledWithdrawal = errors.New("cannot erase the account responsible for a pending withdrawal")

var errAccountAlreadyErased = errors.New("site account already erased")

// AccountErasure is the minimal, stable receipt for a site account tombstone.
type AccountErasure struct {
	SiteID   uuid.UUID `json:"site_id"`
	UserID   uuid.UUID `json:"user_id"`
	ErasedAt time.Time `json:"erased_at"`
}

// EraseSiteAccount removes account data while retaining the immutable identity
// used by historical references. Repeated erasure returns the original receipt.
func (s *Store) EraseSiteAccount(ctx context.Context, siteID, userID uuid.UUID) (AccountErasure, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return AccountErasure{}, ErrInvalid
	}
	receipt := AccountErasure{SiteID: siteID, UserID: userID}
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		// Match other grant writers: acquire the site generation before the
		// user row. Returning an error rolls back the generation on a retry.
		if err := s.advanceAccess(ctx, tx, siteID, false); err != nil {
			return err
		}
		site, user := s.id(siteID), s.id(userID)
		var erased sql.NullTime
		var username sql.NullString
		var unrestrictedAdmin bool
		err := tx.QueryRowContext(ctx, s.bind(`SELECT u.erased_at,u.username,`+userIsSiteAdminSQL+`
			FROM site_users u WHERE u.site_id=? AND u.user_id=? FOR UPDATE`), site, user).Scan(&erased, &username, &unrestrictedAdmin)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if erased.Valid {
			receipt.ErasedAt = erased.Time.UTC()
			return errAccountAlreadyErased
		}
		if unrestrictedAdmin {
			if err = s.requireOtherAdministrator(ctx, tx, site, user); err != nil {
				return err
			}
		}
		// Schedulers lock the schedule before sharing the user lock. Use a
		// current, nonlocking read here to avoid inverting their lock order.
		var pendingWithdrawal bool
		err = tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM publication_schedules
			WHERE site_id=? AND actor_id=? AND state='pending' AND action='withdraw')`), site, user).Scan(&pendingWithdrawal)
		if err != nil {
			return err
		}
		if pendingWithdrawal {
			return ErrScheduledWithdrawal
		}
		receipt.ErasedAt = s.now().UTC().Truncate(time.Microsecond)
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_grants WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE site_users SET username=NULL,password_verifier='',
			erased_at=?,credential_version=credential_version+1
			WHERE site_id=? AND user_id=?`), receipt.ErasedAt, site, user); err != nil {
			return err
		}
		bucket := SignInBucketDigest(siteID, "account", username.String)
		resetBucket := SignInBucketDigest(siteID, "password-reset-account", username.String)
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM sign_in_limits WHERE site_id=? AND (bucket IN (?,?) OR account_digest IN (?,?))`),
			site, bucket[:], resetBucket[:], bucket[:], resetBucket[:]); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_recovery_confirmations WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		// Forget personal notification choices and remembered browsers.
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM publication_subscriptions WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_preferences WHERE site_id=? AND user_id=? AND preference_key IN (?,?,?)`),
			site, user, NotificationPreferencesKey, staffNameKey, mailPatternsKey); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_devices WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM federated_identities WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM site_user_totp WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		if err = s.eraseDownloadAccount(ctx, tx, site, user); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_field_editions WHERE site_id=? AND user_id=?`), site, user); err != nil {
			return err
		}
		// The existing session foreign key cascades to every preview grant.
		_, err = tx.ExecContext(ctx, s.bind(`DELETE FROM user_sessions WHERE site_id=? AND user_id=?`), site, user)
		if err != nil {
			return err
		}
		if err = s.revokeUserAgentConnections(ctx, tx, siteID, userID); err != nil {
			return err
		}
		return s.disarmPersonalKeysTx(ctx, tx, siteID, userID, "owner_erased", true)
	})
	if err != nil && !errors.Is(err, errAccountAlreadyErased) {
		return AccountErasure{}, err
	}
	return receipt, nil
}

func (s *Store) requireOtherAdministrator(ctx context.Context, tx *sql.Tx, site, user any) error {
	var exists bool
	err := tx.QueryRowContext(ctx, s.bind(`SELECT EXISTS (SELECT 1 FROM site_users u
		WHERE u.site_id=? AND u.user_id<>? AND u.username IS NOT NULL AND u.erased_at IS NULL
		AND `+userIsSiteAdminSQL+`)`), site, user).Scan(&exists)
	if err == nil && !exists {
		return ErrLastAdministrator
	}
	return err
}
