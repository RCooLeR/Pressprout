package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"pressprout/pkg/extension"
)

const (
	Quotes           = "commerce.catalog.quotes"
	CreateQuote      = "commerce.catalog.create-quote"
	QuoteFormat      = "commerce.catalog.quote"
	QuoteLifetime    = 15 * time.Minute
	MaxQuoteLines    = 20
	MaxQuoteProducts = 16
)

// QuoteRequest contains identities and quantities only. Prices, classification,
// currency and timestamps are selected by the trusted host and approved offers.
type QuoteRequest struct {
	Lines []QuoteRequestLine `json:"lines"`
}
type QuoteRequestLine struct {
	ProductID uuid.UUID `json:"product_id"`
	VariantID uuid.UUID `json:"variant_id"`
	Quantity  int       `json:"quantity"`
}

type QuoteLine struct {
	ProductID              uuid.UUID   `json:"product_id"`
	VariantID              uuid.UUID   `json:"variant_id"`
	Quantity               int         `json:"quantity"`
	SKU                    string      `json:"sku"`
	Kind                   ProductKind `json:"kind"`
	UnitAmount             MinorUnits  `json:"unit_amount_minor"`
	LineAmount             MinorUnits  `json:"line_amount_minor"`
	OfferRevision          Version     `json:"offer_revision"`
	SourceAggregateVersion Version     `json:"source_aggregate_version"`
}

func (line *QuoteLine) UnmarshalJSON(raw []byte) error {
	var wire struct {
		ProductID              uuid.UUID   `json:"product_id"`
		VariantID              uuid.UUID   `json:"variant_id"`
		Quantity               int         `json:"quantity"`
		SKU                    string      `json:"sku"`
		Kind                   ProductKind `json:"kind"`
		UnitAmount             *MinorUnits `json:"unit_amount_minor"`
		LineAmount             *MinorUnits `json:"line_amount_minor"`
		OfferRevision          *Version    `json:"offer_revision"`
		SourceAggregateVersion *Version    `json:"source_aggregate_version"`
	}
	if extension.DecodeManagementData(raw, &wire) != nil || wire.UnitAmount == nil || wire.LineAmount == nil || wire.OfferRevision == nil || wire.SourceAggregateVersion == nil {
		return errors.New("quote line requires explicit exact amounts and approved identities")
	}
	*line = QuoteLine{wire.ProductID, wire.VariantID, wire.Quantity, wire.SKU, wire.Kind, *wire.UnitAmount, *wire.LineAmount, *wire.OfferRevision, *wire.SourceAggregateVersion}
	return nil
}

// Quote is a retained immutable operator price snapshot. Expiry does not delete
// it, and it grants no order, inventory, tax, shipping or payment authority.
type Quote struct {
	Format        string      `json:"format"`
	FormatVersion int         `json:"version"`
	ID            uuid.UUID   `json:"id"`
	CreatedAt     string      `json:"created_at"`
	ExpiresAt     string      `json:"expires_at"`
	Currency      string      `json:"currency"`
	Exponent      int         `json:"exponent"`
	Lines         []QuoteLine `json:"lines"`
	TotalAmount   MinorUnits  `json:"total_amount_minor"`
}

func (quote *Quote) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Format        string      `json:"format"`
		FormatVersion int         `json:"version"`
		ID            uuid.UUID   `json:"id"`
		CreatedAt     string      `json:"created_at"`
		ExpiresAt     string      `json:"expires_at"`
		Currency      string      `json:"currency"`
		Exponent      *int        `json:"exponent"`
		Lines         []QuoteLine `json:"lines"`
		TotalAmount   *MinorUnits `json:"total_amount_minor"`
	}
	if extension.DecodeManagementData(raw, &wire) != nil || wire.Exponent == nil || wire.TotalAmount == nil {
		return errors.New("quote requires explicit exact total and exponent")
	}
	*quote = Quote{wire.Format, wire.FormatVersion, wire.ID, wire.CreatedAt, wire.ExpiresAt, wire.Currency, *wire.Exponent, wire.Lines, *wire.TotalAmount}
	return nil
}

func quoteRequest(raw []byte) (QuoteRequest, error) {
	var request QuoteRequest
	if extension.DecodeManagementData(raw, &request) != nil || len(request.Lines) < 1 || len(request.Lines) > MaxQuoteLines {
		return request, errors.New("invalid bounded quote request")
	}
	seen := map[[2]uuid.UUID]bool{}
	products := map[uuid.UUID]bool{}
	for _, line := range request.Lines {
		pair := [2]uuid.UUID{line.ProductID, line.VariantID}
		if line.ProductID == uuid.Nil || line.VariantID == uuid.Nil || line.Quantity < 1 || line.Quantity > 999 || seen[pair] {
			return request, errors.New("quote identities and quantities must be distinct and bounded")
		}
		seen[pair] = true
		products[line.ProductID] = true
	}
	if len(products) > MaxQuoteProducts {
		return request, errors.New("too many quote products")
	}
	return request, nil
}
func quoteReferences(ctx context.Context, raw json.RawMessage) ([]extension.AggregateReference, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	request, err := quoteRequest(raw)
	if err != nil {
		return nil, err
	}
	refs := []extension.AggregateReference{}
	for _, line := range request.Lines {
		refs = append(refs, extension.AggregateReference{Aggregate: Products, RecordID: line.ProductID})
	}
	return refs, nil
}

func createQuote(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	request, err := quoteRequest(in.Payload)
	if err != nil || in.Current.Version != 0 || len(in.Current.PrivateData) != 0 || len(in.Current.PublicData) != 0 || in.PreparedAt.IsZero() || in.PreparedAt.Location() != time.UTC || in.ExpiresAt.Location() != time.UTC || in.ExpiresAt.Sub(in.PreparedAt) != QuoteLifetime {
		return extension.AggregateChange{}, errors.New("invalid quote preparation")
	}
	offers := map[uuid.UUID]PublicOffer{}
	for _, record := range in.PublicRecords {
		offer, err := PublicOfferFromData(record.PublicData)
		if err != nil || record.Aggregate != Products || offer.ProductID != record.RecordID || offer.State != Published || offer.Product == nil || offers[record.RecordID].ProductID != uuid.Nil {
			return extension.AggregateChange{}, errors.New("quote requires currently approved public offers")
		}
		offers[record.RecordID] = offer
	}
	quote := Quote{Format: QuoteFormat, FormatVersion: 1, ID: in.RecordID, CreatedAt: in.PreparedAt.Format(time.RFC3339), ExpiresAt: in.ExpiresAt.Format(time.RFC3339), Lines: []QuoteLine{}}
	used := map[uuid.UUID]bool{}
	for _, item := range request.Lines {
		offer, ok := offers[item.ProductID]
		if !ok {
			return extension.AggregateChange{}, errors.New("missing approved product")
		}
		used[item.ProductID] = true
		if quote.Currency == "" {
			quote.Currency, quote.Exponent = offer.Product.Currency, offer.Product.Exponent
		}
		if quote.Currency != offer.Product.Currency || quote.Exponent != offer.Product.Exponent {
			return extension.AggregateChange{}, errors.New("one quote requires one currency and exponent")
		}
		var variant *PublicVariant
		for index := range offer.Product.Variants {
			if offer.Product.Variants[index].ID == item.VariantID {
				variant = &offer.Product.Variants[index]
				break
			}
		}
		if variant == nil || int64(variant.SaleAmount) > math.MaxInt64/int64(item.Quantity) {
			return extension.AggregateChange{}, errors.New("invalid variant or quote amount overflow")
		}
		amount := int64(variant.SaleAmount) * int64(item.Quantity)
		if int64(quote.TotalAmount) > math.MaxInt64-amount {
			return extension.AggregateChange{}, errors.New("quote total overflow")
		}
		quote.TotalAmount += MinorUnits(amount)
		quote.Lines = append(quote.Lines, QuoteLine{ProductID: item.ProductID, VariantID: item.VariantID, Quantity: item.Quantity, SKU: variant.SKU, Kind: offer.Product.Kind, UnitAmount: variant.SaleAmount, LineAmount: MinorUnits(amount), OfferRevision: offer.OfferRevision, SourceAggregateVersion: offer.SourceAggregateVersion})
	}
	if len(used) != len(offers) {
		return extension.AggregateChange{}, errors.New("unexpected prepared product")
	}
	slices.SortFunc(quote.Lines, func(a, b QuoteLine) int {
		if c := bytes.Compare(a.ProductID[:], b.ProductID[:]); c != 0 {
			return c
		}
		return bytes.Compare(a.VariantID[:], b.VariantID[:])
	})
	raw, err := json.Marshal(quote)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	return extension.AggregateChange{PrivateData: raw, PublicData: json.RawMessage("{}")}, nil
}

func quoteTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil || parsed.Location() != time.UTC || parsed.Format(time.RFC3339) != value {
		return time.Time{}, errors.New("quote timestamps require canonical UTC seconds")
	}
	return parsed, nil
}
func QuoteFromData(raw json.RawMessage) (Quote, error) {
	var quote Quote
	if len(raw) > extension.MaxAggregateBytes || extension.DecodeManagementData(raw, &quote) != nil || quote.Format != QuoteFormat || quote.FormatVersion != 1 || quote.ID == uuid.Nil || len(quote.Lines) < 1 || len(quote.Lines) > MaxQuoteLines || len(quote.Currency) != 3 || quote.Exponent < 0 || quote.Exponent > 4 || quote.TotalAmount < 0 {
		return quote, errors.New("invalid immutable quote")
	}
	for _, c := range quote.Currency {
		if c < 'A' || c > 'Z' {
			return quote, errors.New("invalid quote currency")
		}
	}
	created, err := quoteTime(quote.CreatedAt)
	if err != nil {
		return quote, err
	}
	expires, err := quoteTime(quote.ExpiresAt)
	if err != nil || expires.Sub(created) != QuoteLifetime {
		return quote, errors.New("invalid quote lifetime")
	}
	seen := map[[2]uuid.UUID]bool{}
	products := map[uuid.UUID]bool{}
	var total int64
	for _, line := range quote.Lines {
		pair := [2]uuid.UUID{line.ProductID, line.VariantID}
		if line.ProductID == uuid.Nil || line.VariantID == uuid.Nil || line.Quantity < 1 || line.Quantity > 999 || seen[pair] || !skuPattern.MatchString(line.SKU) || (line.Kind != Digital && line.Kind != Physical) || line.UnitAmount < 0 || line.LineAmount < 0 || line.OfferRevision < 1 || line.SourceAggregateVersion < 1 || int64(line.UnitAmount) > math.MaxInt64/int64(line.Quantity) || line.LineAmount != line.UnitAmount*MinorUnits(line.Quantity) || total > math.MaxInt64-int64(line.LineAmount) {
			return quote, errors.New("invalid approved quote line")
		}
		seen[pair] = true
		products[line.ProductID] = true
		total += int64(line.LineAmount)
	}
	if len(products) > MaxQuoteProducts || total != int64(quote.TotalAmount) {
		return quote, errors.New("invalid quote total or product bound")
	}
	return quote, nil
}
func validateQuote(ctx context.Context, snapshot extension.AggregateSnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	quote, err := QuoteFromData(snapshot.PrivateData)
	if err != nil || quote.ID != snapshot.RecordID || snapshot.Version != 1 || !bytes.Equal(bytes.TrimSpace(snapshot.PublicData), []byte("{}")) {
		return errors.New("invalid private immutable quote snapshot")
	}
	if !snapshot.PreparedAt.IsZero() || !snapshot.ExpiresAt.IsZero() {
		if snapshot.PreparedAt.Location() != time.UTC || snapshot.ExpiresAt.Location() != time.UTC || snapshot.PreparedAt.Nanosecond() != 0 || snapshot.ExpiresAt.Nanosecond() != 0 || quote.CreatedAt != snapshot.PreparedAt.Format(time.RFC3339) || quote.ExpiresAt != snapshot.ExpiresAt.Format(time.RFC3339) {
			return errors.New("quote timestamps differ from host preparation")
		}
	}
	return nil
}
