package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestACFEGroupSettingsReportRestrictions(t *testing.T) {
	for _, raw := range []string{`{}`, "[\n ]", `null`, `false`, `""`, `{"permissions":[]}`} {
		if acfeGroupRestricted([]byte(raw)) {
			t.Fatalf("empty group settings %q reported a restriction", raw)
		}
	}
	for _, raw := range []string{`{"permissions":["editor"]}`, `[{"permissions":["editor"]}]`} {
		if !acfeGroupRestricted([]byte(raw)) {
			t.Fatalf("restricting or unreadable group settings %q went unreported", raw)
		}
	}
}

func TestCompileACFEditorialPermissions(t *testing.T) {
	const source = `[
	  {"key":"group_open","fields":[
	    {"key":"field_open","name":"open","type":"text","acfe_permissions":""},
	    {"key":"field_empty","name":"empty","type":"text","acfe_permissions":[]},
	    {"key":"field_roles","name":"roles","type":"text","acfe_permissions":["editor","administrator","private_role"]},
	    {"key":"field_unknown","name":"unknown","type":"text","acfe_permissions":["author","contributor","subscriber"]},
	    {"key":"field_malformed","name":"malformed","type":"text","acfe_permissions":{"editor":true}},
	    {"key":"field_flex","name":"flex","type":"flexible_content","layouts":[
	      {"key":"layout_detail","name":"detail","sub_fields":[
	        {"key":"field_nested","name":"nested","type":"text","acfe_permissions":["editor"]}
	      ]}
	    ]}
	  ]},
	  {"key":"group_restricted","acfe":{"permissions":["editor"]},"fields":[
	    {"key":"field_group","name":"grouped","type":"group","sub_fields":[
	      {"key":"field_inherited","name":"inherited","type":"text"}
	    ]},
	    {"key":"field_stricter","name":"stricter","type":"text","acfe_permissions":["administrator"]}
	  ]},
	  {"key":"group_legacy","acfe_permissions":["private_role"],"fields":[
	    {"key":"field_legacy","name":"legacy","type":"text"}
	  ]}
	]`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	compiled, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	fields := make(map[string]storage.FieldDefinition, len(compiled.Definition.Fields))
	for _, field := range compiled.Definition.Fields {
		fields[field.Key] = field
	}
	// Restricted fields are imported for every editor, and each restriction is
	// reported as presentation that did not transfer.
	for _, key := range []string{"open", "empty", "roles", "unknown", "malformed", "flex", "detail", "nested", "grouped", "inherited", "stricter", "legacy"} {
		if _, exists := fields[key]; !exists {
			t.Errorf("%s was not imported", key)
		}
	}
	reported := 0
	for _, issue := range compiled.Issues {
		if issue.Category != "presentation_not_transferred" || issue.Reason != "field_permissions" || strings.Contains(issue.Path, "private_role") {
			t.Errorf("unexpected permission issue: %+v", issue)
		}
		reported++
	}
	if reported != 7 {
		t.Fatalf("permission reports = %d, want 7: %+v", reported, compiled.Issues)
	}
}
