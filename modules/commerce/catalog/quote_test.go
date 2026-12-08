package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func quoteFixture(t *testing.T) (*extension.Registry, extension.ManagementInput, PublicOffer) {
	t.Helper()
	builder := extension.NewBuilder()
	if err := Register(builder); err != nil {
		t.Fatal(err)
	}
	registry, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	product := uuid.New()
	variant := uuid.New()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	offer := PublicOffer{Format: OfferFormat, FormatVersion: 1, ProductID: product, State: Published, OfferRevision: 2, SourceAggregateVersion: 5, Product: &PublicProduct{ID: product, Kind: Physical, Currency: "UAH", Exponent: 2, Variants: []PublicVariant{{ID: variant, SKU: "APPROVED", SaleAmount: 9007199254740993}}}}
	raw, _ := json.Marshal(offer)
	payload, _ := json.Marshal(QuoteRequest{Lines: []QuoteRequestLine{{product, variant, 2}}})
	input := extension.ManagementInput{SiteID: uuid.New(), ActorID: uuid.New(), RecordID: uuid.New(), Payload: payload, PreparedAt: now, ExpiresAt: now.Add(QuoteLifetime), PublicRecords: []extension.ManagementPublicRecord{{Aggregate: Products, RecordID: product, PublicData: raw}}}
	return registry, input, offer
}
func TestQuoteApprovedExactArithmeticAndTrustedTimes(t *testing.T) {
	registry, in, offer := quoteFixture(t)
	change, err := registry.RunManagement(t.Context(), CreateQuote, in)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := QuoteFromData(change.PrivateData)
	if err != nil {
		t.Fatal(err)
	}
	if quote.TotalAmount != 18014398509481986 || quote.Lines[0].UnitAmount != 9007199254740993 || quote.Lines[0].OfferRevision != offer.OfferRevision || quote.Lines[0].SourceAggregateVersion != offer.SourceAggregateVersion || string(change.PublicData) != "{}" {
		t.Fatal("quote inferred or lost approved exact values")
	}
	if strings.Contains(string(change.PrivateData), "private_supplier") || strings.Contains(string(change.PublicData), "9007199254740993") {
		t.Fatal("quote exposed private/public data")
	}
	snapshot := extension.AggregateSnapshot{RecordID: in.RecordID, Version: 1, PrivateData: change.PrivateData, PublicData: change.PublicData, PreparedAt: in.PreparedAt, ExpiresAt: in.ExpiresAt}
	if err := registry.ValidateAggregate(t.Context(), Quotes, snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.PreparedAt = snapshot.PreparedAt.Add(time.Second)
	snapshot.ExpiresAt = snapshot.ExpiresAt.Add(time.Second)
	if err := registry.ValidateAggregate(t.Context(), Quotes, snapshot); err == nil {
		t.Fatal("callback replacement timestamps accepted")
	}
	snapshot.PreparedAt, snapshot.ExpiresAt = time.Time{}, time.Time{}
	if err := registry.ValidateAggregate(t.Context(), Quotes, snapshot); err != nil {
		t.Fatal("retained expired quote needs ephemeral context", err)
	}
	snapshot.Version = 2
	if err := registry.ValidateAggregate(t.Context(), Quotes, snapshot); err == nil {
		t.Fatal("immutable quote revision changed")
	}
}
func TestQuoteRejectsCallerFactsInvalidQuantitiesAndOverflow(t *testing.T) {
	registry, in, offer := quoteFixture(t)
	for _, raw := range []string{
		"{}", `{"lines":null}`, `{"lines":[],"currency":"UAH"}`,
		strings.Replace(string(in.Payload), `"quantity":2`, `"quantity":0`, 1), strings.Replace(string(in.Payload), `"quantity":2`, `"quantity":1000`, 1),
		strings.Replace(string(in.Payload), `"quantity":2`, `"quantity":null`, 1), strings.Replace(string(in.Payload), `"quantity":2`, `"quantity":2,"unit_amount_minor":"0"`, 1),
	} {
		bad := in
		bad.Payload = json.RawMessage(raw)
		if _, err := registry.RunManagement(t.Context(), CreateQuote, bad); err == nil {
			t.Fatalf("invalid quote request accepted: %s", raw)
		}
	}
	for _, mutate := range []func(*extension.ManagementInput, *PublicOffer){
		func(in *extension.ManagementInput, o *PublicOffer) {
			o.Product.Variants[0].SaleAmount = MinorUnits(math.MaxInt64)
		},
		func(in *extension.ManagementInput, o *PublicOffer) {
			o.State = Withdrawn
			o.Product = nil
			o.OfferRevision = 3
		},
		func(in *extension.ManagementInput, o *PublicOffer) { in.Current.Version = 1 },
		func(in *extension.ManagementInput, o *PublicOffer) { o.Product.Variants[0].ID = uuid.New() },
	} {
		_, copy, source := quoteFixture(t)
		mutate(&copy, &source)
		raw, _ := json.Marshal(source)
		copy.PublicRecords = []extension.ManagementPublicRecord{{Aggregate: Products, RecordID: source.ProductID, PublicData: raw}}
		if _, err := registry.RunManagement(t.Context(), CreateQuote, copy); err == nil {
			t.Fatal("unapproved or overflowing quote accepted")
		}
	}
	// Explicit zero is valid; missing/null exact money is never inferred as free.
	offer.Product.Variants[0].SaleAmount = 0
	raw, _ := json.Marshal(offer)
	in.PublicRecords[0].PublicData = raw
	change, err := registry.RunManagement(t.Context(), CreateQuote, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(change.PrivateData), `"total_amount_minor":"0"`, `"total_amount_minor":null`, 1), strings.Replace(string(change.PrivateData), `"unit_amount_minor":"0",`, "", 1), strings.Replace(string(change.PrivateData), `"exponent":2,`, "", 1)} {
		if _, err := QuoteFromData(json.RawMessage(bad)); err == nil {
			t.Fatal("missing/null money metadata accepted")
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := registry.RunManagement(canceled, CreateQuote, in); err == nil {
		t.Fatal("canceled quote accepted")
	}
}

func TestQuoteBoundariesMixedMoneyAndTotalOverflow(t *testing.T) {
	registry, in, _ := quoteFixture(t)
	request := QuoteRequest{}
	in.PublicRecords = nil
	for index := 0; index < 16; index++ {
		product := uuid.New()
		count := 1
		if index < 4 {
			count = 2
		}
		variants := []PublicVariant{}
		for variant := 0; variant < count; variant++ {
			id := uuid.New()
			variants = append(variants, PublicVariant{ID: id, SKU: fmt.Sprintf("V-%d", variant), SaleAmount: 1})
			request.Lines = append(request.Lines, QuoteRequestLine{ProductID: product, VariantID: id, Quantity: 1})
		}
		offer := PublicOffer{Format: OfferFormat, FormatVersion: 1, ProductID: product, State: Published, OfferRevision: 1, SourceAggregateVersion: 1, Product: &PublicProduct{ID: product, Kind: Physical, Currency: "UAH", Exponent: 2, Variants: variants}}
		raw, _ := json.Marshal(offer)
		in.PublicRecords = append(in.PublicRecords, extension.ManagementPublicRecord{Aggregate: Products, RecordID: product, PublicData: raw})
	}
	in.Payload, _ = json.Marshal(request)
	refs, err := registry.ManagementPublicReferences(t.Context(), CreateQuote, in.Payload)
	if err != nil || len(refs) != 16 {
		t.Fatal("valid twenty-line/sixteen-product request rejected", err)
	}
	change, err := registry.RunManagement(t.Context(), CreateQuote, in)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := QuoteFromData(change.PrivateData)
	if err != nil || len(quote.Lines) != 20 || quote.TotalAmount != 20 {
		t.Fatal("valid boundary quote rejected", err)
	}
	over := QuoteRequest{Lines: append(append([]QuoteRequestLine{}, request.Lines...), QuoteRequestLine{ProductID: uuid.New(), VariantID: uuid.New(), Quantity: 1})}
	raw, _ := json.Marshal(over)
	if _, err := registry.ManagementPublicReferences(t.Context(), CreateQuote, raw); err == nil {
		t.Fatal("twenty-one lines accepted")
	}
	over.Lines = append([]QuoteRequestLine{}, request.Lines...)
	over.Lines[1].ProductID = uuid.New()
	raw, _ = json.Marshal(over)
	if _, err := registry.ManagementPublicReferences(t.Context(), CreateQuote, raw); err == nil {
		t.Fatal("seventeen product references accepted")
	}
	over.Lines = append([]QuoteRequestLine{}, request.Lines...)
	over.Lines[1] = over.Lines[0]
	raw, _ = json.Marshal(over)
	if _, err := registry.ManagementPublicReferences(t.Context(), CreateQuote, raw); err == nil {
		t.Fatal("duplicate quoted variant accepted")
	}
	original := in.PublicRecords[0].PublicData
	for _, mutate := range []func(*PublicOffer){func(offer *PublicOffer) { offer.Product.Currency = "EUR" }, func(offer *PublicOffer) { offer.Product.Exponent = 3 }} {
		var offer PublicOffer
		if err := json.Unmarshal(original, &offer); err != nil {
			t.Fatal(err)
		}
		mutate(&offer)
		in.PublicRecords[0].PublicData, _ = json.Marshal(offer)
		if _, err := registry.RunManagement(t.Context(), CreateQuote, in); err == nil {
			t.Fatal("mixed currency or exponent accepted")
		}
	}
	_, in, offer := quoteFixture(t)
	offer.Product.Variants[0].SaleAmount = MinorUnits(math.MaxInt64)
	extra := PublicVariant{ID: uuid.New(), SKU: "EXTRA", SaleAmount: 1}
	offer.Product.Variants = append(offer.Product.Variants, extra)
	in.PublicRecords[0].PublicData, _ = json.Marshal(offer)
	in.Payload, _ = json.Marshal(QuoteRequest{Lines: []QuoteRequestLine{{ProductID: offer.ProductID, VariantID: offer.Product.Variants[0].ID, Quantity: 1}, {ProductID: offer.ProductID, VariantID: extra.ID, Quantity: 1}}})
	if _, err := registry.RunManagement(t.Context(), CreateQuote, in); err == nil {
		t.Fatal("total addition overflow accepted")
	}
}
