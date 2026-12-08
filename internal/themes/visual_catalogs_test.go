package themes

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"github.com/RCooLeR/Pressprout/internal/rendering"
)

func TestVisualReleaseIncludesAllPublicLanguages(t *testing.T) {
	locales := strings.Fields("en es de ja fr pt it nl pl tr id zh fa cs ko vi ar uk hu sv ro el da fi he sk th bg hr nb")
	repository, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, withParts := range []bool{false, true} {
		design := DefaultVisualDesign()
		if withParts {
			design.Parts = &VisualParts{Menu: &VisualMenu{Key: "primary", Placement: "footer"}}
		}
		release, err := repository.InstallVisual(uuid.New(), design)
		if err != nil {
			t.Fatal(err)
		}
		renderer, err := repository.Load(release.Reference)
		if err != nil {
			t.Fatal(err)
		}
		for _, locale := range locales {
			t.Run(locale+map[bool]string{false: "/default", true: "/parts"}[withParts], func(t *testing.T) {
				for _, entry := range []string{"single.html", "archive.html"} {
					if !slices.Contains(renderer.CatalogLocales(entry, locale), locale) {
						t.Errorf("installed %s has no %s catalog", entry, locale)
					}
				}
				files := visualCatalogFiles("visual")
				catalogs := make(i18n.Catalogs)
				if err := catalogs.Overlay(locale+".json", files["locales/"+locale+".json"]); err != nil {
					t.Fatal(err)
				}
				bundle, err := i18n.NewBundle(locale, catalogs)
				if err != nil {
					t.Fatal(err)
				}
				label, err := bundle.Translate(locale, "navigation.primary")
				if err != nil {
					t.Fatal(err)
				}
				if withParts {
					raw := visualCatalogFiles("visual/parts")["locales/"+locale+".json"]
					var parts map[string]string
					if err := json.Unmarshal(raw, &parts); err != nil {
						t.Fatal(err)
					}
					label = parts["navigation.footer"]
				}
				var out bytes.Buffer
				if err := renderer.Render(&out, rendering.Page{Title: "Article", Locale: locale,
					Navigation: []content.NavigationLink{{Label: "Destination", URL: "/destination"}},
					Body:       []byte(`[{"type":"paragraph","text":"Body"}]`)}); err != nil {
					t.Fatal(err)
				}
				if label == "" || !strings.Contains(out.String(), `aria-label="`+label+`"`) {
					t.Errorf("installed release did not render translated navigation label %q", label)
				}
			})
		}
	}
}
