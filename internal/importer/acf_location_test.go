package importer

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInspectACFLocations(t *testing.T) {
	const typeMatch = `{"param":"post_type","operator":"==","value":"private_type"}`
	const typeMismatch = `{"param":"post_type","operator":"!=","value":"private_type"}`
	const templateMatch = `{"param":"post_template","operator":"==","value":"default"}`
	const templateMismatch = `{"param":"post_template","operator":"!=","value":"private_template"}`
	const unsupported = `{"param":"private_plugin","operator":"==","value":"private_value"}`
	const wildcardType = `{"param":"post_type","operator":"==","value":"all"}`
	const wildcardTemplate = `{"param":"post_template","operator":"!=","value":"all"}`
	known := ACFLocationContext{PostType: "private_type", PostTemplate: "default"}
	partial := ACFLocationContext{PostType: "private_type"}
	noTemplates := ACFLocationContext{PostType: "private_type", NoPostTemplates: true}
	tests := []struct {
		name     string
		settings string
		context  ACFLocationContext
		status   string
		reason   string
	}{
		{"both match", `,"location":[[` + typeMatch + "," + templateMatch + "]]", known, "matched", "location_matched"},
		{"different template", `,"location":[[` + templateMismatch + "]]", known, "matched", "location_matched"},
		{"template unavailable", `,"location":[[` + templateMismatch + "]]", noTemplates, "excluded", "location_excluded"},
		{"unknown template", `,"location":[[` + typeMatch + "," + templateMatch + "]]", partial, "needs_review", "context_missing"},
		{"unknown type for template", `,"location":[[` + templateMatch + "]]", ACFLocationContext{PostTemplate: "default"}, "needs_review", "context_missing"},
		{"unknown type", `,"location":[[` + typeMatch + "]]", ACFLocationContext{}, "needs_review", "context_missing"},
		{"false wins and", `,"location":[[` + unsupported + "," + typeMismatch + "]]", known, "excluded", "location_excluded"},
		{"false does not win or", `,"location":[[` + typeMismatch + "],[" + unsupported + "]]", known, "needs_review", "unsupported_rule"},
		{"true wins or", `,"location":[[` + unsupported + "],[" + typeMatch + "]]", known, "matched", "location_matched"},
		{"three alternatives", `,"location":[[` + typeMismatch + "],[" + typeMatch + "," + templateMatch + "],[" + unsupported + "]]", known, "matched", "location_matched"},
		{"wildcard type", `,"location":[[` + wildcardType + "]]", known, "matched", "location_matched"},
		{"negated wildcard template", `,"location":[[` + wildcardTemplate + "]]", known, "excluded", "location_excluded"},
		{"disabled group", `,"active":false,"location":[[` + typeMatch + "]]", known, "excluded", "group_disabled"},
		{"disabled integer", `,"active":0,"location":[[` + typeMatch + "]]", known, "excluded", "group_disabled"},
		{"disabled string", `,"active":"0","location":[[` + typeMatch + "]]", known, "excluded", "group_disabled"},
		{"enabled integer", `,"active":1,"location":[[` + typeMatch + "]]", known, "matched", "location_matched"},
		{"enabled string", `,"active":"1","location":[[` + typeMatch + "]]", known, "matched", "location_matched"},
		{"null active", `,"active":null,"location":[[` + typeMatch + "]]", known, "needs_review", "active_malformed"},
		{"missing location", "", known, "needs_review", "location_unconfigured"},
		{"empty location", `,"location":[]`, known, "needs_review", "location_unconfigured"},
		{"bad location", `,"location":{"private_shape":true}`, known, "needs_review", "location_malformed"},
		{"null location", `,"location":null`, known, "needs_review", "location_malformed"},
		{"empty alternative", `,"location":[[]]`, known, "needs_review", "location_malformed"},
		{"bad alternative", `,"location":["private_alternative"]`, known, "needs_review", "location_malformed"},
		{"bad value", `,"location":[[{"param":"post_type","operator":"==","value":["private_value"]}]]`, known, "needs_review", "location_malformed"},
		{"missing operator", `,"location":[[{"param":"post_type","value":"private_value"}]]`, known, "needs_review", "location_malformed"},
		{"unknown operator", `,"location":[[{"param":"post_type","operator":"private_operator","value":"private_value"}]]`, known, "needs_review", "unsupported_rule"},
		{"bad active", `,"active":"private_active","location":[[` + typeMatch + "]]", known, "needs_review", "active_malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := `{"key":"group_private_key","title":"private_label","fields":[]` + tt.settings + "}"
			report, err := InspectACFLocations(strings.NewReader(input), tt.context)
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Groups) != 1 || report.Groups[0] != (ACFLocationGroup{Path: "groups[0]", Status: tt.status, Reason: tt.reason}) {
				t.Fatalf("groups = %+v", report.Groups)
			}
			counts := map[string]int{"matched": report.Matched, "excluded": report.Excluded, "needs_review": report.NeedsReview}
			if counts[tt.status] != 1 || report.Matched+report.Excluded+report.NeedsReview != 1 {
				t.Fatalf("counts = %+v", counts)
			}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "private") {
				t.Fatalf("report includes fixture metadata: %s", data)
			}
		})
	}
}

func TestInspectACFLocationsRejectsMissingPageRegistry(t *testing.T) {
	_, err := InspectACFLocations(strings.NewReader(`{"fields":[]}`), ACFLocationContext{
		PostType: "page", NoPostTemplates: true,
	})
	if err == nil || !strings.Contains(err.Error(), "selected template slug or default") {
		t.Fatalf("expected a page registry error, got %v", err)
	}
}

func TestInspectACFLocationsValidatesEnvelope(t *testing.T) {
	inputs := []string{
		"null", "[]", "[null]", `["private_group"]`, `{"private_key":1}`,
		`{"fields":"private_value"}`, `{"fields":null}`, `{"fields":[],"fields":[]}`,
		`{"fields":[{"private_field":}]}`, `{"fields":[]} {"private_extra":1}`,
		strings.Repeat(" ", maxACFBytes) + `{"fields":[]}`,
	}
	for i, input := range inputs {
		report, err := InspectACFLocations(strings.NewReader(input), ACFLocationContext{})
		if err == nil || strings.Contains(err.Error(), "private") || len(report.Groups) != 0 {
			t.Errorf("input %d returned report %+v and error %v", i, report, err)
		}
	}
}

func TestInspectACFLocationsSkipsFieldInventory(t *testing.T) {
	input := `{"fields":[` + strings.Repeat(`{"key":"field_one","type":"text"},`, 10000) +
		`{"key":"field_two","type":"text"}],"location":[[{"param":"post_type","operator":"==","value":"post"}]]}`
	report, err := InspectACFLocations(strings.NewReader(input), ACFLocationContext{PostType: "post"})
	if err != nil || report.Matched != 1 {
		t.Fatalf("location preflight returned %+v and error %v", report, err)
	}
	_, _, err = ReadACFSchema(strings.NewReader(input))
	if err == nil || !strings.Contains(err.Error(), "inventory limits") {
		t.Fatalf("expected inventory limit error, got %v", err)
	}
}

func TestACFLocationInventoryCounts(t *testing.T) {
	const input = `[
		{"key":"group_one","fields":[],"location":[[{"param":"post_type","operator":"==","value":"post"}]]},
		{"key":"group_two","fields":[],"active":false,"location":[[{"param":"post_type","operator":"==","value":"post"}]]},
		{"key":"group_three","fields":[],"location":[[]]},
		{"key":"group_four","fields":[]}
	]`
	_, inventory, err := ReadACFSchema(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if inventory.Groups != 4 || inventory.GroupsWithLocationRules != 2 || inventory.DisabledGroups != 1 {
		t.Fatalf("inventory = %+v", inventory)
	}
	report, err := InspectACFLocations(strings.NewReader(input), ACFLocationContext{PostType: "post"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Matched != 1 || report.Excluded != 1 || report.NeedsReview != 2 || len(report.Groups) != 4 ||
		report.Groups[3].Path != "groups[3]" {
		t.Fatalf("report = %+v", report)
	}
}
