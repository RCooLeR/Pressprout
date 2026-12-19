package rendering

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	article "github.com/RCooLeR/Pressprout/internal/content"
)

// CollectionQuery bounds match storage.maxPostsPerPage (100) because
// readArticleCollection queries Limit+1 rows to exclude the current article.
const (
	maxCollectionLimit  = 100
	maxEntryCollections = 8
)

// CollectionQuery is a bounded public type query prepared for an article template.
type CollectionQuery struct {
	Entry      string            `json:"entry"`
	Namespace  string            `json:"namespace"`
	Type       string            `json:"type"`
	Limit      int               `json:"limit"`
	Filters    map[string]string `json:"filters,omitempty"`
	MatchField string            `json:"match_field,omitempty"`
}

type NamedCollection struct {
	Name string
	CollectionQuery
}

func prepareCollections(entries map[string]string, declarations map[string]CollectionQuery) (map[string][]NamedCollection, error) {
	result := make(map[string][]NamedCollection)
	if len(declarations) > maxThemeEntries {
		return nil, fmt.Errorf("too many theme collections")
	}
	for _, name := range slices.Sorted(maps.Keys(declarations)) {
		query := declarations[name]
		_, present := entries[query.Entry]
		isArticle := query.Entry == "index.html" || query.Entry == "single.html" ||
			strings.HasPrefix(query.Entry, "single-") || strings.HasPrefix(query.Entry, "layout-") || articleOverrideName(query.Entry)
		if !present || !isArticle || !article.ValidLayoutKey(name) ||
			!typeKeyPattern.MatchString(query.Namespace) || !typeKeyPattern.MatchString(query.Type) ||
			query.Limit < 1 || query.Limit > maxCollectionLimit || len(query.Filters) > 8 || len(result[query.Entry]) >= maxEntryCollections {
			return nil, fmt.Errorf("invalid collection declaration %q", name)
		}
		_, used := query.Filters[query.MatchField]
		if query.MatchField != "" && (used || !typeKeyPattern.MatchString(query.MatchField)) {
			return nil, fmt.Errorf("invalid match field for collection %q", name)
		}
		for key, value := range query.Filters {
			if !typeKeyPattern.MatchString(key) || value == "" || len(value) > 256 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return nil, fmt.Errorf("invalid choice filter for collection %q", name)
			}
		}
		query.Filters = maps.Clone(query.Filters)
		result[query.Entry] = append(result[query.Entry], NamedCollection{Name: name, CollectionQuery: query})
	}
	return result, nil
}

// CollectionsFor returns the queries attached to an article's selected entry.
func (r *Renderer) CollectionsFor(entry string) []NamedCollection {
	queries := slices.Clone(r.collections[entry])
	for i := range queries {
		queries[i].Filters = maps.Clone(queries[i].Filters)
	}
	return queries
}
