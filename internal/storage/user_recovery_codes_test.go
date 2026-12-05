package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

// testRecoveryCodes returns a full, distinct set of digests; seeds give different sets.
func testRecoveryCodes(seed byte) [][sha256.Size]byte {
	codes := make([][sha256.Size]byte, RecoveryCodeCount)
	for i := range codes {
		codes[i][0], codes[i][1] = seed, byte(i+1)
	}
	return codes
}

func TestRecoveryDigestsNeedAFullDistinctSet(t *testing.T) {
	duplicate := testRecoveryCodes(1)
	duplicate[3] = duplicate[2]
	zero := testRecoveryCodes(1)
	zero[0] = [sha256.Size]byte{}
	for _, digests := range [][][sha256.Size]byte{nil, testRecoveryCodes(1)[:9], duplicate, zero} {
		if validRecoveryDigests(digests) {
			t.Fatalf("accepted %d digests", len(digests))
		}
	}
	if !validRecoveryDigests(testRecoveryCodes(1)) {
		t.Fatal("refused a full set")
	}
}

func TestUserRecoveryCodesContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	remaining := func(site, user uuid.UUID, count int) {
		t.Helper()
		got, err := store.UserRecoveryCodesRemaining(ctx, site, user)
		want(err, nil)
		if got != count {
			t.Fatalf("remaining codes = %d, want %d", got, count)
		}
	}
	audited := func(site uuid.UUID, action string, count int) {
		t.Helper()
		var got int
		want(store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_account_audit WHERE site_id=? AND action=?`),
			store.id(site), action).Scan(&got), nil)
		if got != count {
			t.Fatalf("%s audited %d times, want %d", action, got, count)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	user, err := store.CreateSiteUser(ctx, site, "holder", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	other, err := store.CreateSiteUser(ctx, otherSite, "holder", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	expiry := time.Now().UTC().Add(time.Hour)
	sealed := []byte("sealed fixture")
	first, second := testRecoveryCodes(1), testRecoveryCodes(2)

	// Enrollment needs a full set and stores it with the authenticator.
	want(store.EnableUserTOTP(ctx, site, user, 1, sealed, 100, first[:9]), ErrInvalid)
	remaining(site, user, 0)
	want(store.EnableUserTOTP(ctx, site, user, 1, sealed, 100, first), nil)
	want(store.EnableUserTOTP(ctx, otherSite, other, 1, sealed, 100, first), nil)
	remaining(site, user, RecoveryCodeCount)
	want(store.VerifyUserTOTP(ctx), nil)

	// A code works once, for its own account and current credential only.
	left, err := store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{1}, expiry, first[0])
	want(err, nil)
	if left != RecoveryCodeCount-1 {
		t.Fatalf("codes left = %d", left)
	}
	if _, err := store.UserForSession(ctx, site, [32]byte{1}, time.Now().UTC()); err != nil {
		t.Fatalf("recovery sign-in issued no session: %v", err)
	}
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{2}, expiry, first[0])
	want(err, ErrNotFound)
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 1, [32]byte{2}, expiry, first[1])
	want(err, ErrNotFound)
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{2}, expiry, second[0])
	want(err, ErrNotFound)
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{2}, expiry, [sha256.Size]byte{})
	want(err, ErrInvalid)
	remaining(site, user, RecoveryCodeCount-1)
	remaining(otherSite, other, RecoveryCodeCount)
	audited(site, AuditRecoveryCodeUsed, 1)

	// New codes need a fresh authenticator code; the old set stops working.
	want(store.ReplaceUserRecoveryCodes(ctx, site, user, 2, 101, second[:5]), ErrInvalid)
	want(store.ReplaceUserRecoveryCodes(ctx, site, user, 1, 101, second), ErrNotFound)
	want(store.ReplaceUserRecoveryCodes(ctx, site, user, 2, 100, second), ErrNotFound)
	want(store.ReplaceUserRecoveryCodes(ctx, site, user, 2, 101, second), nil)
	want(store.ReplaceUserRecoveryCodes(ctx, site, user, 2, 101, first), ErrNotFound)
	remaining(site, user, RecoveryCodeCount)
	audited(site, AuditRecoveryCodesGenerated, 1)
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{3}, expiry, first[1])
	want(err, ErrNotFound)
	_, err = store.CreateUserSessionWithRecoveryCode(ctx, site, user, 2, [32]byte{3}, expiry, second[9])
	want(err, nil)

	// One session ends on its own; another account's session cannot be named.
	want(store.RevokeOwnUserSession(ctx, site, other, [32]byte{3}), ErrNotFound)
	want(store.RevokeOwnUserSession(ctx, site, user, [32]byte{3}), nil)
	want(store.RevokeOwnUserSession(ctx, site, user, [32]byte{3}), ErrNotFound)
	if _, err := store.UserForSession(ctx, site, [32]byte{3}, time.Now().UTC()); !errors.Is(err, ErrNotFound) {
		t.Fatal("the ended session still signs in")
	}
	if _, err := store.UserForSession(ctx, site, [32]byte{1}, time.Now().UTC()); err != nil {
		t.Fatalf("ending one session ended another: %v", err)
	}

	// A downgrade refuses while codes exist; removing the authenticator removes them.
	checkGuardedDowngrade(t, store, "000309_site_user_recovery_codes", "reset the authenticators that have recovery codes")
	want(store.DisableUserTOTPWithCode(ctx, site, user, 2, 102), nil)
	remaining(site, user, 0)
	want(store.DisableUserTOTP(ctx, otherSite, other, 2), nil)
	remaining(otherSite, other, 0)
	want(store.VerifyUserTOTP(ctx), nil)
}
