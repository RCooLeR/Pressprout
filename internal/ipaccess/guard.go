// Package ipaccess enforces a site's own IP allow and block lists in every
// build. The lists live in the database; each process keeps a snapshot that it
// reloads in the background after a short interval, and the process that saves
// a change reloads at once.
package ipaccess

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Rule is one list entry. An allow entry exempts the addresses it covers from
// every block entry and from per-address sign-in limits.
type Rule struct {
	ID     uuid.UUID
	Prefix netip.Prefix
	Allow  bool
	// Expires ends a temporary entry; zero for a permanent one.
	Expires time.Time
}

func (r Rule) live(now time.Time) bool { return r.Expires.IsZero() || now.Before(r.Expires) }

// Hit is the tally of requests one block entry refused in this process since
// it started. Nothing about the refused requests themselves is kept.
type Hit struct {
	Count int64     `json:"count"`
	Last  time.Time `json:"last"`
}

type snapshot struct {
	allow, block []Rule
	loaded       time.Time
	generation   uint64
}

// Guard holds the current lists of one site.
type Guard struct {
	load       func(context.Context) ([]Rule, error)
	interval   time.Duration
	now        func() time.Time
	started    time.Time
	generation atomic.Uint64
	current    atomic.Pointer[snapshot]

	mu             sync.Mutex
	refreshing     bool
	hits           map[uuid.UUID]*Hit
	onBlock        func(addr netip.Addr, rule Rule)
	onBlockRequest func(addr netip.Addr, rule Rule, r *http.Request)
}

// OnBlock sets a function told about every request a block entry refuses,
// with the client's address and the entry. Call it before serving; it runs on
// the request's goroutine and must not block.
func (g *Guard) OnBlock(observe func(addr netip.Addr, rule Rule)) { g.onBlock = observe }

// OnBlockRequest sets a function told about every refused request with the HTTP
// request context (for method, path, and user-agent logging).
func (g *Guard) OnBlockRequest(observe func(addr netip.Addr, rule Rule, r *http.Request)) {
	g.onBlockRequest = observe
}

// RefreshInterval is how long a process keeps a snapshot before it reloads
// the lists in the background. Changes saved by another process take effect
// within this interval.
const RefreshInterval = 15 * time.Second

// New returns a guard that loads its lists with load. Call Refresh before
// serving so a fresh process enforces the lists from its first request.
func New(load func(context.Context) ([]Rule, error)) *Guard {
	return &Guard{load: load, interval: RefreshInterval, now: time.Now, started: time.Now().UTC(), hits: map[uuid.UUID]*Hit{}}
}

// Started is when this process began counting hits.
func (g *Guard) Started() time.Time { return g.started }

// Refresh reloads the lists now. On failure the previous snapshot stays in
// force and the next reload waits a full interval.
func (g *Guard) Refresh(ctx context.Context) error {
	generation := g.generation.Add(1)
	rules, err := g.load(ctx)
	next := &snapshot{loaded: g.now(), generation: generation}
	if err != nil {
		if old := g.current.Load(); old != nil {
			next.allow, next.block = old.allow, old.block
		}
	} else {
		for _, rule := range rules {
			rule.Prefix = rule.Prefix.Masked()
			if rule.Allow {
				next.allow = append(next.allow, rule)
			} else {
				next.block = append(next.block, rule)
			}
		}
	}
	for {
		old := g.current.Load()
		// A slower, older load never replaces a newer snapshot.
		if old != nil && old.generation > generation {
			return err
		}
		if g.current.CompareAndSwap(old, next) {
			return err
		}
	}
}

func (g *Guard) lists() *snapshot {
	current := g.current.Load()
	if current == nil || g.now().Sub(current.loaded) >= g.interval {
		g.refreshInBackground()
	}
	if current == nil {
		return &snapshot{}
	}
	return current
}

func (g *Guard) refreshInBackground() {
	g.mu.Lock()
	if g.refreshing {
		g.mu.Unlock()
		return
	}
	g.refreshing = true
	g.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = g.Refresh(ctx)
		cancel()
		g.mu.Lock()
		g.refreshing = false
		g.mu.Unlock()
	}()
}

func covers(rules []Rule, addr netip.Addr, now time.Time) (Rule, bool) {
	var best Rule
	found := false
	for _, rule := range rules {
		if rule.live(now) && rule.Prefix.Contains(addr) && (!found || rule.Prefix.Bits() > best.Prefix.Bits()) {
			best, found = rule, true
		}
	}
	return best, found
}

// Allowed reports whether an allow entry covers addr.
func (g *Guard) Allowed(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	_, ok := covers(g.lists().allow, addr.Unmap(), g.now())
	return ok
}

// Blocked reports the most specific block entry that refuses addr. An address
// that an allow entry covers is never blocked; an expired temporary block no
// longer applies, even before the next reload drops it.
func (g *Guard) Blocked(addr netip.Addr) (uuid.UUID, bool) {
	rule, ok := g.blockedBy(addr)
	return rule.ID, ok
}

func (g *Guard) blockedBy(addr netip.Addr) (Rule, bool) {
	if !addr.IsValid() {
		return Rule{}, false
	}
	addr = addr.Unmap()
	lists := g.lists()
	if len(lists.block) == 0 {
		return Rule{}, false
	}
	now := g.now()
	if _, ok := covers(lists.allow, addr, now); ok {
		return Rule{}, false
	}
	return covers(lists.block, addr, now)
}

func (g *Guard) record(id uuid.UUID) {
	now := g.now().UTC()
	g.mu.Lock()
	defer g.mu.Unlock()
	hit := g.hits[id]
	if hit == nil {
		// Entries of deleted rules are bounded by the lists' own size limit
		// times the number of rules ever deleted while this process ran.
		hit = &Hit{}
		g.hits[id] = hit
	}
	hit.Count++
	hit.Last = now
}

// Hits copies the process-local tallies by rule.
func (g *Guard) Hits() map[uuid.UUID]Hit {
	g.mu.Lock()
	defer g.mu.Unlock()
	result := make(map[uuid.UUID]Hit, len(g.hits))
	for id, hit := range g.hits {
		result[id] = *hit
	}
	return result
}

// Middleware refuses requests from blocked addresses with 403 before next runs.
// Problem responses suit API endpoints; plain text suits public pages.
func (g *Guard) Middleware(next http.Handler, client func(*http.Request) netip.Addr, problem bool) http.Handler {
	if g == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr := client(r)
		rule, blocked := g.blockedBy(addr)
		if !blocked {
			next.ServeHTTP(w, r)
			return
		}
		g.record(rule.ID)
		if g.onBlockRequest != nil {
			g.onBlockRequest(addr.Unmap(), rule, r)
		} else if g.onBlock != nil {
			g.onBlock(addr.Unmap(), rule)
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if problem {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:pressprout:problem:ip-blocked", "status": http.StatusForbidden,
				"title": "Requests from your network are blocked by this site."})
			return
		}
		http.Error(w, "Requests from your network are blocked by this site.", http.StatusForbidden)
	})
}
