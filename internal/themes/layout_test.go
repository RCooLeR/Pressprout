package themes

import (
	"bytes"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestManagedArticleLayoutInheritance(t *testing.T) {
	repo := newTestRepository(t)
	parent, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                   `{"id":"layout-parent","version":"1.0.0","theme_api":"1.0.0","layouts":{"brief":"Brief","detail":"Detail"},"archive_pages":{"brief":{"namespace":"gallery","type":"picture","index_filter":"period"}}}`,
		"templates/layout-brief.html":  "parent brief",
		"templates/layout-detail.html": "parent detail",
		"templates/content-01900000-0000-7000-8000-0000000000ab.html": "parent stable ID",
	}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                   `{"id":"layout-child","version":"1.0.0","theme_api":"1.0.0","parent":{"id":"layout-parent","version":"1.0.0"},"layouts":{"brief":"Child label"}}`,
		"templates/layout-detail.html": "child detail",
		"templates/single-story.html":  "child type",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if child.Layouts["brief"] != "Child label" || child.Layouts["detail"] != "Detail" {
		t.Fatalf("wrong layout receipt: %v", child.Layouts)
	}
	r, err := repo.Load(child.Reference)
	if err != nil {
		t.Fatal(err)
	}
	binding, ok := r.ArchivePageBinding("brief")
	if !ok || binding != (rendering.ArchivePageBinding{Namespace: "gallery", Type: "picture", IndexFilter: "period"}) {
		t.Fatalf("archive binding did not survive installation and inheritance: %+v", binding)
	}
	id := uuid.MustParse("01900000-0000-7000-8000-0000000000ab")
	for _, tt := range []struct{ key, html, source string }{
		{"brief", "parent brief", "layout-parent@1.0.0/templates/layout-brief.html"},
		{"detail", "child detail", "layout-child@1.0.0/templates/layout-detail.html"},
		{"obsolete", "parent stable ID", "layout-parent@1.0.0/templates/content-01900000-0000-7000-8000-0000000000ab.html"},
	} {
		var html bytes.Buffer
		page := rendering.Page{ContentID: id, TypeKey: "story", LayoutKey: tt.key}
		if err := r.Render(&html, page); err != nil || html.String() != tt.html {
			t.Fatalf("layout %q: %s, %v", tt.key, &html, err)
		}
		if got := r.TemplateSource(r.ArticleTemplateName(id, page.TypeKey, page.LayoutKey, "")); got != tt.source {
			t.Errorf("layout %q source %q, want %q", tt.key, got, tt.source)
		}
	}
	old, err := repo.Load(parent.Reference)
	if err != nil || old.Layouts()[0].Label != "Brief" {
		t.Fatalf("parent release changed: %v", err)
	}
}

func TestManagedArticleLayoutMissingTemplate(t *testing.T) {
	repo := newTestRepository(t)
	dir := writePackage(t, map[string]string{
		"theme.json": `{"id":"missing-layout","version":"1.0.0","theme_api":"1.0.0","layouts":{"brief":"Brief"}}`,
	})
	if _, err := repo.Install(dir); err == nil {
		t.Fatal("installed a layout declaration without a template")
	}
}
