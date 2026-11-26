package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestProjectionKeepsSelectedValuesAndEmptyStructuralOccurrences(t *testing.T) {
	container, exposed, hidden, optional := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: container, Key: "rows", Kind: "container", Layout: "repeater"},
		{ID: exposed, ParentID: container, Key: "number", Kind: "integer", Filterable: true},
		{ID: hidden, ParentID: container, Key: "secret", Kind: "text"},
		{ID: optional, Key: "optional", Kind: "integer", Filterable: true},
	}
	parent, empty, rowA, rowB := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	layout, text, number := "repeater", "private data", int64(42)
	values := []FieldValue{
		{ID: parent, FieldID: container, RowID: &rowA, Ordinal: 0, State: "container", Kind: "container", Layout: &layout},
		{ID: uuid.New(), FieldID: exposed, ParentID: &parent, Ordinal: 0, State: "scalar", Kind: "integer", Integer: &number},
		{ID: uuid.New(), FieldID: hidden, ParentID: &parent, Ordinal: 1, State: "scalar", Kind: "text", Text: &text},
		{ID: empty, FieldID: container, RowID: &rowB, Ordinal: 1, State: "container", Kind: "container", Layout: &layout},
		{ID: uuid.New(), FieldID: optional, Ordinal: 2, State: "null", Kind: "integer"},
	}
	got, err := projectionValues(fields, values, projectedFields(fields))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("projection rows=%d want4", len(got))
	}
	seen := map[uuid.UUID]bool{}
	for _, value := range got {
		if value.FieldID == hidden {
			t.Fatal("unselected field leaked into public facts")
		}
		if value.ParentID != nil && !seen[*value.ParentID] {
			t.Fatal("parent must precede projected child")
		}
		seen[value.ID] = true
	}
	if !seen[empty] || got[len(got)-1].State != "null" {
		t.Fatal("empty container or explicit null anchor lost")
	}
	if rows, err := projectionValues(fields, values, nil); err != nil || len(rows) != 0 {
		t.Fatalf("unexposed schema must project no rows: %v", err)
	}
}

type projectionCountRows struct{ hydrationRows }

func (*projectionCountRows) Columns() []string { return []string{"count"} }

func TestProjectionBackfillOnlyInsertsMissingAddedValues(t *testing.T) {
	typeID, contentID := uuid.New(), uuid.New()
	prior, indexed, other := uuid.New(), uuid.New(), uuid.New()
	fields := []FieldDefinition{
		{ID: prior, Key: "prior", Kind: "integer", Filterable: true},
		{ID: indexed, Key: "indexed", Kind: "integer"},
		{ID: other, Key: "other", Kind: "integer"},
	}
	definition, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	value := int64(11)
	values := []FieldValue{
		{ID: uuid.New(), FieldID: prior, Kind: "integer", State: "scalar", Integer: &value},
		{ID: uuid.New(), FieldID: indexed, Kind: "integer", State: "scalar", Integer: &value, Ordinal: 1},
		{ID: uuid.New(), FieldID: other, Kind: "integer", State: "scalar", Integer: &value, Ordinal: 2},
	}
	raw, err := encodeFieldValues(fields, values)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{engine: PostgreSQL}
	reads, writes := 0, 0
	missingSnapshot, alreadyIndexed := false, false
	s.db = sql.OpenDB(&hydrationConnector{
		query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
			switch {
			case strings.HasPrefix(query, "SELECT p.revision"):
				rows := &publicationFixtureRows{columns: 4}
				if !missingSnapshot {
					rows.values = [][]driver.Value{{int64(5), int64(7), int64(1), raw}}
				}
				return rows, nil
			case strings.HasPrefix(query, "SELECT definition"):
				reads++
				return &publicationFixtureRows{columns: 1, hydrationRows: hydrationRows{values: [][]driver.Value{{definition}}}}, nil
			case strings.HasPrefix(query, "SELECT value_id"):
				rows := &publicationFixtureRows{columns: 1}
				rows.values = [][]driver.Value{{values[0].ID.String()}}
				if alreadyIndexed {
					rows.values = append(rows.values, []driver.Value{values[1].ID.String()})
				}
				return rows, nil
			default:
				t.Fatalf("unexpected backfill query: %s", query)
				return nil, nil
			}
		},
		exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
			writes++
			if !strings.HasPrefix(query, "INSERT INTO published_field_values") ||
				len(args) != 22 || args[2].Value != int64(5) || args[3].Value != int64(7) || args[5].Value != indexed.String() {
				t.Fatalf("unexpected backfill write: %s %+v", query, args)
			}
			return driver.RowsAffected(1), nil
		},
	})
	defer s.db.Close()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	retained := make(map[int64][]FieldDefinition)
	added := map[uuid.UUID]bool{indexed: true}
	if err := s.backfillPublishedFields(ctx, tx, contentID, typeID, added, retained); err != nil {
		t.Fatal(err)
	}
	alreadyIndexed = true
	if err := s.backfillPublishedFields(ctx, tx, contentID, typeID, added, retained); err != nil {
		t.Fatal(err)
	}
	missingSnapshot = true
	if err := s.backfillPublishedFields(ctx, tx, contentID, typeID, added, retained); !errors.Is(err, ErrConflict) {
		t.Fatalf("missing selected snapshot returned %v", err)
	}
	if reads != 1 || writes != 1 {
		t.Fatalf("backfill loaded %d definitions and wrote %d times", reads, writes)
	}
}

func TestProjectionReplacementChecksCurrentPointerBeforeAnyWrites(t *testing.T) {
	for _, current := range []bool{false, true} {
		s := &Store{engine: PostgreSQL}
		fieldID := uuid.New()
		text := "a "
		snap := &Snapshot{ContentID: uuid.New(), TypeID: uuid.New(), Revision: 7, Values: []FieldValue{{ID: uuid.New(), FieldID: fieldID, State: "scalar", Kind: "text", Text: &text}}}
		fields := []FieldDefinition{{ID: fieldID, Key: "label", Kind: "text", Filterable: true}}
		writes := []string{}
		s.db = sql.OpenDB(&hydrationConnector{
			query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
				if !strings.Contains(query, "publication_generation=$4 AND visibility='public'") || len(args) != 4 || args[2].Value != int64(7) || args[3].Value != int64(12) {
					t.Fatalf("pointer guard lost exact selection: %s %+v", query, args)
				}
				count := int64(0)
				if current {
					count = 1
				}
				return &projectionCountRows{hydrationRows{values: [][]driver.Value{{count}}}}, nil
			},
			exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
				writes = append(writes, query)
				if strings.HasPrefix(query, "INSERT") {
					hash := sha256.Sum256([]byte(text))
					if len(args) != 22 || args[2].Value != int64(7) || args[3].Value != int64(12) || !bytes.Equal(args[21].Value.([]byte), hash[:]) {
						t.Fatalf("projection row changed identity/generation/text hash: %+v", args)
					}
				}
				return driver.RowsAffected(1), nil
			},
		})
		tx, err := s.db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		err = s.replacePublishedFields(context.Background(), tx, snap, 12, fields)
		tx.Rollback()
		s.db.Close()
		if !current {
			if !errors.Is(err, ErrConflict) || len(writes) != 0 {
				t.Fatalf("stale pointer mutated projection: %v %+v", err, writes)
			}
			continue
		}
		if err != nil || len(writes) != 2 || !strings.HasPrefix(writes[0], "DELETE") || !strings.HasPrefix(writes[1], "INSERT") {
			t.Fatalf("unsafe tree replacement order: %v %+v", err, writes)
		}
	}
}

func TestProjectionClearDetachesOnlyInnoDBParentEdges(t *testing.T) {
	for _, tc := range []struct {
		engine Engine
		facts  int
		leaves bool
	}{{MySQL, 199, false}, {MySQL, 200, true}, {MariaDB, 200, false}} {
		s := &Store{engine: tc.engine}
		writes := []string{}
		s.db = sql.OpenDB(&hydrationConnector{exec: func(query string, args []driver.NamedValue) (driver.Result, error) {
			writes = append(writes, query)
			return driver.RowsAffected(1), nil
		}})
		tx, err := s.db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		err = s.clearPublishedFields(context.Background(), tx, uuid.New(), tc.facts)
		tx.Rollback()
		s.db.Close()
		expected := 2
		if tc.leaves {
			expected++
		}
		if err != nil || len(writes) != expected || !strings.Contains(writes[0], "AND parent_value_id IS NOT NULL") ||
			writes[expected-1] != "DELETE FROM published_field_values WHERE content_id=?" ||
			(tc.leaves && writes[1] != "DELETE FROM published_field_values WHERE content_id=? AND parent_value_id IS NOT NULL") {
			t.Fatalf("unnecessary or unsafe InnoDB tree rewrites: %v %+v", err, writes)
		}
	}
}

func TestProjectionFiltersRejectUnexposedStructuralOperations(t *testing.T) {
	typeID, fields := archiveFixture()
	s := &Store{engine: PostgreSQL}
	for _, op := range []string{"exists", "null", "missing"} {
		if _, _, err := s.compileFilter(typeID, fields, FilterExpr{Op: op, FieldID: fields[0].ID}); err == nil {
			t.Fatalf("unexposed structural parent accepted %s", op)
		}
	}
	fields[1].Filterable = false
	if _, _, err := s.compileFilter(typeID, fields, FilterExpr{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{{Op: "eq", FieldID: fields[1].ID, Value: int64(1)}}}); err == nil {
		t.Fatal("unexposed leaf accepted inside selected container")
	}
	query, args, err := s.compileFilter(typeID, fields, FilterExpr{Op: "eq", FieldID: fields[3].ID, Value: "a "})
	if err != nil {
		t.Fatal(err)
	}
	for _, gate := range []string{"FROM published_field_values", ".type_id=p.type_id", ".revision=p.revision", ".publication_generation=p.publication_generation", ".text_hash=?"} {
		if !strings.Contains(query, gate) {
			t.Fatalf("missing projection gate %s", gate)
		}
	}
	want := sha256.Sum256([]byte("a "))
	if len(args) != 3 || !bytes.Equal(args[1].([]byte), want[:]) || args[2] != "a " {
		t.Fatalf("text hash/exact residual mismatch: %v", args)
	}
	query, _, err = s.compileFilter(typeID, fields, FilterExpr{Op: "lt", FieldID: fields[3].ID, Value: "z"})
	if err != nil || strings.Contains(query, ".text_hash") {
		t.Fatalf("ordered text comparison must use the original value: %s, %v", query, err)
	}
}
