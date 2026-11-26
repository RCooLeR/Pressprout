package storage

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestFieldColorContract(t *testing.T) {
	color := FieldDefinition{ID: uuid.New(), Key: "accent", Kind: "text", TextEditor: "color"}
	value := FieldValue{ID: uuid.New(), FieldID: color.ID, Kind: "text", State: "scalar"}
	for _, sample := range []struct {
		text  string
		valid bool
	}{{"", true}, {"#ABC9ef", true}, {"#abc9ef", true}, {"#abc", false}, {"#112233aa", false}, {"red", false}, {" #112233", false}, {"#112233\n", false}, {"rgba(1,2,3,1)", false}} {
		value.Text = &sample.text
		_, err := validateValues([]FieldDefinition{color}, []FieldValue{value})
		if (err == nil) != sample.valid || err != nil && !errors.Is(err, ErrInvalid) {
			t.Fatalf("validating %q produced %v", sample.text, err)
		}
		_, err = formValues([]FieldDefinition{color}, map[uuid.UUID]string{color.ID: sample.text}, uuid.New())
		if (err == nil) != sample.valid {
			t.Fatalf("public form validating %q produced %v", sample.text, err)
		}
	}
	plain := color
	plain.TextEditor = ""
	if _, err := validateValues([]FieldDefinition{plain}, []FieldValue{value}); err != nil {
		t.Fatal("ordinary text lost compatibility:", err)
	}
	if conflicts := fieldConflicts([]FieldDefinition{plain}, []FieldDefinition{color}); len(conflicts) != 1 {
		t.Fatal("color unexpectedly narrows a retained text field")
	}
	color.EditorDefault = `"#AbCdEf"`
	if err := validateFields([]FieldDefinition{color}); err != nil {
		t.Fatal(err)
	}
	color.EditorDefault = `"#abc"`
	if err := validateFields([]FieldDefinition{color}); !errors.Is(err, ErrInvalid) {
		t.Fatal("short color default accepted:", err)
	}
	color.EditorDefault, color.Required = "", true
	value.Text = new(string)
	if _, err := validateValues([]FieldDefinition{color}, []FieldValue{value}); !errors.Is(err, ErrInvalid) {
		t.Fatal("required color accepted an empty value:", err)
	}
}
