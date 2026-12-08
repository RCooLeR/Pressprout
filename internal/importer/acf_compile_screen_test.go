package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFScreenSelection(t *testing.T) {
	const disabled = `{"key":"group_disabled","active":false,"fields":[{"key":"field_sections","name":"duplicate","type":"text"}]},`
	const groups = `[
		{"key":"group_other","location":[[{"param":"post_type","operator":"==","value":"post"}]],"fields":[
			{"key":"field_other","name":"other","type":"text"}]},
		` + disabled + `
		{"key":"group_pages","location":[[{"param":"post_type","operator":"==","value":"page"}]],"fields":[
			{"key":"field_sections","name":"sections","type":"flexible_content","layouts":[
				{"key":"layout_content","name":"content","sub_fields":[{"key":"field_body","name":"body","type":"text"}]}]},
			{"key":"field_page","name":"page_label","type":"text","conditional_logic":[[{"field":"field_other","operator":"==","value":"yes"}]]}]},
		{"key":"group_default","location":[[{"param":"post_template","operator":"==","value":"default"}]],"fields":[
			{"key":"field_default","name":"default_label","type":"text"}]}
	]`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	screen := ACFLocationContext{PostType: "page", PostTemplate: "default"}
	scoped, err := CompileACFWithOptions(strings.NewReader(groups), target, ACFCompileOptions{Screen: &screen})
	if err != nil {
		t.Fatal(err)
	}
	if review := scoped.Review; review.GroupSelection == nil || *review.GroupSelection != (ACFGroupSelection{Matched: 2, Excluded: 2}) ||
		review.SourceFields != 4 || review.GroupsWithLocationRules != 2 || review.DisabledGroups != 0 ||
		review.ConditionalFields != 1 || review.ConditionalUnresolved != 1 || review.ConditionalCompiled != 0 {
		t.Fatalf("unexpected scoped review: %+v", review)
	}
	if len(scoped.Fields) != 4 || len(scoped.Issues) != 1 || scoped.Issues[0] != (ACFSchemaIssue{
		Path: "groups[2].fields[1]", Category: "unresolved_condition", Reason: "unresolved_controller",
	}) {
		t.Fatalf("unexpected scoped mappings or issues: %d %+v", len(scoped.Fields), scoped.Issues)
	}
	if _, err := CompileACF(strings.NewReader(groups), target); err == nil || !strings.Contains(err.Error(), "keys repeat") {
		t.Fatalf("expected unscoped duplicate-key error, got %v", err)
	}
	unscoped, err := CompileACF(strings.NewReader(strings.Replace(groups, disabled, "", 1)), target)
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := CompileACFWithOptions(strings.NewReader(strings.NewReplacer(`"sections"`, `"segments"`, `"content"`, `"details"`).Replace(groups)), target, ACFCompileOptions{Screen: &screen})
	if err != nil {
		t.Fatal(err)
	}
	if unscoped.Review.GroupSelection != nil || unscoped.Fields["field_body"].FieldID != scoped.Fields["field_body"].FieldID ||
		renamed.Fields["field_body"].FieldID != scoped.Fields["field_body"].FieldID {
		t.Fatal("screen filtering or renaming changed the field identity")
	}
	layoutID := scoped.Fields["field_sections"].Layouts["content"].FieldID
	if layoutID == uuid.Nil || layoutID != unscoped.Fields["field_sections"].Layouts["content"].FieldID ||
		layoutID != renamed.Fields["field_sections"].Layouts["details"].FieldID {
		t.Fatal("screen filtering or renaming changed the layout identity")
	}
}

func TestCompileACFScreenSelectionStops(t *testing.T) {
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	screen := ACFLocationContext{PostType: "page"}
	for _, test := range []struct{ name, groups, reason string }{
		{"uncertain", `[
			{"location":[[{"param":"post_type","operator":"==","value":"page"}]],"fields":[{"key":"field_ok","name":"ok","type":"text"}]},
			{"key":"group_private","location":[[{"param":"private_rule","operator":"==","value":"private_operand"}]],"fields":[]}
		]`, "groups[1] (unsupported_rule)"},
		{"empty", `{"active":false,"fields":[]}`, "matched no field groups"},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, err := CompileACFWithOptions(strings.NewReader(test.groups), target, ACFCompileOptions{Screen: &screen})
			if err == nil || !strings.Contains(err.Error(), test.reason) || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected a redacted screen selection error with %q, got %v", test.reason, err)
			}
			if out.Fields != nil || out.Definition.TypeID != uuid.Nil {
				t.Fatal("screen selection emitted partial artifacts")
			}
		})
	}
}

func TestCompileACFScreenChecksFullExportBounds(t *testing.T) {
	const field = `{"key":"field_excluded","name":"excluded","type":"text"}`
	source := `[
		{"active":false,"fields":[` + strings.Repeat(field+",", 10000) + field + `]},
		{"location":[[{"param":"post_type","operator":"==","value":"page"}]],"fields":[]}
	]`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	screen := ACFLocationContext{PostType: "page"}
	_, err := CompileACFWithOptions(strings.NewReader(source), target, ACFCompileOptions{Screen: &screen})
	if err == nil || !strings.Contains(err.Error(), "count exceeds inventory limits") {
		t.Fatalf("expected full export to exceed the inventory limit, got %v", err)
	}
}
