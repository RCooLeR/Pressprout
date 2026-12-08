package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/RCooLeR/Pressprout/pkg/extension"
)

func existingRecord(in extension.ManagementInput) (Record, error) {
	if in.Current.Version < 1 || in.Current.Version == math.MaxInt64 || in.Current.RecordID != in.RecordID {
		return Record{}, errors.New("invalid current catalog version")
	}
	return RecordFromSnapshot(in.Current)
}
func encodeRecord(record Record) (extension.AggregateChange, error) {
	record.Format, record.FormatVersion, record.Legacy = RecordFormat, RecordFormatVersion, false
	private, err := json.Marshal(record)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	offer := offerFromRecord(record)
	if err := validatePublicOffer(offer); err != nil {
		return extension.AggregateChange{}, err
	}
	public, err := json.Marshal(offer)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	return extension.AggregateChange{PrivateData: private, PublicData: public}, nil
}
func emptyPayload(in extension.ManagementInput) bool {
	var payload struct{}
	return extension.DecodeManagementData(in.Payload, &payload) == nil
}

func saveProduct(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	var product Product
	if extension.DecodeManagementData(in.Payload, &product) != nil || product.ID != in.RecordID || Validate(product) != nil || in.Current.Version < 0 || in.Current.Version == math.MaxInt64 {
		return extension.AggregateChange{}, errors.New("invalid catalog draft")
	}
	record := Record{Draft: product, Offer: Approval{State: Unpublished}}
	preserve := false
	if in.Current.Version > 0 {
		current, err := existingRecord(in)
		if err != nil {
			return extension.AggregateChange{}, err
		}
		record.Offer = current.Offer
		preserve = !current.Legacy
	} else if len(in.Current.PrivateData) != 0 || len(in.Current.PublicData) != 0 {
		return extension.AggregateChange{}, errors.New("unexpected data for absent product")
	}
	change, err := encodeRecord(record)
	if err == nil && preserve {
		// Preserve the exact approval bytes; the new draft is not publication.
		change.PublicData = append(json.RawMessage(nil), in.Current.PublicData...)
	}
	return change, err
}

func publishOffer(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	if !emptyPayload(in) {
		return extension.AggregateChange{}, errors.New("publish offer takes an empty payload")
	}
	record, err := existingRecord(in)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	if record.Legacy || record.Draft.Kind == Unclassified || record.Offer.OfferRevision == Version(math.MaxInt64) {
		return extension.AggregateChange{}, errors.New("save a classified draft before publishing an offer")
	}
	// The source is the exact pre-command aggregate snapshot, not this command's
	// new version. Copying it retains approved private fields for validation only.
	source := record.Draft
	source.Variants = append([]Variant(nil), record.Draft.Variants...)
	record.Offer = Approval{State: Published, OfferRevision: record.Offer.OfferRevision + 1, SourceAggregateVersion: Version(in.Current.Version), ApprovedSource: &source}
	return encodeRecord(record)
}

func withdrawOffer(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	if !emptyPayload(in) {
		return extension.AggregateChange{}, errors.New("withdraw offer takes an empty payload")
	}
	record, err := existingRecord(in)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	if record.Offer.State != Published || record.Offer.OfferRevision == Version(math.MaxInt64) {
		return extension.AggregateChange{}, errors.New("no published offer to withdraw")
	}
	record.Offer.State = Withdrawn
	record.Offer.OfferRevision++
	return encodeRecord(record)
}

func purgeProduct(ctx context.Context, in extension.ManagementInput) (extension.AggregateChange, error) {
	if err := ctx.Err(); err != nil {
		return extension.AggregateChange{}, err
	}
	if !emptyPayload(in) {
		return extension.AggregateChange{}, errors.New("purge product takes an empty payload")
	}
	record, err := existingRecord(in)
	if err != nil {
		return extension.AggregateChange{}, err
	}
	if record.Offer.State == Published {
		return extension.AggregateChange{}, errors.New("withdraw the offer before purging its product")
	}
	return extension.AggregateChange{Purge: true}, nil
}
