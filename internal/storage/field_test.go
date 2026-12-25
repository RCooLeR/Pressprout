package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func nestedFixture(rows int) ([]FieldDefinition, []FieldValue) {
	container, child := uuid.New(), uuid.New()
	layout := "repeater"
	fields := []FieldDefinition{{ID: container, Key: "rows", Kind: "container", Layout: layout}, {ID: child, ParentID: container, Key: "text", Kind: "text", Required: true, MaxLength: 20}}
	values := make([]FieldValue, 0, rows*2)
	for i := 0; i < rows; i++ {
		parent, row := uuid.New(), uuid.New()
		text := fmt.Sprintf("row %d", i)
		values = append(values, FieldValue{ID: uuid.New(), FieldID: child, ParentID: &parent, Ordinal: 0, State: "scalar", Kind: "text", Text: &text}, FieldValue{ID: parent, FieldID: container, RowID: &row, Ordinal: int64(i), State: "container", Kind: "container", Layout: &layout})
	}
	return fields, values
}

func TestContainerRowLimitsPerParent(t *testing.T) {
	fields, values := nestedFixture(2)
	parent := fields[0].ID
	groups := FieldDefinition{ID: uuid.New(), ParentID: parent, Key: "details", Kind: "container", Layout: "group", MinRows: 1, MaxRows: 1}
	fields = append(fields, groups)
	row := func(parent uuid.UUID, ordinal int64) FieldValue {
		rowID := uuid.New()
		return FieldValue{ID: uuid.New(), FieldID: groups.ID, ParentID: &parent, RowID: &rowID,
			Kind: "container", State: "container", Layout: &groups.Layout, Ordinal: ordinal}
	}
	values = append(values, row(values[1].ID, 1))
	if _, err := validateValues(fields, values); !errors.Is(err, ErrInvalid) {
		t.Fatal("each parent must independently satisfy the minimum")
	}
	values = append(values, row(values[3].ID, 1))
	if _, err := validateValues(fields, values); err != nil {
		t.Fatalf("a singleton in each parent must be accepted: %v", err)
	}
	if _, err := validateValues(fields, append(values, row(values[1].ID, 2))); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate singleton accepted")
	}
	controller := FieldDefinition{ID: uuid.New(), ParentID: parent, Key: "show_details", Kind: "boolean"}
	fields = append(fields, controller)
	rules, err := NewFieldConditions([][]FieldPredicate{{{controller.ID, FieldEqual, "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	fields[2].Conditions = rules
	visibleParent := values[1].ID
	checked := true
	input := FieldValue{ID: uuid.New(), FieldID: controller.ID, ParentID: &visibleParent, Ordinal: 2,
		Kind: "boolean", State: "scalar", Boolean: &checked}
	conditional := append(values[:5:5], input)
	if _, err := validateValues(fields, conditional); err != nil {
		t.Fatalf("hidden occurrence must waive the minimum: %v", err)
	}
	if _, err := validateValues(fields, append(conditional, row(values[3].ID, 1), row(values[3].ID, 2))); !errors.Is(err, ErrInvalid) {
		t.Fatal("hidden occurrence bypassed the structural maximum")
	}
}

func TestReferenceEditorSchema(t *testing.T) {
	prior := FieldDefinition{ID: uuid.New(), Kind: "reference", Key: "related"}
	field := prior
	field.ReferenceEditor = "article"
	if err := validateFields([]FieldDefinition{field}); err != nil {
		t.Fatal(err)
	}
	// Sites can enable the picker on a populated type without rewriting
	// retained revisions or changing the field's stable ID.
	if err := compatibleSchema([]FieldDefinition{prior}, []FieldDefinition{field}); err != nil {
		t.Fatal(err)
	}
	field.Kind = "text"
	if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("article picker on text field: %v", err)
	}
	field.Kind, field.ReferenceEditor = "reference", "unsupported"
	if err := validateFields([]FieldDefinition{field}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown reference editor: %v", err)
	}
	fallback := FieldDefinition{ID: uuid.New(), Kind: "reference", Key: "related_fallback", ReferenceEditor: "article", ReferenceList: true, FallbackDefaultLocale: true}
	if err := validateFields([]FieldDefinition{fallback}); err != nil {
		t.Fatalf("valid article fallback field rejected: %v", err)
	}
	fallbackCopy := fallback
	fallbackCopy.FallbackDefaultLocale = false
	if err := compatibleSchema([]FieldDefinition{fallbackCopy}, []FieldDefinition{fallback}); err != nil {
		t.Fatalf("enabling fallback_default_locale should be schema-compatible: %v", err)
	}
	fallback.ReferenceEditor = "image"
	if err := validateFields([]FieldDefinition{fallback}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("fallback_default_locale on image reference should fail: %v", err)
	}
}

func TestPrototypeValidationBounds(t *testing.T) {
	if err := validateFields(make([]FieldDefinition, MaxSchemaFields+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal("schema field bound missing")
	}
	if _, err := validateValues(nil, make([]FieldValue, MaxFieldValues+1)); !errors.Is(err, ErrInvalid) {
		t.Fatal("value bound missing")
	}
	fields, values := nestedFixture(1)
	fields[1].Key = "bad\x00key"
	if err := validateFields(fields); !errors.Is(err, ErrInvalid) {
		t.Fatal("NUL schema key accepted")
	}
	fields, values = nestedFixture(1)
	for _, text := range []string{"nul\x00text", string([]byte{0xff})} {
		values[0].Text = &text
		if _, err := validateValues(fields, values); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid portable text accepted")
		}
	}
	var nested []FieldDefinition
	parent := uuid.Nil
	for i := 0; i < MaxNestingDepth+2; i++ {
		id := uuid.New()
		nested = append(nested, FieldDefinition{ID: id, ParentID: parent, Key: "row", Kind: "container", Layout: "repeater"})
		parent = id
	}
	if err := validateFields(nested); !errors.Is(err, ErrInvalid) {
		t.Fatal("schema depth bound missing")
	}
	text := strings.Repeat("a", MaxSnapshotBytes+1)
	id := uuid.New()
	if _, err := validateValues([]FieldDefinition{{ID: id, Key: "large", Kind: "text"}}, []FieldValue{{ID: uuid.New(), FieldID: id, Kind: "text", State: "scalar", Text: &text}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("aggregate payload bound missing")
	}
}

func TestDeepestSchemaOccurrenceCanBeSaved(t *testing.T) {
	var fields []FieldDefinition
	var values []FieldValue
	var parent *uuid.UUID
	var parentField uuid.UUID
	layout := "group"
	for depth := 0; depth <= MaxNestingDepth; depth++ {
		field := FieldDefinition{ID: uuid.New(), ParentID: parentField, Key: "nested", Kind: "container", Layout: layout}
		rowID := uuid.New()
		value := FieldValue{ID: uuid.New(), FieldID: field.ID, ParentID: parent, State: "container", Kind: "container", Layout: &layout, RowID: &rowID}
		fields = append(fields, field)
		values = append(values, value)
		parent, parentField = &value.ID, field.ID
	}
	if _, err := validateValues(fields, values); err != nil {
		t.Fatalf("a valid leaf at the schema depth limit was rejected: %v", err)
	}
}

func TestRequiredAndNullContainer(t *testing.T) {
	fields, values := nestedFixture(1)
	values[0].State = "null"
	values[0].Text = nil
	if _, err := validateValues(fields, values); !errors.Is(err, ErrInvalid) {
		t.Fatal("required null accepted")
	}
	fields, values = nestedFixture(1)
	null := FieldValue{ID: uuid.New(), FieldID: fields[0].ID, Kind: "container", State: "null", Ordinal: 1}
	for _, input := range [][]FieldValue{append(append([]FieldValue(nil), values...), null), append([]FieldValue{null}, values...)} {
		if _, err := validateValues(fields, input); !errors.Is(err, ErrInvalid) {
			t.Fatal("null container coexists with rows")
		}
	}
	fields[1].Required = false
	if _, err := validateValues(fields, []FieldValue{null}); err != nil {
		t.Fatal("optional null container rejected", err)
	}
}

func TestPortableJSONAndLocales(t *testing.T) {
	for _, raw := range []string{`{"x":"\u0000"}`, `{"\u0000":1}`, `"\ud800"`, `"\udc00"`, `"\ud800\u0041"`, string([]byte{'"', 0xff, '"'}), strings.Repeat("[", MaxNestingDepth+2) + "0" + strings.Repeat("]", MaxNestingDepth+2), `"` + strings.Repeat("a", MaxJSONBytes) + `"`} {
		if validJSON([]byte(raw)) {
			t.Errorf("invalid JSON accepted (length %d)", len(raw))
		}
	}
	for _, raw := range []string{`"\ud83d\ude00"`, `"\\ud800"`, `{"z":1.00,"a":[]}`} {
		if !validJSON([]byte(raw)) {
			t.Errorf("valid JSON rejected: %s", raw)
		}
	}
	canonical, err := validatedJSON([]byte(` {"z":1.00,"a":[]} `))
	if err != nil || string(canonical) != `{"a":[],"z":1.00}` {
		t.Fatalf("canonical JSON: %s %v", canonical, err)
	}
	for raw, want := range map[string]string{"EN-us": "en-US", "uk": "uk", "zh-hant": "zh-Hant"} {
		got, err := normalizeLocale(raw)
		if err != nil || got != want {
			t.Fatalf("locale %s normalized to %s: %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "en_US", "en us", "en--US", "en\x00"} {
		if _, err := normalizeLocale(raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid locale %q accepted", raw)
		}
	}
}

func TestValuesParentFirstAndTyped(t *testing.T) {
	fields, values := nestedFixture(500)
	ordered, err := validateValues(fields, values)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uuid.UUID]bool{}
	for _, v := range ordered {
		if v.ParentID != nil && !seen[*v.ParentID] {
			t.Fatal("child precedes parent")
		}
		seen[v.ID] = true
	}
	broken := append([]FieldValue(nil), values...)
	broken[0].ParentID = new(uuid.UUID)
	if _, err = validateValues(fields, broken); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-snapshot parent accepted: %v", err)
	}
	broken = append([]FieldValue(nil), values...)
	n := int64(1)
	broken[0].Integer = &n
	if _, err = validateValues(fields, broken); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mixed payload accepted: %v", err)
	}
	if _, err = validateValues(fields, values[1:]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing required child accepted: %v", err)
	}
}

func TestJSONValidation(t *testing.T) {
	for _, raw := range []string{`{"a":1,"a":2}`, `{"a":{"b":1,"b":2}}`, `NaN`, `{} []`, `[1,]`} {
		if validJSON([]byte(raw)) {
			t.Errorf("accepted %s", raw)
		}
	}
	if !validJSON([]byte(`{"a":[null,1,"",{}]}`)) {
		t.Fatal("rejected valid JSON")
	}
}

func BenchmarkValues500Rows(b *testing.B) {
	fields, values := nestedFixture(500)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := validateValues(fields, values); err != nil {
			b.Fatal(err)
		}
	}
}

func TestValidateValuesReturnsFieldValidationError(t *testing.T) {
	fields, values := nestedFixture(1)
	fields[0].MaxRows = 1
	fields[1].MaxLength = 5

	tooLong := "exceeds five chars"
	longValues := append([]FieldValue(nil), values...)
	longValues[0].Text = &tooLong
	_, err := validateValues(fields, longValues)
	fv, ok := errors.AsType[*FieldValidationError](err)
	if !ok || !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected *FieldValidationError wrapping ErrInvalid, got %T %v", err, err)
	}
	if fv.ValueID != longValues[0].ID || fv.FieldID != fields[1].ID || fv.FieldKey != "text" || !strings.Contains(fv.Reason, "maximum length") {
		t.Fatalf("unexpected max length detail: %+v", fv)
	}

	// Missing required child inside an existing container.
	missingChild := []FieldValue{values[1]}
	_, err = validateValues(fields, missingChild)
	fv, ok = errors.AsType[*FieldValidationError](err)
	if !ok || fv.FieldID != fields[1].ID || fv.FieldKey != "text" || fv.ParentID != values[1].ID || !strings.Contains(fv.Reason, "missing required") {
		t.Fatalf("unexpected missing required detail: %+v", fv)
	}

	// Exceeding MaxRows on container.
	row2, parent2 := uuid.New(), uuid.New()
	layout := "repeater"
	okText := "ok"
	overMax := append(append([]FieldValue(nil), values...),
		FieldValue{ID: parent2, FieldID: fields[0].ID, RowID: &row2, Ordinal: 1, State: "container", Kind: "container", Layout: &layout},
		FieldValue{ID: uuid.New(), FieldID: fields[1].ID, ParentID: &parent2, Ordinal: 0, State: "scalar", Kind: "text", Text: &okText},
	)
	overMax[0].Text = &okText
	_, err = validateValues(fields, overMax)
	fv, ok = errors.AsType[*FieldValidationError](err)
	if !ok || fv.ValueID != parent2 || fv.FieldKey != "rows" || !strings.Contains(fv.Reason, "maximum") {
		t.Fatalf("unexpected max rows detail: %+v", fv)
	}

	// Specific format and range reasons.
	emailField := FieldDefinition{ID: uuid.New(), Key: "contact_email", Kind: "text", Presentation: FieldPresentation{Format: "email"}}
	badEmail := "not-an-email"
	_, err = validateValues([]FieldDefinition{emailField}, []FieldValue{{ID: uuid.New(), FieldID: emailField.ID, State: "scalar", Kind: "text", Text: &badEmail}})
	fv, ok = errors.AsType[*FieldValidationError](err)
	if !ok || fv.FieldKey != "contact_email" || !strings.Contains(fv.Reason, "email") {
		t.Fatalf("unexpected email error: %+v (%v)", fv, err)
	}

	rangeField := FieldDefinition{ID: uuid.New(), Key: "score", Kind: "integer", Presentation: FieldPresentation{Control: "range", RangeMin: "1", RangeMax: "5", RangeStep: "1"}}
	outOfRange := int64(9)
	_, err = validateValues([]FieldDefinition{rangeField}, []FieldValue{{ID: uuid.New(), FieldID: rangeField.ID, State: "scalar", Kind: "integer", Integer: &outOfRange}})
	fv, ok = errors.AsType[*FieldValidationError](err)
	if !ok || fv.FieldKey != "score" || !strings.Contains(fv.Reason, "between 1 and 5") {
		t.Fatalf("unexpected range error: %+v (%v)", fv, err)
	}

	reqTextField := FieldDefinition{ID: uuid.New(), Key: "headline", Kind: "text", Required: true}
	blank := "   "
	err = validatePublicationValues([]FieldDefinition{reqTextField}, []FieldValue{{ID: uuid.New(), FieldID: reqTextField.ID, State: "scalar", Kind: "text", Text: &blank}})
	fv, ok = errors.AsType[*FieldValidationError](err)
	if !ok || fv.FieldKey != "headline" || !strings.Contains(fv.Reason, "blank") {
		t.Fatalf("unexpected blank required text error: %+v (%v)", fv, err)
	}
}
