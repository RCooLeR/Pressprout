package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAccountInvitationContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	site := uuid.New()
	cleanupPasswordRecoveryFixture(t, ctx, store, site)
	t.Cleanup(func() {
		if _, err := store.db.ExecContext(ctx, store.bind("DELETE FROM site_user_grant_changes WHERE site_id=?"), store.id(site)); err != nil {
			t.Errorf("delete disposable grant history: %v", err)
		}
	})
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	admin, err := store.CreateSiteUser(ctx, site, "operator", "verifier", UserGrant{Role: "admin"}, false)
	want(err, nil)
	editor, err := store.CreateSiteUser(ctx, site, "editor", "verifier", UserGrant{Role: "editor"}, false)
	want(err, nil)
	digest := func(key string) [32]byte { return sha256.Sum256([]byte(key)) }
	valid := func(key string, expected bool) {
		t.Helper()
		ok, err := store.PasswordResetValid(ctx, site, digest(key))
		if err != nil || ok != expected {
			t.Fatalf("challenge %s validity = %v, %v, want %v", key, ok, err, expected)
		}
	}
	expiresWithin := func(user uuid.UUID, low, high time.Duration) {
		t.Helper()
		var expires time.Time
		want(store.db.QueryRowContext(ctx, store.bind(`SELECT expires_at FROM site_user_recovery WHERE site_id=? AND user_id=?`),
			store.id(site), store.id(user)).Scan(&expires), nil)
		if left := time.Until(expires); left < low || left > high {
			t.Fatalf("link expires in %s, want between %s and %s", left, low, high)
		}
	}
	grant := UserGrant{Role: "editor"}
	authority := map[uuid.UUID]EditorialAuthority{admin: managedTestSession(t, store, site, admin), editor: managedTestSession(t, store, site, editor)}
	invite := func(actor uuid.UUID, username, email, key string) (ManagedSiteUser, error) {
		return store.CreateInvitedSiteUser(ctx, authority[actor], username, "unknowable", grant, email, digest(key), recoveryTestMail(site, key))
	}
	revoked := authority[admin]
	revoked.SessionDigest = digest("revoked")
	_, err = store.CreateInvitedSiteUser(ctx, revoked, "newcomer", "unknowable", UserGrant{Role: "admin"}, "newcomer@example.test", digest("stale"), recoveryTestMail(site, "stale"))
	want(err, ErrEditorialCredentials)

	_, err = invite(admin, "newcomer", "not an address", "bad-address")
	want(err, ErrInvalid)
	_, err = invite(editor, "newcomer", "newcomer@example.test", "not-operator")
	want(err, ErrForbidden)
	buildErr := errors.New("mail builder failed")
	_, err = store.CreateInvitedSiteUser(ctx, authority[admin], "newcomer", "unknowable", grant, "newcomer@example.test", digest("failed"),
		func(string) (MailIntent, error) { return MailIntent{}, buildErr })
	want(err, buildErr)
	_, err = store.SiteUserCredential(ctx, site, "newcomer")
	want(err, ErrNotFound)

	invited, err := invite(admin, "newcomer", "newcomer@example.test", "invite")
	want(err, nil)
	valid("invite", true)
	expiresWithin(invited.UserID, InvitationLifetime-time.Hour, InvitationLifetime+time.Minute)
	status, err := store.RecoveryEmailStatus(ctx, site, invited.UserID)
	if err != nil || status.Email != "newcomer@example.test" {
		t.Fatalf("invited recovery address = %+v, %v", status, err)
	}
	_, err = invite(admin, "newcomer", "other@example.test", "taken")
	want(err, ErrConflict)

	reset := func(actor, user uuid.UUID, key string) error {
		return store.RequestManagedPasswordReset(ctx, site, actor, user, digest(key), func(email, username string) (MailIntent, error) {
			if username != "newcomer" {
				t.Fatalf("reset mail built for %q", username)
			}
			return recoveryTestMail(site, key)(email)
		})
	}
	want(reset(admin, invited.UserID, "early"), ErrResetPending)
	want(store.ConsumePasswordReset(ctx, site, digest("invite"), "chosen", nil), nil)
	valid("invite", false)

	want(reset(editor, invited.UserID, "not-operator"), ErrForbidden)
	want(reset(admin, uuid.New(), "missing"), ErrNotFound)
	want(store.RequestManagedPasswordReset(ctx, site, admin, editor, digest("no-address"), func(string, string) (MailIntent, error) {
		t.Fatal("mail built for an account without a recovery address")
		return MailIntent{}, nil
	}), ErrNoRecoveryAddress)
	want(reset(admin, invited.UserID, "operator-reset"), nil)
	valid("operator-reset", true)
	expiresWithin(invited.UserID, passwordResetLifetime-time.Minute, passwordResetLifetime+time.Minute)
	want(reset(admin, invited.UserID, "again"), ErrResetPending)
	valid("again", false)

	entries, err := store.AccountAudit(ctx, site, admin, AccountAuditQuery{UserID: invited.UserID}, 10)
	want(err, nil)
	actions := map[string]uuid.UUID{}
	for _, entry := range entries {
		actions[entry.Action] = entry.ActorID
	}
	if actions[AuditAccountInvited] != admin || actions[AuditPasswordResetSent] != admin {
		t.Fatalf("audit = %+v", actions)
	}
}
