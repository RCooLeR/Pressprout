package rendering

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedPartialsEscapeForEachEntry(t *testing.T) {
	sources := map[string]string{
		"single-resource.html": `<a href="{{template "partials/value.html" .}}">Resource</a>`,
		"single.html":          `<p>{{template "partials/value.html" .}}</p>`,
	}
	partials := map[string]string{
		"value.html":  `{{template "partials/nested.html" .Content}}`,
		"nested.html": `{{.Title}}`,
	}
	r, err := LoadComposition(sources, partials, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"resource": `<a href="#ZgotmplZ">Resource</a>`,
		"book":     `<p>javascript:&lt;unsafe&gt;</p>`,
	} {
		var out bytes.Buffer
		if err := r.Render(&out, Page{TypeKey: key, Title: "javascript:<unsafe>"}); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("%s rendered %q, want %q", key, out.String(), want)
		}
	}
}

func TestSharedPartialsValidateTheirReferenceGraph(t *testing.T) {
	for _, test := range []struct {
		name, entry, message string
		partials             map[string]string
	}{
		{"missing entry call", `{{if false}}{{template "partials/missing.html" .}}{{end}}`, "missing shared partial", nil},
		{"missing nested call", "text", "missing shared partial", map[string]string{
			"a.html": `{{template "partials/missing.html" .}}`,
		}},
		{"cycle", "text", "shared partial recursion", map[string]string{
			"a.html": `{{template "partials/b.html" .}}`,
			"b.html": `{{template "partials/a.html" .}}`,
		}},
		{"defines another name", "text", "must define only its own template", map[string]string{
			"a.html": `{{define "other"}}text{{end}}`,
		}},
		{"entry shadows file", `{{define "partials/a.html"}}entry{{end}}`, "cannot replace shared partial", map[string]string{
			"a.html": "text",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := LoadComposition(map[string]string{"single.html": test.entry}, test.partials, nil); err == nil ||
				!strings.Contains(err.Error(), test.message) {
				t.Fatalf("expected %q, got %v", test.message, err)
			}
		})
	}
}

func TestSharedPartialsFromLocalDirectory(t *testing.T) {
	root := writeTheme(t, map[string]string{"single.html": `{{template "partials/heading.html" .Content}}`})
	dir := filepath.Join(root, "partials")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "heading.html"), []byte(`<h1>{{.Title}}</h1>`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := r.Render(&out, Page{Title: "Local example"}); err != nil || out.String() != "<h1>Local example</h1>" {
		t.Fatalf("rendered %q, %v", out.String(), err)
	}
}
