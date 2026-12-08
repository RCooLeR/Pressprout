package importer

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFPrivateOccurrenceIssues(t *testing.T) {
	const source = `{"key":"group_private_fixture","fields":[
		{"key":"field_tab_visible","label":"Private supported label","type":"tab"},
		{"key":"field_mapped","name":"private_mapped_value","type":"text","conditional_logic":[[
			{"field":"field_absent_controller","operator":"==","value":"Private predicate token"}]]},
		{"key":"field_tab_empty","label":"Private unrendered label","type":"tab"},
		{"key":"field_external","name":"private_extension","type":"private_installation_extension","sub_fields":[
			{"key":"field_forgotten","name":"private_child","type":"text","conditional_logic":[[
				{"field":"field_absent_controller","operator":"==","value":"Another private token"}]]},
			{"key":"field_tab_pruned","label":"Private pruned label","type":"tab"}
		]},
		{"key":"field_tab_blank","label":" ","type":"tab"},
		{"key":"field_flexible","name":"private_flexible","type":"flexible_content","layouts":{
			"layout_private":{"name":"private_layout","conditional_logic":[[
				{"field":"field_absent_controller","operator":"==","value":"Private layout token"}]],
			"sub_fields":[{"key":"field_media","name":"private_asset","type":"image"}]}}},
		{"key":"field_accordion","label":"Private accordion","type":"accordion"}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	result, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	want := []ACFSchemaIssue{
		{Path: "groups[0].fields[1]", Category: "unresolved_condition", Reason: "unresolved_controller"},
		{Path: "groups[0].fields[2]", Category: "unsupported_presentation", Reason: "tab"},
		{Path: "groups[0].fields[3]", Category: "unmapped_value", Reason: "custom_or_unknown"},
		{Path: "groups[0].fields[3].fields[0]", Category: "unmapped_value", Reason: "unmapped_target"},
		{Path: "groups[0].fields[3].fields[0]", Category: "unresolved_condition", Reason: "unmapped_target"},
		{Path: "groups[0].fields[3].fields[1]", Category: "unsupported_presentation", Reason: "tab"},
		{Path: "groups[0].fields[5].layouts[0]", Category: "unresolved_condition", Reason: "unresolved_controller"},
		{Path: "groups[0].fields[5].layouts[0].fields[0]", Category: "unmapped_value", Reason: "image"},
	}
	if !slices.Equal(result.Issues, want) {
		t.Fatalf("unexpected review issues: %+v", result.Issues)
	}
	if result.Review.UnsupportedPresentation["tab"] != 2 || result.Review.Unsupported["custom_or_unknown"] != 1 ||
		result.Review.ConditionalReasons["unmapped_target"] != 1 || result.Review.ConditionalUnresolved != 3 {
		t.Fatalf("default aggregate review changed: %+v", result.Review)
	}
	raw, err := json.Marshal(result.Issues)
	if err != nil || strings.Contains(strings.ToLower(string(raw)), "private") {
		t.Fatalf("issues exposed the fixture's source data: %s %v", raw, err)
	}
	var decoded []map[string]string
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, issue := range decoded {
		if len(issue) != 3 || issue["path"] == "" || issue["category"] == "" || issue["reason"] == "" {
			t.Fatalf("issue wire format contains unexpected data: %+v", issue)
		}
	}
}
