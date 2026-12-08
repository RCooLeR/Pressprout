package importer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFEditorDefaults(t *testing.T) {
	const source = `{"key":"group_demo","fields":[
		{"key":"field_title","name":"title","type":"text","default_value":"0"},
		{"key":"field_description","name":"description","type":"textarea","default_value":"first\nsecond"},
		{"key":"field_markup","name":"markup","type":"wysiwyg","default_value":"<p>Sample</p>"},
		{"key":"field_code","name":"code","type":"acfe_code_editor","default_value":"const x = 1;"},
		{"key":"field_off","name":"off","type":"true_false","default_value":0},
		{"key":"field_false","name":"explicit_false","type":"true_false","default_value":false},
		{"key":"field_on","name":"on","type":"true_false","default_value":"1"},
		{"key":"field_select","name":"status","type":"select","choices":["Zero","One"],"default_value":0},
		{"key":"field_unset","name":"unset","type":"select","choices":["Zero","One"],"default_value":false},
		{"key":"field_button","name":"tone","type":"button_group","choices":{"bright":"Bright"},"default_value":"bright"},
		{"key":"field_dynamic","name":"dynamic","type":"select","ajax":1,"default_value":"configured"},
		{"key":"field_check","name":"checks","type":"checkbox","choices":{"0":"Zero","a":"Alpha"},"default_value":["a",0]},
		{"key":"field_multi","name":"multi","type":"select","multiple":1,"choices":["Zero","One"],"default_value":[1,"0"]},
		{"key":"field_group","name":"group","type":"group","sub_fields":[
			{"key":"field_nested","name":"nested","type":"text","default_value":"new row"}
		]}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	result, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]storage.FieldDefault{
		"title": `"0"`, "description": `"first\nsecond"`, "markup": `"\u003cp\u003eSample\u003c/p\u003e"`,
		"code": `"const x = 1;"`, "off": "false", "explicit_false": "false", "on": "true",
		"status": `"0"`, "tone": `"bright"`, "dynamic": `"configured"`,
		"checks": `["a","0"]`, "multi": `["1","0"]`, "nested": `"new row"`,
	}
	got := map[string]storage.FieldDefault{}
	for _, field := range result.Definition.Fields {
		if field.EditorDefault != "" {
			got[field.Key] = field.EditorDefault
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("editor defaults = %#v, want %#v", got, want)
	}
	if result.Review.EditorDefaultsRetained != len(want) || result.Review.EditorDefaultsUnresolved != 0 || len(result.Issues) != 0 {
		t.Fatalf("unexpected default review: %+v; issues: %+v", result.Review, result.Issues)
	}
}

func TestCompileACFUnresolvedDefaults(t *testing.T) {
	const source = `{"key":"group_demo","fields":[
		{"key":"field_bad_token","name":"bad_token","type":"select","choices":{"a":"Alpha"},"default_value":"private-token"},
		{"key":"field_dupe","name":"dupe","type":"checkbox","choices":["Zero"],"default_value":[0,"0"]},
		{"key":"field_invalid","name":"invalid","type":"text","default_value":{"private-key":1}},
		{"key":"field_number","name":"number","type":"number","default_value":5},
		{"key":"field_tab","type":"tab","label":"Main","default_value":"private-tab"},
		{"key":"field_empty","name":"empty","type":"checkbox","default_value":[ ]},
		{"key":"field_external","name":"external","type":"custom_type","default_value":"private-extension","sub_fields":[
			{"key":"field_nested","name":"nested","type":"text","default_value":"private-child"}
		]},
		{"key":"field_unsafe","name":"unsafe","type":"select","ajax":1,"default_value":"private\u0000invalid"}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	result, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	var issues []ACFSchemaIssue
	for _, issue := range result.Issues {
		if issue.Category == "unresolved_default" {
			issues = append(issues, issue)
		}
	}
	want := []ACFSchemaIssue{
		{Path: "groups[0].fields[0]", Category: "unresolved_default", Reason: "invalid_default_choice"},
		{Path: "groups[0].fields[1]", Category: "unresolved_default", Reason: "duplicate_default_choice"},
		{Path: "groups[0].fields[2]", Category: "unresolved_default", Reason: "invalid_default_shape"},
		{Path: "groups[0].fields[3]", Category: "unresolved_default", Reason: "unsupported_field_type"},
		{Path: "groups[0].fields[4]", Category: "unresolved_default", Reason: "presentation_only_target"},
		{Path: "groups[0].fields[6]", Category: "unresolved_default", Reason: "unmapped_target"},
		{Path: "groups[0].fields[6].fields[0]", Category: "unresolved_default", Reason: "unmapped_target"},
		{Path: "groups[0].fields[7]", Category: "unresolved_default", Reason: "default_out_of_bounds"},
	}
	if !reflect.DeepEqual(issues, want) {
		t.Fatalf("default issues = %+v, want %+v", issues, want)
	}
	if result.Review.EditorDefaultsRetained != 0 || result.Review.EditorDefaultFallbacks != 1 || result.Review.EditorDefaultsUnresolved != len(want) || result.Review.EditorDefaultReasons["unmapped_target"] != 2 {
		t.Fatalf("unexpected default review: %+v", result.Review)
	}
	raw, err := json.Marshal(result.Issues)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatalf("review exposed the fixture's source data: %s %v", raw, err)
	}
}

func TestCompileACFChoiceEditorFallback(t *testing.T) {
	const source = `{"key":"group_demo","fields":[
		{"key":"field_group","name":"button","type":"button_group","choices":{"z":"First","a":"Second"},"default_value":"obsolete"},
		{"key":"field_select","name":"select","type":"select","choices":{"9":"First","1":"Second"},"default_value":"obsolete","allow_null":"0","ui":0,"ajax":false},
		{"key":"field_array","name":"array","type":"select","choices":["First","Second"],"default_value":"obsolete"},
		{"key":"field_nullable","name":"nullable","type":"select","choices":["First"],"default_value":"obsolete","allow_null":1},
		{"key":"field_ui","name":"enhanced","type":"select","choices":["First"],"default_value":"obsolete","ui":true},
		{"key":"field_multi","name":"multiple","type":"select","choices":["First"],"default_value":["obsolete"],"multiple":1},
		{"key":"field_unknown","name":"uncertain","type":"select","choices":["First"],"default_value":"obsolete","allow_null":"false"},
		{"key":"field_numeric","name":"numeric","type":"select","choices":{"z":"First","1":"Second"},"default_value":"01"},
		{"key":"field_entity","name":"entity","type":"button_group","choices":{"z":"First","&":"Second"},"default_value":"&amp;"},
		{"key":"field_radio","name":"radio","type":"radio","choices":["First"],"default_value":"obsolete"},
		{"key":"field_false","name":"unset","type":"select","choices":["First"],"default_value":false},
		{"key":"field_empty","name":"empty","type":"select","choices":["First"],"default_value":""},
		{"key":"field_custom","name":"custom","type":"select","choices":["First"],"default_value":"custom","create_options":1},
		{"key":"field_valid","name":"explicit","type":"button_group","choices":{"z":"First","a":"Second"},"default_value":"a"}
	]}`
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	result, err := CompileACF(strings.NewReader(source), target)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]storage.FieldDefault{}
	for _, field := range result.Definition.Fields {
		if field.EditorDefault != "" {
			got[field.Key] = field.EditorDefault
		}
	}
	// Radio buttons check the first choice like a button group.
	want := map[string]storage.FieldDefault{"button": `"z"`, "select": `"9"`, "array": `"0"`, "radio": `"0"`, "custom": `"custom"`, "explicit": `"a"`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("editor defaults = %#v, want %#v", got, want)
	}
	if result.Review.EditorDefaultFallbacks != 4 || result.Review.EditorDefaultsRetained != 2 ||
		result.Review.EditorDefaultReasons["invalid_default_choice"] != 10 {
		t.Fatalf("unexpected default review: %+v", result.Review)
	}
}
