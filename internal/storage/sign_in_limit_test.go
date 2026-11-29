package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSignInLimitPruneContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, otherSite := uuid.New(), uuid.New()
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }
	cutoff := now.Add(-signInLimitRetention)
	const window = 15 * time.Minute

	seed := func(site uuid.UUID, scope, identifier string, expires time.Time) SignInBucket {
		t.Helper()
		bucket := SignInBucket{Digest: SignInBucketDigest(site, scope, identifier), Limit: 1}
		wait, err := store.ReserveSignIn(ctx, site, expires.Add(-window), window, bucket)
		if err != nil || wait != 0 {
			t.Fatalf("seed bucket wait %s, error %v", wait, err)
		}
		return bucket
	}
	const oldCount = 130
	var oldest SignInBucket
	for i := range oldCount {
		bucket := seed(site, "signin-source", strconv.Itoa(i), cutoff.Add(time.Duration(i-oldCount)*time.Second))
		if i == 0 {
			oldest = bucket
		}
	}
	boundary := seed(site, "reset-source", "boundary", cutoff)
	recent := seed(site, "reset-account", "recent", cutoff.Add(time.Microsecond))
	active := seed(site, "signin-account", "active", now.Add(time.Minute))
	other := seed(otherSite, "reset-source", "old", cutoff)

	// A request renewing the oldest bucket holds its row lock. A concurrent
	// worker must skip that row and still be able to prune a full batch.
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if wait, err := store.reserveSignInBucket(ctx, tx, site, now, window, oldest); err != nil || wait != 0 {
		t.Fatalf("renew bucket wait %s, error %v", wait, err)
	}
	pruneCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	more, err := store.PruneSignInLimits(pruneCtx, site)
	cancel()
	if err != nil || !more {
		t.Fatalf("first prune more %v, error %v", more, err)
	}
	if !hasSignInLimit(t, ctx, store, site, boundary) {
		t.Fatal("first batch removed the newest eligible bucket")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	type pruneResult struct {
		more bool
		err  error
	}
	results := make(chan pruneResult, 2)
	for range cap(results) {
		go func() {
			more, err := store.PruneSignInLimits(ctx, site)
			results <- pruneResult{more: more, err: err}
		}()
	}
	for range cap(results) {
		result := <-results
		if result.err != nil || result.more {
			t.Fatalf("prune remainder more %v, error %v", result.more, result.err)
		}
	}
	var count int
	if err := store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM sign_in_limits WHERE site_id=?"),
		store.id(site)).Scan(&count); err != nil || count != 3 {
		t.Fatalf("remaining site rows %d, want 3, error %v", count, err)
	}
	for _, bucket := range []SignInBucket{oldest, recent, active} {
		if !hasSignInLimit(t, ctx, store, site, bucket) {
			t.Fatal("prune removed a renewed, recently expired, or active bucket")
		}
	}
	if !hasSignInLimit(t, ctx, store, otherSite, other) {
		t.Fatal("prune removed a bucket from another site")
	}
	for _, bucket := range []SignInBucket{oldest, active} {
		if wait, err := store.ReserveSignIn(ctx, site, now, window, bucket); err != nil || wait <= 0 {
			t.Fatalf("prune changed an active bucket's quota, wait %s, error %v", wait, err)
		}
	}
	if wait, err := store.ReserveSignIn(ctx, site, now, window, boundary); err != nil || wait != 0 {
		t.Fatalf("recreate pruned bucket wait %s, error %v", wait, err)
	}
}

func TestSignInLimitPruneUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 158)
	site := uuid.New()
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }
	dormant := SignInBucket{Digest: SignInBucketDigest(site, "reset-source", "dormant"), Limit: 1}
	active := SignInBucket{Digest: SignInBucketDigest(site, "signin-account", "active"), Limit: 1}
	for _, seed := range []struct {
		bucket SignInBucket
		when   time.Time
	}{{dormant, now.Add(-2 * signInLimitRetention)}, {active, now}} {
		// Schema 158 predates the scope and limit columns that ReserveSignIn now
		// writes, so seed the row one reserved attempt leaves at that version.
		if _, err := store.db.ExecContext(ctx, store.bind("INSERT INTO sign_in_limits(site_id,bucket,attempts,expires_at) VALUES (?,?,1,?)"),
			store.id(site), seed.bucket.Digest[:], seed.when.Add(time.Hour)); err != nil {
			t.Fatalf("seed pre-upgrade bucket: %v", err)
		}
	}
	for _, version := range []uint{159, 158, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
		if !hasSignInLimit(t, ctx, store, site, dormant) || !hasSignInLimit(t, ctx, store, site, active) {
			t.Fatalf("migration to %d removed a bucket", version)
		}
	}
	if more, err := store.PruneSignInLimits(ctx, site); err != nil || more {
		t.Fatalf("first prune after upgrade more %v, error %v", more, err)
	}
	if hasSignInLimit(t, ctx, store, site, dormant) || !hasSignInLimit(t, ctx, store, site, active) {
		t.Fatal("first prune after upgrade failed to preserve only the active bucket")
	}
}

func hasSignInLimit(t *testing.T, ctx context.Context, store *Store, site uuid.UUID, bucket SignInBucket) bool {
	t.Helper()
	var attempts int
	err := store.db.QueryRowContext(ctx, store.bind("SELECT attempts FROM sign_in_limits WHERE site_id=? AND bucket=?"),
		store.id(site), bucket.Digest[:]).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}
