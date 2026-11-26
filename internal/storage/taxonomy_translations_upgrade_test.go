package storage

import (
	"testing"

	"github.com/google/uuid"
)

// Schema 101 already allowed multiple localizations of a term. Installing
// or dropping the language index must preserve them and all retained slugs.
func TestTaxonomyTranslationsUpgrade(t *testing.T) {
	ctx, store, engine, dsn := openUpgradeFixture(t)
	migrateUpgradeFixture(t, ctx, engine, dsn, 101)
	site, term, host := uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, store.bind(query), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO taxonomy_terms(site_id,term_id,kind) VALUES (?,?,'tag')", store.id(site), store.id(term))
	for locale, slug := range map[string]string{"en": "notes", "uk": "нотатки"} {
		exec("INSERT INTO taxonomy_localizations(site_id,term_id,kind,locale,label,normalized_slug) VALUES (?,?,'tag',?,?,?)",
			store.id(site), store.id(term), locale, slug, slug)
		exec("INSERT INTO taxonomy_slug_claims(site_id,term_id,kind,locale,normalized_slug) VALUES (?,?,'tag',?,?)",
			store.id(site), store.id(term), locale, slug)
	}
	exec("INSERT INTO taxonomy_slug_claims(site_id,term_id,kind,locale,normalized_slug) VALUES (?,?,'tag','en','notebook')",
		store.id(site), store.id(term))
	// Verify the legacy alias and the v102 language index across a round trip.
	q := ArchiveQuery{SiteID: site, HostID: host, Locale: "en", Limit: 1}
	for _, version := range []uint{102, 101, 102} {
		migrateUpgradeFixture(t, ctx, engine, dsn, version)
		current, _, err := store.PublicTaxonomy(ctx, q, "tag", "notebook")
		if err != nil || current.ID != term || current.Slug != "notes" {
			t.Fatalf("schema %d lost an English alias: %+v, %v", version, current, err)
		}
		if version == 101 {
			continue
		}
		translations, err := store.ListTaxonomyTranslations(ctx, site, term, "en", 1)
		if err != nil || len(translations) != 1 || translations[0].ID != term ||
			translations[0].Locale != "uk" || translations[0].Slug != "нотатки" {
			t.Fatalf("operator cursor lost a migrated translation: %+v, %v", translations, err)
		}
	}
	// A canonical archive page uses the current publication projection.
	migrateUpgradeFixture(t, ctx, engine, dsn, coreSchemaVersion)
	current, _, err := store.PublicTaxonomy(ctx, q, "tag", "notebook")
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.PublicTaxonomyPage(ctx, q, "tag", "notes")
	if err != nil || page.Term != current || len(page.Translations) != 2 ||
		page.Translations[0] != current || page.Translations[1].ID != term ||
		page.Translations[1].Locale != "uk" || page.Translations[1].Slug != "нотатки" {
		t.Fatalf("upgraded editions: %+v, %v", page, err)
	}
}
