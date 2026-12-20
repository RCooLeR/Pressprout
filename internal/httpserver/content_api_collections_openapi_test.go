package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestContentAPISectionCollectionsAtOpenAPILimits(t *testing.T) {
	api, f, _ := newCollectionAPI(t)
	schema := httptest.NewRecorder()
	api.ServeHTTP(schema, httptest.NewRequest("GET", "https://public.example"+ContentAPIPath+"/openapi.json", nil))
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct{ MaxItems int }
			}
		}
	}
	if err := json.Unmarshal(schema.Body.Bytes(), &spec); err != nil || schema.Code != 200 {
		t.Fatalf("read served schema: HTTP %d, %v", schema.Code, err)
	}
	maxLists := spec.Components.Schemas["PublicCollections"].Properties["collections"].MaxItems
	maxCards := spec.Components.Schemas["PublicCollection"].Properties["items"].MaxItems
	if maxLists != 8 || maxCards != 100 {
		t.Fatalf("served limits = %d lists of %d cards", maxLists, maxCards)
	}
	const entry = "section-news-single-post.html"
	opts := rendering.ThemeOptions{SectionLayouts: map[string]rendering.SectionLayout{"news": {Label: "News"}}, Collections: map[string]rendering.CollectionQuery{}}
	for i := range maxLists {
		opts.Collections[fmt.Sprintf("list-%d", i)] = rendering.CollectionQuery{Entry: entry, Namespace: "core", Type: "post", Limit: maxCards}
	}
	theme, err := rendering.LoadLocalizedTheme(map[string]string{entry: "news"}, nil, nil, "", nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	api.SetCollectionThemes(func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil })
	f.page.TypeKey, f.page.LayoutKey, f.page.Section.Layout = "post", "", "news"
	rows := []storage.PublishedItem{f.page.PublishedItem}
	for i := range maxCards {
		rows = append(rows, storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Path: fmt.Sprintf("/post-%d", i), PublishedAt: time.Unix(1000-int64(i), 0).UTC()})
	}
	calls := 0
	f.query = func(q storage.ArchiveQuery, ns, key string) (storage.PublicTypeCollection, error) {
		calls++
		if q.Limit != maxCards+1 || q.RelatedTo != f.page.ContentID || ns != "core" || key != "post" {
			t.Fatalf("related query: %+v", q)
		}
		return storage.PublicTypeCollection{Label: "Post", Items: append([]storage.PublishedItem(nil), rows...)}, nil
	}
	w := collectionRequest(t, api, "GET", "?path=%2Fanimals", "", 200)
	var dto contentAPICollections
	if err := json.Unmarshal(w.Body.Bytes(), &dto); err != nil || len(dto.Collections) != maxLists || calls != 2*maxLists {
		t.Fatalf("%d lists, %d calls: %v", len(dto.Collections), calls, err)
	}
	for _, list := range dto.Collections {
		if len(list.Items) != maxCards {
			t.Fatalf("%s: %d cards", list.Name, len(list.Items))
		}
		for i, item := range list.Items {
			if item.ID != rows[i+1].ContentID {
				t.Fatalf("%s: source exclusion or order changed at %d", list.Name, i)
			}
		}
	}
	opts.Collections["extra"] = opts.Collections["list-0"]
	if _, err := rendering.LoadLocalizedTheme(map[string]string{entry: "news"}, nil, nil, "", nil, opts); err == nil {
		t.Fatal("renderer accepted more than the published number of collections")
	}
	delete(opts.Collections, "extra")
	query := opts.Collections["list-0"]
	query.Limit = maxCards + 1
	opts.Collections["list-0"] = query
	if _, err := rendering.LoadLocalizedTheme(map[string]string{entry: "news"}, nil, nil, "", nil, opts); err == nil {
		t.Fatal("renderer accepted more than the published number of cards")
	}
}

func TestContentAPICollectionsOpenAPI(t *testing.T) {
	type operation struct {
		Parameters []struct {
			Name, In string
			Required bool
			Schema   struct{ MaxLength int }
		}
		Responses map[string]json.RawMessage
	}
	var spec struct {
		Paths      map[string]struct{ Get, Head, Options operation }
		Components struct {
			Schemas map[string]struct{ Properties map[string]json.RawMessage }
		}
	}
	if err := json.Unmarshal(contentAPIOpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	route := spec.Paths["/content/collections"]
	for method, op := range map[string]operation{"GET": route.Get, "HEAD": route.Head} {
		query := map[string]bool{}
		for _, p := range op.Parameters {
			if p.In == "query" {
				query[p.Name] = p.Required
				if p.Name == "filter.<field-key>" && p.Schema.MaxLength != content.MaxChoiceValueBytes {
					t.Errorf("%s archive choice maxLength = %d", method, p.Schema.MaxLength)
				}
			}
		}
		if !maps.Equal(query, map[string]bool{"path": true, "name": false, "after": false, "filter.<field-key>": false}) {
			t.Errorf("%s collection query parameters: %v", method, query)
		}
		for _, code := range []string{"200", "304", "400", "404", "503"} {
			if op.Responses[code] == nil {
				t.Errorf("%s collection response missing %s", method, code)
			}
		}
	}
	if route.Options.Responses["204"] == nil || route.Options.Responses["403"] == nil {
		t.Error("collection preflight must document allowed and refused origins")
	}
	for model, keys := range map[string][]string{
		"Detail":               {"collections_url"},
		"PublicCollections":    {"content_id", "locale", "canonical_url", "collections"},
		"PublicCollection":     {"name", "kind", "type", "items", "url", "choices", "filters", "index_filter", "next_cursor"},
		"PublicCollectionCard": {"id", "sticky", "fields", "featured_image", "detail_url"},
	} {
		for _, key := range keys {
			if spec.Components.Schemas[model].Properties[key] == nil {
				t.Errorf("collection schema missing %s.%s", model, key)
			}
		}
	}
}
