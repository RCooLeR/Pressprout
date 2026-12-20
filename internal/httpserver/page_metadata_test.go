package httpserver

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/examples/schedulemetadata"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
)

const metadataOrigin = "https://public.example:8443"

type metadataNode struct {
	Type          string `json:"@type"`
	ID            string `json:"@id"`
	Description   string `json:"description"`
	DatePublished string `json:"datePublished"`
	DateModified  string `json:"dateModified"`
}

// Read exactly what a crawler receives, without running scripts.
func metadataGraph(t *testing.T, html string) map[string]metadataNode {
	t.Helper()
	const script = `<script type="application/ld+json">`
	_, tail, found := strings.Cut(html, script)
	raw, _, closed := strings.Cut(tail, "</script>")
	var graph struct {
		Nodes []metadataNode `json:"@graph"`
	}
	if !found || !closed || strings.Count(html, script) != 1 || json.Unmarshal([]byte(raw), &graph) != nil {
		t.Fatalf("expected one valid JSON-LD graph in %s", html)
	}
	nodes := make(map[string]metadataNode)
	for _, node := range graph.Nodes {
		if _, duplicate := nodes[node.Type]; duplicate {
			t.Fatalf("duplicate %s node", node.Type)
		}
		nodes[node.Type] = node
	}
	return nodes
}

func metadataFixture() *cachedReaderFixture {
	item := storage.PublishedItem{
		SiteID: uuid.New(), HostID: uuid.New(), ContentID: uuid.New(), TypeID: uuid.New(),
		Title: "Kyiv", Locale: "en", Path: "/en/kyiv", Revision: 7, Generation: 4,
		PublishedAt: time.Date(2024, 2, 1, 14, 0, 0, 0, time.UTC),
		UpdatedAt:   time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC),
	}
	return &cachedReaderFixture{
		gate: storage.PublicRenderGate{Item: item, TypeNamespace: "core", TypeKey: "page"},
		page: storage.PublicPage{
			PublishedArticle: storage.PublishedArticle{
				PublishedItem: item,
				Body:          []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"social_description":"Editorial card","nofollow":true}}`),
			},
			TypeNamespace: "core", TypeKey: "page",
			SiteProfile: storage.SiteProfile{SiteTitle: "Grid"},
			SEOSettings: content.SiteSEO{TitlePattern: "{title} | {site}", Description: "Default",
				Types: map[string]content.TypeSEO{"page": {Description: "Type description"}}},
		},
	}
}

func metadataHandler(t *testing.T, reader *cachedReaderFixture, hooks metadata.Hooks, cached bool) http.Handler {
	t.Helper()
	item := reader.gate.Item
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	options := PublicPageOptions{Metadata: hooks}
	var handler http.Handler
	if cached {
		handler, err = newCachedPublic(item.SiteID, item.HostID, metadataOrigin, reader,
			func(context.Context, *storage.ThemeReference) (*rendering.Renderer, error) { return theme, nil },
			PublicCacheOptions{PublicPageOptions: options})
	} else {
		handler, err = NewPublicWithThemes(item.SiteID, item.HostID, metadataOrigin, reader,
			func(context.Context) (*rendering.Renderer, error) { return theme, nil }, options)
	}
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestPageMetadataResolvedAndEscaped(t *testing.T) {
	reader := metadataFixture()
	item := reader.gate.Item
	const attack = `"><script>bad()</script>&`
	changed := time.Date(2025, 3, 29, 11, 12, 13, 0, time.FixedZone("test", 7200))
	hooks := metadata.Hooks{Page: func(_ context.Context, page metadata.Page) (metadata.Overrides, error) {
		if page.SiteID != item.SiteID || page.HostID != item.HostID || page.ContentID != item.ContentID || page.TypeID != item.TypeID ||
			page.TypeNamespace != "core" || page.TypeKey != "page" || page.Locale != item.Locale || page.Path != item.Path ||
			page.CanonicalURL != metadataOrigin+item.Path || page.Title != item.Title || page.Revision != item.Revision ||
			page.PublishedAt != item.PublishedAt || page.UpdatedAt != item.UpdatedAt || page.RenderedAt.IsZero() {
			t.Errorf("wrong page identity: %+v", page)
		}
		if got := page.Resolved; got.Title != "Kyiv | Grid" || got.Description != "Type description" ||
			got.WebPageDescription != got.Description || got.OpenGraphDescription != "Editorial card" ||
			got.TwitterDescription != got.OpenGraphDescription || got.Robots != "nofollow" || got.SchemaType != "Article" {
			t.Errorf("incomplete resolved metadata: %+v", got)
		}
		description, social, twitter, web := attack, "OG "+attack, "Twitter "+attack, "Web "+attack
		return metadata.Overrides{
			Description: &description, OpenGraphDescription: &social, TwitterDescription: &twitter,
			WebPageDescription: &web, WebPageDateModified: changed,
		}, nil
	}}
	for _, cached := range []bool{false, true} {
		handler := metadataHandler(t, reader, hooks, cached)
		res := publicRequest(handler, http.MethodGet, item.Path, nil)
		html := res.Body.String()
		if res.Code != 200 || strings.Contains(html, "<script>bad()") || res.Header().Get("X-Robots-Tag") != "nofollow" {
			t.Fatalf("unsafe response or changed policy: %d %s", res.Code, html)
		}
		const escaped = `&#34;&gt;&lt;script&gt;bad()&lt;/script&gt;&amp;`
		for _, want := range []string{
			`<meta name="description" content="` + escaped + `">`,
			`<meta property="og:description" content="OG ` + escaped + `">`,
			`<meta name="twitter:description" content="Twitter ` + escaped + `">`,
			`<link rel="canonical" href="` + metadataOrigin + item.Path + `">`,
			`<title>Kyiv | Grid</title>`, `<meta name="robots" content="nofollow">`,
		} {
			if strings.Count(html, want) != 1 {
				t.Errorf("expected one %s in %s", want, html)
			}
		}
		nodes := metadataGraph(t, html)
		web, article := nodes["WebPage"], nodes["Article"]
		if web.ID != metadataOrigin+item.Path || web.Description != "Web "+attack || web.DateModified != "2025-03-29T09:12:13Z" ||
			article.ID != web.ID+"#article" || article.Description != "Type description" ||
			article.DatePublished != item.PublishedAt.Format(time.RFC3339) || article.DateModified != item.UpdatedAt.Format(time.RFC3339) ||
			nodes["WebSite"].ID == "" {
			t.Fatalf("graph changed outside WebPage: %+v", nodes)
		}
	}
}

func TestPageMetadataNoOpAndPartialOverride(t *testing.T) {
	reader := metadataFixture()
	path := reader.page.Path
	defaults := publicRequest(metadataHandler(t, reader, metadata.Hooks{}, true), http.MethodGet, path, nil)
	if defaults.Code != 200 || defaults.Header().Get("ETag") == "" || metadataGraph(t, defaults.Body.String())["WebPage"].DateModified != "" {
		t.Fatal("default HTML acquired a WebPage modification clock or lost its validator")
	}
	noop := metadata.Hooks{Page: func(context.Context, metadata.Page) (metadata.Overrides, error) {
		return metadata.Overrides{}, nil
	}}
	for _, cached := range []bool{true, false} {
		got := publicRequest(metadataHandler(t, reader, noop, cached), http.MethodGet, path, nil)
		if got.Body.String() != defaults.Body.String() || got.Header().Get("ETag") != defaults.Header().Get("ETag") {
			t.Fatalf("no-op hook changed bytes or validator, cache enabled = %t", cached)
		}
	}
	partial := metadata.Hooks{Page: func(context.Context, metadata.Page) (metadata.Overrides, error) {
		empty := ""
		return metadata.Overrides{Description: &empty}, nil
	}}
	got := publicRequest(metadataHandler(t, reader, partial, true), http.MethodGet, path, nil)
	if got.Body.String() != strings.Replace(defaults.Body.String(), "\n"+`<meta name="description" content="Type description">`, "", 1) ||
		got.Header().Get("ETag") == defaults.Header().Get("ETag") {
		t.Fatal("clearing the search description should leave all other fields unchanged")
	}
}

func TestScheduleMetadataMidnightAndDataChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Kyiv's spring transition makes this local calendar day 23 hours.
		start := time.Date(2025, 3, 29, 22, 0, 0, 0, time.UTC)
		<-time.After(time.Until(start))
		reader := metadataFixture()
		reader.page.SEOSettings.Types["page"] = content.TypeSEO{SchemaType: content.SchemaWebPage}
		en := reader.gate.Item
		uk := en
		uk.ContentID, uk.Path, uk.Title, uk.Locale = uuid.New(), "/kyiv", "Київ", "uk"
		schedule := schedulemetadata.Schedule{Version: "1", ChangedAt: start.Add(-time.Hour)}
		hooks, err := schedulemetadata.Hooks(map[uuid.UUID]string{en.ContentID: "kyiv", uk.ContentID: "kyiv"},
			func(_ context.Context, region string) (schedulemetadata.Schedule, error) {
				if region != "kyiv" {
					t.Errorf("unexpected dependency: %s", region)
				}
				return schedule, nil
			})
		if err != nil {
			t.Fatal(err)
		}
		handler := metadataHandler(t, reader, hooks, true)
		check := func(item storage.PublishedItem, previous, date string) string {
			t.Helper()
			reader.gate.Item, reader.page.PublishedItem = item, item
			res := publicRequest(handler, http.MethodGet, item.Path, http.Header{"If-None-Match": {previous}})
			tag := res.Header().Get("ETag")
			if res.Code != 200 || tag == "" || tag == previous || res.Header().Get("Content-Language") != item.Locale {
				t.Fatalf("wanted a fresh %s response at %s, got %d %v", item.Locale, time.Now(), res.Code, res.Header())
			}
			html := res.Body.String()
			nodes := metadataGraph(t, html)
			web := nodes["WebPage"]
			if nodes["Article"].ID != "" || web.DateModified != schedule.ChangedAt.UTC().Format(time.RFC3339) ||
				!strings.Contains(web.Description, date) || !strings.Contains(web.Description, item.Title) ||
				strings.Count(html, `content="`+web.Description+`"`) != 3 {
				t.Fatalf("wrong date, text or graph for %s: %s", item.Locale, html)
			}
			return tag
		}
		enTag := check(en, "", "30 March 2025")
		ukTag := check(uk, "", "30.03.2025")
		// Polls and visits that leave the snapshot unchanged reuse both editions.
		<-time.After(23*time.Hour - time.Second)
		for _, request := range []struct {
			item storage.PublishedItem
			tag  string
		}{{en, enTag}, {uk, ukTag}} {
			reader.gate.Item, reader.page.PublishedItem = request.item, request.item
			res := publicRequest(handler, http.MethodHead, request.item.Path, http.Header{"If-None-Match": {request.tag}})
			if res.Code != 304 || res.Header().Get("Cache-Status") != "Pressprout; hit" || res.Body.Len() != 0 || reader.loads != 2 {
				t.Fatalf("unchanged schedule was not a warm hit: %d %v loads=%d", res.Code, res.Header(), reader.loads)
			}
		}
		<-time.After(time.Second)
		// Local midnight changes the text while the schedule's clock stands still.
		ukTag = check(uk, ukTag, "31.03.2025")
		enTag = check(en, enTag, "31 March 2025")
		<-time.After(20 * time.Minute)
		schedule = schedulemetadata.Schedule{Version: "2", ChangedAt: time.Now().Add(-3 * time.Minute)}
		check(en, enTag, "31 March 2025")
		check(uk, ukTag, "31.03.2025")
		if reader.loads != 6 || handler.(CacheController).CacheStats().Entries != 2 {
			t.Fatalf("expected one cached render per edition and change: %d loads, %+v", reader.loads, handler.(CacheController).CacheStats())
		}
	})
}

func TestPageMetadataDependencyFailureAndBypass(t *testing.T) {
	reader := metadataFixture()
	path := reader.page.Path
	var unavailable bool
	deps := []metadata.Dependency{{Key: "region", Version: "1"}, {Key: "grid", Version: "1"}}
	hooks := metadata.Hooks{
		Page: func(context.Context, metadata.Page) (metadata.Overrides, error) {
			text := deps[1].Version
			return metadata.Overrides{Description: &text, Dependencies: deps}, nil
		},
		Version: func(ctx context.Context, key string) (string, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("dependency lookup has no deadline")
			}
			if key == "grid" {
				if unavailable {
					return "", errors.New("fixture unavailable")
				}
				return deps[1].Version, nil
			}
			return "1", nil
		},
	}
	handler := metadataHandler(t, reader, hooks, true)
	first := publicRequest(handler, http.MethodGet, path, nil)
	conditional := http.Header{"If-None-Match": {first.Header().Get("ETag")}}
	unavailable = true
	failed := publicRequest(handler, http.MethodGet, path, conditional)
	if first.Code != 200 || failed.Code != 503 || failed.Header().Get("ETag") != "" || strings.Contains(failed.Body.String(), "fixture") {
		t.Fatalf("unchecked dependency returned %d %s", failed.Code, failed.Body.String())
	}
	unavailable = false
	// Reusing the host's slice must not change a previously cached version.
	deps[1].Version = "2"
	changed := publicRequest(handler, http.MethodGet, path, conditional)
	if changed.Code != 200 || !strings.Contains(changed.Body.String(), `name="description" content="2"`) {
		t.Fatalf("second dependency did not refresh the response: %d %s", changed.Code, changed.Body.String())
	}
	hooks.Version = nil
	bypass := metadataHandler(t, reader, hooks, true)
	for _, version := range []string{"3", "4"} {
		deps[1].Version = version
		got := publicRequest(bypass, http.MethodGet, path, conditional)
		if got.Code != 200 || got.Header().Get("Cache-Control") != "private, no-store" || got.Header().Get("ETag") != "" ||
			!strings.Contains(got.Body.String(), `name="description" content="`+version+`"`) {
			t.Fatalf("unverifiable dependency did not bypass caching: %d %v", got.Code, got.Header())
		}
	}
}

func TestPageMetadataExpiresDuringRender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := metadataFixture()
		midnight := time.Now().Add(time.Second)
		hooks := metadata.Hooks{Page: func(_ context.Context, p metadata.Page) (metadata.Overrides, error) {
			text := "today"
			if p.RenderedAt.Before(midnight) {
				<-time.After(time.Until(midnight))
				text = "yesterday"
				return metadata.Overrides{Description: &text, ExpiresAt: midnight}, nil
			}
			return metadata.Overrides{Description: &text, ExpiresAt: midnight.Add(time.Hour)}, nil
		}}
		handler := metadataHandler(t, reader, hooks, true)
		first := publicRequest(handler, http.MethodGet, reader.page.Path, nil)
		second := publicRequest(handler, http.MethodGet, reader.page.Path, nil)
		if first.Code != 200 || !strings.Contains(first.Body.String(), `name="description" content="today"`) ||
			second.Header().Get("Cache-Status") != "Pressprout; hit" || reader.loads != 2 {
			t.Fatalf("expired render was served or permanently bypassed: %d %v loads=%d", first.Code, second.Header(), reader.loads)
		}
	})
}

func TestPageMetadataFollowsEditorialCanonicalAndPostsPage(t *testing.T) {
	reader := &canonicalPageFixture{target: uuid.New(), path: "/en/original"}
	reader.page = metadataFixture().page
	reader.page.Body = []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"seo":{"canonical_content_id":"` + reader.target.String() + `"}}`)
	theme, err := rendering.Load("")
	if err != nil {
		t.Fatal(err)
	}
	hooks := metadata.Hooks{Page: func(_ context.Context, p metadata.Page) (metadata.Overrides, error) {
		if p.Path != reader.page.Path || p.CanonicalURL != metadataOrigin+reader.path ||
			p.TypeKey != "page" || (p.Resolved.SchemaType == "") != reader.page.IsPostsPage {
			t.Errorf("unexpected canonical or listing: %+v", p)
		}
		text := "From host"
		return metadata.Overrides{OpenGraphDescription: &text, WebPageDateModified: p.UpdatedAt}, nil
	}}
	handler, err := NewPublicWithThemes(reader.page.SiteID, reader.page.HostID, metadataOrigin, reader,
		func(context.Context) (*rendering.Renderer, error) { return theme, nil }, PublicPageOptions{Metadata: hooks})
	if err != nil {
		t.Fatal(err)
	}
	for _, posts := range []bool{false, true} {
		reader.page.IsPostsPage = posts
		res := publicRequest(handler, http.MethodGet, reader.page.Path, nil)
		html := res.Body.String()
		if res.Code != 200 || !strings.Contains(html, `property="og:description" content="From host"`) ||
			!strings.Contains(html, `rel="canonical" href="`+metadataOrigin+reader.path+`"`) ||
			strings.Contains(html, `"@type":"WebPage"`) == posts {
			t.Fatalf("unexpected metadata for posts=%t: HTTP %d %s", posts, res.Code, html)
		}
	}
}

func TestSitemapMetadataOnlyChangesEligibleLastModified(t *testing.T) {
	site, host, id := uuid.New(), uuid.New(), uuid.New()
	updated := time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
	changed := time.Date(2025, 3, 30, 0, 7, 0, 0, time.FixedZone("test", 7200))
	reader := discoveryReader{
		anchors: []uuid.UUID{{1}, {2}},
		rows: []storage.SitemapEntry{
			{ContentID: id, TypeID: uuid.New(), TypeNamespace: "core", TypeKey: "page", Locale: "uk", Path: "/київ", Revision: 2, PublishedAt: updated, UpdatedAt: updated},
			{ContentID: uuid.New(), Locale: "en", Path: "/en/about", UpdatedAt: updated},
			{Path: "//invalid"},
		},
	}
	var calls int
	hooks := metadata.Hooks{
		Page: func(context.Context, metadata.Page) (metadata.Overrides, error) {
			t.Fatal("sitemap resolved an HTML page")
			return metadata.Overrides{}, nil
		},
		SitemapLastModified: func(_ context.Context, page metadata.Identity) (time.Time, error) {
			calls++
			if page.ContentID != id {
				return time.Time{}, nil
			}
			if page.Locale != "uk" || page.SiteID != site || page.HostID != host || page.TypeID != reader.rows[0].TypeID ||
				page.TypeKey != "page" || page.TypeNamespace != "core" || page.Revision != 2 || page.Path != "/київ" ||
				page.CanonicalURL != metadataOrigin+"/%D0%BA%D0%B8%D1%97%D0%B2" || page.RenderedAt.IsZero() ||
				page.PublishedAt != updated || page.UpdatedAt != updated {
				t.Errorf("incomplete sitemap identity: %+v", page)
			}
			return changed, nil
		},
	}
	handler, err := newPublicHandler(site, host, metadataOrigin, reader, PublicPageOptions{Metadata: hooks})
	if err != nil {
		t.Fatal(err)
	}
	path := "/sitemap-" + uuid.Nil.String() + "." + reader.anchors[1].String() + ".xml"
	shard := publicRequest(handler, http.MethodGet, path, nil)
	var doc struct {
		Rows []struct {
			Location string `xml:"loc"`
			Modified string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(shard.Body.Bytes(), &doc); err != nil || shard.Code != 200 || calls != 2 || len(doc.Rows) != 2 ||
		doc.Rows[0].Modified != "2025-03-29T22:07:00Z" || doc.Rows[1].Modified != "2024-05-01T00:00:00Z" ||
		doc.Rows[1].Location != metadataOrigin+"/en/about" {
		t.Fatalf("unexpected shard: %d %s (%v)", shard.Code, shard.Body.String(), err)
	}
}
