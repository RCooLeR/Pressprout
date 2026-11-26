package storage

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestStickyPostUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	const predecessor, stickyVersion = 185, 186
	const path = "/en/before-pinning"
	const legacy = `[{"type":"paragraph","text":"Before pinning"}]`
	const native = `{"format":"pressprout.blocks","version":1,"blocks":[]}`
	const explicitFalse = `{"format":"pressprout.blocks","version":1,"blocks":[],"sticky":false}`
	const pinned = `{"format":"pressprout.blocks","version":1,"blocks":[],"sticky":true}`
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	check(Migrate(ctx, engine, dsn))
	site, host, post := uuid.New(), uuid.New(), uuid.New()
	check(store.ProvisionType(ctx, TypeDefinition{SiteID: site, TypeID: post, Namespace: "core", Key: "post", Label: "Post"}))
	actor, err := store.CreateSiteUser(ctx, site, "upgrade-admin", "fixture-verifier", UserGrant{Role: "admin"}, true)
	check(err)
	// The sticky migrations only change the publication projection. Seed an
	// actual v185 publication after using current setup for the rest of the site.
	migrateUpgradeFixture(t, ctx, engine, dsn, predecessor)
	draft := CreateDraftInput{SiteID: site, TypeID: post, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Before pinning", Slug: "before-pinning", Body: []byte(legacy)}
	original := seedLegacyDraft(t, ctx, store, draft)
	// Keep this predecessor outside the News backfill window. The downgrade
	// being exercised here retains only the sticky migration's state.
	seedLegacyPublication(t, ctx, store, site, host, original, path, store.now().UTC().Add(-2*newsSitemapWindow))
	assertPublication := func() {
		t.Helper()
		items, err := store.ListPublished(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 2, StickyFirst: true})
		check(err)
		if len(items) != 1 || items[0].ContentID != original.ContentID || items[0].Path != path ||
			items[0].Sticky || items[0].Revision != original.Revision {
			t.Fatalf("legacy publication changed after migration: %+v", items)
		}
		snapshot, err := store.GetRevision(ctx, original.ContentID, post, original.Revision)
		check(err)
		if !bytes.Equal(snapshot.Body, draft.Body) {
			t.Fatalf("legacy revision body changed: %s", snapshot.Body)
		}
	}
	check(Migrate(ctx, engine, dsn))
	assertPublication()
	migrateUpgradeFixture(t, ctx, engine, dsn, predecessor)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	assertPublication()

	for _, def := range []TypeDefinition{
		{SiteID: site, TypeID: uuid.New(), Namespace: "core", Key: "page", Label: "Page"},
		{SiteID: site, TypeID: uuid.New(), Namespace: "custom", Key: "post", Label: "Custom Post"},
	} {
		check(store.ProvisionType(ctx, def))
		input := draft
		input.ContentID, input.TypeID, input.Body = uuid.New(), def.TypeID, []byte(pinned)
		if _, err := store.CreateDraft(ctx, input); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "only core Posts") {
			t.Fatalf("create admitted a pin on %s.%s: %v", def.Namespace, def.Key, err)
		}
		if _, err := store.ContentStatus(ctx, site, input.ContentID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rejected pin left a content item: %v", err)
		}
		input.Body = []byte(native)
		created, err := store.CreateDraft(ctx, input)
		check(err)
		save := SaveDraftInput{ContentID: created.ContentID, TypeID: def.TypeID, EditorID: actor, ExpectedVersion: created.Version,
			Title: input.Title, Slug: input.Slug, Body: []byte(pinned)}
		if _, err := store.SaveDraft(ctx, save); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "only core Posts") {
			t.Fatalf("save admitted a pin on %s.%s: %v", def.Namespace, def.Key, err)
		}
		status, err := store.ContentStatus(ctx, site, created.ContentID)
		check(err)
		if status.Version != created.Version || status.DraftRevision != created.Revision {
			t.Fatalf("rejected pin advanced the draft: %+v", status)
		}
		if _, err := store.GetRevision(ctx, created.ContentID, def.TypeID, created.Revision+1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("rejected pin retained an extra revision: %v", err)
		}
	}

	status, err := store.ContentStatus(ctx, site, original.ContentID)
	check(err)
	revision := SaveDraftInput{ContentID: original.ContentID, TypeID: post, EditorID: actor, ExpectedVersion: status.Version,
		Title: draft.Title, Slug: draft.Slug, Body: []byte(explicitFalse)}
	historical, err := store.SaveDraft(ctx, revision)
	check(err)
	revision.ExpectedVersion, revision.Body = historical.Version, []byte(native)
	_, err = store.SaveDraft(ctx, revision)
	check(err)
	retained, err := store.GetRevision(ctx, original.ContentID, post, historical.Revision)
	check(err)
	if !bytes.Contains(retained.Body, []byte(`"sticky":false`)) {
		t.Fatalf("historical draft lost explicit false: %s", retained.Body)
	}

	// Exercise the guarded statement directly so rejection leaves the schema journal clean.
	source, err := newCoreMigrationSource(engine)
	check(err)
	defer source.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	down, _, err := source.ReadDown(stickyVersion)
	check(err)
	defer down.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained sticky post settings require a verified pre-update backup") {
		t.Fatalf("downgrade failed to reject a historical explicit false setting: %v", err)
	}
	check(store.CheckSchema(ctx))
	assertPublication()
}
