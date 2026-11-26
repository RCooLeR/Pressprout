package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAccountExportContract(t *testing.T) {
	ctx, store, _, _ := contractStore(t, false)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const role, username, verifier = "custom:proofreader", "account-export", "fixture-private-verifier"
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	capabilities := []string{"content.read_draft", "content.preview"}
	_, err := store.SetSiteRole(ctx, contractSite, role, "Proofreader", capabilities, 0)
	check(err)
	user, err := store.CreateSiteUser(ctx, contractSite, username, verifier, UserGrant{Role: role, Locale: "uk", ObjectID: contractContent}, false)
	check(err)
	otherSite := uuid.New()
	otherUser, err := store.CreateSiteUser(ctx, otherSite, username, verifier, UserGrant{Role: "admin"}, true)
	check(err)
	peer, err := store.CreateSiteUser(ctx, contractSite, "other-account", verifier, UserGrant{Role: "admin"}, false)
	check(err)
	login := func(siteID, userID uuid.UUID, key string, expiry time.Time) [32]byte {
		t.Helper()
		digest := sha256.Sum256([]byte(key))
		check(store.CreateUserSession(ctx, siteID, userID, 1, digest, expiry))
		return digest
	}
	credential := login(contractSite, user, "current-fixture-bearer", now.Add(time.Hour))
	login(contractSite, user, "second-fixture-bearer", now.Add(2*time.Hour))
	expired := login(contractSite, user, "expired-fixture-bearer", now)
	login(otherSite, otherUser, "foreign-fixture-bearer", now.Add(4*time.Hour))
	login(contractSite, peer, "peer-fixture-bearer", now.Add(5*time.Hour))

	// A retained row from a different credential generation must not be included
	// even if its timestamp remains valid.
	stale := sha256.Sum256([]byte("stale-fixture-bearer"))
	_, err = store.db.ExecContext(ctx, store.bind(`INSERT INTO user_sessions(site_id,user_id,token_digest,credential_version,expires_at)
		VALUES (?,?,?,?,?)`), store.id(contractSite), store.id(user), stale[:], 2, now.Add(3*time.Hour))
	check(err)

	result, err := store.AccountForExport(ctx, contractSite, credential, now)
	check(err)
	if result.FormatVersion != 1 || result.ExportedAt != now || result.UserID != user || result.SiteID != contractSite ||
		result.Username != username || result.Role != role || result.Locale != "uk" || result.ContentID != contractContent ||
		!slices.Equal(result.Capabilities, capabilities) || result.ActiveSessions != (AccountSessionExport{Count: 2,
		FirstExpiresAt: now.Add(time.Hour), LastExpiresAt: now.Add(2 * time.Hour)}) {
		t.Fatalf("unexpected scoped export: %+v", result)
	}
	encoded, err := json.Marshal(result)
	check(err)
	for _, forbidden := range []string{verifier, "token_digest", "credential_version", "fixture-bearer", otherUser.String(), peer.String()} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("account export contained unrelated or secret data")
		}
	}
	for _, request := range []struct {
		site   uuid.UUID
		digest [32]byte
	}{{otherSite, credential}, {contractSite, expired}, {contractSite, stale}} {
		if _, err = store.AccountForExport(ctx, request.site, request.digest, now); !errors.Is(err, ErrNotFound) {
			t.Fatalf("invalid session selected an export: %v", err)
		}
	}
	check(store.RevokeUserSession(ctx, contractSite, credential))
	if _, err = store.AccountForExport(ctx, contractSite, credential, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked session selected an export: %v", err)
	}
}
