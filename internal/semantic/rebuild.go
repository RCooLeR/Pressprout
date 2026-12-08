package semantic

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type IndexReceipt struct {
	Locale           string `json:"locale"`
	Profile          string `json:"profile"`
	EmbeddedArticles int    `json:"embedded_articles"`
	EmbeddedPassages int    `json:"embedded_passages"`
	ReusedArticles   int    `json:"reused_articles"`
}

// Rebuild processes public selections in ID order and activates the index
// only after every page succeeds. A subsequent pass picks up concurrent edits.
func (s *Search) Rebuild(ctx context.Context, site, host uuid.UUID, locale string) (IndexReceipt, error) {
	scope := s.scope(site, host, locale)
	receipt := IndexReceipt{Locale: locale, Profile: scope.Profile}
	err := s.index.Rebuild(ctx, scope, func(reuse func(storage.PublishedItem) (bool, error), put func(storage.PublishedItem, [][]float32) error) error {
		var after uuid.UUID
		const pageSize = 16
		for {
			items, err := s.store.PublicSearchIndexPage(ctx, site, host, locale, after, pageSize)
			if err != nil {
				return err
			}
			var changed []storage.PublishedItem
			for _, item := range items {
				if item.FieldPolicyVersion < 0 {
					continue
				}
				unchanged, err := reuse(item)
				if err != nil {
					return err
				}
				if unchanged {
					receipt.ReusedArticles++
				} else {
					changed = append(changed, item)
				}
			}
			// Hydrate only changed bodies. The core store rechecks the immutable
			// revision and public visibility when reading each bounded batch.
			for batch := range slices.Chunk(changed, 4) {
				articles, err := s.store.LoadPublishedSearchArticles(ctx, site, host, locale, batch)
				if err != nil {
					return err
				}
				for _, article := range articles {
					passages := articleSearchPassages(article.Title, article.Body, article.FieldSearchText)
					if len(passages) == 0 {
						continue
					}
					var vectors [][]float32
					for texts := range slices.Chunk(passages, MaxPassageBatch) {
						encoded, err := s.encoder.Passages(ctx, texts)
						if err != nil {
							return err
						}
						vectors = append(vectors, encoded...)
					}
					if err := put(article.PublishedItem, vectors); err != nil {
						return err
					}
					receipt.EmbeddedArticles++
					receipt.EmbeddedPassages += len(vectors)
				}
			}
			if len(items) < pageSize {
				return nil
			}
			after = items[len(items)-1].ContentID
		}
	})
	if err != nil {
		return IndexReceipt{}, err
	}
	return receipt, nil
}
