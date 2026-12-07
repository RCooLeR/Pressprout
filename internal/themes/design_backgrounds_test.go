package themes

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

const backgroundManifest = `{"id":"studio.backgrounds","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],
	"assets":{"banner-preview":"assets/banner.svg"},
	"tokens":{
		"forest":{"type":"color","label":"Forest","value":"#1f4d38"},
		"ink":{"type":"color","label":"Ink","value":"#14201a"},
		"sunrise":{"type":"gradient","label":"Sunrise","value":"linear-gradient(135deg, var(--theme-forest), #9be3b5 80%)"},
		"space-l":{"type":"length","label":"Large gap","value":"3rem"}},
	"design":{"palette":["forest","ink"],"gradients":["sunrise"],"spacing":{"l":"space-l"},
		"presets":{"dark":{"label":"Dark band","description":"Light text on ink.","design":{"background":{"color":"ink","gradient":"sunrise"},"padding":{"top":"l"}}}},
		"layouts":{
			"banner":{"supports":["background","image","padding"],"presets":["dark"],"description":"A wide band with a title.","preview":"banner-preview"},
			"faq":{"supports":[],"description":"Questions and answers."}}}}`

func TestThemeDesignBackgroundsPresetsAndPreviews(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":            backgroundManifest,
		"assets/banner.svg":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><rect width="100" height="60"/></svg>`,
		"templates/single.html": `{{.Content.Title}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	code, css := serveAsset(t, repo, assetURL(release.Reference, TokensAsset))
	if code != http.StatusOK {
		t.Fatalf("token stylesheet %d", code)
	}
	for _, want := range []string{
		"  --theme-sunrise: linear-gradient(135deg, var(--theme-forest), #9be3b5 80%);\n",
		".pp-gradient-sunrise { background-image: var(--theme-sunrise) !important; }\n",
		".pp-has-bg { position: relative !important; isolation: isolate !important; }\n",
		".pp-fit-contain { object-fit: contain !important; }\n",
		".pp-pos-top-left { object-position: left top !important; }\n",
		".pp-overlay-ink { background-color: var(--theme-ink) !important; }\n",
		".pp-opacity-60 { opacity: 0.6 !important; }\n",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("stylesheet lacks %q:\n%s", want, css)
		}
	}
	theme, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	catalog := theme.DesignCatalog()
	if len(catalog.Gradients) != 1 || catalog.Gradients[0].Value != "linear-gradient(135deg, #1f4d38, #9be3b5 80%)" ||
		catalog.Presets["dark"].Label != "Dark band" || catalog.Layouts["banner"].Description != "A wide band with a title." {
		t.Fatalf("catalog: %+v", catalog)
	}
	preview, ok := theme.LayoutPreview("banner")
	if !ok || preview.ContentType != "image/svg+xml" || len(preview.Version) != 16 || !strings.HasPrefix(string(preview.Data), "<svg") {
		t.Fatalf("banner preview: %+v %v", preview, ok)
	}
	if _, ok := theme.LayoutPreview("faq"); ok {
		t.Fatal("a layout without a preview served one")
	}
}

func TestThemeGradientTokens(t *testing.T) {
	valid := []string{
		"linear-gradient(0deg, #000000, #ffffff)",
		"linear-gradient(360deg, transparent, #1f4d38 40%, #ffffff 100%)",
		"radial-gradient(circle, var(--theme-ink), transparent)",
		"radial-gradient(ellipse, #000000 0%, #ffffff)",
	}
	for _, value := range valid {
		if !validGradient(value) {
			t.Errorf("refused %s", value)
		}
	}
	invalid := []string{
		"linear-gradient(361deg, #000000, #ffffff)",
		"linear-gradient(90deg, #000000)",
		"linear-gradient(90deg,#000000,#ffffff)",
		"linear-gradient(to right, #000000, #ffffff)",
		"conic-gradient(90deg, #000000, #ffffff)",
		"linear-gradient(90deg, red, #ffffff)",
		"linear-gradient(90deg, #000000 50.5%, #ffffff)",
		"linear-gradient(90deg, #000000, #ffffff); color: red",
		"linear-gradient(90deg, url(x), #ffffff)",
		"radial-gradient(square, #000000, #ffffff)",
	}
	for _, value := range invalid {
		if validGradient(value) {
			t.Errorf("accepted %s", value)
		}
	}
	files := map[string]string{"theme.json": `{"id":"studio.bad","version":"1.0.0","theme_api":"^1.0.0",
		"tokens":{"gap":{"type":"length","label":"Gap","value":"1rem"},
			"fade":{"type":"gradient","label":"Fade","value":"linear-gradient(90deg, var(--theme-gap), #ffffff)"}}}`}
	if _, err := newTestRepository(t).Install(writePackage(t, files)); !errors.Is(err, ErrInvalidTokens) {
		t.Fatalf("a gradient referring to a length token: %v", err)
	}
}

func TestThemeDesignBackgroundValidation(t *testing.T) {
	tokens := `"assets":{"style":"assets/site.css"},"tokens":{"gap":{"type":"length","label":"Gap","value":"1rem"},"ink":{"type":"color","label":"Ink","value":"#000000"},
		"fade":{"type":"gradient","label":"Fade","value":"linear-gradient(90deg, #000000, #ffffff)"}},`
	layout := func(target string) string {
		return tokens + `"design":{"palette":["ink"],"spacing":{"m":"gap"},"layouts":{"banner":` + target + `}}`
	}
	preset := func(design string) string {
		return tokens + `"design":{"palette":["ink"],"gradients":["fade"],"spacing":{"m":"gap"},"presets":{"p":{"label":"P","design":` + design +
			`}},"layouts":{"banner":{"supports":["background"],"presets":["p"]}}}`
	}
	cases := map[string]string{
		"colour as gradient":    tokens + `"design":{"gradients":["ink"],"blocks":{"supports":["background"]}}`,
		"repeated gradient":     tokens + `"design":{"gradients":["fade","fade"],"blocks":{"supports":["background"]}}`,
		"block image":           tokens + `"design":{"blocks":{"supports":["image"]}}`,
		"undeclared preset":     layout(`{"supports":["padding"],"presets":["missing"]}`),
		"preset with anchor":    preset(`{"anchor":"top"}`),
		"preset with image":     preset(`{"background":{"image":{"version_id":"019ac000-0000-7000-8000-000000000078"}}}`),
		"preset off palette":    preset(`{"background":{"color":"forest"}}`),
		"preset off spacing":    preset(`{"padding":{"top":"xl"}}`),
		"preset off gradients":  preset(`{"background":{"gradient":"dawn"}}`),
		"preset unlabelled":     tokens + `"design":{"presets":{"p":{"label":"","design":{"width":"wide"}}},"blocks":{"supports":["width"]}}`,
		"repeater description":  tokens + `"design":{"repeaters":{"cards":{"supports":["padding"],"description":"Cards."}}}`,
		"preview not an image":  layout(`{"supports":["padding"],"preview":"style"}`),
		"undeclared preview":    layout(`{"supports":["padding"],"preview":"missing"}`),
		"repeater empty":        tokens + `"design":{"repeaters":{"cards":{"supports":[]}}}`,
		"multiline description": layout(`{"supports":["padding"],"description":"One\nTwo"}`),
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"theme.json": `{"id":"studio.bad","version":"1.0.0","theme_api":"^1.0.0",` + fields + `}`, "assets/site.css": "body{}"}
			if _, err := newTestRepository(t).Install(writePackage(t, files)); !errors.Is(err, ErrInvalidDesign) {
				t.Fatalf("accepted or misreported an invalid scale: %v", err)
			}
		})
	}
}
