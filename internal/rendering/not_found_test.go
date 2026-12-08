package rendering

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestNotFoundTemplateSelection(t *testing.T) {
	const builtin = "default-404.html"
	const index = `{{if .NotFound}}index:{{.NotFound.Title}}{{else}}{{.Content.Title}}{{end}}`
	const legacyIndex = `{{if not .Archive}}{{if not .Content.Revision}}{{index .Content.Blocks 0}}{{end}}{{end}}`
	const dedicated = `{{.NotFound.Locale}}:{{.NotFound.Title}}:{{.Content.Title}}|{{.CanonicalURL}}`
	tests := []struct {
		label, filename, marker string
		entries                 map[string]string
	}{
		{"built-in", builtin, `<h1>Сторінку не знайдено</h1>`, nil},
		{"index", "index.html", "index:Сторінку не знайдено", map[string]string{"index.html": index}},
		{"incompatible index", builtin, `<h1>Сторінку не знайдено</h1>`, map[string]string{"index.html": legacyIndex}},
		{"dedicated", "404.html", "uk-UA:Сторінку не знайдено:Сторінку не знайдено|", map[string]string{"404.html": dedicated, "index.html": index}},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			r, err := LoadEntries(tt.entries, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.NotFoundTemplateName(); got != tt.filename {
				t.Fatalf("selected %q, want %q", got, tt.filename)
			}
			prefix := "templates/"
			if tt.filename == builtin {
				prefix = "builtin/"
			}
			if source := r.TemplateSource(r.NotFoundTemplateName()); source != prefix+tt.filename {
				t.Errorf("unexpected template source %q", source)
			}
			var html bytes.Buffer
			if err := r.RenderNotFound(&html, "uk-UA", builtinmodules.Set{}); err != nil || !strings.Contains(html.String(), tt.marker) {
				t.Fatalf("rendered %s, want %q: %v", &html, tt.marker, err)
			}
			if tt.filename == builtin && !strings.Contains(html.String(), `lang="uk-UA"`) {
				t.Errorf("built-in omitted the locale: %s", &html)
			}
		})
	}
}

func TestNotFoundModelAndValidation(t *testing.T) {
	r, err := LoadEntries(map[string]string{
		"404.html":   `{{.Locale}}|{{.NotFound.Title}}|{{.CanonicalURL}}`,
		"index.html": `{{if .NotFound}}unexpected{{else}}{{.Content.Title}}{{end}}`,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var html bytes.Buffer
	if err := r.RenderNotFound(&html, `"><script>`, builtinmodules.Set{}); err != nil || html.String() != "en|Page not found|" {
		t.Fatalf("invalid locale was not sanitized: %q, %v", &html, err)
	}
	html.Reset()
	if err := r.Render(&html, Page{Title: "article"}); err != nil || html.String() != "article" {
		t.Fatalf("article unexpectedly received the missing-page model: %q, %v", &html, err)
	}
	html.Reset()
	if err := r.RenderArchive(&html, ArchivePage{Title: "archive"}); err != nil || html.String() != "archive" {
		t.Fatalf("archive unexpectedly received the missing-page model: %q, %v", &html, err)
	}
	if _, err := LoadEntries(map[string]string{"404.html": `{{if eq .Locale "uk"}}{{.NotFound.RawPath}}{{end}}`}, nil); err == nil || !strings.Contains(err.Error(), "404.html") {
		t.Fatalf("expected validation failure for unknown field, got %v", err)
	}
	if err := r.RenderNotFound(io.Discard, "en", builtinmodules.Set{}); err != nil {
		t.Fatal(err)
	}
}
