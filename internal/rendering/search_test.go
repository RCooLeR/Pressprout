package rendering

import (
	"bytes"
	"strings"
	"testing"
)

func TestSearchLanguagePresentationAndCustomTemplate(t *testing.T) {
	page := SearchPage{Locale: "en", Title: "Search", Submitted: true, AllLanguagesAvailable: true, AllLanguages: true, AllLanguagesLabel: "Include other site languages", PartialLanguagesLabel: "Some indexes are unready", Items: []SearchItem{{ArchiveItem: ArchiveItem{Title: "العربية <unsafe>", URL: "/ar/guide", Excerpt: "<script>"}, Locale: "ar", LanguageLabel: "Arabic"}}}
	renderer, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = renderer.RenderSearch(&out, page); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`name="scope" value="all" checked`, `lang="ar" dir="rtl"`, `hreflang="ar"`, `Arabic`, `&lt;unsafe&gt;`, `&lt;script&gt;`, `role="status"`} {
		if !strings.Contains(out.String(), part) {
			t.Fatalf("missing language presentation %q", part)
		}
	}
	// Existing custom search templates can still use the archive fields directly.
	renderer, err = LoadEntries(map[string]string{"search.html": `{{with .Search}}{{range .Items}}<a href="{{.URL}}">{{.Title}}</a><p>{{.Excerpt}}</p>{{end}}{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = renderer.RenderSearch(&out, page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `href="/ar/guide"`) || !strings.Contains(out.String(), "&lt;unsafe&gt;") {
		t.Fatal("custom search lost existing archive fields or escaping")
	}
}
