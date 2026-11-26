package storage

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

func TestWordPressListUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	const predecessor, version = 118, 119
	migrateUpgradeFixture(t, ctx, engine, dsn, predecessor)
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
	site, typ, actor, host := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, key := range []string{hybridUpgradeKey, searchUpgradeKey} {
		exec("INSERT INTO storage_upgrades(upgrade_key,completed_at) VALUES (?,?)", key, store.now().UTC())
	}
	exec(`INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state)
		VALUES (?,?,'legacy','article','Article',1,'active')`, store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	body := bytes.Replace(nativeListStorageBody(1, 1), []byte(`"list_blocks":["019ab080-0000-7000-8000-000000000001"],`), nil, 1)
	const sourceKey = "legacy-lists"
	const sourceID = 17
	draft := CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor, Locale: "en",
		Title: "Legacy article", Body: body, ContentID: WordPressContentID(site, sourceKey, sourceID)}
	// v118 had neither the editorial work queue nor reusable-section claims.
	// Seed its persisted shape, then run the current writer only after upgrade.
	item := seedLegacyDraft(t, ctx, store, draft)
	seedLegacyPublication(t, ctx, store, site, host, item, "/en/legacy-article", store.now().UTC())
	err := store.runWrite(ctx, func(tx *sql.Tx) error {
		terms := func() ([]string, error) { return []string{"article", "legacy", "neighbor"}, nil }
		if err := store.writeSearchTerms(ctx, tx, item.ContentID, searchDraftScope, 1, 0, terms); err != nil {
			return err
		}
		return store.writeSearchTerms(ctx, tx, item.ContentID, searchPublicScope, 1, 1, terms)
	})
	check(err)
	item, err = store.GetRevision(ctx, item.ContentID, typ, item.Revision)
	check(err)
	hash := sha256.Sum256(body)
	exec(`INSERT INTO wordpress_import_items(site_id,source_key,external_id,group_key,content_id,fingerprint,draft_revision,content_version)
		VALUES (?,?,?,'',?,?,?,2)`, store.id(site), sourceKey, sourceID, store.id(item.ContentID), hash[:], item.Revision)
	// The list registry key can occur in older JSON outside the native envelope.
	for _, unrelated := range []string{`[]`, `{"format":"legacy","list_blocks":["custom value"]}`,
		`{"format":"PRESSPROUT.BLOCKS","list_blocks":[]}`,
		`{"format":"pressprout.blocks","version":1,"blocks":[],"legacy":{"list_blocks":[]}}`} {
		seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor,
			EditorID: actor, Locale: "en", Title: "Other legacy body", Slug: "other-legacy-body", Body: []byte(unrelated)})
	}
	checkOpaque := func(historical bool) {
		t.Helper()
		revision, err := store.GetRevision(ctx, item.ContentID, typ, item.Revision)
		check(err)
		blocks := content.PublicBlocks(revision.Body)
		if !bytes.Equal(revision.Body, item.Body) || len(blocks) != 1 || blocks[0].Text != "Neighbor" {
			t.Fatalf("historical list changed stored or visible content: %+v", blocks)
		}
		for term, want := range map[string]int{"Neighbor": 1, "Глибина": 0, "historical": 0} {
			drafts, err := store.SearchEditorial(ctx, EditorialScope{SiteID: site, ContentID: item.ContentID, Locale: "en"}, uuid.Nil, 2, term)
			check(err)
			// Schemas 118 and 119 projected the link metadata alone.
			pages, err := store.SearchPublished(ctx, ArchiveQuery{SiteID: site, TypeID: typ, HostID: host, Locale: "en", Limit: 2, omitExcerpt: historical}, term)
			check(err)
			if len(drafts) != want || len(pages) != want {
				t.Fatalf("historical search for %q got %d draft and %d public matches, want %d each", term, len(drafts), len(pages), want)
			}
		}
	}
	checkOpaque(true)
	migrateUpgradeFixture(t, ctx, engine, dsn, version)
	checkOpaque(true)
	var enabled bool
	check(store.db.QueryRowContext(ctx, store.bind("SELECT convert_lists FROM wordpress_import_items WHERE site_id=? AND content_id=?"),
		store.id(site), store.id(item.ContentID)).Scan(&enabled))
	if enabled {
		t.Fatal("schema upgrade enabled conversion on an existing checkpoint")
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, predecessor)
	migrateUpgradeFixture(t, ctx, engine, dsn, version)
	checkOpaque(true)
	check(Migrate(ctx, engine, dsn))
	check(store.CheckSchema(ctx))
	checkOpaque(false)

	migrations, err := newCoreMigrationSource(engine)
	check(err)
	defer migrations.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	checkDowngradeGuard := func() {
		t.Helper()
		// Run only the guard and DDL so the journal remains clean on rejection.
		down, _, err := migrations.ReadDown(version)
		check(err)
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), "retained native lists require a verified pre-update backup") {
			t.Fatalf("downgrade did not preserve retained list state: %v", err)
		}
		check(store.CheckSchema(ctx))
	}

	heldDraft := draft
	heldDraft.ContentID = uuid.Nil
	heldDraft.Title = "Held list import"
	heldDraft.Body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-7000-8000-000000000004","type":"wordpress.source","version":1,"attrs":{"source_html":"<!-- wp:list --><ol><li value='7'>Unsupported</li></ol><!-- /wp:list -->"}}]}`)
	held, err := store.ImportWordPressItem(ctx, WordPressImportInput{SourceKey: sourceKey, ExternalID: sourceID + 1,
		Fingerprint: sha256.Sum256(heldDraft.Body), Draft: heldDraft, ConvertLists: true, ListsIncomplete: true})
	check(err)
	if held.Published || held.Action != "created" || len(content.PublicBlocks(heldDraft.Body)) != 0 {
		t.Fatalf("held import should have only inert source content: %+v", held)
	}
	checkDowngradeGuard()

	// Isolate the authored-list guard from the opt-in checkpoint above.
	exec("UPDATE wordpress_import_items SET convert_lists=FALSE WHERE site_id=? AND content_id=?", store.id(site), store.id(held.ContentID))
	authored := heldDraft
	authored.Title = "Authored list"
	authored.Body = nativeListStorageBody(1, 1)
	_, err = store.CreateDraft(ctx, authored)
	check(err)
	checkDowngradeGuard()
}
