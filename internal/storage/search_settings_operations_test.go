package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSearchSettingsOperatorEligibility(t *testing.T) {
	for _, op := range []string{"getSearchSettings", "setSearchSettings"} {
		for _, grant := range []UserGrant{{Role: "admin"}, {Role: "editor"}, {Role: "publisher"}, {Role: "admin", Locale: "en"}, {Role: "admin", ObjectID: uuid.New()}} {
			want := grant.Role == "admin" && grant.Locale == "" && grant.ObjectID == uuid.Nil
			if AllowsSiteOperation(grant, op) != want || AllowsPerCallOperation(grant, op) != want {
				t.Fatal("Search operator policy changed")
			}
		}
	}
}

func TestSearchSettingsConcurrentFirstSaveContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	admin := analyticsOperationSession(t, s, contractSite, "search-first-save-admin", UserGrant{Role: "admin"}, true)
	host := uuid.New()
	nativeReady, delegatedReady := make(chan struct{}), make(chan struct{})
	nativeGo, delegatedGo := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "site-search:before-first-insert" {
			return nil
		}
		ready, resume := nativeReady, nativeGo
		if arrivals.Add(1) == 2 {
			ready, resume = delegatedReady, delegatedGo
		}
		close(ready)
		select {
		case <-resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("Search first-save barrier stalled")
		}
	}
	nativeDone := make(chan error, 1)
	go func() {
		_, err := s.SaveSearchSettings(ctx, contractSite, host, 0, SearchSettings{Mode: "keyword"})
		nativeDone <- err
	}()
	wait(nativeReady)
	type response struct {
		result OperationSearchSettingsResult
		err    error
	}
	delegatedDone := make(chan response, 1)
	go func() {
		out, err := s.WriteOperationSearchSettings(ctx, OperationAuthority(admin), host, 0, SearchSettings{Mode: "runtime"}, "")
		delegatedDone <- response{out, err}
	}()
	wait(delegatedReady)
	close(nativeGo)
	select {
	case err := <-nativeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native Search first save stalled")
	}
	close(delegatedGo)
	var reply response
	select {
	case reply = <-delegatedDone:
	case <-ctx.Done():
		t.Fatal("delegated Search first save stalled")
	}
	s.provisionHook = nil
	if reply.err != nil {
		t.Fatal(reply.err)
	}
	if !reply.result.Conflict || reply.result.Release.Committed() || reply.result.Settings.Version != 1 || reply.result.Settings.Mode != "keyword" {
		t.Fatal("concurrent first Search save lost native CAS/current choice")
	}
	if err := s.FenceOperationRelease(ctx, reply.result.Release); err != nil {
		t.Fatal(err)
	}
}
func TestSearchSettingsOperationsContract(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("Search operation accepted invalid issuing authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "search-operations-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, s, contractSite, "search-operations-editor", UserGrant{Role: "editor"}, false)
	host, other := uuid.New(), uuid.New()
	for _, op := range []string{"getSearchSettings", "setSearchSettings"} {
		_, err := s.PrepareSiteOperation(ctx, OperationAuthority(editor), op)
		denied(err)
	}
	for _, scope := range []PersonalKeyScope{{Locale: "en"}, {TypeID: &contractType}, {ContentID: &contractContent}} {
		_, err := s.CreatePersonalKey(ctx, admin, "Scoped Search", PersonalKeyPolicy{Operations: []string{"getSearchSettings"}, Scope: scope, ExpiresAt: now.Add(time.Hour)})
		denied(err)
	}
	policy := PersonalKeyPolicy{Operations: []string{"getSearchSettings", "setSearchSettings"}, ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, admin, "Search settings", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setSearchSettings"}
	profile := strings.Repeat("a", 64)
	saved, err := s.WriteOperationSearchSettings(ctx, key, host, 0, SearchSettings{Mode: "hybrid", ProfileID: profile}, profile)
	must(err)
	if saved.Settings.Version != 1 || !saved.Release.Committed() {
		t.Fatal("Search did not commit native CAS")
	}
	must(s.FenceOperationRelease(ctx, saved.Release))
	same, err := s.WriteOperationSearchSettings(ctx, key, host, 1, SearchSettings{Mode: "hybrid", ProfileID: profile}, profile)
	must(err)
	if same.Settings.Version != 1 {
		t.Fatal("Search no-op advanced version")
	}
	stale, err := s.WriteOperationSearchSettings(ctx, key, host, 0, SearchSettings{Mode: "keyword"}, profile)
	must(err)
	if !stale.Conflict || stale.Settings.Version != 1 || stale.Release.Committed() {
		t.Fatal("Search stale CAS committed")
	}
	_, err = s.WriteOperationSearchSettings(ctx, key, host, 1, SearchSettings{Mode: "hybrid", ProfileID: profile}, strings.Repeat("b", 64))
	if !errors.Is(err, ErrSearchProfileUnavailable) {
		t.Fatal("Search approved an unavailable deployment fingerprint")
	}
	wrong := key
	wrong.Operation = "getSearchSettings"
	_, err = s.WriteOperationSearchSettings(ctx, wrong, host, 1, SearchSettings{Mode: "keyword"}, profile)
	denied(err)
	wrong = key
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.WriteOperationSearchSettings(ctx, wrong, host, 1, SearchSettings{Mode: "keyword"}, profile)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("Search accepted a key with a mismatched issuing epoch")
	}
	staleSession := OperationAuthority(admin)
	staleSession.ExpectedEpoch = uuid.New()
	_, err = s.WriteOperationSearchSettings(ctx, staleSession, host, 1, SearchSettings{Mode: "keyword"}, profile)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("Search ignored the session restore epoch")
	}
	untouched, err := s.SearchSettings(ctx, contractSite, other)
	must(err)
	if untouched.Version != 0 {
		t.Fatal("Search modified another host")
	}
	s.provisionHook = func(point string) error {
		if point == "search-settings-operation:before-commit" {
			now = sharedMCPClock.Add(2 * time.Hour)
		}
		return nil
	}
	_, err = s.WriteOperationSearchSettings(ctx, OperationAuthority(admin), host, 1, SearchSettings{Mode: "keyword"}, profile)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("search-config")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, admin, config, "admin:read admin:write", "getSearchSettings", "setSearchSettings")
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "setSearchSettings")
	must(err)
	changed, err := s.WriteOperationSearchSettings(ctx, a, host, 1, SearchSettings{Mode: "keyword"}, profile)
	must(err)
	if changed.Settings.Version != 2 {
		t.Fatal("OAuth Search did not preserve native CAS")
	}
	s.provisionHook = func(point string) error {
		if point == "search-settings-operation:before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	_, err = s.WriteOperationSearchSettings(ctx, a, host, 2, SearchSettings{Mode: "runtime"}, profile)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err := s.SearchSettings(ctx, contractSite, host)
	must(err)
	if current.Version != 2 || current.Mode != "keyword" {
		t.Fatal("expired authority committed Search")
	}
	must(s.RevokeRemoteMCP(ctx, contractSite, admin.ActorID, oauth.id, admin.SessionDigest))
	denied(s.FenceOperationRelease(ctx, changed.Release))
	key.Operation = "getSearchSettings"
	release, err := s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	policy.Operations = []string{"setSearchSettings"}
	_, err = s.ReducePersonalKey(ctx, admin, key.KeyID, 1, policy)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	key.Operation = "setSearchSettings"
	key.KeyVersion = 2
	release, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	_, err = s.RevokePersonalKey(ctx, admin, key.KeyID, 2)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	release, err = s.PrepareSiteOperation(ctx, OperationAuthority(admin), "getSearchSettings")
	must(err)
	backup := analyticsOperationSession(t, s, contractSite, "search-backup-admin", UserGrant{Role: "admin"}, false)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, backup.ActorID, admin.ActorID, 1, UserGrant{Role: "editor"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	must(s.VerifySearchSettings(ctx))
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}
