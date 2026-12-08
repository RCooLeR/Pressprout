package themes

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

const sectionThemeManifest = `{"id":"studio.sections","version":"1.0.0","theme_api":"^1.0.0",
	"tokens":{"accent":{"type":"color","label":"Accent","value":"#556744"},"measure":{"type":"length","label":"Reading width","value":"42rem"}},
	"token_sets":{"campaign":{"label":"Campaign","values":{"accent":"#00bb55"}},"wide":{"label":"Wide","values":{"measure":"60rem"}}},
	"section_layouts":{"campaign":{"label":"Campaign microsite","token_set":"campaign"}}}`

const sectionThemeTemplate = `<link href="{{.TokensURL}}">{{with .SiteSection}}{{.Key}}:{{.Layout}}:{{.TokenSet}}{{end}}`

func TestThemeTokenSetsAndSectionLayouts(t *testing.T) {
	repo := newTestRepository(t)
	release, err := repo.Install(writePackage(t, map[string]string{
		"theme.json":                                   sectionThemeManifest,
		"templates/single.html":                        "plain " + sectionThemeTemplate,
		"templates/section-campaign-single.html":       "campaign " + sectionThemeTemplate,
		"templates/section-campaign-single-event.html": "event " + sectionThemeTemplate,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if release.SectionLayouts["campaign"].TokenSet != "campaign" || release.TokenSets["wide"].Label != "Wide" ||
		release.Assets["tokens-campaign"] != "assets/tokens-campaign.css" || release.Assets[TokensAsset] != TokensFile {
		t.Fatalf("release declarations: %+v %+v %+v", release.SectionLayouts, release.TokenSets, release.Assets)
	}
	code, body := serveAsset(t, repo, assetURL(release.Reference, "tokens-campaign"))
	if code != http.StatusOK || !strings.Contains(body, "--theme-accent: #00bb55;") || !strings.Contains(body, "--theme-measure: 42rem;") {
		t.Fatalf("token set stylesheet %d: %q", code, body)
	}
	renderer, err := repo.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	render := func(typeKey string, section *content.SiteSectionView) string {
		t.Helper()
		var out strings.Builder
		if err := renderer.Render(&out, rendering.Page{ContentID: uuid.New(), Locale: "en", Title: "Page", TypeKey: typeKey, SiteSection: section}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	base, campaign, wide := assetURL(release.Reference, TokensAsset), assetURL(release.Reference, "tokens-campaign"), assetURL(release.Reference, "tokens-wide")
	for _, tc := range []struct {
		name, typeKey string
		section       *content.SiteSectionView
		want          string
	}{
		{"outside a section", "page", nil, `plain <link href="` + base + `">`},
		{"layout default set", "page", &content.SiteSectionView{Key: "hcr", Layout: "campaign"}, `campaign <link href="` + campaign + `">hcr:campaign:campaign`},
		{"own set wins", "event", &content.SiteSectionView{Key: "hcr", Layout: "campaign", TokenSet: "wide"}, `event <link href="` + wide + `">hcr:campaign:wide`},
		{"undeclared choices", "page", &content.SiteSectionView{Key: "old", Layout: "retired", TokenSet: "gone"}, `plain <link href="` + base + `">old::`},
	} {
		if got := render(tc.typeKey, tc.section); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	// A child inherits the declarations and the parent's set stylesheets; a
	// customization regenerates each set with its own values.
	child, err := repo.Install(writePackage(t, map[string]string{
		"theme.json": `{"id":"studio.sections-child","version":"1.0.0","theme_api":"^1.0.0","parent":{"id":"studio.sections","version":"1.0.0"},
			"section_layouts":{"report":{"label":"Report"}}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(child.SectionLayouts) != 2 || len(child.TokenSets) != 2 || child.Assets["tokens-campaign"] != "" {
		t.Fatalf("child declarations: %+v %+v %+v", child.SectionLayouts, child.TokenSets, child.Assets)
	}
	custom, err := repo.InstallCustom(uuid.New(), release.Reference, map[string]string{"measure": "50rem"})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := serveAsset(t, repo, assetURL(custom.Reference, "tokens-campaign")); code != http.StatusOK ||
		!strings.Contains(body, "--theme-measure: 50rem;") || !strings.Contains(body, "--theme-accent: #00bb55;") {
		t.Fatalf("customized token set stylesheet %d: %q", code, body)
	}

	for name, manifest := range map[string]string{
		"undeclared token": `{"id":"bad.sets","version":"1.0.0","theme_api":"^1.0.0","tokens":{"accent":{"type":"color","label":"Accent","value":"#000000"}},
			"token_sets":{"x":{"label":"X","values":{"missing":"#ffffff"}}}}`,
		"invalid value": `{"id":"bad.sets","version":"1.0.0","theme_api":"^1.0.0","tokens":{"accent":{"type":"color","label":"Accent","value":"#000000"}},
			"token_sets":{"x":{"label":"X","values":{"accent":"red"}}}}`,
		"undeclared set": `{"id":"bad.sets","version":"1.0.0","theme_api":"^1.0.0","section_layouts":{"x":{"label":"X","token_set":"none"}}}`,
		"reserved asset": `{"id":"bad.sets","version":"1.0.0","theme_api":"^1.0.0","assets":{"tokens-extra":"assets/extra.css"}}`,
		"empty label":    `{"id":"bad.sets","version":"1.0.0","theme_api":"^1.0.0","section_layouts":{"x":{"label":""}}}`,
	} {
		files := map[string]string{"theme.json": manifest, "templates/single.html": "x"}
		if strings.Contains(manifest, "extra.css") {
			files["assets/extra.css"] = "body{}"
		}
		if _, err := repo.Install(writePackage(t, files)); err == nil {
			t.Errorf("%s was installed", name)
		}
	}
}
