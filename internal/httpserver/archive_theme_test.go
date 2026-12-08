package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type cachedCollectionFixture struct {
	cachedReaderFixture
	rows []storage.PublishedItem
}

func (f *cachedCollectionFixture) ListPublished(context.Context, storage.ArchiveQuery) ([]storage.PublishedItem, error) {
	return f.rows, nil
}

func TestArchiveHTTPThemeSwitchAndValidators(t *testing.T) {
	const origin = "https://public.example:8443"
	reader := &cachedCollectionFixture{rows: []storage.PublishedItem{{ContentID: uuid.New(), Path: "/en/a", Title: "Current <article>"}}}
	site, host := uuid.New(), uuid.New()
	var active *rendering.Renderer
	var unavailable bool
	resolutions := 0
	current := func(ctx context.Context) (*rendering.Renderer, error) {
		resolutions++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("theme resolver has no request deadline")
		}
		if unavailable {
			return nil, errors.New("private theme repository path")
		}
		return active, nil
	}
	collection, err := newCachedPublic(site, host, origin, reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		t.Fatal("archive hydrated an article")
		return nil, nil
	}, PublicCacheOptions{CurrentTheme: current})
	if err != nil {
		t.Fatal(err)
	}
	taxonomy, err := newTaxonomyWithThemes(site, host, origin, taxonomyFixture(func(context.Context, storage.ArchiveQuery, string, string) (storage.TaxonomyTerm, []storage.PublishedItem, error) {
		return storage.TaxonomyTerm{Locale: "en", Kind: "category", Slug: "coffee", Label: "Coffee"}, reader.rows, nil
	}), current, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, fixture := range []struct {
		name, route, entry, data string
		handler                  http.Handler
	}{
		{"collection", "/_pressprout/en/archive", "archive.html", "Published articles", collection},
		{"term", TaxonomyPrefix + "en/category/coffee", "taxonomy-category-coffee.html", "Coffee", taxonomy},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			load := func(label string) *rendering.Renderer {
				t.Helper()
				theme, err := rendering.LoadEntries(map[string]string{fixture.entry: label + ` {{.Archive.Title}} {{range .Archive.Items}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`}, nil)
				if err != nil {
					t.Fatal(err)
				}
				return theme
			}
			active = load("first theme")
			first := publicRequest(fixture.handler, http.MethodGet, fixture.route, nil)
			tag := first.Header().Get("ETag")
			if first.Code != 200 || tag == "" || !strings.Contains(first.Body.String(), "first theme "+fixture.data) ||
				!strings.Contains(first.Body.String(), "Current &lt;article&gt;") || first.Header().Get("Content-Language") != "en" {
				t.Fatalf("themed page returned %d %v %q", first.Code, first.Header(), first.Body.String())
			}
			head := publicRequest(fixture.handler, http.MethodHead, fixture.route, nil)
			if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != tag ||
				head.Header().Get("Content-Length") != strconv.Itoa(first.Body.Len()) {
				t.Fatalf("HEAD returned %d %v", head.Code, head.Header())
			}
			conditional := http.Header{"If-None-Match": {"W/" + tag}}
			same := publicRequest(fixture.handler, http.MethodGet, fixture.route, conditional)
			if same.Code != 304 || same.Body.Len() != 0 {
				t.Fatalf("unchanged conditional request returned %d", same.Code)
			}
			active = load("second theme")
			changed := publicRequest(fixture.handler, http.MethodGet, fixture.route, conditional)
			if changed.Code != 200 || changed.Header().Get("ETag") == tag || !strings.Contains(changed.Body.String(), "second theme") {
				t.Fatalf("theme switch returned %d %v %q", changed.Code, changed.Header(), changed.Body.String())
			}
			auth := publicRequest(fixture.handler, http.MethodGet, fixture.route, http.Header{
				"Cookie": {"sid=private"}, "If-None-Match": {changed.Header().Get("ETag")},
			})
			if auth.Code != 200 || auth.Header().Get("ETag") != "" || auth.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("credentialed request returned %d %v", auth.Code, auth.Header())
			}
			unavailable = true
			failed := publicRequest(fixture.handler, http.MethodGet, fixture.route, conditional)
			unavailable = false
			if failed.Code != 503 || failed.Header().Get("ETag") != "" || failed.Header().Get("Cache-Control") != "private, no-store" ||
				strings.Contains(failed.Body.String(), "private theme repository path") {
				t.Fatalf("theme lookup failure returned %d %v %q", failed.Code, failed.Header(), failed.Body.String())
			}
		})
	}
	beforeFeed := resolutions
	unavailable = true
	for _, kind := range []string{"rss", "atom"} {
		if feed := publicRequest(collection, http.MethodGet, "/_pressprout/en/feed."+kind, nil); feed.Code != 200 || resolutions != beforeFeed {
			t.Fatalf("%s unexpectedly resolved an HTML theme", kind)
		}
	}
}

func TestArchiveHTTPRejectsOversizeThemeWithoutPartialBody(t *testing.T) {
	theme, err := rendering.LoadEntries(map[string]string{"archive.html": `{{range .Archive.Items}}{{range $.Archive.Items}}` + strings.Repeat("oversize", 8192) + `{{end}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]storage.PublishedItem, archivePageSize)
	for i := range rows {
		rows[i].Path = "/en/a"
	}
	reader := collectionFixture{list: func(storage.ArchiveQuery) ([]storage.PublishedItem, error) { return rows, nil }}
	handler, err := NewPublic(uuid.New(), uuid.New(), "https://public.example:8443", reader, theme)
	if err != nil {
		t.Fatal(err)
	}
	body := publicRequest(handler, http.MethodGet, "/_pressprout/en/archive", nil)
	if body.Code != 500 || body.Header().Get("ETag") != "" || body.Header().Get("Cache-Control") != "private, no-store" ||
		strings.Contains(body.Body.String(), "oversize") {
		t.Fatalf("oversized render returned %d %v (%d bytes)", body.Code, body.Header(), body.Body.Len())
	}
}
