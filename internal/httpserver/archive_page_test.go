package httpserver

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type attachedArchiveFixture struct {
	*cachedReaderFixture
	listType func(storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error)
}

func (f attachedArchiveFixture) ListPublishedType(_ context.Context, q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
	return f.listType(q, namespace, key)
}

func (f attachedArchiveFixture) ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return nil, nil
}

func TestAttachedTypedArchiveFilters(t *testing.T) {
	const origin = "https://public.example:8443"
	const path = "/en/animals"
	item := storage.PublishedItem{ContentID: uuid.New(), Locale: "en", Title: "Adopt an animal",
		Path: path, Revision: 1, Generation: 1}
	page := storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{PublishedItem: item, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[{"id":"019ab080-0000-8000-8000-00000000ed01","type":"core.paragraph","version":1,"attrs":{"text":"Find your companion"}}],"seo":{"title":"Animals for adoption","description":"Meet our animals."}}`)},
		TypeNamespace:    "core", TypeKey: "page", LayoutKey: "pets",
		Alternates: []storage.LanguageAlternate{{Locale: "uk", Path: "/tvaryny"}, {Locale: "en", Path: path}},
	}
	rows := make([]storage.PublishedItem, archivePageSize+1)
	for i := range rows {
		rows[i] = storage.PublishedItem{ContentID: uuid.New(), Path: "/en/pets/moon", Title: "Moon",
			PublishedAt: time.UnixMicro(20_000_000 - int64(i)).UTC(),
			PublishedCard: &storage.PublishedCard{FeaturedImageURL: "/cover.png", FeaturedImageWidth: 400,
				Fields: content.ThemeFields{"species": {Kind: "text", State: "value", Value: "cat"}}}}
	}
	cursor := encodeArchiveCursor(rows[archivePageSize-1])
	longChoice := strings.Repeat("я", content.MaxChoiceValueBytes/2)
	theme, err := rendering.LoadLocalizedTheme(map[string]string{
		"layout-pets.html": "ordinary page",
		"archive-pet.html": `{{.Head}}{{with .Archive}}<h1>{{.Title}}</h1>{{range .Translations}}<bdi lang="{{.Locale}}">{{.Label}}</bdi>{{end}}{{.Intro}}<form action="{{.BaseURL}}">{{index .ChoiceFilters "species"}}</form>{{if .Next}}<a href="{{.Next}}">Older</a>{{end}}{{range .Items}}<img src="{{.FeaturedImageURL}}" width="{{.FeaturedImageWidth}}">{{with index .Fields "species"}}{{.Value}}{{end}} {{.Title}}{{else}}Empty archive{{end}}{{end}}`,
	}, nil, nil, "", nil, rendering.ThemeOptions{
		Layouts:      map[string]string{"pets": "Animals"},
		ArchivePages: map[string]rendering.ArchivePageBinding{"pets": {Namespace: "shelter", Type: "pet", IndexFilter: "species"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"local", "cached"} {
		t.Run(mode, func(t *testing.T) {
			site, host := uuid.New(), uuid.New()
			for _, tc := range []struct {
				name, query, canonical, robots, next string
				filters                              map[string]string
				status                               int
				empty, continuation                  bool
			}{
				{name: "unfiltered", status: 200, next: "?after=" + cursor},
				{name: "single indexable facet", query: "?species=cat&age_group=&utm_source=homepage", canonical: "?species=cat", next: "?after=" + cursor + "&amp;species=cat", filters: map[string]string{"species": "cat"}, status: 200},
				{name: "one other facet", query: "?age_group=young", robots: "noindex, follow", next: "?after=" + cursor + "&amp;age_group=young", filters: map[string]string{"age_group": "young"}, status: 200},
				{name: "combined", query: "?species=cat&age_group=young", robots: "noindex, follow", next: "?after=" + cursor + "&amp;age_group=young&amp;species=cat", filters: map[string]string{"species": "cat", "age_group": "young"}, status: 200},
				{name: "continuation", query: "?species=cat&after=" + cursor, robots: "noindex, follow", filters: map[string]string{"species": "cat"}, status: 200, continuation: true},
				{name: "encoded continuation", query: "?species=" + url.QueryEscape(longChoice) + "&utm_source=test&after=" + cursor, robots: "noindex, follow", filters: map[string]string{"species": longChoice}, status: 200, continuation: true},
				{name: "oversize choice", query: "?species=" + url.QueryEscape(longChoice) + "x", status: 400},
				{name: "blank form", query: "?species=&age_group=", next: "?after=" + cursor, status: 200},
				{name: "missing typed archive", status: 200, empty: true},
				{name: "repeated choice", query: "?species=cat&species=", status: 400},
				{name: "bad cursor", query: "?species=cat&after=invalid", status: 400},
				{name: "bad escape", query: "?species=%ff", status: 400},
				{name: "unknown choice", query: "?species=invalid", filters: map[string]string{"species": "invalid"}, status: 400},
			} {
				t.Run(tc.name, func(t *testing.T) {
					calls := 0
					reader := attachedArchiveFixture{
						cachedReaderFixture: &cachedReaderFixture{gate: storage.PublicRenderGate{
							Item: item, TypeNamespace: page.TypeNamespace, TypeKey: page.TypeKey, LayoutKey: page.LayoutKey,
						}, page: page},
						listType: func(q storage.ArchiveQuery, namespace, key string) (string, []storage.PublishedItem, error) {
							calls++
							if namespace != "shelter" || key != "pet" || !q.AttachedPage || q.SiteID != site || q.HostID != host ||
								q.Locale != "en" || !maps.Equal(q.ChoiceFilters, tc.filters) || (q.After != nil) != tc.continuation {
								t.Fatalf("unexpected attached archive query %#v (%s/%s)", q, namespace, key)
							}
							if tc.empty {
								return "", nil, storage.ErrNotFound
							}
							if q.ChoiceFilters["species"] == "invalid" {
								return "", nil, storage.ErrInvalid
							}
							if tc.continuation {
								if q.After.ContentID != rows[archivePageSize-1].ContentID {
									t.Fatalf("wrong continuation: %#v", q.After)
								}
								return "Pet", rows[archivePageSize:], nil
							}
							return "Pet", rows, nil
						},
					}
					var handler http.Handler
					var err error
					if mode == "cached" {
						handler, err = newCachedPublic(site, host, origin, reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
							return theme, nil
						}, PublicCacheOptions{})
					} else {
						handler, err = NewPublic(site, host, origin, reader, theme)
					}
					if err != nil {
						t.Fatal(err)
					}
					response := publicRequest(handler, http.MethodGet, path+tc.query, nil)
					body := response.Body.String()
					if response.Code != tc.status || response.Header().Get("X-Robots-Tag") != tc.robots {
						t.Fatalf("HTTP %d with %v: %s", response.Code, response.Header(), body)
					}
					if tc.status != http.StatusOK {
						if tc.filters == nil && calls != 0 {
							t.Fatal("malformed query reached archive storage")
						}
						return
					}
					for _, fragment := range []string{
						`rel="canonical" href="` + origin + path + tc.canonical + `"`,
						`<title>Animals for adoption</title>`, `<h1>Adopt an animal</h1>`, `Find your companion`, `<bdi lang="uk">українська</bdi>`, `<bdi lang="en">English</bdi>`,
						`hreflang="uk" href="` + origin + `/tvaryny"`, `action="` + origin + path + `"`,
					} {
						if !strings.Contains(body, fragment) {
							t.Fatalf("missing %q in %s", fragment, body)
						}
					}
					if tc.empty != strings.Contains(body, "Empty archive") ||
						(!tc.empty && !strings.Contains(body, `<img src="/cover.png" width="400">cat Moon`)) {
						t.Fatalf("incorrect archive cards: %s", body)
					}
					if tc.next != "" && !strings.Contains(body, origin+path+tc.next+`">Older`) {
						t.Fatalf("missing filtered Next link in %s", body)
					}
				})
			}
		})
	}
}
