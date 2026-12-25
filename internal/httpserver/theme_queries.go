package httpserver

import (
	"context"
	"errors"
	"net/url"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type themeQueryReader interface {
	ListThemePublishedType(context.Context, storage.ThemeTypeQuery) ([]storage.PublishedItem, error)
	CountThemePublishedType(context.Context, storage.ThemeTypeQuery) (int64, error)
	LookupPublishedCardByPath(context.Context, uuid.UUID, uuid.UUID, string) (storage.PublishedItem, error)
	LookupPublishedCardByID(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (storage.PublishedItem, error)
}

type httpThemeQueryBackend struct {
	reader            themeQueryReader
	siteID, hostID    uuid.UUID
	origin            url.URL
	policy            address.Policy
	omitArticleImages bool
}

func (b httpThemeQueryBackend) List(ctx context.Context, namespace, typeKey, locale string, limit int, filters map[string]string) ([]rendering.ArchiveItem, error) {
	rows, err := b.reader.ListThemePublishedType(ctx, storage.ThemeTypeQuery{
		SiteID:    b.siteID,
		HostID:    b.hostID,
		Namespace: namespace,
		TypeKey:   typeKey,
		Locale:    locale,
		Limit:     limit,
		Filters:   filters,
	})
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return nil, rendering.ErrThemeQueryNotFound
	}
	if err != nil {
		return nil, err
	}
	return publicArchiveItemsWithPolicy(b.origin, b.policy, rows, b.omitArticleImages), nil
}

func (b httpThemeQueryBackend) Count(ctx context.Context, namespace, typeKey, locale string, filters map[string]string) (int64, error) {
	count, err := b.reader.CountThemePublishedType(ctx, storage.ThemeTypeQuery{
		SiteID:    b.siteID,
		HostID:    b.hostID,
		Namespace: namespace,
		TypeKey:   typeKey,
		Locale:    locale,
		Filters:   filters,
	})
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return 0, rendering.ErrThemeQueryNotFound
	}
	return count, err
}

func (b httpThemeQueryBackend) ByPath(ctx context.Context, path string) (*rendering.ArchiveItem, error) {
	item, err := b.reader.LookupPublishedCardByPath(ctx, b.siteID, b.hostID, path)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return nil, rendering.ErrThemeQueryNotFound
	}
	if err != nil {
		return nil, err
	}
	converted := publicArchiveItemsWithPolicy(b.origin, b.policy, []storage.PublishedItem{item}, b.omitArticleImages)
	if len(converted) == 0 {
		return nil, rendering.ErrThemeQueryNotFound
	}
	return &converted[0], nil
}

func (b httpThemeQueryBackend) ByID(ctx context.Context, contentID uuid.UUID) (*rendering.ArchiveItem, error) {
	item, err := b.reader.LookupPublishedCardByID(ctx, b.siteID, b.hostID, contentID)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return nil, rendering.ErrThemeQueryNotFound
	}
	if err != nil {
		return nil, err
	}
	converted := publicArchiveItemsWithPolicy(b.origin, b.policy, []storage.PublishedItem{item}, b.omitArticleImages)
	if len(converted) == 0 {
		return nil, rendering.ErrThemeQueryNotFound
	}
	return &converted[0], nil
}

func (h *publicHandler) themeQueries(ctx context.Context, locale string) *rendering.ThemeQueries {
	reader, ok := h.lookup.(themeQueryReader)
	if !ok {
		return nil
	}
	return rendering.NewThemeQueries(ctx, locale, httpThemeQueryBackend{
		reader:            reader,
		siteID:            h.siteID,
		hostID:            h.hostID,
		origin:            h.origin,
		policy:            h.addressPolicyOrDefault(ctx),
		omitArticleImages: h.omitArticleImages,
	})
}
