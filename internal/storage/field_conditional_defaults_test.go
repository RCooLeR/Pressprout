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

func TestConditionalDefaultsRoundTripAndScope(t *testing.T) {
	flag := FieldDefinition{ID: uuid.New(), Key: "featured", Kind: "boolean"}
	row := FieldDefinition{ID: uuid.New(), Key: "rows", Kind: "container", Layout: "repeater"}
	title := FieldDefinition{ID: uuid.New(), ParentID: row.ID, Key: "title", Kind: "text", EditorDefault: `"regular"`}
	priority := ConditionalDefault{[][]FieldPredicate{{{flag.ID, FieldEqual, "1"}}}, `"urgent"`}
	other := ConditionalDefault{[][]FieldPredicate{{{flag.ID, FieldUnchecked, ""}}}, `""`}
	var err error
	title.ConditionalDefaults, err = NewConditionalDefaults([]ConditionalDefault{priority, other})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{flag, row, title}
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, func(v any) ([]byte, error) { return jsonv2.Marshal(v) }} {
		raw, err := marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeSchemaDefinition(raw)
		if err != nil || !slices.Equal(fields, decoded) || strings.Count(string(raw), `"conditional_defaults":`) != 1 {
			t.Fatalf("rules were lost in retained schema: %s, %v", raw, err)
		}
		if err := jsonv2.Unmarshal(raw, &decoded, jsonv2.RejectUnknownMembers(true)); err != nil || !slices.Equal(decoded, fields) {
			t.Fatalf("schema API round trip: %v", err)
		}
	}
	previous := slices.Clone(fields)
	previous[2].ConditionalDefaults = ""
	if err := compatibleSchema(previous, fields); err != nil {
		t.Fatalf("insertion rules should be compatible with earlier values: %v", err)
	}
	if added, removed := schemaProjectionChanges(previous, fields); len(added)+len(removed) != 0 {
		t.Fatal("insertion rules caused a projection rebuild")
	}
	if values, err := validateValues(fields, nil); err != nil || len(values) != 0 {
		t.Fatal("save materialized an insertion default", err)
	}
	title.ParentID, flag.ParentID = uuid.Nil, row.ID
	if err := validateFields([]FieldDefinition{flag, row, title}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a controller in an unrelated row: %v", err)
	}
	flag.ParentID = uuid.Nil
	title.Choices = `[{"value":"regular","label":"Regular"}]`
	if err := validateFields([]FieldDefinition{flag, title}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a conditional value outside the target choices: %v", err)
	}
}

func TestConditionalDefaultBounds(t *testing.T) {
	controller := uuid.New()
	rule := ConditionalDefault{[][]FieldPredicate{{{controller, FieldNotEmpty, ""}}}, "false"}
	for _, input := range []string{`null`, `{}`, `[{}]`, `[{"when":[],"value":"x"}]`,
		`[{"when":[[]],"value":true}]`, `[{"when":[[{"field_id":"` + controller.String() + `","operator":"!=empty"}]],"value":false,"extra":1}]`} {
		var result ConditionalDefaults
		if err := json.Unmarshal([]byte(input), &result); !errors.Is(err, ErrInvalid) {
			t.Fatalf("decoded invalid rules %s: %v", input, err)
		}
	}
	if _, err := NewConditionalDefaults(slices.Repeat([]ConditionalDefault{rule}, maxConditionalDefaults+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal("unbounded insertion rule list", err)
	}
}

func TestConditionalDefaultsProjectHiddenControllers(t *testing.T) {
	hidden := FieldDefinition{ID: uuid.New(), Key: "private", Kind: "text", EditRoles: `["admin"]`, HideWhenRestricted: true}
	visible := FieldDefinition{ID: uuid.New(), Key: "visible", Kind: "text"}
	target := FieldDefinition{ID: uuid.New(), Key: "target", Kind: "text"}
	safe := ConditionalDefault{[][]FieldPredicate{{{visible.ID, FieldNotEmpty, ""}}}, `"headline"`}
	privileged := ConditionalDefault{[][]FieldPredicate{safe.When[0], {{hidden.ID, FieldEqual, "private comparison"}}}, `"private initial text"`}
	var err error
	target.ConditionalDefaults, err = NewConditionalDefaults([]ConditionalDefault{privileged, safe})
	if err != nil {
		t.Fatal(err)
	}
	fields := []FieldDefinition{hidden, visible, target}
	projected, _ := ProjectEditorialSchema(fields, "editor")
	publicRules, err := projected[1].ConditionalDefaults.rules()
	if err != nil || len(projected) != 2 || len(publicRules) != 1 || publicRules[0].Value != safe.Value ||
		strings.Contains(string(projected[1].ConditionalDefaults), "private") {
		t.Fatalf("incorrect editorial schema projection: %+v, %v", projected, err)
	}
	form, err := formFields(fields, []uuid.UUID{target.ID})
	if err != nil || len(form) != 1 || form[0].ConditionalDefaults != "" {
		t.Fatalf("private desk rules in public form: %+v, %v", form, err)
	}
	if edition := sharedDefinitions(fields, map[uuid.UUID]string{target.ID: TranslationShared}); len(edition) != 1 || edition[0].ConditionalDefaults != "" {
		t.Fatalf("insertion rules carried into value-only shared schema: %+v", edition)
	}
	admin, _ := ProjectEditorialSchema(fields, "admin")
	if admin[2] != target {
		t.Fatal("admin lost the full ordered rule list")
	}
}
