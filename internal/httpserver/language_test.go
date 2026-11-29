package httpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"pressprout/internal/storage"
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
