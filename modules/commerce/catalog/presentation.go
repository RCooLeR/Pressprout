package catalog

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// ProductBlock is a native publication reference to a stable product identity.
const ProductBlock = "commerce.product"

func publicOfferView(offer PublicOffer) (extension.PublicAggregateView, error) {
	if offer.State != Published || offer.Product == nil {
		return extension.PublicAggregateView{}, extension.ErrPublicAggregateUnavailable
	}
	product := offer.Product
	view := extension.PublicAggregateView{
		ApprovedRevision:       offer.OfferRevision.String(),
		SourceAggregateVersion: offer.SourceAggregateVersion.String(),
		Text:                   string(product.Kind),
		Rows:                   make([]extension.PublicAggregateRow, len(product.Variants)),
	}
	for i, variant := range product.Variants {
		view.Rows[i] = extension.PublicAggregateRow{
			ID: variant.ID, Text: variant.SKU,
			Money: &extension.PublicMoney{
				AmountMinor: strconv.FormatInt(int64(variant.SaleAmount), 10),
				Currency:    product.Currency, Exponent: product.Exponent,
			},
		}
	}
	data, err := json.Marshal(view)
	if err != nil {
		return extension.PublicAggregateView{}, extension.ErrPublicAggregateUnavailable
	}
	if len(data) > extension.MaxPublicAggregateViewBytes {
		return extension.PublicAggregateView{}, extension.ErrPublicAggregateTooLarge
	}
	return view, nil
}

func presentOffer(ctx context.Context, in extension.PublicAggregateInput) (extension.PublicAggregateView, error) {
	if err := ctx.Err(); err != nil {
		return extension.PublicAggregateView{}, err
	}
	offer, err := PublicOfferFromData(in.PublicData)
	if err != nil || offer.ProductID != in.RecordID || offer.State != Published {
		return extension.PublicAggregateView{}, extension.ErrPublicAggregateUnavailable
	}
	return publicOfferView(offer)
}
