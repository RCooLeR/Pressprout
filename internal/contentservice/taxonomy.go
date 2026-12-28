package contentservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type TaxonomyQuery struct {
	GardenID     uuid.UUID
	Locale, Kind string
	After        uuid.UUID
	Limit        int
	Counts       bool
}
type TaxonomyPage struct {
	Items []storage.TaxonomyTerm `json:"items"`
	Next  uuid.UUID              `json:"next,omitzero"`
}
type TaxonomyResult struct {
	Data    TaxonomyPage
	Release storage.OperationRelease
}

// ParseTaxonomyQuery rejects ambiguous selectors before a delegated query.
func ParseTaxonomyQuery(raw string) (TaxonomyQuery, error) {
	if len(raw) > 8192 {
		return TaxonomyQuery{}, storage.ErrInvalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return TaxonomyQuery{}, storage.ErrInvalid
	}
	for name, entries := range values {
		if len(entries) != 1 || entries[0] == "" || (name != "locale" && name != "kind" && name != "after" && name != "limit" && name != "counts" && name != "garden_id") {
			return TaxonomyQuery{}, storage.ErrInvalid
		}
	}
	locale, err := storage.CanonicalLocale(values.Get("locale"))
	if err != nil || locale != values.Get("locale") {
		return TaxonomyQuery{}, storage.ErrInvalid
	}
	q := TaxonomyQuery{Locale: locale, Kind: values.Get("kind"), Limit: 50}
	if values.Has("garden_id") {
		q.GardenID, err = uuid.Parse(values.Get("garden_id"))
		if err != nil || q.GardenID == uuid.Nil || q.GardenID.String() != values.Get("garden_id") {
			return TaxonomyQuery{}, storage.ErrInvalid
		}
	}
	if q.Kind != "" && q.Kind != "category" && q.Kind != "tag" {
		return TaxonomyQuery{}, storage.ErrInvalid
	}
	if values.Has("counts") {
		if values.Get("counts") != "1" {
			return TaxonomyQuery{}, storage.ErrInvalid
		}
		q.Counts = true
	}
	if values.Has("after") {
		q.After, err = uuid.Parse(values.Get("after"))
		if err != nil || q.After == uuid.Nil || q.After.String() != values.Get("after") {
			return TaxonomyQuery{}, storage.ErrInvalid
		}
	}
	if values.Has("limit") {
		q.Limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || q.Limit < 1 {
			return TaxonomyQuery{}, storage.ErrInvalid
		}
		q.Limit = min(q.Limit, 100)
	}
	return q, nil
}

// ReadTaxonomyTerms is the native paginated term query used by every adapter.
func ReadTaxonomyTerms(ctx context.Context, store *storage.Store, site uuid.UUID, q TaxonomyQuery) (TaxonomyPage, error) {
	if store == nil || site == uuid.Nil || q.Limit < 1 || q.Limit > 100 {
		return TaxonomyPage{}, storage.ErrInvalid
	}
	items, err := store.ListTaxonomyTermsForGarden(ctx, site, q.GardenID, q.Locale, q.Kind, q.After, q.Limit+1, q.Counts)
	if err != nil {
		return TaxonomyPage{}, err
	}
	if items == nil {
		items = []storage.TaxonomyTerm{}
	}
	page := TaxonomyPage{Items: items}
	if len(items) > q.Limit {
		page.Items = items[:q.Limit]
		page.Next = items[q.Limit-1].ID
	}
	return page, nil
}
func (s Service) Taxonomy(ctx context.Context, a storage.OperationAuthority, raw string) (TaxonomyResult, error) {
	proof, err := s.Prepare(ctx, a, "listTaxonomyTerms")
	if err != nil {
		return TaxonomyResult{}, err
	}
	q, err := ParseTaxonomyQuery(raw)
	if err != nil {
		return TaxonomyResult{}, err
	}
	if proof.Empty || proof.Scope.Reach.Narrow(q.Locale).Empty() || (proof.Scope.Locale != "" && proof.Scope.Locale != q.Locale) {
		return TaxonomyResult{}, storage.ErrForbidden
	}
	if q.GardenID == uuid.Nil {
		q.GardenID = s.GardenID
	}
	checkGarden := q.GardenID
	if checkGarden == uuid.Nil {
		checkGarden = s.HostID
	}
	acc := proof.Release.Access()
	if !acc.CoversLocaleInGarden(storage.CapReadDraft, checkGarden, q.Locale) && !acc.Site(storage.CapTaxonomy) {
		return TaxonomyResult{}, storage.ErrForbidden
	}
	if q.Counts && !proof.CanOperate && !acc.Place(storage.CapTaxonomy, storage.PlaceIn(checkGarden)) {
		return TaxonomyResult{}, &storage.CapabilityError{Capability: storage.CapTaxonomy, Part: "Counting the use of terms"}
	}
	data, err := ReadTaxonomyTerms(ctx, s.Store, a.SiteID, q)
	if err != nil {
		if e := s.Store.FenceOperationRelease(ctx, proof.Release); e != nil {
			return TaxonomyResult{}, e
		}
		return TaxonomyResult{}, err
	}
	return TaxonomyResult{Data: data, Release: proof.Release}, nil
}
func (s Service) EncodeTaxonomy(ctx context.Context, r TaxonomyResult) ([]byte, error) {
	body, err := json.Marshal(r.Data)
	if err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, r.Release); err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, ErrResponseTooLarge
	}
	return body, nil
}
