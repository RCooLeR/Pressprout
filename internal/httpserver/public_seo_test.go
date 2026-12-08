package httpserver

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type discoveryReader struct {
	lookupPublicFunc
	anchors []uuid.UUID
	rows    []storage.SitemapEntry
}

func TestPublicArticleJSONLDUsesPublicationAndUpdateClocks(t *testing.T) {
	offset := time.FixedZone("test", 2*60*60)
	page := storage.PublicPage{PublishedArticle: storage.PublishedArticle{
		PublishedItem: storage.PublishedItem{
			Locale: "en", Title: "Guide", Path: "/en/guide", Revision: 1,
			PublishedAt: time.Date(2014, 2, 10, 11, 25, 0, 0, offset),
			UpdatedAt:   time.Date(2026, 11, 24, 14, 45, 30, 0, offset),
		},
	}}
	handler := newTestPublic(t, uuid.New(), uuid.New(), lookupPublicFunc(
		func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) { return page, nil },
	))
	type articleNode struct {
		Type          string  `json:"@type"`
		DatePublished string  `json:"datePublished"`
		DateModified  *string `json:"dateModified"`
	}
	article := func() articleNode {
		t.Helper()
		response := publicRequest(handler, http.MethodGet, page.Path, nil)
		_, script, found := strings.Cut(response.Body.String(), `<script type="application/ld+json">`)
		data, _, closed := strings.Cut(script, "</script>")
		if response.Code != http.StatusOK || !found || !closed {
			t.Fatalf("public article response did not include JSON-LD: HTTP %d", response.Code)
		}
		var graph struct {
			Nodes []articleNode `json:"@graph"`
		}
		if err := json.Unmarshal([]byte(data), &graph); err != nil {
			t.Fatal(err)
		}
		for _, node := range graph.Nodes {
			if node.Type == "Article" {
				return node
			}
		}
		t.Fatal("JSON-LD did not include the Article node")
		return articleNode{}
	}
	dates := article()
	if dates.DatePublished != "2014-02-10T09:25:00Z" || dates.DateModified == nil || *dates.DateModified != "2026-11-24T12:45:30Z" {
		t.Fatalf("Article dates did not match the publication and update clocks in UTC")
	}
	page.UpdatedAt = time.Time{}
	if dates := article(); dates.DateModified != nil || dates.DatePublished != "2014-02-10T09:25:00Z" {
		t.Fatalf("missing update clock should leave only the original publication date")
	}
}

func (r discoveryReader) SitemapAnchors(context.Context, uuid.UUID, uuid.UUID, int) ([]uuid.UUID, error) {
	return r.anchors, nil
}

func (r discoveryReader) SitemapEntries(_ context.Context, _, _, start, end uuid.UUID) ([]storage.SitemapEntry, error) {
	if start != uuid.Nil || end != r.anchors[1] {
		return nil, errors.New("unexpected bounds")
	}
	return r.rows, nil
}

func TestPublicDiscoveryRoutes(t *testing.T) {
	r := discoveryReader{
		lookupPublicFunc: func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
			t.Fatal("discovery fell through to page lookup")
			return storage.PublicPage{}, storage.ErrNotFound
		},
		anchors: []uuid.UUID{{1}, {2}},
		rows:    []storage.SitemapEntry{{Path: "/en/café & tea"}, {Path: "//attacker.invalid"}},
	}
	handler := newTestPublic(t, uuid.New(), uuid.New(), r)
	robots := publicRequest(handler, http.MethodGet, "/robots.txt", nil)
	if robots.Code != 200 || !strings.Contains(robots.Body.String(), "Sitemap: https://public.example:8443/sitemap.xml") {
		t.Fatalf("unexpected robots response: %d %q", robots.Code, robots.Body.String())
	}
	index := publicRequest(handler, http.MethodGet, "/sitemap.xml", nil)
	type sitemapEntry struct {
		Loc string `xml:"loc"`
	}
	var doc struct {
		XMLName xml.Name       `xml:"sitemapindex"`
		Entries []sitemapEntry `xml:"sitemap"`
	}
	if err := xml.Unmarshal(index.Body.Bytes(), &doc); err != nil || index.Code != 200 || len(doc.Entries) != 2 {
		t.Fatalf("bad index %d %q: %v", index.Code, index.Body.String(), err)
	}
	first, ok := strings.CutPrefix(doc.Entries[0].Loc, "https://public.example:8443")
	if !ok || !strings.HasPrefix(first, "/sitemap-") {
		t.Fatalf("wrong sitemap origin or public path: %q", doc.Entries[0].Loc)
	}
	shard := publicRequest(handler, http.MethodGet, first, nil)
	if shard.Code != 200 || !strings.Contains(shard.Body.String(), "/en/caf%C3%A9%20&amp;%20tea") ||
		strings.Contains(shard.Body.String(), "attacker.invalid") {
		t.Fatalf("unexpected shard response: %d %q", shard.Code, shard.Body.String())
	}
	head := publicRequest(handler, http.MethodHead, first, nil)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != shard.Header().Get("Content-Length") {
		t.Fatalf("HEAD should return shard headers without body: %d %q", head.Code, head.Body.String())
	}
}

func TestPublicNoindexWithLegacyThemeRevalidates(t *testing.T) {
	page := storage.PublicPage{
		PublishedArticle: storage.PublishedArticle{
			PublishedItem: storage.PublishedItem{Locale: "en", Title: "Article", Path: "/en/guide", Revision: 1},
		},
		NoIndex: true,
	}
	reader := lookupPublicFunc(func(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublicPage, error) {
		return page, nil
	})
	theme, err := rendering.LoadEntries(map[string]string{"single.html": `<title>{{.Content.Title}}</title>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPublic(uuid.New(), uuid.New(), "https://public.example:8443", reader, theme)
	if err != nil {
		t.Fatal(err)
	}
	noindex := publicRequest(handler, http.MethodGet, "/en/guide", nil)
	if noindex.Code != 200 || noindex.Header().Get("X-Robots-Tag") != "noindex, follow" ||
		noindex.Body.String() != "<title>Article</title>" {
		t.Fatalf("legacy template response did not honor robots without changing its HTML: %d %q", noindex.Code, noindex.Body.String())
	}
	page.NoIndex = false
	now := publicRequest(handler, http.MethodGet, "/en/guide", http.Header{"If-None-Match": {noindex.Header().Get("ETag")}})
	if now.Code != 200 || now.Header().Get("X-Robots-Tag") != "" || now.Header().Get("ETag") == noindex.Header().Get("ETag") {
		t.Fatalf("cached noindex header survived publication: HTTP %d %v", now.Code, now.Header())
	}
}

func TestCachedPublicRobotsVaryWithoutThemeHead(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	item := storage.PublishedItem{SiteID: site, HostID: host, Locale: "en", Title: "Article", Path: "/en/guide", Revision: 1, Generation: 1}
	reader := &cachedReaderFixture{gate: storage.PublicRenderGate{Item: item},
		page: storage.PublicPage{PublishedArticle: storage.PublishedArticle{
			PublishedItem: item,
			Body:          []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"nofollow":true,"max_snippet":0}}`),
		}}}
	theme, err := rendering.LoadEntries(map[string]string{"single.html": `<title>{{.Content.Title}}</title>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := newCachedPublic(site, host, "https://public.example:8443", reader, func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) {
		return theme, nil
	}, PublicCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	const firstRobots = "nofollow, max-snippet:0"
	first := publicRequest(handler, http.MethodGet, item.Path, nil)
	firstTag := first.Header().Get("ETag")
	if first.Code != 200 || firstTag == "" || first.Header().Get("X-Robots-Tag") != firstRobots {
		t.Fatalf("missing published restrictions: HTTP %d %v", first.Code, first.Header())
	}
	conditional := http.Header{"If-None-Match": {firstTag}}
	warm := publicRequest(handler, http.MethodHead, item.Path, conditional)
	if warm.Code != 304 || warm.Header().Get("X-Robots-Tag") != firstRobots || warm.Body.Len() != 0 || reader.loads != 1 {
		t.Fatalf("warm response lost restrictions: HTTP %d %v", warm.Code, warm.Header())
	}
	item.Revision, item.Generation = 2, 2
	reader.gate.Item, reader.page.PublishedItem = item, item
	reader.page.Body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"max_image_preview":"none"}}`)
	updated := publicRequest(handler, http.MethodGet, item.Path, conditional)
	if updated.Code != 200 || updated.Header().Get("X-Robots-Tag") != "max-image-preview:none" ||
		updated.Header().Get("ETag") == firstTag || updated.Body.String() != first.Body.String() {
		t.Fatalf("header-only metadata revision failed revalidation: HTTP %d %v", updated.Code, updated.Header())
	}
}
