package storage

import (
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestSecurityContract covers the Security section's storage: the sign-in
// policy, scoped attempt buckets and the lockout report, the IP lists and the
// authenticator adoption counts.
func TestSecurityContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }
	operator, err := store.CreateSiteUser(ctx, site, "operator", "verifier", UserGrant{Role: "admin"}, true)
	want(err, nil)
	second, err := store.CreateSiteUser(ctx, site, "second", "verifier", UserGrant{Role: "admin"}, false)
	want(err, nil)
	editor, err := store.CreateSiteUser(ctx, site, "editor", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	_, err = store.CreateSiteUser(ctx, site, "translator", "verifier", UserGrant{Role: "translator", Locale: "uk"}, false)
	want(err, nil)
	_, err = store.CreateSiteUser(ctx, otherSite, "editor", "verifier", UserGrant{Role: "admin"}, true)
	want(err, nil)

	t.Run("sign-in policy", func(t *testing.T) {
		policy, err := store.SignInPolicy(ctx, site)
		want(err, nil)
		if policy != DefaultSignInPolicy() || policy.Version != 0 {
			t.Fatalf("unexpected default policy %+v", policy)
		}
		changed := DefaultSignInPolicy()
		changed.WindowMinutes, changed.AccountAttempts = 30, 3
		_, err = store.SetSignInPolicy(ctx, site, operator, 1, changed)
		want(err, ErrConflict)
		invalid := changed
		invalid.SourceAttempts = 4
		_, err = store.SetSignInPolicy(ctx, site, operator, 0, invalid)
		want(err, ErrInvalid)
		saved, err := store.SetSignInPolicy(ctx, site, operator, 0, changed)
		want(err, nil)
		if saved.Version != 1 || saved.UpdatedBy != operator || !saved.UpdatedAt.Equal(now) {
			t.Fatalf("unexpected saved policy %+v", saved)
		}
		_, err = store.SetSignInPolicy(ctx, site, operator, 0, changed)
		want(err, ErrConflict)
		read, err := store.SignInPolicy(ctx, site)
		want(err, nil)
		if read != saved {
			t.Fatalf("read %+v, saved %+v", read, saved)
		}
		other, err := store.SignInPolicy(ctx, otherSite)
		want(err, nil)
		if other.Version != 0 {
			t.Fatal("a policy leaked to another site")
		}
		changed.ResetConfirmAttempts = 50
		saved, err = store.SetSignInPolicy(ctx, site, second, 1, changed)
		want(err, nil)
		if saved.Version != 2 || saved.UpdatedBy != second {
			t.Fatalf("unexpected second save %+v", saved)
		}
	})

	t.Run("lockouts", func(t *testing.T) {
		window := 15 * time.Minute
		reserve := func(site uuid.UUID, at time.Time, buckets ...SignInBucket) time.Duration {
			t.Helper()
			wait, err := store.ReserveSignIn(ctx, site, at, window, buckets...)
			want(err, nil)
			return wait
		}
		account := NewSignInBucket(site, "account", "operator", 2)
		source := NewSignInBucket(site, "source", "203.0.113.7", 3)
		stranger := NewSignInBucket(site, "account", "nobody", 1)
		legacy := SignInBucket{Digest: SignInBucketDigest(site, "account", "editor"), Limit: 1}
		foreign := NewSignInBucket(otherSite, "account", "editor", 1)
		for range 2 {
			if wait := reserve(site, now, source, account); wait != 0 {
				t.Fatalf("attempt refused early after %s", wait)
			}
		}
		if wait := reserve(site, now, account); wait != window {
			t.Fatalf("locked account waits %s", wait)
		}
		reserve(site, now, stranger)
		reserve(site, now, legacy)
		reserve(otherSite, now, foreign)
		_, err := store.ReserveSignIn(ctx, site, now, window, SignInBucket{Digest: [32]byte{1}, Limit: 1, Scope: "Not a scope"})
		want(err, ErrInvalid)

		report, err := store.SignInLockouts(ctx, site)
		want(err, nil)
		if len(report.Accounts) != 1 || report.Accounts[0].UserID != operator || report.Accounts[0].Username != "operator" ||
			report.Accounts[0].Scope != "account" || report.Accounts[0].Attempts != 2 || report.Accounts[0].Limit != 2 ||
			!report.Accounts[0].Until.Equal(now.Add(window)) {
			t.Fatalf("unexpected locked accounts %+v", report.Accounts)
		}
		// The source has one attempt left; the stranger's name matches no account.
		if report.Scopes["account"] != 2 || report.Scopes["source"] != 0 || len(report.Scopes) != 1 {
			t.Fatalf("unexpected scope counts %v", report.Scopes)
		}
		// The editor's bucket has no scope, like buckets written before scopes were
		// stored: it counts as unscoped, never as an account, until a refused attempt
		// records its scope.
		if report.Unscoped != 1 {
			t.Fatalf("unscoped buckets %d, want 1", report.Unscoped)
		}
		if wait := reserve(site, now, NewSignInBucket(site, "account", "editor", 1)); wait != window {
			t.Fatalf("legacy bucket waits %s", wait)
		}
		// Lowering a limit is reported from the next attempt on.
		reserve(site, now, NewSignInBucket(site, "source", "203.0.113.7", 2))
		report, err = store.SignInLockouts(ctx, site)
		want(err, nil)
		names := map[string]bool{}
		for _, lock := range report.Accounts {
			names[lock.Username] = true
		}
		if report.Scopes["source"] != 1 || report.Scopes["account"] != 3 || report.Unscoped != 0 || len(names) != 2 || !names["operator"] || !names["editor"] {
			t.Fatalf("scoped report after new attempts: %+v", report)
		}

		cleared, err := store.ClearSignInLockout(ctx, site, operator)
		want(err, nil)
		if !cleared {
			t.Fatal("clearing a locked account removed nothing")
		}
		if wait := reserve(site, now, account); wait != 0 {
			t.Fatal("a cleared account stayed locked")
		}
		cleared, err = store.ClearSignInLockout(ctx, site, second)
		want(err, nil)
		if cleared {
			t.Fatal("an account without attempts reported a cleared bucket")
		}
		_, err = store.ClearSignInLockout(ctx, otherSite, operator)
		want(err, ErrNotFound)

		// Expired buckets are no longer lockouts.
		store.now = func() time.Time { return now.Add(window) }
		report, err = store.SignInLockouts(ctx, site)
		store.now = func() time.Time { return now }
		want(err, nil)
		if len(report.Accounts) != 0 || len(report.Scopes) != 0 {
			t.Fatalf("expired buckets reported: %+v", report)
		}
		foreignReport, err := store.SignInLockouts(ctx, otherSite)
		want(err, nil)
		if len(foreignReport.Accounts) != 1 || foreignReport.Accounts[0].Username != "editor" {
			t.Fatalf("site isolation failed: %+v", foreignReport)
		}
	})

	t.Run("IP lists", func(t *testing.T) {
		network, ok := CanonicalIPNetwork("203.0.113.9/24")
		if !ok || network.String() != "203.0.113.0/24" {
			t.Fatalf("canonical network %v %t", network, ok)
		}
		for raw, expected := range map[string]string{"198.51.100.7": "198.51.100.7/32", "::ffff:198.51.100.0/120": "198.51.100.0/24", "2001:DB8::1/48": "2001:db8::/48"} {
			if got, ok := CanonicalIPNetwork(raw); !ok || got.String() != expected {
				t.Fatalf("%s: got %v %t", raw, got, ok)
			}
		}
		for _, raw := range []string{"", "example.test", "fe80::1%eth0", "198.51.100.7/33", "::ffff:0:0/90"} {
			if _, ok := CanonicalIPNetwork(raw); ok {
				t.Fatalf("%q accepted", raw)
			}
		}
		blocked, err := store.AddIPRule(ctx, site, operator, network, "block", "Scanner, Kyiv office report", 0)
		want(err, nil)
		allowed, err := store.AddIPRule(ctx, site, second, netip.MustParsePrefix("203.0.113.7/32"), "allow", "", 0)
		want(err, nil)
		_, err = store.AddIPRule(ctx, site, operator, network, "allow", "", 0)
		want(err, ErrConflict)
		_, err = store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("203.0.113.9/24"), "block", "", 0)
		want(err, ErrInvalid)
		_, err = store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("192.0.2.0/24"), "deny", "", 0)
		want(err, ErrInvalid)
		_, err = store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("192.0.2.0/24"), "block", strings.Repeat("я", 201), 0)
		want(err, ErrInvalid)
		_, err = store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("192.0.2.0/24"), "block", "line\nbreak", 0)
		want(err, ErrInvalid)
		_, err = store.AddIPRule(ctx, otherSite, operator, network, "block", "", 0)
		want(err, nil)
		_, err = store.AddIPRule(ctx, site, operator, netip.MustParsePrefix("2001:db8::/32"), "block", strings.Repeat("я", 200), 0)
		want(err, nil)

		rules, err := store.IPRules(ctx, site)
		want(err, nil)
		if len(rules) != 3 || rules[0].ID != allowed.ID || rules[0].CreatorName != "second" || rules[1].Action != "block" {
			t.Fatalf("unexpected rules %+v", rules)
		}
		var found bool
		for _, rule := range rules {
			if rule.ID == blocked.ID {
				found = rule.Network == network && rule.Note == "Scanner, Kyiv office report" && rule.CreatedBy == operator &&
					rule.CreatorName == "operator" && rule.CreatedAt.Equal(now)
			}
		}
		if !found {
			t.Fatal("the block rule did not round-trip")
		}
		want(store.DeleteIPRule(ctx, site, blocked.ID), nil)
		want(store.DeleteIPRule(ctx, site, blocked.ID), ErrNotFound)
		want(store.DeleteIPRule(ctx, otherSite, allowed.ID), ErrNotFound)
		rules, err = store.IPRules(ctx, site)
		want(err, nil)
		if len(rules) != 2 {
			t.Fatalf("delete left %d rules", len(rules))
		}
	})

	t.Run("authenticator adoption", func(t *testing.T) {
		want(store.EnableUserTOTP(ctx, site, operator, 1, []byte("sealed fixture"), 1, testRecoveryCodes(1)), nil)
		report, err := store.AuthenticatorAdoption(ctx, site)
		want(err, nil)
		byRole := map[string]RoleAdoption{}
		for _, role := range report.Roles {
			byRole[role.Role] = role
		}
		if len(byRole) != 3 || byRole["admin"] != (RoleAdoption{"admin", 2, 1, 0}) || byRole["editor"] != (RoleAdoption{"editor", 1, 0, 0}) ||
			byRole["translator"].Users != 1 {
			t.Fatalf("unexpected adoption %+v", report.Roles)
		}
		if report.OperatorsWithoutTotal != 1 || len(report.OperatorsWithout) != 1 || report.OperatorsWithout[0] != (AccountRef{second, "second"}) {
			t.Fatalf("unexpected operators without authenticator %+v", report.OperatorsWithout)
		}
		_ = editor
	})

	// Downgrades keep saved lists and limits by refusing to drop them. The integrator
	// renumbers these versions with the migrations.
	t.Run("downgrade guards", func(t *testing.T) {
		source, err := newCoreMigrationSource(engine)
		want(err, nil)
		defer source.Close()
		for version, message := range map[uint]string{230: "retained IP allow and block lists", 231: "retained sign-in limits"} {
			down, _, err := source.ReadDown(version)
			want(err, nil)
			if engine == PostgreSQL {
				script, readErr := io.ReadAll(down)
				want(readErr, nil)
				_, err = store.db.ExecContext(ctx, string(script))
			} else {
				err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(down)
			}
			down.Close()
			if err == nil || !strings.Contains(err.Error(), message) {
				t.Fatalf("downgrade %d with retained rows returned %v", version, err)
			}
		}
		want(store.CheckSchema(ctx), nil)
	})
}
