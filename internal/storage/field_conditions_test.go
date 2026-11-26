package storage

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestFieldConditionsResolveExactRow(t *testing.T) {
	groupID, rowID, flagID, optionsID, globalID, copyID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rules, err := NewFieldConditions([][]FieldPredicate{
		{{flagID, FieldEqual, "1"}, {optionsID, FieldEqual, "featured"}},
		{{globalID, FieldEqual, "0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{
		{ID: globalID, Key: "global", Kind: "boolean"},
		{ID: rowID, Key: "rows", Kind: "container", Layout: "rows"},
		{ID: flagID, ParentID: rowID, Key: "show", Kind: "boolean"},
		{ID: optionsID, ParentID: rowID, Key: "choices", Kind: "json", ChoiceList: true},
		{ID: groupID, ParentID: rowID, Key: "detail", Kind: "container", Layout: "group"},
		{ID: copyID, ParentID: groupID, Key: "copy", Kind: "text", Required: true, Conditions: rules},
	}
	row := func(field uuid.UUID, parent *uuid.UUID, ordinal int64, layout string) FieldValue {
		identity := uuid.New()
		return FieldValue{ID: uuid.New(), FieldID: field, Kind: "container", State: "container", RowID: &identity,
			Layout: &layout, ParentID: parent, Ordinal: ordinal}
	}
	one, two := row(rowID, nil, 1, "rows"), row(rowID, nil, 2, "rows")
	oneDetails, twoDetails := row(groupID, &one.ID, 2, "group"), row(groupID, &two.ID, 2, "group")
	yes, no, label := true, false, "Retained text"
	values := []FieldValue{
		one, two, oneDetails, twoDetails,
		{ID: uuid.New(), FieldID: flagID, ParentID: &one.ID, State: "scalar", Kind: "boolean", Boolean: &yes},
		{ID: uuid.New(), FieldID: optionsID, ParentID: &one.ID, Ordinal: 1, State: "scalar", Kind: "json", JSON: []byte(`["featured"]`)},
		{ID: uuid.New(), FieldID: optionsID, ParentID: &two.ID, Ordinal: 1, State: "scalar", Kind: "json", JSON: []byte(`["featured"]`)},
	}
	if _, err = validateValues(fields, values); !errors.Is(err, ErrInvalid) {
		t.Fatalf("true AND membership did not require the first row's descendant: %v", err)
	}
	values = append(values, FieldValue{ID: uuid.New(), FieldID: copyID, ParentID: &oneDetails.ID, State: "scalar", Kind: "text", Text: &label})
	if _, err = validateValues(fields, values); err != nil {
		t.Fatalf("another row or missing boolean activated a requirement: %v", err)
	}
	withGlobal := append(slices.Clone(values), FieldValue{ID: uuid.New(), FieldID: globalID, State: "scalar", Kind: "boolean", Boolean: &no})
	if _, err = validateValues(fields, withGlobal); !errors.Is(err, ErrInvalid) {
		t.Fatalf("explicit false did not activate the OR alternative: %v", err)
	}
	hidden := FieldValue{ID: uuid.New(), FieldID: copyID, ParentID: &twoDetails.ID, State: "scalar", Kind: "text", Text: &label}
	saved, err := validateValues(fields, append(values, hidden))
	if err != nil || !slices.ContainsFunc(saved, func(value FieldValue) bool { return value.ID == hidden.ID && *value.Text == label }) {
		t.Fatalf("hidden stored value was lost: %v", err)
	}
	if conditionMatches(FieldValue{}, FieldPredicate{Operator: FieldNotEqual, Value: "1"}) ||
		!conditionMatches(FieldValue{State: "scalar", Boolean: &no}, FieldPredicate{Operator: FieldNotEqual, Value: "1"}) {
		t.Fatal("missing boolean was treated as explicit false")
	}
}

func TestFieldConditionsRejectUnreachableController(t *testing.T) {
	left, right, controller, dependent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rule, err := NewFieldConditions([][]FieldPredicate{{{controller, FieldNotEmpty, ""}}})
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip FieldConditions
	if err = json.Unmarshal([]byte(rule), &roundTrip); err != nil || roundTrip != rule {
		t.Fatalf("condition codec is not comparable after JSON round-trip: %v", err)
	}
	fields := []FieldDefinition{
		{ID: left, Key: "left", Kind: "container", Layout: "rows"},
		{ID: right, Key: "right", Kind: "container", Layout: "rows"},
		{ID: controller, ParentID: left, Key: "choice", Kind: "text"},
		{ID: dependent, ParentID: right, Key: "input", Kind: "text", Conditions: rule},
	}
	if err = validateFields(fields); !errors.Is(err, ErrInvalid) {
		t.Fatalf("condition crossed between distinct repeater containers: %v", err)
	}
}

func TestFieldConditionEmptyScalar(t *testing.T) {
	empty, selected, zero := "", "a", "0"
	no, yes := false, true
	for _, tc := range []struct {
		name         string
		value        FieldValue
		wantEmpty    bool
		wantNonempty bool
	}{
		{"missing", FieldValue{}, true, false},
		{"null", FieldValue{State: "null"}, true, false},
		{"empty label", FieldValue{State: "scalar", Text: &empty}, true, false},
		{"chosen label", FieldValue{State: "scalar", Text: &selected}, false, true},
		{"text zero is a chosen label", FieldValue{State: "scalar", Text: &zero}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if conditionMatches(tc.value, FieldPredicate{Operator: FieldEmpty}) != tc.wantEmpty ||
				conditionMatches(tc.value, FieldPredicate{Operator: FieldNotEmpty}) != tc.wantNonempty {
				t.Fatal("wrong match for scalar emptiness")
			}
		})
	}
	if rule := (FieldPredicate{Operator: FieldUnchecked}); !conditionMatches(FieldValue{}, rule) ||
		!conditionMatches(FieldValue{State: "scalar", Boolean: &no}, rule) ||
		conditionMatches(FieldValue{State: "scalar", Boolean: &yes}, rule) {
		t.Fatal("wrong match for unchecked boolean")
	}
}
