package rendering

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/seo"
)

func TestBreadcrumbsBuiltInAndPreview(t *testing.T) {
	renderer, err := LoadEntries(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !renderer.ArticleUsesBreadcrumbs(uuid.Nil, "page", "", "") {
		t.Fatal("built-in article should opt in")
	}
	page := Page{Locale: "uk-UA", Title: "Article", Breadcrumbs: []seo.Breadcrumb{
		{Name: "News <desk>", URL: "/uk/news?a=1&b=2"},
		{Name: "Current <page>", URL: "/must-not-be-linked"},
	}}
	var body strings.Builder
	if err := renderer.Render(&body, page); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		`<nav class="breadcrumbs" aria-label="Навігаційний шлях">`,
		"<ol>",
		`<li><a href="/uk/news?a=1&amp;b=2">News &lt;desk&gt;</a></li>`,
		`<li><span aria-current="page">Current &lt;page&gt;</span></li>`,
	} {
		if !strings.Contains(body.String(), expected) {
			t.Errorf("rendered page missing %q", expected)
		}
	}
	if strings.Count(body.String(), "<h1") != 1 || strings.Contains(body.String(), "/must-not-be-linked") {
		t.Error("breadcrumb markup should preserve the article heading and leave the current page unlinked")
	}
	body.Reset()
	page.Breadcrumbs = nil
	if err := renderer.Render(&body, page); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body.String(), `class="breadcrumbs"`) {
		t.Fatal("an empty preview trail should produce no breadcrumb navigation")
	}
}

func TestBreadcrumbsSelectedThemeEntry(t *testing.T) {
	id := uuid.New()
	entries := map[string]string{
		"single.html":       `<h1>{{.Content.Title}}</h1>{{define "unused"}}{{renderBreadcrumbs .Breadcrumbs .Locale}}{{end}}`,
		"layout-brief.html": `{{template "layout-body" .}}{{define "layout-body"}}<h1>{{.Content.Title}}</h1>{{template "partials/outer.html" .}}{{end}}`,
		contentFilename(id): `<h1>{{.Content.Title}}</h1>`,
	}
	partials := map[string]string{
		"outer.html":  `{{template "partials/inner.html" .}}`,
		"inner.html":  `{{with (renderBreadcrumbs .Breadcrumbs .Locale)}}{{.}}{{end}}`,
		"unused.html": `{{renderBreadcrumbs .Breadcrumbs .Locale}}`,
	}
	renderer, err := LoadLocalizedTheme(entries, partials, nil, "", nil, ThemeOptions{
		Owners:        map[string]string{"layout-brief.html": "child@1.0.0"},
		PartialOwners: map[string]string{"outer.html": "child@1.0.0", "inner.html": "parent@1.0.0"},
		Layouts:       map[string]string{"brief": "Brief"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if renderer.ArticleUsesBreadcrumbs(id, "page", "", "") || renderer.ArticleUsesBreadcrumbs(uuid.Nil, "page", "", "") {
		t.Fatal("an unused helper should not opt in a legacy or resource entry")
	}
	if !renderer.ArticleUsesBreadcrumbs(id, "page", "brief", "") {
		t.Fatal("a declared layout should opt in through reachable nested partials")
	}
	var body strings.Builder
	page := Page{LayoutKey: "brief", Locale: "sw", Title: "Article", Breadcrumbs: []seo.Breadcrumb{{Name: "Article"}}}
	if err := renderer.Render(&body, page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), `aria-label="Breadcrumbs"`) {
		t.Fatal("breadcrumb navigation should use English for an unsupported locale")
	}
}
