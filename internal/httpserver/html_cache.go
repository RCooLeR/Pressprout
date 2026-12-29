package httpserver

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// CacheStats reports live anonymous HTML cache counters for diagnostics and /metrics.
type CacheStats struct {
	Enabled    bool  `json:"enabled"`
	Hits       int64 `json:"hits"`
	Misses     int64 `json:"misses"`
	Coalesced  int64 `json:"coalesced"`
	Bypasses   int64 `json:"bypasses"`
	Evictions  int64 `json:"evictions"`
	Entries    int   `json:"entries"`
	Bytes      int   `json:"bytes"`
	MaxEntries int   `json:"max_entries"`
	MaxBytes   int   `json:"max_bytes"`
}

// CacheController exposes read/purge controls over the instance's HTML cache.
type CacheController interface {
	CacheStats() CacheStats
	ClearCache() int
}

// PurgeSiteCache advances the generation that all servers read before
// discarding local entries. A failed commit must not report a successful purge.
func PurgeSiteCache(ctx context.Context, store interface {
	BumpSiteCacheGeneration(context.Context, uuid.UUID) (int64, error)
}, site uuid.UUID, cache CacheController) (generation int64, cleared int, err error) {
	generation, err = store.BumpSiteCacheGeneration(ctx, site)
	if err != nil {
		return 0, 0, err
	}
	if cache != nil {
		cleared = cache.ClearCache()
	}
	return generation, cleared, nil
}

var errRenderBusy = errors.New("public render capacity exceeded")

type representation struct {
	body           []byte
	aggregates     *storage.PublicAggregatePage
	metadata       *metadataValidity
	language       string
	robots         string
	etag           string
	template       string
	templateSource string
	contentID      uuid.UUID // the article, for the site's statistics
}

type htmlCacheKey struct {
	storage.PublicRenderGate
	fallback string
}

type cacheEntry struct {
	key   htmlCacheKey
	value representation
	bytes int
	// A revision with dynamic dependencies can retain this decision, never
	// its HTML. Every visitor still gets a fresh eligibility and package read.
	bypass bool
}

type renderFlight struct {
	done   chan struct{}
	value  representation
	err    error
	stored bool
}

type htmlCache struct {
	mu          sync.Mutex
	entries     map[htmlCacheKey]*list.Element
	lru         list.List
	flights     map[htmlCacheKey]*renderFlight
	bytes       int
	maxEntries  int
	maxBytes    int
	maxEntry    int
	renderSlots chan struct{}
	maxFills    int
	hits        atomic.Int64
	misses      atomic.Int64
	coalesced   atomic.Int64
	bypasses    atomic.Int64
	evictions   atomic.Int64
}

func newHTMLCache(o PublicCacheOptions) *htmlCache {
	if o.MaxEntries == 0 {
		o.MaxEntries = 128
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = 32 << 20
	}
	if o.MaxEntryBytes == 0 {
		o.MaxEntryBytes = 512 << 10
	}
	if o.RenderSlots == 0 {
		o.RenderSlots = 8
	}
	if o.MaxFills == 0 {
		o.MaxFills = 64
	}
	return &htmlCache{
		entries: make(map[htmlCacheKey]*list.Element), flights: make(map[htmlCacheKey]*renderFlight),
		maxEntries: o.MaxEntries, maxBytes: o.MaxBytes, maxEntry: min(o.MaxEntryBytes, o.MaxBytes),
		renderSlots: make(chan struct{}, o.RenderSlots), maxFills: o.MaxFills,
	}
}

func (c *htmlCache) acquire(ctx context.Context) error {
	select {
	case c.renderSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *htmlCache) release() { <-c.renderSlots }

// resolve runs a single render for a missed key. It holds no locks or SQL
// transactions while waiting. A disconnected leader cannot cancel followers.
func (c *htmlCache) resolve(ctx context.Context, key htmlCacheKey, load func(context.Context) (representation, error)) (representation, string, error) {
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		c.lru.MoveToFront(entry)
		cached := entry.Value.(*cacheEntry)
		c.mu.Unlock()
		if cached.bypass {
			c.bypasses.Add(1)
			return representation{}, "bypass_dependencies", errUnknownDependencies
		}
		if err := c.revalidate(ctx, key, cached.value.metadata); err != nil {
			return representation{}, "revalidate", err
		}
		c.hits.Add(1)
		return cached.value, "hit", nil
	}
	decision := "coalesced"
	flight := c.flights[key]
	if flight == nil {
		// Bound queued unique misses as well as renders in progress.
		if len(c.flights) >= c.maxFills {
			c.mu.Unlock()
			return representation{}, "busy", errRenderBusy
		}
		flight = &renderFlight{done: make(chan struct{})}
		c.flights[key] = flight
		decision = "miss"
		c.misses.Add(1)
		go c.load(context.WithoutCancel(ctx), key, flight, load)
	} else {
		c.coalesced.Add(1)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return representation{}, decision, ctx.Err()
	case <-flight.done:
		if flight.err == nil {
			if err := c.revalidate(ctx, key, flight.value.metadata); err != nil {
				return representation{}, decision, err
			}
		}
		if decision == "miss" && flight.err == nil && !flight.stored {
			decision = "miss_size_limit"
		}
		return flight.value, decision, flight.err
	}
}

// Check external versions outside the cache lock, before a hit or a shared
// render can answer even a conditional request. Another reader may already
// have replaced this entry while the host was checking its dependencies.
func (c *htmlCache) revalidate(ctx context.Context, key htmlCacheKey, check *metadataValidity) error {
	if check == nil {
		return nil
	}
	current, err := check.current(ctx)
	if err != nil || current {
		return err
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil && entry.Value.(*cacheEntry).value.metadata == check {
		c.remove(entry)
	}
	c.mu.Unlock()
	return errGateChanged
}

func (c *htmlCache) load(ctx context.Context, key htmlCacheKey, flight *renderFlight, load func(context.Context) (representation, error)) {
	ctx, cancel := context.WithTimeout(ctx, publicLookupTimeout)
	defer cancel()
	// Rendering runs outside net/http's recovery boundary. Always wake any
	// followers, and keep a panicking renderer from committing an entry.
	defer func() {
		if recover() != nil {
			flight.err = errHTMLRender
		}
		c.finish(key, flight)
	}()
	flight.err = c.acquire(ctx)
	if flight.err != nil {
		return
	}
	defer c.release()
	flight.value, flight.err = load(ctx)
}

func (c *htmlCache) finish(key htmlCacheKey, flight *renderFlight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if flight.err == nil {
		flight.stored = c.insert(key, flight.value, false)
	} else if errors.Is(flight.err, errUnknownDependencies) {
		c.insert(key, representation{}, true)
	}
	delete(c.flights, key)
	close(flight.done)
}

// insert runs under the cache lock. Eviction recovers memory only, since a
// request must read the current SQL gate before it can reach any entry.
func (c *htmlCache) insert(key htmlCacheKey, value representation, bypass bool) bool {
	// Count the retained buffer allocation, strings, and map/list overhead.
	const entryOverhead = 1024
	size := cap(value.body) + len(key.fallback) + len(key.Item.Title) + len(key.Item.Path) + len(key.Item.Locale) +
		len(key.TypeKey) + len(key.Theme.ID) + len(key.Theme.Version) + len(key.Theme.Digest) +
		len(value.language) + len(value.etag) + len(value.template) + len(value.templateSource) + entryOverhead
	if check := value.metadata; check != nil {
		size += check.bytes
	}
	if size > c.maxEntry || size > c.maxBytes {
		return false
	}
	for c.lru.Len() >= c.maxEntries || size > c.maxBytes-c.bytes {
		c.remove(c.lru.Back())
	}
	entry := &cacheEntry{key: key, value: value, bytes: size, bypass: bypass}
	c.entries[key] = c.lru.PushFront(entry)
	c.bytes += size
	return true
}

// remove runs under the cache lock.
func (c *htmlCache) remove(element *list.Element) {
	entry := element.Value.(*cacheEntry)
	c.bytes -= entry.bytes
	delete(c.entries, entry.key)
	c.lru.Remove(element)
	c.evictions.Add(1)
}

func (c *htmlCache) recordBypass() {
	if c != nil {
		c.bypasses.Add(1)
	}
}

func (c *htmlCache) stats(enabled bool) CacheStats {
	if c == nil {
		return CacheStats{}
	}
	c.mu.Lock()
	entries, bytes, maxEntries, maxBytes := c.lru.Len(), c.bytes, c.maxEntries, c.maxBytes
	c.mu.Unlock()
	return CacheStats{
		Enabled:    enabled,
		Hits:       c.hits.Load(),
		Misses:     c.misses.Load(),
		Coalesced:  c.coalesced.Load(),
		Bypasses:   c.bypasses.Load(),
		Evictions:  c.evictions.Load(),
		Entries:    entries,
		Bytes:      bytes,
		MaxEntries: maxEntries,
		MaxBytes:   maxBytes,
	}
}

func (c *htmlCache) setLimits(maxEntries, maxBytes, maxEntryBytes int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if maxEntries > 0 {
		c.maxEntries = maxEntries
	}
	if maxBytes > 0 {
		c.maxBytes = maxBytes
	}
	if maxEntryBytes > 0 {
		c.maxEntry = min(maxEntryBytes, c.maxBytes)
	} else {
		c.maxEntry = min(c.maxEntry, c.maxBytes)
	}
	for c.lru.Len() > c.maxEntries || c.bytes > c.maxBytes {
		last := c.lru.Back()
		if last == nil {
			break
		}
		c.remove(last)
	}
}

func (c *htmlCache) clear() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	n := c.lru.Len()
	c.entries = make(map[htmlCacheKey]*list.Element)
	c.lru.Init()
	c.bytes = 0
	c.mu.Unlock()
	return n
}
