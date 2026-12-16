package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/RCooLeR/Pressprout/modules/commerce/catalog"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/google/uuid"
)

func registry(t *testing.T) *extension.Registry {
	t.Helper()
	builder := extension.NewBuilder()
	if err := catalog.Register(builder); err != nil {
		t.Fatal(err)
	}
	result, err := builder.Build()
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func product() catalog.Product {
	cost := catalog.MinorUnits(991337)
	return catalog.Product{Kind: catalog.Physical, ID: uuid.New(), Currency: "UAH", Exponent: 2, Variants: []catalog.Variant{{ID: uuid.New(), SKU: "FIRST", SaleAmount: 9007199254740993, PrivateSupplierCost: &cost}, {ID: uuid.New(), SKU: "SECOND", SaleAmount: 0}}}
}
func input(record extension.AggregateSnapshot, payload any) extension.ManagementInput {
	raw, _ := json.Marshal(payload)
	return extension.ManagementInput{SiteID: uuid.New(), ActorID: uuid.New(), RecordID: record.RecordID, Current: record, Payload: raw}
}
func apply(t *testing.T, r *extension.Registry, record extension.AggregateSnapshot, command string, payload any) extension.AggregateSnapshot {
	t.Helper()
	change, err := r.RunManagement(t.Context(), command, input(record, payload))
	if err != nil {
		t.Fatal(err)
	}
	if change.Purge {
		t.Fatal("unexpected purge")
	}
	next := extension.AggregateSnapshot{RecordID: record.RecordID, Version: record.Version + 1, PrivateData: change.PrivateData, PublicData: change.PublicData}
	if err := r.ValidateAggregate(t.Context(), catalog.Products, next); err != nil {
		t.Fatal(err)
	}
	return next
}
func public(t *testing.T, record extension.AggregateSnapshot) catalog.PublicOffer {
	t.Helper()
	offer, err := catalog.PublicOfferFromData(record.PublicData)
	if err != nil {
		t.Fatal(err)
	}
	return offer
}

func TestCatalogDraftApprovalAndWithdrawal(t *testing.T) {
	r, p := registry(t), product()
	current := extension.AggregateSnapshot{RecordID: p.ID}
	current = apply(t, r, current, catalog.SaveProduct, p)
	unpub := public(t, current)
	if unpub.State != catalog.Unpublished || unpub.OfferRevision != 0 || unpub.SourceAggregateVersion != 0 || unpub.Product != nil || bytes.Contains(current.PublicData, []byte("FIRST")) {
		t.Fatal("draft save exposed an offer")
	}
	if !bytes.Contains(current.PrivateData, []byte("991337")) || bytes.Contains(current.PublicData, []byte("supplier")) {
		t.Fatal("private data boundary changed")
	}
	draft, err := catalog.ProductFromRecord(current)
	if err != nil || draft.Variants[0].SaleAmount != 9007199254740993 {
		t.Fatalf("draft repository: %+v %v", draft, err)
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	approved := public(t, current)
	if approved.State != catalog.Published || approved.Product == nil || approved.OfferRevision != 1 || approved.SourceAggregateVersion != 1 || approved.Product.Kind != catalog.Physical {
		t.Fatalf("approval: %+v", approved)
	}
	if !bytes.Contains(current.PublicData, []byte(`"9007199254740993"`)) || bytes.Contains(current.PublicData, []byte("991337")) || bytes.Contains(current.PublicData, []byte("supplier")) {
		t.Fatal("approved exact price/private boundary changed")
	}
	approvedBytes := bytes.Clone(current.PublicData)
	p.Variants[0].SaleAmount = 18014398509481986
	p.Variants[0].SKU = "EDITED"
	p.Kind = catalog.Digital
	p.Currency = "EUR"
	p.Exponent = 0
	current = apply(t, r, current, catalog.SaveProduct, p)
	if !bytes.Equal(approvedBytes, current.PublicData) {
		t.Fatal("draft edit changed approved public bytes")
	}
	retained, err := catalog.RecordFromSnapshot(current)
	if err != nil || retained.Offer.ApprovedSource.Kind != catalog.Physical || retained.Draft.Kind != catalog.Digital || retained.Offer.ApprovedSource.Variants[0].SKU != "FIRST" || retained.Offer.ApprovedSource.Currency != "UAH" || retained.Offer.ApprovedSource.Exponent != 2 {
		t.Fatalf("retained approval: %+v %v", retained, err)
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	next := public(t, current)
	if next.OfferRevision != 2 || next.SourceAggregateVersion != 3 || next.Product.Kind != catalog.Digital || next.Product.Variants[0].SKU != "EDITED" || next.Product.Currency != "EUR" || next.Product.Exponent != 0 {
		t.Fatalf("new approval: %+v", next)
	}
	if _, err := r.RunManagement(t.Context(), catalog.PurgeProduct, input(current, struct{}{})); err == nil {
		t.Fatal("purged a published offer without withdrawal")
	}
	current = apply(t, r, current, catalog.WithdrawOffer, struct{}{})
	withdrawn := public(t, current)
	if withdrawn.State != catalog.Withdrawn || withdrawn.OfferRevision != 3 || withdrawn.SourceAggregateVersion != 3 || withdrawn.Product != nil || bytes.Contains(current.PublicData, []byte("EDITED")) {
		t.Fatalf("withdrawal exposed product: %+v", withdrawn)
	}
	before := bytes.Clone(current.PublicData)
	p.Variants[0].SaleAmount = 1
	current = apply(t, r, current, catalog.SaveProduct, p)
	if !bytes.Equal(before, current.PublicData) {
		t.Fatal("withdrawn draft save changed approval state")
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	if public(t, current).OfferRevision != 4 || public(t, current).SourceAggregateVersion != 6 {
		t.Fatal("republish lost monotonic approval identity")
	}
	current = apply(t, r, current, catalog.WithdrawOffer, struct{}{})
	purge, err := r.RunManagement(t.Context(), catalog.PurgeProduct, input(current, struct{}{}))
	if err != nil || !purge.Purge || len(purge.PrivateData) != 0 || len(purge.PublicData) != 0 {
		t.Fatalf("purge: %+v %v", purge, err)
	}
	tombstone := extension.AggregateSnapshot{RecordID: p.ID, Version: current.Version + 1}
	if _, err := r.RunManagement(t.Context(), catalog.PublishOffer, input(tombstone, struct{}{})); err == nil {
		t.Fatal("republished a cleared tombstone")
	}
}

func TestCatalogLegacyRemainsUnpublishedUntilExplicitClassification(t *testing.T) {
	r, p := registry(t), product()
	p.Kind = catalog.Unclassified
	private, _ := json.Marshal(p)
	legacyPublic := catalog.PublicProduct{ID: p.ID, Currency: p.Currency, Exponent: p.Exponent, Variants: []catalog.PublicVariant{{ID: p.Variants[0].ID, SKU: p.Variants[0].SKU, SaleAmount: p.Variants[0].SaleAmount}, {ID: p.Variants[1].ID, SKU: p.Variants[1].SKU, SaleAmount: 0}}}
	rawPublic, _ := json.Marshal(legacyPublic)
	legacy := extension.AggregateSnapshot{RecordID: p.ID, Version: 9, PrivateData: private, PublicData: rawPublic}
	beforePrivate, beforePublic := bytes.Clone(private), bytes.Clone(rawPublic)
	if err := r.ValidateAggregate(t.Context(), catalog.Products, legacy); err != nil {
		t.Fatal(err)
	}
	decoded, err := catalog.RecordFromSnapshot(legacy)
	if err != nil || !decoded.Legacy || decoded.Offer.State != catalog.Unpublished || decoded.Draft.Kind != catalog.Unclassified {
		t.Fatalf("legacy decoder: %+v %v", decoded, err)
	}
	if !bytes.Equal(beforePrivate, legacy.PrivateData) || !bytes.Equal(beforePublic, legacy.PublicData) {
		t.Fatal("legacy read rewrote stored bytes")
	}
	if _, err := catalog.PublicOfferFromData(rawPublic); err == nil {
		t.Fatal("legacy public_data became an approval")
	}
	if _, err := r.RunManagement(t.Context(), catalog.PublishOffer, input(legacy, struct{}{})); err == nil {
		t.Fatal("published an unclassified legacy record")
	}
	// Saving is an explicit conversion but still not an offer publication.
	current := apply(t, r, legacy, catalog.SaveProduct, p)
	if public(t, current).Product != nil || public(t, current).State != catalog.Unpublished {
		t.Fatal("legacy conversion published a product")
	}
	if _, err := r.RunManagement(t.Context(), catalog.PublishOffer, input(current, struct{}{})); err == nil {
		t.Fatal("published an unclassified versioned draft")
	}
	p.Kind = catalog.Physical
	current = apply(t, r, current, catalog.SaveProduct, p)
	if public(t, current).Product != nil {
		t.Fatal("classification alone published an offer")
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	if public(t, current).SourceAggregateVersion != 11 {
		t.Fatal("legacy approval source is not exact pre-command version")
	}
	for _, mutate := range []func(*extension.AggregateSnapshot){
		func(s *extension.AggregateSnapshot) {
			s.PrivateData = append(bytes.TrimSuffix(bytes.Clone(private), []byte("}")), []byte(`,"kind":"physical"}`)...)
		},
		func(s *extension.AggregateSnapshot) {
			s.PublicData = append(bytes.TrimSuffix(bytes.Clone(rawPublic), []byte("}")), []byte(`,"kind":"physical"}`)...)
		},
		func(s *extension.AggregateSnapshot) {
			s.PrivateData = append(bytes.TrimSuffix(bytes.Clone(private), []byte("}")), []byte(`,"format":"commerce.catalog.record"}`)...)
		},
	} {
		bad := legacy
		mutate(&bad)
		if r.ValidateAggregate(t.Context(), catalog.Products, bad) == nil {
			t.Fatal("accepted mixed legacy/new meaning")
		}
	}
}

func TestCatalogStrictOfferAndRetainedSourceValidation(t *testing.T) {
	r, p := registry(t), product()
	current := apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	for _, replacement := range [][2]string{
		{`"offer_revision":"1"`, `"offer_revision":1`}, {`"offer_revision":"1"`, `"offer_revision":null`}, {`"offer_revision":"1",`, ""},
		{`"source_aggregate_version":"1"`, `"source_aggregate_version":"2"`}, {`"state":"published"`, `"state":"withdrawn"`}, {`"version":1`, `"version":2`},
		{`"exponent":2,`, ""}, {`"sale_amount_minor":"9007199254740993",`, ""}, {`"kind":"physical",`, ""},
	} {
		bad := current
		bad.PublicData = json.RawMessage(strings.Replace(string(current.PublicData), replacement[0], replacement[1], 1))
		if bytes.Equal(bad.PublicData, current.PublicData) {
			t.Fatalf("test mutation missing %s", replacement[0])
		}
		if r.ValidateAggregate(t.Context(), catalog.Products, bad) == nil {
			t.Fatalf("accepted corrupt public approval %s", replacement[0])
		}
	}
	for _, replacement := range [][2]string{{`"approved_source":`, `"unapproved_source":`}, {`"source_aggregate_version":"1"`, `"source_aggregate_version":null`}, {`"format":"commerce.catalog.record"`, `"format":"unknown"`}, {`"version":2`, `"version":3`}} {
		bad := current
		bad.PrivateData = json.RawMessage(strings.Replace(string(current.PrivateData), replacement[0], replacement[1], 1))
		if r.ValidateAggregate(t.Context(), catalog.Products, bad) == nil {
			t.Fatal("accepted corrupt retained private source")
		}
	}
	bad := current
	bad.PublicData = append(bytes.TrimSuffix(bytes.Clone(current.PublicData), []byte("}")), []byte(`,"private_supplier_cost_minor":"991337"}`)...)
	if _, err := catalog.PublicOfferFromData(bad.PublicData); err == nil {
		t.Fatal("public-only decoder accepted private cost")
	}
	if _, err := catalog.PublicOfferFromData(json.RawMessage(`{"x":"` + strings.Repeat("x", extension.MaxAggregatePublicBytes) + `"}`)); err == nil {
		t.Fatal("unbounded public offer accepted")
	}
	empty := apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	for _, field := range []string{"product", "approved_source"} {
		bad := empty
		if field == "product" {
			bad.PublicData = append(bytes.TrimSuffix(bytes.Clone(empty.PublicData), []byte("}")), []byte(`,"product":null}`)...)
		} else {
			bad.PrivateData = json.RawMessage(strings.Replace(string(empty.PrivateData), `"source_aggregate_version":"0"`, `"source_aggregate_version":"0","approved_source":null`, 1))
		}
		if r.ValidateAggregate(t.Context(), catalog.Products, bad) == nil {
			t.Fatal("null mixed with unavailable state accepted")
		}
	}
}

func TestCatalogExactVersionsMoneyAndCommandBounds(t *testing.T) {
	for _, raw := range []string{`1`, `null`, `"01"`, `"-1"`, `"9223372036854775808"`, `"1.5"`, `"+1"`, `"1e3"`} {
		var version catalog.Version
		if json.Unmarshal([]byte(raw), &version) == nil {
			t.Fatalf("invalid exact version %s", raw)
		}
		var amount catalog.MinorUnits
		if json.Unmarshal([]byte(raw), &amount) == nil {
			t.Fatalf("invalid exact money %s", raw)
		}
	}
	r, p := registry(t), product()
	p.Exponent = 0
	p.Variants[0].SaleAmount = catalog.MinorUnits(math.MaxInt64)
	current := apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	current.Version = math.MaxInt64 - 1
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	if public(t, current).SourceAggregateVersion != catalog.Version(math.MaxInt64-1) || !bytes.Contains(current.PublicData, []byte(`"9223372036854775807"`)) {
		t.Fatal("exact int64 price/source lost")
	}
	for _, command := range []string{catalog.SaveProduct, catalog.PublishOffer, catalog.WithdrawOffer, catalog.PurgeProduct} {
		payload := any(struct{}{})
		if command == catalog.SaveProduct {
			payload = p
		}
		if _, err := r.RunManagement(t.Context(), command, input(current, payload)); err == nil {
			t.Fatalf("aggregate overflow accepted by %s", command)
		}
	}
	current = apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	for _, command := range []string{catalog.PublishOffer, catalog.WithdrawOffer, catalog.PurgeProduct} {
		if _, err := r.RunManagement(t.Context(), command, input(current, map[string]any{"unexpected": true})); err == nil {
			t.Fatal("accepted unexpected command attributes")
		}
	}
	request := input(current, struct{}{})
	first, err := r.RunManagement(t.Context(), catalog.PublishOffer, request)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := r.RunManagement(t.Context(), catalog.PublishOffer, request)
	if err != nil || !bytes.Equal(first.PrivateData, repeat.PrivateData) || !bytes.Equal(first.PublicData, repeat.PublicData) {
		t.Fatal("pure publication proposal is not repeatable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.RunManagement(ctx, catalog.PublishOffer, request); err == nil {
		t.Fatal("cancelled callback continued")
	}
	for _, mutate := range []func(*catalog.Product){func(p *catalog.Product) { p.Kind = "unknown" }, func(p *catalog.Product) { p.Currency = "uah" }, func(p *catalog.Product) { p.Exponent = 5 }, func(p *catalog.Product) { p.Variants[1].ID = p.Variants[0].ID }, func(p *catalog.Product) { p.Variants[1].SKU = p.Variants[0].SKU }} {
		candidate := product()
		mutate(&candidate)
		if catalog.Validate(candidate) == nil {
			t.Fatal("invalid product accepted")
		}
	}
}

func TestCatalogRetainedSourceAndPublicPresentationBounds(t *testing.T) {
	r, p := registry(t), product()
	p.Variants = nil
	for i := 0; i < 100; i++ {
		cost := catalog.MinorUnits(math.MaxInt64)
		p.Variants = append(p.Variants, catalog.Variant{ID: uuid.New(), SKU: fmt.Sprintf("V%d", i), SaleAmount: catalog.MinorUnits(math.MaxInt64), PrivateSupplierCost: &cost})
	}
	current := apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	if len(current.PrivateData) > extension.MaxAggregateBytes {
		t.Fatal("full retained approval exceeds private storage contract")
	}
	approved := bytes.Clone(current.PublicData)
	// The largest SKU shape remains a valid private draft, but its expanded
	// 100-row public view exceeds the SDK bound and must never be approved.
	for i := range p.Variants {
		p.Variants[i].SKU = fmt.Sprintf("V%02d", i) + strings.Repeat("x", 61)
	}
	current = apply(t, r, current, catalog.SaveProduct, p)
	if !bytes.Equal(approved, current.PublicData) || len(current.PrivateData) > extension.MaxAggregateBytes {
		t.Fatal("large draft displaced or damaged the retained source")
	}
	if _, err := r.RunManagement(t.Context(), catalog.PublishOffer, input(current, struct{}{})); err != extension.ErrPublicAggregateTooLarge {
		t.Fatalf("missing public view size warning: %v", err)
	}
	decoded, err := catalog.RecordFromSnapshot(current)
	if err != nil || len(decoded.Draft.Variants) != 100 || decoded.Offer.ApprovedSource.Variants[0].SKU != "V0" {
		t.Fatalf("large retained record became unreadable: %v", err)
	}
	bad := current
	bad.PrivateData = append(bytes.Repeat([]byte(" "), extension.MaxAggregateBytes-len(current.PrivateData)+1), current.PrivateData...)
	if _, err := catalog.RecordFromSnapshot(bad); err == nil {
		t.Fatal("private retained-source input byte limit ignored")
	}
	if _, err := r.RunManagement(t.Context(), catalog.WithdrawOffer, input(current, struct{}{})); err != nil {
		t.Fatal("a rejected large publication blocked withdrawal")
	}
	p.Variants = p.Variants[:3]
	current = apply(t, r, current, catalog.SaveProduct, p)
	if !bytes.Equal(approved, current.PublicData) {
		t.Fatal("correction replaced approved offer before publishing")
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	if bytes.Equal(approved, current.PublicData) {
		t.Fatal("correction was not published")
	}
}

func TestCatalogNativePublicPresenterUsesOnlyApprovedOffer(t *testing.T) {
	r, p := registry(t), product()
	current := apply(t, r, extension.AggregateSnapshot{RecordID: p.ID}, catalog.SaveProduct, p)
	absent := extension.PublicAggregateInput{RecordID: p.ID, Locale: "uk", PublicData: current.PublicData}
	if _, err := r.PresentPublicAggregate(t.Context(), catalog.ProductBlock, 1, absent); err == nil {
		t.Fatal("native presenter exposed an unpublished draft")
	}
	current = apply(t, r, current, catalog.PublishOffer, struct{}{})
	p.Currency = "EUR"
	p.Exponent = 0
	p.Kind = catalog.Digital
	p.Variants[0].SaleAmount = 17
	current = apply(t, r, current, catalog.SaveProduct, p)
	view, err := r.PresentPublicAggregate(t.Context(), catalog.ProductBlock, 1, extension.PublicAggregateInput{RecordID: p.ID, Locale: "ar", PublicData: current.PublicData})
	if err != nil || view.ApprovedRevision != "1" || view.SourceAggregateVersion != "1" || view.Text != "physical" || view.Rows[0].ID != p.Variants[0].ID || view.Rows[0].Money.Currency != "UAH" || view.Rows[0].Money.Exponent != 2 || view.Rows[0].Money.AmountMinor != "9007199254740993" {
		t.Fatalf("native approved projection: %+v %v", view, err)
	}
	raw, _ := json.Marshal(view)
	if bytes.Contains(raw, []byte("991337")) || bytes.Contains(raw, []byte("supplier")) || bytes.Contains(raw, []byte("draft")) {
		t.Fatal("private aggregate escaped public presenter")
	}
	if _, err := r.PresentPublicAggregate(t.Context(), catalog.ProductBlock, 1, extension.PublicAggregateInput{RecordID: uuid.New(), Locale: "en", PublicData: current.PublicData}); err == nil {
		t.Fatal("mismatched product identity rendered")
	}
	current = apply(t, r, current, catalog.WithdrawOffer, struct{}{})
	if _, err := r.PresentPublicAggregate(t.Context(), catalog.ProductBlock, 1, extension.PublicAggregateInput{RecordID: p.ID, Locale: "en", PublicData: current.PublicData}); err == nil {
		t.Fatal("withdrawal retained public rows")
	}
}
