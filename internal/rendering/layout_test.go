package rendering

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestArticleLayoutHierarchy(t *testing.T) {
	id := uuid.MustParse("01900000-0000-7000-8000-0000000000ab")
	overrides := map[string]string{
		"layout-brief.html":   "brief",
		"layout-another.html": "another",
		"layout-secret.html":  "undeclared",
		contentFilename(id):   "content ID",
		"single-story.html":   "type",
		"single.html":         "single",
		"index.html":          "index",
	}
	declarations := map[string]string{"brief": "Короткий огляд", "another": "Another"}
	r, err := LoadLocalizedCompositionWithLayouts(overrides, nil, nil, "", nil, nil, declarations)
	if err != nil {
		t.Fatal(err)
	}
	catalog := r.Layouts()
	if want := []Layout{{"another", "Another"}, {"brief", "Короткий огляд"}}; !reflect.DeepEqual(catalog, want) {
		t.Fatalf("layout catalog %v, want %v", catalog, want)
	}
	catalog[1].Label = "changed"
	declarations["brief"] = "changed at input"
	if got := r.Layouts()[1].Label; got != "Короткий огляд" {
		t.Errorf("layout catalog changed: %q", got)
	}
	tests := []struct {
		id                          uuid.UUID
		key, layout, filename, text string
	}{
		{id, "story", "brief", "layout-brief.html", "brief"},
		{id, "story", "secret", contentFilename(id), "content ID"},
		{id, "story", "removed", contentFilename(id), "content ID"},
		{uuid.Nil, "story", "removed", "single-story.html", "type"},
		{uuid.Nil, "unknown", "", "single.html", "single"},
	}
	for _, tt := range tests {
		for _, locale := range []string{"en", "uk"} {
			var html bytes.Buffer
			if err := r.Render(&html, Page{ContentID: tt.id, TypeKey: tt.key, LayoutKey: tt.layout, Locale: locale}); err != nil || html.String() != tt.text {
				t.Errorf("render %q/%q: %q, %v", tt.key, tt.layout, &html, err)
			}
		}
		if got := r.ArticleTemplateName(tt.id, tt.key, tt.layout, ""); got != tt.filename {
			t.Errorf("selected %q, want %q", got, tt.filename)
		}
	}
	if got := r.TemplateName("story"); got != "single-story.html" {
		t.Errorf("legacy TemplateName selected %q", got)
	}
	index, err := LoadEntries(map[string]string{"index.html": "index"}, nil)
	if err != nil || index.ArticleTemplateName(id, "story", "brief", "") != "index.html" {
		t.Fatalf("index fallback: %v", err)
	}
	builtin, err := LoadEntries(nil, nil)
	if err != nil || builtin.ArticleTemplateName(id, "story", "brief", "") != "default.html" {
		t.Fatalf("built-in fallback: %v", err)
	}
}

func TestArticleLayoutValidationAndLocalManifest(t *testing.T) {
	for _, name := range []string{
		"content-00000000-0000-0000-0000-000000000000.html",
		"content-01900000-0000-7000-8000-0000000000AB.html",
		"content-019000000000700080000000000000ab.html",
		"layout-.html", "layout-Brief.html", "layout-../brief.html", "layout-two--words.html",
		"layout-two_words.html", "layout-trailing-.html", "layout-" + strings.Repeat("a", 65) + ".html",
	} {
		if IsEntryName(name) {
			t.Errorf("accepted invalid article entry %q", name)
		}
	}
	if !IsEntryName("layout-"+strings.Repeat("a", 64)+".html") || !IsEntryName("layout-a1-b2.html") {
		t.Error("valid layout filename was rejected")
	}
	for _, declarations := range []map[string]string{
		{"missing": "Missing template"}, {"../brief": "Path"}, {"brief": ""}, {"brief": " leading"},
		{"brief": "new\nline"}, {"brief": "direction\u202e"}, {"brief": strings.Repeat("a", 121)},
	} {
		_, err := LoadLocalizedCompositionWithLayouts(map[string]string{"layout-brief.html": "brief"}, nil, nil, "", nil, nil, declarations)
		if err == nil {
			t.Errorf("accepted invalid declaration %#v", declarations)
		}
	}
	dir := writeTheme(t, map[string]string{"layout-brief.html": "local brief", "single.html": "local single"})
	r, err := Load(dir)
	if err != nil || r.ArticleTemplateName(uuid.Nil, "", "brief", "") != "single.html" {
		t.Fatalf("local directory without declarations: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"other_metadata":true,"layouts":{"brief":"Local brief"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.TemplateSource(r.ArticleTemplateName(uuid.Nil, "", "brief", "")); got != "templates/layout-brief.html" {
		t.Errorf("local layout provenance: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"layouts":{"brief":"One","brief":"Two"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("accepted duplicate local layout declaration")
	}
}
