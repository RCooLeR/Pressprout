package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func TestPreparedOrderRetainsAuthoritativePricingAndUnresolvedPolicies(t *testing.T) {
	registry, in, offer := quoteFixture(t)
	change, err := registry.RunManagement(t.Context(), CreateOrder, in)
	if err != nil {
		t.Fatal(err)
	}
	order, err := OrderFromData(change.PrivateData)
	if err != nil {
		t.Fatal(err)
	}
	pricing := order.PricingSnapshots[0]
	if order.ID != in.RecordID || order.State != OrderPrepared || order.PreparedByActorID != in.ActorID || order.ActivePricingRevision != 1 || len(order.PricingSnapshots) != 1 || pricing.Revision != 1 || pricing.SubtotalAmount != 18014398509481986 || pricing.Currency != "UAH" || pricing.Exponent != 2 || pricing.Lines[0].UnitAmount != 9007199254740993 || pricing.Lines[0].OfferRevision != offer.OfferRevision || pricing.Lines[0].SourceAggregateVersion != offer.SourceAggregateVersion || order.Policies != initialOrderPolicies() || string(change.PublicData) != "{}" {
		t.Fatal("prepared order changed authoritative facts or claimed policy completion")
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(change.PrivateData, &wire); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"quote_id", "payable_total", "paid", "accepted_at", "payment_provider", "customer_details"} {
		if _, found := wire[forbidden]; found {
			t.Fatalf("prepared order contains unsupported fact %s", forbidden)
		}
	}
	snap := extension.AggregateSnapshot{RecordID: in.RecordID, Version: 1, PrivateData: change.PrivateData, PublicData: change.PublicData, PreparedAt: in.PreparedAt, ExpiresAt: in.ExpiresAt}
	if err := registry.ValidateAggregate(t.Context(), Orders, snap); err != nil {
		t.Fatal(err)
	}
	snap.PreparedAt = snap.PreparedAt.Add(time.Second)
	snap.ExpiresAt = snap.ExpiresAt.Add(time.Second)
	if err := registry.ValidateAggregate(t.Context(), Orders, snap); err == nil {
		t.Fatal("callback replaced host pricing deadline")
	}
	snap.PreparedAt, snap.ExpiresAt = time.Time{}, time.Time{}
	if err := registry.ValidateAggregate(t.Context(), Orders, snap); err != nil {
		t.Fatal("retained prepared pricing requires live offers or time", err)
	}
	snap.Version = 2
	if err := registry.ValidateAggregate(t.Context(), Orders, snap); err == nil {
		t.Fatal("unimplemented order transition accepted")
	}
	// A quote and an order share exact checked pricing, but neither consumes the other.
	quoteChange, err := registry.RunManagement(t.Context(), CreateQuote, in)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := QuoteFromData(quoteChange.PrivateData)
	if err != nil || quote.TotalAmount != pricing.SubtotalAmount || quote.Currency != pricing.Currency {
		t.Fatal("shared approved pricing diverged", err)
	}
}

func TestPreparedOrderRejectsCallerPolicyStateAndMalformedHistory(t *testing.T) {
	registry, in, _ := quoteFixture(t)
	for _, extra := range []string{`"quote_id":"10000000-0000-4000-8000-000000000001"`, `"currency":"EUR"`, `"subtotal_amount_minor":"0"`, `"policies":{"tax":"assessed"}`, `"prepared_by_actor_id":"10000000-0000-4000-8000-000000000002"`, `"created_at":"2026-12-01T00:00:00Z"`} {
		bad := in
		bad.Payload = json.RawMessage(strings.TrimSuffix(string(in.Payload), "}") + "," + extra + "}")
		if _, err := registry.RunManagement(t.Context(), CreateOrder, bad); err == nil {
			t.Fatal("caller supplied authoritative order fields")
		}
	}
	change, err := registry.RunManagement(t.Context(), CreateOrder, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(map[string]any){
		func(w map[string]any) { w["state"] = "accepted" },
		func(w map[string]any) { w["active_pricing_revision"] = "2" },
		func(w map[string]any) { delete(w, "prepared_by_actor_id") },
		func(w map[string]any) { w["pricing_snapshots"] = nil },
		func(w map[string]any) {
			w["pricing_snapshots"] = append(w["pricing_snapshots"].([]any), w["pricing_snapshots"].([]any)[0])
		},
		func(w map[string]any) { w["policies"].(map[string]any)["tax"] = "assessed" },
		func(w map[string]any) { w["policies"].(map[string]any)["stock"] = "reserved" },
		func(w map[string]any) { w["policies"].(map[string]any)["shipping"] = nil },
		func(w map[string]any) {
			w["pricing_snapshots"].([]any)[0].(map[string]any)["subtotal_amount_minor"] = nil
		},
		func(w map[string]any) { delete(w["pricing_snapshots"].([]any)[0].(map[string]any), "exponent") },
		func(w map[string]any) { w["pricing_snapshots"].([]any)[0].(map[string]any)["revision"] = 1 },
		func(w map[string]any) {
			w["pricing_snapshots"].([]any)[0].(map[string]any)["valid_until"] = "2026-12-01T12:30:00Z"
		},
		func(w map[string]any) { w["payable_total_amount_minor"] = "0" },
	} {
		var wire map[string]any
		if err := json.Unmarshal(change.PrivateData, &wire); err != nil {
			t.Fatal(err)
		}
		mutate(wire)
		raw, _ := json.Marshal(wire)
		if _, err := OrderFromData(raw); err == nil {
			t.Fatal("invalid prepared state or pricing history accepted", string(raw))
		}
	}
	// Expired retained snapshots are still valid history; the host fences writes.
	in.Current = extension.AggregateSnapshot{RecordID: in.RecordID, Version: 1, PrivateData: change.PrivateData, PublicData: change.PublicData}
	if _, err := registry.RunManagement(t.Context(), CreateOrder, in); err == nil {
		t.Fatal("existing order repriced through create")
	}
	in.Current = extension.AggregateSnapshot{}
	in.ActorID = uuid.Nil
	if _, err := registry.RunManagement(t.Context(), CreateOrder, in); err == nil {
		t.Fatal("missing preparing actor accepted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := registry.RunManagement(canceled, CreateOrder, in); err == nil {
		t.Fatal("canceled order created")
	}
}
