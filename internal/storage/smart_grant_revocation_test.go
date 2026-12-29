package storage

import (
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSmartGrantRevocationAndBlastRadiusCounts(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	admin := analyticsOperationSession(t, s, contractSite, "smart-revoke-admin", UserGrant{Role: "admin"}, true)
	targetSessDigest := sha256.Sum256([]byte("smart-revoke-target-session"))
	targetID, err := s.CreateSiteUserWithGrants(ctx, contractSite, "smart-revoke-editor", "fixture-verifier", []Grant{
		{Role: "editor", AllGardens: true, AllLocales: false, Locales: []string{"en"}, AllTypes: true},
	}, false)
	must(err)
	must(s.CreateUserSession(ctx, contractSite, targetID, 1, targetSessDigest, now.Add(2*time.Hour)))
	targetAuth := EditorialAuthority{
		Kind:          EditorialSession,
		SiteID:        contractSite,
		ActorID:       targetID,
		SessionDigest: targetSessDigest,
		ExpectedEpoch: admin.ExpectedEpoch,
	}

	// Issue a live personal key for target.
	keyPolicy := PersonalKeyPolicy{
		Capabilities: []string{"content"},
		ExpiresAt:    now.Add(24 * time.Hour),
	}
	issued, err := s.CreatePersonalKey(ctx, targetAuth, "CI draft key", keyPolicy)
	must(err)
	_, keyDigest, err := ParsePersonalKeyCredential(issued.Credential)
	must(err)
	keyAuth := OperationAuthority{
		Kind:          EditorialPersonalKey,
		SiteID:        contractSite,
		ActorID:       targetID,
		ExpectedEpoch: admin.ExpectedEpoch,
		KeyID:         issued.Key.ID,
		KeyVersion:    1,
		KeyDigest:     keyDigest,
		Operation:     "listMediaSelections",
	}

	// Single-account read reports exact live blast-radius counts (1 session, 1 key, 0 agents).
	view, err := s.ReadManagedSiteUser(ctx, contractSite, admin.ActorID, targetID)
	must(err)
	if view.ActiveSessions == nil || *view.ActiveSessions != 1 ||
		view.ActivePersonalKeys == nil || *view.ActivePersonalKeys != 1 ||
		view.ActiveAgentConnections == nil || *view.ActiveAgentConnections != 0 {
		t.Fatalf("unexpected active credential counts: sess=%v keys=%v agents=%v",
			view.ActiveSessions, view.ActivePersonalKeys, view.ActiveAgentConnections)
	}

	// 1. Widening edit: add locale "uk" -> preserves session & personal key!
	widened, err := s.SetDeskSiteUserGrantsWithOptions(ctx, admin, targetID, view.Version, []Grant{
		{Role: "editor", AllGardens: true, AllLocales: false, Locales: []string{"en", "uk"}, AllTypes: true},
	}, false)
	must(err)
	if widened.CredentialsRevoked == nil || *widened.CredentialsRevoked {
		t.Fatalf("widening edit unexpectedly revoked credentials: %+v", widened)
	}
	if widened.Version != view.Version+1 {
		t.Fatalf("widening version = %d, want %d", widened.Version, view.Version+1)
	}
	liveGrant, err := s.UserForSession(ctx, contractSite, targetSessDigest, now)
	must(err)
	if !liveGrant.Access().CoversLocale(CapContent, "uk") {
		t.Fatalf("preserved session did not observe new locale uk immediately")
	}
	if _, err := s.PrepareSiteOperation(ctx, keyAuth, "listMediaSelections"); err != nil {
		t.Fatalf("preserved personal key failed after widening edit: %v", err)
	}

	// 2. Force-revoke on a widening edit revokes session & personal key when requested.
	forced, err := s.SetDeskSiteUserGrantsWithOptions(ctx, admin, targetID, widened.Version, []Grant{
		{Role: "editor", AllGardens: true, AllLocales: false, Locales: []string{"en", "uk", "de"}, AllTypes: true},
	}, true)
	must(err)
	if forced.CredentialsRevoked == nil || !*forced.CredentialsRevoked {
		t.Fatalf("force-revoke did not report revocation")
	}
	if _, err := s.UserForSession(ctx, contractSite, targetSessDigest, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived force-revoke: err=%v", err)
	}
	if _, err := s.PrepareSiteOperation(ctx, keyAuth, "listMediaSelections"); err == nil {
		t.Fatalf("personal key survived force-revoke")
	}

	// 3. Re-authenticate and test narrowing edit (removing "de") -> mandatory immediate revocation.
	sess2 := sha256.Sum256([]byte("smart-revoke-target-session-2"))
	must(s.CreateUserSession(ctx, contractSite, targetID, forced.Version, sess2, now.Add(2*time.Hour)))
	narrowed, err := s.SetDeskSiteUserGrantsWithOptions(ctx, admin, targetID, forced.Version, []Grant{
		{Role: "editor", AllGardens: true, AllLocales: false, Locales: []string{"en", "uk"}, AllTypes: true},
	}, false)
	must(err)
	if narrowed.CredentialsRevoked == nil || !*narrowed.CredentialsRevoked {
		t.Fatalf("narrowing edit did not revoke credentials")
	}
	if _, err := s.UserForSession(ctx, contractSite, sess2, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session survived narrowing edit: err=%v", err)
	}
}

func TestGardenAdminReadingSettingsScope(t *testing.T) {
	ctx, s, _, _ := contractStore(t, false)
	now := sharedMCPClock
	s.now = func() time.Time { return now }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	admin := analyticsOperationSession(t, s, contractSite, "ga-reading-admin", UserGrant{Role: "admin"}, true)
	mainHost := uuid.New()
	_, err := s.SetReadingSettings(ctx, contractSite, mainHost, 0, ReadingSettings{
		DefaultLocale: "en",
		Locales:       []HomepageLocale{{Locale: "en"}},
		PostsPerPage:  10,
		FeedItems:     10,
		FeedContent:   "links",
	})
	must(err)
	gA, err := s.CreateGarden(ctx, CreateGardenInput{
		SiteID: contractSite, ActorID: admin.ActorID,
		Key: "docs", Name: "Docs", Address: "docs", SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)
	gB, err := s.CreateGarden(ctx, CreateGardenInput{
		SiteID: contractSite, ActorID: admin.ActorID,
		Key: "blog", Name: "Blog", Address: "blog", SegmentsBeforeLanguage: 1, AllTypes: true, DefaultLocale: "en", Locales: []string{"en"},
	})
	must(err)

	gaID, err := s.CreateSiteUserWithGrants(ctx, contractSite, "docs-garden-admin", "fixture-verifier", []Grant{
		{Role: "garden_admin", AllGardens: false, Gardens: []uuid.UUID{gA.GardenID}, AllLocales: true, AllTypes: true},
	}, false)
	must(err)
	gaSess := sha256.Sum256([]byte("docs-ga-session"))
	must(s.CreateUserSession(ctx, contractSite, gaID, 1, gaSess, now.Add(2*time.Hour)))
	gaAuth := OperationAuthority{
		Kind:          EditorialSession,
		SiteID:        contractSite,
		ActorID:       gaID,
		SessionDigest: gaSess,
		ExpectedEpoch: admin.ExpectedEpoch,
	}

	// Managed garden gA: allowed to update reading settings!
	rsA, err := s.ReadingSettings(ctx, contractSite, gA.GardenID)
	must(err)
	perPage := 15
	res, err := s.WriteOperationReadingSettings(ctx, gaAuth, gA.GardenID, rsA.Version, ReadingSettingsChange{
		DefaultLocale: "en",
		PostsPerPage:  &perPage,
		Locales:       []ReadingLocaleChange{{Locale: "en"}},
	})
	must(err)
	if res.Settings.PostsPerPage != 15 {
		t.Fatalf("garden_admin reading write got PostsPerPage=%d, want 15", res.Settings.PostsPerPage)
	}

	// Foreign garden gB and mainHost: strictly refused!
	rsB, err := s.ReadingSettings(ctx, contractSite, gB.GardenID)
	must(err)
	if _, err := s.WriteOperationReadingSettings(ctx, gaAuth, gB.GardenID, rsB.Version, ReadingSettingsChange{
		DefaultLocale: "en",
		PostsPerPage:  &perPage,
		Locales:       []ReadingLocaleChange{{Locale: "en"}},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin wrote foreign garden reading settings: err=%v, want ErrForbidden", err)
	}
	rsMain, err := s.ReadingSettings(ctx, contractSite, mainHost)
	must(err)
	if _, err := s.WriteOperationReadingSettings(ctx, gaAuth, mainHost, rsMain.Version, ReadingSettingsChange{
		DefaultLocale: "en",
		PostsPerPage:  &perPage,
		Locales:       []ReadingLocaleChange{{Locale: "en"}},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("garden_admin wrote main garden reading settings: err=%v, want ErrForbidden", err)
	}
}
