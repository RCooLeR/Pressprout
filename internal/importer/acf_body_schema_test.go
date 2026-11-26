package importer

import (
	"maps"
	"testing"
)

func TestACFBodySchemaUsesTheStoredRowAndLayout(t *testing.T) {
	const key = "panels_1_group_columns_0_copy"
	leaf := ACFField{Key: "field_copy", Name: "copy", Type: "wysiwyg"}
	columns := ACFField{Key: "field_columns", Name: "columns", Type: "repeater", SubFields: []ACFField{leaf}}
	group := ACFField{Key: "field_group", Name: "group", Type: "group", SubFields: []ACFField{columns}}
	panels := ACFField{Key: "field_panels", Name: "panels", Type: "flexible_content", Layouts: []ACFLayout{
		{Name: "text", Fields: []ACFField{group}}, {Name: "image"},
	}}
	schema := []ACFGroup{{Key: "group_panels", Fields: []ACFField{panels}}}
	meta := map[string][]string{"panels": {`a:2:{i:0;s:5:"image";i:1;s:4:"text";}`}, "panels_1_group_columns": {"2"}}
	selected := ACFBodySelection{MetaKey: key, FieldKey: leaf.Key}
	if !acfBodySchemaMatch(schema, meta, selected) {
		t.Fatal("the named text field inside a real layout and repeater row must resolve")
	}
	for name, change := range map[string]func(map[string][]string){
		"another active layout":                     func(m map[string][]string) { m["panels"] = []string{`a:2:{i:0;s:4:"text";i:1;s:5:"image";}`} },
		"row removed":                               func(m map[string][]string) { m["panels_1_group_columns"] = []string{"0"} },
		"duplicate parent count":                    func(m map[string][]string) { m["panels_1_group_columns"] = []string{"1", "1"} },
		"parent reference belongs to another field": func(m map[string][]string) { m["_panels"] = []string{"field_unrelated"} },
		"missing layout evidence":                   func(m map[string][]string) { delete(m, "panels") },
	} {
		t.Run(name, func(t *testing.T) {
			m := maps.Clone(meta)
			change(m)
			if acfBodySchemaMatch(schema, m, selected) {
				t.Fatal("ambiguous or missing source evidence was accepted")
			}
		})
	}
	if acfBodySchemaMatch(append(schema, schema...), meta, selected) ||
		acfBodySchemaMatch(schema, meta, ACFBodySelection{MetaKey: key, FieldKey: "field_other"}) {
		t.Fatal("schema evidence must identify one matching field")
	}
	schema[0].Active = []byte("false")
	if acfBodySchemaMatch(schema, meta, selected) {
		t.Fatal("disabled local field group was used")
	}
}
