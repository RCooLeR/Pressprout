package storage

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestModuleOverrideDocument(t *testing.T) {
	const key = "library.reading-time"
	values, err := decodeModuleOverrides(sql.NullString{Valid: true, String: `{"library.reading-time":1000000}`})
	if err != nil || values[key] != 1_000_000 {
		t.Fatalf("valid override = %v, %v", values, err)
	}
	for _, raw := range []string{
		`[]`, `null`, `{}`, `{"reading-time":5}`,
		`{"library.reading-time":0}`, `{"library.reading-time":1000001}`,
		`{"library.reading-time":null}`, `{"library.reading-time":1.0}`,
		`{"library.reading-time":5,"library.reading-time":6}`,
	} {
		if _, err := decodeModuleOverrides(sql.NullString{Valid: true, String: raw}); !errors.Is(err, ErrInvalid) {
			t.Errorf("malformed override accepted: %s, %v", raw, err)
		}
	}
}

func TestModuleOverridesUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 104)
	site, typ, actor := uuid.New(), uuid.New(), uuid.New()
	exec("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES (?,?,'legacy','resource','Resource',1,'active')",
		store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	legacy := seedLegacyDraft(t, ctx, store, CreateDraftInput{
		SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Legacy resource", Slug: "legacy-resource", Body: []byte("[]"),
	})
	for _, version := range []uint{coreSchemaVersion, 104, coreSchemaVersion} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
	}
	first, err := store.GetRevision(ctx, legacy.ContentID, typ, 1)
	check(err)
	if len(first.ModuleOverrides) != 0 {
		t.Fatalf("legacy revision has overrides: %v", first.ModuleOverrides)
	}
	input := SaveDraftInput{ContentID: legacy.ContentID, TypeID: typ, EditorID: actor,
		ExpectedVersion: 1, Title: "Edited resource", Slug: "legacy-resource", Body: []byte("[]")}
	second, err := store.SaveDraft(ctx, input)
	check(err)
	// Simulate an override written before its owner was disabled.
	const key = "library.reading-time"
	exec("UPDATE article_revisions SET module_overrides=? WHERE content_id=? AND revision=?",
		`{"library.reading-time":17}`, store.id(legacy.ContentID), second.Revision)
	input.ExpectedVersion = second.Version
	third, err := store.SaveDraft(ctx, input)
	check(err)
	if third.ModuleOverrides[key] != 17 {
		t.Fatalf("older client lost an override: %v", third.ModuleOverrides)
	}
	if _, err := store.SaveDraft(ctx, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save returned %v", err)
	}
	restore := RestoreRevisionInput{Scope: EditorialScope{SiteID: site}, ContentID: legacy.ContentID, EditorID: actor,
		Revision: first.Revision, ExpectedVersion: third.Version}
	cleared, err := store.RestoreRevision(ctx, restore)
	check(err)
	if len(cleared.ModuleOverrides) != 0 {
		t.Fatalf("restoring an empty revision kept overrides: %v", cleared.ModuleOverrides)
	}
	restore.Revision, restore.ExpectedVersion = second.Revision, cleared.Version
	replayed, err := store.RestoreRevision(ctx, restore)
	check(err)
	if replayed.ModuleOverrides[key] != 17 {
		t.Fatalf("restoring a disabled owner's revision lost the override: %v", replayed.ModuleOverrides)
	}
	translation, err := store.CreateTranslationDraft(ctx, TranslationDraftInput{
		SiteID: site, SourceContentID: legacy.ContentID, OwnerID: actor, EditorID: actor,
		SourceRevision: replayed.Revision, ExpectedSourceVersion: replayed.Version,
		Locale: "fr", Title: "Resource FR", Slug: "resource-fr", Body: []byte("[]"),
	})
	check(err)
	if len(translation.ModuleOverrides) != 0 {
		t.Fatalf("translation inherited source overrides: %v", translation.ModuleOverrides)
	}
	check(store.VerifyContentSelections(ctx))
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	down, _, err := source.ReadDown(105)
	check(err)
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained module overrides require a verified pre-update backup") {
		t.Fatalf("downgrade did not protect retained overrides: %v", err)
	}
	exec("UPDATE article_revisions SET module_overrides=? WHERE content_id=? AND revision=?",
		`{"library.reading-time":2.5}`, store.id(legacy.ContentID), second.Revision)
	if err := store.VerifyContentSelections(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("verification accepted corrupt historical overrides: %v", err)
	}
}
