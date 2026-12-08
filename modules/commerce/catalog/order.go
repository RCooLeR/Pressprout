package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const (
	Orders              = "commerce.catalog.orders"
	CreateOrder         = "commerce.catalog.create-order"
	OrderFormat         = "commerce.catalog.order"
	OrderPrepared       = "prepared"
	OrderReviewLifetime = 15 * time.Minute
)

// OrderPolicies records unresolved checkout obligations. Unknown amounts are
// deliberately absent; unassessed tax/shipping never means free or zero.
type OrderPolicies struct {
	Customer string `json:"customer"`
	Tax      string `json:"tax"`
	Shipping string `json:"shipping"`
	Stock    string `json:"stock"`
	Payment  string `json:"payment"`
}

// OrderPricing is a retained immutable pricing revision, separate from order
// lifecycle concurrency. Later transitions must preserve existing revisions.
type OrderPricing struct {
	Revision       Version     `json:"revision"`
	PreparedAt     string      `json:"prepared_at"`
	ValidUntil     string      `json:"valid_until"`
	Currency       string      `json:"currency"`
	Exponent       int         `json:"exponent"`
	Lines          []QuoteLine `json:"lines"`
	SubtotalAmount MinorUnits  `json:"subtotal_amount_minor"`
}

func (pricing *OrderPricing) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Revision       *Version    `json:"revision"`
		PreparedAt     string      `json:"prepared_at"`
		ValidUntil     string      `json:"valid_until"`
		Currency       string      `json:"currency"`
		Exponent       *int        `json:"exponent"`
		Lines          []QuoteLine `json:"lines"`
		SubtotalAmount *MinorUnits `json:"subtotal_amount_minor"`
	}
	if extension.DecodeManagementData(raw, &wire) != nil || wire.Revision == nil || wire.Exponent == nil || wire.SubtotalAmount == nil {
		return errors.New("order pricing requires explicit exact revision, subtotal and exponent")
	}
	*pricing = OrderPricing{*wire.Revision, wire.PreparedAt, wire.ValidUntil, wire.Currency, *wire.Exponent, wire.Lines, *wire.SubtotalAmount}
	return nil
}

// Order is an operator-prepared order identity, not acceptance or permission to
// charge or fulfill. The first release implements only the prepared transition.
// Pricing history and its active revision survive future lifecycle evolution;
// native aggregate Version is concurrency metadata, not a pricing revision.
type Order struct {
	Format                string         `json:"format"`
	FormatVersion         int            `json:"version"`
	ID                    uuid.UUID      `json:"id"`
	State                 string         `json:"state"`
	CreatedAt             string         `json:"created_at"`
	PreparedByActorID     uuid.UUID      `json:"prepared_by_actor_id"`
	ActivePricingRevision Version        `json:"active_pricing_revision"`
	PricingSnapshots      []OrderPricing `json:"pricing_snapshots"`
	Policies              OrderPolicies  `json:"policies"`
}

func initialOrderPolicies() OrderPolicies {
	return OrderPolicies{Customer: "unprovided", Tax: "unassessed", Shipping: "unassessed", Stock: "unreserved", Payment: "not_started"}
}

func createOrder(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	request, err := quoteRequest(in.Payload)
	if err != nil || in.Current.Version != 0 || len(in.Current.PrivateData) != 0 || len(in.Current.PublicData) != 0 || in.ActorID == uuid.Nil || in.PreparedAt.IsZero() || in.PreparedAt.Location() != time.UTC || in.ExpiresAt.Location() != time.UTC || in.ExpiresAt.Sub(in.PreparedAt) != OrderReviewLifetime {
		return extension.AggregateChange{}, errors.New("invalid order preparation")
	}
	pricing, err := priceApprovedRequest(request, in.PublicRecords)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	order := Order{Format: OrderFormat, FormatVersion: 1, ID: in.RecordID, State: OrderPrepared, CreatedAt: in.PreparedAt.Format(time.RFC3339), PreparedByActorID: in.ActorID, ActivePricingRevision: 1, PricingSnapshots: []OrderPricing{{Revision: 1, PreparedAt: in.PreparedAt.Format(time.RFC3339), ValidUntil: in.ExpiresAt.Format(time.RFC3339), Currency: pricing.Currency, Exponent: pricing.Exponent, Lines: pricing.Lines, SubtotalAmount: pricing.TotalAmount}}, Policies: initialOrderPolicies()}
	raw, err := json.Marshal(order)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	return extension.AggregateChange{PrivateData: raw, PublicData: json.RawMessage("{}")}, nil
}

// OrderFromData validates the implemented prepared-order state without requiring
// current offers or a live clock. Historical pricing remains readable on restore.
func OrderFromData(raw json.RawMessage) (Order, error) {
	var order Order
	if len(raw) > extension.MaxAggregateBytes || extension.DecodeManagementData(raw, &order) != nil || order.Format != OrderFormat || order.FormatVersion != 1 || order.ID == uuid.Nil || order.PreparedByActorID == uuid.Nil || order.State != OrderPrepared || order.ActivePricingRevision != 1 || len(order.PricingSnapshots) != 1 || order.PricingSnapshots[0].Revision != 1 || order.Policies != initialOrderPolicies() {
		return order, errors.New("invalid prepared order")
	}
	pricing := order.PricingSnapshots[0]
	if order.CreatedAt != pricing.PreparedAt {
		return order, errors.New("initial pricing must match order preparation")
	}
	prepared, err := pricingTime(pricing.PreparedAt)
	if err != nil {
		return order, err
	}
	until, err := pricingTime(pricing.ValidUntil)
	if err != nil || until.Sub(prepared) != OrderReviewLifetime {
		return order, errors.New("invalid order review window")
	}
	if err := validateRetainedPricing(approvedPricing{Currency: pricing.Currency, Exponent: pricing.Exponent, Lines: pricing.Lines, TotalAmount: pricing.SubtotalAmount}); err != nil {
		return order, err
	}
	return order, nil
}

func validateOrder(ctx context.Context, snapshot extension.AggregateSnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	order, err := OrderFromData(snapshot.PrivateData)
	if err != nil || order.ID != snapshot.RecordID || snapshot.Version != 1 || !bytes.Equal(bytes.TrimSpace(snapshot.PublicData), []byte("{}")) {
		return errors.New("invalid private prepared order snapshot")
	}
	if !snapshot.PreparedAt.IsZero() || !snapshot.ExpiresAt.IsZero() {
		pricing := order.PricingSnapshots[0]
		if snapshot.PreparedAt.Location() != time.UTC || snapshot.ExpiresAt.Location() != time.UTC || snapshot.PreparedAt.Nanosecond() != 0 || snapshot.ExpiresAt.Nanosecond() != 0 || pricing.PreparedAt != snapshot.PreparedAt.Format(time.RFC3339) || pricing.ValidUntil != snapshot.ExpiresAt.Format(time.RFC3339) {
			return errors.New("order timestamps differ from host preparation")
		}
	}
	return nil
}
