package storage

import (
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestFieldChoiceWireAndCompatibility(t *testing.T) {
	options := func(spec ...FieldChoice) FieldChoices {
		t.Helper()
		choices, err := NewFieldChoices(spec)
		if err != nil {
			t.Fatal(err)
		}
		return choices
	}
	active := FieldDefinition{ID: uuid.New(), Key: "status", Kind: "text",
		Choices: options(FieldChoice{"a", "<first>"}, FieldChoice{"", "Empty"})}
	old := active
	old.Choices = ""
	for _, input := range []FieldDefinition{active, old} {
		raw, err := jsonv1.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var result FieldDefinition
		if err := jsonv2.Unmarshal(raw, &result); err != nil || result != input {
			t.Fatalf("wire round-trip: %s, %v", raw, err)
		}
	}
	change := active
	change.Choices = options(FieldChoice{"", "No selection"}, FieldChoice{"a", "First"}, FieldChoice{"b", "Second"})
	if err := compatibleSchema([]FieldDefinition{active}, []FieldDefinition{change}); err != nil {
		t.Fatal(err)
	}
	if err := compatibleSchema([]FieldDefinition{change}, []FieldDefinition{old}); err != nil {
		t.Fatal(err)
	}
	for _, changes := range [][2]FieldDefinition{{old, active}, {change, active}} {
		conflicts := fieldConflicts(changes[:1], changes[1:])
		if len(conflicts) != 1 || conflicts[0].Code != "choice_contract_narrowed" {
			t.Fatalf("expected choice narrowing conflict, got %#v", conflicts)
		}
	}
	value := ""
	row := FieldValue{ID: uuid.New(), FieldID: active.ID, Kind: "text", State: "scalar", Text: &value}
	raw, err := encodeFieldValues([]FieldDefinition{active}, []FieldValue{row})
	if err != nil {
		t.Fatal(err)
	}
	prior, err := decodeFieldValues(raw)
	if err != nil || len(prior) != 1 || prior[0].Text == nil || *prior[0].Text != "" {
		t.Fatalf("historical token was not retained: %#v, %v", prior, err)
	}
	if _, err := encodeFieldValues([]FieldDefinition{change}, prior); err != nil {
		t.Fatal(err)
	}
	value = "<first>"
	if _, err := encodeFieldValues([]FieldDefinition{active}, []FieldValue{row}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected label to be rejected as a token, got %v", err)
	}
	if _, err := encodeFieldValues([]FieldDefinition{old}, []FieldValue{row}); err != nil {
		t.Fatal(err)
	}
}

func TestFieldChoiceInvalidDefinitions(t *testing.T) {
	for _, raw := range []string{`[{"label":"Missing value"}]`, `[{"value":"x","label":null}]`, `[{"value":"x","label":"One"},{"value":"x","label":"Two"}]`} {
		var choices FieldChoices
		if err := jsonv1.Unmarshal([]byte(raw), &choices); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected malformed choice list to be rejected: %s, %v", raw, err)
		}
	}
	choices, err := NewFieldChoices([]FieldChoice{{"long", "Long"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []FieldDefinition{
		{ID: uuid.New(), Key: "state", Kind: "integer", Choices: choices},
		{ID: uuid.New(), Key: "state", Kind: "text", Choices: choices, MaxLength: 3},
	} {
		if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected incompatible constraint to be rejected: %v", err)
		}
	}
}

func TestFieldChoiceListValues(t *testing.T) {
	choices, err := NewFieldChoices([]FieldChoice{{"a", "Alpha"}, {"b", "Beta"}})
	if err != nil {
		t.Fatal(err)
	}
	field := FieldDefinition{ID: uuid.New(), Key: "labels", Kind: "json", ChoiceList: true, Choices: choices}
	value := FieldValue{ID: uuid.New(), FieldID: field.ID, Kind: "json", State: "scalar"}
	for _, raw := range []string{`[]`, `["b","a"]`} {
		value.JSON = []byte(raw)
		snapshot, err := encodeFieldValues([]FieldDefinition{field}, []FieldValue{value})
		if err != nil {
			t.Fatal(err)
		}
		stored, err := decodeFieldValues(snapshot)
		if err != nil || len(stored) != 1 || string(stored[0].JSON) != raw {
			t.Fatalf("choice list did not round-trip: %#v, %v", stored, err)
		}
	}
	for _, raw := range []string{`null`, `{}`, `[null]`, `[3]`, `["a","a"]`, `["Alpha"]`} {
		value.JSON = []byte(raw)
		if _, err := encodeFieldValues([]FieldDefinition{field}, []FieldValue{value}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected invalid choice list %s to be rejected: %v", raw, err)
		}
	}
	field.Choices = "" // Runtime-defined lists can retain their source tokens.
	value.JSON = []byte(`["arbitrary"]`)
	if _, err := encodeFieldValues([]FieldDefinition{field}, []FieldValue{value}); err != nil {
		t.Fatal(err)
	}
}
