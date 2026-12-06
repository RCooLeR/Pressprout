package rendering

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	article "pressprout/internal/content"
)

func spacedPage(rowID uuid.UUID) Page {
	row := article.ThemeRow{Layout: "repeater", Fields: article.ThemeFields{"heading": {Kind: "text", State: "scalar", Value: "Step"}}}
	row.BindRow(rowID)
	plain := article.ThemeRow{Layout: "repeater", Fields: article.ThemeFields{"heading": {Kind: "text", State: "scalar", Value: "Plain"}}}
	return Page{Locale: "en", Title: "Rows", Fields: article.ThemeFields{
		"sections": {Kind: "container", State: "container", Value: []article.ThemeRow{row, plain}},
	}, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.heading","version":1,"attrs":{"level":2,"text":"Title"}}],
		"spacing":{"019ac000-0000-7000-8000-000000000051":{"top":"l"},"` + rowID.String() + `":{"top":"m","bottom":"xl"}}}`)}
}

const spacedTemplate = `{{renderBlocks .Content.Blocks}}{{with index .Content.Fields "sections"}}{{range .Value}}<section class="card {{.Spacing.Class}}">{{renderField (index .Fields "heading")}}</section>{{end}}{{end}}`

func TestSpacingReachesBlocksAndRows(t *testing.T) {
	rowID := uuid.MustParse("019ac000-0000-7000-8000-000000000077")
	r, err := LoadLocalizedTheme(map[string]string{"single.html": spacedTemplate}, nil, nil, "en", nil,
		ThemeOptions{Spacing: map[string]string{"m": "space-m", "l": "space-l"}})
	if err != nil {
		t.Fatal(err)
	}
	page := spacedPage(rowID)
	var out strings.Builder
	if err := r.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<h2 id="019ac000-0000-7000-8000-000000000051" class="space-top-l">Title</h2>`,
		`<section class="card space-top-m">Step</section>`, `<section class="card ">Plain</section>`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in %s", want, &out)
		}
	}
	// Spacing is applied to a copy: the shared field tree keeps its rows unspaced.
	if rows := page.Fields["sections"].Value.([]article.ThemeRow); rows[0].Spacing != (article.Spacing{}) {
		t.Fatalf("render wrote spacing into the shared fields: %+v", rows[0].Spacing)
	}
}

func TestSpacingNeedsAThemeScale(t *testing.T) {
	r, err := LoadLocalizedTheme(map[string]string{"single.html": spacedTemplate}, nil, nil, "en", nil, ThemeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := r.Render(&out, spacedPage(uuid.MustParse("019ac000-0000-7000-8000-000000000077"))); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "space-") || !strings.Contains(out.String(), `<h2 id="019ac000-0000-7000-8000-000000000051">Title</h2>`) {
		t.Fatalf("a theme without a scale shows spacing: %s", &out)
	}
	if len(r.SpacingSteps()) != 0 {
		t.Fatal("steps without a scale")
	}
	if _, err := LoadLocalizedTheme(map[string]string{"single.html": "x"}, nil, nil, "en", nil, ThemeOptions{Spacing: map[string]string{"none": "zero"}}); err == nil {
		t.Fatal("accepted a scale that maps none")
	}
}

func TestSpacingOnListsAndFieldRows(t *testing.T) {
	r, err := LoadLocalizedTheme(map[string]string{"single.html": `{{renderBlocks .Content.Blocks}}`}, nil, nil, "en", nil,
		ThemeOptions{Spacing: map[string]string{"s": "space-s"}})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	list := &article.List{ID: "list", Items: []article.ListItem{{ID: "a", Runs: []article.Run{{Text: "A"}},
		List: &article.List{ID: "inner", Items: []article.ListItem{{ID: "b", Runs: []article.Run{{Text: "B"}}}}}}}}
	if err := r.Render(&out, Page{Locale: "en", PreparedBlocks: []article.Block{{ID: "list", Type: "list", List: list, Spacing: article.Spacing{Bottom: "s", Top: "xl"}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `<ul id="list" class="space-bottom-s"><li id="a">A<ul id="inner"><li id="b">B</li></ul></li></ul>`) {
		t.Fatalf("spaced list: %s", &out)
	}
}
