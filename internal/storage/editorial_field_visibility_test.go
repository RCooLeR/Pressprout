package storage

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestProjectedSchemaOmitsHiddenFieldConditions(t *testing.T) {
	container, hidden, visible := uuid.New(), uuid.New(), uuid.New()
	conditions, err := NewFieldConditions([][]FieldPredicate{{{Controller: hidden, Operator: FieldEqual, Value: "internal priority"}}})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{
		{ID: container, Key: "card", Kind: "container", Layout: "group"},
		{ID: hidden, ParentID: container, Key: "priority", Kind: "text", EditRoles: `["editor"]`, HideWhenRestricted: true},
		{ID: visible, ParentID: container, Key: "note", Kind: "text", Conditions: conditions, Required: true},
	}
	projected, access := ProjectEditorialSchema(fields, "translator")
	if len(projected) != 2 || projected[1].ID != visible || projected[1].Conditions != "" || projected[1].Required ||
		access == nil || !access.Hidden || !slices.Equal(access.RestrictedStructure, []uuid.UUID{container}) {
		t.Fatal("restricted desk received a hidden controller, its comparison literal or an unusable requirement")
	}
	full, access := ProjectEditorialSchema(fields, "editor")
	if access != nil || len(full) != 3 || !full[2].Required || !strings.Contains(string(full[2].Conditions), "internal priority") {
		t.Fatal("projection altered the authoritative schema or the authorized editor's condition")
	}
}
