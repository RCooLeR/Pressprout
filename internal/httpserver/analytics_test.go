package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type statisticsStore struct {
	mu      sync.Mutex
	batches []storage.AnalyticsDayBatch
}

func (s *statisticsStore) RecordAnalyticsDay(_ context.Context, _, _ uuid.UUID, batch storage.AnalyticsDayBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, batch)
	return nil
}

func (*statisticsStore) ReadModules(context.Context) (builtinmodules.Set, error) {
	return builtinmodules.Everything(), nil
}

// Article views count after the cache decision: misses, hits, revalidations and bypasses alike,
// never HEAD, redirects, Do Not Track, diagnostics probes or bots (counted apart).
func TestPublicArticleViewsReachTheStatistics(t *testing.T) {
	site, host, article := uuid.New(), uuid.New(), uuid.New()
	item := storage.PublishedItem{ContentID: article, SiteID: site, HostID: host, Path: "/en/guide", Locale: "en", Title: "Guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{gate: storage.PublicRenderGate{Item: item}, page: storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{PublishedItem: item, Body: []byte(`[]`)},
	}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	store := &statisticsStore{}
	recorder := analytics.NewRecorder(store)
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, PublicCacheOptions{PublicPageOptions: PublicPageOptions{Analytics: recorder}})
	if err != nil {
		t.Fatal(err)
	}
	browser := func(extra ...string) http.Header {
		header := http.Header{"User-Agent": {"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"}, "Accept": {"text/html"}}
		for i := 0; i+1 < len(extra); i += 2 {
			header.Set(extra[i], extra[i+1])
		}
		return header
	}
	first := publicRequest(handler, http.MethodGet, item.Path, browser("Referer", "https://www.search.example/results"))
	hit := publicRequest(handler, http.MethodGet, item.Path, browser("Referer", "https://public.example:8443/en/"))
	revalidated := publicRequest(handler, http.MethodGet, item.Path, browser("If-None-Match", first.Header().Get("ETag")))
	bypass := publicRequest(handler, http.MethodGet, item.Path, browser("Cookie", "theme=dark"))
	if first.Code != 200 || hit.Header().Get("Cache-Status") != "Pressprout; hit" || revalidated.Code != http.StatusNotModified || bypass.Code != 200 {
		t.Fatalf("responses %d %q %d %d", first.Code, hit.Header().Get("Cache-Status"), revalidated.Code, bypass.Code)
	}
	if head := publicRequest(handler, http.MethodHead, item.Path, browser()); head.Code != 200 {
		t.Fatalf("HEAD %d", head.Code)
	}
	if moved := publicRequest(handler, http.MethodGet, "/en/guide/", browser()); moved.Code != http.StatusPermanentRedirect {
		t.Fatalf("alias %d", moved.Code)
	}
	publicRequest(handler, http.MethodGet, item.Path, browser("DNT", "1"))
	publicRequest(handler, http.MethodGet, item.Path, browser("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"))
	probe := httptest.NewRequest(http.MethodGet, item.Path, nil)
	probe.Host, probe.Header = "PUBLIC.example:8443", browser()
	handler.ServeHTTP(httptest.NewRecorder(), probe.WithContext(diagnostics.Debug(probe.Context())))

	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(store.batches) != 1 {
		t.Fatalf("batches %+v", store.batches)
	}
	batch := store.batches[0]
	want := storage.AnalyticsTotals{Views: 4, ReferredViews: 1, DirectViews: 2, InternalViews: 1, BotRequests: 1}
	if batch.Totals != want || len(batch.Articles) != 1 || batch.Articles[0] != (storage.AnalyticsArticleCount{ContentID: article, Locale: "en", Views: 4}) ||
		len(batch.Referrers) != 1 || batch.Referrers[0] != (storage.AnalyticsReferrerCount{Host: "search.example", Views: 1}) {
		t.Fatalf("recorded %+v", batch)
	}
}

// Term archives count as listing views when the page is answered (200 or 304),
// with their referrer and its category; HEAD and bots do not count as views.
func TestTermArchiveViewsReachTheStatistics(t *testing.T) {
	site, host, term := uuid.New(), uuid.New(), uuid.New()
	current, err := defaultCurrentTheme()
	if err != nil {
		t.Fatal(err)
	}
	store := &statisticsStore{}
	recorder := analytics.NewRecorder(store)
	handler, err := newTaxonomyWithThemes(site, host, "https://public.example:8443", taxonomyFixture(func(context.Context, storage.ArchiveQuery, string, string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
		return storage.TaxonomyTerm{ID: term, Locale: "en", Kind: "category", Slug: "coffee", Label: "Coffee"}, nil, nil
	}), current, recorder)
	if err != nil {
		t.Fatal(err)
	}
	browser := http.Header{"User-Agent": {"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"}, "Accept": {"text/html"},
		"Referer": {"https://t.co/abc"}}
	path := TaxonomyPrefix + "en/category/coffee"
	if page := publicRequest(handler, http.MethodGet, path, browser); page.Code != 200 {
		t.Fatalf("term archive %d", page.Code)
	}
	if head := publicRequest(handler, http.MethodHead, path, browser); head.Code != 200 {
		t.Fatalf("HEAD %d", head.Code)
	}
	if err := recorder.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(store.batches) != 1 {
		t.Fatalf("batches %+v", store.batches)
	}
	batch := store.batches[0]
	if batch.Totals != (storage.AnalyticsTotals{ListingViews: 1, ReferredViews: 1, SocialViews: 1}) || len(batch.Listings) != 1 ||
		batch.Listings[0] != (storage.AnalyticsListingCount{Kind: storage.ListingTerm, Ref: term.String(), Locale: "en", Views: 1}) {
		t.Fatalf("recorded %+v", batch)
	}
}
