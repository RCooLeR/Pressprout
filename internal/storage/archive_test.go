package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func archiveFixture() (uuid.UUID, []FieldDefinition) {
	typeID := uuid.MustParse("01900000-0000-7000-8000-000000000001")
	rowID := uuid.MustParse("01900000-0000-7000-8000-000000000002")
	return typeID, []FieldDefinition{
		{ID: rowID, Key: "offers", Kind: "container", Layout: "repeater"},
		{ID: uuid.MustParse("01900000-0000-7000-8000-000000000003"), ParentID: rowID, Key: "year", Kind: "integer", Filterable: true},
		{ID: uuid.MustParse("01900000-0000-7000-8000-000000000004"), ParentID: rowID, Key: "price", Kind: "decimal", Filterable: true},
		{ID: uuid.MustParse("01900000-0000-7000-8000-000000000005"), Key: "name", Kind: "text", MaxLength: 128, Filterable: true},
	}
}

type archiveProjectionRows struct{ hydrationRows }

func (*archiveProjectionRows) Columns() []string {
	return []string{"content_id", "type_id", "site_id", "host_id", "locale", "title", "path", "revision", "generation", "published_at", "updated_at", "excerpt"}
}

func TestArchiveKeepsActiveTypeGateInsideOrderedProjection(t *testing.T) {
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		t.Run(string(engine), func(t *testing.T) {
			site, typeID, contentID := uuid.New(), uuid.New(), uuid.New()
			published := time.Date(2009, 1, 1, 0, 0, 0, 0, time.UTC)
			updated := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			cursor := ArchiveCursor{PublishedAt: published.Add(time.Hour), ContentID: uuid.New()}
			calls := 0
			s := &Store{engine: engine}
			s.db = sql.OpenDB(&hydrationConnector{query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
				calls++
				query = strings.Join(strings.Fields(query), " ")
				if strings.Contains(query, "JOIN content_types") {
					return nil, fmt.Errorf("registry join can reorder the archive driving relation: %s", query)
				}
				gate := "(SELECT 1 FROM content_types t WHERE t.type_id=p.type_id AND t.site_id=p.site_id AND t.provisioning_state='active') IS NOT NULL"
				gateAt, orderAt := strings.Index(query, gate), strings.Index(query, "ORDER BY")
				if gateAt < 0 || orderAt < gateAt || !strings.Contains(query, "p.visibility='public'") {
					return nil, fmt.Errorf("active/public gate must precede page selection: %s", query)
				}
				id := func(value uuid.UUID) driver.Value {
					if engine == PostgreSQL {
						return value.String()
					}
					return value[:]
				}
				bound := []driver.Value{id(site), "en", cursor.PublishedAt}
				keyset := " AND (p.published_at<? OR (p.published_at=? AND p.content_id<?))"
				if engine == PostgreSQL {
					keyset = " AND (p.published_at,p.content_id)<($3,$4)"
				} else {
					bound = append(bound, cursor.PublishedAt)
				}
				bound = append(bound, id(cursor.ContentID), int64(20))
				if !strings.Contains(query, keyset) || len(args) != len(bound) {
					return nil, fmt.Errorf("unexpected archive keyset or binding count: %s", query)
				}
				for index, arg := range args {
					if !reflect.DeepEqual(arg.Value, bound[index]) {
						return nil, fmt.Errorf("unexpected archive binding %d: %v", index, arg.Value)
					}
				}
				return &archiveProjectionRows{hydrationRows{values: [][]driver.Value{{id(contentID), id(typeID), id(site), id(uuid.New()), "en", "title", "/", int64(1), int64(2), published, updated, "Authored summary"}}}}, nil
			}})
			defer s.db.Close()
			items, err := s.ListPublished(context.Background(), ArchiveQuery{SiteID: site, Locale: "en", After: &cursor})
			if err != nil || calls != 1 || len(items) != 1 || items[0].ContentID != contentID ||
				!items[0].PublishedAt.Equal(published) || !items[0].UpdatedAt.Equal(updated) || items[0].Excerpt != "Authored summary" {
				t.Fatalf("projection read failed: calls=%d rows=%+v err=%v", calls, items, err)
			}
		})
	}
}

func TestFilteredArchiveUsesOneReadOnlySnapshot(t *testing.T) {
	typeID, fields := archiveFixture()
	definition, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	begins, reads := 0, 0
	s := &Store{engine: PostgreSQL}
	s.db = sql.OpenDB(&hydrationConnector{
		begin: func(options driver.TxOptions) {
			begins++
			if !options.ReadOnly || options.Isolation != driver.IsolationLevel(sql.LevelRepeatableRead) {
				t.Fatalf("archive opened transaction with options %+v", options)
			}
		},
		query: func(query string, args []driver.NamedValue) (driver.Rows, error) {
			reads++
			switch reads {
			case 1:
				if !strings.Contains(query, "t.active_schema_version=v.schema_version") {
					t.Fatalf("archive did not read the active definition: %s", query)
				}
				return &publicationFixtureRows{hydrationRows: hydrationRows{values: [][]driver.Value{{definition}}}, columns: 1}, nil
			case 2:
				if !strings.Contains(query, "FROM published_field_values") {
					t.Fatalf("archive did not execute the compiled filter: %s", query)
				}
				return &archiveProjectionRows{}, nil
			default:
				t.Fatalf("unexpected archive query: %s", query)
				return nil, nil
			}
		},
	})
	defer s.db.Close()
	// One pooled connection ensures both reads use the open transaction.
	s.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = s.ListPublished(ctx, ArchiveQuery{
		SiteID: uuid.New(), TypeID: typeID, Locale: "en",
		Filter: &FilterExpr{Op: "eq", FieldID: fields[3].ID, Value: "label"},
	})
	if err != nil || begins != 1 || reads != 2 {
		t.Fatalf("filtered archive used %d transactions and %d reads: %v", begins, reads, err)
	}
}

func TestTextFiltersUsePortableByteComparison(t *testing.T) {
	typeID, fields := archiveFixture()
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		for _, value := range []string{"a", "a ", "A", "é"} {
			s := &Store{engine: engine}
			query, args, err := s.compileFilter(typeID, fields, FilterExpr{Op: "eq", FieldID: fields[3].ID, Value: value})
			if err != nil {
				t.Fatal(err)
			}
			if args[2] != value {
				t.Fatalf("changed significant text bytes: %#v", args[2])
			}
			if engine == PostgreSQL {
				if !strings.Contains(query, `text_value COLLATE "C"=?`) {
					t.Fatal(query)
				}
			} else if !strings.Contains(query, "CAST(f1.text_value AS BINARY)=CAST(? AS BINARY)") {
				t.Fatal(query)
			}
		}
	}
}

func TestPriceComparisonRequiresCurrencyAwareAPI(t *testing.T) {
	for _, value := range []any{
		"100.00", float64(100), PriceFilterValue{Amount: "100.00"}, PriceFilterValue{Amount: "100.00", Currency: "usd"},
		PriceFilterValue{Amount: "100.00", Currency: "USD "}, PriceFilterValue{Amount: "1e2", Currency: "USD"},
		PriceFilterValue{Amount: "100.0000000000001", Currency: "USD"},
		PriceFilterValue{Amount: "100000000000000000000000000", Currency: "USD"},
	} {
		if _, _, err := filterValue(FieldDefinition{Kind: "price"}, "lt", value); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid price comparison %#v: %v", value, err)
		}
	}
	typeID, fields := archiveFixture()
	fields[2].Kind = "price"
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		s := &Store{engine: engine}
		value := PriceFilterValue{Amount: "-12345678901234567890123456.123456789012", Currency: "USD"}
		price := FilterExpr{Op: "ne", FieldID: fields[2].ID, Value: value}
		query, args, err := s.compileFilter(typeID, fields, FilterExpr{Op: "sameRow", FieldID: fields[0].ID, Children: []FilterExpr{price}})
		if err != nil {
			t.Fatal(err)
		}
		comparison := "f2.numeric_value<>CAST(? AS DECIMAL(38,12))"
		if engine == PostgreSQL {
			comparison = "f2.decimal_value<>CAST(CAST(? AS TEXT) AS DECIMAL(38,12))"
		}
		if !strings.Contains(query, "f2.parent_value_id=f1.value_id AND f2.currency=? AND f2.state='scalar' AND "+comparison) ||
			len(args) != 4 || args[2] != value.Currency || args[3] != value.Amount {
			t.Fatalf("%s price comparison lost occurrence scope or exact operands: %s, %v", engine, query, args)
		}
	}
}

func TestNumericFilterUsesDialectComparison(t *testing.T) {
	typeID, fields := archiveFixture()
	fields = append(fields,
		FieldDefinition{ID: uuid.New(), Key: "options", Kind: "container", Layout: "repeater", ParentID: fields[0].ID},
		FieldDefinition{ID: uuid.New(), Key: "available", Kind: "boolean", Filterable: true},
	)
	fields[1].ParentID = fields[4].ID
	fields[2].ParentID = fields[4].ID
	fields[5].ParentID = fields[4].ID
	for _, engine := range []Engine{PostgreSQL, MySQL, MariaDB} {
		t.Run(string(engine), func(t *testing.T) {
			s := &Store{engine: engine}
			for _, tt := range []struct {
				field                  int
				op, comparison, column string
				value, mysqlValue      any
			}{
				{1, "gte", ">=", "integer_value", int64(math.MinInt64), int64(math.MinInt64)},
				{1, "lte", "<=", "integer_value", int64(math.MaxInt64), int64(math.MaxInt64)},
				{2, "gt", ">", "decimal_value", "9007199254740993.000000000001", "9007199254740993.000000000001"},
				{2, "lt", "<", "decimal_value", "-0.000000000001", "-0.000000000001"},
				{5, "eq", "=", "boolean_value", true, int64(1)},
				{5, "ne", "<>", "boolean_value", false, int64(0)},
			} {
				t.Run(fields[tt.field].Kind+"/"+tt.op, func(t *testing.T) {
					leaf := FilterExpr{Op: tt.op, FieldID: fields[tt.field].ID, Value: tt.value}
					inner := FilterExpr{Op: "all", FieldID: fields[4].ID, Children: []FilterExpr{leaf}}
					outer := FilterExpr{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{inner}}
					query, args, err := s.compileFilter(typeID, fields, outer)
					if err != nil {
						t.Fatal(err)
					}
					prefix := "f3.parent_value_id=f2.value_id AND "
					column, operand, bound := tt.column, "?", tt.value
					if engine == PostgreSQL {
						if tt.column == "decimal_value" {
							operand = "CAST(CAST(? AS TEXT) AS DECIMAL(38,12))"
						}
					} else {
						prefix += "f3.currency IS NULL AND "
						column, operand, bound = "numeric_value", "CAST(? AS DECIMAL(38,12))", tt.mysqlValue
					}
					comparison := prefix + "f3.state='scalar' AND f3." + column + tt.comparison + operand
					if !strings.Contains(query, "f2.parent_value_id=f1.value_id AND f2.state='container' AND NOT (") ||
						!strings.Contains(query, comparison) || len(args) != 4 || args[3] != bound {
						t.Fatalf("unexpected comparison: %s, %v", query, args)
					}
				})
			}
		})
	}
}

func TestArchiveInstantValidatesAfterUTCConversion(t *testing.T) {
	for _, value := range []time.Time{
		time.Date(1000, 1, 1, 0, 0, 0, 0, time.FixedZone("east", 3600)),
		time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("west", -3600)),
	} {
		if _, _, err := filterValue(FieldDefinition{Kind: "instant"}, "eq", value); err == nil {
			t.Fatalf("accepted UTC year outside portable range: %s", value)
		}
	}
	value := time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.FixedZone("east", 3600))
	_, bound, err := filterValue(FieldDefinition{Kind: "instant"}, "eq", value)
	if err != nil {
		t.Fatal(err)
	}
	instant := bound.(time.Time)
	if instant.Location() != time.UTC || instant.Hour() != 11 || instant.Nanosecond() != 123456000 {
		t.Fatalf("incorrect portable timestamp: %s", instant)
	}
}

func TestFilterSameRowAndIndependentOccurrences(t *testing.T) {
	typeID, fields := archiveFixture()
	s := &Store{engine: PostgreSQL}
	year := FilterExpr{Op: "gte", FieldID: fields[1].ID, Value: int64(2020)}
	price := FilterExpr{Op: "lt", FieldID: fields[2].ID, Value: "100.00"}
	same := FilterExpr{Op: "sameRow", FieldID: fields[0].ID, Children: []FilterExpr{year, price}}
	query, args, err := s.compileFilter(typeID, fields, same)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "f2.parent_value_id=f1.value_id") || !strings.Contains(query, "f3.parent_value_id=f1.value_id") || len(args) != 5 {
		t.Fatalf("same-row predicates lost their common parent: %s; args %v", query, args)
	}
	independent := FilterExpr{Op: "and", Children: []FilterExpr{
		{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{year}},
		{Op: "any", FieldID: fields[0].ID, Children: []FilterExpr{price}},
	}}
	query, _, err = s.compileFilter(typeID, fields, independent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "f3.parent_value_id=f2.value_id") || !strings.Contains(query, "f5.parent_value_id=f4.value_id") {
		t.Fatalf("independent quantifiers unexpectedly share a parent: %s", query)
	}
}

func TestFilterAllNoneMissingAndNull(t *testing.T) {
	typeID, fields := archiveFixture()
	s := &Store{engine: MySQL}
	for _, op := range []string{"all", "none"} {
		query, _, err := s.compileFilter(typeID, fields, FilterExpr{Op: op, FieldID: fields[0].ID, Children: []FilterExpr{{Op: "gte", FieldID: fields[1].ID, Value: int64(2020)}}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(query, "NOT EXISTS (") {
			t.Fatalf("%s must include empty-set semantics: %s", op, query)
		}
		if op == "all" && !strings.Contains(query, "AND NOT (") {
			t.Fatalf("all must exclude violating rows: %s", query)
		}
	}
	missing, _, err := s.compileFilter(typeID, fields, FilterExpr{Op: "missing", FieldID: fields[3].ID})
	if err != nil {
		t.Fatal(err)
	}
	null, _, err := s.compileFilter(typeID, fields, FilterExpr{Op: "null", FieldID: fields[3].ID})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(missing, "state=") || !strings.HasPrefix(missing, "NOT EXISTS") || !strings.Contains(null, "state='null'") {
		t.Fatalf("missing and explicit null conflated: %s / %s", missing, null)
	}
}

func TestFilterRejectsUnknownTypesScopesAndOperators(t *testing.T) {
	typeID, fields := archiveFixture()
	s := &Store{engine: PostgreSQL}
	for _, expr := range []FilterExpr{
		{Op: "eq", FieldID: uuid.New(), Value: int64(1)},
		{Op: "eq", FieldID: fields[1].ID, Value: int64(1)}, // nested field lacks scope
		{Op: "eq", FieldID: fields[3].ID, Value: int64(1)},
		{Op: "eq OR 1=1", FieldID: fields[3].ID, Value: "name"},
		{Op: "any", FieldID: fields[3].ID, Children: []FilterExpr{{Op: "exists", FieldID: fields[3].ID}}},
		{Op: "not"},
	} {
		if _, _, err := s.compileFilter(typeID, fields, expr); err == nil {
			t.Fatalf("accepted invalid expression: %+v", expr)
		}
	}
	needle := "title'); DROP TABLE content_items; --"
	query, args, err := s.compileFilter(typeID, fields, FilterExpr{Op: "eq", FieldID: fields[3].ID, Value: needle})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(query, needle) || args[2] != needle {
		t.Fatalf("value was not parameterized: %s", query)
	}
}

func TestFilterComplexityIsBounded(t *testing.T) {
	typeID, fields := archiveFixture()
	s := &Store{engine: PostgreSQL}
	expr := FilterExpr{Op: "exists", FieldID: fields[3].ID}
	for i := 0; i < 18; i++ {
		expr = FilterExpr{Op: "not", Children: []FilterExpr{expr}}
	}
	if _, _, err := s.compileFilter(typeID, fields, expr); err == nil {
		t.Fatal("accepted excessive depth")
	}
	expr = FilterExpr{Op: "or", Children: make([]FilterExpr, 65)}
	if _, _, err := s.compileFilter(typeID, fields, expr); err == nil {
		t.Fatal("accepted excessive width")
	}
}
