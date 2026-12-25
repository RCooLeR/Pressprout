package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/diagnostics"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestPublicThemedNotFound(t *testing.T) {
	const origin = "https://public.example:8443"
	theme, err := rendering.LoadEntries(map[string]string{"404.html": `<main>{{.Locale}}|{{.NotFound.Title}}</main>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	site, host := uuid.New(), uuid.New()
	recorder := NewNotFoundRecorder(nil)
	resolutions := 0
	var themeErr error
	current := func(ctx context.Context) (*rendering.Renderer, error) {
		resolutions++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("theme lookup lacks a deadline")
		}
		return theme, themeErr
	}
	lookup := lookupPublicFunc(func(_ context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
		switch path {
		case "/uk/a%2Fb":
			return storage.PublicPage{}, storage.ErrInvalid
		case "/uk/unavailable":
			return storage.PublicPage{}, errors.New("private storage trace")
		default:
			return storage.PublicPage{}, storage.ErrNotFound
		}
	})
	fixture := typedArchiveFixture{
		collectionFixture: collectionFixture{lookupPublicFunc: lookup},
		listType: func(storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error) {
			return "", nil, storage.ErrNotFound
		},
	}
	public, err := NewPublicWithThemes(site, host, origin, fixture, current, PublicPageOptions{NotFoundRecorder: recorder})
	if err != nil {
		t.Fatal(err)
	}
	cacheReader := &cachedReaderFixture{lookupErr: storage.ErrNotFound}
	cached, err := newCachedPublic(site, host, origin, cacheReader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		t.Fatal("missing route resolved a pinned article theme")
		return nil, nil
	}, PublicCacheOptions{CurrentTheme: current, PublicPageOptions: PublicPageOptions{NotFoundRecorder: recorder}})
	if err != nil {
		t.Fatal(err)
	}
	terms, err := newTaxonomyWithThemes(site, host, origin, taxonomyFixture(func(_ context.Context, _ storage.ArchiveQuery, _, slug string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
		if slug == "%2F" {
			return storage.TaxonomyTerm{}, nil, storage.ErrInvalid
		}
		return storage.TaxonomyTerm{}, nil, storage.ErrNotFound
	}), current, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, fixture := range []struct {
		name, path string
		handler    http.Handler
	}{
		{"article", "/uk/secret-article", public},
		{"cached article", "/uk/secret-article", cached},
		{"uncached article", "/uk/secret-article?query=secret-input", cached},
		{"type", "/_pressprout/uk/archive/test/secret-type", public},
		{"term", TaxonomyPrefix + "uk/category/secret-term", terms},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			start := resolutions
			condition := http.Header{"If-None-Match": {"*"}}
			get := publicRequest(fixture.handler, http.MethodGet, fixture.path, condition)
			expected := "<main>uk|Сторінку не знайдено</main>"
			for _, res := range []*httptest.ResponseRecorder{get, publicRequest(fixture.handler, http.MethodHead, fixture.path, condition)} {
				if res.Code != 404 || res.Header().Get("ETag") != "" || res.Header().Get("Cache-Control") != "private, no-store" ||
					res.Header().Get("Content-Type") != "text/html; charset=utf-8" || res.Header().Get("Content-Language") != "uk" ||
					res.Header().Get("X-Robots-Tag") != "noindex" || res.Header().Get("Content-Length") != strconv.Itoa(len(expected)) {
					t.Fatalf("wrong themed 404: %d %v", res.Code, res.Header())
				}
				if res != get && res.Body.Len() != 0 {
					t.Fatal("HEAD included a body")
				}
			}
			if body := get.Body.String(); body != expected || resolutions != start+2 {
				t.Fatalf("wrong or unscoped 404 representation: %q", body)
			}
		})
	}

	before := resolutions
	for _, fixture := range []struct {
		path, method string
		status       int
		handler      http.Handler
	}{
		{"/preview/secret", "GET", 404, public}, {"/login", "GET", 404, public},
		{"/llms.txt", "GET", 404, public}, {"/LLMS.TXT", "GET", 404, cached},
		{"/theme-assets/secret", "GET", 404, cached}, {"/download/secret", "GET", 404, cached},
		{"/_pressprout/uk/unknown", "GET", 404, public}, {"/uk/a%2Fb", "GET", 400, public},
		{"/uk/unavailable", "GET", 503, public}, {"/uk/a", "POST", 405, public},
		{"/_pressprout/uk/archive/invalid", "GET", 404, public}, {TaxonomyPrefix + "uk/category/%2F", "GET", 404, terms},
	} {
		if got := publicRequest(fixture.handler, fixture.method, fixture.path, nil); got.Code != fixture.status ||
			strings.Contains(got.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("endpoint boundary %q returned %d %v", fixture.path, got.Code, got.Header())
		}
	}
	wrongHost := httptest.NewRecorder()
	public.ServeHTTP(wrongHost, httptest.NewRequest(http.MethodGet, "https://wrong.example/uk/a", nil))
	if wrongHost.Code != 404 || resolutions != before {
		t.Fatal("reserved, invalid or wrong-origin request resolved the 404 theme")
	}
	themeErr = errors.New("secret theme loader error")
	fallback := publicRequest(public, http.MethodGet, "/uk/a", nil)
	if fallback.Code != 404 || fallback.Body.String() != "Not Found\n" || fallback.Header().Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("unavailable theme should fall back to plain 404: %d %q", fallback.Code, fallback.Body.String())
	}
	themeErr = nil
	theme, err = rendering.LoadEntries(map[string]string{"404.html": `{{if eq .Locale "pl"}}partial text {{index "a" 3}}{{else}}{{.Locale}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	broken := publicRequest(public, http.MethodGet, "/pl/a", nil)
	if broken.Code != 404 || broken.Body.String() != "Not Found\n" || strings.Contains(broken.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("template failure exposed partial output: %d %q", broken.Code, broken.Body.String())
	}

	for _, header := range []http.Header{{"Authorization": {"Bearer secret"}}, {"Cookie": {"session=secret"}}} {
		if result := publicRequest(cached, http.MethodGet, "/uk/private-probe", header); result.Code != 404 {
			t.Fatalf("credential-bearing request returned %d", result.Code)
		}
	}
	debug := httptest.NewRequest(http.MethodGet, origin+"/uk/debug-probe", nil)
	cached.ServeHTTP(httptest.NewRecorder(), debug.WithContext(diagnostics.Debug(debug.Context())))
	if result := publicRequest(public, http.MethodGet, "/uk/%73ecret-article/", nil); result.Code != 404 {
		t.Fatalf("escaped article miss returned %d", result.Code)
	}
	pending := recorder.takePending(true)
	counts := make(map[string]int64)
	for key, hit := range pending {
		if key.site != site || key.host != host || hit.LastSeen.After(time.Now()) || hit.LastSeen.IsZero() {
			t.Fatalf("invalid hit scope or timestamp: %+v, %+v", key, hit)
		}
		counts[hit.Path] += hit.Hits
	}
	if len(counts) != 3 || counts["/uk/secret-article"] != 7 || counts["/uk/a"] != 1 || counts["/pl/a"] != 1 {
		t.Fatalf("unexpected captured misses: %v", counts)
	}
}
