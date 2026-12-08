package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

// Approval retains the private source approved by the operator. Draft saves
// cannot replace it, and it must never be passed to a public presenter.
type Approval struct {
	State                  OfferState `json:"state"`
	OfferRevision          Version    `json:"offer_revision"`
	SourceAggregateVersion Version    `json:"source_aggregate_version"`
	ApprovedSource         *Product   `json:"approved_source,omitempty"`
}

func (approval *Approval) UnmarshalJSON(raw []byte) error {
	var wire struct {
		State                  OfferState      `json:"state"`
		OfferRevision          *Version        `json:"offer_revision"`
		SourceAggregateVersion *Version        `json:"source_aggregate_version"`
		ApprovedSource         json.RawMessage `json:"approved_source"`
	}
	if extension.DecodeManagementData(raw, &wire) != nil || wire.OfferRevision == nil || wire.SourceAggregateVersion == nil {
		return errors.New("invalid private approval")
	}
	result := Approval{State: wire.State, OfferRevision: *wire.OfferRevision, SourceAggregateVersion: *wire.SourceAggregateVersion}
	if len(wire.ApprovedSource) > 0 {
		if wire.State == Unpublished {
			return errors.New("unpublished record has approved source")
		}
		var product Product
		if extension.DecodeManagementData(wire.ApprovedSource, &product) != nil {
			return errors.New("invalid approved private source")
		}
		result.ApprovedSource = &product
	}
	*approval = result
	return nil
}

// Record is the private 0.2 catalog format. Legacy reports a strictly decoded
// 0.1 record in memory; reading one never rewrites its stored bytes.
type Record struct {
	Format        string   `json:"format"`
	FormatVersion int      `json:"version"`
	Draft         Product  `json:"draft"`
	Offer         Approval `json:"offer"`
	Legacy        bool     `json:"-"`
}

func canonicalEqual(expected any, actual json.RawMessage) bool {
	data, err := json.Marshal(expected)
	if err != nil {
		return false
	}
	data, err = extension.CanonicalManagementObject(data, extension.MaxAggregatePublicBytes)
	return err == nil && bytes.Equal(data, actual)
}

// RecordFromSnapshot validates both private and public payloads. The dual
// decoder accepts only exact legacy meaning or the explicit new approval state.
func RecordFromSnapshot(snapshot extension.AggregateSnapshot) (Record, error) {
	if snapshot.RecordID == uuid.Nil || snapshot.Version < 1 {
		return Record{}, errors.New("invalid catalog record identity")
	}
	private, err := extension.CanonicalManagementObject(snapshot.PrivateData, extension.MaxAggregateBytes)
	if err != nil {
		return Record{}, errors.New("invalid private catalog record")
	}
	public, err := extension.CanonicalManagementObject(snapshot.PublicData, extension.MaxAggregatePublicBytes)
	if err != nil {
		return Record{}, errors.New("invalid public catalog record")
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(private, &members) != nil {
		return Record{}, errors.New("invalid catalog record")
	}
	var record Record
	if _, format := members["format"]; !format {
		// A legacy product never declared classification or approval. Reject any
		// new-format fields mixed into that flat shape instead of guessing intent.
		var legacy struct {
			ID       uuid.UUID `json:"id"`
			Currency string    `json:"currency"`
			Exponent *int      `json:"exponent"`
			Variants []Variant `json:"variants"`
		}
		if extension.DecodeManagementData(private, &legacy) != nil || legacy.Exponent == nil {
			return Record{}, errors.New("invalid legacy catalog record")
		}
		product := Product{ID: legacy.ID, Currency: legacy.Currency, Exponent: *legacy.Exponent, Variants: legacy.Variants}
		if product.ID != snapshot.RecordID || Validate(product) != nil || !canonicalEqual(publicProduct(product), public) {
			return Record{}, errors.New("invalid legacy catalog projection")
		}
		return Record{Format: RecordFormat, FormatVersion: RecordFormatVersion, Draft: product, Offer: Approval{State: Unpublished}, Legacy: true}, nil
	}
	if extension.DecodeManagementData(private, &record) != nil || record.Format != RecordFormat || record.FormatVersion != RecordFormatVersion || record.Draft.ID != snapshot.RecordID || Validate(record.Draft) != nil {
		return Record{}, errors.New("invalid versioned catalog record")
	}
	approval := record.Offer
	switch approval.State {
	case Unpublished:
		if approval.OfferRevision != 0 || approval.SourceAggregateVersion != 0 || approval.ApprovedSource != nil {
			return Record{}, errors.New("unpublished record has approval state")
		}
	case Published, Withdrawn:
		if approval.OfferRevision < 1 || approval.OfferRevision >= Version(snapshot.Version) || approval.SourceAggregateVersion < 1 || approval.SourceAggregateVersion >= Version(snapshot.Version) || approval.ApprovedSource == nil || approval.ApprovedSource.ID != snapshot.RecordID || approval.ApprovedSource.Kind == Unclassified || Validate(*approval.ApprovedSource) != nil {
			return Record{}, errors.New("invalid retained approval source")
		}
		if approval.State == Withdrawn && approval.OfferRevision < 2 {
			return Record{}, errors.New("invalid withdrawal revision")
		}
	default:
		return Record{}, errors.New("invalid private offer state")
	}
	expected := offerFromRecord(record)
	if validatePublicOffer(expected) != nil || !canonicalEqual(expected, public) {
		return Record{}, errors.New("public offer differs from retained approval")
	}
	return record, nil
}

func offerFromRecord(record Record) PublicOffer {
	offer := PublicOffer{Format: OfferFormat, FormatVersion: OfferFormatVersion, ProductID: record.Draft.ID, State: record.Offer.State, OfferRevision: record.Offer.OfferRevision, SourceAggregateVersion: record.Offer.SourceAggregateVersion}
	if record.Offer.State == Published && record.Offer.ApprovedSource != nil {
		product := publicProduct(*record.Offer.ApprovedSource)
		offer.Product = &product
	}
	return offer
}

func validateRecord(ctx context.Context, record extension.AggregateSnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := RecordFromSnapshot(record)
	return err
}
