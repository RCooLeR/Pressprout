package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestInjectAdminBarHTML(t *testing.T) {
	snippet := renderAdminBarSnippet(adminBarPayload{
		Username:     "admin",
		Role:         "admin",
		Environment:  "staging",
		AdminOrigin:  "https://pressprout.org",
		ShowBar:      true,
		DebugEnabled: true,
		Page:         adminBarPagePayload{Path: "/hello", Status: 200, Title: "Hello </script> World"},
	})
	if strings.Contains(string(snippet), "</script> World") {
		t.Fatal("renderAdminBarSnippet did not escape closing script sequence")
	}

	doc := []byte("<!doctype html><html><body><main>Hi</main></body></html>")
	injected := string(injectAdminBarHTML(doc, snippet))
	if !strings.Contains(injected, "<pressprout-admin-bar></pressprout-admin-bar>") {
		t.Fatalf("missing custom element in injected HTML: %s", injected)
	}
	if strings.Index(injected, "<pressprout-admin-bar>") > strings.Index(injected, "</body>") {
		t.Fatalf("expected injection before </body>: %s", injected)
	}

	withMarker := []byte("<html><body><!-- pressprout-admin-bar --><main>Hi</main></body></html>")
	replaced := string(injectAdminBarHTML(withMarker, snippet))
	if strings.Contains(replaced, AdminBarSlotMarker) || strings.Index(replaced, "<pressprout-admin-bar>") > strings.Index(replaced, "<main>") {
		t.Fatalf("expected marker replacement before <main>: %s", replaced)
	}
}

func TestAdminBarAssetResponsiveAndErrorDistinction(t *testing.T) {
	js := string(adminBarJS)
	for _, want := range []string{"@media (max-width: 720px)", ".hide-sm", "pill-log-err", "reqErrs"} {
		if !strings.Contains(js, want) {
			t.Fatalf("admin bar script missing %q", want)
		}
	}
}

type countingLanguageFixture struct {
	page        storage.PublicPage
	layout      storage.LanguageLayout
	layoutCalls int
}

func (f *countingLanguageFixture) LookupPublicPage(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
	return f.page, nil
}
func (f *countingLanguageFixture) LanguageLayout(context.Context, uuid.UUID, uuid.UUID) (storage.LanguageLayout, error) {
	f.layoutCalls++
	return f.layout, nil
}
func (f *countingLanguageFixture) PublicArticleLanguages(context.Context, uuid.UUID, uuid.UUID, string) (storage.ArticleLanguages, error) {
	return storage.ArticleLanguages{Current: "en", Locales: f.layout.Locales}, nil
}
func (f *countingLanguageFixture) ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return nil, nil
}
func (f *countingLanguageFixture) ListPublishedType(context.Context, storage.ArchiveQuery, string, string) (string, []storage.PublishedItem, error) {
	return "Guides", nil, nil
}
func (f *countingLanguageFixture) TypeArchive(context.Context, uuid.UUID, uuid.UUID) (storage.TypeArchive, error) {
	return storage.TypeArchive{Enabled: true, Slug: "guides"}, nil
}
func (f *countingLanguageFixture) TypeArchiveByKey(context.Context, uuid.UUID, string, string) (storage.TypeArchive, error) {
	return storage.TypeArchive{}, storage.ErrNotFound
}
func (f *countingLanguageFixture) TypeArchiveBySlug(context.Context, uuid.UUID, string) (storage.TypeArchive, error) {
	return storage.TypeArchive{}, storage.ErrNotFound
}

func TestPublicArticleQueriesLanguageLayoutOnce(t *testing.T) {
	typeID := uuid.New()
	fixture := &countingLanguageFixture{
		layout: storage.LanguageLayout{Default: "en", Locales: []string{"en", "uk"}},
		page: storage.PublicPage{
			PublishedArticle: storage.PublishedArticle{
				PublishedItem: storage.PublishedItem{
					ContentID: uuid.New(), TypeID: typeID, Title: "Guide", Locale: "en", Path: "/guide", Revision: 1,
				},
				Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[]}`),
			},
			TypeNamespace: "core",
			TypeKey:       "guide",
			TypeLabel:     "Guides",
		},
	}
	builtin, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublicWithThemes(uuid.New(), uuid.New(), "https://public.example", fixture,
		func(context.Context) (*rendering.Renderer, error) { return builtin, nil },
		PublicPageOptions{LiveOptions: &LiveOptions{}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://public.example/guide", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", rec.Code, rec.Body.String())
	}
	if fixture.layoutCalls != 1 {
		t.Fatalf("expected 1 LanguageLayout query per public article render, got %d", fixture.layoutCalls)
	}
}

func TestAdminBarAssetNoCacheHeaders(t *testing.T) {
	origin, err := ParseOrigin("https://admin.example")
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected fallback call for %s", r.URL.Path)
	})
	// AdminBarMiddleware checks non-nil Store/Identity/AdminOrigin before wrapping.
	// Use zero-value pointers only for the static asset fast path which returns before touching them.
	h := AdminBarMiddleware(AdminBarConfig{
		Store:       &storage.Store{},
		Identity:    &access.Service{},
		AdminOrigin: origin,
	}, next)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://admin.example"+AdminBarAssetPath, nil))
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("unexpected status %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" ||
		rec.Header().Get("CDN-Cache-Control") != "no-store" ||
		rec.Header().Get("Pragma") != "no-cache" ||
		rec.Header().Get("Expires") != "0" {
		t.Fatalf("unexpected admin bar asset cache headers: %v", rec.Header())
	}
}
