package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type passwordArticleFixture struct {
	page  storage.PublicPage
	theme storage.ThemeReference
	asset uuid.UUID
}

func (f *passwordArticleFixture) ReadPasswordArticle(ctx context.Context, authorized storage.ArticlePasswordGate, menu storage.NavigationSelector) (storage.PublicRenderGate, storage.PublicPage, error) {
	gate := storage.PublicRenderGate{Theme: f.theme, Item: f.page.PublishedItem, TypeKey: f.page.TypeKey, LayoutKey: f.page.LayoutKey}
	_, err := menu(ctx, gate)
	return gate, f.page, err
}

func (f *passwordArticleFixture) PasswordArticleRendition(_ context.Context, _ storage.ArticlePasswordGate, placement string, version uuid.UUID) (storage.FeaturedRendition, error) {
	if placement == "featured" && version == f.asset {
		return storage.FeaturedRendition{Size: 8}, nil
	}
	return storage.FeaturedRendition{}, storage.ErrNotFound
}

func TestProtectedArticleRenderAndMedia(t *testing.T) {
	id, cover, inline, gallery := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fixture := &passwordArticleFixture{
		theme: storage.ThemeReference{ID: "test-theme"}, asset: cover,
		page: storage.PublicPage{
			PublishedArticle: storage.PublishedArticle{
				PublishedItem: storage.PublishedItem{ContentID: id, Locale: "uk", Path: "/uk/новини", Title: "Protected & approved"},
				Body:          json.RawMessage(`{"seo":{"description":"editorial-only"}}`),
			},
			FeaturedImageVersionID: &cover,
			InlineImages:           map[uuid.UUID]storage.FeaturedRendition{inline: {Width: 5, Height: 2}},
			Fields: content.ThemeFields{
				"gallery": {Value: []content.BlockImage{{URL: content.GalleryImagePath(id, gallery, content.JPEGRendition)}}},
			},
		},
	}
	theme, err := rendering.LoadEntries(map[string]string{"single.html": `<!doctype html><html lang="{{.Locale}}"><head>{{.Head}}</head><body>
		<p>active theme</p><img src="{{.Content.FeaturedImageURL}}">{{range .Content.Blocks}}{{with .Image}}<img src="{{.URL}}">{{end}}{{end}}
		{{with index .Content.Fields "gallery"}}{{range .Value}}<img src="{{.URL}}">{{end}}{{end}}</body></html>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(_ context.Context, selected *storage.ThemeReference) (*rendering.Renderer, error) {
		if selected == nil || *selected != fixture.theme {
			t.Fatalf("selected theme = %+v", selected)
		}
		return theme, nil
	}
	blocks := func(_ context.Context, locale string, _ json.RawMessage, _ bool) ([]content.Block, bool, error) {
		if locale != "uk" {
			t.Fatalf("block locale = %s", locale)
		}
		return []content.Block{{Type: "image", ImageVersionID: inline}}, false, nil
	}
	handler := NewPasswordArticleRenderer(fixture, resolve, blocks, func(w http.ResponseWriter, _ *http.Request, rendition storage.FeaturedRendition) {
		if rendition.Size != 8 {
			t.Fatalf("served rendition = %+v", rendition)
		}
		w.WriteHeader(http.StatusNoContent)
	}, nil)
	path := "/uk/%D0%BD%D0%BE%D0%B2%D0%B8%D0%BD%D0%B8"
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path+"?utm_source=test", nil)
	req.Header.Set("If-None-Match", "*")
	handler(res, req, storage.ArticlePasswordGate{})
	if res.Code != http.StatusOK || res.Header().Get("Content-Language") != "uk" || res.Header().Get("ETag") != "" || res.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("protected page: %d %v", res.Code, res.Header())
	}
	for _, want := range []string{"active theme", "Protected &amp; approved", "noindex", path + "?pp_asset=featured." + cover.String(),
		path + "?pp_asset=inline." + inline.String(), path + "?pp_asset=gallery." + gallery.String()} {
		if !strings.Contains(res.Body.String(), want) {
			t.Errorf("missing %q in %s", want, res.Body)
		}
	}
	if strings.Contains(res.Body.String(), "editorial-only") {
		t.Fatalf("editorial metadata in protected page: %s", res.Body)
	}
	for _, tc := range []struct {
		query string
		code  int
	}{
		{"featured." + cover.String(), http.StatusNoContent},
		{"inline." + cover.String(), http.StatusNotFound},
		{"featured." + cover.String() + "&pp_asset=", http.StatusNotFound},
		{"featured." + cover.String() + "&another=value", http.StatusNotFound},
		{"featured." + strings.ToUpper(cover.String()), http.StatusNotFound},
	} {
		res := httptest.NewRecorder()
		handler(res, httptest.NewRequest(http.MethodGet, path+"?pp_asset="+tc.query, nil), storage.ArticlePasswordGate{})
		if res.Code != tc.code || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("asset %q: %d %v", tc.query, res.Code, res.Header())
		}
	}
}
