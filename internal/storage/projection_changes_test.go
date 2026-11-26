package storage

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSparseProjectionChangesMatchIDsAndExactPayloads(t *testing.T) {
	previous := make([]FieldValue, 16)
	for i := range previous {
		previous[i] = FieldValue{
			ID: uuid.New(), FieldID: uuid.New(), State: "scalar",
			Kind: "text", Ordinal: int64(i), Text: new("old"),
		}
	}
	instant := time.Date(2026, 11, 23, 8, 9, 10, 123456000, time.UTC)
	ref := uuid.New()
	previous[0] = FieldValue{ID: previous[0].ID, FieldID: previous[0].FieldID, State: "scalar",
		Kind: "decimal", Decimal: new("-0.0")}
	previous[1] = FieldValue{ID: previous[1].ID, FieldID: previous[1].FieldID, State: "scalar",
		Kind: "decimal", Ordinal: 1, Decimal: new("9007199254740993.123456789011")}
	previous[2] = FieldValue{ID: previous[2].ID, FieldID: previous[2].FieldID, State: "scalar",
		Kind: "instant", Ordinal: 2, Instant: &instant}
	previous[3] = FieldValue{ID: previous[3].ID, FieldID: previous[3].FieldID, State: "scalar",
		Kind: "reference", Ordinal: 3, Reference: &ref}
	previous[4] = FieldValue{ID: previous[4].ID, FieldID: previous[4].FieldID, State: "scalar",
		Kind: "price", Ordinal: 4, Decimal: new("1.23"), Currency: new("USD")}
	next := slices.Clone(previous)
	next[0].Decimal = new("0.000000000000")
	next[2].Instant = new(instant.In(time.FixedZone("offset", 5*3600)))
	next[3].Reference = new(ref)
	next[4].Decimal = new("1.230000000000")
	if changed, eligible := sparseProjectionChanges(previous, next); !eligible || len(changed) != 0 {
		t.Fatalf("equivalent values changed: %v, %v", changed, eligible)
	}
	next[1].Decimal = new("9007199254740993.123456789012")
	next[5].Text = new("old ")
	slices.Reverse(next)
	changed, eligible := sparseProjectionChanges(previous, next)
	if !eligible || len(changed) != 2 || changed[0].ID != previous[5].ID || changed[1].ID != previous[1].ID {
		t.Fatalf("exact payload changes lost or out of order: %v, %v", changed, eligible)
	}
}

func TestSparseProjectionChangesRejectCoordinateChanges(t *testing.T) {
	child := FieldValue{ID: uuid.New(), FieldID: uuid.New(), State: "scalar", Kind: "text", Text: new("old")}
	container := FieldValue{ID: uuid.New(), FieldID: uuid.New(), State: "container", Kind: "container", RowID: new(uuid.New()), Layout: new("layout")}
	child.ParentID = &container.ID
	previous := []FieldValue{container, child}
	for _, change := range []struct {
		name string
		edit func([]FieldValue) []FieldValue
	}{
		{"removed row", func(v []FieldValue) []FieldValue { return v[1:] }},
		{"missing ID", func(v []FieldValue) []FieldValue { v[1].ID = uuid.Nil; return v }},
		{"duplicate ID", func(v []FieldValue) []FieldValue { v[1].ID = v[0].ID; return v }},
		{"replaced ID", func(v []FieldValue) []FieldValue { v[1].ID = uuid.New(); return v }},
		{"field ID", func(v []FieldValue) []FieldValue { v[1].FieldID = uuid.New(); return v }},
		{"parent ID", func(v []FieldValue) []FieldValue { v[1].ParentID = nil; return v }},
		{"row ID", func(v []FieldValue) []FieldValue { v[0].RowID = new(uuid.New()); return v }},
		{"ordinal", func(v []FieldValue) []FieldValue { v[0].Ordinal++; return v }},
		{"state", func(v []FieldValue) []FieldValue { v[1].State = "null"; return v }},
		{"kind", func(v []FieldValue) []FieldValue { v[1].Kind = "decimal"; return v }},
		{"layout", func(v []FieldValue) []FieldValue { v[0].Layout = new("other"); return v }},
	} {
		t.Run(change.name, func(t *testing.T) {
			next := change.edit(slices.Clone(previous))
			if changed, eligible := sparseProjectionChanges(previous, next); eligible || len(changed) != 0 {
				t.Fatalf("coordinate change eligible: %v", changed)
			}
		})
	}
}

func TestSparseProjectionChangesLimits(t *testing.T) {
	for _, size := range []int{1, 8, 100, 1000} {
		previous := make([]FieldValue, size)
		for i := range previous {
			previous[i] = FieldValue{ID: uuid.New(), FieldID: uuid.New(), State: "scalar", Kind: "boolean", Boolean: new(false)}
		}
		next := slices.Clone(previous)
		limit := min(100, max(1, size/8))
		for i := range limit {
			next[i].Boolean = new(true)
		}
		if changed, eligible := sparseProjectionChanges(previous, next); !eligible || len(changed) != limit {
			t.Fatalf("size %d: expected %d changes, got %d, eligible %v", size, limit, len(changed), eligible)
		}
		if limit < size {
			next[limit].Boolean = new(true)
			if changed, eligible := sparseProjectionChanges(previous, next); eligible || len(changed) != 0 {
				t.Fatalf("size %d: accepted more than %d changes", size, limit)
			}
		}
	}
}
