package importer

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFConditionControllerPath(t *testing.T) {
	const source = `{"fields":[
		{"key":"field_root","name":"root","type":"true_false"},
		{"key":"field_flex","name":"flex","type":"flexible_content","layouts":[
			{"key":"layout_first","name":"first","sub_fields":[
				{"key":"field_first","name":"first","type":"true_false"},
				{"key":"field_second","name":"second","type":"true_false"}
			]},
			{"key":"layout_second","name":"second","conditional_logic":[[
				{"field":"field_first","operator":"==","value":"1"}
			]],"sub_fields":[
				{"key":"field_group","name":"group","type":"group","sub_fields":[
					{"key":"field_target","name":"target","type":"text","conditional_logic":[[
						{"field":"field_root","operator":"==","value":"1"},
						{"field":"field_second","operator":"!=","value":"0"},
						{"field":"field_first","operator":"==","value":"1"}
					]]},
					{"key":"field_other","name":"other","type":"text","conditional_logic":[[
						{"field":"field_root","operator":">","value":"0"}
					]]}
				]}
			]}
		]}
	]}`
	result, err := CompileACF(strings.NewReader(source), storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(),
		Namespace: "fixture", Key: "conditional", Label: "Conditional"})
	if err != nil {
		t.Fatal(err)
	}
	const variant = "groups[0].fields[1].layouts[1]"
	const controller = "groups[0].fields[1].layouts[0]"
	want := []ACFSchemaIssue{
		{Path: variant, Category: "unresolved_condition", Reason: "unsupported_scope", ControllerPath: controller + ".fields[0]"},
		{Path: variant + ".fields[0].fields[0]", Category: "unresolved_condition", Reason: "unsupported_scope", ControllerPath: controller + ".fields[1]"},
		{Path: variant + ".fields[0].fields[1]", Category: "unresolved_condition", Reason: "unsupported_operator"},
	}
	if !slices.Equal(result.Issues, want) {
		t.Fatalf("unexpected condition issue receipt: %+v", result.Issues)
	}
	if issue, err := json.Marshal(result.Issues[2]); err != nil || strings.Contains(string(issue), "controller_path") {
		t.Fatalf("unrelated issue gained a controller path: %s, %v", issue, err)
	}
}

func TestCompileACFConditions(t *testing.T) {
	acf := `{"fields":[
		{"key":"field_switch","name":"toggle","type":"true_false"},
		{"key":"field_known","name":"known","type":"text","required":1,"conditional_logic":[
			[{"field":"field_switch","operator":"==","value":false}]]},
		{"key":"field_unsupported","name":"unresolved","type":"text","required":1,"conditional_logic":[
			[{"field":"field_switch","operator":"==","value":"1"},{"field":"field_missing","operator":"!=","value":"x"}]]},
		{"key":"field_flex","name":"sections","type":"flexible_content","layouts":[
			{"key":"layout_one","name":"one","conditional_logic":[[{"field":"field_switch","operator":"!=empty"}]],"sub_fields":[]}]}
	]}`
	compiled, err := CompileACF(strings.NewReader(acf), storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(),
		Namespace: "fixture", Key: "conditional", Label: "Conditional"})
	if err != nil {
		t.Fatal(err)
	}
	if compiled.Review.ConditionalCompiled != 2 || compiled.Review.ConditionalUnresolved != 1 {
		t.Fatalf("conditional coverage counted incorrectly: %+v", compiled.Review)
	}
	if compiled.Review.ConditionalReasons["unresolved_controller"] != 1 {
		t.Fatal("missing controller was not classified")
	}
	for _, field := range compiled.Definition.Fields {
		switch field.Key {
		case "known":
			groups, err := field.Conditions.Groups()
			if err != nil || !field.Required || len(groups) != 1 || groups[0][0].Value != "0" {
				t.Fatal("compiled condition lost its boolean token or conditional requirement")
			}
		case "unresolved":
			if field.Conditions != "" || field.Required {
				t.Fatal("mixed supported and unresolved predicates partially changed the field")
			}
		case "one":
			if field.Conditions == "" || field.Required {
				t.Fatal("conditional layout lost its optional variant rule")
			}
		}
	}
}

func TestCompileACFConditionReasons(t *testing.T) {
	const rule = `"conditional_logic":[[{"field":"field_flag","operator":"==","value":"1"}]]`
	acf := `{"fields":[
		{"key":"field_flag","name":"flag","type":"true_false"},
		{"key":"field_ref","name":"ref","type":"relationship"},
		{"key":"field_tab","name":"tab","type":"tab",` + rule + `},
		{"key":"field_video","name":"video","type":"video",` + rule + `},
		{"key":"field_bad_op","name":"bad_op","type":"text","conditional_logic":[[{"field":"field_flag","operator":">","value":"1"}]]},
		{"key":"field_bad_value","name":"bad_value","type":"text","conditional_logic":[[{"field":"field_flag","operator":"==","value":"x"}]]},
		{"key":"field_bad_shape","name":"bad_shape","type":"text","conditional_logic":[{}]},
		{"key":"field_bad_ctl","name":"bad_ctl","type":"text","conditional_logic":[[{"field":"field_ref","operator":"==","value":"1"}]]},
		{"key":"field_rows","name":"rows","type":"repeater","sub_fields":[{"key":"field_row_flag","name":"flag","type":"true_false"}]},
		{"key":"field_cross","name":"cross","type":"text","conditional_logic":[[{"field":"field_row_flag","operator":"==","value":"1"}]]}
	]}`
	result, err := CompileACF(strings.NewReader(acf), storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(),
		Namespace: "fixture", Key: "conditional", Label: "Conditional"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"presentation_only_target", "unmapped_target", "unsupported_operator", "unsupported_value",
		"invalid_rule", "unsupported_controller", "unsupported_scope"}
	reasons := result.Review.ConditionalReasons
	if shapes := result.Review.ConditionalValueShapes; len(shapes) != 1 || shapes["true_false:==:noncanonical_string"] != 1 {
		t.Fatalf("unsupported values were not classified anonymously: %+v", shapes)
	}
	if len(reasons) != len(want) || result.Review.ConditionalUnresolved != len(want) {
		t.Fatalf("wrong totals: %+v", reasons)
	}
	for _, reason := range want {
		if reasons[reason] != 1 {
			t.Errorf("want one %s, got %d", reason, reasons[reason])
		}
	}
}

func TestCompileACFOmittedScalarOperands(t *testing.T) {
	acf := `{"fields":[
		{"key":"field_choice","name":"choice","type":"button_group","choices":{"selected":"Selected"}},
		{"key":"field_flag","name":"flag","type":"true_false"},
		{"key":"field_empty","name":"empty","type":"text","conditional_logic":[[{"field":"field_choice","operator":"=="}]]},
		{"key":"field_selected","name":"selected","type":"text","conditional_logic":[[{"field":"field_choice","operator":"!="}]]},
		{"key":"field_unchecked","name":"unchecked","type":"text","conditional_logic":[[{"field":"field_flag","operator":"=="}]]},
		{"key":"field_null","name":"null_operand","type":"text","conditional_logic":[[{"field":"field_flag","operator":"==","value":null}]]}
	]}`
	result, err := CompileACF(strings.NewReader(acf), storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(),
		Namespace: "fixture", Key: "omitted_operands", Label: "Omitted operands"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Review.ConditionalCompiled != 3 || result.Review.ConditionalValueShapes["true_false:==:null"] != 1 {
		t.Fatalf("wrong omitted operand coverage: %+v", result.Review)
	}
	want := map[string]string{"empty": storage.FieldEmpty, "selected": storage.FieldNotEmpty, "unchecked": storage.FieldUnchecked}
	for _, field := range result.Definition.Fields {
		if operator, ok := want[field.Key]; ok {
			groups, err := field.Conditions.Groups()
			if err != nil || len(groups) != 1 || len(groups[0]) != 1 || groups[0][0].Operator != operator {
				t.Errorf("%s should compile to %s: %v, %v", field.Key, operator, groups, err)
			}
			delete(want, field.Key)
		}
	}
	if len(want) != 0 {
		t.Fatalf("compiled fields missing: %+v", want)
	}
}
