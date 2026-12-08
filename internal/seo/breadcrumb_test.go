package seo

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
)

func TestHeadConnectsVerifiedBreadcrumbs(t *testing.T) {
	const canonical = "https://example.test:8443/uk/caf%C3%A9"
	const maliciousLabel = `</script><script>alert("label")</script>`
	page := Page{Title: "Visible article title", Canonical: canonical, Locale: "uk", Override: content.SEO{Title: "SEO-only title"},
		Settings: content.SiteSEO{OrganizationName: "Library", OrganizationURL: "https://example.test:8443/about"},
		Breadcrumbs: []Breadcrumb{
			{Name: "Каталог", URL: "https://example.test:8443/uk/library"},
			{Name: maliciousLabel, URL: "https://example.test:8443/uk/library/tea%20&%20coffee"},
			{Name: "Alternate supplied title"},
		},
	}
	fragment, err := Head(page)
	if err != nil {
		t.Fatal(err)
	}
	html := string(fragment)
	_, payload, _ := strings.Cut(html, `<script type="application/ld+json">`)
	if strings.Count(html, "</script>") != 1 || strings.Contains(html, maliciousLabel) || !strings.Contains(html, "<title>SEO-only title</title>") {
		t.Fatalf("unexpected breadcrumb escaping: %s", html)
	}
	var result graph
	if err := json.Unmarshal([]byte(strings.TrimSuffix(payload, "</script>")), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Nodes) != 4 || result.Nodes[0].Breadcrumb == nil || result.Nodes[0].Breadcrumb.ID != canonical+"#breadcrumb" ||
		result.Nodes[0].ID != canonical || result.Nodes[1].ID != canonical+"#article" || result.Nodes[2].ID != "https://example.test:8443/about#organization" {
		t.Fatalf("breadcrumb connection or existing graph identity changed: %+v", result.Nodes)
	}
	want := []breadcrumbItem{
		{"ListItem", 1, "Каталог", "https://example.test:8443/uk/library"},
		{"ListItem", 2, maliciousLabel, "https://example.test:8443/uk/library/tea%20&%20coffee"},
		{"ListItem", 3, "Visible article title", canonical},
	}
	if node := result.Nodes[3]; node.Type != "BreadcrumbList" || node.ID != canonical+"#breadcrumb" || !slices.Equal(node.ItemListElement, want) {
		t.Fatalf("unexpected breadcrumb node: %+v", node)
	}
	preview, err := PreviewHead(page)
	if err != nil || strings.Contains(string(preview), "application/ld+json") || strings.Contains(string(preview), "Каталог") {
		t.Fatalf("preview rendered the public trail: %s (%v)", preview, err)
	}
}

func TestHeadOmitsInvalidBreadcrumbChain(t *testing.T) {
	const canonical = "https://example.test/en/library/guide"
	ancestor := Breadcrumb{Name: "Library", URL: "https://example.test/en/library"}
	current := Breadcrumb{Name: "Guide", URL: canonical}
	for name, trail := range map[string][]Breadcrumb{
		"single":             {current},
		"different host":     {{Name: "Library", URL: "https://preview.example.test/en/library"}, current},
		"different scheme":   {{Name: "Library", URL: "http://example.test/en/library"}, current},
		"private query":      {{Name: "Library", URL: ancestor.URL + "?token=opaque"}, current},
		"fragment":           {{Name: "Library", URL: ancestor.URL + "#section"}, current},
		"credentials":        {{Name: "Library", URL: "https://credentials@example.test/en/library"}, current},
		"relative URL":       {{Name: "Library", URL: "/en/library"}, current},
		"invalid path":       {{Name: "Library", URL: "https://example.test/en/../library"}, current},
		"missing label":      {{URL: ancestor.URL}, current},
		"canonical ancestor": {current, current},
		"duplicate ancestor": {ancestor, ancestor, current},
		"wrong last page":    {ancestor, {Name: "Other", URL: "https://example.test/en/library/other"}},
	} {
		t.Run(name, func(t *testing.T) {
			page := Page{Title: "Guide", Canonical: canonical, Breadcrumbs: trail}
			fragment, err := Head(page)
			if err != nil || strings.Contains(string(fragment), "BreadcrumbList") || strings.Contains(string(fragment), "#breadcrumb") {
				t.Fatalf("rendered invalid breadcrumb chain: %s (%v)", fragment, err)
			}
		})
	}
}
