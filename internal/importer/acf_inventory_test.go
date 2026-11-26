package importer

import (
	"encoding/json"
	"strings"
	"testing"
)

const repeatedACFFixture = `[
  {"key":"group_example","fields":[
    {"key":"field_sections","name":"sections","type":"flexible_content","layouts":{
      "layout_second":{"name":"second","sub_fields":[{"key":"field_year","name":"year","type":"number"}]},
      "layout_first":{"name":"first","sub_fields":[{"key":"field_year","name":"label","type":"text"}]}
    }},
    {"key":"field_topics","name":"topics","type":"checkbox","required":1,"choices":{"topic":"Topic"},
      "default_value":["topic"],"return_format":"array","conditional_logic":[[{"field":"field_sections"}]]},
    {"key":"field_selection","name":"selection","type":"select","multiple":true},
    {"key":"field_clone","name":"clone","type":"clone","clone":["group_example","group_absent","field_topics","field_year","other-format"]},
    {"key":"field_tab","name":"","type":"tab"},
    {"key":"field_plugin","name":"plugin","type":"integration_internal_identifier"},
    {"key":"field_code","name":"code","type":"acfe_code_editor"}
  ]}
]`

func TestACFInventoryRetainsRepeatedLayoutOccurrences(t *testing.T) {
	catalog, err := loadACF(strings.NewReader(repeatedACFFixture))
	groups, definitions, inventory := catalog.groups, catalog.definitions, catalog.inventory
	if err != nil || inventory.Groups != 1 || inventory.Layouts != 2 || inventory.FieldOccurrences != 9 ||
		inventory.UniqueFieldKeys != 8 || inventory.RepeatedFieldKeys != 1 || inventory.ExtraOccurrences != 1 ||
		inventory.KeysRepeatedAcrossLayouts != 1 || inventory.MaxFieldDepth != 2 || inventory.ConditionalFields != 1 {
		t.Fatalf("unexpected inventory %+v (%v)", inventory, err)
	}
	if len(definitions["field_year"]) != 2 || definitions["field_year"][0].Path == definitions["field_year"][1].Path {
		t.Fatal("duplicate stable keys lost their occurrence provenance")
	}
	if _, err := definitions.unique("field_year"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal("scalar mapping did not reject an ambiguous stable field key")
	}
	layouts := groups[0].Fields[0].Layouts
	if layouts[0].Key != "layout_second" || layouts[1].Key != "layout_first" ||
		layouts[0].Fields[0].Type != "number" || layouts[1].Fields[0].Type != "text" {
		t.Fatal("object layout order or metadata changed")
	}
	checkbox, selection := groups[0].Fields[1], groups[0].Fields[2]
	if !checkbox.Required || !checkbox.Multiple || !selection.Multiple || string(checkbox.Choices) != `{"topic":"Topic"}` ||
		string(checkbox.ReturnFormat) != `"array"` || string(checkbox.DefaultValue) != `["topic"]` {
		t.Fatal("portable schema metadata was lost")
	}
	for _, key := range []string{"field_in_export", "group_in_export", "missing_from_export", "unsupported_reference", "ambiguous_field"} {
		if inventory.CloneReferences[key] != 1 {
			t.Errorf("clone category %s counted %d", key, inventory.CloneReferences[key])
		}
	}
	if inventory.CloneReferences["total"] != 5 || inventory.Unsupported["presentation_only_fields"] != 1 ||
		inventory.FieldKinds["acfe_code_editor"] != 1 || inventory.FieldKinds["custom_or_unknown"] != 1 ||
		inventory.Unsupported["custom_or_unknown_field_kinds"] != 1 {
		t.Fatalf("expected unsupported categories: %+v", inventory)
	}
	raw, err := json.Marshal(inventory)
	if err != nil || strings.Contains(string(raw), "field_year") || strings.Contains(string(raw), "layout_second") ||
		strings.Contains(string(raw), "integration_internal_identifier") || strings.Contains(string(raw), "group_example") {
		t.Fatal("inventory output exposed source identifiers")
	}
}

func TestACFInventoryRedactsMalformedInput(t *testing.T) {
	for _, raw := range []string{
		`{"key":"group_sensitive"}`,
		`{"fields":[{"key":"field_sensitive","layouts":{"layout_sensitive":null}}]}`,
		`{"fields":[{"key":"field_sensitive","layouts":[null]}]}`,
		`{"fields":[{"key":"field_sensitive","layouts":{"layout_sensitive":{},"layout_sensitive":{}}}]}`,
	} {
		if _, _, err := ReadACFSchema(strings.NewReader(raw)); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("malformed export accepted or source names disclosed: %v", err)
		}
	}
}
