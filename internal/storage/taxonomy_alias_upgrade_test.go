package storage

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestTaxonomyAliasUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 99)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host, id := uuid.New(), uuid.New(), uuid.New()
	// Populate the exact representation a v99 installation would leave.
	// Translations share the term identity but own separate URL namespaces.
	_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO taxonomy_terms(site_id,term_id,kind) VALUES (?,?,'category')"), store.id(site), store.id(id))
	check(err)
	for locale, slug := range map[string]string{"en": "café", "uk": "кава"} {
		_, err := store.db.ExecContext(ctx, store.bind("INSERT INTO taxonomy_localizations(site_id,term_id,kind,locale,label,normalized_slug) VALUES (?,?,'category',?,?,?)"),
			store.id(site), store.id(id), locale, slug, slug)
		check(err)
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 100)
	if err := store.CheckSchema(ctx); err == nil {
		t.Fatal("application accepted an installation before canonical addresses were backfilled")
	}
	// During assisted recovery an InnoDB installation can already contain
	// rows from a previous backfill. Retrying must preserve the same owners.
	_, err = store.db.ExecContext(ctx, store.bind("INSERT INTO taxonomy_slug_claims(site_id,locale,kind,normalized_slug,term_id) VALUES (?,'uk','category','кава',?)"), store.id(site), store.id(id))
	check(err)
	migrateUpgradeFixture(t, ctx, engine, dsn, 101)
	// The current archive reader also projects the publication clocks added later.
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	archive := func(locale, slug string) (TaxonomyTerm, error) {
		t.Helper()
		term, items, err := store.PublicTaxonomy(ctx, ArchiveQuery{SiteID: site, HostID: host, Locale: locale, Limit: 1}, "category", slug)
		if len(items) != 0 {
			t.Fatal("empty archive gained members during migration")
		}
		return term, err
	}
	verify := func(locale, from, to string) {
		t.Helper()
		term, err := archive(locale, from)
		check(err)
		if term.ID != id || term.Kind != "category" || term.Locale != locale || term.Label != to || term.Slug != to {
			t.Fatalf("archive %s/%s resolved to %+v, want %s", locale, from, term, to)
		}
	}
	verify("en", "café", "café")
	verify("uk", "кава", "кава")
	aliases, err := store.ListTaxonomyAliases(ctx, site, id, "en", "", 10)
	check(err)
	if len(aliases) != 0 {
		t.Fatalf("upgrade invented archive history: %v", aliases)
	}
	for _, slug := range []string{"roast", "coffee"} {
		_, err := store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, TermID: id, Kind: "category", Locale: "en", Label: slug, Slug: slug})
		check(err)
	}
	_, err = store.RegisterTaxonomyTerm(ctx, TaxonomyTermInput{SiteID: site, Kind: "category", Locale: "en", Label: "Another", Slug: "café"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("backfilled address could be taken after a rename: %v", err)
	}

	// Execute the downgrade guard outside the migration journal. A refused
	// downgrade must leave both older bookmarks usable on the running site.
	src, err := newCoreMigrationSource(engine)
	check(err)
	defer src.Close()
	down, _, err := src.ReadDown(101)
	check(err)
	defer down.Close()
	pool, err := openPool(engine, dsn, true)
	check(err)
	defer pool.Close()
	driver, err := newCoreMigrationDriver(ctx, pool, engine, DefaultMigrationStatementTimeout)
	check(err)
	defer driver.Close()
	if err := driver.Run(down); err == nil || !strings.Contains(err.Error(), "retained taxonomy aliases require a verified pre-update backup") {
		t.Fatalf("downgrade with historical URLs: %v", err)
	}
	for _, slug := range []string{"café", "roast"} {
		verify("en", slug, "coffee")
		check(store.ReleaseTaxonomyAlias(ctx, site, id, "en", slug))
	}
	migrateUpgradeFixture(t, ctx, engine, dsn, 99)
	migrateUpgradeFixture(t, ctx, engine, dsn, 101)
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	verify("en", "coffee", "coffee")
	verify("uk", "кава", "кава")
	for _, slug := range []string{"café", "roast"} {
		if _, err := archive("en", slug); !errors.Is(err, ErrNotFound) {
			t.Fatalf("migration resurrected released URL %q: %v", slug, err)
		}
	}
}
