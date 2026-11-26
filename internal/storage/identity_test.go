package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIdentityContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	otherSite, object := uuid.New(), uuid.New()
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

	translator := UserGrant{Role: "translator", Locale: "en", ObjectID: object}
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
	if err != nil || current.UserGrant != translator {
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
	var generation int64
	if err = store.db.QueryRowContext(ctx, store.bind(`SELECT generation FROM dependency_generations
		WHERE site_id=? AND scope='access' AND scope_key=''`), store.id(contractSite)).Scan(&generation); err != nil || generation != 3 {
		t.Fatalf("access generation %d, want 3, err %v", generation, err)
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
}
