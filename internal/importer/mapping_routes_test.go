package importer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCombineWordPressTemplateMappings(t *testing.T) {
	standard, other, fallback := uuid.New(), uuid.New(), uuid.New()
	screen := func(template string, id uuid.UUID) TypeMapping {
		return TypeMapping{TypeID: id, Locale: "en", ACFScreen: &ACFLocationContext{PostType: "post", PostTemplate: template}}
	}
	left := Mapping{SourceKey: "example", Types: map[string]TypeMapping{"post": screen("default", standard)},
		Items: map[string]ItemMapping{"42": {Group: "group-42"}}}
	right := Mapping{SourceKey: "example", TemplateTypes: map[string]map[string]TypeMapping{
		"post": {"plugin:Wide.php": screen("plugin:Wide.php", other)},
	}, Items: map[string]ItemMapping{"42": {PublishPath: "/post/"}}}
	base := Mapping{SourceKey: "example", Types: map[string]TypeMapping{"post": {TypeID: fallback, Locale: "en"}}}
	single, err := CombineWordPressMappings(left)
	if err != nil || !reflect.DeepEqual(single, left) {
		t.Fatalf("combination changed a single mapping: %v", err)
	}
	combined, err := CombineWordPressMappings(left, right, base)
	if err != nil {
		t.Fatal(err)
	}
	reversed, err := CombineWordPressMappings(base, right, left)
	if err != nil || !reflect.DeepEqual(combined, reversed) {
		t.Fatalf("combination depends on file order: %v", err)
	}
	if combined.Items["42"] != (ItemMapping{Group: "group-42", PublishPath: "/post/"}) || left.Items["42"].PublishPath != "" {
		t.Fatal("item overrides did not merge independently")
	}
	for _, tc := range []struct {
		name     string
		meta     []metaEntry
		want     uuid.UUID
		template string
		review   bool
	}{
		{name: "absent", want: standard, template: "default"},
		{name: "explicit empty", meta: []metaEntry{{Key: "_wp_page_template"}}, want: standard, template: "default"},
		{name: "exact", meta: []metaEntry{{Key: "_wp_page_template", Value: "plugin:Wide.php"}}, want: other, template: "plugin:Wide.php"},
		{name: "different case", meta: []metaEntry{{Key: "_wp_page_template", Value: "plugin:wide.php"}}, want: fallback},
		{name: "malformed", meta: []metaEntry{{malformedTemplate: true}}, want: fallback, review: true},
		{name: "contradictory", meta: []metaEntry{{Key: "_wp_page_template"}, {Key: "_wp_page_template", Value: "other"}}, want: fallback, review: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route, target, match, err := combined.selectRoute(sourceItem{Type: "post", Meta: tc.meta})
			if route != (mappingRoute{"post", tc.template}) || target.TypeID != tc.want || match == tc.review || (err != nil) != tc.review {
				t.Fatalf("unexpected selection: %v %v %t %v", route, target.TypeID, match, err)
			}
		})
	}
	withoutFallback, err := CombineWordPressMappings(left, right)
	if err != nil {
		t.Fatal(err)
	}
	route, target, matched, err := withoutFallback.selectRoute(sourceItem{Type: "post", Meta: []metaEntry{{Key: "_wp_page_template", Value: "excluded.php"}}})
	if route != (mappingRoute{kind: "post"}) || target.TypeID != uuid.Nil || matched || err != nil {
		t.Fatalf("unexpected exclusion: %v %v %t %v", route, target.TypeID, matched, err)
	}
}

func TestCombineWordPressMappingBindings(t *testing.T) {
	leftID, rightID := uuid.New(), uuid.New()
	left := Mapping{
		SourceKey:   "example",
		Types:       map[string]TypeMapping{"post": {TypeID: leftID, Locale: "en"}},
		Attachments: map[string]uuid.UUID{"1": leftID},
		Authors:     WordPressAuthorMappings{"editor": leftID},
		Taxonomies: map[string]TaxonomyMapping{"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{
			"en": {"left": leftID},
		}}},
	}
	right := Mapping{
		SourceKey:   "example",
		Types:       map[string]TypeMapping{"page": {TypeID: rightID, Locale: "en"}},
		Attachments: map[string]uuid.UUID{"2": rightID},
		Authors:     WordPressAuthorMappings{"writer": rightID},
		Taxonomies: map[string]TaxonomyMapping{"category": {Kind: "category", Locales: map[string]map[string]uuid.UUID{
			"en": {"right": rightID},
			"fr": {},
		}}},
	}
	combined, err := CombineWordPressMappings(left, right)
	if err != nil {
		t.Fatal(err)
	}
	bindings := combined.Taxonomies["category"].Locales
	if bindings["en"]["left"] != leftID || bindings["en"]["right"] != rightID || bindings["fr"] == nil ||
		combined.Authors["writer"] != rightID || combined.Attachments["2"] != rightID {
		t.Fatal("merged mapping is missing bindings")
	}
	if len(left.Taxonomies["category"].Locales["en"]) != 1 {
		t.Fatal("merging modified the input taxonomy")
	}
	right.Attachments["1"] = rightID
	if _, err := CombineWordPressMappings(left, right); err == nil {
		t.Fatal("accepted conflicting attachment destination")
	}
	delete(right.Attachments, "1")
	right.Taxonomies["category"].Locales["en"]["left"] = rightID
	if _, err := CombineWordPressMappings(left, right); err == nil {
		t.Fatal("accepted conflicting taxonomy binding")
	}
}

func TestTemplateMappingValidation(t *testing.T) {
	id := uuid.New()
	mapping := Mapping{SourceKey: "example", TemplateTypes: map[string]map[string]TypeMapping{
		"post": {"wide.php": {TypeID: id, Locale: "en", ACFScreen: &ACFLocationContext{PostType: "post", PostTemplate: "wide.php"}}},
	}}
	raw, err := json.Marshal(mapping)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMapping(strings.NewReader(string(raw))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMapping(strings.NewReader(strings.Replace(string(raw), `"post_template":"wide.php"`, `"post_template":"other.php"`, 1))); err == nil {
		t.Fatal("accepted template route that disagrees with nested ACF screen")
	}
	if _, err := CombineWordPressMappings(mapping, mapping); err == nil {
		t.Fatal("accepted duplicate template route")
	}
	noRegistry := Mapping{SourceKey: "example", Types: map[string]TypeMapping{
		"post": {TypeID: uuid.New(), Locale: "en", ACFScreen: &ACFLocationContext{PostType: "post", NoPostTemplates: true}},
	}}
	if _, err := CombineWordPressMappings(mapping, noRegistry); err == nil {
		t.Fatal("combined named templates with a missing registry")
	}
}

func TestCombineWordPressMappingsPreservesExplicitAuthorReview(t *testing.T) {
	first := Mapping{SourceKey: "example", Types: map[string]TypeMapping{"post": {TypeID: uuid.New(), Locale: "en"}}}
	second := Mapping{SourceKey: "example", Types: map[string]TypeMapping{"page": {TypeID: uuid.New(), Locale: "en"}},
		Authors: WordPressAuthorMappings{}}
	for _, order := range [][]Mapping{{first, second}, {second, first}} {
		merged, err := CombineWordPressMappings(order...)
		if err != nil || merged.Authors == nil || len(merged.Authors) != 0 {
			t.Fatalf("missing explicit author review after combining mappings: %v", err)
		}
		raw, err := json.Marshal(merged)
		if err != nil {
			t.Fatal(err)
		}
		reopened, err := ReadMapping(strings.NewReader(string(raw)))
		if err != nil || reopened.Authors == nil {
			t.Fatalf("emitting and reopening a combined mapping lost author review: %v", err)
		}
	}
}
