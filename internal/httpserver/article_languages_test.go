package httpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type languageChooserFixture struct {
	lookupPublicFunc
	languages storage.ArticleLanguages
}

func (f languageChooserFixture) PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error) {
	return f.languages, nil
}

func (f languageChooserFixture) PublicNavigation(_ context.Context, _, _ uuid.UUID, locale, menu string) ([]content.NavigationLink, error) {
	if locale != "uk" || menu != "primary" {
		return nil, storage.ErrInvalid
	}
	return []content.NavigationLink{{Label: "Сад", URL: "/uk/garden"}}, nil
}

func (f languageChooserFixture) PublicSiteProfile(context.Context, uuid.UUID, uuid.UUID, string) (storage.SiteProfile, error) {
	return storage.SiteProfile{SiteTitle: "Willowbank"}, nil
}

func chooserHandler(t *testing.T, theme *rendering.Renderer, editions []storage.LanguageAlternate) http.Handler {
	t.Helper()
	fixture := languageChooserFixture{
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			t.Fatal("chooser read the ordinary article rather than its public language choices")
			return storage.PublicPage{}, nil
		},
		languages: storage.ArticleLanguages{Current: "uk", Locales: []string{"en", "uk", "de"}, Editions: editions},
	}
	handler, err := NewPublicWithThemes(uuid.New(), uuid.New(), "https://public.example:8443", fixture,
		func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{ContentFallbackLocale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestArticleLanguageChooserUsesInstalledTheme(t *testing.T) {
	const entry = `<html lang="{{.Locale}}"><head>{{.Head}}<link rel="stylesheet" href="{{asset "style"}}"></head>
<body><header>{{.SiteTitle}}</header><nav>{{range .Navigation}}<a href="{{.URL}}">{{.Label}}</a>{{end}}</nav>
<main><h1>{{.Content.Title}}</h1>{{renderBlocks .Content.Blocks}}</main><footer>Theme footer</footer></body></html>`
	theme, err := rendering.LoadLocalizedTheme(map[string]string{"single.html": entry}, nil,
		map[string]string{"style": "/theme/style.css"}, "uk", nil,
		rendering.ThemeOptions{Navigation: rendering.NavigationDeclarations{"single.html": "primary"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := chooserHandler(t, theme, []storage.LanguageAlternate{{Locale: "en", Path: "/garden"}, {Locale: "uk", Path: "/uk/garden"}})
	const target = "/uk/garden?_pressprout_language"
	response := publicRequest(handler, http.MethodGet, target, http.Header{"Accept-Language": {"en"}})
	if response.Code != http.StatusOK || response.Header().Get("Content-Language") != "uk" ||
		response.Header().Get("X-Robots-Tag") != "noindex, follow" || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("GET status %d, headers %v", response.Code, response.Header())
	}
	body := response.Body.String()
	for _, want := range []string{`<html lang="uk">`, `<title>` + publicText("uk", "Choose a language") + `</title>`,
		`<meta name="robots" content="noindex, follow">`, `href="/theme/style.css"`, `<header>Willowbank</header>`,
		`<nav><a href="/uk/garden">Сад</a></nav>`, `<footer>Theme footer</footer>`,
		`href="https://public.example:8443/uk/garden" aria-current="page"><span lang="uk">`, `href="https://public.example:8443/garden"`,
		`href="?_pressprout_language=de"`, publicText("uk", "Opens in") + ` <span lang="en">English</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("selector missing %q in %s", want, body)
		}
	}
	if strings.Contains(body, `rel="canonical"`) || strings.Contains(body, `application/ld+json`) {
		t.Fatal("selector supplied article discovery metadata")
	}
	head := publicRequest(handler, http.MethodHead, target, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Language") != "uk" {
		t.Fatalf("HEAD status %d, body length %d, headers %v", head.Code, head.Body.Len(), head.Header())
	}
	for _, lang := range []string{"en", "de"} {
		res := publicRequest(handler, http.MethodGet, target+"="+lang, nil)
		if got := res.Header().Get("Location"); res.Code != http.StatusFound || got != "https://public.example:8443/garden" {
			t.Errorf("%s redirect status %d, location %q", lang, res.Code, got)
		}
	}
}

func TestArticleLanguageChooserKeepsStandaloneFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries map[string]string
	}{
		{"built-in", nil},
		{"theme without body", map[string]string{"single.html": `<header>Theme shell</header><h1>{{.Content.Title}}</h1>`}},
		{"theme with text-only blocks", map[string]string{"single.html": `<header>Theme shell</header>{{range .Content.Blocks}}<p id="{{.ID}}">{{.Text}}</p>{{end}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theme, err := rendering.LoadEntries(tc.entries, nil)
			if err != nil {
				t.Fatal(err)
			}
			handler := chooserHandler(t, theme, []storage.LanguageAlternate{{Locale: "uk", Path: "/uk/garden"}})
			response := publicRequest(handler, http.MethodGet, "/uk/garden?_pressprout_language", http.Header{"Accept-Language": {"en"}})
			body := response.Body.String()
			if response.Code != http.StatusOK || response.Header().Get("Content-Language") != "en" ||
				!strings.Contains(body, "Translation unavailable") || strings.Contains(body, "Theme shell") ||
				strings.Contains(body, "href=\"?_pressprout_language=de\"") {
				t.Fatalf("standalone status %d, headers %v, body %s", response.Code, response.Header(), body)
			}
		})
	}
}
