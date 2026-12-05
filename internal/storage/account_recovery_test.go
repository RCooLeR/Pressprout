package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPasswordRecoveryContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	site, other := uuid.New(), uuid.New()
	cleanupPasswordRecoveryFixture(t, ctx, store, site, other)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user, err := store.CreateSiteUser(ctx, site, "person", "initial", UserGrant{Role: "editor"}, false)
	must(err)
	_, err = store.CreateSiteUser(ctx, other, "person", "other", UserGrant{Role: "editor"}, false)
	must(err)
	must(store.SetRecoveryEmail(ctx, site, "person", "mailbox@example.test"))
	source, err := newCoreMigrationSource(engine)
	must(err)
	defer source.Close()
	down, _, err := source.ReadDown(158)
	must(err)
	defer down.Close()
	if engine == PostgreSQL {
		script, readErr := io.ReadAll(down)
		must(readErr)
		_, err = store.db.ExecContext(ctx, string(script))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
	}
	if err == nil || !strings.Contains(err.Error(), "retained site recovery contacts require a verified pre-update backup") {
		t.Fatalf("downgrade with an enrolled mailbox returned %v", err)
	}
	digest := func(key string) [32]byte { return sha256.Sum256([]byte(key)) }
	request := func(id uuid.UUID, key string) error {
		return store.RequestPasswordReset(ctx, id, "person", digest(key), recoveryTestMail(id, key))
	}
	check := func(id uuid.UUID, key string, want bool) {
		t.Helper()
		valid, err := store.PasswordResetValid(ctx, id, digest(key))
		if err != nil || valid != want {
			t.Fatalf("challenge %s validity = %v, %v, want %v", key, valid, err, want)
		}
	}
	must(request(other, "unenrolled"))
	check(other, "unenrolled", false)
	must(request(site, "first"))
	must(request(site, "duplicate"))
	check(site, "first", true)
	check(site, "duplicate", false)
	check(other, "first", false)
	page, err := store.ListMail(ctx, site, "", uuid.Nil, 20)
	must(err)
	if len(page.Items) != 1 {
		t.Fatalf("got %d reset messages, want 1", len(page.Items))
	}
	checkMail := func(want bool) {
		t.Helper()
		current, err := store.PasswordResetMailCurrent(ctx, site, page.Items[0].ID)
		if err != nil || current != want {
			t.Fatalf("mail current = %v, %v, want %v", current, err, want)
		}
	}
	checkMail(true)
	must(store.VerifyPasswordRecovery(ctx))
	now := time.Now()
	session := digest("old-session")
	account, err := store.SiteUserCredential(ctx, site, "person")
	must(err)
	must(store.CreateUserSession(ctx, site, user, account.Version, session, now.Add(time.Hour)))
	exported, err := store.AccountForExport(ctx, site, session, now)
	must(err)
	if exported.RecoveryEmail != "mailbox@example.test" {
		t.Fatal("own account export omitted recovery email")
	}
	if err := store.ConsumePasswordReset(ctx, other, digest("first"), "invalid", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site reset returned %v", err)
	}
	buildErr := errors.New("notice builder failed")
	if err := store.ConsumePasswordReset(ctx, site, digest("first"), "invalid", func(string) (MailIntent, error) {
		return MailIntent{}, buildErr
	}); !errors.Is(err, buildErr) {
		t.Fatalf("failing notice builder returned %v", err)
	}
	check(site, "first", true)

	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- store.ConsumePasswordReset(ctx, site, digest("first"), "replacement", recoveryTestMail(site, "notice"))
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			successes++
		case !errors.Is(err, ErrNotFound):
			t.Fatalf("competing reset returned %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("reset succeeded %d times, want 1", successes)
	}
	check(site, "first", false)
	checkMail(false)
	if _, err := store.UserForSession(ctx, site, session, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived reset: %v", err)
	}
	replaced, err := store.SiteUserCredential(ctx, site, "person")
	must(err)
	if replaced.Version != account.Version+1 || replaced.Verifier != "replacement" {
		t.Fatal("password reset did not advance credentials exactly once")
	}
	after, err := store.ListMail(ctx, site, "", uuid.Nil, 20)
	must(err)
	if len(after.Items) != 2 {
		t.Fatalf("got %d messages after redemption, want 2", len(after.Items))
	}

	start = make(chan struct{})
	for _, key := range []string{"request-a", "request-b"} {
		go func() {
			<-start
			results <- request(site, key)
		}()
	}
	close(start)
	must(<-results)
	must(<-results)
	validA, err := store.PasswordResetValid(ctx, site, digest("request-a"))
	must(err)
	validB, err := store.PasswordResetValid(ctx, site, digest("request-b"))
	must(err)
	after, err = store.ListMail(ctx, site, "", uuid.Nil, 20)
	must(err)
	if validA == validB || len(after.Items) != 3 {
		t.Fatal("competing reset requests did not preserve exactly one active challenge and message")
	}
	must(store.SetRecoveryEmail(ctx, site, "person", "changed@example.test"))
	must(request(site, "expired"))
	_, err = store.db.ExecContext(ctx, store.bind(`UPDATE site_user_recovery SET expires_at=? WHERE site_id=? AND user_id=?`),
		time.Now().Add(-time.Hour).UTC(), store.id(site), store.id(user))
	must(err)
	check(site, "expired", false)
	if err := store.ConsumePasswordReset(ctx, site, digest("expired"), "invalid", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired reset returned %v", err)
	}
	must(request(site, "old-contact"))
	must(store.SetRecoveryEmail(ctx, site, "person", "new@example.test"))
	check(site, "old-contact", false)
	must(request(site, "old-grant"))
	must(store.ChangeSiteUserGrant(ctx, site, "person", UserGrant{Role: "translator"}))
	check(site, "old-grant", false)
	must(request(site, "old-password"))
	must(store.RecoverSiteUser(ctx, site, "person", "operator-replacement"))
	check(site, "old-password", false)
	must(request(site, "erased"))
	_, err = store.EraseSiteAccount(ctx, site, user)
	must(err)
	check(site, "erased", false)
	var enrolled int
	err = store.db.QueryRowContext(ctx, store.bind(`SELECT COUNT(*) FROM site_user_recovery WHERE site_id=? AND user_id=?`),
		store.id(site), store.id(user)).Scan(&enrolled)
	must(err)
	if enrolled != 0 {
		t.Fatal("erased account retained contact")
	}
	must(store.VerifyPasswordRecovery(ctx))
}

func TestPasswordRecoveryRestoreContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site, other := uuid.New(), uuid.New()
	cleanupPasswordRecoveryFixture(t, ctx, store, site, other)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte("snapshot token"))
	session := sha256.Sum256([]byte("snapshot desk session"))
	now := time.Now().UTC()
	for _, id := range []uuid.UUID{site, other} {
		user, err := store.CreateSiteUser(ctx, id, "person", "initial", UserGrant{Role: "editor"}, false)
		must(err)
		account, err := store.SiteUserCredential(ctx, id, "person")
		must(err)
		must(store.EnableUserTOTP(ctx, id, user, account.Version, []byte("sealed recovery fixture"), 50, testRecoveryCodes(1)))
		must(store.CreateUserSessionWithTOTP(ctx, id, user, account.Version+1, session, now.Add(time.Hour), 51))
		must(store.SetRecoveryEmail(ctx, id, "person", "mailbox@example.test"))
		must(store.RequestPasswordReset(ctx, id, "person", digest, recoveryTestMail(id, "snapshot")))
	}
	if err := store.ClearRestoredAccountAccess(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("clear on an original installation = %v", err)
	}
	for _, id := range []uuid.UUID{site, other} {
		_, err := store.UserForSession(ctx, id, session, now)
		must(err)
	}
	_, err := store.db.ExecContext(ctx, store.bind(`INSERT INTO `+store.restoreTable()+
		` (singleton,site_id,cache_epoch,runtime_digest,phase) VALUES (1,?,?,?,'restoring')`),
		site.String(), uuid.NewString(), strings.Repeat("0", 64))
	must(err)
	t.Cleanup(func() {
		if _, err := store.db.ExecContext(ctx, "DELETE FROM "+store.restoreTable()+" WHERE singleton=1"); err != nil {
			t.Error(err)
		}
	})
	must(store.ClearRestoredAccountAccess(ctx))
	must(store.ClearRestoredAccountAccess(ctx))
	for _, id := range []uuid.UUID{site, other} {
		if _, err := store.UserForSession(ctx, id, session, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("restored desk session = %v, want ErrNotFound", err)
		}
		account, err := store.SiteUserCredential(ctx, id, "person")
		must(err)
		sealed, err := store.UserTOTP(ctx, id, account.UserID)
		must(err)
		if string(sealed) != "sealed recovery fixture" {
			t.Fatal("restore lost the sealed TOTP factor")
		}
		if err := store.CreateUserSessionWithTOTP(ctx, id, account.UserID, account.Version, session, now.Add(time.Hour), 51); !errors.Is(err, ErrNotFound) {
			t.Fatalf("restored installation accepted a consumed TOTP counter: %v", err)
		}
		must(store.CreateUserSessionWithTOTP(ctx, id, account.UserID, account.Version, session, now.Add(time.Hour), 52))
		valid, err := store.PasswordResetValid(ctx, id, digest)
		must(err)
		if valid {
			t.Fatal("native restore retained snapshot token")
		}
		called := false
		must(store.RequestPasswordReset(ctx, id, "person", digest, func(email string) (MailIntent, error) {
			called = true
			return recoveryTestMail(id, "post-restore")(email)
		}))
		if called {
			t.Fatal("native restore retained snapshot mailbox")
		}
	}
	must(store.VerifyPasswordRecovery(ctx))
}

func recoveryTestMail(site uuid.UUID, key string) func(string) (MailIntent, error) {
	return func(email string) (MailIntent, error) {
		return MailIntent{SiteID: site, Key: key, From: "sender@example.test", To: email,
			Subject: "Recovery fixture", Body: "Recovery fixture", Locale: "en", Template: "1", Action: "fixture"}, nil
	}
}

func cleanupPasswordRecoveryFixture(t *testing.T, ctx context.Context, store *Store, sites ...uuid.UUID) {
	t.Helper()
	cleanupMailFixture(t, ctx, store, sites...)
	t.Cleanup(func() {
		for _, site := range sites {
			for _, table := range []string{"site_account_audit", "site_user_recovery", "user_sessions", "site_users", "dependency_generations"} {
				if _, err := store.db.ExecContext(ctx, store.bind("DELETE FROM "+table+" WHERE site_id=?"), store.id(site)); err != nil {
					t.Errorf("delete disposable recovery fixture from %s: %v", table, err)
				}
			}
		}
	})
}
