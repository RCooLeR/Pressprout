package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type cachedReaderFixture struct {
	gate       storage.PublicRenderGate
	page       storage.PublicPage
	gates      int
	loads      int
	lookupErr  error
	beforeLoad func()
}

func TestCachedPublicRechecksDynamicBlockEligibilityOnEveryRequest(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Path: "/en/guide", Locale: "en", Title: "Guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{gate: storage.PublicRenderGate{Item: item}, page: storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{PublishedItem: item, Body: []byte("module revision")},
	}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	targetVisible := true
	var detections, resolutions int
	prepare := func(_ context.Context, _ string, body json.RawMessage, allowDynamic bool) ([]content.Block, bool, error) {
		if string(body) != "module revision" {
			return []content.Block{{Type: "paragraph", Text: "Native paragraph"}}, false, nil
		}
		if !allowDynamic {
			detections++
			return nil, true, nil
		}
		resolutions++
		if targetVisible {
			return []content.Block{{Type: "fixture.summary", Text: "Visible target", URL: "/en/target"}}, true, nil
		}
		return nil, true, nil
	}
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, PublicCacheOptions{PublicPageOptions: PublicPageOptions{ModuleBlocks: prepare}})
	if err != nil {
		t.Fatal(err)
	}
	// Reusing a bypass decision saves a second body load while allowing the
	// target to disappear and return without republishing the source article.
	for i, eligible := range []bool{true, false, true} {
		targetVisible = eligible
		response := publicRequest(handler, http.MethodGet, item.Path, nil)
		if response.Code != 200 || strings.Contains(response.Body.String(), "/en/target") != eligible ||
			response.Header().Get("Cache-Control") != "private, no-store" || response.Header().Get("ETag") != "" {
			t.Fatalf("request %d served stale or cacheable dynamic HTML: %d %v", i+1, response.Code, response.Header())
		}
	}
	if detections != 1 || resolutions != 3 || reader.loads != 4 {
		t.Fatalf("dynamic requests: detections=%d resolutions=%d body reads=%d", detections, resolutions, reader.loads)
	}
	reader.gate.Item.Revision, reader.gate.Item.Generation = 2, 2
	reader.page.PublishedItem, reader.page.Body = reader.gate.Item, []byte("native revision")
	first := publicRequest(handler, http.MethodGet, item.Path, nil)
	warm := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {first.Header().Get("ETag")}})
	if !strings.Contains(first.Body.String(), "Native paragraph") || warm.Code != http.StatusNotModified || reader.loads != 5 {
		t.Fatal("removing the last dynamic block did not restore normal caching on the new revision")
	}
}

func (f *cachedReaderFixture) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return f.page, f.lookupErr
}

func (f *cachedReaderFixture) ReadArticleRender(ctx context.Context, _, _ uuid.UUID, _ string, load bool, menu storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error) {
	if load {
		f.loads++
		if f.beforeLoad != nil {
			f.beforeLoad()
		}
	} else {
		f.gates++
	}
	gate := f.gate
	if f.lookupErr == nil && !gate.Redirect {
		var err error
		gate.NavigationKey, err = menu(ctx, gate)
		if err != nil {
			return gate, storage.PublicPage{}, err
		}
	}
	return gate, f.page, f.lookupErr
}

func TestCachedPublicRetriesWhenPublicationChangesDuringMiss(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Old", Path: "/en/guide", Revision: 1, Generation: 1}
	f := &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}},
	}
	f.beforeLoad = func() {
		f.gate.Item.Generation++
		f.gate.Item.Revision++
		f.gate.Item.Title = "New"
		f.page.PublishedItem = f.gate.Item
		f.beforeLoad = nil
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	var renders int
	handler, err := newCachedPublic(site, host, "https://public.example:8443", f, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		renders++
		return theme, nil
	}, PublicCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	page := publicRequest(handler, http.MethodGet, item.Path, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<h1>New</h1>") || f.gates != 2 || f.loads != 2 || renders != 1 {
		t.Fatalf("used the wrong render snapshot: %d, reads=%d/%d, renders=%d", page.Code, f.gates, f.loads, renders)
	}
}

func TestCachedPublicGatesBeforeReuseAndBypassesPrivateRequests(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Published", Path: "/en/guide", Revision: 1, Generation: 1}
	f := &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item, TypeKey: "resource"},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}, TypeKey: "resource"},
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(8, time.Minute)
	var renders int
	handler, err := newCachedPublic(site, host, "https://public.example:8443", f, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		renders++
		return theme, nil
	}, PublicCacheOptions{PublicPageOptions: PublicPageOptions{TraceStore: traces}})
	if err != nil {
		t.Fatal(err)
	}
	first := publicRequest(handler, http.MethodGet, item.Path, nil)
	tag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || tag == "" || first.Header().Get("Cache-Status") != "Pressprout; fwd=uri-miss" {
		t.Fatalf("cache miss response: %d, %v", first.Code, first.Header())
	}
	warm := publicRequest(handler, http.MethodHead, item.Path, http.Header{"If-None-Match": {tag}})
	if warm.Code != http.StatusNotModified || warm.Body.Len() != 0 || warm.Header().Get("Cache-Status") != "Pressprout; hit" ||
		renders != 1 || f.loads != 1 || f.gates != 2 {
		t.Fatalf("warm hit rendered or skipped gate: %d %v, renders=%d gate=%d builds=%d", warm.Code, warm.Header(), renders, f.gates, f.loads)
	}

	for _, check := range []struct {
		suffix  string
		headers http.Header
		debug   bool
		reason  string
	}{
		{"?token=private-value", nil, false, "bypass_query"},
		{"", http.Header{"Authorization": {"Bearer private-token"}}, false, "bypass_authorization"},
		{"", http.Header{"Cookie": {"session=private-cookie"}}, false, "bypass_cookie"},
		{"", nil, true, "bypass_debug"},
	} {
		req := httptest.NewRequest(http.MethodGet, "https://public.example:8443"+item.Path+check.suffix, nil)
		for k, v := range check.headers {
			req.Header[k] = v
		}
		if check.debug {
			req = req.WithContext(diagnostics.Debug(req.Context()))
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("ETag") != "" {
			t.Fatalf("private request cached: %d %v", res.Code, res.Header())
		}
		latest := traces.Latest(site, 1)
		if len(latest) != 1 || latest[0].Cache != check.reason || strings.Contains(latest[0].RouteFingerprint, item.Path) {
			t.Fatalf("unexpected diagnostic decision %+v", latest)
		}
	}
	if renders != 1 || f.loads != 5 {
		t.Fatalf("bypassed requests reused anonymous HTML: %d renders", renders)
	}
	f.lookupErr = storage.ErrNotFound
	stale := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {tag}})
	if stale.Code != http.StatusNotFound || stale.Header().Get("ETag") != "" || stale.Header().Get("Cache-Status") != "" {
		t.Fatalf("withdrawn page leaked a cache response: %d %v", stale.Code, stale.Header())
	}
}

type cachedLanguageReader struct{ *cachedReaderFixture }

func (f cachedLanguageReader) PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error) {
	return storage.ArticleLanguages{Current: "en", Locales: []string{"en", "fr"}, Editions: []storage.LanguageAlternate{{Locale: "en", Path: f.page.Path}}}, nil
}

func TestCachedPublicUsesLiveContentFallback(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Guide", Path: "/en/guide", Revision: 1, Generation: 1}
	reader := cachedLanguageReader{&cachedReaderFixture{gate: storage.PublicRenderGate{Item: item}, page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}}}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	enabled := LiveOptionsSnapshot{ContentFallbackLocale: "en"}
	first, second := NewLiveOptions(enabled), NewLiveOptions(enabled)
	newCache := func(options *LiveOptions) http.Handler {
		t.Helper()
		handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
			return theme, nil
		}, PublicCacheOptions{PublicPageOptions: PublicPageOptions{LiveOptions: options}})
		if err != nil {
			t.Fatal(err)
		}
		return handler
	}
	check := func(handler http.Handler, fallback bool) {
		t.Helper()
		res := publicRequest(handler, http.MethodGet, item.Path, nil)
		body := res.Body.String()
		if res.Code != http.StatusOK || strings.Contains(body, articleLanguageParam+"=fr") != fallback || strings.Contains(body, "Translation unavailable") == fallback {
			t.Fatalf("fallback %t, status %d: %s", fallback, res.Code, body)
		}
	}
	a, b := newCache(first), newCache(second)
	check(a, true)
	check(b, true)
	first.Update(LiveOptionsSnapshot{})
	check(a, false)
	check(b, true)
	// An update during a miss must not change the options used to render its key.
	reader.beforeLoad = func() { second.Update(enabled) }
	second.Update(LiveOptionsSnapshot{})
	check(b, false)
	first.Update(enabled)
	check(a, true)
	check(b, true)
	if reader.loads != 4 {
		t.Fatalf("got %d loads, want two per cache", reader.loads)
	}
}

func TestSiteSEOInvalidatesIndependentPublicCaches(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Guide", Path: "/en/guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{gate: storage.PublicRenderGate{Item: item, SettingsGeneration: 1},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}, SEOSettings: content.SiteSEO{TitlePattern: "{title} | Old"}}}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	newCache := func() http.Handler {
		t.Helper()
		handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
			return theme, nil
		}, PublicCacheOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return handler
	}
	first, second := newCache(), newCache()
	tags := make([]string, 0, 2)
	for _, handler := range []http.Handler{first, second} {
		res := publicRequest(handler, http.MethodGet, item.Path, nil)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "<title>Guide | Old</title>") {
			t.Fatal("could not warm cache with original defaults")
		}
		tags = append(tags, res.Header().Get("ETag"))
	}
	reader.gate.SettingsGeneration++
	reader.page.SEOSettings.TitlePattern = "{title} | New"
	for i, handler := range []http.Handler{first, second} {
		res := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {tags[i]}})
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "<title>Guide | New</title>") || res.Header().Get("ETag") == tags[i] {
			t.Fatalf("cache %d reused the old metadata after only settings changed: %d %v", i, res.Code, res.Header())
		}
	}
}

func TestSiteProfileInvalidatesIndependentPublicCaches(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Guide", Path: "/en/guide", Revision: 1, Generation: 1}
	profile := storage.SiteProfile{SiteTitle: "First & <Edition>", Tagline: "Original tagline"}
	reader := &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item, SiteProfile: profile},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}, SiteProfile: profile},
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handlers := make([]http.Handler, 2)
	tags := make([]string, len(handlers))
	for i := range handlers {
		handlers[i], err = newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
			return theme, nil
		}, PublicCacheOptions{})
		if err != nil {
			t.Fatal(err)
		}
		first := publicRequest(handlers[i], http.MethodGet, item.Path, nil)
		body := first.Body.String()
		if first.Code != http.StatusOK || !strings.Contains(body, `<title>Guide</title>`) ||
			!strings.Contains(body, `property="og:site_name" content="First &amp; &lt;Edition&gt;"`) ||
			!strings.Contains(body, `"@type":"WebSite"`) || !strings.Contains(body, "Original tagline") {
			t.Fatalf("original profile missing or unsafe on cache %d: %d %s", i, first.Code, body)
		}
		tags[i] = first.Header().Get("ETag")
	}
	reader.gate.SiteProfile = storage.SiteProfile{}
	reader.page.SiteProfile = storage.SiteProfile{}
	for i, handler := range handlers {
		result := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {tags[i]}})
		body := result.Body.String()
		if result.Code != http.StatusOK || result.Header().Get("ETag") == tags[i] ||
			strings.Contains(body, "og:site_name") || strings.Contains(body, `"@type":"WebSite"`) || strings.Contains(body, "Original tagline") {
			t.Fatalf("cache %d retained a cleared profile: %d %s", i, result.Code, body)
		}
	}
}

func TestHTMLCacheBoundsAndRecency(t *testing.T) {
	c := newHTMLCache(PublicCacheOptions{MaxEntries: 2, MaxBytes: 2500, MaxEntryBytes: 1536})
	key := func(rev int64) htmlCacheKey {
		return htmlCacheKey{PublicRenderGate: storage.PublicRenderGate{Item: storage.PublishedItem{Revision: rev}}}
	}
	ctx := context.Background()
	load := func(context.Context) (representation, error) { return representation{body: make([]byte, 64)}, nil }
	for _, revision := range []int64{1, 2, 1, 3} {
		if _, _, err := c.resolve(ctx, key(revision), load); err != nil {
			t.Fatal(err)
		}
	}
	if c.entries[key(1)] == nil || c.entries[key(2)] != nil || c.entries[key(3)] == nil {
		t.Fatal("cache did not evict least recently used entry")
	}
	if _, _, err := c.resolve(ctx, key(4), func(context.Context) (representation, error) {
		return representation{body: make([]byte, 1024)}, nil
	}); err != nil || c.entries[key(4)] != nil {
		t.Fatalf("oversized body was stored or served as error: %v", err)
	}
	if _, _, err := c.resolve(ctx, key(5), func(context.Context) (representation, error) {
		return representation{}, errors.New("render failed")
	}); err == nil || c.entries[key(5)] != nil {
		t.Fatal("cached a render failure")
	}
}

func TestHTMLCacheCoalescingSurvivesLeaderCancellation(t *testing.T) {
	c := newHTMLCache(PublicCacheOptions{MaxEntries: 1, MaxBytes: 8192, MaxEntryBytes: 4096})
	started, release := make(chan struct{}), make(chan struct{})
	key := htmlCacheKey{}
	load := func(ctx context.Context) (representation, error) {
		close(started)
		<-release
		return representation{body: []byte("one response")}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	leaderExited := make(chan error, 1)
	go func() {
		_, _, err := c.resolve(ctx, key, load)
		leaderExited <- err
	}()
	<-started
	cancel()
	if err := <-leaderExited; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader did not stop waiting: %v", err)
	}
	// Use an already cancelled second waiter to observe the in-flight key
	// without relying on scheduler timing to wake it before the render ends.
	if _, decision, _ := c.resolve(ctx, key, load); decision != "coalesced" {
		t.Fatalf("second request did not join in-flight key: %s", decision)
	}
	close(release)
	value, _, err := c.resolve(context.Background(), key, load)
	if err != nil || string(value.body) != "one response" {
		t.Fatalf("cancelled leader lost representation: %q, %v", value.body, err)
	}
}

type purgeFixture struct {
	site    uuid.UUID
	cleared bool
}

func (f *purgeFixture) BumpSiteCacheGeneration(_ context.Context, site uuid.UUID) (int64, error) {
	if f.cleared || site != f.site {
		return 0, storage.ErrInvalid
	}
	return 5, nil
}

func (f *purgeFixture) ClearCache() int        { f.cleared = true; return 3 }
func (f *purgeFixture) CacheStats() CacheStats { return CacheStats{} }

func TestPurgeSiteCacheCommitsBeforeClearing(t *testing.T) {
	f := &purgeFixture{site: uuid.New()}
	if _, _, err := PurgeSiteCache(t.Context(), f, uuid.New(), f); err == nil || f.cleared {
		t.Fatal("failed generation update cleared local cache")
	}
	gen, cleared, err := PurgeSiteCache(t.Context(), f, f.site, f)
	if err != nil || gen != 5 || cleared != 3 || !f.cleared {
		t.Fatalf("purge returned %d, %d, %v", gen, cleared, err)
	}
}

func TestHTMLCacheCapacity(t *testing.T) {
	defaults := newHTMLCache(PublicCacheOptions{})
	if defaults.maxEntries != 128 || defaults.maxBytes != 32<<20 || defaults.maxEntry != 512<<10 || cap(defaults.renderSlots) != 8 || defaults.maxFills != 64 {
		t.Fatal("cache defaults changed")
	}
	cache := newHTMLCache(PublicCacheOptions{RenderSlots: 2, MaxFills: 1, MaxBytes: 8192})
	if cap(cache.renderSlots) != 2 || cache.maxEntry != 8192 {
		t.Fatal("cache overrides ignored")
	}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, _, err := cache.resolve(t.Context(), htmlCacheKey{fallback: "one"}, func(context.Context) (representation, error) {
			close(started)
			<-release
			return representation{body: []byte("page")}, nil
		})
		done <- err
	}()
	<-started
	_, decision, err := cache.resolve(t.Context(), htmlCacheKey{fallback: "two"}, func(context.Context) (representation, error) {
		return representation{}, errors.New("unexpected second fill")
	})
	close(release)
	if first := <-done; first != nil || !errors.Is(err, errRenderBusy) || decision != "busy" {
		t.Fatalf("fills: %v, %s, %v", first, decision, err)
	}
}
