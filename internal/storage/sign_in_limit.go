package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Keep expired buckets for a day to allow for clock skew between the site
// worker and the HTTP processes that set expiry using their own clocks.
const signInLimitRetention = 24 * time.Hour

// SignInBucket limits attempts using a digest of an account or source identifier.
type SignInBucket struct {
	Digest [32]byte
	Limit  int
}

// SignInBucketDigest derives the stored key for an account or client source.
// Account erasure uses the same key to clear only the subject's name bucket.
func SignInBucketDigest(siteID uuid.UUID, scope, value string) [32]byte {
	return sha256.Sum256([]byte(siteID.String() + ":" + scope + ":" + value))
}

// ReserveSignIn records an attempt in each ordered rate-limit bucket. A positive
// wait means a bucket has exhausted its quota. Callers supply source before
// account so repeated requests lock buckets in the same order.
func (s *Store) ReserveSignIn(ctx context.Context, siteID uuid.UUID, now time.Time, window time.Duration, buckets ...SignInBucket) (time.Duration, error) {
	var wait time.Duration
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		now := now.UTC().Truncate(time.Microsecond)
		for _, bucket := range buckets {
			var err error
			wait, err = s.reserveSignInBucket(ctx, tx, siteID, now, window, bucket)
			if err != nil || wait > 0 {
				return err
			}
		}
		return nil
	})
	return wait, err
}

func (s *Store) reserveSignInBucket(ctx context.Context, tx *sql.Tx, siteID uuid.UUID, now time.Time, window time.Duration, bucket SignInBucket) (time.Duration, error) {
	if bucket.Limit < 1 || window < time.Second {
		return 0, ErrInvalid
	}
	insert := "INSERT INTO sign_in_limits(site_id,bucket,attempts,expires_at) VALUES (?,?,0,?)"
	if s.engine == PostgreSQL {
		insert += " ON CONFLICT(site_id,bucket) DO NOTHING"
	} else {
		insert += " ON DUPLICATE KEY UPDATE attempts=attempts"
	}
	var attempts int
	var expires time.Time
	for {
		if _, err := tx.ExecContext(ctx, s.bind(insert), s.id(siteID), bucket.Digest[:], now.Add(window)); err != nil {
			return 0, err
		}
		err := tx.QueryRowContext(ctx, s.bind(`SELECT attempts,expires_at FROM sign_in_limits
			WHERE site_id=? AND bucket=? FOR UPDATE`), s.id(siteID), bucket.Digest[:]).Scan(&attempts, &expires)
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
		return expires.Sub(now), nil
	}
	_, err := tx.ExecContext(ctx, s.bind("UPDATE sign_in_limits SET attempts=?,expires_at=? WHERE site_id=? AND bucket=?"),
		attempts+1, expires, s.id(siteID), bucket.Digest[:])
	return 0, err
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
