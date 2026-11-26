package storage

import (
	"context"
	"encoding/json"
	"math"
	"testing"
)

func testArchivePriceContract(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	typeID, rows, year, price := scaleID(t), scaleID(t), scaleID(t), scaleID(t)
	serial, adjustment, available := scaleID(t), scaleID(t), scaleID(t)
	def := TypeDefinition{
		SiteID: contractSite, TypeID: typeID, Namespace: "archive", Key: "price-offers", Label: "Price offers",
		Fields: []FieldDefinition{
			{ID: rows, Key: "offers", Kind: "container", Layout: "repeater"},
			{ID: year, ParentID: rows, Key: "year", Kind: "integer", Filterable: true},
			{ID: price, ParentID: rows, Key: "price", Kind: "price", Filterable: true},
			{ID: serial, ParentID: rows, Key: "serial", Kind: "integer", Filterable: true},
			{ID: adjustment, ParentID: rows, Key: "adjustment", Kind: "decimal", Filterable: true},
			{ID: available, ParentID: rows, Key: "available", Kind: "boolean", Filterable: true},
		},
	}
	if err := s.ProvisionType(ctx, def); err != nil {
		t.Fatal(err)
	}

	// These amounts differ by one unit at the maximum supported decimal scale.
	low, high := "12345678901234567890123456.123456789011", "12345678901234567890123456.123456789012"
	layout, usd, eur := "repeater", "USD", "EUR"
	current, previous := int64(2026), int64(2025)
	firstSerial, secondSerial := int64(math.MaxInt64), int64(math.MinInt64)
	credit, debit := "-"+high, "-"+low
	yes, no := true, false
	firstRow, secondRow := scaleID(t), scaleID(t)
	firstRowValue, secondRowValue := scaleID(t), scaleID(t)
	draft, err := s.CreateDraft(ctx, CreateDraftInput{
		SiteID: contractSite, TypeID: typeID, OwnerID: contractActor, EditorID: contractActor,
		Locale: "en", Title: "Prices by year", Body: json.RawMessage(`[]`),
		Values: []FieldValue{
			{ID: firstRowValue, FieldID: rows, RowID: &firstRow, State: "container", Kind: "container", Layout: &layout},
			{ID: scaleID(t), FieldID: year, ParentID: &firstRowValue, State: "scalar", Kind: "integer", Integer: &current},
			{ID: scaleID(t), FieldID: price, ParentID: &firstRowValue, Ordinal: 1, State: "scalar", Kind: "price", Decimal: &high, Currency: &eur},
			{ID: scaleID(t), FieldID: serial, ParentID: &firstRowValue, Ordinal: 2, State: "scalar", Kind: "integer", Integer: &firstSerial},
			{ID: scaleID(t), FieldID: adjustment, ParentID: &firstRowValue, Ordinal: 3, State: "scalar", Kind: "decimal", Decimal: &credit},
			{ID: scaleID(t), FieldID: available, ParentID: &firstRowValue, Ordinal: 4, State: "scalar", Kind: "boolean", Boolean: &yes},
			{ID: secondRowValue, FieldID: rows, RowID: &secondRow, Ordinal: 1, State: "container", Kind: "container", Layout: &layout},
			{ID: scaleID(t), FieldID: year, ParentID: &secondRowValue, State: "scalar", Kind: "integer", Integer: &previous},
			{ID: scaleID(t), FieldID: price, ParentID: &secondRowValue, Ordinal: 1, State: "scalar", Kind: "price", Decimal: &low, Currency: &usd},
			{ID: scaleID(t), FieldID: serial, ParentID: &secondRowValue, Ordinal: 2, State: "scalar", Kind: "integer", Integer: &secondSerial},
			{ID: scaleID(t), FieldID: adjustment, ParentID: &secondRowValue, Ordinal: 3, State: "scalar", Kind: "decimal", Decimal: &debit},
			{ID: scaleID(t), FieldID: available, ParentID: &secondRowValue, Ordinal: 4, State: "scalar", Kind: "boolean", Boolean: &no},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Publish(ctx, PublishInput{
		PublicationChange: PublicationChange{SiteID: contractSite, ContentID: draft.ContentID, ActorID: contractActor, ExpectedVersion: draft.Version},
		HostID:            contractHost, Revision: draft.Revision, Path: "/en/price-offers", Visibility: "public",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		op, amount, currency string
		year                 int64
		want                 int
	}{
		{"eq", high, eur, current, 1},
		{"eq", low, usd, previous, 1},
		{"eq", high, usd, previous, 0},
		{"eq", low, usd, current, 0},
		{"ne", low, usd, current, 0},
		{"ne", low, usd, previous, 0},
		{"ne", high, usd, previous, 1},
		{"gt", low, eur, current, 1},
		{"gt", low, usd, current, 0},
		{"gte", high, eur, current, 1},
		{"lt", high, usd, previous, 1},
		{"lt", high, eur, current, 0},
		{"lte", low, usd, previous, 1},
	} {
		items, err := s.ListPublished(ctx, ArchiveQuery{
			SiteID: contractSite, TypeID: typeID, Locale: "en",
			Filter: &FilterExpr{Op: "sameRow", FieldID: rows, Children: []FilterExpr{
				{Op: "eq", FieldID: year, Value: test.year},
				{Op: test.op, FieldID: price, Value: PriceFilterValue{Amount: test.amount, Currency: test.currency}},
			}},
		})
		if err != nil || len(items) != test.want {
			t.Fatalf("year %d, price %s %s %s returned %d items, want %d: %v", test.year, test.op, test.amount, test.currency, len(items), test.want, err)
		}
	}
	// Both signed limits and adjacent decimals exceed the precision of a
	// double. Test the actual driver bindings and the database's comparison.
	for _, test := range []struct {
		year  int64
		match FilterExpr
		want  int
	}{
		{current, FilterExpr{Op: "eq", FieldID: serial, Value: firstSerial}, 1},
		{current, FilterExpr{Op: "eq", FieldID: serial, Value: firstSerial - 1}, 0},
		{previous, FilterExpr{Op: "eq", FieldID: serial, Value: secondSerial}, 1},
		{previous, FilterExpr{Op: "lt", FieldID: serial, Value: secondSerial + 1}, 1},
		{current, FilterExpr{Op: "lt", FieldID: adjustment, Value: debit}, 1},
		{previous, FilterExpr{Op: "eq", FieldID: adjustment, Value: credit}, 0},
		{current, FilterExpr{Op: "eq", FieldID: available, Value: true}, 1},
		{previous, FilterExpr{Op: "eq", FieldID: available, Value: false}, 1},
		{previous, FilterExpr{Op: "ne", FieldID: available, Value: false}, 0},
	} {
		items, err := s.ListPublished(ctx, ArchiveQuery{
			SiteID: contractSite, TypeID: typeID, Locale: "en",
			Filter: &FilterExpr{Op: "sameRow", FieldID: rows, Children: []FilterExpr{
				{Op: "eq", FieldID: year, Value: test.year}, test.match,
			}},
		})
		if err != nil || len(items) != test.want {
			t.Fatalf("year %d, numeric filter %+v returned %d items, want %d: %v", test.year, test.match, len(items), test.want, err)
		}
	}
}
