package catalog

import (
	"bytes"
	"errors"
	"math"
	"slices"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// approvedPricing is calculated only from host-prepared public offer envelopes.
// Quotes and prepared orders retain this same exact pricing calculation.
type approvedPricing struct {
	Currency    string
	Exponent    int
	Lines       []QuoteLine
	TotalAmount MinorUnits
}

func priceApprovedRequest(request QuoteRequest, records []extension.ManagementPublicRecord) (approvedPricing, error) {
	offers := map[uuid.UUID]PublicOffer{}
	for _, record := range records {
		offer, err := PublicOfferFromData(record.PublicData)
		if err != nil || record.Aggregate != Products || offer.ProductID != record.RecordID || offer.State != Published || offer.Product == nil || offers[record.RecordID].ProductID != uuid.Nil {
			return approvedPricing{}, errors.New("quote requires currently approved public offers")
		}
		offers[record.RecordID] = offer
	}
	quote := approvedPricing{Lines: []QuoteLine{}}
	used := map[uuid.UUID]bool{}
	for _, item := range request.Lines {
		offer, ok := offers[item.ProductID]
		if !ok {
			return approvedPricing{}, errors.New("missing approved product")
		}
		used[item.ProductID] = true
		if quote.Currency == "" {
			quote.Currency, quote.Exponent = offer.Product.Currency, offer.Product.Exponent
		}
		if quote.Currency != offer.Product.Currency || quote.Exponent != offer.Product.Exponent {
			return approvedPricing{}, errors.New("one quote requires one currency and exponent")
		}
		var variant *PublicVariant
		for index := range offer.Product.Variants {
			if offer.Product.Variants[index].ID == item.VariantID {
				variant = &offer.Product.Variants[index]
				break
			}
		}
		if variant == nil || int64(variant.SaleAmount) > math.MaxInt64/int64(item.Quantity) {
			return approvedPricing{}, errors.New("invalid variant or quote amount overflow")
		}
		amount := int64(variant.SaleAmount) * int64(item.Quantity)
		if int64(quote.TotalAmount) > math.MaxInt64-amount {
			return approvedPricing{}, errors.New("quote total overflow")
		}
		quote.TotalAmount += MinorUnits(amount)
		quote.Lines = append(quote.Lines, QuoteLine{ProductID: item.ProductID, VariantID: item.VariantID, Quantity: item.Quantity, SKU: variant.SKU, Kind: offer.Product.Kind, UnitAmount: variant.SaleAmount, LineAmount: MinorUnits(amount), OfferRevision: offer.OfferRevision, SourceAggregateVersion: offer.SourceAggregateVersion})
	}
	if len(used) != len(offers) {
		return approvedPricing{}, errors.New("unexpected prepared product")
	}
	slices.SortFunc(quote.Lines, func(a, b QuoteLine) int {
		if c := bytes.Compare(a.ProductID[:], b.ProductID[:]); c != 0 {
			return c
		}
		return bytes.Compare(a.VariantID[:], b.VariantID[:])
	})
	return quote, nil
}

// validateRetainedPricing checks exact approved line facts without a lifecycle or deadline policy.
func validateRetainedPricing(pricing approvedPricing) error {
	if len(pricing.Lines) < 1 || len(pricing.Lines) > MaxQuoteLines || len(pricing.Currency) != 3 || pricing.Exponent < 0 || pricing.Exponent > 4 || pricing.TotalAmount < 0 {
		return errors.New("invalid retained pricing")
	}
	for _, c := range pricing.Currency {
		if c < 'A' || c > 'Z' {
			return errors.New("invalid pricing currency")
		}
	}
	seen := map[[2]uuid.UUID]bool{}
	products := map[uuid.UUID]bool{}
	var total int64
	for _, line := range pricing.Lines {
		pair := [2]uuid.UUID{line.ProductID, line.VariantID}
		if line.ProductID == uuid.Nil || line.VariantID == uuid.Nil || line.Quantity < 1 || line.Quantity > 999 || seen[pair] || !skuPattern.MatchString(line.SKU) || (line.Kind != Digital && line.Kind != Physical) || line.UnitAmount < 0 || line.LineAmount < 0 || line.OfferRevision < 1 || line.SourceAggregateVersion < 1 || int64(line.UnitAmount) > math.MaxInt64/int64(line.Quantity) || line.LineAmount != line.UnitAmount*MinorUnits(line.Quantity) || total > math.MaxInt64-int64(line.LineAmount) {
			return errors.New("invalid approved quote line")
		}
		seen[pair] = true
		products[line.ProductID] = true
		total += int64(line.LineAmount)
	}
	if len(products) > MaxQuoteProducts || total != int64(pricing.TotalAmount) {
		return errors.New("invalid quote total or product bound")
	}
	return nil
}
