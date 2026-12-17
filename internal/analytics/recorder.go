package analytics

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	flushInterval = 15 * time.Second
	flushTimeout  = 5 * time.Second
	// Counts are kept per quarter hour of UTC time. Every time zone in use is
	// a whole number of quarter hours from UTC, so each slot falls on one day
	// in the site time zone, which the store works out when it saves the slot.
	slotSeconds = 15 * 60
	// Bounds for one flush window. Past them, existing keys keep counting and
	// the day totals still count every view and search.
	maxArticleKeys  = 8192
	maxListingKeys  = 1024
	maxReferrerKeys = 1024
	maxTermKeys     = 1024
)

// Store saves daily counts and reads the site's collection setting.
type Store interface {
	RecordAnalyticsDay(context.Context, uuid.UUID, uuid.UUID, storage.AnalyticsDayBatch) error
	// ReadModules reports whether the analytics module is still on.
	ReadModules(context.Context) (builtinmodules.Set, error)
}

type bucket struct {
	site, host uuid.UUID
	slot       int64
}

type termKey struct{ locale, term string }

type listingKey struct{ kind, ref, locale string }

type slotCounts struct {
	totals    storage.AnalyticsTotals
	articles  map[uuid.UUID]storage.AnalyticsArticleCount
	listings  map[listingKey]int64
	referrers map[string]int64
	searches  map[termKey]storage.AnalyticsSearchCount
}

// RecorderMetrics holds process-local monotonic counters exposed on /metrics.
type RecorderMetrics struct {
	ArticleViews          int64
	ListingViews          int64
	DirectViews           int64
	InternalViews         int64
	SearchViews           int64
	SocialViews           int64
	OtherReferrerViews    int64
	SearchesMatched       int64
	SearchesEmpty         int64
	BotRequests           int64
	ExcludedStaff         int64
	ExcludedBrowserCookie int64
	ExcludedIP            int64
	ExcludedPrivacy       int64
	ExcludedPrefetch      int64
}

type recorderCounters struct {
	articleViews          atomic.Int64
	listingViews          atomic.Int64
	directViews           atomic.Int64
	internalViews         atomic.Int64
	searchViews           atomic.Int64
	socialViews           atomic.Int64
	otherReferrerViews    atomic.Int64
	searchesMatched       atomic.Int64
	searchesEmpty         atomic.Int64
	botRequests           atomic.Int64
	excludedStaff         atomic.Int64
	excludedBrowserCookie atomic.Int64
	excludedIP            atomic.Int64
	excludedPrivacy       atomic.Int64
	excludedPrefetch      atomic.Int64
}

// Recorder aggregates views and searches across serving hosts in memory and
// writes them as daily counts. It is safe for concurrent use.
type Recorder struct {
	store      Store
	now        func() time.Time
	exclusions *ExclusionFilter
	clientIP   func(*http.Request) netip.Addr
	metrics    recorderCounters

	mu        sync.Mutex
	pending   map[bucket]*slotCounts
	articles  int
	listings  int
	referrers int
	terms     int
	closed    bool
	// Collection setting per site, refreshed on every flush. A site not
	// read yet is counted; its counts are dropped if it turns out disabled.
	disabled map[uuid.UUID]bool
}

// NewRecorder creates a recorder that writes to store. Start Run once.
func NewRecorder(store Store) *Recorder {
	return &Recorder{store: store, now: time.Now, pending: make(map[bucket]*slotCounts), disabled: make(map[uuid.UUID]bool)}
}

// SetExclusions configures an IP/CIDR exclusion filter used in addition to
// request-context tagging, staff session detection and the browser opt-out cookie.
// Call before serving requests.
func (r *Recorder) SetExclusions(filter *ExclusionFilter, clientIP func(*http.Request) netip.Addr) {
	if r == nil {
		return
	}
	r.exclusions = filter
	r.clientIP = clientIP
}

// Metrics returns a point-in-time snapshot of live process analytics counters.
func (r *Recorder) Metrics() RecorderMetrics {
	if r == nil {
		return RecorderMetrics{}
	}
	return RecorderMetrics{
		ArticleViews:          r.metrics.articleViews.Load(),
		ListingViews:          r.metrics.listingViews.Load(),
		DirectViews:           r.metrics.directViews.Load(),
		InternalViews:         r.metrics.internalViews.Load(),
		SearchViews:           r.metrics.searchViews.Load(),
		SocialViews:           r.metrics.socialViews.Load(),
		OtherReferrerViews:    r.metrics.otherReferrerViews.Load(),
		SearchesMatched:       r.metrics.searchesMatched.Load(),
		SearchesEmpty:         r.metrics.searchesEmpty.Load(),
		BotRequests:           r.metrics.botRequests.Load(),
		ExcludedStaff:         r.metrics.excludedStaff.Load(),
		ExcludedBrowserCookie: r.metrics.excludedBrowserCookie.Load(),
		ExcludedIP:            r.metrics.excludedIP.Load(),
		ExcludedPrivacy:       r.metrics.excludedPrivacy.Load(),
		ExcludedPrefetch:      r.metrics.excludedPrefetch.Load(),
	}
}

func (r *Recorder) isExcludedIP(req *http.Request) bool {
	if req == nil {
		return false
	}
	if IsExcludedIP(req.Context()) {
		return true
	}
	if r.exclusions != nil && r.clientIP != nil {
		return r.exclusions.ExcludedIP(r.clientIP(req))
	}
	return false
}

func (r *Recorder) recordExcluded(reason string) {
	switch reason {
	case exclusionStaff:
		r.metrics.excludedStaff.Add(1)
	case exclusionBrowserCookie:
		r.metrics.excludedBrowserCookie.Add(1)
	case exclusionIP:
		r.metrics.excludedIP.Add(1)
	case exclusionPrivacy:
		r.metrics.excludedPrivacy.Add(1)
	case exclusionPrefetch:
		r.metrics.excludedPrefetch.Add(1)
	}
}

// Run writes the counts every 15 seconds until ctx is canceled, then writes
// the rest once. Cancel it after stopping HTTP traffic and wait for it before
// closing the store.
func (r *Recorder) Run(ctx context.Context) error {
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-ticker.C:
			if err := r.Flush(); err != nil {
				slog.Warn("Could not save site statistics")
			}
		}
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	return r.Flush()
}

// View counts one public article page answered with 200 or 304. ownHost is
// the public origin's host name, used to tell internal links from referrers.
func (r *Recorder) View(req *http.Request, site, host uuid.UUID, ownHost string, contentID uuid.UUID, locale string) {
	if r == nil || contentID == uuid.Nil {
		return
	}
	r.page(req, site, host, ownHost, func(counts *slotCounts) {
		counts.totals.Views++
		r.metrics.articleViews.Add(1)
		if item, ok := counts.articles[contentID]; ok || r.articles < maxArticleKeys {
			if !ok {
				r.articles++
			}
			item.ContentID, item.Locale = contentID, locale
			item.Views++
			counts.articles[contentID] = item
		}
	})
}

// Listing counts one listing page answered with 200 or 304: a language's
// home page, the general archive, the posts page, or a type or term archive
// (storage.ListingHome and the other kinds). ref names the type
// (namespace/key), the term or the posts page.
func (r *Recorder) Listing(req *http.Request, site, host uuid.UUID, ownHost, kind, ref, locale string) {
	if r == nil || !storage.ValidAnalyticsListing(kind, ref) {
		return
	}
	r.page(req, site, host, ownHost, func(counts *slotCounts) {
		counts.totals.ListingViews++
		r.metrics.listingViews.Add(1)
		key := listingKey{kind, ref, locale}
		if _, ok := counts.listings[key]; ok || r.listings < maxListingKeys {
			if !ok {
				r.listings++
			}
			counts.listings[key]++
		}
	})
}

// page classifies a page view, counts it with count and adds its source:
// direct, internal or a referrer host with its category.
func (r *Recorder) page(req *http.Request, site, host uuid.UUID, ownHost string, count func(*slotCounts)) {
	if site == uuid.Nil || host == uuid.Nil {
		return
	}
	verdict, reason := classifyRequest(req, r.isExcludedIP(req))
	if verdict == skipped {
		r.recordExcluded(reason)
		return
	}
	from, referrerHost := referrer(req, ownHost)
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := r.counts(site, host)
	if counts == nil {
		return
	}
	if verdict == bot {
		counts.totals.BotRequests++
		r.metrics.botRequests.Add(1)
		return
	}
	count(counts)
	switch from {
	case direct:
		counts.totals.DirectViews++
		r.metrics.directViews.Add(1)
	case internal:
		counts.totals.InternalViews++
		r.metrics.internalViews.Add(1)
	default:
		counts.totals.ReferredViews++
		switch ReferrerCategory(referrerHost) {
		case ReferrerSearch:
			counts.totals.SearchViews++
			r.metrics.searchViews.Add(1)
		case ReferrerSocial:
			counts.totals.SocialViews++
			r.metrics.socialViews.Add(1)
		default:
			r.metrics.otherReferrerViews.Add(1)
		}
		_, known := counts.referrers[referrerHost]
		if referrerHost == "" || !known && r.referrers >= maxReferrerKeys {
			counts.totals.OtherReferrerViews++
			return
		}
		if !known {
			r.referrers++
		}
		counts.referrers[referrerHost]++
	}
}

// Search counts one first-page search on the public search route. empty
// reports a search without results.
func (r *Recorder) Search(req *http.Request, site, host uuid.UUID, locale, query string, empty bool) {
	if r == nil || site == uuid.Nil || host == uuid.Nil {
		return
	}
	verdict, reason := classifyRequest(req, r.isExcludedIP(req))
	if verdict == skipped {
		r.recordExcluded(reason)
		return
	}
	term, keep := NormalizeSearchTerm(query)
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := r.counts(site, host)
	if counts == nil {
		return
	}
	if verdict == bot {
		counts.totals.BotRequests++
		r.metrics.botRequests.Add(1)
		return
	}
	counts.totals.Searches++
	if empty {
		counts.totals.EmptySearches++
		r.metrics.searchesEmpty.Add(1)
	} else {
		r.metrics.searchesMatched.Add(1)
	}
	key := termKey{locale, term}
	item, known := counts.searches[key]
	if !keep || !known && r.terms >= maxTermKeys {
		counts.totals.OtherSearches++
		return
	}
	if !known {
		r.terms++
	}
	item.Locale, item.Term = locale, term
	item.Searches++
	if empty {
		item.Empty++
	}
	counts.searches[key] = item
}

// counts returns the current quarter hour's counters for a site and host, or
// nil when the recorder is closed or the site does not collect statistics.
// Call with mu held.
func (r *Recorder) counts(site, host uuid.UUID) *slotCounts {
	if r.closed || r.disabled[site] {
		return nil
	}
	if _, known := r.disabled[site]; !known {
		r.disabled[site] = false
	}
	key := bucket{site: site, host: host, slot: r.now().Unix() / slotSeconds}
	counts := r.pending[key]
	if counts == nil {
		counts = &slotCounts{articles: make(map[uuid.UUID]storage.AnalyticsArticleCount), listings: make(map[listingKey]int64),
			referrers: make(map[string]int64), searches: make(map[termKey]storage.AnalyticsSearchCount)}
		r.pending[key] = counts
	}
	return counts
}

func (r *Recorder) take() (map[bucket]*slotCounts, []uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := r.pending
	r.pending = make(map[bucket]*slotCounts)
	r.articles, r.listings, r.referrers, r.terms = 0, 0, 0, 0
	sites := make([]uuid.UUID, 0, len(r.disabled))
	for site := range r.disabled {
		sites = append(sites, site)
	}
	return pending, sites
}

// Flush refreshes the collection settings and writes the pending counts. A
// failed write drops its slot's counts rather than risk counting them twice.
func (r *Recorder) Flush() error {
	pending, sites := r.take()
	ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()
	var flushErr error
	off := make(map[uuid.UUID]bool, len(sites))
	modules, err := r.store.ReadModules(ctx)
	for _, site := range sites {
		if err != nil {
			r.mu.Lock()
			off[site] = r.disabled[site]
			r.mu.Unlock()
			continue
		}
		off[site] = !modules.On(builtinmodules.Analytics)
	}
	flushErr = errors.Join(flushErr, err)
	r.mu.Lock()
	for site, disabled := range off {
		r.disabled[site] = disabled
	}
	r.mu.Unlock()
	for key, counts := range pending {
		if off[key.site] {
			continue
		}
		if ctx.Err() != nil {
			return errors.Join(flushErr, ctx.Err())
		}
		if err := r.store.RecordAnalyticsDay(ctx, key.site, key.host, counts.batch(time.Unix(key.slot*slotSeconds, 0).UTC())); err != nil {
			flushErr = errors.Join(flushErr, err)
		}
	}
	return flushErr
}

func (c *slotCounts) batch(at time.Time) storage.AnalyticsDayBatch {
	batch := storage.AnalyticsDayBatch{At: at, Totals: c.totals}
	for _, item := range c.articles {
		batch.Articles = append(batch.Articles, item)
	}
	for key, views := range c.listings {
		batch.Listings = append(batch.Listings, storage.AnalyticsListingCount{Kind: key.kind, Ref: key.ref, Locale: key.locale, Views: views})
	}
	for host, views := range c.referrers {
		batch.Referrers = append(batch.Referrers, storage.AnalyticsReferrerCount{Host: host, Views: views})
	}
	for _, item := range c.searches {
		batch.Searches = append(batch.Searches, item)
	}
	return batch
}
