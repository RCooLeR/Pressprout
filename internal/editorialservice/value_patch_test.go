package editorialservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type patchFixture struct {
	defs            []storage.FieldDefinition
	values          []storage.FieldValue
	fSummary        uuid.UUID
	fCount          uuid.UUID
	fAmount         uuid.UUID
	fPrice          uuid.UUID
	fFlag           uuid.UUID
	fDate           uuid.UUID
	fInstant        uuid.UUID
	fRef            uuid.UUID
	fChoice         uuid.UUID
	fChoiceList     uuid.UUID
	fBlocks         uuid.UUID
	fStatement      uuid.UUID
	fStmtTitle      uuid.UUID
	fStmtNote       uuid.UUID
	vSummary        uuid.UUID
	vCount          uuid.UUID
	vAmount         uuid.UUID
	vPrice          uuid.UUID
	vFlag           uuid.UUID
	vDate           uuid.UUID
	vInstant        uuid.UUID
	vRef            uuid.UUID
	vChoice         uuid.UUID
	vChoiceList     uuid.UUID
	blockRows       []uuid.UUID
	blockLayouts    []uuid.UUID
	blockTitleIDs   []uuid.UUID
	blockNoteIDs    []uuid.UUID
}

func newPatchFixture(t *testing.T, blockCount, maxBlocks int) patchFixture {
	t.Helper()
	f := patchFixture{
		fSummary:    uuid.New(),
		fCount:      uuid.New(),
		fAmount:     uuid.New(),
		fPrice:      uuid.New(),
		fFlag:       uuid.New(),
		fDate:       uuid.New(),
		fInstant:    uuid.New(),
		fRef:        uuid.New(),
		fChoice:     uuid.New(),
		fChoiceList: uuid.New(),
		fBlocks:     uuid.New(),
		fStatement:  uuid.New(),
		fStmtTitle:  uuid.New(),
		fStmtNote:   uuid.New(),
	}
	choices, err := storage.NewFieldChoices([]storage.FieldChoice{{Value: "alpha", Label: "Alpha"}, {Value: "beta", Label: "Beta"}, {Value: "gamma", Label: "Gamma"}})
	if err != nil {
		t.Fatal(err)
	}
	f.defs = []storage.FieldDefinition{
		{ID: f.fSummary, Key: "summary", Kind: "text"},
		{ID: f.fCount, Key: "count", Kind: "integer"},
		{ID: f.fAmount, Key: "amount", Kind: "decimal"},
		{ID: f.fPrice, Key: "price", Kind: "price"},
		{ID: f.fFlag, Key: "featured", Kind: "boolean"},
		{ID: f.fDate, Key: "event_date", Kind: "date"},
		{ID: f.fInstant, Key: "published_at", Kind: "instant"},
		{ID: f.fRef, Key: "related", Kind: "reference"},
		{ID: f.fChoice, Key: "tier", Kind: "text", Choices: choices},
		{ID: f.fChoiceList, Key: "tags", Kind: "json", ChoiceList: true, Choices: choices},
		{ID: f.fBlocks, Key: "blocks", Kind: "container", Layout: "blocks", OneLayout: true, MaxRows: maxBlocks},
		{ID: f.fStatement, ParentID: f.fBlocks, Key: "statement", Kind: "container", Layout: "statement"},
		{ID: f.fStmtTitle, ParentID: f.fStatement, Key: "title", Kind: "text", Required: true},
		{ID: f.fStmtNote, ParentID: f.fStatement, Key: "note", Kind: "text"},
	}

	strPtr := func(s string) *string { return &s }
	intPtr := func(n int64) *int64 { return &n }
	boolPtr := func(b bool) *bool { return &b }
	ts := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	ref := uuid.New()
	f.vSummary, f.vCount, f.vAmount, f.vPrice = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.vFlag, f.vDate, f.vInstant, f.vRef = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.vChoice, f.vChoiceList = uuid.New(), uuid.New()

	f.values = []storage.FieldValue{
		{ID: f.vSummary, FieldID: f.fSummary, Ordinal: 0, State: "scalar", Kind: "text", Text: strPtr("Initial summary")},
		{ID: f.vCount, FieldID: f.fCount, Ordinal: 1, State: "scalar", Kind: "integer", Integer: intPtr(42)},
		{ID: f.vAmount, FieldID: f.fAmount, Ordinal: 2, State: "scalar", Kind: "decimal", Decimal: strPtr("19.95")},
		{ID: f.vPrice, FieldID: f.fPrice, Ordinal: 3, State: "scalar", Kind: "price", Decimal: strPtr("99.00"), Currency: strPtr("EUR")},
		{ID: f.vFlag, FieldID: f.fFlag, Ordinal: 4, State: "scalar", Kind: "boolean", Boolean: boolPtr(false)},
		{ID: f.vDate, FieldID: f.fDate, Ordinal: 5, State: "scalar", Kind: "date", Date: strPtr("2026-01-15")},
		{ID: f.vInstant, FieldID: f.fInstant, Ordinal: 6, State: "scalar", Kind: "instant", Instant: &ts},
		{ID: f.vRef, FieldID: f.fRef, Ordinal: 7, State: "scalar", Kind: "reference", Reference: &ref},
		{ID: f.vChoice, FieldID: f.fChoice, Ordinal: 8, State: "scalar", Kind: "text", Text: strPtr("alpha")},
		{ID: f.vChoiceList, FieldID: f.fChoiceList, Ordinal: 9, State: "scalar", Kind: "json", JSON: json.RawMessage(`["alpha"]`)},
	}

	blocksLayout, stmtLayout := "blocks", "statement"
	for i := 0; i < blockCount; i++ {
		rowValID, rowID := uuid.New(), uuid.New()
		layoutValID, layoutRowID := uuid.New(), uuid.New()
		titleID, noteID := uuid.New(), uuid.New()
		f.blockRows = append(f.blockRows, rowValID)
		f.blockLayouts = append(f.blockLayouts, layoutValID)
		f.blockTitleIDs = append(f.blockTitleIDs, titleID)
		f.blockNoteIDs = append(f.blockNoteIDs, noteID)
		f.values = append(f.values,
			storage.FieldValue{ID: rowValID, FieldID: f.fBlocks, RowID: &rowID, Ordinal: int64(10 + i), State: "container", Kind: "container", Layout: &blocksLayout},
			storage.FieldValue{ID: layoutValID, FieldID: f.fStatement, ParentID: &rowValID, RowID: &layoutRowID, Ordinal: 0, State: "container", Kind: "container", Layout: &stmtLayout},
			storage.FieldValue{ID: titleID, FieldID: f.fStmtTitle, ParentID: &layoutValID, Ordinal: 0, State: "scalar", Kind: "text", Text: strPtr(fmt.Sprintf("Statement %d with 5 million grants", i))},
			storage.FieldValue{ID: noteID, FieldID: f.fStmtNote, ParentID: &layoutValID, Ordinal: 1, State: "scalar", Kind: "text", Text: strPtr(fmt.Sprintf("Optional note %d", i))},
		)
	}
	return f
}

func decodePatch(t *testing.T, raw string) ValuePatch {
	t.Helper()
	var patch ValuePatch
	if err := json.Unmarshal([]byte(raw), &patch); err != nil {
		t.Fatalf("unmarshal patch: %v", err)
	}
	return patch
}

func TestApplyValuePatchPreservesHundredsOfValuesByteForByte(t *testing.T) {
	f := newPatchFixture(t, 120, 0) // 10 + 480 = 490 values
	before := make(map[uuid.UUID][]byte, len(f.values))
	for _, v := range f.values {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		before[v.ID] = raw
	}

	target := f.blockTitleIDs[60]
	patch := decodePatch(t, fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"Statement 60 with over 6 million grants"}]}`, target))
	res, err := ApplyValuePatch(f.defs, f.values, patch, "/changes")
	if err != nil {
		t.Fatalf("ApplyValuePatch failed: %v", err)
	}
	if len(res.Values) != len(f.values) {
		t.Fatalf("value count changed: got %d want %d", len(res.Values), len(f.values))
	}
	if len(res.Summary.UpdatedValues) != 1 || res.Summary.UpdatedValues[0].ValueID != target {
		t.Fatalf("unexpected updated summary: %+v", res.Summary.UpdatedValues)
	}
	for i, got := range res.Values {
		if got.ID != f.values[i].ID {
			t.Fatalf("index %d order changed: got %s want %s", i, got.ID, f.values[i].ID)
		}
		if got.ID == target {
			if got.Text == nil || *got.Text != "Statement 60 with over 6 million grants" {
				t.Fatalf("target text not updated: %+v", got)
			}
			continue
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, before[got.ID]) {
			t.Fatalf("untouched value %s changed:\n got: %s\nwant: %s", got.ID, raw, before[got.ID])
		}
	}
}

func TestApplyValuePatchAllScalarKindsAndClearing(t *testing.T) {
	f := newPatchFixture(t, 1, 0)
	newRef := uuid.New()
	raw := fmt.Sprintf(`{"set_values":[
		{"value_id":"%s","text_value":"Updated summary"},
		{"value_id":"%s","integer_value":99},
		{"value_id":"%s","decimal_value":"123.45"},
		{"value_id":"%s","decimal_value":"250.00"},
		{"value_id":"%s","boolean_value":true},
		{"value_id":"%s","date_value":"2026-12-25"},
		{"value_id":"%s","instant_value":"2026-12-25T15:04:05Z"},
		{"value_id":"%s","reference_value":"%s"},
		{"value_id":"%s","text_value":"beta"},
		{"value_id":"%s","json_value":["beta","gamma"]},
		{"value_id":"%s","text_value":null}
	]}`, f.vSummary, f.vCount, f.vAmount, f.vPrice, f.vFlag, f.vDate, f.vInstant, f.vRef, newRef, f.vChoice, f.vChoiceList, f.blockNoteIDs[0])

	res, err := ApplyValuePatch(f.defs, f.values, decodePatch(t, raw), "/changes")
	if err != nil {
		t.Fatalf("ApplyValuePatch failed: %v", err)
	}
	byID := make(map[uuid.UUID]storage.FieldValue, len(res.Values))
	for _, v := range res.Values {
		byID[v.ID] = v
	}
	if *byID[f.vSummary].Text != "Updated summary" ||
		*byID[f.vCount].Integer != 99 ||
		*byID[f.vAmount].Decimal != "123.45" ||
		*byID[f.vPrice].Decimal != "250.00" || *byID[f.vPrice].Currency != "EUR" ||
		!*byID[f.vFlag].Boolean ||
		*byID[f.vDate].Date != "2026-12-25" ||
		byID[f.vInstant].Instant.UTC().Format(time.RFC3339) != "2026-12-25T15:04:05Z" ||
		*byID[f.vRef].Reference != newRef ||
		*byID[f.vChoice].Text != "beta" ||
		string(byID[f.vChoiceList].JSON) != `["beta","gamma"]` ||
		byID[f.blockNoteIDs[0]].State != "null" || byID[f.blockNoteIDs[0]].Text != nil {
		t.Fatalf("scalar updates mismatch: %+v", byID)
	}

	// Clear using clear:true, then restore back to scalar.
	cleared, err := ApplyValuePatch(f.defs, res.Values, decodePatch(t, fmt.Sprintf(`{"set_values":[{"value_id":"%s","clear":true}]}`, f.vCount)), "/changes")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range cleared.Values {
		if v.ID == f.vCount && (v.State != "null" || v.Integer != nil) {
			t.Fatalf("clear:true did not null integer field: %+v", v)
		}
	}
	restored, err := ApplyValuePatch(f.defs, cleared.Values, decodePatch(t, fmt.Sprintf(`{"set_values":[{"value_id":"%s","integer_value":7}]}`, f.vCount)), "/changes")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range restored.Values {
		if v.ID == f.vCount && (v.State != "scalar" || v.Integer == nil || *v.Integer != 7) {
			t.Fatalf("failed to set previously cleared field: %+v", v)
		}
	}
}

func TestApplyValuePatchRefusals(t *testing.T) {
	f := newPatchFixture(t, 2, 3)
	otherArticleValue := uuid.New()
	cases := []struct {
		name        string
		raw         string
		wantPointer string
		wantSubstr  string
	}{
		{
			name:        "unknown value_id in set_values",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"x"}]}`, otherArticleValue),
			wantPointer: "/changes/set_values/0/value_id",
			wantSubstr:  "not found",
		},
		{
			name:        "unknown value_id in remove_values",
			raw:         fmt.Sprintf(`{"remove_values":["%s"]}`, otherArticleValue),
			wantPointer: "/changes/remove_values/0",
			wantSubstr:  "not found",
		},
		{
			name:        "wrong scalar kind integer for text",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","integer_value":5}]}`, f.vSummary),
			wantPointer: "/changes/set_values/0",
			wantSubstr:  "expects text_value",
		},
		{
			name:        "wrong scalar kind text for date",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"2026-01-01"}]}`, f.vDate),
			wantPointer: "/changes/set_values/0",
			wantSubstr:  "expects date_value",
		},
		{
			name:        "currency on non-price field",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","decimal_value":"1.00","currency":"USD"}]}`, f.vAmount),
			wantPointer: "/changes/set_values/0",
			wantSubstr:  "price",
		},
		{
			name:        "duplicate value_id in set_values",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"a"},{"value_id":"%s","text_value":"b"}]}`, f.vSummary, f.vSummary),
			wantPointer: "/changes/set_values/1/value_id",
			wantSubstr:  "duplicate",
		},
		{
			name:        "duplicate value_id in remove_values",
			raw:         fmt.Sprintf(`{"remove_values":["%s","%s"]}`, f.vSummary, f.vSummary),
			wantPointer: "/changes/remove_values/1",
			wantSubstr:  "duplicate",
		},
		{
			name:        "set and remove same id",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"a"}],"remove_values":["%s"]}`, f.vSummary, f.vSummary),
			wantPointer: "/changes/set_values/0/value_id",
			wantSubstr:  "both updated and removed",
		},
		{
			name:        "set child of removed block",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"a"}],"remove_values":["%s"]}`, f.blockTitleIDs[0], f.blockLayouts[0]),
			wantPointer: "/changes/set_values/0/value_id",
			wantSubstr:  "both updated and removed",
		},
		{
			name:        "set container directly",
			raw:         fmt.Sprintf(`{"set_values":[{"value_id":"%s","text_value":"nope"}]}`, f.blockLayouts[0]),
			wantPointer: "/changes/set_values/0",
			wantSubstr:  "container",
		},
		{
			name:        "add with unknown after sibling",
			raw:         fmt.Sprintf(`{"add_values":[{"field_id":"%s","after":"%s","children":[{"field_id":"%s","text_value":"New"}]}]}`, f.fStatement, otherArticleValue, f.fStmtTitle),
			wantPointer: "/changes/add_values/0/after",
			wantSubstr:  "sibling",
		},
		{
			name:        "add with both after and position",
			raw:         fmt.Sprintf(`{"add_values":[{"field_id":"%s","after":"%s","position":"start","children":[{"field_id":"%s","text_value":"New"}]}]}`, f.fStatement, f.blockLayouts[0], f.fStmtTitle),
			wantPointer: "/changes/add_values/0",
			wantSubstr:  "at most one",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ApplyValuePatch(f.defs, f.values, decodePatch(t, tc.raw), "/changes")
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !errors.Is(err, storage.ErrInvalid) {
				t.Fatalf("expected storage.ErrInvalid wrap, got %v", err)
			}
			pe, ok := errors.AsType[*ValuePatchError](err)
			if !ok {
				t.Fatalf("expected *ValuePatchError, got %T", err)
			}
			if pe.Pointer != tc.wantPointer {
				t.Errorf("pointer = %q, want %q (err=%v)", pe.Pointer, tc.wantPointer, err)
			}
			if !strings.Contains(strings.ToLower(pe.Error()), strings.ToLower(tc.wantSubstr)) {
				t.Errorf("error = %q, want substring %q", pe.Error(), tc.wantSubstr)
			}
		})
	}
}

func TestApplyValuePatchAddBlockPositionsAndRemove(t *testing.T) {
	f := newPatchFixture(t, 2, 5)

	blockTitles := func(vals []storage.FieldValue) []string {
		tree := newContentTree(f.defs, vals)
		var titles []string
		for _, root := range tree.children[uuid.Nil] {
			if root.FieldID != f.fBlocks {
				continue
			}
			for _, lay := range tree.children[root.ID] {
				for _, ch := range tree.children[lay.ID] {
					if ch.FieldID == f.fStmtTitle && ch.Text != nil {
						titles = append(titles, *ch.Text)
					}
				}
			}
		}
		return titles
	}

	// 1. Insert between block 0 and block 1 using layout ID in "after".
	between := decodePatch(t, fmt.Sprintf(`{"add_values":[{"field_id":"%s","after":"%s","children":[{"field_id":"%s","text_value":"Between 0 and 1"}]}]}`, f.fStatement, f.blockLayouts[0], f.fStmtTitle))
	res1, err := ApplyValuePatch(f.defs, f.values, between, "/changes")
	if err != nil {
		t.Fatalf("add between: %v", err)
	}
	want1 := []string{"Statement 0 with 5 million grants", "Between 0 and 1", "Statement 1 with 5 million grants"}
	if got := blockTitles(res1.Values); !reflect.DeepEqual(got, want1) {
		t.Fatalf("between order = %v, want %v", got, want1)
	}

	// 2. Insert at start using position:"start".
	atStart := decodePatch(t, fmt.Sprintf(`{"add_values":[{"field_id":"%s","position":"start","children":[{"field_id":"%s","text_value":"First block"}]}]}`, f.fStatement, f.fStmtTitle))
	res2, err := ApplyValuePatch(f.defs, res1.Values, atStart, "/changes")
	if err != nil {
		t.Fatalf("add at start: %v", err)
	}
	want2 := append([]string{"First block"}, want1...)
	if got := blockTitles(res2.Values); !reflect.DeepEqual(got, want2) {
		t.Fatalf("start order = %v, want %v", got, want2)
	}

	// 3. Insert at end (default) using explicit outer container + layout child.
	atEnd := decodePatch(t, fmt.Sprintf(`{"add_values":[{"field_id":"%s","children":[{"field_id":"%s","children":[{"field_id":"%s","text_value":"Last block"}]}]}]}`, f.fBlocks, f.fStatement, f.fStmtTitle))
	res3, err := ApplyValuePatch(f.defs, res2.Values, atEnd, "/changes")
	if err != nil {
		t.Fatalf("add at end: %v", err)
	}
	want3 := append(want2, "Last block")
	if got := blockTitles(res3.Values); !reflect.DeepEqual(got, want3) {
		t.Fatalf("end order = %v, want %v", got, want3)
	}

	// 4. Remove block 0 by its layout ID: removes enclosing row + layout + title + note (4 values).
	rem := decodePatch(t, fmt.Sprintf(`{"remove_values":["%s"]}`, f.blockLayouts[0]))
	res4, err := ApplyValuePatch(f.defs, res3.Values, rem, "/changes")
	if err != nil {
		t.Fatalf("remove block: %v", err)
	}
	if res4.Summary.RemovedCount != 4 {
		t.Fatalf("removed_count = %d, want 4", res4.Summary.RemovedCount)
	}
	want4 := []string{"First block", "Between 0 and 1", "Statement 1 with 5 million grants", "Last block"}
	if got := blockTitles(res4.Values); !reflect.DeepEqual(got, want4) {
		t.Fatalf("after remove order = %v, want %v", got, want4)
	}
}
