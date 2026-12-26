package storage

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestNumericFieldBoundsValidationAndEvolution(t *testing.T) {
	intID := uuid.New()
	decID := uuid.New()
	fields := []FieldDefinition{
		{ID: intID, Key: "reading_time", Kind: "integer", MinValue: "1", MaxValue: "120"},
		{ID: decID, Key: "score", Kind: "decimal", MinValue: "0.5", MaxValue: "9.5"},
	}

	i64 := func(v int64) *int64 { return &v }
	str := func(v string) *string { return &v }

	// In-range values pass.
	if _, err := validateValues(fields, []FieldValue{
		{ID: uuid.New(), FieldID: intID, Kind: "integer", State: "scalar", Ordinal: 0, Integer: i64(5)},
		{ID: uuid.New(), FieldID: decID, Kind: "decimal", State: "scalar", Ordinal: 1, Decimal: str("7.25")},
	}); err != nil {
		t.Fatalf("in-range values rejected: %v", err)
	}

	// Below integer min rejected with FieldValidationError.
	_, err := validateValues(fields, []FieldValue{
		{ID: uuid.New(), FieldID: intID, Kind: "integer", State: "scalar", Ordinal: 0, Integer: i64(0)},
	})
	var fvErr *FieldValidationError
	if !errors.As(err, &fvErr) || fvErr.FieldID != intID || !strings.Contains(fvErr.Reason, "at least 1") {
		t.Fatalf("below-min integer err = %v, want FieldValidationError naming reading_time", err)
	}

	// Negative integer rejected.
	_, err = validateValues(fields, []FieldValue{
		{ID: uuid.New(), FieldID: intID, Kind: "integer", State: "scalar", Ordinal: 0, Integer: i64(-3)},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative integer err = %v, want ErrInvalid", err)
	}

	// Above decimal max rejected.
	_, err = validateValues(fields, []FieldValue{
		{ID: uuid.New(), FieldID: decID, Kind: "decimal", State: "scalar", Ordinal: 0, Decimal: str("9.51")},
	})
	if !errors.As(err, &fvErr) || fvErr.FieldID != decID || !strings.Contains(fvErr.Reason, "at most 9.5") {
		t.Fatalf("above-max decimal err = %v, want FieldValidationError naming score", err)
	}

	// Invalid schema definitions rejected.
	for _, bad := range [][]FieldDefinition{
		{{ID: uuid.New(), Key: "bad_int", Kind: "integer", MinValue: "1.5"}},
		{{ID: uuid.New(), Key: "inverted", Kind: "integer", MinValue: "10", MaxValue: "5"}},
		{{ID: uuid.New(), Key: "wrong_kind", Kind: "text", MinValue: "1"}},
	} {
		if _, err := validateValues(bad, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad schema %+v accepted: %v", bad, err)
		}
	}

	// Schema evolution: widening allowed, narrowing rejected.
	site, typ := uuid.New(), uuid.New()
	base := TypeDefinition{SiteID: site, TypeID: typ, Namespace: "core", Key: "post", Label: "Post", Fields: fields}
	widened := base
	widened.Fields = []FieldDefinition{
		{ID: intID, Key: "reading_time", Kind: "integer", MinValue: "0", MaxValue: "240"},
		{ID: decID, Key: "score", Kind: "decimal"},
	}
	if conflicts := CompareTypeDefinitions(base, widened); len(conflicts) != 0 {
		t.Fatalf("widening bounds reported conflicts: %+v", conflicts)
	}
	narrowed := base
	narrowed.Fields = []FieldDefinition{
		{ID: intID, Key: "reading_time", Kind: "integer", MinValue: "2", MaxValue: "120"},
		{ID: decID, Key: "score", Kind: "decimal", MinValue: "0.5", MaxValue: "9.5"},
	}
	if conflicts := CompareTypeDefinitions(base, narrowed); len(conflicts) != 1 || conflicts[0].Code != "field_contract_changed" {
		t.Fatalf("narrowing bounds conflicts = %+v, want field_contract_changed", conflicts)
	}
}

func TestFieldTargetTypesValidationAndJSON(t *testing.T) {
	tt, err := NewFieldTargetTypes([]string{"news", "library/case-study"})
	if err != nil {
		t.Fatalf("NewFieldTargetTypes: %v", err)
	}
	if !tt.Matches("core", "news") || !tt.Matches("library", "case-study") || tt.Matches("core", "case-study") || tt.Matches("core", "page") {
		t.Fatalf("unexpected Matches results for %q", tt)
	}
	raw, err := json.Marshal(FieldDefinition{
		ID: uuid.New(), Key: "related", Kind: "reference", ReferenceEditor: "article", TargetTypes: tt,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"target_types":["news","library/case-study"]`) {
		t.Fatalf("unexpected marshaled JSON: %s", raw)
	}
	var decoded FieldDefinition
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.TargetTypes != tt {
		t.Fatalf("decoded TargetTypes = %q, want %q", decoded.TargetTypes, tt)
	}
	// Reject target_types on non-article reference field.
	if _, err := validateValues([]FieldDefinition{
		{ID: uuid.New(), Key: "img", Kind: "reference", ReferenceEditor: "image", TargetTypes: tt},
	}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("target_types on image ref = %v, want ErrInvalid", err)
	}
}

func TestDraftFieldSearchTextStripsHTMLAndScripts(t *testing.T) {
	plain := "Quarterly patent forecast"
	rich := `<h2 id="summary">Executive Summary</h2><p>Alpha <strong>beta</strong></p><script>secretToken()</script><style>.hidden{color:red}</style>`
	values := []FieldValue{
		{ID: uuid.New(), FieldID: uuid.New(), Kind: "text", State: "scalar", Text: &plain},
		{ID: uuid.New(), FieldID: uuid.New(), Kind: "text", State: "scalar", Text: &rich},
	}
	got := draftFieldSearchText(values)
	for _, want := range []string{"Quarterly patent forecast", "Executive Summary", "Alpha", "beta"} {
		if !strings.Contains(got, want) {
			t.Fatalf("draftFieldSearchText missing %q in %q", want, got)
		}
	}
	for _, forbid := range []string{"<h2", "secretToken", ".hidden"} {
		if strings.Contains(got, forbid) {
			t.Fatalf("draftFieldSearchText leaked %q in %q", forbid, got)
		}
	}
}
