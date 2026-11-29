package storage

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/content"
)

// TestSEONoIndexTypesContract keeps the articles of a type marked noindex in
// the site SEO settings out of sitemaps, feeds and language alternates, and
// keeps the projection those reads join in step with the settings.
func TestSEONoIndexTypesContract(t *testing.T) {
	ctx, store, engine, _ := contractStore(t, false)
	landingType := uuid.New()
	for _, definition := range []TypeDefinition{
		{SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "resource", Label: "Resource"},
		{SiteID: contractSite, TypeID: landingType, Namespace: "contract", Key: "landing", Label: "Landing"},
	} {
		if err := store.ProvisionType(ctx, definition); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(typeID, group uuid.UUID, locale, slug string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: typeID, OwnerID: contractActor, EditorID: contractActor, TranslationGroupID: group,
			Locale: locale, Title: locale + " " + slug, Slug: slug, Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[]}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		publishSEOFixture(t, ctx, store, draft.ContentID, contractHost, 1, draft.Revision, "/"+locale+"/"+slug, "public")
		return draft
	}
	publish(contractType, uuid.Nil, "en", "guide")
	landing := publish(landingType, uuid.Nil, "en", "offer")
	publish(landingType, landing.TranslationGroupID, "uk", "offer")

	sitemapPaths := func() []string {
		t.Helper()
		entries, err := store.SitemapEntries(ctx, contractSite, contractHost, uuid.Nil, uuid.Nil)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, entry := range entries {
			paths = append(paths, entry.Path)
		}
		slices.Sort(paths)
		return paths
	}
	feedPaths := func() []string {
		t.Helper()
		var paths []string
		if err := store.WalkPublicFeed(ctx, contractSite, contractHost, "en", func(_ string, entry FeedEntry) error {
			paths = append(paths, entry.Path)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(paths)
		return paths
	}
	alternates := func(path string) []LanguageAlternate {
		t.Helper()
		page, err := store.LookupPublicPage(ctx, contractSite, contractHost, path)
		if err != nil {
			t.Fatal(err)
		}
		return page.Alternates
	}
	projection := func() []string {
		t.Helper()
		rows, err := store.db.QueryContext(ctx, store.bind("SELECT type_key FROM site_seo_noindex_types WHERE site_id=? ORDER BY type_key"), store.id(contractSite))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var keys []string
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				t.Fatal(err)
			}
			keys = append(keys, key)
		}
		return keys
	}
	if got := sitemapPaths(); !slices.Equal(got, []string{"/en/guide", "/en/offer", "/uk/offer"}) {
		t.Fatalf("sitemap before settings: %v", got)
	}
	if got := feedPaths(); !slices.Equal(got, []string{"/en/guide", "/en/offer"}) {
		t.Fatalf("feed before settings: %v", got)
	}
	if got := alternates("/en/offer"); len(got) != 2 {
		t.Fatalf("alternates before settings: %+v", got)
	}

	hidden := content.SiteSEO{Types: map[string]content.TypeSEO{
		"landing":  {Robots: content.TypeRobots{NoIndex: true}},
		"retired":  {Robots: content.TypeRobots{NoIndex: true}},
		"resource": {Robots: content.TypeRobots{NoSnippet: true}, SchemaType: content.SchemaBlogPosting},
	}}
	saved, err := store.SetSiteSEOSettings(ctx, contractSite, 0, hidden)
	if err != nil || saved.Version != 1 {
		t.Fatalf("save noindex type: %+v, %v", saved, err)
	}
	if got := projection(); !slices.Equal(got, []string{"landing", "retired"}) {
		t.Fatalf("noindex projection: %v", got)
	}
	if got := sitemapPaths(); !slices.Equal(got, []string{"/en/guide"}) {
		t.Fatalf("sitemap kept a noindex type: %v", got)
	}
	if anchors, err := store.SitemapAnchors(ctx, contractSite, contractHost, 1); err != nil || len(anchors) != 1 {
		t.Fatalf("sitemap shards counted a noindex type: %v, %v", anchors, err)
	}
	if got := feedPaths(); !slices.Equal(got, []string{"/en/guide"}) {
		t.Fatalf("feed kept a noindex type: %v", got)
	}
	if got := alternates("/en/offer"); len(got) != 0 {
		t.Fatalf("alternates kept a noindex type: %+v", got)
	}
	// The article stays published and readable; the public head adds noindex.
	page, err := store.LookupPublicPage(ctx, contractSite, contractHost, "/en/offer")
	if err != nil || page.TypeKey != "landing" || !page.SEOSettings.RobotsFor("landing").NoIndex {
		t.Fatalf("noindex type page: %+v, %v", page.SEOSettings, err)
	}

	// Lifting noindex restores every listing; an unchanged save keeps the version.
	visible := content.SiteSEO{Types: map[string]content.TypeSEO{"resource": hidden.Types["resource"]}}
	if again, err := store.SetSiteSEOSettings(ctx, contractSite, 1, hidden); err != nil || again.Version != 1 {
		t.Fatalf("unchanged save: %+v, %v", again, err)
	}
	if _, err := store.SetSiteSEOSettings(ctx, contractSite, 1, visible); err != nil {
		t.Fatal(err)
	}
	if got := projection(); len(got) != 0 {
		t.Fatalf("projection kept lifted types: %v", got)
	}
	if got := sitemapPaths(); len(got) != 3 {
		t.Fatalf("sitemap after lifting noindex: %v", got)
	}

	// Schema 250 holds the projection; the downgrade refuses while it has rows.
	if _, err := store.SetSiteSEOSettings(ctx, contractSite, 2, hidden); err != nil {
		t.Fatal(err)
	}
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	run := func(read func(uint) (io.ReadCloser, string, error)) error {
		t.Helper()
		body, _, err := read(250)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		statement, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		if engine != PostgreSQL && strings.HasPrefix(string(statement), "-- require") {
			return (mysqlMigrationDriver{db: store.db, ctx: ctx}).Run(strings.NewReader(string(statement)))
		}
		_, err = store.db.ExecContext(ctx, string(statement))
		return err
	}
	if err := run(source.ReadDown); err == nil || !strings.Contains(err.Error(), "kept out of search") {
		t.Fatalf("downgrade with noindex types: %v", err)
	}
	if _, err := store.SetSiteSEOSettings(ctx, contractSite, 3, visible); err != nil {
		t.Fatal(err)
	}
	if err := run(source.ReadDown); err != nil {
		t.Fatalf("downgrade without noindex types: %v", err)
	}
	if err := run(source.ReadUp); err != nil {
		t.Fatalf("upgrade after the downgrade: %v", err)
	}
	if got := sitemapPaths(); len(got) != 3 {
		t.Fatalf("sitemap after the round trip: %v", got)
	}
}
