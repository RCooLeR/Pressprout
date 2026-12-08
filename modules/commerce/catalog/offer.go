package catalog

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const (
	RecordFormat        = "commerce.catalog.record"
	RecordFormatVersion = 2
	OfferFormat         = "commerce.catalog.offer"
	OfferFormatVersion  = 1
)

type ProductKind string

const (
	Unclassified ProductKind = ""
	Digital      ProductKind = "digital"
	Physical     ProductKind = "physical"
)

func validProductKind(kind ProductKind) bool {
	return kind == Unclassified || kind == Digital || kind == Physical
}

type OfferState string

const (
	Unpublished OfferState = "unpublished"
	Published   OfferState = "published"
	Withdrawn   OfferState = "withdrawn"
)

// Version preserves approval/source identities exactly across JSON consumers.
// Zero is reserved for an offer that has never been published.
type Version int64

func (v Version) String() string { return strconv.FormatInt(int64(v), 10) }

func (v Version) MarshalJSON() ([]byte, error) {
	if v < 0 {
		return nil, errors.New("negative catalog version")
	}
	return json.Marshal(strconv.FormatInt(int64(v), 10))
}
func (v *Version) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) != nil || !minorPattern.MatchString(text) {
		return errors.New("catalog version requires a canonical nonnegative decimal string")
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return errors.New("catalog version exceeds int64")
	}
	*v = Version(value)
	return nil
}

// PublicOffer contains only approved public product fields. It never carries
// the current private aggregate version, draft, or retained private source.
type PublicOffer struct {
	Format                 string         `json:"format"`
	FormatVersion          int            `json:"version"`
	ProductID              uuid.UUID      `json:"product_id"`
	State                  OfferState     `json:"state"`
	OfferRevision          Version        `json:"offer_revision"`
	SourceAggregateVersion Version        `json:"source_aggregate_version"`
	Product                *PublicProduct `json:"product,omitempty"`
}

func (offer *PublicOffer) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Format                 string          `json:"format"`
		FormatVersion          int             `json:"version"`
		ProductID              uuid.UUID       `json:"product_id"`
		State                  OfferState      `json:"state"`
		OfferRevision          *Version        `json:"offer_revision"`
		SourceAggregateVersion *Version        `json:"source_aggregate_version"`
		Product                json.RawMessage `json:"product"`
	}
	if extension.DecodeManagementData(raw, &wire) != nil || wire.OfferRevision == nil || wire.SourceAggregateVersion == nil {
		return errors.New("invalid public offer envelope")
	}
	result := PublicOffer{Format: wire.Format, FormatVersion: wire.FormatVersion, ProductID: wire.ProductID, State: wire.State, OfferRevision: *wire.OfferRevision, SourceAggregateVersion: *wire.SourceAggregateVersion}
	if len(wire.Product) > 0 {
		if wire.State != Published {
			return errors.New("unavailable offer must omit product")
		}
		var product PublicProduct
		if extension.DecodeManagementData(wire.Product, &product) != nil {
			return errors.New("invalid approved public product")
		}
		result.Product = &product
	}
	if err := validatePublicOffer(result); err != nil {
		return err
	}
	*offer = result
	return nil
}

func validatePublicOffer(offer PublicOffer) error {
	if offer.Format != OfferFormat || offer.FormatVersion != OfferFormatVersion || offer.ProductID == uuid.Nil {
		return errors.New("invalid public offer identity")
	}
	switch offer.State {
	case Unpublished:
		if offer.OfferRevision != 0 || offer.SourceAggregateVersion != 0 || offer.Product != nil {
			return errors.New("unpublished offer has approval data")
		}
	case Withdrawn:
		if offer.OfferRevision < 2 || offer.SourceAggregateVersion < 1 || offer.Product != nil {
			return errors.New("invalid withdrawn offer")
		}
	case Published:
		if offer.OfferRevision < 1 || offer.SourceAggregateVersion < 1 || offer.Product == nil || offer.Product.ID != offer.ProductID || offer.Product.Kind == Unclassified || validatePublicProduct(*offer.Product) != nil {
			return errors.New("invalid published offer")
		}
	default:
		return errors.New("invalid offer state")
	}
	if offer.State == Published {
		_, err := publicOfferView(offer)
		return err
	}
	return nil
}

func validatePublicProduct(public PublicProduct) error {
	product := Product{Kind: public.Kind, ID: public.ID, Currency: public.Currency, Exponent: public.Exponent, Variants: make([]Variant, len(public.Variants))}
	for i, v := range public.Variants {
		product.Variants[i] = Variant{ID: v.ID, SKU: v.SKU, SaleAmount: v.SaleAmount}
	}
	return Validate(product)
}

// PublicOfferFromData decodes only the new explicit approval envelope. Legacy
// 0.1 public_data is not an approval. Public hosts should present every absent,
// invalid, unpublished or withdrawn offer as the same unavailable result.
func PublicOfferFromData(raw json.RawMessage) (PublicOffer, error) {
	data, err := extension.CanonicalManagementObject(raw, extension.MaxAggregatePublicBytes)
	if err != nil {
		return PublicOffer{}, errors.New("invalid public offer")
	}
	var offer PublicOffer
	if extension.DecodeManagementData(data, &offer) != nil {
		return PublicOffer{}, errors.New("invalid public offer")
	}
	return offer, nil
}
