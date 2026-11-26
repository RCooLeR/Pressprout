package storage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The v98 menu already has a live article, audit entry and cache generation.
// Adding the term index must preserve all three without rewriting the menu.
func TestNavigationTermUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 98)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, typ, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, store.bind(query), args...)
		check(err)
	}
	// A v99 binary refuses to provision a type on v98. Seed the historical
	// registry representation before creating the article and its v98 menu.
	exec("INSERT INTO content_types(type_id,site_id,namespace,api_key,label,active_schema_version,provisioning_state) VALUES (?,?,'upgrade','guide','Guide',1,'active')",
		store.id(typ), store.id(site))
	exec("INSERT INTO schema_versions(type_id,schema_version,definition) VALUES (?,1,'[]')", store.id(typ))
	article := seedLegacyDraft(t, ctx, store, CreateDraftInput{SiteID: site, TypeID: typ, OwnerID: actor, EditorID: actor,
		Locale: "en", Title: "Legacy guide", Slug: "guide", Body: []byte(`[]`)})
	seedLegacyPublication(t, ctx, store, site, host, article, "/en/guide", store.now().UTC())
	old := []NavigationEntry{{Label: "Article", ContentID: &article.ContentID}, {Label: "Home", URL: "/"}}
	raw, err := json.Marshal(old)
	check(err)
	exec("INSERT INTO navigation_menus(site_id,locale,menu_key,version,definition) VALUES (?,'en','primary',1,?)", store.id(site), string(raw))
	exec("INSERT INTO navigation_menu_targets(site_id,locale,menu_key,content_id) VALUES (?,'en','primary',?)", store.id(site), store.id(article.ContentID))
	exec("INSERT INTO navigation_menu_audit(site_id,locale,menu_key,version,actor_id,definition,created_at) VALUES (?,'en','primary',1,?,?,?)",
		store.id(site), store.id(actor), string(raw), store.now().UTC())
	exec("INSERT INTO dependency_generations(site_id,scope,scope_key,generation) VALUES (?,'navigation','en/primary',8)", store.id(site))

	migrateUpgradeFixture(t, ctx, engine, dsn, 99)
	links, err := store.PublicNavigation(ctx, site, host, "en", "primary")
	check(err)
	var generation int64
	check(store.db.QueryRowContext(ctx, store.bind("SELECT generation FROM dependency_generations WHERE site_id=? AND scope='navigation' AND scope_key='en/primary'"), store.id(site)).Scan(&generation))
	if len(links) != 2 || links[0].URL != "/en/guide" || links[1].URL != "/" || generation != 8 {
		t.Fatalf("migration changed v98 links or cache generation: %+v, %d", links, generation)
	}
	// The v99 writer stored only the canonical localization. Keep this
	// fixture independent of the slug claims introduced in schema 100.
	termID := uuid.New()
	exec("INSERT INTO taxonomy_terms(site_id,term_id,kind) VALUES (?,?,'tag')", store.id(site), store.id(termID))
	exec("INSERT INTO taxonomy_localizations(site_id,term_id,kind,locale,label,normalized_slug) VALUES (?,?,'tag','en','Trail','trail')", store.id(site), store.id(termID))
	_, err = store.SaveNavigationMenu(ctx, site, actor, "en", "primary", 1, append(old, NavigationEntry{Label: "Trail archive", TermID: &termID}))
	check(err)

	// Run the production down statement directly so the expected refusal
	// doesn't advance the test database's migration journal to dirty.
	src, err := newCoreMigrationSource(engine)
	check(err)
	defer src.Close()
	down, _, err := src.ReadDown(99)
	check(err)
	defer down.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "term-linked navigation menus") {
		t.Fatalf("v99 downgrade with an active archive link: %v", err)
	}
	links, err = store.PublicNavigation(ctx, site, host, "en", "primary")
	check(err)
	if len(links) != 3 || links[2].URL != "/_pressprout/terms/en/tag/trail" {
		t.Fatalf("refusal did not preserve v99 menu: %+v", links)
	}
	_, err = store.SaveNavigationMenu(ctx, site, actor, "en", "primary", 2, old)
	check(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 98)
	migrateUpgradeFixture(t, ctx, engine, dsn, 99)
	menu, err := store.NavigationMenu(ctx, site, "en", "primary")
	check(err)
	var audits int
	check(store.db.QueryRowContext(ctx, store.bind("SELECT COUNT(*) FROM navigation_menu_audit WHERE site_id=? AND locale='en' AND menu_key='primary'"), store.id(site)).Scan(&audits))
	if menu.Version != 3 || len(menu.Entries) != 2 || menu.Entries[0].ContentID == nil || *menu.Entries[0].ContentID != article.ContentID || audits != 3 {
		t.Fatal("safe downgrade and subsequent upgrade changed menu history or target identity")
	}
}
