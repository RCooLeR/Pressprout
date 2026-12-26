package seo

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestHeadEscapesMetadataAndConnectsJSONLD(t *testing.T) {
	const canonical = "https://example.test/uk/caf%C3%A9"
	fragment, err := Head(Page{
		Title: "Editorial title", Locale: "uk", Canonical: canonical,
		Override: content.SEO{
			Title: `</script><script>alert("value")</script>`, Description: "Короткий опис",
			SocialTitle: "For sharing",
		},
		Alternates: []Alternate{{Locale: "en", URL: "https://example.test/en/guide"}, {Locale: "uk", URL: canonical}},
	})
	if err != nil {
		t.Fatal(err)
	}
	html := string(fragment)
	for _, want := range []string{
		`href="` + canonical + `"`, `hreflang="en"`, `hreflang="uk"`,
		`name="description" content="Короткий опис"`, `property="og:title" content="For sharing"`,
		`name="twitter:description" content="Короткий опис"`, `<title>&lt;/script&gt;`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("head lacks %q: %s", want, html)
		}
	}
	code := strings.SplitN(html, `<script type="application/ld+json">`, 2)
	if len(code) != 2 || strings.Count(html, "</script>") != 1 {
		t.Fatalf("unsafe or missing JSON-LD: %s", html)
	}
	var structured graph
	payload, _ := strings.CutSuffix(code[1], "</script>")
	if err := json.Unmarshal([]byte(payload), &structured); err != nil {
		t.Fatal(err)
	}
	if len(structured.Nodes) != 2 || structured.Nodes[0].MainEntity == nil || structured.Nodes[1].MainEntityOfPage == nil ||
		structured.Nodes[0].MainEntity.ID != canonical+"#article" || structured.Nodes[1].MainEntityOfPage.ID != canonical {
		t.Fatalf("unconnected JSON-LD nodes: %+v", structured.Nodes)
	}
}

func TestAbsoluteURLUsesDecodedCanonicalPath(t *testing.T) {
	origin := url.URL{Scheme: "https", Host: "example.test:8443"}
	result, ok := AbsoluteURL(origin, "/en/tea & coffee")
	if !ok || result.String() != "https://example.test:8443/en/tea%20&%20coffee" {
		t.Fatalf("unexpected URL %q", result.String())
	}
	for _, value := range []string{"//other.test", "https://other.test/a", "/en/../uk/guide", "/en/%2Fsite", "/en/foo\\bar", "/en/guide?q=1"} {
		if _, ok := AbsoluteURL(origin, value); ok {
			t.Errorf("accepted %q", value)
		}
	}
}

func TestSiteSEOHeadDefaults(t *testing.T) {
	page := Page{Title: "Guide", Locale: "en", Canonical: "https://example.test/en/guide", Settings: content.SiteSEO{
		TitlePattern: "{title} | Library", Description: "Default & description", SocialTitle: "Share Library",
		OrganizationName: "<Library>", OrganizationURL: "https://example.test/about",
	}}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<title>Guide | Library</title>`, `name="description" content="Default &amp; description"`, `property="og:title" content="Share Library"`} {
		if !strings.Contains(string(fragment), want) {
			t.Errorf("missing default metadata %q", want)
		}
	}
	_, structured, _ := strings.Cut(string(fragment), `<script type="application/ld+json">`)
	var result graph
	if err := json.Unmarshal([]byte(strings.TrimSuffix(structured, "</script>")), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Nodes) != 3 || result.Nodes[1].Publisher == nil || result.Nodes[1].Publisher.ID != result.Nodes[2].ID ||
		result.Nodes[2].Type != "Organization" || result.Nodes[2].Name != "<Library>" || result.Nodes[1].Headline != "Guide" {
		t.Fatalf("organization disconnected or title pattern altered the article headline: %+v", result.Nodes)
	}
	page.Override = content.SEO{Title: "Localized override", Description: "Localized summary", SocialTitle: "Localized share"}
	fragment, err = Head(page)
	if err != nil || !strings.Contains(string(fragment), `<title>Localized override</title>`) ||
		!strings.Contains(string(fragment), `name="description" content="Localized summary"`) ||
		!strings.Contains(string(fragment), `property="og:title" content="Localized share"`) {
		t.Fatalf("site defaults overrode the selected revision: %s (%v)", fragment, err)
	}
	page.Canonical = "https://private.example/preview/bearer"
	preview, err := PreviewHead(page)
	if err != nil || strings.Contains(string(preview), "bearer") || strings.Contains(string(preview), "canonical") ||
		strings.Contains(string(preview), "application/ld+json") || !strings.Contains(string(preview), "noindex, nofollow, noarchive") ||
		!strings.Contains(string(preview), "Localized override") {
		t.Fatalf("preview metadata leaked public URLs or omitted draft title: %s (%v)", preview, err)
	}
}

func TestPublicRobotsAndIndependentTwitterFields(t *testing.T) {
	zero, unlimited := 0, -1
	const directives = "noindex, nofollow, noarchive, nosnippet, noimageindex, notranslate, max-snippet:0, max-video-preview:-1, max-image-preview:large"
	page := Page{Title: "Article", Locale: "en", Canonical: "https://example.test/en/guide",
		Alternates: []Alternate{{Locale: "uk", URL: "https://example.test/uk/guide"}},
		Override: content.SEO{
			SocialTitle: "Open Graph title", SocialDescription: "Open Graph summary",
			TwitterTitle: "<Twitter title>", TwitterDescription: "<Twitter summary>",
			NoIndex: true, NoFollow: true, NoArchive: true, NoSnippet: true, NoImageIndex: true, NoTranslate: true,
			MaxSnippet: &zero, MaxVideoPreview: &unlimited, MaxImagePreview: "large",
		},
	}
	if robots := PublicRobots(page.Override); robots != directives {
		t.Fatalf("robots = %q, want %q", robots, directives)
	}
	if robots := PublicRobots(content.SEO{NoIndex: true}); robots != "noindex, follow" {
		t.Fatalf("noindex alone changed: %q", robots)
	}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`name="robots" content="` + directives + `"`, `property="og:title" content="Open Graph title"`,
		`property="og:description" content="Open Graph summary"`, `name="twitter:title" content="&lt;Twitter title&gt;"`,
		`name="twitter:description" content="&lt;Twitter summary&gt;"`,
	} {
		if !strings.Contains(string(fragment), want) {
			t.Errorf("head lacks %q", want)
		}
	}
	if strings.Contains(string(fragment), "hreflang") {
		t.Fatal("noindex revision advertised alternate links")
	}
	page.Override = content.SEO{TwitterDescription: "Twitter summary", NoFollow: true}
	fragment, err = Head(page)
	if err != nil || !strings.Contains(string(fragment), `name="twitter:title" content="Article"`) ||
		!strings.Contains(string(fragment), `name="twitter:description" content="Twitter summary"`) ||
		!strings.Contains(string(fragment), `name="robots" content="nofollow"`) ||
		!strings.Contains(string(fragment), `hreflang="uk"`) || strings.Contains(string(fragment), `property="og:description"`) {
		t.Fatalf("nofollow or Twitter-only description affected unrelated metadata: %s (%v)", fragment, err)
	}
	preview, err := PreviewHead(page)
	if err != nil || !strings.Contains(string(preview), `name="robots" content="noindex, nofollow, noarchive"`) ||
		strings.Contains(string(preview), "twitter:") || strings.Contains(string(preview), "example.test") {
		t.Fatalf("public metadata affected preview isolation: %s (%v)", preview, err)
	}
}

func TestSiteSEOSectionHead(t *testing.T) {
	origin, _ := url.Parse("https://example.test")
	version := "7d2f8a2e-3b1c-4d5e-8f90-1a2b3c4d5e6f"
	settings := content.SiteSEO{
		TitlePattern: "{title} | Library", Description: "Site default", XUsername: "library_news",
		SocialImage: version, OrganizationLogo: version, OrganizationName: "Library", OrganizationURL: "https://example.test/about",
		OrganizationSameAs: []string{"https://social.example/library"},
		Types:              map[string]content.TypeSEO{"guide": {TitlePattern: "{title} guide | Library", Description: "Guide default"}},
	}
	social, logo := SiteImageURLs(*origin, settings)
	if social != "https://example.test/_media/site/"+version+".jpg" || logo != social {
		t.Fatalf("unexpected site image addresses %q, %q", social, logo)
	}
	if social, logo := SiteImageURLs(*origin, content.SiteSEO{}); social != "" || logo != "" {
		t.Fatal("unset images must have no address")
	}
	page := Page{Title: "Water", TypeKey: "guide", Locale: "en", Canonical: "https://example.test/en/water", Settings: settings,
		SocialImageURL: social, OrganizationLogoURL: logo}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<title>Water guide | Library</title>`, `name="description" content="Guide default"`,
		`property="og:image" content="` + social + `"`, `name="twitter:card" content="summary_large_image"`,
		`name="twitter:site" content="@library_news"`,
	} {
		if !strings.Contains(string(fragment), want) {
			t.Errorf("missing %q in %s", want, fragment)
		}
	}
	_, structured, _ := strings.Cut(string(fragment), `<script type="application/ld+json">`)
	var result graph
	if err := json.Unmarshal([]byte(strings.TrimSuffix(structured, "</script>")), &result); err != nil {
		t.Fatal(err)
	}
	if result.Nodes[1].Image != "" || result.Nodes[2].Type != "Organization" || result.Nodes[2].Logo != logo ||
		len(result.Nodes[2].SameAs) != 1 || result.Nodes[2].SameAs[0] != "https://social.example/library" {
		t.Fatalf("organization lacks its logo and profiles, or the article took the default image: %+v", result.Nodes)
	}
	page.FeaturedImageURL, page.TypeKey = "https://example.test/_media/featured/a/b.jpg", "note"
	fragment, err = Head(page)
	if err != nil || !strings.Contains(string(fragment), `property="og:image" content="https://example.test/_media/featured/a/b.jpg"`) ||
		!strings.Contains(string(fragment), `<title>Water | Library</title>`) || !strings.Contains(string(fragment), `content="Site default"`) {
		t.Fatalf("the featured image or site-wide defaults did not win: %s (%v)", fragment, err)
	}
	preview, err := PreviewHead(Page{Title: "Water", TypeKey: "guide", Settings: settings})
	if err != nil || !strings.Contains(string(preview), "<title>Water guide | Library</title>") {
		t.Fatalf("the preview did not use the type's pattern: %s (%v)", preview, err)
	}
}

// Social cards need raster pixels: an SVG cover gives way to the site's
// default social image there, and structured data keeps it.
func TestSVGCoverStaysOutOfSocialCards(t *testing.T) {
	const cover = "https://example.test/_media/featured/a/b.svg"
	page := Page{Title: "Guide", Locale: "en", Canonical: "https://example.test/en/guide", FeaturedImageURL: cover}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	head := string(fragment)
	if strings.Contains(head, "og:image") || strings.Contains(head, "twitter:image") || !strings.Contains(head, `name="twitter:card" content="summary"`) ||
		!strings.Contains(head, `"image":"`+cover+`"`) {
		t.Fatalf("SVG cover in social cards or missing from structured data:\n%s", head)
	}
	page.SocialImageURL = "https://example.test/_media/site/c.jpg"
	fragment, err = Head(page)
	if err != nil {
		t.Fatal(err)
	}
	head = string(fragment)
	if !strings.Contains(head, `property="og:image" content="`+page.SocialImageURL+`"`) || strings.Contains(head, `og:image" content="`+cover) {
		t.Fatalf("site social image did not replace the SVG cover:\n%s", head)
	}
}

func TestSEOOverrideImageTakesPrecedence(t *testing.T) {
	page := Page{
		Title:            "Guide",
		Locale:           "en",
		Canonical:        "https://example.test/en/guide",
		FeaturedImageURL: "https://example.test/_media/featured/a/cover.jpg",
		OverrideImageURL: "https://example.test/_media/featured/a/social-override.jpg",
		SocialImageURL:   "https://example.test/_media/site/default.jpg",
	}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	head := string(fragment)
	if !strings.Contains(head, `property="og:image" content="`+page.OverrideImageURL+`"`) ||
		!strings.Contains(head, `name="twitter:image" content="`+page.OverrideImageURL+`"`) {
		t.Fatalf("expected override social image in og:image and twitter:image, got:\n%s", head)
	}
}
