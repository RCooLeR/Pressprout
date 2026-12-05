package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestEditorialWritingGuideContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, expected error) {
		t.Helper()
		if !errors.Is(err, expected) {
			t.Fatalf("got %v, want %v", err, expected)
		}
	}
	site, otherSite := uuid.New(), uuid.New()
	create := func(siteID uuid.UUID, name string, grant UserGrant, bootstrap bool) uuid.UUID {
		t.Helper()
		id, err := store.CreateSiteUser(ctx, siteID, name, "fixture-verifier", grant, bootstrap)
		must(err)
		return id
	}
	// A populated predecessor has no authored guides and gains no defaults.
	// Account creation needs the current schema (it notifies through site
	// mail settings), so the accounts are created first and the site is then
	// taken back to schema 151, before writing guides, and upgraded again.
	must(Migrate(ctx, engine, dsn))
	operator := create(site, "operator", UserGrant{Role: "admin"}, true)
	scoped := create(site, "scoped", UserGrant{Role: "admin", Locale: "uk"}, false)
	foreign := create(otherSite, "operator", UserGrant{Role: "admin"}, true)
	migrateUpgradeFixture(t, ctx, engine, dsn, 151)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	read := func(siteID uuid.UUID, locale, instructions string, version int64) {
		t.Helper()
		got, err := store.EditorialWritingGuide(ctx, siteID, locale)
		must(err)
		if got.Locale != locale || got.Instructions != instructions || got.Version != version {
			t.Fatalf("guide %q has %d bytes at version %d", got.Locale, len(got.Instructions), got.Version)
		}
	}
	read(site, "uk", "", 0)
	empty, err := store.SetEditorialWritingGuide(ctx, site, operator, "UK", "", 0)
	must(err)
	if empty.Locale != "uk" || empty.Version != 0 {
		t.Fatalf("empty no-op = %+v", empty)
	}
	for _, invalid := range []string{"", "und", "en_US"} {
		_, err = store.EditorialWritingGuide(ctx, site, invalid)
		want(err, ErrInvalid)
	}
	for _, invalid := range []string{"Bad\x00 control", "\u0085", "\u202e", "\xff", strings.Repeat("г", 2049)} {
		_, err = store.SetEditorialWritingGuide(ctx, site, operator, "uk", invalid, 0)
		want(err, ErrInvalid)
	}
	for _, actor := range []uuid.UUID{scoped, foreign} {
		_, err = store.SetEditorialWritingGuide(ctx, site, actor, "uk", "Forbidden", 0)
		want(err, ErrForbidden)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, instructions := range []string{"First guide", "Second guide"} {
		go func() {
			<-start
			_, err := store.SetEditorialWritingGuide(ctx, site, operator, "uk", instructions, 0)
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	must(a)
	want(b, ErrConflict)
	guide := "Використовуйте короткі речення.\r\n\tЗвертайтеся до читача.\n"
	updated, err := store.SetEditorialWritingGuide(ctx, site, operator, "UK", guide, 1)
	must(err)
	if updated != (EditorialWritingGuide{Locale: "uk", Instructions: guide, Version: 2}) {
		t.Fatalf("multiline guide lost its exact bytes or version")
	}
	read(site, "uk-UA", "", 0)
	read(otherSite, "uk", "", 0)
	read(site, "uk", guide, 2)
	unchanged, err := store.SetEditorialWritingGuide(ctx, site, operator, "uk", guide, 2)
	must(err)
	if unchanged != updated {
		t.Fatal("same guide advanced its version")
	}
	_, err = store.SetEditorialWritingGuide(ctx, site, operator, "uk", "", 2)
	must(err)
	read(site, "uk", "", 3)
	_, err = store.SetEditorialWritingGuide(ctx, site, operator, "uk", guide, 0)
	want(err, ErrConflict)
	limit := strings.Repeat("г", 2048)
	_, err = store.SetEditorialWritingGuide(ctx, site, operator, "UK-ua", limit, 0)
	must(err)
	read(site, "uk-UA", limit, 1)
	must(store.ChangeSiteUserGrant(ctx, site, "operator", UserGrant{Role: "editor"}))
	_, err = store.SetEditorialWritingGuide(ctx, site, operator, "uk-UA", "Former operator", 1)
	want(err, ErrForbidden)
	const retained = "retained editorial writing guides require a verified pre-update backup"
	if engine == PostgreSQL {
		statement, readErr := coreMigrations.ReadFile("migrations/postgres/000152_editorial_writing_guides.down.sql")
		must(readErr)
		_, err = store.db.ExecContext(ctx, string(statement))
	} else {
		err = (mysqlMigrationDriver{db: store.db, ctx: ctx}).dropEmptyManagedTable("editorial_writing_guides", retained)
	}
	if err == nil || !strings.Contains(err.Error(), retained) {
		t.Fatalf("populated downgrade = %v", err)
	}
	read(site, "uk-UA", limit, 1)
}
