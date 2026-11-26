package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/internal/storage"
)

func TestMalformedACFEGroupSettingsPreserveRestriction(t *testing.T) {
	var compiled ACFCompilation
	for _, raw := range []string{`{}`, "[\n ]", `null`, `false`, `""`} {
		if got := compiled.compileACFEGroupPermissions([]byte(raw), "groups[0]"); got != 0 {
			t.Fatalf("empty group settings %q produced a restriction", raw)
		}
	}
	if got := compiled.compileACFEGroupPermissions([]byte(`[{"permissions":["editor"]}]`), "groups[0]"); got != acfAdmin ||
		compiled.Review.RoleRestrictionsForReview != 1 {
		t.Fatal("malformed group settings widened access or omitted review")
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
	for key, want := range map[string]storage.FieldEditRoles{
		"open": "", "empty": "", "roles": `["admin","editor"]`, "unknown": `["admin"]`, "malformed": `["admin"]`,
		"flex": "", "detail": "", "nested": `["editor"]`, "grouped": `["editor"]`, "inherited": "", "stricter": `["admin"]`, "legacy": `["admin"]`,
	} {
		got, exists := fields[key]
		if !exists || got.EditRoles != want || got.HideWhenRestricted != (want != "") {
			t.Errorf("%s edit roles = %s, hidden = %t, present = %t", key, got.EditRoles, got.HideWhenRestricted, exists)
		}
	}
	hidden := storage.HiddenEditorialFields(compiled.Definition.Fields, "publisher")
	if !hidden[fields["inherited"].ID] || hidden[fields["open"].ID] {
		t.Fatalf("imported group permissions were not inherited: %v", hidden)
	}
	if compiled.Review.RoleRestrictedFields != 7 || compiled.Review.RoleRestrictionsForReview != 4 {
		t.Fatalf("unexpected permission review: %+v", compiled.Review)
	}
	for _, issue := range compiled.Issues {
		if issue.Category != "unresolved_field_permissions" || strings.Contains(issue.Path+issue.Reason, "private_role") {
			t.Errorf("unexpected permission issue: %+v", issue)
		}
	}
}
