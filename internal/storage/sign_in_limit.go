package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Keep expired buckets for a day to allow for clock skew between the site
// worker and the HTTP processes that set expiry using their own clocks.
const signInLimitRetention = 24 * time.Hour

// SignInBucket limits attempts using a digest of an account or source identifier.
// Scope names what the digest counts ("account", "source", ...). It is stored
// with the limit so operators can see active lockouts per kind; the identifier
// itself is never stored.
type SignInBucket struct {
	Digest        [32]byte
	AccountDigest *[32]byte
	Limit         int
	Scope         string
}

var signInScopePattern = regexp.MustCompile(`^[a-z][a-z-]{0,31}$`)

// SignInBucketDigest derives the stored key for an account or client source.
// Account erasure uses the same key to clear only the subject's name bucket.
func SignInBucketDigest(siteID uuid.UUID, scope, value string) [32]byte {
	return sha256.Sum256([]byte(siteID.String() + ":" + scope + ":" + value))
}

// SignInAccountSourceDigest derives the stored key for an account paired with
// one client source so failed sign-ins from one IP cannot lock out another IP.
func SignInAccountSourceDigest(siteID uuid.UUID, scope, account, source string) [32]byte {
	return sha256.Sum256([]byte(siteID.String() + ":" + scope + ":" + account + "\x00" + source))
}

// NewSignInBucket derives the bucket of one scope and identifier.
func NewSignInBucket(siteID uuid.UUID, scope, value string, limit int) SignInBucket {
	return SignInBucket{Digest: SignInBucketDigest(siteID, scope, value), Limit: limit, Scope: scope}
}

// NewSignInAccountSourceBucket derives an account bucket paired with one client
// source while tagging it with the bare account digest so operators can inspect
// and clear the account's lockouts without storing IP addresses.
func NewSignInAccountSourceBucket(siteID uuid.UUID, scope, account, source string, limit int) SignInBucket {
	accountDigest := SignInBucketDigest(siteID, scope, account)
	return SignInBucket{
		Digest:        SignInAccountSourceDigest(siteID, scope, account, source),
		AccountDigest: &accountDigest,
		Limit:         limit,
		Scope:         scope,
	}
}

// ReserveSignIn records an attempt in each ordered rate-limit bucket. A positive
// wait means a bucket has exhausted its quota. Callers supply source before
// account so repeated requests lock buckets in the same order.
func (s *Store) ReserveSignIn(ctx context.Context, siteID uuid.UUID, now time.Time, window time.Duration, buckets ...SignInBucket) (time.Duration, error) {
	wait, _, err := s.ReserveSignInScope(ctx, siteID, now, window, buckets...)
	return wait, err
}

// ReserveSignInScope is ReserveSignIn that also names the scope of the bucket
// that refused the attempt, so the caller can record a security event.
func (s *Store) ReserveSignInScope(ctx context.Context, siteID uuid.UUID, now time.Time, window time.Duration, buckets ...SignInBucket) (time.Duration, string, error) {
	var wait time.Duration
	var refused string
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := now.UTC().Truncate(time.Microsecond)
		wait, refused = 0, ""
		for _, bucket := range buckets {
			var err error
			wait, err = s.reserveSignInBucket(ctx, tx, siteID, now, window, bucket)
			if err != nil || wait > 0 {
				refused = bucket.Scope
				return err
			}
		}
		return nil
	})
	return wait, refused, err
}

func (s *Store) reserveSignInBucket(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, now time.Time, window time.Duration, bucket SignInBucket) (time.Duration, error) {
	if bucket.Limit < 1 || window < time.Second || (bucket.Scope != "" && !signInScopePattern.MatchString(bucket.Scope)) {
		return 0, ErrInvalid
	}
	var scope any
	if bucket.Scope != "" {
		scope = bucket.Scope
	}
	var accountDigest any
	if bucket.AccountDigest != nil {
		accountDigest = bucket.AccountDigest[:]
	}
	insert := "INSERT INTO sign_in_limits(site_id,bucket,attempts,expires_at,scope,attempt_limit,account_digest) VALUES (?,?,0,?,?,?,?)"
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT(site_id,bucket) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE attempts=attempts"
	}
	var attempts int
	var expires time.Time
	var storedScope sql.NullString
	var storedLimit sql.NullInt64
	for {
		if _, err := tx.ExecContext(ctx, s.bind(insert), s.id(siteID), bucket.Digest[:], now.Add(window), scope, bucket.Limit, accountDigest); err != nil {
			return 0, err
		}
		err := tx.QueryRowContext(ctx, s.bind(`SELECT attempts,expires_at,scope,attempt_limit FROM sign_in_limits
			WHERE site_id=? AND bucket=? FOR UPDATE`), s.id(siteID), bucket.Digest[:]).Scan(&attempts, &expires, &storedScope, &storedLimit)
		if err == nil {
			break
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		// A conflicting PostgreSQL insert can leave the existing row unlocked.
		// If cleanup deleted that row, try inserting the bucket again.
	}
	if !expires.After(now) {
		attempts, expires = 0, now.Add(window)
	}
	if attempts >= bucket.Limit {
		// Keep the reported limit true after an operator lowered it.
		if storedLimit.Int64 != int64(bucket.Limit) || storedScope.String != bucket.Scope {
			_, err := tx.ExecContext(ctx, s.bind("UPDATE sign_in_limits SET scope=?,attempt_limit=?,account_digest=COALESCE(account_digest,?) WHERE site_id=? AND bucket=?"),
				scope, bucket.Limit, accountDigest, s.id(siteID), bucket.Digest[:])
			if err != nil {
				return 0, err
			}
		}
		return expires.Sub(now), nil
	}
	_, err := tx.ExecContext(ctx, s.bind("UPDATE sign_in_limits SET attempts=?,expires_at=?,scope=?,attempt_limit=?,account_digest=COALESCE(account_digest,?) WHERE site_id=? AND bucket=?"),
		attempts+1, expires, scope, bucket.Limit, accountDigest, s.id(siteID), bucket.Digest[:])
	return 0, err
}

// RefundSignIn returns one attempt to each bucket after the attempt succeeded,
// within the bucket's current window and never below zero, so only failures use
// up the quota. Callers pass the buckets in the order they reserved them.
func (s *Store) RefundSignIn(ctx context.Context, siteID uuid.UUID, now time.Time, buckets ...SignInBucket) error {
	if siteID == uuid.Nil {
		return ErrInvalid
	}
	now = now.UTC().Truncate(time.Microsecond)
	return s.runWrite(ctx, func(tx *sql.Tx) error {
		for _, bucket := range buckets {
			if _, err := tx.ExecContext(ctx, s.bind("UPDATE sign_in_limits SET attempts=attempts-1 WHERE site_id=? AND bucket=? AND attempts>0 AND expires_at>?"),
				s.id(siteID), bucket.Digest[:], now); err != nil {
				return err
			}
		}
		return nil
	})
}

// PruneSignInLimits removes one oldest-first batch of dormant rate-limit
// buckets for a site. A full batch signals that more work may remain.
func (s *Store) PruneSignInLimits(ctx context.Context, siteID uuid.UUID) (bool, error) {
	const batchSize = 128
	if siteID == uuid.Nil {
		return false, ErrInvalid
	}
	site := s.id(siteID)
	cutoff := s.now().UTC().Add(-signInLimitRetention).Truncate(time.Microsecond)
	selectFrom := "sign_in_limits"
	deleteFrom := "FROM sign_in_limits"
	if s.engine != PostgreSQL {
		selectFrom += " FORCE INDEX (sign_in_limits_site_expiry)"
		// Delete by primary key so InnoDB does not scan or wait on rows
		// the locking read skipped while walking the expiry index.
		deleteFrom = "sign_in_limits FROM sign_in_limits FORCE INDEX (PRIMARY)"
	}
	var more bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT bucket FROM `+selectFrom+`
			WHERE site_id=? AND expires_at<=? ORDER BY expires_at,bucket LIMIT ? FOR UPDATE SKIP LOCKED`),
			site, cutoff, batchSize)
		if err != nil {
			return err
		}
		args := make([]any, 0, batchSize+2)
		args = append(args, site, cutoff)
		for rows.Next() {
			var bucket []byte
			if err := rows.Scan(&bucket); err != nil {
				rows.Close()
				return err
			}
			args = append(args, bucket)
		}
		rows.Close()
		count := len(args) - 2
		more = count == batchSize
		if err := rows.Err(); err != nil || count == 0 {
			return err
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", count), ",")
		_, err = tx.ExecContext(ctx, s.bind(`DELETE `+deleteFrom+`
			WHERE site_id=? AND expires_at<=? AND bucket IN (`+placeholders+")"), args...)
		return err
	})
	return err == nil && more, err
}

// The scopes whose identifier is an account name, as the access service and
// account erasure derive them.
const (
	signInAccountScope = "account"
	resetAccountScope  = "password-reset-account"
)

// SignInLockout is a bucket that has used its quota and still refuses attempts.
// Account buckets that count a current user's name carry that account.
type SignInLockout struct {
	Scope    string
	Attempts int
	Limit    int
	Until    time.Time
	UserID   uuid.UUID
	Username string
}

// SignInLockoutReport lists the live accounts that are locked out and counts
// every locked bucket by scope, including source buckets (client addresses are
// never stored, only their digests) and names that match no account.
type SignInLockoutReport struct {
	CheckedAt time.Time
	Accounts  []SignInLockout
	Scopes    map[string]int
	// Unscoped counts locked buckets written before scopes were stored.
	Unscoped int
}

// maxReportedLockouts bounds one report. Buckets expire within the sign-in window.
const maxReportedLockouts = 5000

// SignInLockouts reports the site's current lockouts.
func (s *Store) SignInLockouts(ctx context.Context, siteID uuid.UUID) (SignInLockoutReport, error) {
	if siteID == uuid.Nil {
		return SignInLockoutReport{}, ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	report := SignInLockoutReport{CheckedAt: now, Accounts: []SignInLockout{}, Scopes: map[string]int{}}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT bucket,account_digest,scope,attempts,attempt_limit,expires_at FROM sign_in_limits
		WHERE site_id=? AND expires_at>? AND attempt_limit IS NOT NULL AND attempts>=attempt_limit
		ORDER BY expires_at DESC LIMIT ?`), s.id(siteID), now, maxReportedLockouts)
	if err != nil {
		return report, err
	}
	type locked struct {
		digest [32]byte
		lock   SignInLockout
	}
	var accounts []locked
	for rows.Next() {
		var bucket, accountDigest []byte
		var scope sql.NullString
		var lock SignInLockout
		var limit int64
		if err := rows.Scan(&bucket, &accountDigest, &scope, &lock.Attempts, &limit, &lock.Until); err != nil {
			rows.Close()
			return report, err
		}
		lock.Limit, lock.Until = int(limit), lock.Until.UTC()
		if !scope.Valid {
			report.Unscoped++
			continue
		}
		lock.Scope = scope.String
		report.Scopes[lock.Scope]++
		if lock.Scope == signInAccountScope || lock.Scope == resetAccountScope {
			key := bucket
			if len(accountDigest) == sha256.Size {
				key = accountDigest
			}
			if len(key) == sha256.Size {
				accounts = append(accounts, locked{digest: [32]byte(key), lock: lock})
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(accounts) == 0 {
		return report, err
	}
	// Name digests are recomputed from live accounts; nothing maps a digest back to text.
	users, err := s.db.QueryContext(ctx, s.bind(`SELECT user_id,username FROM site_users
		WHERE site_id=? AND username IS NOT NULL AND erased_at IS NULL`), s.id(siteID))
	if err != nil {
		return report, err
	}
	type account struct {
		id   uuid.UUID
		name string
	}
	names := make(map[[32]byte]account)
	for users.Next() {
		var id uuid.UUID
		var name string
		if err := users.Scan(&id, &name); err != nil {
			users.Close()
			return report, err
		}
		key := strings.ToLower(name)
		names[SignInBucketDigest(siteID, signInAccountScope, key)] = account{id, name}
		names[SignInBucketDigest(siteID, resetAccountScope, key)] = account{id, name}
	}
	users.Close()
	if err := users.Err(); err != nil {
		return report, err
	}
	type accountScope struct {
		userID uuid.UUID
		scope  string
	}
	merged := make(map[accountScope]int)
	for _, item := range accounts {
		if user, ok := names[item.digest]; ok {
			key := accountScope{user.id, item.lock.Scope}
			if idx, exists := merged[key]; exists {
				if item.lock.Attempts > report.Accounts[idx].Attempts {
					report.Accounts[idx].Attempts = item.lock.Attempts
				}
				if item.lock.Until.After(report.Accounts[idx].Until) {
					report.Accounts[idx].Until = item.lock.Until
				}
				continue
			}
			item.lock.UserID, item.lock.Username = user.id, user.name
			merged[key] = len(report.Accounts)
			report.Accounts = append(report.Accounts, item.lock)
		}
	}
	return report, nil
}

// ClearSignInLockout forgets the attempt counts of one live account's name
// buckets (sign-in and password reset). Source buckets stay: they count client
// addresses, which an account action must not release. It reports whether a
// bucket existed.
func (s *Store) ClearSignInLockout(ctx context.Context, siteID, userID uuid.UUID) (bool, error) {
	if siteID == uuid.Nil || userID == uuid.Nil {
		return false, ErrInvalid
	}
	var cleared bool
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT username FROM site_users
			WHERE site_id=? AND user_id=? AND username IS NOT NULL AND erased_at IS NULL`), s.id(siteID), s.id(userID)).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		name = strings.ToLower(name)
		signIn, reset := SignInBucketDigest(siteID, signInAccountScope, name), SignInBucketDigest(siteID, resetAccountScope, name)
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM sign_in_limits WHERE site_id=? AND (bucket IN (?,?) OR account_digest IN (?,?))`),
			s.id(siteID), signIn[:], reset[:], signIn[:], reset[:])
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		cleared = affected > 0
		return err
	})
	return cleared, err
}
