package rendering

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/i18n"
)

func TestLocalizedTemplatesCheckCallsAndEscapeText(t *testing.T) {
	catalogs := make(i18n.Catalogs)
	if err := catalogs.Overlay("en.json", []byte(`{"example.greeting":"<b>{0}</b>"}`)); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		`{{if eq .Locale "uk"}}{{t .Locale "example.missing"}}{{end}}`,
		`{{if eq .Locale "uk"}}{{t .Locale "example.greeting"}}{{end}}`,
		`{{t .Locale .Content.Title}}`,
	} {
		if _, err := LoadLocalizedComposition(map[string]string{"single.html": source}, nil, nil, "en", catalogs); err == nil {
			t.Errorf("invalid translation call compiled: %s", source)
		}
	}
	renderer, err := LoadLocalizedComposition(map[string]string{"single.html": `{{template "partials/welcome.html" .}}`},
		map[string]string{"welcome.html": `{{.Content.Title | t .Locale "example.greeting"}}`}, nil, "en", catalogs)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	for entry, want := range map[string][]string{
		"single.html": {"en"}, defaultArchiveEntryName: {"uk", "en"}, notFoundBuiltinName: nil,
	} {
		if got := renderer.CatalogLocales(entry, "uk-UA"); !slices.Equal(got, want) {
			t.Errorf("catalogs for %s = %v, want %v", entry, got, want)
		}
	}
	if err := renderer.Render(&output, Page{Locale: "en-GB", Title: "<script>"}); err != nil ||
		!strings.Contains(output.String(), "&lt;b&gt;&lt;script&gt;&lt;/b&gt;") {
		t.Fatalf("translation interpolated unescaped HTML: %q, %v", output.String(), err)
	}
}
