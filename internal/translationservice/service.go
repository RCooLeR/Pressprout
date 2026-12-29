// Package translationservice exposes native scoped sibling discovery to machines.
package translationservice

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/google/uuid"
)

const ResponseLimit = 1 << 20

type Page struct {
	// TranslatableLocales and TrashedLocales are part of the first page only.
	TranslatableLocales []string                `json:"translatable_locales,omitempty"`
	TrashedLocales      []string                `json:"trashed_locales,omitempty"`
	Items               []storage.EditorialItem `json:"items"`
	Next                uuid.UUID               `json:"next,omitzero"`
}
type Result struct {
	Data    Page
	Release storage.OperationRelease
}
type PageError struct{ Category, Detail string }

func (e *PageError) Error() string { return e.Detail }
func ParsePage(raw string) (uuid.UUID, int, error) {
	values, _ := url.ParseQuery(raw) // Native URL.Query ignores malformed pairs.
	var after uuid.UUID
	if v := values.Get("after"); v != "" {
		var err error
		after, err = uuid.Parse(v)
		if err != nil || after == uuid.Nil {
			return uuid.Nil, 0, &PageError{"cursor", "Invalid page cursor."}
		}
	}
	limit := 50
	if v := values.Get("limit"); v != "" {
		var err error
		limit, err = strconv.Atoi(v)
		if err != nil || limit < 1 {
			return uuid.Nil, 0, &PageError{"limit", "Invalid page size."}
		}
		limit = min(limit, 100)
	}
	return after, limit, nil
}
func List(ctx context.Context, store *storage.Store, authority storage.OperationAuthority, source uuid.UUID, raw string) (Result, error) {
	access, err := store.PrepareTranslationRead(ctx, authority, source)
	if err != nil {
		return Result{}, err
	}
	after, limit, err := ParsePage(raw)
	if err != nil {
		return Result{}, err
	}
	items, err := store.EditorialTranslations(ctx, access.Scope, source, after, limit+1)
	page := Page{Items: items}
	if err == nil && after == uuid.Nil {
		page.TrashedLocales, err = store.TrashedTranslationLocales(ctx, access.Scope, source)
		if err == nil {
			page.TranslatableLocales, err = access.TranslatableLocales(ctx)
		}
	}
	if err != nil {
		if fence := store.FenceOperationRelease(ctx, access.Release); fence != nil {
			return Result{}, fence
		}
		return Result{}, err
	}
	if len(items) > limit {
		page.Items = items[:limit]
		page.Next = items[limit-1].ContentID
	}
	return Result{page, access.Release}, nil
}
func EncodeAndFence(ctx context.Context, store *storage.Store, result Result) ([]byte, error) {
	body, encodeErr := json.Marshal(result.Data)
	if err := store.FenceOperationRelease(ctx, result.Release); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, encodeErr
	}
	if len(body) > ResponseLimit {
		return nil, storage.ErrInvalid
	}
	return body, nil
}
