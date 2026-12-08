// Package seoreadservice shares native SEO reads across Desk, API keys and MCP.
package seoreadservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Bounds include whole encoded output, with room for escaped native metadata:
// 100 titles and SEO projections; 5000 aggregate counters; 33*6*256-byte
// focus phrases; and 256 complete per-type site defaults respectively.
const DraftsLimit = 2 << 20
const OverviewLimit = 64 << 10
const FocusLimit = 320 << 10

// Native site defaults allow 256*(256+512) bytes of per-type text.
// JSON HTML escaping may expand those bytes sixfold; 2 MiB also covers
// site-wide text, robots rules, profile URLs, keys and the MCP ETag envelope.
const SettingsLimit = 2 << 20

type Result struct {
	Data    any
	Version *int64
	Release storage.OperationRelease
	Limit   int
}
type Page struct {
	Items []storage.EditorialSEODraft `json:"items"`
	Next  uuid.UUID                   `json:"next,omitzero"`
}
type QueryError struct{ Category, Detail string }

func (e *QueryError) Error() string { return e.Detail }
func ParseDraftQuery(raw string) (url.Values, uuid.UUID, int, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, uuid.Nil, 0, &QueryError{"query", "Invalid query encoding."}
	}
	for name, values := range q {
		if len(values) != 1 || values[0] == "" || name != "after" && name != "limit" && name != "locale" && name != "type" {
			return nil, uuid.Nil, 0, &QueryError{"query", "Invalid draft SEO filter."}
		}
	}
	var after uuid.UUID
	if v := q.Get("after"); v != "" {
		after, err = uuid.Parse(v)
		if err != nil || after == uuid.Nil {
			return nil, uuid.Nil, 0, &QueryError{"cursor", "Invalid page cursor."}
		}
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil || limit < 1 {
			return nil, uuid.Nil, 0, &QueryError{"limit", "Invalid page size."}
		}
	}
	return q, after, min(limit, 100), nil
}
func Read(ctx context.Context, s *storage.Store, a storage.OperationAuthority, op string, target uuid.UUID, raw string, forceQuery bool) (Result, error) {
	var result Result
	if op == "getSiteSEOSettings" {
		release, err := s.PrepareSiteOperation(ctx, a, op)
		if err != nil {
			return result, err
		}
		result.Release = release
		result.Limit = SettingsLimit
		settings, err := s.SiteSEOSettings(ctx, a.SiteID)
		if err != nil {
			return Result{}, fencedError(ctx, s, release, err)
		}
		result.Data = settings
		result.Version = &settings.Version
		return result, nil
	}
	access, err := s.PrepareSEORead(ctx, a, op, target)
	if err != nil {
		return result, err
	}
	result.Release = access.Release
	switch op {
	case "listEditorialSEODrafts":
		q, after, limit, err := ParseDraftQuery(raw)
		if err != nil {
			return Result{}, fencedError(ctx, s, access.Release, err)
		}
		if locale := q.Get("locale"); locale != "" {
			locale, err = storage.CanonicalLocale(locale)
			if err != nil {
				return Result{}, fencedError(ctx, s, access.Release, err)
			}
			if access.Scope.Locale != "" && access.Scope.Locale != locale {
				return Result{}, fencedError(ctx, s, access.Release, storage.ErrForbidden)
			}
			access.Scope.Locale = locale
		}
		if typ := q.Get("type"); typ != "" {
			if err = storage.ValidateEditorialTypeKey(typ); err != nil {
				return Result{}, fencedError(ctx, s, access.Release, err)
			}
			access.Scope.TypeKey = typ
		}
		items := []storage.EditorialSEODraft{}
		if !access.Empty {
			items, err = s.EditorialSEODrafts(ctx, access.Scope, after, limit+1)
		}
		if err != nil {
			return Result{}, fencedError(ctx, s, access.Release, err)
		}
		result.Release, err = s.SealSEOReadItems(ctx, access.Release, items)
		if err != nil {
			return Result{}, err
		}
		page := Page{Items: items}
		if len(items) > limit {
			page.Items = items[:limit]
			page.Next = items[limit-1].ContentID
		}
		result.Data = page
		result.Limit = DraftsLimit
	case "getSEOOverview":
		if raw != "" || forceQuery {
			return Result{}, fencedError(ctx, s, access.Release, &QueryError{"query", "The SEO overview takes no query."})
		}
		overview := storage.SEOOverview{Complete: true, Quality: map[string]int{}}
		if !access.Empty {
			overview, err = s.SEOOverview(ctx, access.Scope, access.ActorID)
		}
		if err != nil {
			return Result{}, fencedError(ctx, s, access.Release, err)
		}
		result.Data = overview
		result.Limit = OverviewLimit
	case "getArticleSEOFocus":
		focus, err := s.ReadSEOFocus(ctx, access)
		if err != nil {
			return Result{}, fencedError(ctx, s, access.Release, err)
		}
		result.Data = focus
		result.Version = &focus.Version
		result.Limit = FocusLimit
	default:
		return Result{}, storage.ErrEditorialCredentials
	}
	return result, nil
}
func fencedError(ctx context.Context, s *storage.Store, r storage.OperationRelease, err error) error {
	if fence := s.FenceOperationRelease(ctx, r); fence != nil {
		return fence
	}
	return err
}
func EncodeAndFence(ctx context.Context, s *storage.Store, r Result) ([]byte, error) {
	body, err := json.Marshal(r.Data)
	if fence := s.FenceOperationRelease(ctx, r.Release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if r.Limit < 1 || len(body) > r.Limit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
