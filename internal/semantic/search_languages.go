package semantic

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// SearchLanguages ranks configured reader languages with one inference. Partial
// reports incomplete vector coverage; keyword candidates still cover every locale.
func (s *Search) SearchLanguages(ctx context.Context, q storage.ArchiveQuery, text string) ([]storage.SearchEdition, bool, bool, error) {
	locales, err := s.store.SearchLanguageLocales(ctx, q)
	if err != nil {
		return nil, false, false, err
	}
	fallback := func() ([]storage.SearchEdition, bool, bool, error) {
		items, err := s.store.SearchPublishedLanguages(ctx, q, text)
		return items, false, false, err
	}
	if storage.ValidateSearchQuery(text) != nil {
		return nil, false, false, storage.ErrInvalid
	}
	policy, err := s.HybridEnabled(ctx, q.SiteID, q.HostID)
	if err != nil || !policy {
		return fallback()
	}
	index, ok := s.index.(LanguageVectorIndex)
	if !ok {
		return fallback()
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return fallback()
	}
	limit := storage.SearchLanguageCandidateLimit(q.Limit, len(locales))
	vectors, ready, available := s.languageCandidates(ctx, index, s.scope(q.SiteID, q.HostID, q.Locale), locales, text, limit)
	if err := ctx.Err(); err != nil {
		return nil, false, false, err
	}
	if enabled, err := s.HybridEnabled(ctx, q.SiteID, q.HostID); err != nil || !enabled {
		available = false
	}
	if !available {
		return fallback()
	}
	words, err := s.store.SearchLanguageKeywords(ctx, q, text, true)
	if err != nil {
		return nil, false, false, err
	}
	ids := make([]uuid.UUID, 0, len(words)+len(vectors)+1)
	seen := make(map[uuid.UUID]bool, cap(ids))
	wordItems := make([]storage.PublishedItem, len(words))
	for n, item := range words {
		wordItems[n] = item.PublishedItem
	}
	for _, items := range [][]storage.PublishedItem{wordItems, vectors} {
		for _, item := range items {
			if !seen[item.ContentID] {
				seen[item.ContentID] = true
				ids = append(ids, item.ContentID)
			}
		}
	}
	identifier, _ := uuid.Parse(strings.TrimSpace(text))
	if identifier != uuid.Nil && !seen[identifier] {
		ids = append(ids, identifier)
	}
	current, err := s.store.CurrentSearchEditions(ctx, q, ids)
	if err != nil {
		return nil, false, false, err
	}
	ranked := rankLanguageEditions(text, identifier, wordItems, vectors, current, q.Locale, q.Limit)
	if len(ranked) == 0 && storage.HasDefinitionSubject(text) {
		return fallback()
	}
	return ranked, true, len(ready) != len(locales), nil
}

func (s *Search) languageCandidates(ctx context.Context, index LanguageVectorIndex, scope Scope, locales []string, text string, limit int) ([]storage.PublishedItem, []string, bool) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	ready, err := index.ReadyLanguages(ctx, scope, locales)
	if err != nil || len(ready) == 0 {
		return nil, nil, false
	}
	// An index implementation cannot widen the caller's configured language set.
	allowed := make(map[string]bool, len(locales))
	for _, locale := range locales {
		allowed[locale] = true
	}
	seen := make(map[string]bool, len(ready))
	for _, locale := range ready {
		if !allowed[locale] || seen[locale] {
			return nil, nil, false
		}
		seen[locale] = true
	}
	query, err := s.encoder.Query(ctx, text)
	if err != nil {
		return nil, nil, false
	}
	items, err := index.NearestLanguages(ctx, scope, ready, query, limit, s.maxDistance)
	if err != nil || len(items) > limit {
		return nil, nil, false
	}
	for _, item := range items {
		if !seen[item.Locale] {
			return nil, nil, false
		}
	}
	return items, ready, true
}

func rankLanguageEditions(text string, identifier uuid.UUID, words, vectors []storage.PublishedItem, current []storage.SearchEdition, locale string, limit int) []storage.SearchEdition {
	items := make([]storage.PublishedItem, len(current))
	byID := make(map[uuid.UUID]storage.SearchEdition, len(current))
	for n, item := range current {
		items[n] = item.PublishedItem
		byID[item.ContentID] = item
	}
	ranked := rankArticles(text, identifier, words, vectors, items, len(items))
	editions := make([]storage.SearchEdition, 0, len(ranked))
	for _, item := range ranked {
		editions = append(editions, byID[item.ContentID])
	}
	return storage.SelectSearchEditions(editions, locale, limit)
}
