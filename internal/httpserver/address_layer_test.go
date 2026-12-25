package httpserver

import (
	"context"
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

type addressLayerStub struct {
	layout  storage.LanguageLayout
	bases   storage.PermalinkBases
	pages   map[string]storage.PublicPage
	archive *storage.TypeArchive
	items   []storage.PublishedItem
	homes   map[string]string
}

func (s *addressLayerStub) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return s.layout, nil
}
func (s *addressLayerStub) ReadPermalinkBases(context.Context, uuid.UUID) (storage.PermalinkBases, error) {
	return s.bases, nil
}
func (s *addressLayerStub) LookupPublicPage(_ context.Context, _, _ uuid.UUID, escapedPath string) (storage.PublicPage, error) {
	decoded, err := url.PathUnescape(escapedPath)
	if err != nil {
		return storage.PublicPage{}, storage.ErrInvalid
	}
	if decoded != "/" {
		decoded = strings.TrimSuffix(decoded, "/")
	}
	if p, ok := s.pages[decoded]; ok {
		return p, nil
	}
	return storage.PublicPage{}, storage.ErrNotFound
}
func (s *addressLayerStub) ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return s.items, nil
}
func (s *addressLayerStub) ListPublishedType(context.Context, storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error) {
	return "Blog", s.items, nil
}
func (s *addressLayerStub) TypeArchive(context.Context, uuid.UUID, uuid.UUID) (storage.TypeArchive, error) {
	if s.archive == nil {
		return storage.TypeArchive{}, storage.ErrNotFound
	}
	return *s.archive, nil
}
func (s *addressLayerStub) TypeArchiveByKey(context.Context, uuid.UUID, string, string) (storage.TypeArchive, error) {
	if s.archive == nil {
		return storage.TypeArchive{}, storage.ErrNotFound
	}
	return *s.archive, nil
}
func (s *addressLayerStub) TypeArchiveBySlug(_ context.Context, _ uuid.UUID, slug string) (storage.TypeArchive, error) {
	if s.archive != nil && s.archive.Slug == slug {
		return *s.archive, nil
	}
	return storage.TypeArchive{}, storage.ErrNotFound
}
func (s *addressLayerStub) PublicHomepages(context.Context, uuid.UUID, uuid.UUID) (string, map[string]string, error) {
	return s.layout.Default, s.homes, nil
}

// TestUnifiedAddressLayerHTTP verifies W1 (non-Latin type archive slug does not
// redirect-loop), W4 (non-Latin breadcrumbs survive), trailing-slash ON and OFF
// with 308 redirects, and language address codes + former-code 308 redirects.
func TestUnifiedAddressLayerHTTP(t *testing.T) {
	const origin = "https://public.example:8443"
	theme, err := rendering.LoadEntries(map[string]string{
		"single.html":  `{{.Head}}<body>{{range .Breadcrumbs}}<a href="{{.URL}}">{{.Name}}</a>{{end}}{{if .PageTree}}{{range .PageTree.Ancestors}}<a href="{{.URL}}">{{.Title}}</a>{{end}}{{end}}</body>`,
		"archive.html": `{{.Head}}<body>{{range .Archive.Items}}<a href="{{.URL}}">{{.Title}}</a>{{end}}</body>`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	site, host := uuid.New(), uuid.New()

	// 1. Trailing slash ON (default) + language address code zh for zh-Hant-TW + former code zh-tw
	// + non-Latin Ukrainian archive slug (W1) + non-Latin breadcrumb (W4).
	on := true
	stub := &addressLayerStub{
		layout: storage.LanguageLayout{
			Default:     "en",
			Locales:     []string{"en", "zh-Hant-TW", "uk"},
			Codes:       map[string]string{"zh-Hant-TW": "zh"},
			FormerCodes: map[string][]string{"zh-Hant-TW": {"zh-tw"}},
		},
		bases: storage.PermalinkBases{TrailingSlash: &on},
		homes: map[string]string{"en": "", "zh-Hant-TW": "", "uk": ""},
		archive: &storage.TypeArchive{
			TypeID: uuid.New(), Namespace: "core", Key: "post", Enabled: true, Slug: "блог",
		},
		pages: map[string]storage.PublicPage{
			"/about": {
				PublishedItem: storage.PublishedItem{
					ContentID: uuid.New(), Locale: "en", Path: "/about", Title: "About",
					PublishedAt: now, UpdatedAt: now,
				},
				Alternates: []storage.LanguageAlternate{
					{Locale: "en", Path: "/about"},
					{Locale: "zh-Hant-TW", Path: "/zh-Hant-TW/about"},
				},
				PageTree: &content.PageTreeView{
					Ancestors: []content.PageTreeLink{{Title: "Батьківська", URL: "/uk/батьківська/"}},
				},
			},
			"/zh-Hant-TW/about": {
				PublishedItem: storage.PublishedItem{
					ContentID: uuid.New(), Locale: "zh-Hant-TW", Path: "/zh-Hant-TW/about", Title: "關於",
					PublishedAt: now, UpdatedAt: now,
				},
				Alternates: []storage.LanguageAlternate{
					{Locale: "en", Path: "/about"},
					{Locale: "zh-Hant-TW", Path: "/zh-Hant-TW/about"},
				},
				PageTree: &content.PageTreeView{},
			},
		},
		items: []storage.PublishedItem{
			{ContentID: uuid.New(), Locale: "zh-Hant-TW", Path: "/zh-Hant-TW/about", Title: "關於", PublishedAt: now, UpdatedAt: now},
		},
	}

	h, err := NewPublic(site, host, origin, stub, theme)
	if err != nil {
		t.Fatal(err)
	}

	// Canonical trailing-slash page serves 200 with canonical, hreflang using "zh" + "/", and non-Latin breadcrumb (W4).
	res := publicRequest(h, http.MethodGet, "/about/", nil)
	if res.Code != 200 {
		t.Fatalf("GET /about/ = %d", res.Code)
	}
	body := res.Body.String()
	for _, want := range []string{
		`rel="canonical" href="https://public.example:8443/about/"`,
		`hreflang="zh-Hant-TW" href="https://public.example:8443/zh/about/"`,
		`hreflang="x-default" href="https://public.example:8443/about/"`,
		`https://public.example:8443/uk/%D0%B1%D0%B0%D1%82%D1%8C%D0%BA%D1%96%D0%B2%D1%81%D1%8C%D0%BA%D0%B0/`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in /about/ HTML:\n%s", want, body)
		}
	}

	// Non-slash /about 308-redirects to /about/.
	if got := publicRequest(h, http.MethodGet, "/about", nil); got.Code != 308 || got.Header().Get("Location") != origin+"/about/" {
		t.Fatalf("GET /about = %d %q", got.Code, got.Header().Get("Location"))
	}

	// Language address code /zh/about/ serves 200 with real BCP 47 Content-Language: zh-Hant-TW.
	resZH := publicRequest(h, http.MethodGet, "/zh/about/", nil)
	if resZH.Code != 200 || resZH.Header().Get("Content-Language") != "zh-Hant-TW" {
		t.Fatalf("GET /zh/about/ = %d lang=%q", resZH.Code, resZH.Header().Get("Content-Language"))
	}
	if !strings.Contains(resZH.Body.String(), `rel="canonical" href="https://public.example:8443/zh/about/"`) {
		t.Fatalf("zh canonical wrong: %s", resZH.Body.String())
	}

	// Full tag /zh-Hant-TW/about, /zh-Hant-TW/about/, former code /zh-tw/about/, and missing slash /zh/about ALL 308-redirect in ONE hop to /zh/about/.
	for _, alias := range []string{"/zh/about", "/zh-Hant-TW/about", "/zh-Hant-TW/about/", "/zh-tw/about", "/zh-tw/about/"} {
		got := publicRequest(h, http.MethodGet, alias, nil)
		if got.Code != 308 || got.Header().Get("Location") != origin+"/zh/about/" {
			t.Errorf("GET %s = %d %q, want 308 %q", alias, got.Code, got.Header().Get("Location"), origin+"/zh/about/")
		}
	}

	// Language homepage via code /zh/ serves 200; /zh and /zh-Hant-TW/ redirect 308 -> /zh/.
	if got := publicRequest(h, http.MethodGet, "/zh/", nil); got.Code != 200 {
		t.Fatalf("GET /zh/ = %d", got.Code)
	}
	for _, alias := range []string{"/zh", "/zh-Hant-TW", "/zh-Hant-TW/", "/zh-tw/"} {
		got := publicRequest(h, http.MethodGet, alias, nil)
		if got.Code != 308 || got.Header().Get("Location") != origin+"/zh/" {
			t.Errorf("GET %s = %d %q, want 308 %q", alias, got.Code, got.Header().Get("Location"), origin+"/zh/")
		}
	}

	// W1: Non-Latin archive slug /uk/%D0%B1%D0%BB%D0%BE%D0%B3/ serves 200 (no self-redirect loop!).
	ukArchiveEsc := "/uk/" + url.PathEscape("блог") + "/"
	if got := publicRequest(h, http.MethodGet, ukArchiveEsc, nil); got.Code != 200 {
		t.Fatalf("W1 non-Latin archive GET %s = %d loc=%q", ukArchiveEsc, got.Code, got.Header().Get("Location"))
	}
	// Missing slash on non-Latin archive redirects 308 -> with slash.
	ukArchiveNoSlash := "/uk/" + url.PathEscape("блог")
	if got := publicRequest(h, http.MethodGet, ukArchiveNoSlash, nil); got.Code != 308 || got.Header().Get("Location") != origin+ukArchiveEsc {
		t.Fatalf("W1 non-Latin archive without slash = %d loc=%q", got.Code, got.Header().Get("Location"))
	}

	// 2. Switch TrailingSlash OFF: /about serves 200, /about/ 308 -> /about, /zh/about serves 200, non-Latin archive without slash serves 200.
	off := false
	stub.bases.TrailingSlash = &off
	if got := publicRequest(h, http.MethodGet, "/about", nil); got.Code != 200 {
		t.Fatalf("trailing_slash=false GET /about = %d", got.Code)
	}
	if got := publicRequest(h, http.MethodGet, "/about/", nil); got.Code != 308 || got.Header().Get("Location") != origin+"/about" {
		t.Fatalf("trailing_slash=false GET /about/ = %d %q", got.Code, got.Header().Get("Location"))
	}
	if got := publicRequest(h, http.MethodGet, "/zh/about", nil); got.Code != 200 {
		t.Fatalf("trailing_slash=false GET /zh/about = %d", got.Code)
	}
	if got := publicRequest(h, http.MethodGet, ukArchiveNoSlash, nil); got.Code != 200 {
		t.Fatalf("trailing_slash=false W1 non-Latin archive = %d loc=%q", got.Code, got.Header().Get("Location"))
	}
}
