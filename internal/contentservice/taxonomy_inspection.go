package contentservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type TaxonomyInspectionQuery struct {
	Locale, After string
	Limit         int
}
type TaxonomyInspectionQueryError struct{ Category, Detail string }

func (e *TaxonomyInspectionQueryError) Error() string { return e.Detail }

type TaxonomyInspectionResult struct {
	Data    any
	Release storage.OperationRelease
}
type TaxonomyTranslationPage struct {
	Items []storage.TaxonomyTerm `json:"items"`
	Next  string                 `json:"next,omitempty"`
}
type TaxonomyAliasPage struct {
	Items []string `json:"items"`
	Next  string   `json:"next,omitempty"`
}

// ParseTaxonomyInspectionQuery retains the existing native pagination and
// language normalization rules without accepting unrelated selectors.
func ParseTaxonomyInspectionQuery(operation, raw string) (TaxonomyInspectionQuery, error) {
	invalid := func(category, detail string) (TaxonomyInspectionQuery, error) {
		return TaxonomyInspectionQuery{}, &TaxonomyInspectionQueryError{category, detail}
	}
	usage, translations, aliases := operation == "taxonomyTermUsage", operation == "listTaxonomyTranslations", operation == "listTaxonomyAliases"
	if !usage && !translations && !aliases {
		return TaxonomyInspectionQuery{}, storage.ErrInvalid
	}
	maximum := 8 << 10
	if usage {
		maximum = 1 << 10
	}
	values, err := url.ParseQuery(raw)
	if len(raw) > maximum || err != nil {
		return invalid("query", "Invalid term inspection query parameters.")
	}
	for key, entries := range values {
		allowed := !translations && key == "locale" || !usage && (key == "after" || key == "limit")
		if !allowed || len(entries) != 1 {
			return invalid("query", "Invalid term inspection query parameters.")
		}
	}
	q := TaxonomyInspectionQuery{Limit: 50, After: values.Get("after")}
	if !translations {
		q.Locale, err = storage.CanonicalLocale(values.Get("locale"))
		if err != nil {
			return invalid("query", "Name the term language with locale.")
		}
	}
	if values.Has("after") {
		if translations {
			locale, err := storage.CanonicalLocale(q.After)
			if err != nil || locale != q.After {
				return invalid("cursor", "Supply a canonical locale as the cursor.")
			}
		} else if _, err := storage.NormalizeTaxonomySlug(q.After); err != nil {
			return invalid("cursor", "Invalid term alias cursor.")
		}
	}
	if values.Has("limit") {
		q.Limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || q.Limit < 1 || q.Limit > 100 {
			return invalid("limit", "Invalid term inspection page size.")
		}
	}
	return q, nil
}

func (s Service) TaxonomyInspection(ctx context.Context, authority storage.OperationAuthority, operation string, id uuid.UUID, raw string) (TaxonomyInspectionResult, error) {
	proof, err := s.Store.PrepareSiteOperation(ctx, authority, operation)
	if err != nil {
		return TaxonomyInspectionResult{}, err
	}
	fail := func(err error) (TaxonomyInspectionResult, error) {
		if fence := s.Store.FenceOperationRelease(ctx, proof); fence != nil {
			return TaxonomyInspectionResult{}, fence
		}
		return TaxonomyInspectionResult{}, err
	}
	if id == uuid.Nil {
		return fail(storage.ErrInvalid)
	}
	if err := s.Store.CheckTermAccess(ctx, proof.Access(), authority.SiteID, id); err != nil {
		return fail(err)
	}
	q, err := ParseTaxonomyInspectionQuery(operation, raw)
	if err != nil {
		return fail(err)
	}
	result := TaxonomyInspectionResult{Release: proof}
	switch operation {
	case "taxonomyTermUsage":
		result.Data, err = s.Store.TaxonomyTermUsage(ctx, authority.SiteID, id, q.Locale)
	case "listTaxonomyTranslations":
		var items []storage.TaxonomyTerm
		items, err = s.Store.ListTaxonomyTranslations(ctx, authority.SiteID, id, q.After, q.Limit+1)
		if items == nil {
			items = []storage.TaxonomyTerm{}
		}
		page := TaxonomyTranslationPage{Items: items}
		if len(items) > q.Limit {
			page.Items = items[:q.Limit]
			page.Next = page.Items[q.Limit-1].Locale
		}
		result.Data = page
	case "listTaxonomyAliases":
		var items []string
		items, err = s.Store.ListTaxonomyAliases(ctx, authority.SiteID, id, q.Locale, q.After, q.Limit+1)
		if items == nil {
			items = []string{}
		}
		page := TaxonomyAliasPage{Items: items}
		if len(items) > q.Limit {
			page.Items = items[:q.Limit]
			page.Next = page.Items[q.Limit-1]
		}
		result.Data = page
	}
	if err != nil {
		return fail(err)
	}
	return result, nil
}
func (s Service) EncodeTaxonomyInspection(ctx context.Context, result TaxonomyInspectionResult) ([]byte, error) {
	body, err := json.Marshal(result.Data)
	if fence := s.Store.FenceOperationRelease(ctx, result.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, ErrResponseTooLarge
	}
	return body, nil
}
