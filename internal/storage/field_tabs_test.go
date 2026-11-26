package storage

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestEditorFieldTabsRoundTrip(t *testing.T) {
	ordinary := FieldDefinition{ID: uuid.New(), Key: "ordinary", Kind: "text"}
	parent := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater"}
	tab := FieldTab{GroupID: uuid.New(), ID: uuid.New(), Label: strings.Repeat("界", 160), Placement: "top"}
	grouped := FieldDefinition{ID: uuid.New(), ParentID: parent.ID, Key: "grouped", Kind: "text", EditorTab: tab}
	companion := FieldDefinition{ID: uuid.New(), ParentID: parent.ID, Key: "companion", Kind: "text", EditorTab: tab}
	another := FieldDefinition{ID: uuid.New(), ParentID: parent.ID, Key: "another", Kind: "text", EditorTab: tab}
	another.EditorTab.ID, another.EditorTab.Label = uuid.New(), "Additional"
	fields := []FieldDefinition{ordinary, parent, grouped, companion, another}

	raw, err := json.Marshal(ordinary)
	if err != nil || strings.Contains(string(raw), "editor_tab") {
		t.Fatalf("legacy field encoded optional tab metadata: %s, %v", raw, err)
	}
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeSchemaDefinition(raw)
	if err != nil || !slices.Equal(fields, decoded) {
		t.Fatalf("editor tabs did not survive schema round-trip: %v", err)
	}

	base := TypeDefinition{Fields: fields}
	changed := TypeDefinition{Fields: slices.Clone(fields)}
	for i := 2; i < len(changed.Fields); i++ {
		changed.Fields[i].EditorTab.Placement = "left"
	}
	changed.Fields[2].EditorTab.Label, changed.Fields[3].EditorTab.Label = "Renamed", "Renamed"
	changed.Fields[2], changed.Fields[4] = changed.Fields[4], changed.Fields[2]
	if err := validateFields(changed.Fields); err != nil {
		t.Fatal(err)
	}
	if conflicts := CompareTypeDefinitions(base, changed); len(conflicts) != 0 {
		t.Fatalf("editor presentation change was rejected: %+v", conflicts)
	}
}

func TestEditorFieldTabsRejectInvalidMetadata(t *testing.T) {
	parent := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater"}
	left := FieldDefinition{ID: uuid.New(), Key: "left", Kind: "text",
		EditorTab: FieldTab{GroupID: uuid.New(), ID: uuid.New(), Label: "General", Placement: "top"}}
	right := FieldDefinition{ID: uuid.New(), Key: "right", Kind: "text", EditorTab: left.EditorTab}
	for _, tt := range []struct {
		name  string
		alter func(*FieldDefinition)
	}{
		{"missing group", func(f *FieldDefinition) { f.EditorTab.GroupID = uuid.Nil }},
		{"missing identity", func(f *FieldDefinition) { f.EditorTab.ID = uuid.Nil }},
		{"blank label", func(f *FieldDefinition) { f.EditorTab.Label = "  " }},
		{"long label", func(f *FieldDefinition) { f.EditorTab.Label = strings.Repeat("界", 161) }},
		{"control in label", func(f *FieldDefinition) { f.EditorTab.Label = "Title\ncontinued" }},
		{"invalid UTF-8", func(f *FieldDefinition) { f.EditorTab.Label = string([]byte{255}) }},
		{"invalid placement", func(f *FieldDefinition) { f.EditorTab.Placement = "bottom" }},
		{"conflicting label", func(f *FieldDefinition) { f.EditorTab.Label = "Different" }},
		{"conflicting group placement", func(f *FieldDefinition) { f.EditorTab.Placement, f.EditorTab.ID = "left", uuid.New() }},
		{"different parent", func(f *FieldDefinition) { f.ParentID = parent.ID }},
		{"tab ID reused by another group", func(f *FieldDefinition) { f.EditorTab.GroupID = uuid.New() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			altered := right
			tt.alter(&altered)
			if err := validateFields([]FieldDefinition{parent, left, altered}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid editor tab accepted: %v", err)
			}
		})
	}
}
