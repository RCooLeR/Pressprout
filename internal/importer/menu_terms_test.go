package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestWordPressMenuRejectsAmbiguousTaxonomyEvidence(t *testing.T) {
	const definition = `<wp:term><wp:term_id>7</wp:term_id><wp:term_taxonomy>region</wp:term_taxonomy>
		<wp:term_slug>first</wp:term_slug><wp:term_name>First</wp:term_name></wp:term>`
	menu := wxrMenuItem(12, 0, "1", "primary", "", "taxonomy", "region", "7", "")
	mapping := Mapping{SourceKey: "fixture", Taxonomies: map[string]TaxonomyMapping{
		"region": {Kind: "category", Locales: map[string]map[string]uuid.UUID{"en": {"first": uuid.New()}}},
	}}
	for _, tc := range []struct {
		name       string
		definition string
	}{
		{"same ID in a different domain", definition + strings.Replace(definition, ">region<", ">other<", 1)},
		{"same slug with different IDs", definition + strings.Replace(definition, ">7<", ">8<", 1)},
		{"claims two source slugs", definition + strings.Replace(definition, ">first<", ">other<", 1)},
		{"conflicting source labels", definition + strings.Replace(definition, ">First<", ">Other<", 1)},
		{"wrong domain only", strings.Replace(definition, ">region<", ">other<", 1)},
		{"no source record", ""},
		{"two taxonomy fields", strings.Replace(definition, "</wp:term_taxonomy>", "</wp:term_taxonomy><wp:term_taxonomy>other</wp:term_taxonomy>", 1)},
		{"two term IDs", strings.Replace(definition, "</wp:term_id>", "</wp:term_id><wp:term_id>8</wp:term_id>", 1)},
		{"HTML fallback name", strings.Replace(definition, ">First<", "><![CDATA[<em>First</em>]]><", 1)},
		{"empty fallback name", strings.Replace(definition, ">First<", "><", 1)},
		{"unbound exact slug", strings.Replace(definition, ">first<", ">&#x25;66irst<", 1)},
		{"competing source slug spellings", definition + strings.Replace(definition, ">first<", ">&#x25;66irst<", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := CompileWordPressMenu(t.Context(), menuWXR(tc.definition, menu), mapping, uuid.New(), "en", "primary")
			if entries != nil || err == nil || !strings.Contains(err.Error(), "menu item 12 taxonomy target 7") {
				t.Fatalf("invalid taxonomy evidence was not reported in context: %+v, %v", entries, err)
			}
		})
	}
}

func TestWordPressMenuKeepsFixedLabelWithoutSourceName(t *testing.T) {
	const definition = `<wp:tag><wp:term_id>7</wp:term_id><wp:tag_slug>first</wp:tag_slug></wp:tag>`
	id := uuid.New()
	mapping := Mapping{SourceKey: "fixture", Taxonomies: map[string]TaxonomyMapping{
		"post_tag": {Kind: "tag", Locales: map[string]map[string]uuid.UUID{"en": {"first": id}}},
	}}
	menu := wxrMenuItem(12, 0, "1", "primary", "Fixed label", "taxonomy", "post_tag", "7", "")
	entries, err := CompileWordPressMenu(t.Context(), menuWXR(definition, menu), mapping, uuid.New(), "en", "primary")
	if err != nil || len(entries) != 1 || entries[0].Label != "Fixed label" ||
		entries[0].TermID == nil || *entries[0].TermID != id {
		t.Fatalf("fixed label or taxonomy reference was lost: %+v, %v", entries, err)
	}
}

func TestWordPressBlockMenuChecksTaxonomyURLIdentity(t *testing.T) {
	const term = `<wp:category><wp:term_id>7</wp:term_id><wp:category_nicename>first</wp:category_nicename><wp:cat_name>First</wp:cat_name></wp:category>`
	mapping := Mapping{SourceKey: "fixture", Taxonomies: map[string]TaxonomyMapping{
		"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{"en": {"first": uuid.New()}}},
	}}
	for _, sourceURL := range []string{"/?cat=8", "/?cat=7&extra=1", "/category/first#section", "javascript:alert(1)"} {
		t.Run(sourceURL, func(t *testing.T) {
			body := `<!-- wp:navigation-link {"label":"First","kind":"taxonomy","type":"category","id":7,"url":"` + sourceURL + `"} /-->`
			entries, err := CompileWordPressBlockMenu(t.Context(), menuWXR(term, blockMenuRecord(body)), mapping, uuid.New(), "en", 15)
			if entries != nil || err == nil || !strings.Contains(err.Error(), "taxonomy") {
				t.Fatalf("invalid taxonomy URL was accepted: %+v, %v", entries, err)
			}
		})
	}
}
