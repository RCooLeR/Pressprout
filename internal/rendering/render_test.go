package rendering

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

func TestOrderedAuthorCredits(t *testing.T) {
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range []string{"Alex <J>\nAda", "Ada\nAlex <J>"} {
		var html bytes.Buffer
		if err := renderer.Render(&html, Page{Title: "Feature", Locale: "en", Fields: article.ThemeFields{
			"author_credits": {Kind: "text", State: "scalar", Value: names},
		}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(html.String(), `<p class="byline">`+strings.ReplaceAll(names, "<J>", "&lt;J&gt;")+"</p>") {
			t.Fatal("lost credit order or escaping")
		}
	}
}

func TestDefaultPage(t *testing.T) {
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	page := Page{
		Title:        "<script>alert(1)</script>",
		Locale:       "uk",
		CanonicalURL: "https://example.com/uk/article?a=1&b=2",
		TypeKey:      "resource",
		Revision:     3,
		Body: []byte(`[
			{"type":"heading","text":"Вступ"},
			{"type":"paragraph","text":"<b>plain text</b>","private":"hidden-field"},
			{"type":"embed","text":"unknown-block"},
			{"type":"heading","text":{"value":"invalid-text"}},
			{"Type":"heading","text":"invalid-type"},
			"opaque-value"
		]`),
	}
	var buf bytes.Buffer
	if err := renderer.Render(&buf, page); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`<html lang="uk">`,
		`<link rel="canonical" href="https://example.com/uk/article?a=1&amp;b=2">`,
		"<title>&lt;script&gt;alert(1)&lt;/script&gt;</title>",
		"<h1>&lt;script&gt;alert(1)&lt;/script&gt;</h1>",
		"<h2>Вступ</h2>",
		"<p>&lt;b&gt;plain text&lt;/b&gt;</p>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("expected %q in %s", want, html)
		}
	}
	for _, unwanted := range []string{
		"<script>", "<b>", "hidden-field", "unknown-block", "invalid-text", "invalid-type", "opaque-value",
	} {
		if strings.Contains(html, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, html)
		}
	}
}

func TestLegacyBodyRetainsPage(t *testing.T) {
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"private":"opaque-value"}`, `["opaque-value"]`, `["opaque-value"`} {
		var buf bytes.Buffer
		if err := renderer.Render(&buf, Page{Title: "Title", Body: []byte(body)}); err != nil {
			t.Fatal(err)
		}
		html := buf.String()
		if !strings.Contains(html, "<h1>Title</h1>") || strings.Contains(html, "opaque-value") {
			t.Errorf("unexpected result for %s: %s", body, html)
		}
	}
}

func TestVersionedRichTextPage(t *testing.T) {
	r, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ab080-0000-7000-8000-000000000001","type":"core.heading","version":1,"attrs":{"level":3,"text":"Heading"}},
		{"id":"019ab080-0000-7000-8000-000000000002","type":"core.rich-text","version":1,"attrs":{"document":{
			"type":"doc","content":[{"type":"paragraph","content":[
				{"type":"text","text":"<script>","marks":[{"type":"bold"},{"type":"italic"},{"type":"link","attrs":{"href":"/en/page?a=1&b=2"}}]},
				{"type":"hardBreak"},{"type":"text","text":"code()","marks":[{"type":"code"}]}
			]}]
		}}},
		{"id":"019ab080-0000-7000-8000-000000000003","type":"plugin.widget","version":1,"attrs":{"text":"unknown-widget"}}
		,{"id":"019ab080-0000-7000-8000-000000000004","type":"core.rich-text","version":1,
		  "attrs":{"blockquote":true,"document":{"type":"doc","content":[
		    {"type":"paragraph","content":[{"type":"text","text":"Quoted first line","marks":[{"type":"bold"}]}]},
		    {"type":"paragraph","content":[{"type":"text","text":"Second line"}]}]}}}
		,{"id":"019ab080-0000-7000-8000-000000000005","type":"core.heading","version":2,
		  "attrs":{"level":4,"document":{"type":"doc","content":[{"type":"paragraph","content":[
			{"type":"text","text":"H","marks":[{"type":"italic"},{"type":"link","attrs":{"href":"/find","target":"_blank"}}]},
			{"type":"text","text":"2","marks":[{"type":"subscript"},{"type":"link","attrs":{"href":"/find","target":"_blank"}}]},
			{"type":"text","text":"O","marks":[{"type":"link","attrs":{"href":"/find","target":"_blank"}}]},
			{"type":"hardBreak"},
			{"type":"text","text":"& x"},
			{"type":"text","text":"3","marks":[{"type":"superscript"}]}
		  ]}]}}}
	]}`)
	var buf bytes.Buffer
	if err := r.Render(&buf, Page{Body: body}); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`<h3 id="019ab080-0000-7000-8000-000000000001">Heading</h3>`,
		`<h4 id="019ab080-0000-7000-8000-000000000005"><a href="/find" target="_blank" rel="noopener"><em>H</em><sub>2</sub>O</a><br>&amp; x<sup>3</sup></h4>`,
		`<p><a href="/en/page?a=1&amp;b=2"><strong><em>&lt;script&gt;</em></strong></a><br><code>code()</code></p>`,
		`<blockquote id="019ab080-0000-7000-8000-000000000004"><p><strong>Quoted first line</strong></p><p>Second line</p></blockquote>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
	if strings.Contains(html, "unknown-widget") || strings.Contains(html, "<script>") {
		t.Fatalf("rendered unsafe markup or an unknown block: %s", html)
	}
	if got := prepareBlocks(bytes.Replace(body, []byte("/en/page?a=1&b=2"), []byte("javascript:alert(1)"), 1)); len(got) != 0 {
		t.Errorf("rendered a document with a disallowed URL: %v", got)
	}
}

func TestThemeSelection(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		files map[string]string
		want  string
	}{
		{
			name: "type override",
			key:  "field_guide",
			files: map[string]string{
				"single-field_guide.html": `{{define "content"}}resource{{end}}{{template "content" .}} {{.Content.Revision}} {{.Content.Title}}`,
				"single.html":             `{{define "content"}}single{{end}}{{template "content" .}}`,
				"index.html":              "index",
			},
			want: "resource 7 &lt;title&gt;",
		},
		{
			name:  "generic single for an unsafe type key",
			key:   "../escape",
			files: map[string]string{"single.html": "single", "index.html": "index"},
			want:  "single",
		},
		{
			name:  "index",
			key:   "page",
			files: map[string]string{"single-other.html": "type", "index.html": "index"},
			want:  "index",
		},
		{
			name:  "built-in fallback",
			key:   "page",
			files: map[string]string{"archive.html": "unsupported"},
			want:  "<h1>&lt;title&gt;</h1>",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Load(writeTheme(t, tt.files))
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := r.Render(&buf, Page{TypeKey: tt.key, Revision: 7, Title: "<title>"}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(buf.String(), tt.want) {
				t.Errorf("expected %q in %s", tt.want, &buf)
			}
		})
	}
}

func TestLoadRejectsInvalidTemplate(t *testing.T) {
	for _, source := range []string{
		"{{if .Content.Title}}",
		"{{.Content.Body}}",
		"{{template \"missing\" .}}",
		`<a href="{{.CanonicalURL}}`,
		strings.Repeat("x", maxTemplateBytes+1),
	} {
		r, err := Load(writeTheme(t, map[string]string{"single-resource.html": source}))
		if err == nil || r != nil || !strings.Contains(err.Error(), "single-resource.html") {
			t.Errorf("expected a load failure naming single-resource.html, got %v", err)
		}
	}
}

func TestLoadBoundsDirectory(t *testing.T) {
	files := make(map[string]string, maxThemeEntries+1)
	for i := 0; i <= maxThemeEntries; i++ {
		files[fmt.Sprintf("single-type%d.html", i)] = "type"
	}
	if r, err := Load(writeTheme(t, files)); err == nil || r != nil {
		t.Fatalf("expected a load failure, got %v", err)
	}
}

func TestLoadRejectsEntryOutsideTemplateDirectory(t *testing.T) {
	dir := writeTheme(t, nil)
	outside := filepath.Join(dir, "outside.html")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "templates", "single.html")
	if err := os.Symlink(filepath.Join("..", "outside.html"), entry); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if r, err := Load(dir); err == nil || r != nil {
		t.Fatalf("expected a load failure for a symlink outside templates, got %v", err)
	}
}

func TestThemeSnapshot(t *testing.T) {
	dir := writeTheme(t, map[string]string{"single.html": "original"})
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "templates", "single.html")
	if err := os.WriteFile(name, []byte("updated"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := r.Render(&buf, Page{}); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "original" {
		t.Errorf("expected the loaded template, got %q", buf.String())
	}
}

func TestRenderBoundsPageSize(t *testing.T) {
	r, err := Load(writeTheme(t, map[string]string{"single.html": `{{.Content.Title}}{{.Content.Title}}`}))
	if err != nil {
		t.Fatal(err)
	}
	err = r.Render(io.Discard, Page{Title: strings.Repeat("x", maxPageBytes/2+1)})
	if err == nil || !strings.Contains(err.Error(), "rendered page exceeds") {
		t.Fatalf("expected a page size failure, got %v", err)
	}
}

func TestDefaultPageEscapesFullBody(t *testing.T) {
	r, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	const prefix, suffix = `[{"type":"paragraph","text":"`, `"}]`
	count := (2 << 20) - len(prefix) - len(suffix)
	body := []byte(prefix + strings.Repeat("'", count) + suffix)
	var page bytes.Buffer
	if err := r.Render(&page, Page{Body: body}); err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(page.Bytes(), []byte("&#39;")); got != count {
		t.Fatalf("escaped %d of %d apostrophes", got, count)
	}
}

func TestBlockArrayWithInvalidSuffix(t *testing.T) {
	for _, body := range []string{
		`[{"type":"heading","text":"Partial"}`,
		`[{"type":"heading","text":"Partial"}] {}`,
		`[{"type":"heading","text":"Partial"},]`,
	} {
		if got := prepareBlocks([]byte(body)); len(got) != 0 {
			t.Errorf("rendered a partial document: %v", got)
		}
	}
}

func writeTheme(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	templates := filepath.Join(dir, "templates")
	if err := os.Mkdir(templates, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(templates, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDefaultPageDirection(t *testing.T) {
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"ar", "fa", "he"} {
		var page bytes.Buffer
		if err := renderer.Render(&page, Page{Locale: locale, Title: "Title"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(page.String(), `<html lang="`+locale+`" dir="rtl">`) {
			t.Errorf("%s page lacks RTL document direction", locale)
		}
	}
}
