// Package contentservice shares native article discovery with exact issuing
// authority, scoped selectors and private response fences across transports.
package contentservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const ResponseLimit = storage.ContentCollectionResponseLimit

var ErrResponseTooLarge = storage.ErrContentCollectionTooLarge

type Service struct {
	Store        *storage.Store
	SiteID       uuid.UUID
	HostID       uuid.UUID
	OriginHostID uuid.UUID
	GardenID     uuid.UUID
	PublicOrigin *url.URL
}
type KeysetPage struct {
	Items []storage.EditorialItem `json:"items"`
	Next  uuid.UUID               `json:"next,omitzero"`
}
type NumberedPage struct {
	Items   []storage.ContentLibraryItem `json:"items"`
	Total   int64                        `json:"total"`
	Page    int                          `json:"page"`
	PerPage int                          `json:"per_page"`
	MaxPage int                          `json:"max_page,omitempty"`
}
type ListResult struct {
	Keyset   *KeysetPage
	Numbered *NumberedPage
	Release  storage.OperationRelease
}
type FilterResult struct {
	Data    storage.ContentLibraryFilters
	Release storage.OperationRelease
}

func (s Service) Prepare(ctx context.Context, a storage.OperationAuthority, op string) (storage.ContentCollection, error) {
	return s.Store.PrepareContentCollection(ctx, a, op)
}
func applyScope(authority storage.ContentCollection, q FiltersQuery) (storage.EditorialScope, bool) {
	scope := authority.Scope
	scope.TypeID = q.TypeID
	scope.TypeKey = q.TypeKey
	scope.TypeKeys = q.TypeKeys
	scope.Locale = q.Locale
	effective := scope.Reach.Narrow(q.Locale)
	return scope, !authority.Empty && !effective.Empty()
}
func (s Service) List(ctx context.Context, a storage.OperationAuthority, raw string) (ListResult, error) {
	authority, err := s.Prepare(ctx, a, "listArticles")
	if err != nil {
		return ListResult{}, err
	}
	q, err := ParseListWithTrash(raw, authority.CanPublish, authority.CanTrash)
	if err != nil {
		return ListResult{}, err
	}
	scope, visible := applyScope(authority, q.FiltersQuery)
	scope.GardenID = s.GardenID
	result := ListResult{Release: authority.Release}
	if q.Numbered {
		data := storage.ContentLibraryPage{Items: []storage.ContentLibraryItem{}}
		if visible {
			query := q.Library
			query.Scope = scope
			query.ActorID = authority.ActorID
			data, err = s.Store.ContentLibrary(ctx, query)
		}
		result.Numbered = &NumberedPage{Items: data.Items, Total: data.Total, Page: q.Page, PerPage: q.PerPage}
		if last := storage.MaxLibraryOffset/q.PerPage + 1; data.Total > int64(last*q.PerPage) {
			result.Numbered.MaxPage = last
		}
	} else {
		items := []storage.EditorialItem{}
		if visible {
			switch {
			case q.State == "redirect-destinations":
				items, err = s.Store.ArticleRedirectDestinations(ctx, scope, s.HostID, q.After, q.Limit+1, q.Search)
			case q.Searching && strings.TrimSpace(q.Search) != "":
				items, err = s.Store.SearchEditorial(ctx, scope, q.After, q.Limit+1, q.Search)
			case q.State == "trash":
				items, err = s.Store.EditorialTrash(ctx, scope, q.After, q.Limit+1)
			default:
				items, err = s.Store.EditorialList(ctx, scope, q.After, q.Limit+1)
			}
		}
		page := KeysetPage{Items: items}
		if len(items) > q.Limit {
			page.Items = items[:q.Limit]
			page.Next = page.Items[q.Limit-1].ContentID
		}
		result.Keyset = &page
	}
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, authority.Release); fence != nil {
			return ListResult{}, fence
		}
		return ListResult{}, err
	}
	s.populatePublicURLs(ctx, &result)
	return result, nil
}

func (s Service) populatePublicURLs(ctx context.Context, result *ListResult) {
	if s.Store == nil || s.PublicOrigin == nil || s.SiteID == uuid.Nil {
		return
	}
	type cachedPolicy struct {
		policy address.Policy
		ok     bool
	}
	policies := make(map[uuid.UUID]cachedPolicy)
	originHost := s.OriginHostID
	if originHost == uuid.Nil {
		originHost = s.HostID
	}
	resolve := func(status *storage.ContentStatus) {
		if status.Path == nil || *status.Path == "" {
			return
		}
		gardenID := status.GardenID
		if gardenID == uuid.Nil {
			gardenID = s.HostID
		}
		if gardenID == uuid.Nil {
			return
		}
		entry, seen := policies[gardenID]
		if !seen {
			if originHost != uuid.Nil && gardenID != originHost {
				if g, err := s.Store.Garden(ctx, s.SiteID, gardenID); err == nil && g.State == storage.GardenStateSeparate {
					policies[gardenID] = cachedPolicy{}
					return
				}
			}
			p, err := s.Store.AddressPolicy(ctx, s.SiteID, gardenID)
			if err == nil {
				entry = cachedPolicy{policy: p, ok: true}
			}
			policies[gardenID] = entry
		}
		if !entry.ok {
			return
		}
		if u, ok := entry.policy.PublicURL(*s.PublicOrigin, *status.Path); ok {
			status.PublicURL = u.String()
		}
	}
	if result.Numbered != nil {
		for i := range result.Numbered.Items {
			resolve(&result.Numbered.Items[i].ContentStatus)
		}
	}
	if result.Keyset != nil {
		for i := range result.Keyset.Items {
			resolve(&result.Keyset.Items[i].ContentStatus)
		}
	}
}
func (s Service) Filters(ctx context.Context, a storage.OperationAuthority, raw string) (FilterResult, error) {
	authority, err := s.Prepare(ctx, a, "listArticleFilters")
	if err != nil {
		return FilterResult{}, err
	}
	q, err := ParseFilters(raw)
	if err != nil {
		return FilterResult{}, err
	}
	scope, visible := applyScope(authority, q)
	scope.GardenID = s.GardenID
	data := storage.ContentLibraryFilters{Authors: []storage.LibraryAuthor{}, Months: []string{}, Locales: []string{}, Categories: []storage.LibraryCategory{}}
	if visible {
		data, err = s.Store.ContentLibraryFilterPage(ctx, scope, authority.ActorID, authority.CanTrash, q.FilterAfter)
	} else if authority.CanTrash {
		data.Counts.Trash = new(int64)
	}
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, authority.Release); fence != nil {
			return FilterResult{}, fence
		}
		return FilterResult{}, err
	}
	return FilterResult{Data: data, Release: authority.Release}, nil
}
func (s Service) encode(ctx context.Context, data any, release storage.OperationRelease) ([]byte, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	if err = s.Store.FenceOperationRelease(ctx, release); err != nil {
		return nil, err
	}
	if len(body) > ResponseLimit {
		return nil, ErrResponseTooLarge
	}
	return body, nil
}
func (s Service) EncodeList(ctx context.Context, result ListResult) ([]byte, error) {
	if result.Numbered != nil {
		return s.encode(ctx, result.Numbered, result.Release)
	}
	if result.Keyset == nil {
		return nil, storage.ErrInvalid
	}
	return s.encode(ctx, result.Keyset, result.Release)
}

// EncodeListAs encodes another form of a list under the same final check.
func (s Service) EncodeListAs(ctx context.Context, result ListResult, data any) ([]byte, error) {
	return s.encode(ctx, data, result.Release)
}

func (s Service) EncodeFilters(ctx context.Context, result FilterResult) ([]byte, error) {
	return s.encode(ctx, result.Data, result.Release)
}
