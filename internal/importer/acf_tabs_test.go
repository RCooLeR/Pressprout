package importer

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestCompileACFTabsBySiblingAndEndpoint(t *testing.T) {
	const source = `[
	{"key":"group_demo","fields":[
		{"key":"field_intro","name":"intro","type":"text"},
		{"key":"field_tab_a","type":"tab","label":"Details","placement":"left"},
		{"key":"field_caption","name":"caption","type":"text"},
		{"key":"field_unknown","name":"unknown","type":"relationship"},
		{"key":"field_rows","name":"rows","type":"repeater","sub_fields":[
			{"key":"field_before","name":"before","type":"text"},
			{"key":"field_tab_inner","type":"tab","label":"Nested","placement":"top"},
			{"key":"field_note","name":"note","type":"text"}
		]},
		{"key":"field_tab_empty","type":"tab","label":"Unavailable"},
		{"key":"field_map","name":"map","type":"google_map","sub_fields":[
			{"key":"field_tab_unmapped","type":"tab","label":"Unmapped branch"}
		]},
		{"key":"field_tab_b","type":"tab","label":"Notes","placement":"top"},
		{"key":"field_notes","name":"notes","type":"textarea"},
		{"key":"field_tab_new","type":"tab","label":"Fresh","endpoint":"1"},
		{"key":"field_fresh","name":"fresh","type":"text"},
		{"key":"field_tab_end","type":"tab","label":"","endpoint":true},
		{"key":"field_after","name":"after","type":"text"},
		{"key":"field_tab_hidden","type":"tab","label":"Conditional","conditional_logic":[[{"field":"field_after","operator":"==","value":"yes"}]]},
		{"key":"field_conditional","name":"conditional","type":"text"},
		{"key":"field_tab_last","type":"tab","label":"Last"},
		{"key":"field_last","name":"last","type":"text"}
	]},
	{"key":"group_other","fields":[
		{"key":"field_other_raw","name":"other_raw","type":"text"},
		{"key":"field_tab_other","type":"tab","label":"Details","placement":"left"},
		{"key":"field_other","name":"other","type":"text"}
	]}]`
	target := storage.TypeDefinition{TypeID: uuid.New(), SiteID: uuid.New(), Namespace: "test", Key: "sample", Label: "Sample"}
	compile := func(raw string) (map[string]storage.FieldTab, ACFCompilation) {
		t.Helper()
		out, err := CompileACF(strings.NewReader(raw), target)
		if err != nil {
			t.Fatal(err)
		}
		tabs := make(map[string]storage.FieldTab)
		for _, field := range out.Definition.Fields {
			tabs[field.Key] = field.EditorTab
		}
		return tabs, out
	}
	tabs, out := compile(source)
	none := storage.FieldTab{}
	for _, name := range []string{"intro", "before", "after", "conditional", "other_raw"} {
		if tabs[name] != none {
			t.Errorf("%s unexpectedly grouped: %+v", name, tabs[name])
		}
	}
	if tabs["caption"] == none || tabs["caption"] != tabs["rows"] ||
		tabs["caption"].GroupID != tabs["notes"].GroupID || tabs["caption"].ID == tabs["notes"].ID ||
		tabs["caption"].Placement != "left" || tabs["notes"].Placement != "left" {
		t.Fatal("successive tabs did not preserve grouping and first placement across unsupported fields")
	}
	if tabs["note"].GroupID == tabs["caption"].GroupID || tabs["note"].Placement != "top" ||
		tabs["fresh"].GroupID == tabs["notes"].GroupID || tabs["fresh"].Placement != "top" ||
		tabs["last"].GroupID == tabs["fresh"].GroupID || tabs["last"] == none ||
		tabs["other"].GroupID == tabs["caption"].GroupID || tabs["other"] == none {
		t.Fatal("nested list, endpoints, and source groups must start independent groups")
	}
	if out.Review.PresentationFields != 9 || out.Review.DeclaredTabs != 9 || out.Review.RenderableTabs != 6 ||
		out.Review.UnsupportedPresentation["tab"] != 3 || out.Review.ConditionalUnresolved != 1 ||
		out.Review.ConditionalReasons["presentation_only_target"] != 1 {
		t.Fatalf("unexpected tab report: %+v", out.Review)
	}
	for _, key := range []string{"field_tab_a", "field_tab_end", "field_tab_hidden"} {
		if _, ok := out.Fields[key]; ok {
			t.Errorf("presentation marker %q entered the data mapping", key)
		}
	}
	renamed, _ := compile(strings.Replace(source, `"label":"Details"`, `"label":"Опис"`, 1))
	original := tabs["caption"]
	original.Label = "Опис"
	if renamed["caption"] != original {
		t.Fatal("renaming a tab changed its identity")
	}
}
