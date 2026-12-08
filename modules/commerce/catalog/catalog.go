// Package catalog is an optional commerce catalog foundation. It manages one
// product and its variants atomically; it does not implement stock or payments.
package catalog

import (
	"embed"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

const (
	ModuleID      = "commerce.catalog"
	Products      = "commerce.catalog.products"
	SaveProduct   = "commerce.catalog.save-product"
	PurgeProduct  = "commerce.catalog.purge-product"
	PublishOffer  = "commerce.catalog.publish-offer"
	WithdrawOffer = "commerce.catalog.withdraw-offer"
	MaxVariants   = 100
)

//go:embed module.json migrations
var files embed.FS

// MinorUnits has an exact decimal-string JSON representation for browser APIs.
// It stores integer units without inferring a currency exponent from locale.
type MinorUnits int64

func (amount MinorUnits) MarshalJSON() ([]byte, error) {
	if amount < 0 {
		return nil, errors.New("negative minor units")
	}
	return json.Marshal(strconv.FormatInt(int64(amount), 10))
}
func (amount *MinorUnits) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) != nil || !minorPattern.MatchString(text) {
		return errors.New("minor units require a canonical nonnegative decimal string")
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return errors.New("minor units exceed int64")
	}
	*amount = MinorUnits(value)
	return nil
}

var minorPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,18})$`)
var skuPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type Variant struct {
	ID                  uuid.UUID   `json:"id"`
	SKU                 string      `json:"sku"`
	SaleAmount          MinorUnits  `json:"sale_amount_minor"`
	PrivateSupplierCost *MinorUnits `json:"private_supplier_cost_minor,omitempty"`
}

type Product struct {
	Kind     ProductKind `json:"kind,omitempty"`
	ID       uuid.UUID   `json:"id"`
	Currency string      `json:"currency"`
	Exponent int         `json:"exponent"`
	Variants []Variant   `json:"variants"`
}

func (product *Product) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Kind     ProductKind `json:"kind,omitempty"`
		ID       uuid.UUID   `json:"id"`
		Currency string      `json:"currency"`
		Exponent *int        `json:"exponent"`
		Variants []Variant   `json:"variants"`
	}
	if err := extension.DecodeManagementData(raw, &wire); err != nil {
		return err
	}
	if wire.Exponent == nil {
		return errors.New("product requires an explicit exponent")
	}
	*product = Product{Kind: wire.Kind, ID: wire.ID, Currency: wire.Currency, Exponent: *wire.Exponent, Variants: wire.Variants}
	return nil
}

func (variant *Variant) UnmarshalJSON(raw []byte) error {
	var wire struct {
		ID                  uuid.UUID   `json:"id"`
		SKU                 string      `json:"sku"`
		SaleAmount          *MinorUnits `json:"sale_amount_minor"`
		PrivateSupplierCost *MinorUnits `json:"private_supplier_cost_minor,omitempty"`
	}
	if err := extension.DecodeManagementData(raw, &wire); err != nil {
		return err
	}
	if wire.SaleAmount == nil {
		return errors.New("variant requires an explicit sale amount")
	}
	*variant = Variant{ID: wire.ID, SKU: wire.SKU, SaleAmount: *wire.SaleAmount, PrivateSupplierCost: wire.PrivateSupplierCost}
	return nil
}

// PublicVariant deliberately has no private supplier-cost field.
type PublicVariant struct {
	ID         uuid.UUID  `json:"id"`
	SKU        string     `json:"sku"`
	SaleAmount MinorUnits `json:"sale_amount_minor"`
}
type PublicProduct struct {
	Kind     ProductKind     `json:"kind,omitempty"`
	ID       uuid.UUID       `json:"id"`
	Currency string          `json:"currency"`
	Exponent int             `json:"exponent"`
	Variants []PublicVariant `json:"variants"`
}

func (product *PublicProduct) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Kind     ProductKind     `json:"kind,omitempty"`
		ID       uuid.UUID       `json:"id"`
		Currency string          `json:"currency"`
		Exponent *int            `json:"exponent"`
		Variants []PublicVariant `json:"variants"`
	}
	if err := extension.DecodeManagementData(raw, &wire); err != nil {
		return err
	}
	if wire.Exponent == nil {
		return errors.New("public product requires an explicit exponent")
	}
	*product = PublicProduct{Kind: wire.Kind, ID: wire.ID, Currency: wire.Currency, Exponent: *wire.Exponent, Variants: wire.Variants}
	return nil
}

func (variant *PublicVariant) UnmarshalJSON(raw []byte) error {
	var wire struct {
		ID         uuid.UUID   `json:"id"`
		SKU        string      `json:"sku"`
		SaleAmount *MinorUnits `json:"sale_amount_minor"`
	}
	if err := extension.DecodeManagementData(raw, &wire); err != nil {
		return err
	}
	if wire.SaleAmount == nil {
		return errors.New("public variant requires an explicit sale amount")
	}
	*variant = PublicVariant{ID: wire.ID, SKU: wire.SKU, SaleAmount: *wire.SaleAmount}
	return nil
}

func Register(builder *extension.Builder) error {
	return builder.ModuleWithHandlers(files, extension.Handlers{
		PublicAggregates: map[string]extension.PublicAggregatePresenter{ProductBlock: presentOffer},
		Management: map[string]extension.ManagementCommand{
			SaveProduct: saveProduct, PurgeProduct: purgeProduct,
			PublishOffer: publishOffer, WithdrawOffer: withdrawOffer, CreateQuote: createQuote, CreateOrder: createOrder,
		},
		Aggregates:           map[string]extension.AggregateValidator{Products: validateRecord, Quotes: validateQuote, Orders: validateOrder},
		ManagementReferences: map[string]extension.ManagementReferenceSelector{CreateQuote: quoteReferences, CreateOrder: quoteReferences},
	})
}

func Validate(product Product) error {
	if !validProductKind(product.Kind) || product.ID == uuid.Nil || len(product.Currency) != 3 || product.Currency != strings.ToUpper(product.Currency) || product.Exponent < 0 || product.Exponent > 4 || len(product.Variants) == 0 || len(product.Variants) > MaxVariants {
		return errors.New("invalid catalog product")
	}
	for _, c := range product.Currency {
		if c < 'A' || c > 'Z' {
			return errors.New("invalid currency code")
		}
	}
	ids, skus := map[uuid.UUID]bool{}, map[string]bool{}
	for _, variant := range product.Variants {
		if variant.ID == uuid.Nil || ids[variant.ID] || !skuPattern.MatchString(variant.SKU) || skus[variant.SKU] || variant.SaleAmount < 0 || variant.PrivateSupplierCost != nil && *variant.PrivateSupplierCost < 0 {
			return errors.New("invalid or repeated product variant")
		}
		ids[variant.ID], skus[variant.SKU] = true, true
	}
	return nil
}

// ProductFromRecord is the typed private repository boundary for operator reads.
func ProductFromRecord(record extension.AggregateSnapshot) (Product, error) {
	decoded, err := RecordFromSnapshot(record)
	return decoded.Draft, err
}

func publicProduct(product Product) PublicProduct {
	result := PublicProduct{Kind: product.Kind, ID: product.ID, Currency: product.Currency, Exponent: product.Exponent, Variants: make([]PublicVariant, len(product.Variants))}
	for index, variant := range product.Variants {
		result.Variants[index] = PublicVariant{ID: variant.ID, SKU: variant.SKU, SaleAmount: variant.SaleAmount}
	}
	return result
}
