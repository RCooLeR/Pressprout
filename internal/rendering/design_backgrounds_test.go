package rendering

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

var backgroundScale = &DesignScale{
	Palette: []string{"forest", "ink", "mint"}, Gradients: []string{"sunrise"},
	Spacing: map[string]string{"m": "space-m", "l": "space-l"},
	Presets: map[string]DesignPreset{
		"dark":  {Label: "Dark band", Design: article.Design{Background: &article.Background{Color: "ink"}, Padding: &article.Sides{Top: "l", Bottom: "l"}, Elements: map[string]article.TextStyle{"title": {Color: "mint"}}}},
		"plain": {Label: "Plain", Design: article.Design{Background: &article.Background{Color: "forest"}}},
	},
	Layouts: map[string]DesignTarget{
		"banner": {Supports: []string{"background", "image", "elements", "padding"}, Presets: []string{"dark"},
			Elements: []DesignElement{{Key: "title", Label: "Title"}}, Preview: "banner-preview"},
	},
}

const backgroundPartial = `{{with index .Content.Fields "modules"}}{{range .Value}}<section class="{{.Design.Class}}">{{.Design.Background}}<h2 class="{{.Design.Element "title"}}">Hi</h2>{{with .Design.Image}}<i data-width="{{.Width}}"></i>{{end}}</section>{{end}}{{end}}`

func backgroundPage(design string, images map[uuid.UUID]article.BlockImage) Page {
	rowID := uuid.MustParse("019ac000-0000-7000-8000-000000000077")
	row := article.ThemeRow{Layout: "flexible", Fields: article.ThemeFields{}, Flexible: &article.FlexibleRow{Key: "banner", Label: "Banner", Fields: article.ThemeFields{}}}
	row.BindRow(rowID)
	return Page{Locale: "en", Title: "Backgrounds", InlineImages: images, Fields: article.ThemeFields{
		"modules": {Kind: "container", State: "container", Value: []article.ThemeRow{row}},
	}, Body: []byte(`{"format":"pressprout.blocks","version":1,"blocks":[],"design":{"` + rowID.String() + `":` + design + `}}`)}
}

func TestDesignBackgroundImagesGradientsAndPresets(t *testing.T) {
	version := uuid.MustParse("019ac000-0000-7000-8000-000000000078")
	r, err := LoadLocalizedTheme(map[string]string{"single.html": backgroundPartial}, nil, nil, "en", nil,
		ThemeOptions{Design: backgroundScale, LayoutPreviews: map[string]LayoutPreview{
			"banner": {Data: []byte("<svg/>"), ContentType: "image/svg+xml"}, "missing": {Data: []byte("<svg/>"), ContentType: "image/svg+xml"}}})
	if err != nil {
		t.Fatal(err)
	}
	render := func(design string, images map[uuid.UUID]article.BlockImage) string {
		t.Helper()
		var out strings.Builder
		if err := r.Render(&out, backgroundPage(design, images)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	images := map[uuid.UUID]article.BlockImage{version: {URL: "/media/inline/" + version.String(), Width: 1200, Height: 800}}
	design := `{"preset":"dark","background":{"gradient":"sunrise","image":{"version_id":"` + version.String() + `","position":"top","overlay":"ink","opacity":60}},"padding":{"top":"m"}}`
	out := render(design, images)
	// The preset gives the colour, the bottom padding and the title colour; the editor's top padding wins.
	for _, want := range []string{
		`<section class="pp-preset-dark pp-bg-ink pp-gradient-sunrise pp-has-bg pp-pt-m pp-pb-l">`,
		`<img class="pp-bg-image pp-pos-top" src="/media/inline/` + version.String() + `" width="1200" height="800" alt="" loading="lazy" decoding="async">`,
		`<span class="pp-bg-overlay pp-overlay-ink pp-opacity-60" aria-hidden="true"></span><h2 class="pp-color-mint">Hi</h2><i data-width="1200"></i></section>`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in %s", want, out)
		}
	}
	// An image the revision may not deliver leaves no layers.
	if out := render(design, nil); strings.Contains(out, "<img") || strings.Contains(out, "pp-has-bg") || strings.Contains(out, "<i ") {
		t.Fatalf("undelivered image rendered: %s", out)
	}
	// A preset the layout does not offer adds nothing; an overlay off the palette is left out.
	out = render(`{"preset":"plain","background":{"image":{"version_id":"`+version.String()+`","size":"contain","overlay":"gold"}}}`, images)
	if strings.Contains(out, "pp-preset-plain") || strings.Contains(out, "pp-bg-forest") || strings.Contains(out, "pp-bg-overlay") ||
		!strings.Contains(out, `<img class="pp-bg-image pp-fit-contain" src=`) {
		t.Fatalf("unoffered preset or overlay: %s", out)
	}
	if preview, ok := r.LayoutPreview("banner"); !ok || len(preview.Version) != 16 {
		t.Fatalf("banner preview: %+v", preview)
	}
	if _, ok := r.LayoutPreview("missing"); ok {
		t.Fatal("a preview for an undeclared layout")
	}
	if catalog := r.DesignCatalog(); catalog.Presets["dark"].Label != "Dark band" || catalog.Layouts["banner"].Presets[0] != "dark" {
		t.Fatalf("catalog: %+v", catalog)
	}
}
