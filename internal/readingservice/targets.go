package readingservice

import (
	"context"
	"errors"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const TargetPageBodyLimit = 1 << 20

var ErrTargetQuery = errors.New("invalid Reading target query")

// TargetQueryError preserves the established native HTTP problem category and
// detail while allowing other transports to return a generic argument error.
type TargetQueryError struct{ Category, Detail string }

func (e *TargetQueryError) Error() string { return e.Detail }
func (e *TargetQueryError) Unwrap() error { return ErrTargetQuery }
func targetQueryError(category, detail string) error {
	return &TargetQueryError{Category: category, Detail: detail}
}

type TargetQuery struct {
	Locale    string
	Text      string
	Kind      string
	ContentID uuid.UUID
	After     uuid.UUID
	Limit     int
}
type Target struct {
	ContentID uuid.UUID `json:"content_id"`
	Title     string    `json:"title"`
	Path      string    `json:"path"`
}
type TargetPage struct {
	Items []Target  `json:"items"`
	Next  uuid.UUID `json:"next,omitzero"`
}

// ParseTargetQuery retains the native picker grammar, including the positive
// page-size clamp and presence-based exact-lookup exclusions.
func ParseTargetQuery(raw string) (TargetQuery, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return TargetQuery{}, targetQueryError("query", "Invalid query encoding.")
	}
	for key, entries := range values {
		if len(entries) != 1 || (entries[0] == "" && key != "q") || (key != "locale" && key != "q" && key != "after" && key != "limit" && key != "content_id" && key != "kind" && key != "garden" && key != "garden_id") {
			return TargetQuery{}, targetQueryError("query", "Invalid reading target query.")
		}
	}
	locale, err := storage.CanonicalLocale(values.Get("locale"))
	if err != nil || locale != values.Get("locale") {
		return TargetQuery{}, targetQueryError("locale", "Supply a canonical locale.")
	}
	result := TargetQuery{Locale: locale, Text: values.Get("q"), Kind: values.Get("kind"), Limit: 50}
	if result.Kind != "" && result.Kind != "posts-page" {
		return TargetQuery{}, targetQueryError("query", "The reading target kind must be posts-page.")
	}
	if values.Has("content_id") {
		result.ContentID, err = uuid.Parse(values.Get("content_id"))
		if err != nil || result.ContentID == uuid.Nil || values.Has("q") || values.Has("after") {
			return TargetQuery{}, targetQueryError("query", "Use content_id without a search query or page cursor.")
		}
	}
	if values.Has("after") {
		result.After, err = uuid.Parse(values.Get("after"))
		if err != nil || result.After == uuid.Nil {
			return TargetQuery{}, targetQueryError("cursor", "Invalid page cursor.")
		}
	}
	if values.Has("limit") {
		result.Limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || result.Limit < 1 {
			return TargetQuery{}, targetQueryError("limit", "Invalid page size.")
		}
		result.Limit = min(result.Limit, 100)
	}
	return result, nil
}
func (s Service) Targets(ctx context.Context, a storage.OperationAuthority, q TargetQuery) (Result[TargetPage], error) {
	release, err := s.Store.PrepareSiteOperation(ctx, a, "listReadingTargets")
	if err != nil {
		return Result[TargetPage]{}, err
	}
	if s.HostID == uuid.Nil {
		return Result[TargetPage]{}, ErrTargetQuery
	}
	if !release.Access().Place(storage.CapSettings, storage.PlaceIn(s.HostID)) {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[TargetPage]{}, fence
		}
		return Result[TargetPage]{}, storage.ErrForbidden
	}
	canonical, err := storage.CanonicalLocale(q.Locale)
	if err != nil || canonical != q.Locale || s.HostID == uuid.Nil || q.Limit < 1 || q.Limit > 100 || (q.Kind != "" && q.Kind != "posts-page") || (q.ContentID != uuid.Nil && (q.Text != "" || q.After != uuid.Nil)) {
		return Result[TargetPage]{}, ErrTargetQuery
	}
	scope := storage.EditorialScope{SiteID: a.SiteID, Reach: storage.EverythingReach(), Locale: q.Locale, ContentID: q.ContentID}
	if q.Kind == "posts-page" {
		scope.TypeNamespace, scope.TypeKey = "core", "page"
	}
	items, err := s.Store.ArticleRedirectDestinations(ctx, scope, s.HostID, q.After, q.Limit+1, q.Text)
	if err != nil {
		if fence := s.Store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[TargetPage]{}, fence
		}
		return Result[TargetPage]{}, err
	}
	page := TargetPage{Items: make([]Target, 0, len(items))}
	for _, item := range items {
		if item.Path != nil {
			page.Items = append(page.Items, Target{ContentID: item.ContentID, Title: item.Title, Path: *item.Path})
		}
	}
	if len(page.Items) > q.Limit {
		page.Items = page.Items[:q.Limit]
		page.Next = page.Items[q.Limit-1].ContentID
	}
	return Result[TargetPage]{Data: page, Release: release}, nil
}
func EncodeTargetsAndFence(ctx context.Context, s Service, result Result[TargetPage]) ([]byte, error) {
	return encodeAndFence(ctx, s, result, TargetPageBodyLimit)
}
