package rendering

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestManagedArchiveHeadIncludesLocalizedURLs(t *testing.T) {
	r, err := LoadEntries(map[string]string{"archive.html": `<head>{{.Head}}</head><header>{{.SiteTitle}} · {{.Tagline}}</header><nav>{{range .Archive.Translations}}<a href="{{.URL}}" lang="{{.Locale}}">{{.Label}}</a>{{end}}</nav>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	page := ArchivePage{Locale: "en", Title: "Coffee & tea", CanonicalURL: "https://example.org/en/tag/coffee",
		SiteTitle: "Field & <Edition>", Tagline: "Published stories", SiteURL: "https://example.org/", Translations: []ArchiveTranslation{
			{Locale: "en", URL: "https://example.org/en/tag/coffee", Label: "Coffee & tea"},
			{Locale: "uk", URL: "https://example.org/uk/tag/kava", Label: "Кава <та чай>"},
		}}
	if err := r.RenderArchive(&out, page); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, want := range []string{`<head><title>Coffee &amp; tea</title>`, `rel="canonical" href="https://example.org/en/tag/coffee"`,
		`<meta property="og:site_name" content="Field &amp; &lt;Edition&gt;">`, `<header>Field &amp; &lt;Edition&gt; · Published stories</header>`,
		`rel="alternate" hreflang="uk" href="https://example.org/uk/tag/kava"`, `lang="uk">Кава &lt;та чай&gt;</a>`} {
		if !strings.Contains(body, want) {
			t.Fatalf("managed archive missing %q in %s", want, body)
		}
	}
	// Theme activation should catch a misspelled field even if it appears
	// only inside the loop for translated taxonomy archives.
	if _, err := LoadEntries(map[string]string{"taxonomy-tag.html": `{{range .Archive.Translations}}{{.MissingLabel}}{{end}}`}, nil); err == nil {
		t.Fatal("managed theme accepted an invalid translation field")
	}
}

func TestTemplateSourcesAreRelative(t *testing.T) {
	r, err := Load(writeTheme(t, map[string]string{"single.html": "local"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.TemplateSource(r.TemplateName("article")); got != "templates/single.html" {
		t.Errorf("local label = %q", got)
	}
	if got := r.TemplateSource(r.ArchiveTemplateName(ArchivePage{})); got != "builtin/default-archive.html" {
		t.Errorf("built-in archive label = %q", got)
	}
	if got := r.TemplateSource("default.html"); got != "builtin/default.html" {
		t.Errorf("built-in article label = %q", got)
	}
	if got := r.TemplateSource("../unknown.html"); got != "" {
		t.Errorf("unknown template label = %q", got)
	}
	entries := map[string]string{"archive.html": "managed"}
	owners := map[string]string{"archive.html": "studio.parent@1.0.1"}
	managed, err := LoadLocalizedCompositionWithOwners(entries, nil, nil, "", nil, owners)
	if err != nil {
		t.Fatal(err)
	}
	owners["archive.html"] = "C:/internal/private"
	if got := managed.TemplateSource("archive.html"); got != "studio.parent@1.0.1/templates/archive.html" {
		t.Errorf("managed label changed after loading: %q", got)
	}
	if _, err := LoadLocalizedCompositionWithOwners(entries, nil, nil, "", nil, owners); err == nil {
		t.Fatal("accepted a path as an entry owner")
	}
}

func TestArchiveTemplateSelectionAndEscaping(t *testing.T) {
	r, err := LoadComposition(map[string]string{
		"index.html":                   `{{if .Archive}}archive{{else}}article{{end}}:{{template "partials/title.html" .}}`,
		"archive.html":                 `{{template "partials/title.html" .}}`,
		"taxonomy-category.html":       `{{.Archive.TermSlug}}`,
		"taxonomy-category-trail.html": `{{range .Archive.Items}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`,
	}, map[string]string{"title.html": `{{.Content.Title}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ kind, slug, name string }{
		{"category", "trail", "taxonomy-category-trail.html"},
		{"category", "камінь", "taxonomy-category.html"},
		{"category", "../trail", "taxonomy-category.html"},
		{"tag", "trail", "archive.html"},
		{"category/invalid", "trail", "archive.html"},
		{"", "", "archive.html"},
	}
	for _, tt := range tests {
		if name := r.ArchiveTemplateName(ArchivePage{Taxonomy: tt.kind, TermSlug: tt.slug}); name != tt.name {
			t.Errorf("kind %q slug %q selected %q, want %q", tt.kind, tt.slug, name, tt.name)
		}
	}
	var out bytes.Buffer
	err = r.RenderArchive(&out, ArchivePage{Taxonomy: "category", TermSlug: "trail", Items: []ArchiveItem{
		{Title: "<script>", URL: "javascript:alert(1)"},
		{Title: "rock & roll", URL: "https://example.com/trail?a=1&b=2"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="#ZgotmplZ">&lt;script&gt;`, `?a=1&amp;b=2">rock &amp; roll`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("archive missing %q: %s", want, &out)
		}
	}

	index, err := LoadEntries(map[string]string{"index.html": `{{if .Archive}}archive:{{else}}article:{{end}}{{.Content.Title}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := index.RenderArchive(&out, ArchivePage{Title: "Trail news", Taxonomy: "tag", TermSlug: "trail"}); err != nil || out.String() != "archive:Trail news" {
		t.Fatalf("archive index: %s, %v", &out, err)
	}
	out.Reset()
	if err := index.Render(&out, Page{Title: "Trail report"}); err != nil || out.String() != "article:Trail report" {
		t.Fatalf("article index: %s, %v", &out, err)
	}
}

func TestArchiveEntryValidationAndBuiltin(t *testing.T) {
	for name, source := range map[string]string{
		"archive.html":             `{{with .Archive.Items}}{{range .}}{{.PrivateBody}}{{end}}{{end}}`,
		"taxonomy-tag-sample.html": `{{if not .Archive.Items}}{{.PrivateValue}}{{end}}`,
		"index.html":               `{{if .Archive}}{{.Content.Title}}{{else}}{{.Content.Secret}}{{end}}`,
	} {
		if _, err := LoadEntries(map[string]string{name: source}, nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("entry %q must fail validation, got %v", name, err)
		}
	}
	for _, name := range []string{"taxonomy-category-.html", "taxonomy-topic-news.html", "taxonomy-tag-../escape.html", "taxonomy-tag-камінь.html"} {
		if IsEntryName(name) {
			t.Errorf("accepted unsupported entry %q", name)
		}
	}
	r, err := LoadEntries(map[string]string{"single.html": "articles only"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := ArchivePage{Locale: "uk", Title: "Свіжі статті", CanonicalURL: "https://example.com/uk/archive",
		RSS: "https://example.com/uk/rss", Atom: "https://example.com/uk/atom",
		Next: "https://example.com/uk/archive?after=cursor", NextLabel: "Попередні", EmptyLabel: "Поки що немає статей"}
	var out bytes.Buffer
	if name := r.ArchiveTemplateName(p); name != "default-archive.html" {
		t.Fatalf("default archive selected %q", name)
	}
	if err := r.RenderArchive(&out, p); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`lang="uk"`, `rel="canonical" href="https://example.com/uk/archive"`,
		`type="application/rss+xml"`, `type="application/atom+xml"`, `rel="next"`, p.Title, p.EmptyLabel, p.NextLabel} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("built-in archive missing %q", want)
		}
	}
	large, err := LoadEntries(map[string]string{"archive.html": `{{range .Archive.Items}}{{.Title}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := large.RenderArchive(io.Discard, ArchivePage{Items: []ArchiveItem{{Title: strings.Repeat("a", maxPageBytes+1)}}}); err == nil {
		t.Fatal("oversized archive output was accepted")
	}
}

func TestLegacyArticleIndexUsesArchiveFallback(t *testing.T) {
	legacy := `{{with index .Content.Blocks 0}}{{.Text}}{{end}}`
	r, err := LoadEntries(map[string]string{"index.html": legacy}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := r.Render(&out, Page{Body: []byte(`[{"type":"paragraph","text":"legacy article"}]`)}); err != nil || out.String() != "legacy article" {
		t.Fatalf("legacy article index: %q, %v", &out, err)
	}
	page := ArchivePage{Locale: "en", Title: "All articles"}
	if got := r.ArchiveTemplateName(page); got != "default-archive.html" {
		t.Fatalf("archive selected incompatible index: %q", got)
	}
	out.Reset()
	if err := r.RenderArchive(&out, page); err != nil || !strings.Contains(out.String(), "<h1>All articles</h1>") {
		t.Fatalf("built-in archive: %q, %v", &out, err)
	}
	out.Reset()
	if err := r.RenderNotFound(&out, "en", builtinmodules.Set{}); err != nil || !strings.Contains(out.String(), "<h1>Page not found</h1>") {
		t.Fatalf("built-in missing page: %q, %v", &out, err)
	}

	populatedOnlyError := `{{with .Archive}}{{range .Items}}{{.Missing}}{{end}}{{else}}{{.Content.Title}}{{end}}`
	r, err = LoadEntries(map[string]string{"index.html": populatedOnlyError}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.ArchiveTemplateName(page); got != "default-archive.html" {
		t.Errorf("populated archive selected incompatible index: %q", got)
	}
}

func TestTypeArchiveSelection(t *testing.T) {
	r, err := LoadEntries(map[string]string{
		"archive-Field_guide.html": `{{.Archive.Namespace}}/{{.Archive.TypeKey}}`,
		"archive.html":             "archive",
		"taxonomy-category.html":   "taxonomy",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"library", "fieldwork"} {
		page := ArchivePage{Namespace: namespace, TypeKey: "Field_guide"}
		var out bytes.Buffer
		if name := r.ArchiveTemplateName(page); name != "archive-Field_guide.html" {
			t.Errorf("type archive selected %q", name)
		}
		if err := r.RenderArchive(&out, page); err != nil || out.String() != namespace+"/Field_guide" {
			t.Errorf("type archive namespace lost: %s, %v", &out, err)
		}
		page.Taxonomy, page.TermSlug = "category", "trails"
		if name := r.ArchiveTemplateName(page); name != "taxonomy-category.html" {
			t.Errorf("taxonomy should precede type archive, got %q", name)
		}
	}
	if name := r.ArchiveTemplateName(ArchivePage{TypeKey: "../Field_guide"}); name != "archive.html" {
		t.Errorf("invalid type key selected %q", name)
	}
	if IsEntryName("archive-.html") || IsEntryName("archive-../escape.html") {
		t.Fatal("accepted invalid type archive filename")
	}
	if _, err := LoadEntries(map[string]string{"archive-Field_guide.html": `{{if eq .Archive.TypeKey "Field_guide"}}{{.Archive.Private}}{{end}}`}, nil); err == nil {
		t.Fatal("typed archive validation did not exercise the named key")
	}
}
