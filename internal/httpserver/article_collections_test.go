package httpserver

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestArticleCollectionReadsLivePublicSiblings(t *testing.T) {
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"layout-pet.html": "{{.Content.Title}}"}, nil, nil, "", nil, rendering.ThemeOptions{
		Layouts:     map[string]string{"pet": "Pet"},
		Collections: map[string]rendering.CollectionQuery{"related": {Entry: "layout-pet.html", Namespace: "shelter", Type: "pet", Limit: 1, Filters: map[string]string{"status": "available"}, MatchField: "species"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{ContentID: uuid.New(), Locale: "uk"}}, Fields: content.ThemeFields{"species": {Kind: "text", State: "value", Value: "cat"}}}
	h := &publicHandler{siteID: uuid.New(), hostID: uuid.New(), origin: url.URL{Scheme: "https", Host: "example.test"}, omitArticleImages: true}
	calls := 0
	h.collections = attachedArchiveFixture{listType: func(q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
		calls++
		if namespace != "shelter" || key != "pet" || q.SiteID != h.siteID || q.HostID != h.hostID || q.Locale != "uk" || q.Limit != 2 || q.AttachedPage ||
			!maps.Equal(q.ChoiceFilters, map[string]string{"status": "available", "species": "cat"}) {
			t.Fatalf("unexpected collection query: %+v", q)
		}
		return "Pet", []storage.PublishedItem{page.PublishedItem, {ContentID: uuid.New(), Title: "Sibling", Path: "/sibling", PublishedCard: &storage.PublishedCard{FeaturedImageURL: "/cover"}}}, nil
	}}
	queries := theme.CollectionsFor("layout-pet.html")
	if _, err := h.articleCollections(t.Context(), page, queries, true); !errors.Is(err, errUnknownDependencies) || calls != 0 {
		t.Fatalf("article cache did not bypass a related-publication dependency: %v", err)
	}
	items, err := h.articleCollections(context.Background(), page, queries, false)
	if err != nil || len(items["related"]) != 1 || items["related"][0].Title != "Sibling" || items["related"][0].FeaturedImageURL != "" {
		t.Fatalf("unexpected related cards: %+v, %v", items, err)
	}
	page.Fields = nil
	if items, err := h.articleCollections(t.Context(), page, theme.CollectionsFor("layout-pet.html"), false); err != nil || len(items["related"]) != 0 || calls != 1 {
		t.Fatal("missing comparison field queried unrelated items")
	}
	if _, leaked := theme.CollectionsFor("layout-pet.html")[0].Filters["species"]; leaked {
		t.Fatal("request-specific choice changed immutable theme options")
	}
}
