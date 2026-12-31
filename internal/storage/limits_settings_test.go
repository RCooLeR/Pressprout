package storage

import (
	"errors"
	"fmt"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
)

func TestValidateLimitsSettings(t *testing.T) {
	defaults := DefaultLimitsSettings()
	got, err := ValidateLimitsSettings(defaults)
	if err != nil {
		t.Fatalf("defaults rejected: %v", err)
	}
	if got.MaxUploadMiB != 128 || got.MaxImageMegapixels != 50 || got.MCPMaxConcurrentCalls != 4 {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	// Out-of-range single field.
	bad := defaults
	bad.MaxUploadMiB = 0
	if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for max_upload_mib=0, got %v", err)
	}
	bad = defaults
	bad.MaxUploadMiB = 4096
	if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for max_upload_mib=4096, got %v", err)
	}

	// Cross-field invariants.
	bad = defaults
	bad.AgentInboxPerConnection = 500
	bad.AgentInboxPerSite = 200
	if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid when agent_inbox_per_site < agent_inbox_per_connection, got %v", err)
	}
	bad = defaults
	bad.SignInAccountAttempts = 30
	bad.SignInSourceAttempts = 20
	if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid when sign_in_source_attempts < sign_in_account_attempts, got %v", err)
	}
	bad = defaults
	bad.HTMLCacheMaxMiB = 8
	bad.HTMLCacheMaxEntryKiB = 8192
	if _, err := ValidateLimitsSettings(bad); err != nil {
		t.Fatalf("8 MiB == 8192 KiB should be allowed, got %v", err)
	}
	bad = defaults
	bad.AnalyticsRetentionDays = 30
	bad.AnalyticsSearchRetentionDays = 60
	if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid when search retention exceeds analytics retention, got %v", err)
	}

	// Revision retention settings: 0 disables automatic pruning; 1..1000 / 1..3650 valid.
	okRev := defaults
	okRev.RevisionKeepLatest = 1000
	okRev.RevisionKeepDays = 3650
	if _, err := ValidateLimitsSettings(okRev); err != nil {
		t.Fatalf("valid revision retention bounds rejected: %v", err)
	}
	for _, tc := range []struct {
		name       string
		keepLatest int
		keepDays   int
	}{
		{"negative_latest", -1, 0},
		{"too_many_latest", 1001, 0},
		{"negative_days", 0, -1},
		{"too_many_days", 0, 3651},
	} {
		bad = defaults
		bad.RevisionKeepLatest = tc.keepLatest
		bad.RevisionKeepDays = tc.keepDays
		if _, err := ValidateLimitsSettings(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: expected ErrInvalid, got %v", tc.name, err)
		}
	}

	// Partial JSON overlay inherits defaults for omitted keys.
	overlaid, err := decodeLimitsOverlay([]byte(`{"max_upload_mib":256,"max_menu_items":600}`))
	if err != nil {
		t.Fatalf("decodeLimitsOverlay failed: %v", err)
	}
	if overlaid.MaxUploadMiB != 256 || overlaid.MaxMenuItems != 600 || overlaid.MaxPageTreeNodes != defaults.MaxPageTreeNodes ||
		overlaid.RevisionKeepLatest != 0 || overlaid.RevisionKeepDays != 0 {
		t.Fatalf("unexpected overlay result: %+v", overlaid)
	}

	// SetLimits rejects stale lower-version overwrites.
	var s Store
	v2 := defaults
	v2.Version = 2
	v2.MaxUploadMiB = 256
	s.SetLimits(v2)
	v1 := defaults
	v1.Version = 1
	v1.MaxUploadMiB = 64
	s.SetLimits(v1)
	if got := s.Limits(); got.Version != 2 || got.MaxUploadMiB != 256 {
		t.Fatalf("stale version overwrote active limits: %+v", got)
	}
}

func TestLimitsSettingsContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// Verify migrations 490-493 cleanly downgrade to 489 and re-apply to 493 on this engine.
	func() {
		db, err := openPool(engine, dsn, true)
		must(err)
		defer db.Close()
		source, err := newCoreMigrationSource(engine)
		must(err)
		driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
		must(err)
		runner, err := migrate.NewWithInstance("iofs", source, string(engine), driver)
		must(err)
		defer runner.Close()
		must(runner.Migrate(489))
		must(runner.Migrate(coreSchemaVersion))
	}()
	site, host, kind := uuid.New(), uuid.New(), uuid.New()
	must(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: kind, Namespace: "core", Key: "page", Label: "Page"}))
	admin := analyticsOperationSession(t, store, site, "limits-admin", UserGrant{Role: "admin"}, true)
	editor := analyticsOperationSession(t, store, site, "limits-editor", UserGrant{Role: "editor"}, false)

	// Unsaved site reads default limits at version 0.
	initial, err := store.ReadLimitsSettings(ctx, site)
	must(err)
	if initial.Version != 0 || initial.MaxUploadMiB != DefaultLimitsSettings().MaxUploadMiB {
		t.Fatalf("unexpected initial limits: %+v", initial)
	}

	// Non-operator is forbidden.
	updated := DefaultLimitsSettings()
	updated.MaxUploadMiB = 256
	updated.MaxPageTreeDepth = 12
	updated.MaxSiteLocales = 50
	if _, err := store.SaveLimitsSettings(ctx, editor, 0, updated); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor save: got %v, want ErrForbidden", err)
	}

	// Stale expected version conflicts before first save.
	if _, err := store.SaveLimitsSettings(ctx, admin, 1, updated); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale initial save: got %v, want ErrConflict", err)
	}

	// First save succeeds and updates store.Limits().
	saved, err := store.SaveLimitsSettings(ctx, admin, 0, updated)
	must(err)
	if saved.Version != 1 || saved.MaxUploadMiB != 256 || saved.MaxPageTreeDepth != 12 || store.Limits().MaxPageTreeDepth != 12 {
		t.Fatalf("first save mismatch: saved=%+v live=%+v", saved, store.Limits())
	}

	// Re-using expected version 0 conflicts.
	if _, err := store.SaveLimitsSettings(ctx, admin, 0, updated); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate initial save: got %v, want ErrConflict", err)
	}

	// Second save advances version and round-trips from DB.
	updated.MaxMenuItems = 500
	saved2, err := store.SaveLimitsSettings(ctx, admin, 1, updated)
	must(err)
	if saved2.Version != 2 || saved2.MaxMenuItems != 500 {
		t.Fatalf("second save mismatch: %+v", saved2)
	}
	reloaded, err := store.ReadLimitsSettings(ctx, site)
	must(err)
	if reloaded.Version != 2 || reloaded.MaxUploadMiB != 256 || reloaded.MaxMenuItems != 500 || reloaded.MaxPageTreeDepth != 12 {
		t.Fatalf("reloaded limits mismatch: %+v", reloaded)
	}

	// Migration 491: reading_settings allows >32 locales and posts_per_page/feed_items up to 500.
	locales := make([]HomepageLocale, 0, 40)
	for i := range 40 {
		locales = append(locales, HomepageLocale{Locale: fmt.Sprintf("en-x-l%02d", i)})
	}
	reading := defaultReadingSettings()
	reading.DefaultLocale = locales[0].Locale
	reading.Locales = locales
	reading.PostsPerPage = 250
	reading.FeedItems = 250
	savedReading, err := store.SetReadingSettings(ctx, site, host, 0, reading)
	must(err)
	if len(savedReading.Locales) != 40 || savedReading.PostsPerPage != 250 || savedReading.FeedItems != 250 {
		t.Fatalf("relaxed reading settings did not persist: %+v", savedReading)
	}

	// Migration 492: agent_settings allows connection_lifetime_hours up to 8760.
	savedAgent, err := store.SetAgentSettings(ctx, admin, 0, AgentSettings{ConnectionLifetimeHours: 2000})
	must(err)
	if savedAgent.ConnectionLifetimeHours != 2000 {
		t.Fatalf("relaxed agent connection lifetime did not persist: %+v", savedAgent)
	}

	// Migration 493: page_tree allows depth 12 (ancestry length 408 bytes > legacy 400).
	var parentGroup uuid.UUID
	treeVersion, err := store.PageTreeVersion(ctx, site)
	must(err)
	for depth := range 12 {
		item, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: site, TypeID: kind, OwnerID: admin.ActorID, EditorID: admin.ActorID,
			Locale: "en", Title: fmt.Sprintf("Depth %d", depth), Slug: fmt.Sprintf("depth-%d", depth), Body: []byte("[]"),
		})
		must(err)
		treeVersion, err = store.PlacePageTreeNode(ctx, site, item.TranslationGroupID, parentGroup, 0, treeVersion)
		must(err)
		parentGroup = item.TranslationGroupID
	}
	// A 13th level is rejected because MaxPageTreeDepth is 12.
	tooDeep, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: site, TypeID: kind, OwnerID: admin.ActorID, EditorID: admin.ActorID,
		Locale: "en", Title: "Depth 12", Slug: "depth-12", Body: []byte("[]"),
	})
	must(err)
	if _, err := store.PlacePageTreeNode(ctx, site, tooDeep.TranslationGroupID, parentGroup, 0, treeVersion); !errors.Is(err, ErrPageTreePlacement) {
		t.Fatalf("expected ErrPageTreePlacement at depth 13, got %v", err)
	}
}
