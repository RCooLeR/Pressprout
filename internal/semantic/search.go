package semantic

import (
	"cmp"
	"context"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// VectorIndex stores rebuildable passage vectors. A rebuild must expose the
// complete new scope atomically, so readers can keep using the old selection
// while the worker waits for the encoder. The core database owns visibility.
type VectorIndex interface {
	Prepare(context.Context) error
	Close() error
	Ready(context.Context, Scope) (bool, error)
	Nearest(context.Context, Scope, []float32, int, float64) ([]storage.PublishedItem, error)
	Rebuild(ctx context.Context, scope Scope, visit func(
		reuse func(storage.PublishedItem) (bool, error),
		put func(storage.PublishedItem, [][]float32) error,
	) error) error
}

// Search shares the local encoder between readers. When all slots are in use,
// additional requests can still use the CMS word index immediately.
type Search struct {
	store       *storage.Store
	index       VectorIndex
	encoder     *Encoder
	epoch       uuid.UUID
	timeout     time.Duration
	maxDistance float64
	slots       chan struct{}
}

func NewSearch(store *storage.Store, index VectorIndex, encoder *Encoder, epoch uuid.UUID, timeout time.Duration, maxDistance float64) (*Search, error) {
	if store == nil || index == nil || encoder == nil || timeout <= 0 || timeout > 30*time.Second ||
		math.IsNaN(maxDistance) || maxDistance < 0 || maxDistance > 2 {
		return nil, storage.ErrInvalid
	}
	return &Search{store: store, index: index, encoder: encoder, epoch: epoch, timeout: timeout,
		maxDistance: maxDistance, slots: make(chan struct{}, 2)}, nil
}

func (s *Search) scope(site, host uuid.UUID, locale string) Scope {
	return Scope{SiteID: site, HostID: host, Locale: locale, Epoch: s.epoch, Profile: s.encoder.Profile()}
}

// SearchHybrid returns the top ranked articles. The boolean tells the reader
// whether vector retrieval participated or only ordinary word search was available.
func (s *Search) SearchHybrid(ctx context.Context, q storage.ArchiveQuery, text string) ([]storage.PublishedItem, bool, error) {
	if q.SiteID == uuid.Nil || q.HostID == uuid.Nil || q.After != nil || q.Filter != nil || q.TypeID != uuid.Nil ||
		q.Limit < 1 || q.Limit > 50 || strings.TrimSpace(text) == "" || storage.ValidateSearchQuery(text) != nil {
		return nil, false, storage.ErrInvalid
	}
	if locale, err := storage.CanonicalLocale(q.Locale); err != nil || q.Locale != locale {
		return nil, false, storage.ErrInvalid
	}
	enabled, policyErr := s.HybridEnabled(ctx, q.SiteID, q.HostID)
	if policyErr != nil || !enabled {
		items, err := s.store.SearchPublished(ctx, q, text)
		return items, false, err
	}
	// Look up the authoritative selections after the potentially slow sidecar
	// call. A publication may have been withdrawn while the model was running.
	limit := min(100, max(25, q.Limit*2))
	vectors, available := s.candidates(ctx, s.scope(q.SiteID, q.HostID, q.Locale), text, limit)
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	// A host can disable the profile while the encoder is running.
	if enabled, err := s.HybridEnabled(ctx, q.SiteID, q.HostID); err != nil || !enabled {
		available = false
	}
	if !available {
		items, err := s.store.SearchPublished(ctx, q, text)
		return items, false, err
	}
	wordQuery := q
	wordQuery.Limit = limit
	words, err := s.store.SearchPublishedLiteral(ctx, wordQuery, text)
	if err != nil {
		return nil, false, err
	}
	// Keep both ranks when word and vector retrieval found the same revision.
	// If one index is stale, the current edition may still merit its other rank.
	ids := make([]uuid.UUID, 0, len(words)+len(vectors)+1)
	seen := make(map[uuid.UUID]bool, cap(ids))
	for _, list := range [][]storage.PublishedItem{words, vectors} {
		for _, item := range list {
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
	current, err := s.store.CurrentSearchItems(ctx, q.SiteID, q.HostID, q.Locale, ids)
	if err != nil {
		return nil, false, err
	}
	ranked := rankArticles(text, identifier, words, vectors, current, q.Limit)
	if len(ranked) == 0 && storage.HasDefinitionSubject(text) {
		items, err := s.store.SearchPublished(ctx, q, text)
		return items, false, err
	}
	return ranked, true, nil
}

func (s *Search) candidates(ctx context.Context, scope Scope, text string, limit int) ([]storage.PublishedItem, bool) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	ready, err := s.index.Ready(ctx, scope)
	if err != nil || !ready {
		return nil, false
	}
	query, err := s.encoder.Query(ctx, text)
	if err != nil {
		return nil, false
	}
	items, err := s.index.Nearest(ctx, scope, query, limit, s.maxDistance)
	return items, err == nil
}

type rankedArticle struct {
	item     storage.PublishedItem
	exact    bool
	score    float64
	wordRank int
}

// rankArticles uses reciprocal rank fusion because word order and cosine
// distances are on different scales. Every displayed field comes from core SQL.
func rankArticles(query string, identifier uuid.UUID, words, vectors, current []storage.PublishedItem, limit int) []storage.PublishedItem {
	byID := make(map[uuid.UUID]*rankedArticle, len(current))
	fold := cases.Fold()
	normalize := func(text string) string {
		return norm.NFC.String(fold.String(strings.Join(strings.Fields(text), " ")))
	}
	query = normalize(query)
	for _, item := range current {
		byID[item.ContentID] = &rankedArticle{item: item, wordRank: math.MaxInt,
			exact: item.ContentID == identifier || normalize(item.Title) == query || normalize(path.Base(item.Path)) == query}
	}
	for source, hits := range [][]storage.PublishedItem{words, vectors} {
		for i, hit := range hits {
			entry := byID[hit.ContentID]
			if entry == nil || hit.Revision != entry.item.Revision || hit.Generation != entry.item.Generation ||
				hit.FieldPolicyVersion != entry.item.FieldPolicyVersion {
				continue
			}
			entry.score += 1 / float64(60+i+1)
			if source == 0 {
				entry.wordRank = i
			}
		}
	}
	ranked := make([]*rankedArticle, 0, len(byID))
	for _, entry := range byID {
		if entry.score > 0 || entry.item.ContentID == identifier {
			ranked = append(ranked, entry)
		}
	}
	slices.SortFunc(ranked, func(a, b *rankedArticle) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.wordRank, b.wordRank), slices.Compare(a.item.ContentID[:], b.item.ContentID[:]))
	})
	ranked = ranked[:min(limit, len(ranked))]
	out := make([]storage.PublishedItem, 0, len(ranked))
	for _, entry := range ranked {
		out = append(out, entry.item)
	}
	return out
}
