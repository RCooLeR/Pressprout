package app

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const analyticsMetricsTTL = 60 * time.Second

type analyticsMetricsStore interface {
	ModuleOn(ctx context.Context, id string) bool
	SiteLocation(ctx context.Context, site uuid.UUID) (*time.Location, error)
	AnalyticsDays(ctx context.Context, site uuid.UUID, from, to int64) ([]storage.AnalyticsDayTotals, error)
	AnalyticsNotFoundDays(ctx context.Context, site, host uuid.UUID, from, to int64) (map[int64]int64, error)
}

type analyticsWindowTotals struct {
	Window        string
	Views         int64
	ArticleViews  int64
	ListingViews  int64
	Entrances     int64
	SearchViews   int64
	SocialViews   int64
	DirectViews   int64
	ReferredViews int64
	Searches      int64
	EmptySearches int64
	BotRequests   int64
	NotFound      int64
}

type analyticsMetricsSnapshot struct {
	enabled bool
	windows [3]analyticsWindowTotals
}

// analyticsMetricsCache caches the persisted SQL rolling-window analytics
// aggregates (today, 7d, 30d in the site time zone) so frequent Prometheus
// scrapes avoid repeating database queries.
type analyticsMetricsCache struct {
	store  analyticsMetricsStore
	siteID uuid.UUID
	hostID uuid.UUID
	ttl    time.Duration
	now    func() time.Time

	mu       sync.Mutex
	snapshot analyticsMetricsSnapshot
	loadedAt time.Time
	hasData  bool
}

func newAnalyticsMetricsCache(store analyticsMetricsStore, siteID, hostID uuid.UUID) *analyticsMetricsCache {
	if store == nil || siteID == uuid.Nil {
		return nil
	}
	return &analyticsMetricsCache{
		store:  store,
		siteID: siteID,
		hostID: hostID,
		ttl:    analyticsMetricsTTL,
		now:    time.Now,
	}
}

func (c *analyticsMetricsCache) read(ctx context.Context) (analyticsMetricsSnapshot, bool) {
	if c == nil || c.store == nil || c.siteID == uuid.Nil {
		return analyticsMetricsSnapshot{}, false
	}
	now := c.now()
	c.mu.Lock()
	if c.hasData && now.Sub(c.loadedAt) < c.ttl {
		snap := c.snapshot
		c.mu.Unlock()
		return snap, true
	}
	fallback, hasFallback := c.snapshot, c.hasData
	c.mu.Unlock()

	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	snap, err := c.query(qCtx, now)
	if err != nil {
		return fallback, hasFallback
	}

	c.mu.Lock()
	c.snapshot = snap
	c.loadedAt = now
	c.hasData = true
	c.mu.Unlock()
	return snap, true
}

func (c *analyticsMetricsCache) query(ctx context.Context, now time.Time) (analyticsMetricsSnapshot, error) {
	enabled := c.store.ModuleOn(ctx, builtinmodules.Analytics)
	loc, err := c.store.SiteLocation(ctx, c.siteID)
	if err != nil {
		return analyticsMetricsSnapshot{}, err
	}
	today := storage.SiteDay(now, loc)
	from30 := today - 29
	from7 := today - 6

	rows, err := c.store.AnalyticsDays(ctx, c.siteID, from30, today)
	if err != nil {
		return analyticsMetricsSnapshot{}, err
	}
	var notFound map[int64]int64
	if c.hostID != uuid.Nil {
		notFound, err = c.store.AnalyticsNotFoundDays(ctx, c.siteID, c.hostID, from30, today)
		if err != nil {
			return analyticsMetricsSnapshot{}, err
		}
	}

	out := analyticsMetricsSnapshot{
		enabled: enabled,
		windows: [3]analyticsWindowTotals{
			{Window: "today"},
			{Window: "7d"},
			{Window: "30d"},
		},
	}
	addTotals := func(dst *analyticsWindowTotals, t storage.AnalyticsTotals) {
		dst.ArticleViews += t.Views
		dst.ListingViews += t.ListingViews
		dst.Views += t.Views + t.ListingViews
		dst.Entrances += t.Entrances()
		dst.SearchViews += t.SearchViews
		dst.SocialViews += t.SocialViews
		dst.DirectViews += t.DirectViews
		dst.ReferredViews += t.ReferredViews
		dst.Searches += t.Searches
		dst.EmptySearches += t.EmptySearches
		dst.BotRequests += t.BotRequests
	}
	for _, row := range rows {
		if row.Day < from30 || row.Day > today {
			continue
		}
		addTotals(&out.windows[2], row.AnalyticsTotals)
		if row.Day >= from7 {
			addTotals(&out.windows[1], row.AnalyticsTotals)
		}
		if row.Day == today {
			addTotals(&out.windows[0], row.AnalyticsTotals)
		}
	}
	for day, hits := range notFound {
		if day < from30 || day > today {
			continue
		}
		out.windows[2].NotFound += hits
		if day >= from7 {
			out.windows[1].NotFound += hits
		}
		if day == today {
			out.windows[0].NotFound += hits
		}
	}
	return out, nil
}

func writeAnalyticsMetrics(w io.Writer, ctx context.Context, publicOrigin, environment string, recorder *analytics.Recorder, notFound *httpserver.NotFoundRecorder, cache *analyticsMetricsCache) {
	if publicOrigin != "" {
		fmt.Fprintf(w, "# TYPE pressprout_site_info gauge\npressprout_site_info{public_origin=%q,environment=%q} 1\n", publicOrigin, environment)
	}
	if recorder != nil {
		m := recorder.Metrics()
		fmt.Fprintf(w, "# TYPE pressprout_analytics_views_total counter\n")
		fmt.Fprintf(w, "pressprout_analytics_views_total{kind=\"article\"} %d\n", m.ArticleViews)
		fmt.Fprintf(w, "pressprout_analytics_views_total{kind=\"listing\"} %d\n", m.ListingViews)

		fmt.Fprintf(w, "# TYPE pressprout_analytics_views_by_source_total counter\n")
		fmt.Fprintf(w, "pressprout_analytics_views_by_source_total{source=\"direct\"} %d\n", m.DirectViews)
		fmt.Fprintf(w, "pressprout_analytics_views_by_source_total{source=\"internal\"} %d\n", m.InternalViews)
		fmt.Fprintf(w, "pressprout_analytics_views_by_source_total{source=\"search\"} %d\n", m.SearchViews)
		fmt.Fprintf(w, "pressprout_analytics_views_by_source_total{source=\"social\"} %d\n", m.SocialViews)
		fmt.Fprintf(w, "pressprout_analytics_views_by_source_total{source=\"other\"} %d\n", m.OtherReferrerViews)

		fmt.Fprintf(w, "# TYPE pressprout_analytics_searches_total counter\n")
		fmt.Fprintf(w, "pressprout_analytics_searches_total{result=\"matched\"} %d\n", m.SearchesMatched)
		fmt.Fprintf(w, "pressprout_analytics_searches_total{result=\"empty\"} %d\n", m.SearchesEmpty)

		fmt.Fprintf(w, "# TYPE pressprout_analytics_bot_requests_total counter\npressprout_analytics_bot_requests_total %d\n", m.BotRequests)

		fmt.Fprintf(w, "# TYPE pressprout_analytics_excluded_requests_total counter\n")
		fmt.Fprintf(w, "pressprout_analytics_excluded_requests_total{reason=\"staff\"} %d\n", m.ExcludedStaff)
		fmt.Fprintf(w, "pressprout_analytics_excluded_requests_total{reason=\"browser_cookie\"} %d\n", m.ExcludedBrowserCookie)
		fmt.Fprintf(w, "pressprout_analytics_excluded_requests_total{reason=\"ip\"} %d\n", m.ExcludedIP)
		fmt.Fprintf(w, "pressprout_analytics_excluded_requests_total{reason=\"privacy\"} %d\n", m.ExcludedPrivacy)
		fmt.Fprintf(w, "pressprout_analytics_excluded_requests_total{reason=\"prefetch\"} %d\n", m.ExcludedPrefetch)
	}
	if notFound != nil {
		fmt.Fprintf(w, "# TYPE pressprout_analytics_not_found_total counter\npressprout_analytics_not_found_total %d\n", notFound.RecordedTotal())
	}
	if snap, ok := cache.read(ctx); ok {
		enabledVal := 0
		if snap.enabled {
			enabledVal = 1
		}
		fmt.Fprintf(w, "# TYPE pressprout_analytics_module_enabled gauge\npressprout_analytics_module_enabled %d\n", enabledVal)

		writeWindowMetric := func(name string, pick func(analyticsWindowTotals) int64) {
			fmt.Fprintf(w, "# TYPE %s gauge\n", name)
			for _, win := range snap.windows {
				fmt.Fprintf(w, "%s{window=%q} %d\n", name, win.Window, pick(win))
			}
		}
		writeWindowMetric("pressprout_analytics_period_views", func(t analyticsWindowTotals) int64 { return t.Views })
		writeWindowMetric("pressprout_analytics_period_article_views", func(t analyticsWindowTotals) int64 { return t.ArticleViews })
		writeWindowMetric("pressprout_analytics_period_listing_views", func(t analyticsWindowTotals) int64 { return t.ListingViews })
		writeWindowMetric("pressprout_analytics_period_entrances", func(t analyticsWindowTotals) int64 { return t.Entrances })
		writeWindowMetric("pressprout_analytics_period_search_views", func(t analyticsWindowTotals) int64 { return t.SearchViews })
		writeWindowMetric("pressprout_analytics_period_social_views", func(t analyticsWindowTotals) int64 { return t.SocialViews })
		writeWindowMetric("pressprout_analytics_period_direct_views", func(t analyticsWindowTotals) int64 { return t.DirectViews })
		writeWindowMetric("pressprout_analytics_period_referred_views", func(t analyticsWindowTotals) int64 { return t.ReferredViews })
		writeWindowMetric("pressprout_analytics_period_searches", func(t analyticsWindowTotals) int64 { return t.Searches })
		writeWindowMetric("pressprout_analytics_period_empty_searches", func(t analyticsWindowTotals) int64 { return t.EmptySearches })
		writeWindowMetric("pressprout_analytics_period_bot_requests", func(t analyticsWindowTotals) int64 { return t.BotRequests })
		writeWindowMetric("pressprout_analytics_period_not_found", func(t analyticsWindowTotals) int64 { return t.NotFound })
	}
}
