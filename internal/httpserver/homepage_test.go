package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"pressprout/internal/diagnostics"
	"pressprout/internal/rendering"
	"pressprout/internal/storage"
)

type homepageFixture struct {
	lookupPublicFunc
	fallback string
	paths    map[string]string
	err      error
	reads    int
}

func TestHomepageTraceReportsSuccessfulNavigation(t *testing.T) {
	site := uuid.New()
	reader := &homepageFixture{fallback: "en", paths: map[string]string{"en": "/en/library"},
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			return storage.PublicPage{}, storage.ErrNotFound
		}}
	traces := diagnostics.NewStore(1, time.Minute)
	handler, err := NewPublicWithThemes(site, uuid.New(), "https://public.example:8443", reader,
		func(context.Context) (*rendering.Renderer, error) { return nil, nil }, PublicPageOptions{TraceStore: traces})
	if err != nil {
		t.Fatal(err)
	}
	res := publicRequest(handler, "GET", "/?utm_source=newsletter", nil)
	latest := traces.Latest(site, 1)
	if res.Code != 302 || len(latest) != 1 || latest[0].Outcome != "homepage_redirect" ||
		latest[0].Cache != "live_homepage" || strings.Contains(latest[0].RouteFingerprint, "newsletter") {
		t.Fatal("sampled homepage navigation was recorded as an article failure or exposed its campaign")
	}
}

func (f *homepageFixture) PublicHomepages(context.Context, uuid.UUID, uuid.UUID) (string, map[string]string, error) {
	f.reads++
	return f.fallback, f.paths, f.err
}

func TestPublicHomepage(t *testing.T) {
	f := &homepageFixture{fallback: "en", paths: map[string]string{"en": "", "uk": "/uk/огляд"},
		lookupPublicFunc: func(_ context.Context, _, _ uuid.UUID, path string) (storage.PublicPage, error) {
			if path == "/uk/%D0%BE%D0%B3%D0%BB%D1%8F%D0%B4" {
				return storage.PublicPage{
					PublishedArticle: storage.PublishedArticle{
						PublishedItem: storage.PublishedItem{Locale: "uk", Title: "Огляд", Path: "/uk/огляд", Revision: 1},
						Body:          []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"description":"Опис сторінки"}}`),
					},
					TypeKey: "page", SiteProfile: storage.SiteProfile{SiteTitle: "Видання", Tagline: "Новини видання"},
				}, nil
			}
			return storage.PublicPage{}, storage.ErrNotFound
		}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	const origin = "https://public.example:8443"
	ukrainian := origin + "/uk/%D0%BE%D0%B3%D0%BB%D1%8F%D0%B4"
	for _, tc := range []struct{ method, path, language, want, vary string }{
		{"GET", "/", "fr", origin + "/_pressprout/en/archive", "Accept-Language"},
		{"HEAD", "/", "en;q=0.3, uk-UA", ukrainian, "Accept-Language"},
		{"GET", "/uk/", "en", ukrainian, ""},
		{"GET", "/en", "uk", origin + "/_pressprout/en/archive", ""},
		{"GET", "/?utm_source=site+news&gclid=abc", "en", origin + "/_pressprout/en/archive?gclid=abc&utm_source=site+news", "Accept-Language"},
		{"HEAD", "/uk/?utm_medium=email", "", ukrainian + "?utm_medium=email", ""},
	} {
		res := publicRequest(handler, tc.method, tc.path, http.Header{"Accept-Language": {tc.language}})
		if res.Code != 302 || res.Header().Get("Location") != tc.want || res.Header().Get("Vary") != tc.vary ||
			res.Header().Get("Cache-Control") != "private, no-store" || res.Body.Len() != 0 {
			t.Fatalf("%s %s (%s) returned %d, %v", tc.method, tc.path, tc.language, res.Code, res.Header())
		}
	}
	static := publicRequest(handler, http.MethodGet, ukrainian, nil)
	body := static.Body.String()
	if static.Code != http.StatusOK || !strings.Contains(body, "<title>Огляд</title>") ||
		!strings.Contains(body, `<meta name="description" content="Опис сторінки">`) ||
		!strings.Contains(body, `<meta property="og:site_name" content="Видання">`) || !strings.Contains(body, `"@type":"WebSite"`) {
		t.Fatalf("static homepage lost its metadata or site identity: %d %s", static.Code, body)
	}
	f.paths["uk"] = ""
	result := publicRequest(handler, "GET", "/", http.Header{"Accept-Language": {"uk"}, "If-None-Match": {"*"}})
	if result.Code != 302 || result.Header().Get("Location") != origin+"/_pressprout/uk/archive" {
		t.Fatal("stale homepage target survived a new public lookup")
	}
	for _, path := range []string{"/fr", "/en/missing", "/?feed=rss2", "/?p=123", "/?utm_source=email&p=123"} {
		if got := publicRequest(handler, "GET", path, nil); got.Code != 404 || got.Header().Get("Location") != "" {
			t.Fatalf("turned %s into a homepage redirect", path)
		}
	}
	reads := f.reads
	for _, req := range []struct{ method, url string }{{"POST", "/"}, {"GET", "https://unknown.example/"}} {
		publicRequest(handler, req.method, req.url, nil)
	}
	if f.reads != reads {
		t.Fatal("looked up homepage settings for a disallowed method or authority")
	}
	f.err = errors.New("database unavailable")
	if res := publicRequest(handler, "GET", "/", nil); res.Code != 503 || res.Header().Get("Location") != "" {
		t.Fatal("a database failure selected a homepage")
	}
	f.err, f.paths["uk"] = nil, "//other.example"
	if res := publicRequest(handler, "GET", "/uk", nil); res.Code != 503 || res.Header().Get("Location") != "" {
		t.Fatal("corrupt homepage path escaped the public origin")
	}
}
