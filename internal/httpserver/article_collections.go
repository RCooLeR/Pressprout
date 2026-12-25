package httpserver

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/rendering"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Article collections depend on other publications and their current media approvals.
// The single-article cache gate does not track those dependencies.
func (h *publicHandler) articleCollections(ctx context.Context, page storage.PublicPage, queries []rendering.NamedCollection, requireDeclared bool) (map[string][]rendering.ArchiveItem, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	if requireDeclared {
		return nil, errUnknownDependencies
	}
	reader, ok := h.collections.(typedCollectionReader)
	if !ok {
		return nil, nil
	}
	return ArticleCollections(ctx, reader, h.siteID, h.hostID, h.origin, h.omitArticleImages, page, queries)
}

// ArticleCollections resolves only published cards for public and preview templates.
func ArticleCollections(ctx context.Context, reader typedCollectionReader, site, host uuid.UUID, origin url.URL, omitImages bool, page storage.PublicPage, queries []rendering.NamedCollection) (map[string][]rendering.ArchiveItem, error) {
	policy := englishOnly.AddressPolicy(false)
	if lr, ok := reader.(languageLayoutReader); ok {
		if layout, err := lr.LanguageLayout(ctx, site, host); err == nil {
			policy = layout.AddressPolicy(readPermalinkBases(ctx, reader, site).UseTrailingSlash())
		}
	}
	result := make(map[string][]rendering.ArchiveItem, len(queries))
	for _, query := range queries {
		_, rows, available, err := readArticleCollection(ctx, reader, site, host, page, query, false)
		if err != nil {
			return nil, err
		}
		if available {
			result[query.Name] = publicArchiveItemsWithPolicy(origin, policy, rows, omitImages)
		}
	}
	return result, nil
}

// readArticleCollection shares the renderer's exact related-card selection with
// the public API. A declaration is a fixed window, not an arbitrary query.
func readArticleCollection(ctx context.Context, reader typedCollectionReader, site, host uuid.UUID, page storage.PublicPage, query rendering.NamedCollection, publicAPIOnly bool) (string, []storage.PublishedItem, bool, error) {
	filters := maps.Clone(query.Filters)
	if query.MatchField != "" {
		field := page.Fields[query.MatchField]
		if field == nil || (publicAPIOnly && field.ThemeOnly) {
			return "", nil, false, nil
		}
		value, ok := field.Value.(string)
		if !ok || value == "" {
			return "", nil, false, nil
		}
		if filters == nil {
			filters = make(map[string]string, 1)
		}
		filters[query.MatchField] = value
	}
	q := storage.ArchiveQuery{SiteID: site, HostID: host, Locale: page.Locale, Limit: query.Limit + 1, RelatedTo: page.ContentID, ChoiceFilters: filters, PublicAPIOnly: publicAPIOnly}
	label, rows, err := reader.ListPublishedType(ctx, q, query.Namespace, query.Type)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	// Alternate readers may return the full candidate window.
	rows = slices.DeleteFunc(rows, func(row storage.PublishedItem) bool { return row.ContentID == page.ContentID })
	rows = rows[:min(len(rows), query.Limit)]
	return label, rows, true, nil
}
