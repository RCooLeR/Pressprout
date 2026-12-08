package rendering_test

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestArticleAndArchiveExcerptEscaping(t *testing.T) {
	theme, err := rendering.LoadEntries(map[string]string{"single.html": `<p>{{.Content.Excerpt}}</p>`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	raw := []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"excerpt":"<story> & analysis"}`)
	if err := theme.Render(&out, rendering.Page{Body: raw}); err != nil {
		t.Fatal(err)
	}
	const want = "<p>&lt;story&gt; &amp; analysis</p>"
	if out.String() != want {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := theme.RenderArchive(&out, rendering.ArchivePage{Items: []rendering.ArchiveItem{{Title: "Article", URL: "/en/article", Excerpt: "<story> & analysis"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), want) {
		t.Fatal("the archive omitted the author's plain-text description")
	}
}

func TestPinnedArchiveItemLabel(t *testing.T) {
	page := rendering.ArchivePage{Locale: "uk-UA", Items: []rendering.ArchiveItem{
		{Title: "Перша", URL: "/uk-UA/first", Sticky: true}, {Title: "Друга", URL: "/uk-UA/second"},
	}}
	for _, entry := range []string{"", `{{range .Archive.Items}}{{if .Sticky}}<b>{{$.Archive.StickyLabel}}</b>{{end}}<a href="{{.URL}}">{{.Title}}</a>{{end}}`} {
		files := map[string]string{"single.html": "{{.Content.Title}}"}
		if entry != "" {
			files["archive.html"] = entry
		}
		theme, err := rendering.LoadEntries(files, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if err := theme.RenderArchive(&out, page); err != nil {
			t.Fatal(err)
		}
		if strings.Count(out.String(), "Закріплено") != 1 || !strings.Contains(out.String(), "Друга") {
			t.Fatal("the theme could not distinguish the promoted Post")
		}
	}
}
