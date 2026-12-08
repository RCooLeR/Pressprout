package contentservice

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type TaxonomyWriteInput struct {
	ID            uuid.UUID                         `json:"term_id,omitempty"`
	Kind          string                            `json:"kind"`
	Locale        string                            `json:"locale"`
	Label         string                            `json:"label"`
	Slug          string                            `json:"slug"`
	Description   *string                           `json:"description,omitempty"`
	ParentID      *string                           `json:"parent_id,omitempty"`
	Expected      *storage.TaxonomyTermLocalization `json:"expected,omitempty"`
	ExpectedState *storage.TaxonomyTermSnapshot     `json:"expected_state,omitempty"`
}

func (i TaxonomyWriteInput) Storage() (storage.TaxonomyTermInput, error) {
	var parent *uuid.UUID
	if i.ParentID != nil {
		v := uuid.Nil
		if *i.ParentID != "" {
			var err error
			v, err = uuid.Parse(*i.ParentID)
			if err != nil || v == uuid.Nil {
				return storage.TaxonomyTermInput{}, storage.ErrTaxonomyParent
			}
		}
		parent = &v
	}
	return storage.TaxonomyTermInput{TermID: i.ID, Kind: i.Kind, Locale: i.Locale, Label: i.Label, Slug: i.Slug, Description: i.Description, ParentID: parent, Expected: i.Expected}, nil
}
func (s Service) WriteTaxonomy(ctx context.Context, a storage.OperationAuthority, i TaxonomyWriteInput, strong bool) (storage.OperationTaxonomyResult, error) {
	if strong && (i.ID == uuid.Nil || i.ExpectedState == nil || i.Expected != nil) {
		return storage.OperationTaxonomyResult{}, storage.ErrInvalid
	}
	input, err := i.Storage()
	if err != nil {
		return storage.OperationTaxonomyResult{}, err
	}
	return s.Store.WriteOperationTaxonomyTerm(ctx, a, input, i.ExpectedState)
}
func (s Service) EncodeTaxonomyWrite(ctx context.Context, r storage.OperationTaxonomyResult) ([]byte, error) {
	var v any = r.Term
	if r.Current != nil {
		v = map[string]any{"current": r.Current}
	}
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, r.Release); err != nil {
		return nil, err
	}
	return body, nil
}

// DeleteTaxonomy runs the native multi-step rewrite under the exact delegated authority.
func (s Service) DeleteTaxonomy(ctx context.Context, a storage.OperationAuthority, id uuid.UUID, locale string, expected storage.TaxonomyTermSnapshot) (storage.OperationTaxonomyDeleteResult, error) {
	result, err := s.Store.DeleteOperationTaxonomyTerm(ctx, a, id, locale, expected)
	switch {
	case result.Unknown:
		result.Status = "unknown"
	case result.Complete:
		result.Status = "complete"
	case result.Current != nil:
		result.Status = "stale"
	case result.InUse != nil:
		result.Status = "in_use"
	default:
		result.Status = "partial"
	}
	return result, err
}
func (s Service) EncodeTaxonomyDelete(ctx context.Context, r storage.OperationTaxonomyDeleteResult) ([]byte, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, r.Release); err != nil {
		return nil, err
	}
	return body, nil
}

// DeleteNativeTaxonomy obtains Desk's initial state under authority before using the shared coordinator.
func (s Service) DeleteNativeTaxonomy(ctx context.Context, a storage.OperationAuthority, id uuid.UUID, locale string) (storage.OperationTaxonomyDeleteResult, error) {
	expected, err := s.Store.PrepareTaxonomyDeletion(ctx, a, id, locale)
	if err != nil {
		return storage.OperationTaxonomyDeleteResult{}, err
	}
	return s.DeleteTaxonomy(ctx, a, id, locale, expected)
}
