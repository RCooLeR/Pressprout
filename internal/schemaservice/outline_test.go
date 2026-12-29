package schemaservice

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestBuildOutline(t *testing.T) {
	id := func(n int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("00000000-0000-4000-8000-%012d", n)) }
	short := func(id uuid.UUID) string { return id.String()[28:] }
	fields := []storage.FieldDefinition{
		{ID: id(1), Key: "topic", Kind: "text", MaxLength: 80, Required: true, Choices: `[{"value":"news","label":"News"},{"value":"event","label":"Event"}]`},
		{ID: id(2), Key: "old", Kind: "text", Retired: true},
		{ID: id(3), Key: "blocks", Kind: "container", Layout: "flexible", OneLayout: true, MaxRows: 80},
		{ID: id(4), ParentID: id(3), Key: "cards", Kind: "container", Layout: "layout"},
		{ID: id(5), ParentID: id(4), Key: "title", Kind: "text", MaxLength: 60, Required: true},
		{ID: id(6), ParentID: id(4), Key: "items", Kind: "container", Layout: "repeater", MinRows: 1, MaxRows: 12, Required: true},
		{ID: id(7), ParentID: id(6), Key: "rating", Kind: "integer", MinValue: "1", MaxValue: "5", Conditions: `[[{"field":"x"}]]`},
	}
	status := storage.TypeSchemaStatus{Version: 2, Definition: storage.TypeDefinition{TypeID: id(99), Key: "page", Label: "Page", Fields: fields}}
	outline, ok := BuildOutline(status, uuid.Nil, short)
	want := strings.Join([]string{
		"topic 00000001 text max 80 news|event *",
		"blocks 00000003 blocks 0-80",
		" cards 00000004 block",
		"  title 00000005 text max 60 *",
		"  items 00000006 rows 1-12 *",
		"   rating 00000007 integer 1..5 ?",
	}, "\n")
	if !ok || outline.Fields != want || outline.Remaining != 0 {
		t.Fatalf("outline %v %d\n%s\nwant\n%s", ok, outline.Remaining, outline.Fields, want)
	}
	if below, ok := BuildOutline(status, id(6), short); !ok || below.Fields != "rating 00000007 integer 1..5 ?" {
		t.Errorf("below items: %v %q", ok, below.Fields)
	}
	if _, ok := BuildOutline(status, id(2), short); ok {
		t.Error("a retired field was opened")
	}
	for i := range maxOutlineFields {
		status.Definition.Fields = append(status.Definition.Fields, storage.FieldDefinition{ID: id(1000 + i), ParentID: id(4), Key: fmt.Sprintf("f%d", i), Kind: "text"})
	}
	large, _ := BuildOutline(status, uuid.Nil, short)
	if !strings.Contains(large.Fields, " cards 00000004 block +123") || strings.Contains(large.Fields, "title") || large.Remaining != 123 {
		t.Errorf("a large type shows its blocks closed: %d\n%s", large.Remaining, large.Fields)
	}
	if opened, ok := BuildOutline(status, id(4), short); !ok || !strings.Contains(opened.Fields, "title 00000005") {
		t.Errorf("an opened block: %v\n%.300s", ok, opened.Fields)
	}
}
