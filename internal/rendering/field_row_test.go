package rendering_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/themes"
)

func TestFieldRowBlocksInPackagedStarter(t *testing.T) {
	repository, err := themes.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	release, err := repository.Install(filepath.Join("..", "..", "themes", "starter-1.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := repository.Load(release.Reference)
	if err != nil {
		t.Fatal(err)
	}
	field, occurrence := uuid.New(), uuid.New()
	flex := content.ThemeRow{Flexible: &content.FlexibleRow{Key: "feature", Label: "Feature & information", Fields: content.ThemeFields{
		"body": {Kind: "text", State: "scalar", Value: "<safe markup>"},
	}}}
	flex.BindRootFlexible(field, occurrence)
	blocks := []content.Block{
		{ID: "first-placement", Type: "field-row", FieldRow: &content.FieldRowBinding{FieldID: field, RowID: occurrence}},
		{ID: "missing-placement", Type: "field-row", FieldRow: &content.FieldRowBinding{FieldID: uuid.New(), RowID: occurrence}},
		{ID: "second-placement", Type: "field-row", FieldRow: &content.FieldRowBinding{FieldID: field, RowID: occurrence}},
	}
	fields := content.ThemeFields{"flex": {Value: []content.ThemeRow{flex}}}
	var out strings.Builder
	if err := r.Render(&out, rendering.Page{Title: "Placed row", Locale: "en", Fields: fields, PreparedBlocks: blocks}); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	if strings.Count(html, "&lt;safe markup&gt;") != 2 ||
		!strings.Contains(html, `id="first-placement"`) || !strings.Contains(html, `id="second-placement"`) ||
		strings.Contains(html, "missing-placement") || strings.Contains(html, "<safe markup>") {
		t.Fatal("Starter did not render both exact references and omit the unavailable reference")
	}
}
