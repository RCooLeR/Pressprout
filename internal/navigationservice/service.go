// Package navigationservice shares native menu operations across transports.
package navigationservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const InputLimit = 2 << 20
const OutputLimit = 4 << 20

type Input struct {
	Entries []storage.NavigationEntry `json:"entries"`
	Name    *string                   `json:"name"`
}
type Page struct {
	Items []storage.NavigationMenuSummary `json:"items"`
	Next  string                          `json:"next,omitempty"`
}
type Result[T any] struct {
	Data    T
	Release storage.OperationRelease
}

func ParsePage(raw string) (string, int, string) {
	q, err := url.ParseQuery(raw)
	if err != nil || len(q["after"]) > 1 || len(q["limit"]) > 1 {
		return "", 0, "pagination"
	}
	after := q.Get("after")
	if q.Has("after") && !content.ValidNavigationKey(after) {
		return "", 0, "cursor"
	}
	limit := 20
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return "", 0, "limit"
		}
	}
	return after, limit, ""
}
func List(ctx context.Context, store *storage.Store, a storage.OperationAuthority, locale, after string, limit int) (Result[Page], error) {
	if limit < 1 || limit > 100 {
		return Result[Page]{}, storage.ErrInvalid
	}
	release, err := store.PrepareSiteOperation(ctx, a, "listNavigationMenus")
	if err != nil {
		return Result[Page]{}, err
	}
	items, err := store.ListNavigationMenus(ctx, a.SiteID, locale, after, limit+1)
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[Page]{}, fence
		}
		return Result[Page]{}, err
	}
	page := Page{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = items[limit-1].Key
	}
	return Result[Page]{page, release}, nil
}
func Read(ctx context.Context, store *storage.Store, a storage.OperationAuthority, locale, key, op string) (Result[storage.NavigationMenu], error) {
	release, err := store.PrepareSiteOperation(ctx, a, op)
	if err != nil {
		return Result[storage.NavigationMenu]{}, err
	}
	menu, err := store.NavigationMenu(ctx, a.SiteID, locale, key)
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, release); fence != nil {
			return Result[storage.NavigationMenu]{}, fence
		}
		return Result[storage.NavigationMenu]{}, err
	}
	return Result[storage.NavigationMenu]{menu, release}, nil
}
func EncodeAndFence[T any](ctx context.Context, store *storage.Store, result Result[T]) ([]byte, error) {
	body, encodeErr := json.Marshal(result.Data)
	if err := store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(body) > OutputLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
