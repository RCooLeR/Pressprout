// Package mediaservice shares the operator's private media library reads
// across the native HTTP and delegated machine transports.
package mediaservice

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const BodyLimit = 1 << 20

type Page struct {
	Items []storage.MediaLibraryItem `json:"items"`
	Next  uuid.UUID                  `json:"next,omitzero"`
}
type Result struct {
	Data    Page
	Release storage.OperationRelease
}

// ParseQuery follows the native media library grammar and requests one lookahead.
func ParseQuery(query url.Values) (storage.MediaLibraryQuery, error) {
	limit, before := 50, uuid.Nil
	if query.Has("limit") {
		n, err := strconv.Atoi(query.Get("limit"))
		if err != nil || n < 1 || n > 100 || len(query["limit"]) != 1 {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
		limit = n
	}
	if query.Has("before") {
		var err error
		before, err = uuid.Parse(query.Get("before"))
		if err != nil || before == uuid.Nil || len(query["before"]) != 1 {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
	}
	for _, name := range []string{"view", "type", "month", "unattached", "prefix", "q", "garden", "garden_id"} {
		if len(query[name]) > 1 {
			return storage.MediaLibraryQuery{}, storage.ErrInvalid
		}
	}
	q := storage.MediaLibraryQuery{Limit: limit + 1, Before: before, Prefix: query.Get("prefix"), Search: query.Get("q")}
	switch query.Get("view") {
	case "":
	case "files":
		q.Files = true
	default:
		return q, storage.ErrInvalid
	}
	if kind := query.Get("type"); kind != "" {
		if !slices.Contains(storage.MediaTypes, kind) {
			return q, storage.ErrInvalid
		}
		q.Type = kind
	}
	if month := query.Get("month"); month != "" {
		start, err := time.Parse("2006-01", month)
		if err != nil || start.Format("2006-01") != month {
			return q, storage.ErrInvalid
		}
		q.From, q.Until = start, start.AddDate(0, 1, 0)
	}
	switch query.Get("unattached") {
	case "":
	case "1", "true":
		q.Unattached = true
	default:
		return q, storage.ErrInvalid
	}
	return q, nil
}

func List(ctx context.Context, store *storage.Store, authority storage.OperationAuthority, operation string, query storage.MediaLibraryQuery) (Result, error) {
	if operation != "listMedia" && operation != "listMediaVersions" {
		return Result{}, storage.ErrInvalid
	}
	release, err := store.PrepareSiteOperation(ctx, authority, operation)
	if err != nil {
		return Result{}, err
	}
	if query.Limit < 2 || query.Limit > 101 || (operation == "listMedia" && query.FileID != uuid.Nil) || (operation == "listMediaVersions" && (query.FileID == uuid.Nil || query.Files)) {
		return Result{}, storage.ErrInvalid
	}
	query.SiteID = authority.SiteID
	allGardens, allowedGardens := release.Access().MediaGardens()
	if !allGardens {
		if query.GardenID != uuid.Nil && !slices.Contains(allowedGardens, query.GardenID) {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return Result{}, fence
			}
			return Result{}, storage.ErrForbidden
		}
		query.AllowedGardens = allowedGardens
	}
	if query.FileID != uuid.Nil {
		fileGarden, shared, err := store.MediaFileGarden(ctx, authority.SiteID, query.FileID)
		if err != nil {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return Result{}, fence
			}
			return Result{}, err
		}
		if !allGardens && !shared && !slices.Contains(allowedGardens, fileGarden) {
			if fence := store.FenceOperationRelease(ctx, release); fence != nil {
				return Result{}, fence
			}
			return Result{}, storage.ErrForbidden
		}
	}
	items, err := store.MediaLibrary(ctx, query)
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, release); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	limit := query.Limit - 1
	page := Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = items[limit-1].ID
	}
	return Result{Data: page, Release: release}, nil
}
func EncodeAndFence(ctx context.Context, store *storage.Store, result Result) ([]byte, error) {
	return encodeAndFence(ctx, store, result.Data, result.Release)
}

func encodeAndFence(ctx context.Context, store *storage.Store, data any, release storage.OperationRelease) ([]byte, error) {
	body, err := json.Marshal(data)
	if store == nil {
		return nil, storage.ErrEditorialCredentials
	}
	// Size and encoding errors also describe private data; authorize their release.
	if fence := store.FenceOperationRelease(ctx, release); fence != nil {
		return nil, fence
	}
	if err != nil {
		return nil, err
	}
	if len(body) > BodyLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
