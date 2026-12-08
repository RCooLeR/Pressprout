package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const cloneFixture = `[
 {"key":"group_screen","location":[[{"param":"post_type","operator":"==","value":"post"}]],"fields":[
  {"key":"field_hero","type":"clone","name":"hero","label":"Hero","display":"group","prefix_name":1,"clone":["group_component"]},
  {"key":"field_sidebar","type":"clone","name":"sidebar","label":"Sidebar","display":"seamless","prefix_name":1,"prefix_label":1,"clone":["field_caption"]},
  {"key":"field_rows","type":"repeater","name":"rows","sub_fields":[
   {"key":"field_inside","type":"clone","name":"inside","label":"Inside","display":"group","prefix_name":0,"clone":["field_caption"]}
  ]}
 ]},
 {"key":"group_component","location":[[{"param":"post_type","operator":"==","value":"page"}]],"fields":[
  {"key":"field_caption","type":"text","name":"caption","label":"Caption"}
 ]}
]`

func TestACFCloneOccurrences(t *testing.T) {
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "post", Label: "Post"}
	options := ACFCompileOptions{Screen: &ACFLocationContext{PostType: "post"}}
	compiled, err := CompileACFWithOptions(strings.NewReader(cloneFixture), target, options)
	if err != nil {
		t.Fatal(err)
	}
	if compiled.Review.ResolvedClones != 3 || len(compiled.Definition.Fields) != 6 {
		t.Fatalf("unexpected expanded definition: %+v", compiled)
	}
	full, err := loadACF(strings.NewReader(cloneFixture))
	if err != nil {
		t.Fatal(err)
	}
	catalog, _, err := full.forScreen(*options.Screen)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _, err = resolveACFClones(catalog, full)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := prepareACFTarget(compiled.Fields, catalog.definitions, compiled.Definition.Fields)
	if err != nil {
		t.Fatal(err)
	}
	item := sourceItem{Meta: []metaEntry{
		{Key: "hero_caption", Value: "Main"},
		{Key: "_hero_caption", Value: "field_caption"},
		{Key: "sidebar_caption", Value: "Sidebar"},
		{Key: "_sidebar_caption", Value: "field_caption"},
		{Key: "rows", Value: "2"},
		{Key: "_rows", Value: "field_rows"},
		{Key: "rows_0_caption", Value: "First"},
		{Key: "_rows_0_caption", Value: "field_caption"},
		{Key: "rows_1_caption", Value: "Second"},
		{Key: "_rows_1_caption", Value: "field_caption"},
		{Key: "unmapped", Value: "leave private"},
		{Key: "_unmapped", Value: "field_unknown"},
	}}
	values, unresolved, err := plan.convert(uuid.New(), item, nil, nil)
	if err != nil || unresolved != 1 || len(values) != 9 {
		t.Fatalf("materialization = %d values, %d unresolved, %v", len(values), unresolved, err)
	}
	byText := map[string]storage.FieldValue{}
	for _, value := range values {
		if value.Text != nil {
			byText[*value.Text] = value
		}
	}
	if byText["Main"].FieldID == byText["Sidebar"].FieldID ||
		byText["First"].FieldID != byText["Second"].FieldID ||
		byText["First"].ID == byText["Second"].ID ||
		*byText["First"].ParentID == *byText["Second"].ParentID {
		t.Fatal("clone occurrence or repeater identity was shared")
	}
	renamed, err := CompileACFWithOptions(strings.NewReader(strings.ReplaceAll(cloneFixture, "Sidebar", "Secondary")), target, options)
	if err != nil || renamed.Definition.Fields[2].ID != compiled.Definition.Fields[2].ID {
		t.Fatal("renaming a clone label changed its field identity", err)
	}
	item.Meta[1].Value = "field_unknown"
	if _, _, err := plan.convert(uuid.New(), item, nil, nil); err == nil {
		t.Fatal("unrelated metadata was accepted for a cloned field")
	}
}

func TestACFCloneReportsAmbiguityAndCycles(t *testing.T) {
	target := storage.TypeDefinition{SiteID: uuid.New(), TypeID: uuid.New(), Namespace: "test", Key: "post", Label: "Post"}
	raw := `{"key":"group_post","fields":[
	 {"key":"field_title","name":"title","type":"text"},
	 {"key":"field_seam","name":"copy","type":"clone","clone":["field_title"]},
	 {"key":"field_cycle","name":"cycle","type":"clone","clone":["field_cycle"]},
	 {"key":"field_skip","name":"skip","type":"clone","clone":["field_absent"]},
	 {"key":"field_overlap","name":"panel","type":"clone","display":"group","prefix_name":1,"clone":["field_title"]},
	 {"key":"field_unrelated","name":"panel_title","type":"text"}
	]}`
	compiled, err := CompileACF(strings.NewReader(raw), target)
	if err != nil {
		t.Fatal(err)
	}
	if len(compiled.Definition.Fields) != 2 || compiled.Review.Unsupported["clone"] != 4 {
		t.Fatalf("ambiguous clones entered the definition: %+v", compiled)
	}
	reasons := map[string]int{}
	for _, issue := range compiled.Issues {
		reasons[issue.Reason]++
	}
	if reasons["ambiguous_storage_path"] != 2 || reasons["cyclic_or_deep_reference"] != 1 || reasons["missing_target"] != 1 {
		t.Fatalf("incorrect review reasons: %v", reasons)
	}
}
