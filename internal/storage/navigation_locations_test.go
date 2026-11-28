package storage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
)

// testNavigationNamesLocationsAndDeletion runs inside TestNavigationContract:
// menu names, theme location assignments with their cache invalidation,
// deletion with an audit tombstone, and the guarded down migrations.
func testNavigationNamesLocationsAndDeletion(t *testing.T, ctx context.Context, store, second *Store, engine Engine, dsn string, linked Snapshot) {
	t.Helper()
	generation := func(locale, key string) int64 {
		t.Helper()
		tx, err := second.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		n, err := second.navigationGeneration(ctx, tx, contractSite, locale, key)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Names: set on create, kept by an unnamed save, changed and cleared by named saves.
	entries := []NavigationEntry{{Label: "Located", ContentID: &linked.ContentID}, {Label: "Static", URL: "/en/static"}}
	menu, err := store.SaveNamedNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 0, "Main menu", entries)
	if err != nil || menu.Version != 1 || menu.Name != "Main menu" {
		t.Fatalf("named create: %+v %v", menu, err)
	}
	if menu, err = store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 1, entries); err != nil || menu.Name != "Main menu" {
		t.Fatalf("unnamed save dropped the name: %+v %v", menu, err)
	}
	for _, bad := range []string{" ", "Line\nbreak", strings.Repeat("я", MaxNavigationLabelRunes+1)} {
		if _, err := store.SaveNamedNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 2, bad, entries); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid name %q accepted: %v", bad, err)
		}
	}
	if menu, err = store.SaveNamedNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 2, "Головне меню", entries); err != nil || menu.Version != 3 {
		t.Fatalf("rename: %+v %v", menu, err)
	}
	if read, err := second.NavigationMenu(ctx, contractSite, "en", "site-main"); err != nil || read.Name != "Головне меню" || read.Version != 3 {
		t.Fatalf("name not read back: %+v %v", read, err)
	}
	summaries, err := second.ListNavigationMenus(ctx, contractSite, "en", "site-a", 1)
	if err != nil || len(summaries) != 1 || summaries[0] != (NavigationMenuSummary{Key: "site-main", Name: "Головне меню", Version: 3}) {
		t.Fatalf("catalog lacks the name: %+v %v", summaries, err)
	}

	// Assignments: validation, then a location shows the assigned menu.
	for _, bad := range [][]NavigationLocation{
		{{Location: "header", MenuKey: "missing"}},
		{{Location: "Header", MenuKey: "site-main"}},
		{{Location: "header", MenuKey: "Site-Main"}},
		{{Location: "header", MenuKey: "site-main"}, {Location: "header", MenuKey: ""}},
	} {
		if _, err := store.AssignNavigationLocations(ctx, contractSite, "en", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid assignment %+v accepted: %v", bad, err)
		}
	}
	if _, err := store.AssignNavigationLocations(ctx, contractSite, "uk", []NavigationLocation{{Location: "header", MenuKey: "site-main"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a menu of another locale was assigned: %v", err)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "header"); err != nil || len(links) != 0 {
		t.Fatalf("an unassigned location without a same-key menu showed links: %+v %v", links, err)
	}
	locations, err := store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "header", MenuKey: "site-main"},
		{Location: "footer", MenuKey: ""}})
	if err != nil || !slices.Equal(locations, []NavigationLocation{{Location: "header", MenuKey: "site-main"}}) {
		t.Fatalf("assignment result: %+v %v", locations, err)
	}
	if read, err := second.NavigationLocations(ctx, contractSite, "EN"); err != nil || !slices.Equal(read, locations) {
		t.Fatalf("assignments not read back: %+v %v", read, err)
	}
	if other, err := second.NavigationLocations(ctx, contractSite, "uk"); err != nil || other == nil || len(other) != 0 {
		t.Fatalf("assignments leaked to another locale: %+v %v", other, err)
	}
	header := generation("en", "header")
	if header == 0 {
		t.Fatal("assigning a location did not start its dependency generation")
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "header"); err != nil || len(links) != 1 || links[0].Label != "Static" {
		t.Fatalf("location did not show the assigned menu (draft target hidden): %+v %v", links, err)
	}
	if again, err := store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "header", MenuKey: "site-main"}}); err != nil ||
		!slices.Equal(again, locations) || generation("en", "header") != header {
		t.Fatalf("an unchanged assignment moved the generation: %+v %v", again, err)
	}

	// Saving the menu and publishing its target invalidate the location too.
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 3, entries); err != nil {
		t.Fatal(err)
	}
	if got := generation("en", "header"); got != header+1 {
		t.Fatalf("menu save did not invalidate its location: %d after %d", got, header)
	}
	if _, err := store.Publish(ctx, PublishInput{PublicationChange: PublicationChange{SiteID: contractSite, ContentID: linked.ContentID,
		ActorID: contractActor, ExpectedVersion: 1}, HostID: contractHost, Revision: 1, Visibility: "public", Path: "/en/located"}); err != nil {
		t.Fatal(err)
	}
	if got := generation("en", "header"); got != header+2 {
		t.Fatalf("publishing a linked article did not invalidate the location: %d after %d", got, header+1)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "header"); err != nil || len(links) != 2 || links[0].URL != "/en/located" {
		t.Fatalf("location did not show the published target: %+v %v", links, err)
	}

	// Clearing falls back to the menu whose key is the location.
	if _, err := store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "header", 0, []NavigationEntry{{Label: "Fallback", URL: "/en/fallback"}}); err != nil {
		t.Fatal(err)
	}
	before := generation("en", "header")
	if locations, err = store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "header", MenuKey: ""}}); err != nil || len(locations) != 0 {
		t.Fatalf("clearing: %+v %v", locations, err)
	}
	if got := generation("en", "header"); got != before+1 {
		t.Fatalf("clearing did not invalidate the location: %d after %d", got, before)
	}
	if links, err := second.PublicNavigation(ctx, contractSite, contractHost, "en", "header"); err != nil || len(links) != 1 || links[0].Label != "Fallback" {
		t.Fatalf("cleared location did not fall back to its own key: %+v %v", links, err)
	}

	// Deletion: version check, cascade of the assignment, tombstone, continued versions.
	if _, err := store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "aside", MenuKey: "site-main"}}); err != nil {
		t.Fatal(err)
	}
	aside := generation("en", "aside")
	if err := store.DeleteNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 3); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if err := store.DeleteNavigationMenu(ctx, contractSite, contractActor, "en", "absent", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing delete: %v", err)
	}
	if err := store.DeleteNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 4); err != nil {
		t.Fatal(err)
	}
	if read, err := second.NavigationMenu(ctx, contractSite, "en", "site-main"); err != nil || read.Version != 0 || read.Name != "" || len(read.Entries) != 0 {
		t.Fatalf("deleted menu still reads: %+v %v", read, err)
	}
	if read, err := second.NavigationLocations(ctx, contractSite, "en"); err != nil || len(read) != 0 {
		t.Fatalf("deletion kept the menu's location: %+v %v", read, err)
	}
	if got := generation("en", "aside"); got != aside+1 {
		t.Fatalf("deletion did not invalidate the menu's location: %d after %d", got, aside)
	}
	var targets int
	if err := second.db.QueryRowContext(ctx, second.bind("SELECT COUNT(*) FROM navigation_menu_targets WHERE site_id=? AND locale=? AND menu_key=?"),
		second.id(contractSite), "en", "site-main").Scan(&targets); err != nil || targets != 0 {
		t.Fatalf("deletion kept reverse references: %d %v", targets, err)
	}
	tombstone := "SELECT COUNT(*) FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=? AND version=5 AND definition='null'::jsonb"
	if engine != PostgreSQL {
		tombstone = "SELECT COUNT(*) FROM navigation_menu_audit WHERE site_id=? AND locale=? AND menu_key=? AND version=5 AND JSON_TYPE(definition)='NULL'"
	}
	var tombstones int
	if err := second.db.QueryRowContext(ctx, second.bind(tombstone), second.id(contractSite), "en", "site-main").Scan(&tombstones); err != nil || tombstones != 1 {
		t.Fatalf("deletion left no audit tombstone: %d %v", tombstones, err)
	}
	checkNavigationDowngradeGuards(t, store, engine, dsn, "deleted navigation menus")
	if menu, err = store.SaveNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 0, nil); err != nil || menu.Version != 6 || menu.Name != "" {
		t.Fatalf("a recreated key did not continue its audited versions: %+v %v", menu, err)
	}
	if _, err := store.SaveNamedNavigationMenu(ctx, contractSite, contractActor, "en", "site-main", 6, "Kept", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AssignNavigationLocations(ctx, contractSite, "en", []NavigationLocation{{Location: "aside", MenuKey: "site-main"}}); err != nil {
		t.Fatal(err)
	}
	checkNavigationDowngradeGuards(t, store, engine, dsn, "retained navigation menu names")
}

// checkNavigationDowngradeGuards runs the 224 and 223 down migrations while
// assignments and names (or deleted keys) exist: both refuse and leave the schema intact.
func checkNavigationDowngradeGuards(t *testing.T, store *Store, engine Engine, dsn, menus string) {
	t.Helper()
	ctx := t.Context()
	db, err := openPool(engine, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	driver, err := newCoreMigrationDriver(ctx, db, engine, DefaultMigrationStatementTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	guards := []struct {
		version uint
		message string
	}{{224, "retained navigation menu locations"}, {223, menus}}
	if engine != PostgreSQL {
		// One MySQL guard covers both: the message names either cause.
		guards[1].message = "retained navigation menu names or deleted menus"
	}
	for _, guard := range guards {
		if guard.version == 224 {
			var assigned bool
			if err := store.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM navigation_locations)").Scan(&assigned); err != nil {
				t.Fatal(err)
			}
			if !assigned {
				continue
			}
		}
		down, _, err := source.ReadDown(guard.version)
		if err != nil {
			t.Fatal(err)
		}
		err = driver.Run(down)
		down.Close()
		if err == nil || !strings.Contains(err.Error(), guard.message) {
			t.Fatalf("down %d did not guard retained navigation data: %v", guard.version, err)
		}
	}
	if err := store.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
}
