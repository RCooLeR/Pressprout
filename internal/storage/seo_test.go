package storage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/google/uuid"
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
	fr := add("fr", uuid.New(), "public")
	for _, tc := range []struct {
		id   uuid.UUID
		want string
	}{{en.ContentID, "/en/guide"}, {fr.ContentID, ""}} {
		if got, err := store.PublicCanonicalTarget(ctx, contractSite, contractHost, tc.id); err != nil || got != tc.want {
			t.Fatalf("canonical target got %q, %v, want %q", got, err, tc.want)
		}
	}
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
	if path, err := store.PublicCanonicalTarget(ctx, contractSite, contractHost, uk.ContentID); err != nil || path != "" {
		t.Fatalf("noindex target got %q, %v", path, err)
	}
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
	entry := entries[0]
	if entry.ContentID != en.ContentID || entry.TypeID != contractType || entry.TypeNamespace != "contract" ||
		entry.TypeKey != "resource" || entry.Locale != "en" || entry.Revision != en.Revision ||
		!entry.PublishedAt.Equal(page.PublishedAt) || !entry.UpdatedAt.Equal(page.UpdatedAt) {
		t.Fatalf("sitemap did not retain the published edition identity and dates: %+v", entry)
	}
	if err := store.Unpublish(ctx, PublicationChange{SiteID: contractSite, ContentID: uk.ContentID, ActorID: contractActor, ExpectedVersion: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LookupPublicPage(ctx, contractSite, contractHost, "/uk/guide"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdrawn alias remained discoverable: %v", err)
	}

	// 512 Japanese characters save, publish and read back for article, site and type SEO; 513 are refused.
	jpDesc := strings.Repeat("漢", 512)
	jpBody, err := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1, "blocks": []any{},
		"seo": map[string]any{"title": strings.Repeat("あ", 256), "description": jpDesc},
	})
	if err != nil {
		t.Fatal(err)
	}
	jpDraft, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "ja", Title: "日本語テスト", Slug: "jp-seo", Body: jpBody,
	})
	if err != nil {
		t.Fatalf("512-char Japanese draft failed: %v", err)
	}
	publishSEOFixture(t, ctx, store, jpDraft.ContentID, contractHost, jpDraft.Version, jpDraft.Revision, "/ja/jp-seo", "public")
	jpSettings := content.SiteSEO{
		Description: jpDesc,
		Types:       map[string]content.TypeSEO{"resource": {Description: jpDesc}},
	}
	savedSiteSEO, err := store.SetSiteSEOSettings(ctx, contractSite, 2, jpSettings)
	if err != nil || savedSiteSEO.Settings.Description != jpDesc || savedSiteSEO.Settings.Types["resource"].Description != jpDesc {
		t.Fatalf("512-char Japanese site/type SEO failed: %+v, %v", savedSiteSEO, err)
	}
	_, jpPage, err := store.ReadPublicRender(ctx, contractSite, contractHost, "/ja/jp-seo")
	if err != nil || content.ReadSEO(jpPage.Body).Description != jpDesc || jpPage.SEOSettings.Description != jpDesc || jpPage.SEOSettings.Types["resource"].Description != jpDesc {
		t.Fatalf("512-char Japanese public render did not round trip: %v", err)
	}
	if _, err := store.SetSiteSEOSettings(ctx, contractSite, savedSiteSEO.Version, content.SiteSEO{Description: strings.Repeat("漢", 513)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("513-char site description accepted: %v", err)
	}
	tooLongBody, _ := json.Marshal(map[string]any{
		"format": "pressprout.blocks", "version": 1, "blocks": []any{},
		"seo": map[string]any{"description": strings.Repeat("漢", 513)},
	})
	if _, err := store.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: contractType, OwnerID: contractActor, EditorID: contractActor,
		Locale: "ja", Title: "長すぎ", Slug: "jp-seo-long", Body: tooLongBody,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("513-char article description accepted: %v", err)
	}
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
