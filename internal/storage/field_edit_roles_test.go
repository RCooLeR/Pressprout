package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFieldEditRolesWireFormat(t *testing.T) {
	var field FieldDefinition
	if err := json.Unmarshal([]byte(`{"edit_roles":["editor","custom:reviewer"]}`), &field); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(field)
	if err != nil || !strings.Contains(string(raw), `"edit_roles":["custom:reviewer","editor"]`) {
		t.Fatalf("canonical field roles = %s, %v", raw, err)
	}
	raw, err = json.Marshal(FieldDefinition{})
	if err != nil || strings.Contains(string(raw), "edit_roles") {
		t.Fatalf("legacy field roles = %s, %v", raw, err)
	}
	for _, input := range []string{`null`, `[]`, `"editor"`, `[null]`, `["editor","editor"]`, `["custom:Bad"]`} {
		if err := json.Unmarshal([]byte(input), &field.EditRoles); !errors.Is(err, ErrInvalid) {
			t.Errorf("decode %s: %v", input, err)
		}
	}
	field = FieldDefinition{ID: uuid.New(), Key: "summary", Kind: "text", EditRoles: `["editor","admin"]`}
	if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
		t.Errorf("noncanonical role list: %v", err)
	}
	field.EditRoles, field.HideWhenRestricted = "", true
	if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
		t.Errorf("hide without roles: %v", err)
	}
}

func TestEditorialFieldRoleInheritance(t *testing.T) {
	parent, child, grandchild := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: grandchild, ParentID: child},
		{ID: child, ParentID: parent, EditRoles: `["editor"]`, HideWhenRestricted: true},
		{ID: parent, EditRoles: `["custom:reviewer"]`},
	}
	denied := restrictedEditFields(fields, "editor")
	if !denied[parent] || !denied[child] || !denied[grandchild] {
		t.Fatalf("missing inherited restrictions: %v", denied)
	}
	if hidden := HiddenEditorialFields(fields, "editor"); len(hidden) != 0 {
		t.Fatalf("read-only parent hid visible fields: %v", hidden)
	}
	hidden := HiddenEditorialFields(fields, "custom:reviewer")
	if hidden[parent] || !hidden[child] || !hidden[grandchild] {
		t.Fatalf("missing inherited visibility restriction: %v", hidden)
	}
	if len(restrictedEditFields(fields, "admin")) != 0 || len(HiddenEditorialFields(fields, "admin")) != 0 {
		t.Fatal("administrator was restricted")
	}
}

func TestMergeEditableFieldValues(t *testing.T) {
	rowField, protectedField, editableField := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: rowField, Key: "section", Kind: "container", Layout: "section"},
		{ID: protectedField, Key: "protected", ParentID: rowField, Kind: "json", EditRoles: `["custom:reviewer"]`},
		{ID: editableField, Key: "label", ParentID: rowField, Kind: "text"},
	}
	row := FieldValue{ID: uuid.New(), FieldID: rowField, Kind: "container", State: "container", RowID: new(uuid.New()), Layout: new("section")}
	protected := FieldValue{ID: uuid.New(), FieldID: protectedField, Kind: "json", State: "scalar", ParentID: &row.ID, JSON: json.RawMessage(`{"a":1,"b":2}`)}
	old := FieldValue{ID: uuid.New(), FieldID: editableField, Kind: "text", State: "scalar", ParentID: &row.ID, Ordinal: 1, Text: new("old")}
	edited := old
	edited.Ordinal = 0
	edited.Text = new("new")
	prior := []FieldValue{row, protected, old}
	merged, err := mergeEditableFieldValues(fields, "editor", prior, []FieldValue{row, edited})
	if err != nil {
		t.Fatal(err)
	}
	if len(merged) != 3 || *merged[1].Text != "new" || merged[2].ID != protected.ID || !sameRestrictedFieldValue(merged[2], protected) {
		t.Fatalf("merge failed to preserve values: %+v", merged)
	}
	if _, err := validateValues(fields, merged); err != nil {
		t.Fatal(err)
	}
	roundTrip := protected
	roundTrip.JSON = json.RawMessage(`{ "b":2, "a":1 }`)
	if _, err := mergeEditableFieldValues(fields, "editor", prior, []FieldValue{row, roundTrip, old}); err != nil {
		t.Fatalf("equivalent round trip failed: %v", err)
	}
	reordered := row
	reordered.Ordinal = 1
	if _, err := mergeEditableFieldValues(fields, "editor", prior, []FieldValue{reordered, old}); err != nil {
		t.Fatalf("editable row reorder failed: %v", err)
	}
	reidentifiedRow := row
	reidentifiedRow.RowID = new(uuid.New())
	movedRow := row
	movedRow.ParentID = new(uuid.New())
	newRestricted := protected
	newRestricted.ID = uuid.New()
	forgedRestricted := old
	forgedRestricted.ID = protected.ID
	changedProtected := protected
	changedProtected.JSON = json.RawMessage(`{"a":2,"b":2}`)
	for _, tc := range []struct {
		name   string
		values []FieldValue
	}{
		{"deleted parent", nil},
		{"reidentified parent", []FieldValue{reidentifiedRow}},
		{"moved parent", []FieldValue{movedRow}},
		{"new protected value", []FieldValue{row, newRestricted}},
		{"reused protected ID", []FieldValue{row, forgedRestricted}},
		{"changed protected payload", []FieldValue{row, changedProtected}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mergeEditableFieldValues(fields, "editor", prior, tc.values); !errors.Is(err, ErrForbidden) {
				t.Fatalf("merge error = %v, want ErrForbidden", err)
			}
		})
	}
}

func TestRestrictedFieldValueInstantEquality(t *testing.T) {
	utc := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	local := utc.In(time.FixedZone("East", 2*60*60))
	a := FieldValue{Instant: &utc, JSON: nil}
	b := FieldValue{Instant: &local, JSON: json.RawMessage{}}
	if !sameRestrictedFieldValue(a, b) {
		t.Fatal("equal instant or empty JSON value was rejected")
	}
}
