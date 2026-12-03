package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestReadingSettingsOperatorEligibility(t *testing.T) {
	for _, op := range []string{"getReadingSettings", "setReadingSettings"} {
		for _, grant := range []UserGrant{{Role: "admin"}, {Role: "editor"}, {Role: "publisher"}, {Role: "translator"}, {Role: "admin", Locale: "en"}, {Role: "admin", ObjectID: uuid.New()}} {
			want := grant.Role == "admin" && grant.Locale == "" && grant.ObjectID == uuid.Nil
			if AllowsSiteOperation(grant, op) != want || AllowsPerCallOperation(grant, op) != want {
				t.Fatal("Reading operation changed native operator policy")
			}
		}
	}
}
func TestReadingSettingsOperationsContract(t *testing.T) {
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
			t.Fatal("Reading accepted invalid current issuing authority")
		}
	}
	admin := analyticsOperationSession(t, s, contractSite, "reading-operations-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, s, contractSite, "reading-operations-editor", UserGrant{Role: "editor"}, false)
	host, other := uuid.New(), uuid.New()
	for _, op := range []string{"getReadingSettings", "setReadingSettings"} {
		_, err := s.PrepareSiteOperation(ctx, OperationAuthority(editor), op)
		denied(err)
	}
	for _, scope := range []PersonalKeyScope{{Locale: "en"}, {TypeID: &contractType}, {ContentID: &contractContent}} {
		_, err := s.CreatePersonalKey(ctx, admin, "Invalid Reading selector", PersonalKeyPolicy{Operations: []string{"getReadingSettings"}, Scope: scope, ExpiresAt: now.Add(time.Hour)})
		denied(err)
	}
	policy := PersonalKeyPolicy{Operations: []string{"getReadingSettings", "setReadingSettings"}, ExpiresAt: now.Add(time.Hour)}
	issued, err := s.CreatePersonalKey(ctx, admin, "Reading settings", policy)
	must(err)
	_, digest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	key := OperationAuthority{Kind: EditorialPersonalKey, SiteID: contractSite, ActorID: admin.ActorID, ExpectedEpoch: admin.ExpectedEpoch, KeyID: issued.Key.ID, KeyVersion: 1, KeyDigest: digest, Operation: "setReadingSettings"}
	title, tagline := "Garden", "Native profile"
	size, items, mode := 7, 9, "excerpt"
	input := ReadingSettingsChange{DefaultLocale: "en", Locales: []ReadingLocaleChange{{Locale: "en", SiteTitle: &title, Tagline: &tagline}}, PostsPerPage: &size, FeedItems: &items, FeedContent: &mode}
	saved, err := s.WriteOperationReadingSettings(ctx, key, host, 0, input)
	must(err)
	if saved.Settings.Version != 1 || saved.Settings.PostsPerPage != 7 || saved.Settings.FeedItems != 9 || saved.Settings.FeedContent != "excerpt" || !saved.Release.Committed() {
		t.Fatal("native Reading DTO or commit marker lost")
	}
	must(s.FenceOperationRelease(ctx, saved.Release))
	// Omitted values retain the native locked profile/feed/page settings.
	input = ReadingSettingsChange{DefaultLocale: "en", Locales: []ReadingLocaleChange{{Locale: "en"}}}
	same, err := s.WriteOperationReadingSettings(ctx, key, host, 1, input)
	must(err)
	if same.Settings.Version != 1 || same.Settings.Locales[0].SiteTitle != title || same.Settings.FeedItems != 9 {
		t.Fatal("omitted Reading values did not preserve native no-op")
	}
	stale, err := s.WriteOperationReadingSettings(ctx, key, host, 0, input)
	must(err)
	if !stale.Conflict || stale.Settings.Version != 1 || stale.Release.Committed() {
		t.Fatal("stale Reading CAS committed")
	}
	wrong := key
	wrong.Operation = "getReadingSettings"
	_, err = s.WriteOperationReadingSettings(ctx, wrong, host, 1, input)
	denied(err)
	wrong = key
	wrong.ExpectedEpoch = uuid.New()
	_, err = s.WriteOperationReadingSettings(ctx, wrong, host, 1, input)
	if !errors.Is(err, ErrEditorialCredentials) {
		t.Fatal("Reading accepted a key with a mismatched issuing epoch", err)
	}
	// Session authority reaches the global recovery epoch check; key authority
	// rejects its own mismatched persisted epoch earlier as invalid credentials.
	staleSession := OperationAuthority(admin)
	staleSession.ExpectedEpoch = uuid.New()
	_, err = s.WriteOperationReadingSettings(ctx, staleSession, host, 1, input)
	if !errors.Is(err, ErrRestoreMaintenance) {
		t.Fatal("Reading ignored the session restore epoch", err)
	}
	bad := input
	bad.Locales = []ReadingLocaleChange{{Locale: "en", ContentID: &contractContent}}
	_, err = s.WriteOperationReadingSettings(ctx, key, host, 1, bad)
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("Reading bypassed native public homepage validation")
	}
	untouched, err := s.ReadingSettings(ctx, contractSite, other)
	must(err)
	if untouched.Version != 0 {
		t.Fatal("Reading changed another publication host")
	}
	// The session must still be live at commit.
	size = 8
	input.PostsPerPage = &size
	s.provisionHook = func(point string) error {
		if point == "reading-settings-operation:before-commit" {
			now = sharedMCPClock.Add(2 * time.Hour)
		}
		return nil
	}
	_, err = s.WriteOperationReadingSettings(ctx, OperationAuthority(admin), host, 1, input)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	config, err := s.ConfigureRemoteMCP(ctx, contractSite, 0, true, sha256.Sum256([]byte("reading-config")))
	must(err)
	oauth := issueAnalyticsOAuth(t, ctx, s, admin, config, "admin:read admin:write", "getReadingSettings", "setReadingSettings")
	a, err := s.LookupRemoteMCPOperation(ctx, oauth.authority, "setReadingSettings")
	must(err)
	changed, err := s.WriteOperationReadingSettings(ctx, a, host, 1, input)
	must(err)
	if changed.Settings.Version != 2 || changed.Settings.PostsPerPage != 8 {
		t.Fatal("OAuth Reading save lost native CAS")
	}
	size = 10
	s.provisionHook = func(point string) error {
		if point == "reading-settings-operation:before-commit" {
			now = sharedMCPClock.Add(16 * time.Minute)
		}
		return nil
	}
	_, err = s.WriteOperationReadingSettings(ctx, a, host, 2, input)
	denied(err)
	s.provisionHook = nil
	now = sharedMCPClock
	current, err := s.ReadingSettings(ctx, contractSite, host)
	must(err)
	if current.Version != 2 || current.PostsPerPage != 8 {
		t.Fatal("expired issuing grant committed Reading save")
	}
	must(s.RevokeRemoteMCP(ctx, contractSite, admin.ActorID, oauth.id, admin.SessionDigest))
	denied(s.FenceOperationRelease(ctx, changed.Release))
	key.Operation = "getReadingSettings"
	release, err := s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	policy.Operations = []string{"setReadingSettings"}
	_, err = s.ReducePersonalKey(ctx, admin, key.KeyID, 1, policy)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	key.Operation = "setReadingSettings"
	key.KeyVersion = 2
	release, err = s.PrepareSiteOperation(ctx, key, key.Operation)
	must(err)
	_, err = s.RevokePersonalKey(ctx, admin, key.KeyID, 2)
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	release, err = s.PrepareSiteOperation(ctx, OperationAuthority(admin), "getReadingSettings")
	must(err)
	backup := analyticsOperationSession(t, s, contractSite, "reading-backup-admin", UserGrant{Role: "admin"}, false)
	_, err = s.SetManagedSiteUserGrant(ctx, contractSite, backup.ActorID, admin.ActorID, 1, UserGrant{Role: "editor"})
	must(err)
	denied(s.FenceOperationRelease(ctx, release))
	must(s.VerifyReadingSettings(ctx))
	must(s.VerifyPersonalKeys(ctx))
	must(s.VerifyRemoteMCPState(ctx))
}

func TestReadingSettingsConcurrentFirstSaveContract(t *testing.T) {
	parent, s, _, _ := contractStore(t, false)
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	admin := analyticsOperationSession(t, s, contractSite, "reading-first-save-admin", UserGrant{Role: "admin"}, true)
	host := uuid.New()
	nativeReady, delegatedReady := make(chan struct{}), make(chan struct{})
	nativeGo, delegatedGo := make(chan struct{}), make(chan struct{})
	var arrivals atomic.Int32
	s.provisionHook = func(point string) error {
		if point != "site-reading:before-first-insert" {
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
			t.Fatal("Reading first-save barrier did not complete")
		}
	}
	native := defaultReadingSettings()
	native.PostsPerPage = 7
	native.Locales[0].SiteTitle = "Native first"
	nativeResult := make(chan error, 1)
	go func() { _, err := s.SetReadingSettings(ctx, contractSite, host, 0, native); nativeResult <- err }()
	wait(nativeReady)
	input := ReadingSettingsChange{DefaultLocale: "en", Locales: []ReadingLocaleChange{{Locale: "en"}}}
	type response struct {
		result OperationReadingSettingsResult
		err    error
	}
	result := make(chan response, 1)
	go func() {
		out, err := s.WriteOperationReadingSettings(ctx, OperationAuthority(admin), host, 0, input)
		result <- response{out, err}
	}()
	wait(delegatedReady)
	close(nativeGo)
	select {
	case err := <-nativeResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native Reading save stalled")
	}
	close(delegatedGo)
	var reply response
	select {
	case reply = <-result:
	case <-ctx.Done():
		t.Fatal("delegated Reading save stalled")
	}
	s.provisionHook = nil
	if reply.err != nil {
		t.Fatal(reply.err)
	}
	if !reply.result.Conflict || reply.result.Release.Committed() || reply.result.Settings.Version != 1 || reply.result.Settings.PostsPerPage != 7 || reply.result.Settings.Locales[0].SiteTitle != "Native first" {
		t.Fatal("concurrent Reading first save lost native CAS/current normalized profile")
	}
	if err := s.FenceOperationRelease(ctx, reply.result.Release); err != nil {
		t.Fatal(err)
	}
}
