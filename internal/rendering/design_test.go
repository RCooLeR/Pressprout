package rendering

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

var testDesign = &DesignScale{
	Breakpoint: "62rem", Palette: []string{"forest", "mint"},
	FontSizes: map[string]string{"m": "font-m", "xl": "font-xl"}, FontWeights: []int{700, 400},
	Spacing: map[string]string{"m": "space-m", "l": "space-l"}, Widths: map[string]string{"wide": "wide", "full": ""},
	Blocks: &DesignTarget{Supports: []string{"background", "text", "padding", "margin", "align", "anchor"}},
	Layouts: map[string]DesignTarget{
		"banner": {Supports: []string{"background", "elements", "padding", "width", "anchor"},
			Elements: []DesignElement{{Key: "title", Label: "Title"}, {Key: "text", Label: "Text"}}},
	},
}

func designPage(rowID uuid.UUID) Page {
	row := article.ThemeRow{Layout: "flexible", Fields: article.ThemeFields{}, Flexible: &article.FlexibleRow{Key: "banner", Label: "Banner",
		Fields: article.ThemeFields{"heading": {Kind: "text", State: "scalar", Value: "Give a home"}}}}
	row.BindRow(rowID)
	return Page{Locale: "en", Title: "Design", Fields: article.ThemeFields{
		"modules": {Kind: "container", State: "container", Value: []article.ThemeRow{row}},
	}, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.heading","version":1,"attrs":{"level":2,"text":"Title"}}],
		"design":{"019ac000-0000-7000-8000-000000000051":{"background":{"color":"forest"},"text":{"color":"mint","size":"xl","weight":700},
			"padding":{"top":"l","bottom":"xl"},"margin":{"top":"none"},"width":"wide","align":{"text":"center"},"anchor":"intro",
			"mobile":{"padding":{"top":"m"},"text":{"size":"m"}}},
		"` + rowID.String() + `":{"background":{"color":"ink"},"elements":{"title":{"color":"mint","size":"xl"},"lead":{"color":"forest"}},
			"padding":{"top":"l"},"width":"wide","anchor":"adopt","mobile":{"elements":{"text":{"size":"m"}}}}}}`)}
}

const designTemplate = `{{renderBlocks .Content.Blocks}}{{with index .Content.Fields "modules"}}{{range .Value}}<section{{with .Design.Anchor}} id="{{.}}"{{end}} class="module {{.Design.Class}}"><h2 class="{{.Design.Element "title"}}">{{with .Flexible}}{{renderField (index .Fields "heading")}}{{end}}</h2><p class="{{.Design.Element "text"}}"></p></section>{{end}}{{end}}`

func TestDesignReachesBlocksAndRows(t *testing.T) {
	rowID := uuid.MustParse("019ac000-0000-7000-8000-000000000077")
	r, err := LoadLocalizedTheme(map[string]string{"single.html": designTemplate}, nil, nil, "en", nil,
		ThemeOptions{Design: testDesign, Palette: []PaletteColor{{Key: "forest", Label: "Forest", Value: "#1f4d38"}, {Key: "mint", Label: "Mint", Value: "#9be3b5"}}})
	if err != nil {
		t.Fatal(err)
	}
	page := designPage(rowID)
	var out strings.Builder
	if err := r.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	// Steps the theme does not offer (xl padding) and settings the block does not support (width) are left out.
	for _, want := range []string{
		`<h2 id="intro" class="pp-bg-forest pp-color-mint pp-size-xl pp-weight-700 pp-m-size-m pp-pt-l pp-m-pt-m pp-mt-none pp-text-center">Title</h2>`,
		`<section id="adopt" class="module pp-pt-l pp-width-wide"><h2 class="pp-color-mint pp-size-xl">Give a home</h2><p class="pp-m-size-m"></p></section>`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in %s", want, &out)
		}
	}
	// Design is applied to a copy: the shared field tree keeps its rows plain.
	if rows := page.Fields["modules"].Value.([]article.ThemeRow); !rows[0].Design.IsZero() {
		t.Fatal("render wrote design into the shared fields")
	}
	catalog := r.DesignCatalog()
	if !reflect.DeepEqual(catalog.Spacing, []string{"m", "l"}) || !reflect.DeepEqual(catalog.FontSizes, []string{"m", "xl"}) ||
		!reflect.DeepEqual(catalog.FontWeights, []int{400, 700}) || !reflect.DeepEqual(catalog.Widths, []string{"wide", "full"}) ||
		!catalog.Responsive || catalog.Palette[1].Value != "#9be3b5" || catalog.Layouts["banner"].Elements[0].Label != "Title" {
		t.Fatalf("catalog: %+v", catalog)
	}
}

func TestDesignNeedsAThemeScale(t *testing.T) {
	r, err := LoadLocalizedTheme(map[string]string{"single.html": designTemplate}, nil, nil, "en", nil, ThemeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := r.Render(&out, designPage(uuid.MustParse("019ac000-0000-7000-8000-000000000077"))); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "pp-") || !strings.Contains(out.String(), `<h2 id="019ac000-0000-7000-8000-000000000051">Title</h2>`) {
		t.Fatalf("a theme without a scale shows design settings: %s", &out)
	}
	if r.DesignCatalog() != nil {
		t.Fatal("catalog without a scale")
	}
	// Without a breakpoint phone overrides are left out.
	flat := *testDesign
	flat.Breakpoint = ""
	r, err = LoadLocalizedTheme(map[string]string{"single.html": designTemplate}, nil, nil, "en", nil, ThemeOptions{Design: &flat})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.Render(&out, designPage(uuid.MustParse("019ac000-0000-7000-8000-000000000077"))); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "pp-m-") {
		t.Fatalf("phone overrides without a breakpoint: %s", &out)
	}
}

func TestDesignOnListsAndFieldRows(t *testing.T) {
	r, err := LoadLocalizedTheme(map[string]string{"single.html": `{{renderBlocks .Content.Blocks}}`}, nil, nil, "en", nil, ThemeOptions{Design: testDesign})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	list := &article.List{ID: "list", Items: []article.ListItem{{ID: "a", Runs: []article.Run{{Text: "A"}},
		List: &article.List{ID: "inner", Items: []article.ListItem{{ID: "b", Runs: []article.Run{{Text: "B"}}}}}}}}
	settings := article.Design{Padding: &article.Sides{Bottom: "m"}, Anchor: "steps"}
	if err := r.Render(&out, Page{Locale: "en", PreparedBlocks: []article.Block{{ID: "list", Type: "list", List: list, Settings: settings}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `<ul id="steps" class="pp-pb-m"><li id="a">A<ul id="inner"><li id="b">B</li></ul></li></ul>`) {
		t.Fatalf("designed list: %s", &out)
	}
}

func TestDesignReachesRepeaterRows(t *testing.T) {
	section, paragraph, group := uuid.MustParse("019ac000-0000-7000-8000-000000000081"), uuid.MustParse("019ac000-0000-7000-8000-000000000082"),
		uuid.MustParse("019ac000-0000-7000-8000-000000000083")
	inner := article.ThemeRow{Layout: "repeater", Fields: article.ThemeFields{"paragraph_text": {Kind: "text", State: "scalar", Value: "Remember"}}}
	inner.BindRow(paragraph)
	row := article.ThemeRow{Layout: "repeater", Fields: article.ThemeFields{
		"heading":    {Kind: "text", State: "scalar", Value: "Look"},
		"paragraphs": {Kind: "container", State: "container", Value: []article.ThemeRow{inner}},
	}}
	row.BindRow(section)
	contact := article.ThemeRow{Layout: "group", Fields: article.ThemeFields{}}
	contact.BindRow(group)
	scale := *testDesign
	scale.Repeaters = map[string]DesignTarget{
		"page_sections": {Supports: []string{"background", "elements", "padding", "margin", "anchor"}, Elements: []DesignElement{{Key: "heading", Label: "Heading"}}},
		"*":             {Supports: []string{"padding"}},
	}
	template := `{{with index .Content.Fields "page_sections"}}{{range .Value}}<section{{with .Design.Anchor}} id="{{.}}"{{end}} class="card {{.Design.Class}}"><h2 class="{{.Design.Element "heading"}}"></h2>{{with index .Fields "paragraphs"}}{{range .Value}}<p class="{{.Design.Class}}"></p>{{end}}{{end}}</section>{{end}}{{end}}{{with index .Content.Fields "contact"}}{{range .Value}}<aside class="{{.Design.Class}}"></aside>{{end}}{{end}}`
	r, err := LoadLocalizedTheme(map[string]string{"single.html": template}, nil, nil, "en", nil, ThemeOptions{Design: &scale})
	if err != nil {
		t.Fatal(err)
	}
	page := Page{Locale: "en", Fields: article.ThemeFields{
		"page_sections": {Kind: "container", State: "container", Value: []article.ThemeRow{row}},
		"contact":       {Kind: "container", State: "container", Value: []article.ThemeRow{contact}},
	}, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"design":{
		"` + section.String() + `":{"background":{"color":"forest"},"elements":{"heading":{"color":"mint"}},"padding":{"top":"l"},"margin":{"bottom":"m"},"anchor":"look","width":"wide"},
		"` + paragraph.String() + `":{"padding":{"bottom":"m"},"background":{"color":"mint"}},
		"` + group.String() + `":{"padding":{"top":"l"}}}}`)}
	var out strings.Builder
	if err := r.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	// The nested paragraphs repeater falls back to "*" (padding only); a group row gets nothing.
	want := `<section id="look" class="card pp-bg-forest pp-pt-l pp-mb-m"><h2 class="pp-color-mint"></h2><p class="pp-pb-m"></p></section><aside class=""></aside>`
	if !strings.Contains(out.String(), want) {
		t.Fatalf("missing %s in %s", want, &out)
	}
	if catalog := r.DesignCatalog(); catalog.Repeaters["page_sections"].Elements[0].Key != "heading" || len(catalog.Repeaters) != 2 {
		t.Fatalf("catalog repeaters: %+v", catalog.Repeaters)
	}
}

// Module blocks and public aggregates are prepared outside the renderer, which then gets no body. The
// design settings come along separately so rows keep theirs.
func TestDesignWithPreparedBlocks(t *testing.T) {
	rowID := uuid.MustParse("019ac000-0000-7000-8000-000000000077")
	r, err := LoadLocalizedTheme(map[string]string{"single.html": designTemplate}, nil, nil, "en", nil, ThemeOptions{Design: testDesign})
	if err != nil {
		t.Fatal(err)
	}
	page := designPage(rowID)
	design := article.ReadDesign(page.Body)
	prepared, _, _ := article.ParseBlocks(page.Body)
	page.Body, page.PreparedBlocks, page.Design = nil, prepared, design
	var out strings.Builder
	if err := r.Render(&out, page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `<section id="adopt" class="module pp-pt-l pp-width-wide">`) || !strings.Contains(out.String(), `<h2 id="intro" class="pp-bg-forest`) {
		t.Fatalf("design without the body: %s", &out)
	}
}
