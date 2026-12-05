package storage

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestUserTOTPContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	user, err := store.CreateSiteUser(ctx, site, "operator", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	otherUser, err := store.CreateSiteUser(ctx, otherSite, "operator", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	now := time.Now().UTC()
	expiry := now.Add(time.Hour)
	want(store.CreateUserSession(ctx, site, user, 1, [32]byte{1}, expiry), nil)
	sealed := []byte("sealed fixture")
	want(store.EnableUserTOTP(ctx, site, user, 1, sealed, 100, testRecoveryCodes(1)), nil)
	want(store.EnableUserTOTP(ctx, site, user, 2, sealed, 100, testRecoveryCodes(1)), ErrConflict)
	want(store.VerifyUserTOTP(ctx), nil)
	actual, err := store.UserTOTP(ctx, site, user)
	want(err, nil)
	if !bytes.Equal(actual, sealed) {
		t.Fatal("enrolled seed was not retained")
	}
	_, err = store.UserTOTP(ctx, otherSite, user)
	want(err, ErrNotFound)
	want(store.CreateUserSession(ctx, otherSite, otherUser, 1, [32]byte{1}, expiry), nil)
	_, err = store.UserForSession(ctx, site, [32]byte{1}, now)
	want(err, ErrNotFound)
	want(store.CreateUserSession(ctx, site, user, 2, [32]byte{2}, expiry), ErrNotFound)
	want(store.CreateUserSessionWithTOTP(ctx, site, user, 1, [32]byte{2}, expiry, 101), ErrNotFound)
	want(store.CreateUserSessionWithTOTP(ctx, site, user, 2, [32]byte{2}, expiry, 100), ErrNotFound)

	// The holder turns the factor off with a code newer than the last one used.
	holderSite := uuid.New()
	holder, err := store.CreateSiteUser(ctx, holderSite, "holder", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	want(store.EnableUserTOTP(ctx, holderSite, holder, 1, sealed, 40, testRecoveryCodes(1)), nil)
	want(store.CreateUserSessionWithTOTP(ctx, holderSite, holder, 2, [32]byte{9}, expiry, 41), nil)
	want(store.DisableUserTOTPWithCode(ctx, holderSite, holder, 2, 41), ErrNotFound)
	want(store.DisableUserTOTPWithCode(ctx, holderSite, holder, 1, 42), ErrNotFound)
	want(store.DisableUserTOTPWithCode(ctx, holderSite, holder, 2, 42), nil)
	_, err = store.UserForSession(ctx, holderSite, [32]byte{9}, now)
	want(err, ErrNotFound)
	_, err = store.UserTOTP(ctx, holderSite, holder)
	want(err, ErrNotFound)
	want(store.DisableUserTOTPWithCode(ctx, holderSite, holder, 3, 43), ErrNotFound)

	// Two application instances attempt to consume the same counter.
	second, err := Open(ctx, engine, dsn)
	want(err, nil)
	defer second.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	for index, instance := range []*Store{store, second} {
		go func() {
			<-start
			results <- instance.CreateUserSessionWithTOTP(ctx, site, user, 2, [32]byte{byte(index + 3)}, expiry, 101)
		}()
	}
	close(start)
	firstErr, secondErr := <-results, <-results
	if firstErr != nil && secondErr != nil || firstErr == nil && secondErr == nil {
		t.Fatalf("one session must consume the counter, got %v and %v", firstErr, secondErr)
	}
	if firstErr == nil {
		firstErr = secondErr
	}
	want(firstErr, ErrNotFound)

	const issuer, subject = "https://id.example.test", "employee"
	want(store.LinkFederatedIdentity(ctx, site, user, issuer, subject), nil)
	want(store.CreateFederatedSession(ctx, site, issuer, subject, [32]byte{5}, expiry), ErrNotFound)
	want(store.CreateFederatedSessionWithMFA(ctx, site, issuer, "different-subject", [32]byte{5}, expiry), ErrNotFound)
	want(store.CreateFederatedSessionWithMFA(ctx, site, issuer, subject, [32]byte{5}, expiry), nil)
	reset := [32]byte{25}
	want(store.SetRecoveryEmail(ctx, site, "operator", "operator@example.test"), nil)
	want(store.RequestPasswordReset(ctx, site, "operator", reset, recoveryTestMail(site, "factor-reset")), nil)
	want(store.ConsumePasswordReset(ctx, site, reset, "replacement-verifier", recoveryTestMail(site, "factor-reset-notice")), nil)
	_, err = store.UserForSession(ctx, site, [32]byte{5}, now)
	want(err, ErrNotFound)
	want(store.CreateUserSession(ctx, site, user, 3, [32]byte{6}, expiry), ErrNotFound)
	want(store.CreateUserSessionWithTOTP(ctx, site, user, 3, [32]byte{6}, expiry, 101), ErrNotFound)
	want(store.CreateUserSessionWithTOTP(ctx, site, user, 3, [32]byte{6}, expiry, 102), nil)

	checkUserTOTPDowngrade(t, store, engine, dsn)
	want(store.DisableUserTOTP(ctx, site, user, 2), ErrNotFound)
	want(store.DisableUserTOTP(ctx, site, user, 3), nil)
	_, err = store.UserForSession(ctx, site, [32]byte{6}, now)
	want(err, ErrNotFound)
	want(store.CreateUserSession(ctx, site, user, 4, [32]byte{7}, expiry), nil)
	want(store.EnableUserTOTP(ctx, site, user, 4, sealed, 103, testRecoveryCodes(1)), nil)
	_, err = store.EraseSiteAccount(ctx, site, user)
	want(err, nil)
	_, err = store.UserTOTP(ctx, site, user)
	want(err, ErrNotFound)
	want(store.VerifyUserTOTP(ctx), nil)
	// The command-line reset above is audited, and a downgrade refuses to drop
	// audit entries: remove the fixture's before migrating back to 218.
	_, err = store.db.ExecContext(ctx, store.bind(`DELETE FROM site_account_audit WHERE site_id=?`), store.id(site))
	want(err, nil)
	migrateUpgradeFixture(t, ctx, engine, dsn, 218)
	want(Migrate(ctx, engine, dsn), nil)
}

func checkUserTOTPDowngrade(t *testing.T, store *Store, engine Engine, dsn string) {
	t.Helper()
	ctx := t.Context()
	db, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	down, _, err := source.ReadDown(219)
	if err != nil {
		t.Fatal(err)
	}
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "disable enrolled TOTP factors") {
		t.Fatalf("downgrade did not guard enrolled factors: %v", err)
	}
	if err := store.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
}
