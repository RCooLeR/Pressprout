package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestLocalThemeSamplesArticleOutcomesAfterRouteDispatch(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	theme, err := rendering.LoadEntries(map[string]string{"single.html": "<h1>{{.Content.Title}}</h1>", "404.html": "Missing"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(8, time.Minute)
	lookup := lookupPublicFunc(func(ctx context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
		diagnostics.SQL(ctx, "read_article", "SELECT title FROM fixture WHERE path=?", time.Now())
		page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{
			Title: "Local article", Locale: "en", Path: "/en/guide", Revision: 3, Generation: 5,
		}}}
		switch path {
		case "/en/guide":
			return page, nil
		case "/en/previous":
			page.Redirect, page.RedirectStatus = true, 301
			return page, nil
		default:
			return storage.PublicPage{}, storage.ErrNotFound
		}
	})
	handler, err := NewPublicWithThemes(site, host, "https://public.example:8443", lookup,
		func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{TraceStore: traces, TraceEvery: 2})
	if err != nil {
		t.Fatal(err)
	}
	// Neither a reserved search path nor a rejected method consumes an
	// article's sampling slot. The second eligible request is sampled.
	publicRequest(handler, http.MethodGet, "/_pressprout/en/search?q=private", nil)
	publicRequest(handler, http.MethodPost, "/en/guide", nil)
	first := publicRequest(handler, http.MethodGet, "/en/guide", nil)
	if first.Code != 200 || first.Header().Get("ETag") == "" || len(traces.Latest(site, 8)) != 0 {
		t.Fatal("first eligible request was not served normally before the sampling interval")
	}
	head := publicRequest(handler, http.MethodHead, "/en/guide", http.Header{"If-None-Match": {first.Header().Get("ETag")}})
	rows := traces.Latest(site, 8)
	if head.Code != 304 || head.Body.Len() != 0 || len(rows) != 1 || rows[0].Method != "HEAD" ||
		rows[0].TemplateSource != "templates/single.html" || rows[0].Revision != 3 || rows[0].PublicationGeneration != 5 ||
		rows[0].SQLCalls != 1 || rows[0].Cache != "live_theme" || rows[0].ThemeGeneration != 0 ||
		rows[0].TemplateLookup == nil || !slices.Equal(rows[0].TemplateLookup.Candidates, []string{"single.html"}) {
		t.Fatal("conditional local-theme request lost its result or trace")
	}
	for _, test := range []struct {
		path, outcome, source string
		status                int
	}{
		{"/en/previous", "redirect_or_invalid", "", 301},
		{"/en/missing", "route_error", "templates/404.html", 404},
	} {
		req := httptest.NewRequest(http.MethodGet, "https://public.example:8443"+test.path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req.WithContext(diagnostics.Debug(req.Context())))
		last := traces.Latest(site, 1)[0]
		if w.Code != test.status || last.Outcome != test.outcome || last.TemplateSource != test.source || last.SQLCalls != 1 {
			t.Errorf("%s: HTTP %d, trace outcome %q, template %q, SQL calls %d", test.path, w.Code, last.Outcome, last.TemplateSource, last.SQLCalls)
		}
		if test.status == 404 && (last.TemplateLookup == nil || !slices.Equal(last.TemplateLookup.Candidates, []string{"404.html"})) {
			t.Fatal("the themed 404 did not record its actual lookup")
		}
	}
}

func TestArchiveTraceRedactsUnmatchedTermFilename(t *testing.T) {
	theme, err := rendering.LoadEntries(map[string]string{"taxonomy-tag.html": "<main>{{.Archive.Title}}</main>"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(1, time.Minute)
	site := uuid.New()
	req := httptest.NewRequest(http.MethodGet, "/tags/sensitive-slug", nil)
	ctx, sample := traces.Begin(req.Context(), site, req.Method, req.URL.Path)
	page := rendering.ArchivePage{Locale: "uk", Taxonomy: "tag", TermSlug: "sensitive-slug"}
	response := httptest.NewRecorder()
	writeArchive(ctx, response, req, func(context.Context) (*rendering.Renderer, error) { return theme, nil }, hostNavigation{}, page, "")
	traces.Finish(sample)
	trace := traces.Latest(site, 1)[0]
	body, err := json.Marshal(trace)
	if response.Code != 200 || err != nil || strings.Contains(string(body), page.TermSlug) || trace.TemplateLookup == nil ||
		!slices.Equal(trace.TemplateLookup.Candidates, []string{"taxonomy-tag-{term}.html", "taxonomy-tag.html"}) {
		t.Fatalf("archive trace lookup: status %d, trace %s, error %v", response.Code, body, err)
	}
}

func TestArticleProbeKeepsItsResultAndRejectsAReassignedRoute(t *testing.T) {
	site, host, id := uuid.New(), uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, ContentID: id, Locale: "en", Title: "Published", Path: "/en/guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}},
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(1, time.Minute)
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader,
		func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
		PublicCacheOptions{PublicPageOptions: PublicPageOptions{TraceStore: traces, TraceEvery: 10000}})
	if err != nil {
		t.Fatal(err)
	}
	probeRequest := func() (*httptest.ResponseRecorder, *diagnostics.ArticleProbe) {
		request := httptest.NewRequest(http.MethodHead, "https://public.example:8443/en/guide", nil)
		ctx, probe := diagnostics.ProbeArticle(request.Context(), id)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request.WithContext(ctx))
		return response, probe
	}
	response, initial := probeRequest()
	if response.Code != http.StatusOK || initial.Trace.ID == uuid.Nil || initial.Trace.Cache != "bypass_debug" || initial.Trace.TemplateLookup == nil {
		t.Fatal("forced HEAD did not return its render trace under sparse sampling")
	}
	reader.gate.Item.ContentID = uuid.New()
	reader.page.PublishedItem = reader.gate.Item
	response, moved := probeRequest()
	if response.Code != http.StatusNotFound || moved.Trace.TemplateLookup != nil || moved.Trace.ID == initial.Trace.ID {
		t.Fatal("probe rendered a replacement article or reused its previous sample")
	}
	if _, retained := traces.Get(site, initial.Trace.ID); retained || initial.Trace.TemplateLookup == nil {
		t.Fatal("request-local result was lost when its sample was displaced")
	}
}

func TestCachedPublicReportsDependencyGenerationsWithoutLinkData(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, ContentID: uuid.New(), Locale: "en", Title: "Published",
		Path: "/en/guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: item}},
	}
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	traces := diagnostics.NewStore(8, time.Minute)
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader,
		func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
		PublicCacheOptions{PublicPageOptions: PublicPageOptions{TraceStore: traces}})
	if err != nil {
		t.Fatal(err)
	}
	for _, generation := range []int64{0, 9007199254740993} {
		reader.gate.NavigationGeneration = generation
		reader.gate.ModuleFieldsGeneration = generation
		if generation > 0 {
			reader.page.Navigation = []content.NavigationLink{{Label: "Private-looking menu label", URL: "/linked/example"}}
		}
		for _, decision := range []string{"miss", "hit"} {
			response := publicRequest(handler, http.MethodGet, item.Path, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("expected successful public request, got %d", response.Code)
			}
			trace := traces.Latest(site, 1)[0]
			if trace.Cache != decision || trace.NavigationKey != "primary" {
				t.Fatalf("unexpected cache or navigation decision: %+v", trace)
			}
			if (decision == "miss") != (trace.TemplateLookup != nil) || trace.TemplateSource != "builtin/default.html" {
				t.Fatal("only the rendering request should report a fresh template lookup")
			}
			if trace.TemplateLookup != nil && (trace.TemplateLookup.Candidates[0] != "content-{id}.html" ||
				trace.TemplateLookup.Locale != "en" || !slices.Equal(trace.TemplateLookup.Catalogs, []string{"en"})) {
				t.Fatalf("unexpected article or message catalog lookup: %+v", trace.TemplateLookup)
			}
			raw, err := json.Marshal(trace)
			if err != nil {
				t.Fatal(err)
			}
			body := string(raw)
			if trace.ModuleProjectionGeneration != generation ||
				strings.Contains(body, `"module_projection_generation":`) != (generation > 0) {
				t.Fatalf("unexpected module projection generation in trace: %s", body)
			}
			if !strings.Contains(body, `"navigation_generation":`+strconv.FormatInt(generation, 10)) ||
				strings.Contains(body, "Private-looking menu label") || strings.Contains(body, "/linked/example") ||
				strings.Contains(body, item.ContentID.String()) {
				t.Fatalf("invalid generation or trace disclosed link data: %s", body)
			}
		}
	}
	if reader.loads != 2 || reader.gates != 4 {
		t.Fatalf("warm navigation unexpectedly hydrated: %d loads for %d gates", reader.loads, reader.gates)
	}
}
