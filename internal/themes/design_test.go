package themes

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
)

const designParentManifest = `{"id":"studio.design","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],
	"tokens":{
		"forest":{"type":"color","label":"Forest","value":"#1f4d38"},
		"mint":{"type":"color","label":"Mint","value":"#9be3b5"},
		"space-m":{"type":"length","label":"Medium gap","value":"1.5rem"},
		"space-l":{"type":"length","label":"Large gap","value":"3rem"},
		"font-l":{"type":"length","label":"Large text","value":"1.5rem"},
		"wide":{"type":"length","label":"Wide","value":"72rem"}},
	"design":{"breakpoint":"62rem","palette":["forest","mint"],"font_sizes":{"l":"font-l"},"font_weights":[400,700],
		"spacing":{"m":"space-m","l":"space-l"},"widths":{"wide":"wide","full":""},
		"blocks":{"supports":["background","text","padding","margin","align","anchor"]},
		"layouts":{"banner":{"supports":["background","elements","padding","width"],"elements":[{"key":"title","label":"Title"}]}}}}`

func installDesignParent(t *testing.T, repo *Repository) Release {
	t.Helper()
	release, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":            designParentManifest,
		"templates/single.html": `<link rel="stylesheet" href="{{asset "tokens"}}">{{renderBlocks .Content.Blocks}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestThemeDesignScaleGeneratesRules(t *testing.T) {
	repo := newTestRepository(t)
	parent := installDesignParent(t, repo)
	if parent.Design == nil || parent.Design.Breakpoint != "62rem" || len(parent.Design.Layouts) != 1 {
		t.Fatalf("release design: %+v", parent.Design)
	}
	code, css := serveAsset(t, repo, assetURL(parent.Reference, TokensAsset))
	if code != http.StatusOK {
		t.Fatalf("token stylesheet %d", code)
	}
	for _, want := range []string{
		"  --theme-forest: #1f4d38;\n",
		".pp-bg-forest { background-color: var(--theme-forest) !important; }\n",
		".pp-color-mint { color: var(--theme-mint) !important; }\n",
		".pp-size-l { font-size: var(--theme-font-l) !important; }\n",
		".pp-weight-700 { font-weight: 700 !important; }\n",
		".pp-pt-none { padding-top: 0 !important; }\n",
		".pp-pl-m { padding-left: var(--theme-space-m) !important; }\n",
		".pp-mb-l { margin-bottom: var(--theme-space-l) !important; }\n",
		".pp-width-wide { max-width: var(--theme-wide) !important; margin-inline: auto !important; }\n",
		".pp-width-full { max-width: none !important; }\n",
		".pp-text-center { text-align: center !important; }\n",
		".pp-items-stretch { align-items: stretch !important; }\n",
		"@media not all and (min-width: 62rem) {\n",
		".pp-m-pt-l { padding-top: var(--theme-space-l) !important; }\n",
		".pp-m-size-l { font-size: var(--theme-font-l) !important; }\n",
		".pp-m-text-start { text-align: start !important; }\n",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("missing %q in\n%s", want, css)
		}
	}
	if strings.Contains(css, "pp-pt-xl") || strings.Contains(css, "pp-width-content") {
		t.Fatalf("rules for steps the theme does not offer:\n%s", css)
	}
	renderer, err := repo.Load(parent.Reference)
	if err != nil {
		t.Fatal(err)
	}
	catalog := renderer.DesignCatalog()
	if catalog == nil || catalog.Palette[0] != (rendering.PaletteColor{Key: "forest", Label: "Forest", Value: "#1f4d38"}) || !catalog.Responsive {
		t.Fatalf("catalog: %+v", catalog)
	}
	var out strings.Builder
	body := `{"format":"pressprout.blocks","version":1,"blocks":[
		{"id":"019ac000-0000-7000-8000-000000000051","type":"core.paragraph","version":1,"attrs":{"text":"One"}}],
		"design":{"019ac000-0000-7000-8000-000000000051":{"background":{"color":"forest"},"padding":{"bottom":"xl","top":"l"}}}}`
	if err := renderer.Render(&out, rendering.Page{Locale: "en", Title: "Design", Body: []byte(body)}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `id="019ac000-0000-7000-8000-000000000051" class="pp-bg-forest pp-pt-l">One`) {
		t.Fatalf("designed block: %s", &out)
	}
}

func TestThemeDesignScaleInheritance(t *testing.T) {
	repo := newTestRepository(t)
	parent := installDesignParent(t, repo)
	// A child inherits the scale and owns a stylesheet once it overrides a value.
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.design-child","version":"1.0.0","theme_api":"^1.0.0","parent":{"id":"studio.design","version":"1.0.0"},
			"tokens":{"forest":{"value":"#103020"}}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if child.Design == nil || child.Design.Breakpoint != parent.Design.Breakpoint {
		t.Fatalf("inherited design: %+v", child.Design)
	}
	if _, css := serveAsset(t, repo, assetURL(child.Reference, TokensAsset)); !strings.Contains(css, "--theme-forest: #103020;") ||
		!strings.Contains(css, ".pp-bg-forest { background-color: var(--theme-forest) !important; }") {
		t.Fatalf("child stylesheet: %s", css)
	}
	// A child that declares its own scale replaces the parent's and owns a stylesheet.
	narrow, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.design-narrow","version":"1.0.0","theme_api":"^1.0.0","parent":{"id":"studio.design","version":"1.0.0"},
			"design":{"palette":["mint"],"blocks":{"supports":["background"]}}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if narrow.Assets[TokensAsset] != TokensFile {
		t.Fatalf("own design without a stylesheet: %+v", narrow.Assets)
	}
	if _, css := serveAsset(t, repo, assetURL(narrow.Reference, TokensAsset)); strings.Contains(css, "pp-bg-forest") || !strings.Contains(css, "pp-bg-mint") ||
		strings.Contains(css, "@media") {
		t.Fatalf("narrow stylesheet: %s", css)
	}
	// A customization keeps the scale in its generated stylesheet.
	custom, err := repo.InstallCustom(uuid.MustParse("019b0500-0000-7000-8000-000000000003"), parent.Reference, map[string]string{"space-m": "2rem"})
	if err != nil {
		t.Fatal(err)
	}
	if _, css := serveAsset(t, repo, assetURL(custom.Reference, TokensAsset)); !strings.Contains(css, "--theme-space-m: 2rem;") ||
		!strings.Contains(css, ".pp-pt-m { padding-top: var(--theme-space-m) !important; }") {
		t.Fatalf("customized stylesheet: %s", css)
	}
}

func TestThemeDesignRepeaterScale(t *testing.T) {
	release, err := newTestRepository(t).Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.cards","version":"1.0.0","theme_api":"^1.0.0","entrypoints":["single"],
			"tokens":{"gap":{"type":"length","label":"Gap","value":"1rem"}},
			"design":{"spacing":{"m":"gap"},"repeaters":{"page_sections":{"supports":["padding","margin","anchor"]},"*":{"supports":["padding"]}}}}`,
		"templates/single.html": `{{.Content.Title}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(release.Design.Repeaters) != 2 || release.Design.Repeaters["page_sections"].Supports[2] != "anchor" {
		t.Fatalf("repeater scale: %+v", release.Design)
	}
}

func TestThemeDesignValidation(t *testing.T) {
	tokens := `"tokens":{"gap":{"type":"length","label":"Gap","value":"1rem"},"ink":{"type":"color","label":"Ink","value":"#000000"}},`
	blocks := `"blocks":{"supports":["padding"]}`
	cases := map[string]string{
		"no targets":        tokens + `"design":{"spacing":{"m":"gap"}}`,
		"none step":         tokens + `"design":{"spacing":{"none":"gap"},` + blocks + `}`,
		"unknown step":      tokens + `"design":{"spacing":{"xxl":"gap"},` + blocks + `}`,
		"undeclared token":  tokens + `"design":{"spacing":{"m":"wide"},` + blocks + `}`,
		"colour as spacing": tokens + `"design":{"spacing":{"m":"ink"},` + blocks + `}`,
		"length in palette": tokens + `"design":{"palette":["gap"],` + blocks + `}`,
		"bad breakpoint":    tokens + `"design":{"breakpoint":"calc(1px)",` + blocks + `}`,
		"odd weight":        tokens + `"design":{"font_weights":[450],` + blocks + `}`,
		"full with token":   tokens + `"design":{"widths":{"full":"gap"},` + blocks + `}`,
		"content no token":  tokens + `"design":{"widths":{"content":""},` + blocks + `}`,
		"unknown support":   tokens + `"design":{"blocks":{"supports":["shadow"]}}`,
		"block elements":    tokens + `"design":{"blocks":{"supports":["elements"],"elements":[{"key":"title","label":"Title"}]}}`,
		"elements unlisted": tokens + `"design":{"layouts":{"banner":{"supports":["padding"],"elements":[{"key":"title","label":"Title"}]}}}`,
		"repeated element":  tokens + `"design":{"layouts":{"banner":{"supports":["elements"],"elements":[{"key":"t","label":"T"},{"key":"t","label":"U"}]}}}`,
		"bad layout key":    tokens + `"design":{"layouts":{"Banner":{"supports":["padding"]}}}`,
		"empty supports":    tokens + `"design":{"blocks":{"supports":[]}}`,
		"repeated support":  tokens + `"design":{"blocks":{"supports":["padding","padding"]}}`,
		"no tokens":         `"design":{"spacing":{"m":"gap"},` + blocks + `}`,
		"repeated palette":  tokens + `"design":{"palette":["ink","ink"],` + blocks + `}`,
		"bad repeater key":  tokens + `"design":{"repeaters":{"Page sections":{"supports":["padding"]}}}`,
		"repeater elements": tokens + `"design":{"repeaters":{"page_sections":{"supports":["padding"],"elements":[{"key":"h","label":"H"}]}}}`,
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"theme.json": `{"id":"studio.bad","version":"1.0.0","theme_api":"^1.0.0",` + fields + `}`}
			if _, err := newTestRepository(t).Install(writePackage(t, files)); !errors.Is(err, ErrInvalidDesign) {
				t.Fatalf("accepted or misreported an invalid scale: %v", err)
			}
		})
	}
}
