package rendering_test

import (
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestArticleTemplateReadsCategoriesAndTags(t *testing.T) {
	theme, err := rendering.LoadEntries(map[string]string{"single.html": `{{range .Content.Categories}}[{{.Label}}]{{end}}` +
		`{{range .Content.Tags}}<a href="{{.URL}}" rel="tag" data-slug="{{.Slug}}">{{.Label}}</a>{{end}}`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	page := rendering.Page{Body: []byte(`[]`), Categories: []content.TermLink{{Label: "News", Slug: "news", URL: content.TaxonomyArchivePath("en", "category", "news")}},
		Tags: []content.TermLink{{Label: "<Go>", Slug: "go", URL: content.TaxonomyArchivePath("en", "tag", "go")}}}
	if err := theme.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	want := `[News]<a href="` + content.TaxonomyArchivePath("en", "tag", "go") + `" rel="tag" data-slug="go">&lt;Go&gt;</a>`
	if out.String() != want {
		t.Fatalf("rendered %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := theme.Render(&out, rendering.Page{Body: []byte(`[]`)}); err != nil || out.String() != "" {
		t.Fatalf("an article without terms rendered %q: %v", out.String(), err)
	}
}
