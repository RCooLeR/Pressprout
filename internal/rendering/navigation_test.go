package rendering

import (
	"bytes"
	"strings"
	"testing"

	articlecontent "github.com/RCooLeR/Pressprout/internal/content"
)

func TestBuiltinNavigationEscapesNestedLinks(t *testing.T) {
	r, err := LoadEntries(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	menu := []articlecontent.NavigationLink{{
		Label: "North & South", URL: "https://example.com/uk/guide?x=1&y=2",
		Children: []articlecontent.NavigationLink{{Label: "<script>", URL: "javascript:alert(1)"}},
	}, {
		Label: "Routes & More", Group: true, Class: "menu-group",
		Children: []articlecontent.NavigationLink{{Label: "Map", URL: "#", NewTab: true, Rel: "nofollow friend", Title: `Visit "the map"`, Class: "menu-cta is-new"}},
	}}
	for _, entry := range []string{r.TemplateName(""), r.ArchiveTemplateName(ArchivePage{})} {
		if got := r.NavigationMenu(entry); got != "primary" {
			t.Errorf("built-in entry %q requested %q", entry, got)
		}
	}
	if r.NavigationMenu(r.NotFoundTemplateName()) != "" {
		t.Fatal("built-in missing page should not request a menu")
	}
	var article, archive bytes.Buffer
	if err := r.Render(&article, Page{Locale: "uk-UA", Navigation: menu}); err != nil {
		t.Fatal(err)
	}
	if err := r.RenderArchive(&archive, ArchivePage{Locale: "uk-UA", Navigation: menu}); err != nil {
		t.Fatal(err)
	}
	for _, html := range []string{article.String(), archive.String()} {
		for _, part := range []string{`aria-label="Основна навігація"`, `?x=1&amp;y=2">North &amp; South</a>`, `<ul>`, `href="#ZgotmplZ">&lt;script&gt;</a>`,
			`<li class="menu-group"><span>Routes &amp; More</span>`, `<li class="menu-cta is-new"><a href="#" target="_blank" rel="nofollow friend noopener" title="Visit &#34;the map&#34;"`} {
			if !strings.Contains(html, part) {
				t.Errorf("built-in navigation omitted %q", part)
			}
		}
	}
}

func TestCustomNavigationOnlyForOptedInTemplates(t *testing.T) {
	entries := map[string]string{
		"single-resource.html": `{{range .Navigation}}{{.Label}}{{end}}`,
		"single.html":          `{{range .Navigation}}{{.Label}}{{end}}`,
		"archive.html":         `{{range .Archive.Navigation}}{{.Label}}{{end}}`,
	}
	options := ThemeOptions{Navigation: map[string]string{"single-resource.html": "trail-menu", "archive.html": ""}}
	r, err := LoadLocalizedTheme(entries, nil, nil, "", nil, options)
	if err != nil {
		t.Fatal(err)
	}
	options.Navigation["single-resource.html"] = "changed"
	if got := r.NavigationMenu(r.TemplateName("resource")); got != "trail-menu" {
		t.Fatalf("compiled menu mutated with the input: %q", got)
	}
	menu := []articlecontent.NavigationLink{{Label: "Trail information", URL: "https://example.com/trail"}}
	var html bytes.Buffer
	if err := r.Render(&html, Page{TypeKey: "resource", Navigation: menu}); err != nil || html.String() != menu[0].Label {
		t.Fatalf("resource menu: %q, %v", &html, err)
	}
	html.Reset()
	if err := r.Render(&html, Page{TypeKey: "book", Navigation: menu}); err != nil || html.Len() != 0 {
		t.Fatalf("non-opted-in article got navigation: %q, %v", &html, err)
	}
	if err := r.RenderArchive(&html, ArchivePage{Navigation: menu}); err != nil || html.Len() != 0 {
		t.Fatalf("disabled archive navigation was supplied: %q, %v", &html, err)
	}
	for _, mapping := range []map[string]string{
		{"single": "primary"}, {"single.html": "../menu"}, {"404.html": "primary"},
		{"single.html": strings.Repeat("a", 49)}, {"taxonomy-category.html": "primary"},
	} {
		if _, err := LoadLocalizedTheme(entries, nil, nil, "", nil, ThemeOptions{Navigation: mapping}); err == nil {
			t.Errorf("accepted invalid declaration %v", mapping)
		}
	}
}
