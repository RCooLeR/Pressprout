package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type permalinkFixture struct {
	searchFixture
	taxonomyFixture
	bases storage.PermalinkBases
}

func (f permalinkFixture) ReadPermalinkBases(context.Context, uuid.UUID) (storage.PermalinkBases, error) {
	return f.bases, nil
}

func (permalinkFixture) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk"}}, nil
}

func cleanPermalinkReader(bases storage.PermalinkBases) permalinkFixture {
	return permalinkFixture{
		bases: bases,
		searchFixture: searchFixture{collectionFixture: collectionFixture{
			lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
				return storage.PublicPage{}, storage.ErrNotFound
			},
			list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return nil, nil },
		}},
		taxonomyFixture: func(_ context.Context, q storage.ArchiveQuery, kind, slug string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
			if slug == "retired" {
				return storage.TaxonomyTerm{}, nil, storage.ErrNotFound
			}
			return storage.TaxonomyTerm{Locale: q.Locale, Kind: kind, Slug: "events", Label: "Events"}, nil, nil
		},
	}
}

func TestLocalizedCleanPermalinks(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	reader := cleanPermalinkReader(storage.PermalinkBases{CategoryBase: "новини", TagBase: "теги", SearchBase: "пошук", FeedBase: "новини/стрічка"})
	const origin = "https://public.example:8443"
	legacy, err := newTaxonomy(site, host, origin, reader)
	if err != nil {
		t.Fatal(err)
	}
	public := newTestPublic(t, site, host, reader)
	for locale, prefix := range map[string]string{"en": "/", "uk": "/uk/"} {
		for kind, base := range map[string]string{"category": "новини", "tag": "теги"} {
			res := publicRequest(legacy, http.MethodGet, TaxonomyPrefix+locale+"/"+kind+"/events", nil)
			location := res.Header().Get("Location")
			if res.Code != 308 || location != origin+prefix+url.PathEscape(base)+"/events/" {
				t.Fatalf("%s %s: %d %q", locale, kind, res.Code, location)
			}
			if got := publicRequest(public, http.MethodGet, location, nil); got.Code != 200 {
				t.Fatalf("%s: %d", location, got.Code)
			}
		}
		for _, suffix := range []string{"пошук/", "новини/стрічка.rss", "новини/стрічка.atom"} {
			path := (&url.URL{Path: prefix + suffix}).EscapedPath()
			if got := publicRequest(public, http.MethodGet, path, nil); got.Code != 200 {
				t.Fatalf("%s: %d", path, got.Code)
			}
		}
	}
}

func TestCleanTermNotFoundReport(t *testing.T) {
	reader := cleanPermalinkReader(storage.PermalinkBases{CategoryBase: "topics", TagBase: "tags"})
	public := newTestPublic(t, uuid.New(), uuid.New(), reader)
	hits := map[string]int64{}
	recorder := NewNotFoundRecorder(notFoundWriterFunc(func(_ context.Context, _, _ uuid.UUID, batch []storage.NotFoundHit) error {
		for _, hit := range batch {
			hits[hit.Path] += hit.Hits
		}
		return nil
	}))
	public.(*publicHandler).notFound = recorder
	for _, enabled := range []bool{true, false} {
		req := httptest.NewRequest(http.MethodGet, "https://public.example:8443/topics/events/", nil)
		out := httptest.NewRecorder()
		public.ServeHTTP(out, req.WithContext(builtinmodules.NewContext(req.Context(), builtinmodules.Everything().With(builtinmodules.Downloads, enabled))))
		if out.Code != 200 {
			t.Fatalf("downloads enabled=%v: %d", enabled, out.Code)
		}
	}
	for path, want := range map[string]int{"/topics/retired/": 404, "/tags/retired/": 404, "/missing": 404, "/topics/alias": 308, "/topics/events": 308} {
		if got := publicRequest(public, http.MethodGet, path, nil); got.Code != want {
			t.Fatalf("%s: %d", path, got.Code)
		}
	}
	if err := recorder.flush(recorder.takePending(true)); err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || hits["/topics/retired"] != 1 || hits["/tags/retired"] != 1 || hits["/missing"] != 1 {
		t.Fatalf("recorded misses: %v", hits)
	}
}
