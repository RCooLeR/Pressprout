package importer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestInventoryMappedACFScreens(t *testing.T) {
	const source = `{"key":"group_post","fields":[],"location":[[{"param":"post_type","operator":"==","value":"post"}]]}`
	mapping := Mapping{
		SourceKey: "example",
		Types: map[string]TypeMapping{
			"post": {TypeID: uuid.New(), Locale: "en", ACFScreen: &ACFLocationContext{PostType: "post", PostTemplate: "default"}},
		},
		Items: map[string]ItemMapping{"2": {PublishPath: "/en/wrong-screen"}},
	}
	other := menuMeta("_wp_page_template", "templates/other.php")
	// Unknown post types stay in the ordinary WXR inventory. Only records
	// of a scoped type contribute to that screen's reconciliation counts.
	rows := []string{
		testBindingItem(1, "post", "publish", ""),
		testBindingItem(2, "post", "publish", other),
		testBindingItem(3, "page", "publish", ""),
	}
	for id := 4; id <= 28; id++ {
		rows = append(rows, testBindingItem(id, "post", "draft", other+menuMeta("_wp_page_template", "default")))
	}
	report, err := InspectWordPressWithMapping(testBindingExport(rows...), strings.NewReader(source), nil, Options{}, mapping)
	if !errors.Is(err, ErrUnreconciled) || report.Items != 28 {
		t.Fatalf("expected complete source counts and a review outcome, got %+v, %v", report.ACFScreens, err)
	}
	screen := report.ACFScreens["post"]
	if screen == nil || len(report.ACFScreens) != 1 || screen.Matched != 1 || screen.Excluded != 1 ||
		screen.InvalidTemplate != 25 || screen.ExcludedApprovedPaths != 1 || len(screen.ReviewIDExamples) != 20 {
		t.Fatalf("unexpected offline screen report %+v", screen)
	}
	if !slices.Equal(screen.ReviewIDExamples[:3], []int64{2, 4, 5}) {
		t.Fatalf("unexpected review examples %v", screen.ReviewIDExamples)
	}
	empty, err := InspectWordPressWithMapping(testBindingExport(rows[2]), strings.NewReader(source), nil, Options{}, mapping)
	if err != nil || empty.ACFScreens["post"] == nil || empty.ACFScreens["post"].Matched != 0 {
		t.Fatalf("expected an empty scoped inventory: %+v, %v", empty.ACFScreens, err)
	}
}
