package httpserver

import (
	"container/list"
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

var errRenderBusy = errors.New("public render capacity exceeded")

type representation struct {
	body           []byte
	aggregates     *storage.PublicAggregatePage
	language       string
	robots         string
	etag           string
	template       string
	templateSource string
	contentID      uuid.UUID // the article, for the site's statistics
}

type cacheEntry struct {
	key   storage.PublicRenderGate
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
	entries     map[storage.PublicRenderGate]*list.Element
	lru         list.List
	flights     map[storage.PublicRenderGate]*renderFlight
	bytes       int
	maxEntries  int
	maxBytes    int
	maxEntry    int
	renderSlots chan struct{}
}

func newHTMLCache(maxEntries, maxBytes, maxEntry int) *htmlCache {
	return &htmlCache{
		entries: make(map[storage.PublicRenderGate]*list.Element), flights: make(map[storage.PublicRenderGate]*renderFlight),
		maxEntries: maxEntries, maxBytes: maxBytes, maxEntry: maxEntry, renderSlots: make(chan struct{}, 8),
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
func (c *htmlCache) resolve(ctx context.Context, key storage.PublicRenderGate, load func(context.Context) (representation, error)) (representation, string, error) {
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		c.lru.MoveToFront(entry)
		cached := entry.Value.(*cacheEntry)
		c.mu.Unlock()
		if cached.bypass {
			return representation{}, "bypass_dependencies", errUnknownDependencies
		}
		return cached.value, "hit", nil
	}
	decision := "coalesced"
	flight := c.flights[key]
	if flight == nil {
		// Bound queued unique misses as well as renders in progress.
		if len(c.flights) >= 64 {
			c.mu.Unlock()
			return representation{}, "busy", errRenderBusy
		}
		flight = &renderFlight{done: make(chan struct{})}
		c.flights[key] = flight
		decision = "miss"
		go c.load(context.WithoutCancel(ctx), key, flight, load)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return representation{}, decision, ctx.Err()
	case <-flight.done:
		if decision == "miss" && flight.err == nil && !flight.stored {
			decision = "miss_size_limit"
		}
		return flight.value, decision, flight.err
	}
}

func (c *htmlCache) load(ctx context.Context, key storage.PublicRenderGate, flight *renderFlight, load func(context.Context) (representation, error)) {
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

func (c *htmlCache) finish(key storage.PublicRenderGate, flight *renderFlight) {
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
func (c *htmlCache) insert(key storage.PublicRenderGate, value representation, bypass bool) bool {
	// Count the retained buffer allocation, strings, and map/list overhead.
	const entryOverhead = 1024
	size := cap(value.body) + len(key.Item.Title) + len(key.Item.Path) + len(key.Item.Locale) +
		len(key.TypeKey) + len(key.Theme.ID) + len(key.Theme.Version) + len(key.Theme.Digest) +
		len(value.language) + len(value.etag) + len(value.template) + len(value.templateSource) + entryOverhead
	if size > c.maxEntry || size > c.maxBytes {
		return false
	}
	for c.lru.Len() >= c.maxEntries || size > c.maxBytes-c.bytes {
		tail := c.lru.Back()
		entry := tail.Value.(*cacheEntry)
		c.bytes -= entry.bytes
		delete(c.entries, entry.key)
		c.lru.Remove(tail)
	}
	entry := &cacheEntry{key: key, value: value, bytes: size, bypass: bypass}
	c.entries[key] = c.lru.PushFront(entry)
	c.bytes += size
	return true
}
