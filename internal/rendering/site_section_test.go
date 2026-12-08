package rendering

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

func TestSiteSectionEntryNames(t *testing.T) {
	for _, name := range []string{"section-campaign-single.html", "section-campaign-single-event.html", "section-a-b-single-c-d.html", "section-x-single-single.html"} {
		if !IsEntryName(name) {
			t.Errorf("%s rejected", name)
		}
	}
	for _, name := range []string{"section--single.html", "section-campaign.html", "section-Campaign-single.html", "section-campaign-single-.html", "section-single.html"} {
		if IsEntryName(name) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSiteSectionSelectionAndPresentation(t *testing.T) {
	entries := map[string]string{
		"single.html":                        `single {{template "partials/body.html" .}}`,
		"layout-brief.html":                  `brief {{template "partials/body.html" .}}`,
		"section-campaign-single.html":       `campaign {{template "partials/body.html" .}}`,
		"section-campaign-single-event.html": `event {{template "partials/body.html" .}}`,
	}
	partials := map[string]string{"body.html": `{{.TokensURL}}|{{with .SiteSection}}{{.Title}}:{{.URL}}:{{range .Menu}}[{{.Label}}]{{end}}:{{range .Pages}}{{"{"}}{{.Title}}{{if .Current}}*{{end}}{{"}"}}{{end}}{{end}}|` +
		`{{with .PageTree}}{{range .Ancestors}}{{.Title}}/{{end}}{{range .Siblings}}{{if .Current}}({{.Title}}){{else}}{{.Title}}{{end}}{{end}}{{end}}`}
	assets := map[string]string{"tokens": "/a/tokens.css", "tokens-bold": "/a/bold.css"}
	r, err := LoadLocalizedTheme(entries, partials, assets, "", nil, ThemeOptions{
		Layouts:        map[string]string{"brief": "Brief"},
		SectionLayouts: map[string]SectionLayout{"campaign": {Label: "Campaign", TokenSet: "bold"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	lookup := r.ArticleLookup(id, "event", "", "campaign")
	if lookup.Entry != "section-campaign-single-event.html" || !slices.Equal(lookup.Candidates, []string{contentFilename(id), "section-campaign-single-event.html"}) {
		t.Fatalf("section lookup = %+v", lookup)
	}
	for _, tc := range []struct{ typeKey, layout, section, want string }{
		{"story", "", "campaign", "section-campaign-single.html"},
		{"event", "brief", "campaign", "layout-brief.html"},
		{"story", "", "retired", "single.html"},
		{"story", "", "", "single.html"},
	} {
		if got := r.ArticleTemplateName(id, tc.typeKey, tc.layout, tc.section); got != tc.want {
			t.Errorf("%+v selected %s", tc, got)
		}
	}
	page := Page{ContentID: id, Locale: "en", Title: "Questions", TypeKey: "story",
		SiteSection: &article.SiteSectionView{Key: "hcr", Title: "Highly Cited", URL: "/hcr", Layout: "campaign",
			Menu:  []article.NavigationLink{{Label: "Method", URL: "/hcr/method"}},
			Pages: []article.PageTreeLink{{Title: "Questions", URL: "/hcr/faq", Current: true}, {Title: "Method", URL: "/hcr/method"}}},
		PageTree: &article.PageTreeView{Ancestors: []article.PageTreeLink{{Title: "Home", URL: "/"}, {Title: "Highly Cited", URL: "/hcr"}},
			Siblings: []article.PageTreeLink{{Title: "Questions", Current: true}, {Title: "Method"}}},
	}
	var out strings.Builder
	if err := r.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	if want := "campaign /a/bold.css|Highly Cited:/hcr:[Method]:{Questions*}{Method}|Home/Highly Cited/(Questions)Method"; out.String() != want {
		t.Fatalf("section page = %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := r.Render(&out, Page{ContentID: id, Locale: "en", Title: "Plain", TypeKey: "story"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "single /a/tokens.css||" {
		t.Fatalf("plain page = %q", out.String())
	}
	if _, err := LoadLocalizedTheme(entries, partials, assets, "", nil, ThemeOptions{SectionLayouts: map[string]SectionLayout{"Bad Key": {Label: "x"}}}); err == nil {
		t.Fatal("an invalid section layout key loaded")
	}
}

func TestSiteSectionsModuleData(t *testing.T) {
	r, err := LoadLocalizedTheme(map[string]string{"single.html": `{{if .Modules.sections}}sections on{{else}}sections off{{end}}{{if .Modules.forms}} forms{{end}}`}, nil, nil, "", nil, ThemeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for want, modules := range map[string]builtinmodules.Set{
		"sections on":        builtinmodules.Set{}.With(builtinmodules.Sections, true),
		"sections off":       {},
		"sections off forms": builtinmodules.Set{}.With(builtinmodules.Forms, true),
	} {
		var out strings.Builder
		if err := r.Render(&out, Page{Locale: "en", Title: "Page", Modules: modules}); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("modules %v rendered %q", modules, out.String())
		}
	}
}
