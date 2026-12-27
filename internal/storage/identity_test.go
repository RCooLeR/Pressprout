package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func addSuccessorAdmin(t *testing.T, store *Store, site uuid.UUID) {
	t.Helper()
	if _, err := store.CreateSiteUser(t.Context(), site, "successor-admin", "fixture-verifier", UserGrant{Role: "admin"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	otherSite := uuid.New()
	now := time.Unix(1_800_000_000, 0).UTC()
	store.now = func() time.Time { return now }

	admin := UserGrant{Role: "admin"}
	user, err := store.CreateSiteUser(ctx, contractSite, "test-account", "fixture-verifier", admin, true)
	if err != nil || user == uuid.Nil {
		t.Fatalf("bootstrap returned %v, %v", user, err)
	}
	if _, err = store.CreateSiteUser(ctx, contractSite, "another-account", "fixture-verifier", admin, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted a second bootstrap: %v", err)
	}
	if _, err = store.CreateSiteUser(ctx, otherSite, "test-account", "other-fixture-verifier", admin, true); err != nil {
		t.Fatalf("another site could not create the same username: %v", err)
	}
	account, err := store.SiteUserCredential(ctx, contractSite, "test-account")
	if err != nil || account.UserID != user || account.Verifier != "fixture-verifier" || account.Version != 1 {
		t.Fatalf("credential identity/version mismatch: %v", err)
	}
	token := sha256.Sum256([]byte("fixture-token"))
	if err = store.CreateUserSession(ctx, contractSite, user, account.Version, token, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	current, err := store.UserForSession(ctx, contractSite, token, now)
	if err != nil || current.UserID != user || current.Role != "admin" || current.Username != "test-account" {
		t.Fatalf("lookup did not return expected grant: %+v, %v", current, err)
	}
	if _, err = store.UserForSession(ctx, otherSite, token, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session crossed site boundary: %v", err)
	}
	if _, err = store.UserForSession(ctx, contractSite, token, now.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session was valid at expiry: %v", err)
	}

	addSuccessorAdmin(t, store, contractSite)
	translator := UserGrant{Role: "translator", Locale: "en"}
	if err = store.ChangeSiteUserGrant(ctx, contractSite, "test-account", translator); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UserForSession(ctx, contractSite, token, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("grant change left an old session active: %v", err)
	}
	if err = store.CreateUserSession(ctx, contractSite, user, account.Version, token, now.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("accepted a stale grant or verifier: %v", err)
	}
	expectedVersion := account.Version + 1
	account, err = store.SiteUserCredential(ctx, contractSite, "test-account")
	if err != nil || account.Version != expectedVersion {
		t.Fatalf("credential version %d, %v", account.Version, err)
	}
	if err = store.CreateUserSession(ctx, contractSite, user, account.Version, token, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	current, err = store.UserForSession(ctx, contractSite, token, now)
	if err != nil || current.Role != translator.Role || current.Locale != translator.Locale || !current.Access().Equal(UserGrant{UserID: user, Role: translator.Role, Locale: translator.Locale}.Access()) {
		t.Fatalf("did not resolve updated grant: %+v, %v", current, err)
	}
	if err = store.RevokeUserSession(ctx, contractSite, token); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UserForSession(ctx, contractSite, token, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked session still active: %v", err)
	}
	if err = store.CreateUserSession(ctx, contractSite, user, account.Version, token, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = store.RecoverSiteUser(ctx, contractSite, "test-account", "replacement-verifier"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UserForSession(ctx, contractSite, token, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("password recovery left an old session active: %v", err)
	}
	recovered, err := store.SiteUserCredential(ctx, contractSite, "test-account")
	if err != nil || recovered.Version != account.Version+1 || recovered.Verifier != "replacement-verifier" {
		t.Fatalf("credential recovery failed: %v", err)
	}
	// Bootstrap, the successor grant, demotion and recovery each invalidate access.
	var generation int64
	if err = store.db.QueryRowContext(ctx, store.bind(`SELECT generation FROM dependency_generations
		WHERE site_id=? AND scope='access' AND scope_key=''`), store.id(contractSite)).Scan(&generation); err != nil || generation != 4 {
		t.Fatalf("access generation %d, want 4, err %v", generation, err)
	}

	bucket := SignInBucket{Digest: sha256.Sum256([]byte("fixture-bucket")), Limit: 1}
	window := time.Minute
	for _, attempt := range []struct {
		site uuid.UUID
		when time.Time
		wait time.Duration
	}{{contractSite, now, 0}, {contractSite, now.Add(time.Second), window - time.Second},
		{otherSite, now, 0}, {contractSite, now.Add(window), 0}} {
		wait, err := store.ReserveSignIn(ctx, attempt.site, attempt.when, window, bucket)
		if err != nil || wait != attempt.wait {
			t.Fatalf("rate-limit wait %s, want %s, err %v", wait, attempt.wait, err)
		}
	}
	// Competing handovers may each see a successor before either starts.
	addSuccessorAdmin(t, store, otherSite)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, username := range []string{"test-account", "successor-admin"} {
		go func() {
			<-start
			results <- store.ChangeSiteUserGrant(ctx, otherSite, username, translator)
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrLastAdministrator) {
		t.Fatalf("simultaneous demotions returned %v and %v", first, second)
	}

	// The holder's own sign-in changes from the profile screen.
	holderSite := uuid.New()
	holder, err := store.CreateSiteUser(ctx, holderSite, "holder", "first-verifier", UserGrant{Role: "editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	keep, other, stale := sha256.Sum256([]byte("keep")), sha256.Sum256([]byte("other")), sha256.Sum256([]byte("stale"))
	for _, session := range []struct {
		digest  [32]byte
		expires time.Time
	}{{keep, now.Add(2 * time.Hour)}, {other, now.Add(time.Hour)}, {stale, now.Add(time.Minute)}} {
		if err = store.CreateUserSession(ctx, holderSite, holder, 1, session.digest, session.expires); err != nil {
			t.Fatal(err)
		}
	}
	issued := now
	now = now.Add(2 * time.Minute)
	sessions, err := store.UserSessions(ctx, holderSite, holder)
	if err != nil || len(sessions) != 2 || sessions[0].Digest != keep || !sessions[0].ExpiresAt.Equal(issued.Add(2*time.Hour)) || sessions[1].Digest != other {
		t.Fatalf("live sessions %+v, %v", sessions, err)
	}
	if sessions, err = store.UserSessions(ctx, contractSite, holder); err != nil || len(sessions) != 0 {
		t.Fatalf("another site listed the holder's sessions: %+v, %v", sessions, err)
	}
	if _, err = store.RevokeOtherUserSessions(ctx, holderSite, holder, stale); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired session ended the others: %v", err)
	}
	ended, err := store.RevokeOtherUserSessions(ctx, holderSite, holder, keep)
	if err != nil || ended != 1 {
		t.Fatalf("ended %d sessions, %v", ended, err)
	}
	if sessions, err = store.UserSessions(ctx, holderSite, holder); err != nil || len(sessions) != 1 || sessions[0].Digest != keep {
		t.Fatalf("sessions after ending the others %+v, %v", sessions, err)
	}
	if err = store.ReplaceSiteUserPassword(ctx, holderSite, holder, 2, "second-verifier"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stale credential version replaced the password: %v", err)
	}
	if err = store.ReplaceSiteUserPassword(ctx, holderSite, holder, 1, "second-verifier"); err != nil {
		t.Fatal(err)
	}
	replaced, err := store.SiteUserCredential(ctx, holderSite, "holder")
	if err != nil || replaced.Verifier != "second-verifier" || replaced.Version != 2 {
		t.Fatalf("replaced credential %+v, %v", replaced, err)
	}
	if _, err = store.UserForSession(ctx, holderSite, keep, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a password change kept a session: %v", err)
	}
	if linked, err := store.FederatedIdentityLinked(ctx, holderSite, holder); err != nil || linked {
		t.Fatalf("linked before linking: %v, %v", linked, err)
	}
	if err = store.UnlinkUserFederatedIdentity(ctx, holderSite, holder, 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("unlinking without a link: %v", err)
	}
	if err = store.LinkFederatedIdentity(ctx, holderSite, holder, "https://idp.example", "holder-subject"); err != nil {
		t.Fatal(err)
	}
	if linked, err := store.FederatedIdentityLinked(ctx, holderSite, holder); err != nil || !linked {
		t.Fatalf("link not reported: %v, %v", linked, err)
	}
	if err = store.CreateUserSession(ctx, holderSite, holder, 2, keep, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = store.UnlinkUserFederatedIdentity(ctx, holderSite, holder, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a stale credential version unlinked: %v", err)
	}
	if err = store.UnlinkUserFederatedIdentity(ctx, holderSite, holder, 2); err != nil {
		t.Fatal(err)
	}
	if linked, err := store.FederatedIdentityLinked(ctx, holderSite, holder); err != nil || linked {
		t.Fatalf("link kept after unlinking: %v, %v", linked, err)
	}
	if _, err = store.UserForSession(ctx, holderSite, keep, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unlinking kept a session: %v", err)
	}
}
