package storage

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestEditorDefaultRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		kind, input, literal string
	}{
		{"text", "", ""},
		{"text", `""`, `""`},
		{"text", ` "\u003c & welcome" `, `"\u003c \u0026 welcome"`},
		{"boolean", `false`, `false`},
		{"json", `[ ]`, `[]`},
		{"json", ` ["second", "first"] `, `["second","first"]`},
	} {
		t.Run(tt.kind+tt.input, func(t *testing.T) {
			field := FieldDefinition{ID: uuid.New(), Key: "value", Kind: tt.kind, ChoiceList: tt.kind == "json"}
			if tt.input != "" {
				var err error
				field.EditorDefault, err = NewFieldDefault([]byte(tt.input))
				if err != nil || string(field.EditorDefault) != tt.literal {
					t.Fatalf("default = %q, %v. Want %q", field.EditorDefault, err, tt.literal)
				}
			}
			fields := []FieldDefinition{field}
			for _, marshal := range []func(any) ([]byte, error){json.Marshal, func(value any) ([]byte, error) { return jsonv2.Marshal(value) }} {
				raw, err := marshal(fields)
				if err != nil || strings.Contains(string(raw), `"editor_default":`) != (tt.input != "") {
					t.Fatalf("bad default encoding: %s, %v", raw, err)
				}
				decoded, err := decodeSchemaDefinition(raw)
				if err != nil || !slices.Equal(fields, decoded) {
					t.Fatalf("default did not survive retained schema round trip: %+v, %v", decoded, err)
				}
				if err := jsonv2.Unmarshal(raw, &decoded, jsonv2.RejectUnknownMembers(true)); err != nil || !slices.Equal(fields, decoded) {
					t.Fatalf("default did not survive API request decoding: %+v, %v", decoded, err)
				}
			}
		})
	}
}

func TestEditorDefaultValidation(t *testing.T) {
	for _, raw := range []string{"", `null`, `42`, `{}`, `["a","\u0061"]`, `[null]`, `[true]`, `"\u0000"`, `"\ud800"`, "\"\xff\""} {
		if _, err := NewFieldDefault([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted malformed or unsupported default %q: %v", raw, err)
		}
	}
	options, err := NewFieldChoices([]FieldChoice{{Value: "猫", Label: "Cat"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		kind, input string
		choiceList  bool
		choices     FieldChoices
		valid       bool
	}{
		{"text", `"猫"`, false, options, true},
		{"text", `"x"`, false, options, false},
		{"text", `"猫猫"`, false, "", false},
		{"text", `true`, false, "", false},
		{"boolean", `"false"`, false, "", false},
		{"json", `["猫"]`, true, options, true},
		{"json", `["x"]`, true, options, false},
		{"json", `["猫猫"]`, true, "", false},
		{"json", `["猫"]`, false, "", false},
		{"json", `"猫"`, true, options, false},
		{"reference", `"猫"`, false, "", false},
		{"container", `"猫"`, false, "", false},
	} {
		field := FieldDefinition{ID: uuid.New(), Key: "value", Kind: tt.kind, ChoiceList: tt.choiceList,
			Choices: tt.choices, MaxLength: 1, EditorDefault: FieldDefault(tt.input)}
		if tt.kind == "container" {
			field.Layout = "repeater"
		}
		if err := validateFields([]FieldDefinition{field}); (err == nil) != tt.valid {
			t.Errorf("validation of %s default %s (choice list %t) = %v. Want valid %t", tt.kind, tt.input, tt.choiceList, err, tt.valid)
		}
	}
}

func TestEditorDefaultEvolutionPreservesValues(t *testing.T) {
	field := FieldDefinition{ID: uuid.New(), Key: "value", Kind: "text", Filterable: true}
	current := []FieldDefinition{field}
	for _, editorDefault := range []FieldDefault{`"initial"`, `"changed"`, ""} {
		field.EditorDefault = editorDefault
		desired := []FieldDefinition{field}
		if err := compatibleSchema(current, desired); err != nil {
			t.Fatalf("default change was blocked: %v", err)
		}
		if slices.Equal(current, desired) {
			t.Fatal("default change must create a new schema version")
		}
		if added, removed := schemaProjectionChanges(current, desired); len(added)+len(removed) != 0 {
			t.Fatalf("default change affected projections: %v, %v", added, removed)
		}
		if values, err := validateValues(desired, nil); err != nil || len(values) != 0 {
			t.Fatalf("missing field got materialized: %v, %v", values, err)
		}
		blank := ""
		existing := []FieldValue{{ID: uuid.New(), FieldID: field.ID, Kind: "text", State: "scalar", Text: &blank}}
		if values, err := validateValues(desired, existing); err != nil || len(values) != 1 || *values[0].Text != "" {
			t.Fatalf("existing blank changed: %v, %v", values, err)
		}
		current = desired
	}
}
