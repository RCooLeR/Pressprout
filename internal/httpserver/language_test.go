package httpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// The shared fixtures describe a host with English at / and Ukrainian and Polish below their codes.
var testLanguages = storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk", "pl"}}

func (lookupPublicFunc) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return testLanguages, nil
}

func (*cachedReaderFixture) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	return testLanguages, nil
}

type latestHomeFixture struct {
	homepageFixture
	list func(storage.ArchiveQuery) ([]storage.PublishedItem, error)
}

type articleLanguageFixture struct {
	lookupPublicFunc
	bounded storage.ArticleLanguages
}

func (f articleLanguageFixture) PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error) {
	return f.bounded, nil
}

func TestArticleLanguageThemeChoices(t *testing.T) {
	const origin = "https://public.example:8443"
	editions := []storage.LanguageAlternate{{Locale: "en", Path: "/note"}, {Locale: "uk", Path: "/uk/dopys"}}
	page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{PublishedItem: storage.PublishedItem{
		Title: "A note", Locale: "en", Path: "/note", Revision: 1}, Body: []byte("[]")}, TypeKey: "article", Alternates: editions}
	reader := articleLanguageFixture{lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) { return page, nil },
		bounded: storage.ArticleLanguages{Current: "en", Locales: testLanguages.Locales, Editions: editions}}
	builtin, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	custom, err := rendering.LoadEntries(map[string]string{"single.html": `<nav aria-label="{{.Content.TranslationsLabel}}">{{range .Content.Translations}}<span data-locale="{{.Locale}}" data-current="{{.Current}}" data-target="{{.TargetLocale}}" data-url="{{.URL}}">{{.Label}} {{.Note}}</span>{{end}}</nav>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	render := func(theme *rendering.Renderer, fallback string) string {
		t.Helper()
		h, err := NewPublicWithThemes(uuid.New(), uuid.New(), origin, reader,
			func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{ContentFallbackLocale: fallback})
		if err != nil {
			t.Fatal(err)
		}
		w := publicRequest(h, http.MethodGet, page.Path, http.Header{"Accept-Language": {"fr"}})
		if w.Code != http.StatusOK {
			t.Fatalf("render status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	html := render(builtin, "")
	if !strings.Contains(html, `<summary>Choose a language</summary>`) || !strings.Contains(html, `href="`+origin+`/uk/dopys" hreflang="uk"`) || strings.Contains(html, articleLanguageParam) {
		t.Fatalf("built-in theme did not offer published editions in place: %s", html)
	}
	for _, alternates := range [][]storage.LanguageAlternate{editions, nil} {
		page.Alternates = alternates // Large groups omit the SEO list.
		html = render(custom, "en")
		for _, want := range []string{`<nav aria-label="Choose a language">`, `data-locale="en" data-current="true"`,
			`data-target="uk" data-url="` + origin + `/uk/dopys"`, `data-locale="pl" data-current="false" data-target="en" data-url="` + origin + `/note?_pressprout_language=pl"`, "Opens in English"} {
			if !strings.Contains(html, want) {
				t.Fatalf("custom theme missing %q: %s", want, html)
			}
		}
		if strings.Contains(html, "<details") {
			t.Fatal("CMS inserted a built-in control into the custom theme")
		}
	}
	page.Alternates = editions
	if html := render(custom, "pl"); !strings.Contains(html, `data-locale="pl" data-current="false" data-target="" data-url=""`) || !strings.Contains(html, "Translation unavailable") {
		t.Fatalf("missing edition has an unexpected target: %s", html)
	}
	page.NoIndex = true
	if html := render(builtin, "en"); strings.Contains(html, "<details") {
		t.Fatal("noindex article exposed language choices")
	}
	page.NoIndex, page.Alternates = false, editions[:1]
	if html := render(builtin, ""); strings.Contains(html, "<details") {
		t.Fatal("single edition displayed a switcher")
	}
}

func (f *latestHomeFixture) ListPublished(_ context.Context, q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return f.list(q)
}

func TestLanguageHomesListLatestArticlesInPlace(t *testing.T) {
	const origin = "https://public.example:8443"
	var queried []string
	f := &latestHomeFixture{homepageFixture: homepageFixture{fallback: "en", paths: map[string]string{"en": "", "uk": ""},
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			return storage.PublicPage{}, storage.ErrNotFound
		}},
		list: func(q storage.ArchiveQuery) ([]storage.PublishedItem, error) {
			queried = append(queried, q.Locale)
			return nil, nil
		}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), f)
	for _, tc := range []struct{ path, locale, canonical string }{
		{"/", "en", origin + "/"},
		{"/uk", "uk", origin + "/uk"},
	} {
		res := publicRequest(handler, http.MethodGet, tc.path, http.Header{"Accept-Language": {"uk"}})
		if res.Code != http.StatusOK || res.Header().Get("Content-Language") != tc.locale || res.Header().Get("Vary") != "" ||
			!strings.Contains(res.Body.String(), `<link rel="canonical" href="`+tc.canonical+`">`) {
			t.Fatalf("GET %s did not list %s articles at its home: %d %v %s", tc.path, tc.locale, res.Code, res.Header(), res.Body.String())
		}
	}
	if strings.Join(queried, ",") != "en,uk" {
		t.Fatalf("listed the wrong languages: %v", queried)
	}
	// The default language has no prefix of its own.
	if res := publicRequest(handler, http.MethodGet, "/en", nil); res.Code != http.StatusNotFound {
		t.Fatalf("GET /en served %d", res.Code)
	}
}

func TestLanguageLayoutPlacesPaths(t *testing.T) {
	layout := storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk", "pt-BR"}}
	for _, tc := range []struct {
		path, locale string
		fits         bool
	}{
		{"/", "en", true}, {"/about", "en", true}, {"/en/about", "en", true}, {"/uk/about", "en", false}, {"/pt-BR", "en", false},
		{"/uk", "uk", true}, {"/uk/about", "uk", true}, {"/about", "uk", false}, {"/ukraine", "uk", false},
		{"/pt-BR/sobre", "pt-BR", true}, {"/de/x", "de", true}, {"/x", "de", false},
	} {
		if got := layout.Fits(tc.path, tc.locale); got != tc.fits {
			t.Errorf("Fits(%q, %q) = %v", tc.path, tc.locale, got)
		}
	}
	for path, want := range map[string]string{"/": "en", "/about": "en", "/uk": "uk", "/uk/a": "uk", "/ukraine": "en", "/pt-BR/x": "pt-BR"} {
		if got, _ := layout.LocaleOf(path); got != want {
			t.Errorf("LocaleOf(%q) = %q, want %q", path, got, want)
		}
	}
	if layout.Home("en") != "/" || layout.Home("uk") != "/uk" || layout.Path("en", "/a") != "/a" || layout.Path("uk", "/a") != "/uk/a" {
		t.Error("homes and paths do not follow the layout")
	}
}
