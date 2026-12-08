package seo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func headGraph(t *testing.T, fragment string) graph {
	t.Helper()
	_, structured, _ := strings.Cut(fragment, `<script type="application/ld+json">`)
	var result graph
	if err := json.Unmarshal([]byte(strings.TrimSuffix(structured, "</script>")), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHeadTypeRobotsSchemaAndVerification(t *testing.T) {
	settings := content.SiteSEO{
		TitlePattern: "{title} {sep} {site}", TitleSeparator: "|",
		OrganizationName: "Library", OrganizationURL: "https://example.test/about",
		Verification: map[string]string{"google": "g-code", "bing": "b-code"},
		Types: map[string]content.TypeSEO{
			"landing": {Robots: content.TypeRobots{NoIndex: true, NoSnippet: true}, SchemaType: content.SchemaWebPage},
			"news":    {SchemaType: content.SchemaNewsArticle},
		},
	}
	page := Page{Title: "Water", TypeKey: "news", Locale: "en", SiteTitle: "Library", Canonical: "https://example.test/en/water",
		Settings: settings, Alternates: []Alternate{{Locale: "uk", URL: "https://example.test/uk/voda"}}}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	head := string(fragment)
	for _, want := range []string{`<title>Water | Library</title>`, `hreflang="uk"`,
		`<meta name="msvalidate.01" content="b-code">`,
		`<meta name="google-site-verification" content="g-code">`} {
		if !strings.Contains(head, want) {
			t.Errorf("news head missing %q: %s", want, head)
		}
	}
	if strings.Index(head, "msvalidate.01") > strings.Index(head, "google-site-verification") {
		t.Error("verification tags are not in service order")
	}
	if strings.Contains(head, `name="robots"`) {
		t.Errorf("an indexable type sent robots directives: %s", head)
	}
	nodes := headGraph(t, head).Nodes
	if nodes[1].Type != content.SchemaNewsArticle || nodes[1].Publisher == nil || nodes[0].MainEntity == nil {
		t.Fatalf("news article entity: %+v", nodes)
	}

	page.TypeKey, page.FeaturedImageURL = "landing", "https://example.test/_media/featured/a/b.jpg"
	fragment, err = Head(page)
	if err != nil {
		t.Fatal(err)
	}
	head = string(fragment)
	if !strings.Contains(head, `<meta name="robots" content="noindex, follow, nosnippet">`) || strings.Contains(head, "hreflang") {
		t.Errorf("a noindex type kept alternates or lost its directives: %s", head)
	}
	nodes = headGraph(t, head).Nodes
	if nodes[0].Type != "WebPage" || nodes[0].MainEntity != nil || nodes[0].Image != page.FeaturedImageURL ||
		nodes[0].Publisher == nil || nodes[1].Type != "Organization" {
		t.Fatalf("WebPage schema kept an article entity: %+v", nodes)
	}
	if got := PublicRobots(settings.ApplyTypeRobots("landing", content.SEO{})); got != "noindex, follow, nosnippet" {
		t.Fatalf("X-Robots-Tag directives: %q", got)
	}
	preview, err := PreviewHead(page)
	if err != nil || strings.Contains(string(preview), "google-site-verification") {
		t.Fatalf("the private preview head carries site meta tags: %s (%v)", preview, err)
	}
	if tags := SiteMetaTags(content.SiteSEO{}); tags != nil {
		t.Fatalf("site meta tags without settings: %+v", tags)
	}
}

type robotsSettings struct {
	settings content.SiteSEO
	err      error
}

func (r robotsSettings) SiteSEOSettings(context.Context, uuid.UUID) (storage.SiteSEOSettings, error) {
	return storage.SiteSEOSettings{Version: 1, Settings: r.settings}, r.err
}

func TestRobotsTxtUsesSiteRules(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "example.test"}
	serve := func(d Discovery) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		if !d.Route(t.Context(), recorder, httptest.NewRequest(http.MethodGet, "https://example.test/robots.txt", nil)) {
			t.Fatal("robots.txt was not handled")
		}
		return recorder
	}
	plain := serve(Discovery{SiteID: uuid.New(), Origin: origin})
	if plain.Code != 200 || plain.Body.String() != "User-agent: *\nDisallow:\n" {
		t.Fatalf("default robots.txt: %d %q", plain.Code, plain.Body.String())
	}
	rules := serve(Discovery{SiteID: uuid.New(), Origin: origin, Reader: emptySitemaps{},
		Settings: robotsSettings{settings: content.SiteSEO{RobotsTxt: "User-agent: *\nDisallow: /drafts/"}}})
	if rules.Body.String() != "User-agent: *\nDisallow: /drafts/\n\nSitemap: https://example.test/sitemap.xml\n" {
		t.Fatalf("site robots.txt: %q", rules.Body.String())
	}
	empty := serve(Discovery{SiteID: uuid.New(), Origin: origin, Reader: emptySitemaps{}, Settings: robotsSettings{}})
	if empty.Body.String() != "User-agent: *\nDisallow:\n\nSitemap: https://example.test/sitemap.xml\n" {
		t.Fatalf("robots.txt without site rules: %q", empty.Body.String())
	}
	failed := serve(Discovery{SiteID: uuid.New(), Origin: origin, Settings: robotsSettings{err: errors.New("database down")}})
	if failed.Code != http.StatusServiceUnavailable {
		t.Fatalf("robots.txt with unreadable settings: %d", failed.Code)
	}
}

type emptySitemaps struct{}

func (emptySitemaps) SitemapAnchors(context.Context, uuid.UUID, uuid.UUID, int) ([]uuid.UUID, error) {
	return nil, nil
}

func (emptySitemaps) SitemapEntries(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) ([]storage.SitemapEntry, error) {
	return nil, nil
}
