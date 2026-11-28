package storage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/content"
)

func TestSEOContract(t *testing.T) {
	ctx, store, engine, dsn := contractStore(t, false)
	if err := store.ProvisionType(ctx, TypeDefinition{
		SiteID: contractSite, TypeID: contractType, Namespace: "contract", Key: "resource", Label: "SEO resource",
	}); err != nil {
		t.Fatal(err)
	}
	group := uuid.Nil
	add := func(locale string, host uuid.UUID, visibility string) Snapshot {
		t.Helper()
		draft, err := store.CreateDraft(ctx, CreateDraftInput{
			SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
			TranslationGroupID: group, Locale: locale, Title: locale + " resource", Slug: "guide",
			Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Locale-specific description"}}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		group = draft.TranslationGroupID
		if visibility != "" {
			publishSEOFixture(t, ctx, store, draft.ContentID, host, 1, draft.Revision, "/"+locale+"/guide", visibility)
		}
		return draft
	}
	en := add("en", contractHost, "public")
	checkSiteSEODependency(t, ctx, store, engine, dsn)
	uk := add("uk", contractHost, "public")
	add("fr", uuid.New(), "public")
	add("de", contractHost, "private")
	add("es", contractHost, "")

	noindex, err := store.SaveDraft(ctx, SaveDraftInput{
		ContentID: uk.ContentID, TypeID: contractType, EditorID: contractActor, ExpectedVersion: 2,
		Title: "Ukrainian draft", Slug: "draft",
		Body: json.RawMessage(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"noindex":true}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	both := []LanguageAlternate{{Locale: "en", Path: "/en/guide"}, {Locale: "uk", Path: "/uk/guide"}}
	for _, path := range []string{"/en/guide", "/uk/guide"} {
		page, err := store.LookupPublicPage(ctx, contractSite, contractHost, path)
		if err != nil || page.NoIndex || !slices.Equal(page.Alternates, both) {
			t.Fatalf("%s should return identical reciprocal links: %+v, %v", path, page.Alternates, err)
		}
	}
	anchors, err := store.SitemapAnchors(ctx, contractSite, contractHost, 1)
	if err != nil || len(anchors) != 2 {
		t.Fatalf("expected two keyset starts, got %v, %v", anchors, err)
	}
	first, err := store.SitemapEntries(ctx, contractSite, contractHost, uuid.Nil, anchors[1])
	if err != nil {
		t.Fatal(err)
	}
	last, err := store.SitemapEntries(ctx, contractSite, contractHost, anchors[1], uuid.Nil)
	if err != nil || len(first) != 1 || len(last) != 1 || first[0].Path == last[0].Path {
		t.Fatalf("disjoint sitemap shards required: first=%v last=%v err=%v", first, last, err)
	}

	publishSEOFixture(t, ctx, store, uk.ContentID, contractHost, noindex.Version, noindex.Revision, "/uk/draft", "public")
	page, err := store.LookupPublicPage(ctx, contractSite, contractHost, "/uk/draft")
	if err != nil || !page.NoIndex || len(page.Alternates) != 0 {
		t.Fatalf("published noindex page should still be reachable: %+v, %v", page, err)
	}
	page, err = store.LookupPublicPage(ctx, contractSite, contractHost, "/en/guide")
	if err != nil || !slices.Equal(page.Alternates, both[:1]) {
		t.Fatalf("indexable page lost self or included ineligible alternates: %+v, %v", page.Alternates, err)
	}
	entries, err := store.SitemapEntries(ctx, contractSite, contractHost, uuid.Nil, uuid.Nil)
	if err != nil || len(entries) != 1 || entries[0].Path != "/en/guide" {
		t.Fatalf("unexpected sitemap after noindex publication: %v, %v", entries, err)
	}
	if err := store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: uk.ContentID, ActorID: contractActor, ExpectedVersion: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LookupPublicPage(ctx, contractSite, contractHost, "/uk/guide"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn alias remained discoverable: %v", err)
	}

	backfillSEOFixture(t, ctx, store, engine, en.ContentID)
}

func checkSiteSEODependency(t *testing.T, ctx context.Context, writer *Store, engine Engine, dsn string) {
	t.Helper()
	reader, err := Open(ctx, engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	before, page, err := reader.ReadPublicRender(ctx, contractSite, contractHost, "/en/guide")
	if err != nil || before.SettingsGeneration != 0 || !page.SEOSettings.Equal(content.SiteSEO{}) {
		t.Fatalf("unexpected defaults: %+v, %+v, %v", before, page.SEOSettings, err)
	}
	settings := content.SiteSEO{TitlePattern: "{title} | Library", Description: "Global SEO fallback"}
	first, err := writer.SetSiteSEOSettings(ctx, contractSite, 0, settings)
	if err != nil || first.Version != 1 || !first.Settings.Equal(settings) {
		t.Fatalf("site SEO write failed: %+v, %v", first, err)
	}
	if _, err := reader.SetSiteSEOSettings(ctx, contractSite, 0, content.SiteSEO{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale SEO update accepted: %v", err)
	}
	after, page, err := reader.ReadPublicRender(ctx, contractSite, contractHost, "/en/guide")
	if err != nil || after.Item != before.Item || after.SettingsGeneration != 1 || !page.SEOSettings.Equal(settings) {
		t.Fatalf("reader did not see settings plus independent generation: %+v, %+v, %v", after, page.SEOSettings, err)
	}
	none, err := reader.SiteSEOSettings(ctx, uuid.New())
	if err != nil || none.Version != 0 || !none.Settings.Equal(content.SiteSEO{}) {
		t.Fatalf("settings crossed sites: %+v, %v", none, err)
	}
	cleared, err := writer.SetSiteSEOSettings(ctx, contractSite, 1, content.SiteSEO{})
	if err != nil || cleared.Version != 2 {
		t.Fatalf("could not restore built-in defaults: %+v, %v", cleared, err)
	}
	gate, err := reader.PublicGate(ctx, contractSite, contractHost, "/en/guide")
	if err != nil || gate.SettingsGeneration != 2 {
		t.Fatalf("clear did not invalidate prior settings: %+v, %v", gate, err)
	}
}

func publishSEOFixture(t *testing.T, ctx context.Context, store *Store, id, host uuid.UUID, expected, revision int64, path, visibility string) {
	t.Helper()
	if _, err := store.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: id, ActorID: contractActor, ExpectedVersion: expected},
		HostID:            host, Revision: revision, Path: path, Visibility: visibility,
	}); err != nil {
		t.Fatal(err)
	}
}

func backfillSEOFixture(t *testing.T, ctx context.Context, store *Store, engine Engine, id uuid.UUID) {
	t.Helper()
	source, err := newCoreMigrationSource(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	script, _, err := source.ReadUp(44)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := io.ReadAll(script)
	script.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []struct {
		body    string
		noindex bool
	}{
		{`{"format":"pressprout.blocks","version":1,"seo":{"noindex":true,"title":false}}`, true},
		{`{"format":"pressprout.blocks","version":1,"seo":{"noindex":"true"}}`, false},
		{`{"format":"pressprout.blocks","version":"1","seo":{"noindex":true}}`, false},
		{`{"format":"pressprout.blocks","version":1,"seo":true}`, false},
		{`malformed legacy bytes`, false},
	} {
		if _, err := store.db.ExecContext(ctx, store.bind("UPDATE article_revisions SET body=? WHERE content_id=? AND revision=1"), legacy.body, store.id(id)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx, store.bind("UPDATE published_items SET noindex=FALSE WHERE content_id=?"), store.id(id)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx, string(migration)); err != nil {
			t.Fatalf("backfill failed for %s: %v", legacy.body, err)
		}
		page, err := store.LookupPublicPage(ctx, contractSite, contractHost, "/en/guide")
		if err != nil || page.NoIndex != legacy.noindex {
			t.Fatalf("%s backfilled noindex=%t, want %t, err=%v", legacy.body, page.NoIndex, legacy.noindex, err)
		}
	}
}
