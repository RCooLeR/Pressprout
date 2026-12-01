package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pressprout/modules/commerce/catalog"
	"pressprout/pkg/extension"
)

func TestCatalogPublicSDKConsumer(t *testing.T) {
	b := extension.NewBuilder()
	if err := catalog.Register(b); err != nil {
		t.Fatal(err)
	}
	r, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	cost := catalog.MinorUnits(991337)
	product := catalog.Product{ID: uuid.New(), Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: "FIRST", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}, {ID: uuid.New(), SKU: "SECOND", SaleAmount: 0}}}
	payload, _ := json.Marshal(product)
	if !strings.Contains(string(payload), `"9007199254740993"`) {
		t.Fatal("minor units lost browser-safe integer encoding")
	}
	in := extension.ManagementInput{SiteID: uuid.New(), ActorID: uuid.New(), RecordID: product.ID, Payload: payload}
	change, err := r.RunManagement(t.Context(), catalog.SaveProduct, in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(change.PublicData), "991337") || strings.Contains(string(change.PublicData), "supplier") {
		t.Fatal("supplier cost escaped into public projection")
	}
	record := extension.AggregateSnapshot{RecordID: product.ID, Version: 1, PrivateData: change.PrivateData, PublicData: change.PublicData}
	if err := r.ValidateAggregate(t.Context(), catalog.Products, record); err != nil {
		t.Fatal(err)
	}
	for _, replace := range [][2]string{{`"exponent":2,`, ""}, {`"exponent":2`, `"exponent":null`}, {`"sale_amount_minor":"9007199254740993",`, ""}, {`"sale_amount_minor":"9007199254740993"`, `"sale_amount_minor":null`}} {
		bad := json.RawMessage(strings.Replace(string(payload), replace[0], replace[1], 1))
		invalid := in
		invalid.Payload = bad
		if _, err := r.RunManagement(t.Context(), catalog.SaveProduct, invalid); err == nil {
			t.Fatal("missing or null required money metadata became zero")
		}
		stored := record
		stored.PrivateData = bad
		if r.ValidateAggregate(t.Context(), catalog.Products, stored) == nil {
			t.Fatal("stored private record omitted required money metadata")
		}
		stored = record
		stored.PublicData = json.RawMessage(strings.Replace(string(change.PublicData), replace[0], replace[1], 1))
		if r.ValidateAggregate(t.Context(), catalog.Products, stored) == nil {
			t.Fatal("stored public record omitted required money metadata")
		}
	}
	zero := product
	zero.Exponent = 0
	zero.Variants = append([]catalog.Variant(nil), product.Variants...)
	zero.Variants[0].SaleAmount = 0
	zeroPayload, _ := json.Marshal(zero)
	zeroInput := in
	zeroInput.Payload = zeroPayload
	zeroChange, err := r.RunManagement(t.Context(), catalog.SaveProduct, zeroInput)
	if err != nil {
		t.Fatal("explicit zero money/exponent rejected")
	}
	if err := r.ValidateAggregate(t.Context(), catalog.Products, extension.AggregateSnapshot{RecordID: product.ID, Version: 1, PrivateData: zeroChange.PrivateData, PublicData: zeroChange.PublicData}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"exponent":0,`, `"sale_amount_minor":"0",`} {
		stored := extension.AggregateSnapshot{RecordID: product.ID, Version: 1, PrivateData: json.RawMessage(strings.Replace(string(zeroChange.PrivateData), field, "", 1)), PublicData: zeroChange.PublicData}
		if r.ValidateAggregate(t.Context(), catalog.Products, stored) == nil {
			t.Fatal("missing stored money metadata was mistaken for an explicit zero")
		}
	}
	record.PublicData = json.RawMessage(strings.TrimSuffix(string(change.PublicData), "}") + `,"private_supplier_cost_minor":"991337"}`)
	if r.ValidateAggregate(t.Context(), catalog.Products, record) == nil {
		t.Fatal("corrupt public projection concealed private cost")
	}
	for _, value := range []string{`1`, `"01"`, `"-1"`, `"9223372036854775808"`, `"1.5"`, `"+1"`} {
		var amount catalog.MinorUnits
		if json.Unmarshal([]byte(value), &amount) == nil {
			t.Fatal("accepted invalid exact minor units")
		}
	}
	for _, mutate := range []func(*catalog.Product){func(p *catalog.Product) { p.Currency = "uah" }, func(p *catalog.Product) { p.Exponent = 5 }, func(p *catalog.Product) { p.Variants[1].ID = p.Variants[0].ID }, func(p *catalog.Product) { p.Variants[1].SKU = p.Variants[0].SKU }} {
		candidate := product
		candidate.Variants = append([]catalog.Variant(nil), product.Variants...)
		mutate(&candidate)
		if catalog.Validate(candidate) == nil {
			t.Fatal("invalid product aggregate accepted")
		}
	}
}
