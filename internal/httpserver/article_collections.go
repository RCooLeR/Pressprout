package httpserver

import (
	"context"
	"errors"
	"slices"

	"pressprout/internal/rendering"
	"pressprout/internal/storage"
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
	result := make(map[string][]rendering.ArchiveItem, len(queries))
	for _, query := range queries {
		filters := query.Filters
		if query.MatchField != "" {
			field := page.Fields[query.MatchField]
			if field == nil {
				continue
			}
			value, ok := field.Value.(string)
			if !ok || value == "" {
				continue
			}
			if filters == nil {
				filters = make(map[string]string, 1)
			}
			filters[query.MatchField] = value
		}
		q := storage.ArchiveQuery{SiteID: h.siteID, HostID: h.hostID, Locale: page.Locale, Limit: query.Limit + 1, ChoiceFilters: filters}
		_, rows, err := reader.ListPublishedType(ctx, q, query.Namespace, query.Type)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid) {
			// An unpublished type or retired choice no longer supplies cards.
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = slices.DeleteFunc(rows, func(row storage.PublishedItem) bool { return row.ContentID == page.ContentID })
		rows = rows[:min(len(rows), query.Limit)]
		result[query.Name] = h.publicArchiveItems(rows)
	}
	return result, nil
}
