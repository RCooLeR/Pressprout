package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestFlexibleRowRequiresOneLayout(t *testing.T) {
	flex, layout := uuid.New(), uuid.New()
	fields := []FieldDefinition{{ID: flex, Key: "sections", Kind: "container", Layout: "flexible", OneLayout: true}, {ID: layout, ParentID: flex, Key: "card", Kind: "container", Layout: "layout"}}
	if err := validateFields(fields[:1]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a flexible row with no selectable layout was accepted: %v", err)
	}
	row := func(field uuid.UUID, name string, parent *uuid.UUID, ordinal int64) FieldValue {
		id := uuid.New()
		return FieldValue{FieldID: field, ID: uuid.New(), RowID: &id, Layout: &name, Kind: "container", State: "container", ParentID: parent, Ordinal: ordinal}
	}
	first := row(flex, "flexible", nil, 0)
	child := row(layout, "layout", &first.ID, 0)
	second := row(layout, "layout", &first.ID, 1)
	if _, err := validateValues(fields, []FieldValue{first, child}); err != nil {
		t.Fatal(err)
	}
	for _, values := range [][]FieldValue{{first}, {first, child, second}} {
		if _, err := validateValues(fields, values); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid layout choice accepted: %v", err)
		}
	}
}
