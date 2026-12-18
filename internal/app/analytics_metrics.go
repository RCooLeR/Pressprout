package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	analyticsMetricsTTL         = 60 * time.Second
	analyticsMetricsTopLimit    = 15
	analyticsMetricsBingQueries = 10
	analyticsMetricsGA4Channels = 8
	analyticsMetricsGA4Country  = 10

	providerRefreshInitialDelay = 15 * time.Second
	providerRefreshInterval     = 2 * time.Hour
	providerRefreshTimeout      = 30 * time.Second
)

type analyticsMetricsStore interface {
	ModuleOn(ctx context.Context, id string) bool
	SiteLocation(ctx context.Context, site uuid.UUID) (*time.Location, error)
	AnalyticsDays(ctx context.Context, site uuid.UUID, from, to int64) ([]storage.AnalyticsDayTotals, error)
	AnalyticsNotFoundDays(ctx context.Context, site, host uuid.UUID, from, to int64) (map[int64]int64, error)
	AnalyticsReferrers(ctx context.Context, siteID uuid.UUID, from, to int64, limit, offset int) ([]storage.AnalyticsReferrerCount, int, error)
	AnalyticsSearches(ctx context.Context, siteID uuid.UUID, from, to int64, emptyFirst bool, limit, offset int) (storage.AnalyticsSearchReport, error)
	AnalyticsArticles(ctx context.Context, siteID uuid.UUID, from, to int64, locale string, limit, offset int) ([]storage.AnalyticsArticleTotal, int, error)
	NotFoundReport(ctx context.Context, siteID, hostID uuid.UUID, limit int) ([]storage.NotFoundHit, error)
	SummarizeConsentReceipts(ctx context.Context, siteID uuid.UUID) (storage.ConsentAcceptanceSummary, error)
	ReadAnalyticsProviderCache(ctx context.Context, siteID uuid.UUID, provider, reportKey, rangeKey string) (storage.AnalyticsProviderCacheEntry, error)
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

type metricReferrer struct {
	Window   string
	Host     string
	Category string
	Views    int64
}

type metricSearchTerm struct {
	Window   string
	Locale   string
	Term     string
	Searches int64
	Empty    int64
}

type metricArticle struct {
	Window string
	Locale string
	Path   string
	Title  string
	Views  int64
}

type metricNotFoundPath struct {
	Path string
	Hits int64
}

type metricSearchConsoleSummary struct {
	Provider     string
	Window       string
	Clicks       float64
	Impressions  float64
	CTR          float64
	Position     float64
	HasBingCrawl bool
	IndexedPages int64
	CrawlErrors  int64
}

type metricSearchConsoleQuery struct {
	Provider    string
	Window      string
	Query       string
	Clicks      float64
	Impressions float64
	CTR         float64
	Position    float64
}

type metricGA4Summary struct {
	Window         string
	Visitors       float64
	Sessions       float64
	Pageviews      float64
	EngagementRate float64
}

type metricBreakdown struct {
	Window string
	Label  string
	Value  float64
}

type metricPageSpeed struct {
	Strategy      string
	Performance   int
	Accessibility int
	BestPractices int
	SEO           int
}

type analyticsMetricsSnapshot struct {
	enabled        bool
	windows        [3]analyticsWindowTotals
	topReferrers   []metricReferrer
	topSearches    []metricSearchTerm
	topArticles    []metricArticle
	topNotFound    []metricNotFoundPath
	hasConsent     bool
	consent        storage.ConsentAcceptanceSummary
	searchConsoles []metricSearchConsoleSummary
	searchQueries  []metricSearchConsoleQuery
	ga4            *metricGA4Summary
	ga4Channels    []metricBreakdown
	ga4Countries   []metricBreakdown
	pageSpeed      []metricPageSpeed
}

// analyticsMetricsCache caches the persisted SQL rolling-window analytics
// aggregates (today, 7d, 30d in the site time zone), bounded Top-N breakdowns,
// and cached external-provider snapshots so frequent Prometheus scrapes avoid
// repeating database queries.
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

func runProviderMetricsRefresh(ctx context.Context, svc *provideranalytics.Service, siteID uuid.UUID, publicOrigin string) {
	if svc == nil || siteID == uuid.Nil {
		return
	}
	refreshOnce := func() {
		reqCtx, cancel := context.WithTimeout(ctx, providerRefreshTimeout)
		defer cancel()
		svc.RefreshMetricsCache(reqCtx, siteID, publicOrigin, providerRefreshInterval)
	}

	delay := time.NewTimer(providerRefreshInitialDelay)
	select {
	case <-ctx.Done():
		delay.Stop()
		return
	case <-delay.C:
	}
	refreshOnce()

	ticker := time.NewTicker(providerRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refreshOnce()
		}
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

	qCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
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

	// Best-effort Top-N first-party breakdowns (bounded cardinality).
	c.queryFirstPartyTops(ctx, from7, from30, today, &out)
	// Best-effort cached external provider reports (never makes network calls).
	c.queryCachedProviders(ctx, &out)

	return out, nil
}

func (c *analyticsMetricsCache) queryFirstPartyTops(ctx context.Context, from7, from30, today int64, out *analyticsMetricsSnapshot) {
	type refKey struct{ window, host, category string }
	refIdx := make(map[refKey]int)
	appendReferrers := func(window string, from int64) {
		items, _, err := c.store.AnalyticsReferrers(ctx, c.siteID, from, today, analyticsMetricsTopLimit, 0)
		if err != nil {
			return
		}
		for _, item := range items {
			host := cleanPromText(item.Host, 120)
			if host == "" || item.Views <= 0 {
				continue
			}
			cat := analytics.ReferrerCategory(item.Host)
			k := refKey{window, host, cat}
			if idx, exists := refIdx[k]; exists {
				out.topReferrers[idx].Views += item.Views
			} else {
				refIdx[k] = len(out.topReferrers)
				out.topReferrers = append(out.topReferrers, metricReferrer{
					Window: window, Host: host, Category: cat, Views: item.Views,
				})
			}
		}
	}
	appendReferrers("7d", from7)
	appendReferrers("30d", from30)

	if report, err := c.store.AnalyticsSearches(ctx, c.siteID, from30, today, false, analyticsMetricsTopLimit, 0); err == nil {
		type termKey struct{ locale, term string }
		termIdx := make(map[termKey]int)
		for _, item := range report.Items {
			term := cleanPromText(item.Term, 80)
			locale := cleanPromText(item.Locale, 16)
			if term == "" || item.Searches <= 0 {
				continue
			}
			k := termKey{locale, term}
			if idx, exists := termIdx[k]; exists {
				out.topSearches[idx].Searches += item.Searches
				out.topSearches[idx].Empty += item.Empty
			} else {
				termIdx[k] = len(out.topSearches)
				out.topSearches = append(out.topSearches, metricSearchTerm{
					Window: "30d", Locale: locale, Term: term, Searches: item.Searches, Empty: item.Empty,
				})
			}
		}
	}

	type artKey struct{ window, locale, path, title string }
	artIdx := make(map[artKey]int)
	appendArticles := func(window string, from int64) {
		items, _, err := c.store.AnalyticsArticles(ctx, c.siteID, from, today, "", analyticsMetricsTopLimit, 0)
		if err != nil {
			return
		}
		for _, item := range items {
			if item.Views <= 0 {
				continue
			}
			locale := cleanPromText(item.Locale, 16)
			path := cleanPromText(item.Path, 120)
			title := cleanPromText(item.Title, 80)
			if title == "" {
				if path != "" {
					title = path
				} else {
					title = item.ContentID.String()[:8]
				}
			}
			k := artKey{window, locale, path, title}
			if idx, exists := artIdx[k]; exists {
				out.topArticles[idx].Views += item.Views
			} else {
				artIdx[k] = len(out.topArticles)
				out.topArticles = append(out.topArticles, metricArticle{
					Window: window, Locale: locale, Path: path, Title: title, Views: item.Views,
				})
			}
		}
	}
	appendArticles("7d", from7)
	appendArticles("30d", from30)

	if c.hostID != uuid.Nil {
		if hits, err := c.store.NotFoundReport(ctx, c.siteID, c.hostID, analyticsMetricsTopLimit); err == nil {
			pathIdx := make(map[string]int)
			for _, hit := range hits {
				p := cleanPromText(hit.Path, 140)
				if p == "" || hit.Hits <= 0 {
					continue
				}
				if idx, exists := pathIdx[p]; exists {
					out.topNotFound[idx].Hits += hit.Hits
				} else {
					pathIdx[p] = len(out.topNotFound)
					out.topNotFound = append(out.topNotFound, metricNotFoundPath{Path: p, Hits: hit.Hits})
				}
			}
		}
	}

	if summary, err := c.store.SummarizeConsentReceipts(ctx, c.siteID); err == nil {
		out.hasConsent = true
		out.consent = summary
	}
}

func (c *analyticsMetricsCache) readLatestProviderCache(ctx context.Context, provider, reportKey string, ranges []string, dst any) (string, bool) {
	for _, rk := range ranges {
		entry, err := c.store.ReadAnalyticsProviderCache(ctx, c.siteID, provider, reportKey, rk)
		if err != nil || len(entry.PayloadJSON) == 0 {
			continue
		}
		if json.Unmarshal(entry.PayloadJSON, dst) == nil {
			return rk, true
		}
	}
	return "", false
}

func (c *analyticsMetricsCache) queryCachedProviders(ctx context.Context, out *analyticsMetricsSnapshot) {
	rangePriority := []string{"28d", "7d", "90d"}

	type queryKey struct{ provider, window, query string }
	qIdx := make(map[queryKey]int)
	appendQueries := func(provider, window string, items []provideranalytics.TopQueryItem, limit int) {
		if len(items) > limit {
			items = items[:limit]
		}
		for _, item := range items {
			q := cleanPromText(item.Query, 96)
			if q == "" {
				continue
			}
			k := queryKey{provider, window, q}
			if idx, exists := qIdx[k]; exists {
				// Keep the higher-impression entry if two raw queries collapse after normalization.
				if item.Impressions > out.searchQueries[idx].Impressions {
					out.searchQueries[idx].Clicks = item.Clicks
					out.searchQueries[idx].Impressions = item.Impressions
					out.searchQueries[idx].CTR = item.CTR
					out.searchQueries[idx].Position = item.Position
				}
			} else {
				qIdx[k] = len(out.searchQueries)
				out.searchQueries = append(out.searchQueries, metricSearchConsoleQuery{
					Provider:    provider,
					Window:      window,
					Query:       q,
					Clicks:      item.Clicks,
					Impressions: item.Impressions,
					CTR:         item.CTR,
					Position:    item.Position,
				})
			}
		}
	}

	var gsc provideranalytics.SearchConsoleReport
	if rk, ok := c.readLatestProviderCache(ctx, provideranalytics.ProviderGoogle, "search_console", rangePriority, &gsc); ok && gsc.Error == "" {
		out.searchConsoles = append(out.searchConsoles, metricSearchConsoleSummary{
			Provider:    "google",
			Window:      rk,
			Clicks:      gsc.Clicks.Current,
			Impressions: gsc.Impressions.Current,
			CTR:         gsc.CTR.Current,
			Position:    gsc.Position.Current,
		})
		appendQueries("google", rk, gsc.TopQueries, analyticsMetricsTopLimit)
	}

	var bing provideranalytics.BingWebmasterReport
	if rk, ok := c.readLatestProviderCache(ctx, provideranalytics.ProviderMicrosoft, "bing", rangePriority, &bing); ok && bing.Error == "" {
		out.searchConsoles = append(out.searchConsoles, metricSearchConsoleSummary{
			Provider:     "bing",
			Window:       rk,
			Clicks:       bing.Clicks.Current,
			Impressions:  bing.Impressions.Current,
			CTR:          bing.CTR.Current,
			Position:     bing.Position.Current,
			HasBingCrawl: true,
			IndexedPages: bing.IndexedPages,
			CrawlErrors:  bing.CrawlErrors,
		})
		appendQueries("bing", rk, bing.TopQueries, analyticsMetricsBingQueries)
	}

	var ga4 provideranalytics.GA4Report
	if rk, ok := c.readLatestProviderCache(ctx, provideranalytics.ProviderGoogle, "ga4", rangePriority, &ga4); ok && ga4.Error == "" {
		out.ga4 = &metricGA4Summary{
			Window:         rk,
			Visitors:       ga4.Visitors.Current,
			Sessions:       ga4.Sessions.Current,
			Pageviews:      ga4.Pageviews.Current,
			EngagementRate: ga4.EngagementRate.Current,
		}
		chanIdx := make(map[string]int)
		for i, ch := range ga4.Channels {
			if i >= analyticsMetricsGA4Channels {
				break
			}
			label := cleanPromText(ch.Label, 64)
			if label == "" || ch.Value <= 0 {
				continue
			}
			if idx, exists := chanIdx[label]; exists {
				out.ga4Channels[idx].Value += ch.Value
			} else {
				chanIdx[label] = len(out.ga4Channels)
				out.ga4Channels = append(out.ga4Channels, metricBreakdown{Window: rk, Label: label, Value: ch.Value})
			}
		}
		locIdx := make(map[string]int)
		for i, loc := range ga4.Locations {
			if i >= analyticsMetricsGA4Country {
				break
			}
			label := cleanPromText(loc.Label, 64)
			if label == "" || loc.Value <= 0 {
				continue
			}
			if idx, exists := locIdx[label]; exists {
				out.ga4Countries[idx].Value += loc.Value
			} else {
				locIdx[label] = len(out.ga4Countries)
				out.ga4Countries = append(out.ga4Countries, metricBreakdown{Window: rk, Label: label, Value: loc.Value})
			}
		}
	}

	for _, strat := range []string{"mobile", "desktop"} {
		var ps provideranalytics.PageSpeedStrategyReport
		if _, ok := c.readLatestProviderCache(ctx, provideranalytics.ProviderGoogle, "pagespeed_"+strat, []string{"default"}, &ps); ok && ps.Error == "" {
			out.pageSpeed = append(out.pageSpeed, metricPageSpeed{
				Strategy:      strat,
				Performance:   ps.Performance,
				Accessibility: ps.Accessibility,
				BestPractices: ps.BestPractices,
				SEO:           ps.SEO,
			})
		}
	}
}

// cleanPromText strips control characters, collapses whitespace, and truncates
// cleanly on a UTF-8 rune boundary.
func cleanPromText(s string, maxRunes int) string {
	var b strings.Builder
	b.Grow(min(len(s), maxRunes*2))
	prevSpace := true
	runes := 0
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || !unicode.IsPrint(r) {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if prevSpace {
				continue
			}
			prevSpace = true
			if maxRunes > 0 && runes >= maxRunes {
				break
			}
			b.WriteByte(' ')
			runes++
			continue
		}
		prevSpace = false
		if maxRunes > 0 && runes >= maxRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}
	return strings.TrimSpace(b.String())
}

// promLabel formats a string as a valid Prometheus 0.0.4 quoted label value.
// Unlike Go's %q, it preserves printable UTF-8 literally and escapes only
// backslash, double quote, and newline.
func promLabel(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r', '\t':
			b.WriteByte(' ')
		default:
			if unicode.IsPrint(r) {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func promFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func writeAnalyticsMetrics(w io.Writer, ctx context.Context, publicOrigin, environment string, recorder *analytics.Recorder, notFound *httpserver.NotFoundRecorder, cache *analyticsMetricsCache) {
	if publicOrigin != "" {
		fmt.Fprintf(w, "# TYPE pressprout_site_info gauge\npressprout_site_info{public_origin=%s,environment=%s} 1\n", promLabel(publicOrigin), promLabel(environment))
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
	snap, ok := cache.read(ctx)
	if !ok {
		return
	}

	enabledVal := 0
	if snap.enabled {
		enabledVal = 1
	}
	fmt.Fprintf(w, "# TYPE pressprout_analytics_module_enabled gauge\npressprout_analytics_module_enabled %d\n", enabledVal)

	writeWindowMetric := func(name string, pick func(analyticsWindowTotals) int64) {
		fmt.Fprintf(w, "# TYPE %s gauge\n", name)
		for _, win := range snap.windows {
			fmt.Fprintf(w, "%s{window=%s} %d\n", name, promLabel(win.Window), pick(win))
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

	if len(snap.topReferrers) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_analytics_top_referrer_views gauge\n")
		for _, r := range snap.topReferrers {
			fmt.Fprintf(w, "pressprout_analytics_top_referrer_views{window=%s,host=%s,category=%s} %d\n",
				promLabel(r.Window), promLabel(r.Host), promLabel(r.Category), r.Views)
		}
	}
	if len(snap.topSearches) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_analytics_top_search_term_searches gauge\n")
		for _, t := range snap.topSearches {
			fmt.Fprintf(w, "pressprout_analytics_top_search_term_searches{window=%s,locale=%s,term=%s} %d\n",
				promLabel(t.Window), promLabel(t.Locale), promLabel(t.Term), t.Searches)
		}
		fmt.Fprintf(w, "# TYPE pressprout_analytics_top_search_term_empty gauge\n")
		for _, t := range snap.topSearches {
			fmt.Fprintf(w, "pressprout_analytics_top_search_term_empty{window=%s,locale=%s,term=%s} %d\n",
				promLabel(t.Window), promLabel(t.Locale), promLabel(t.Term), t.Empty)
		}
	}
	if len(snap.topArticles) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_analytics_top_article_views gauge\n")
		for _, a := range snap.topArticles {
			fmt.Fprintf(w, "pressprout_analytics_top_article_views{window=%s,locale=%s,path=%s,title=%s} %d\n",
				promLabel(a.Window), promLabel(a.Locale), promLabel(a.Path), promLabel(a.Title), a.Views)
		}
	}
	if len(snap.topNotFound) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_analytics_top_not_found_hits gauge\n")
		for _, nf := range snap.topNotFound {
			fmt.Fprintf(w, "pressprout_analytics_top_not_found_hits{path=%s} %d\n", promLabel(nf.Path), nf.Hits)
		}
	}
	if snap.hasConsent {
		fmt.Fprintf(w, "# TYPE pressprout_consent_receipts_sampled gauge\n")
		fmt.Fprintf(w, "pressprout_consent_receipts_sampled{category=\"total\"} %d\n", snap.consent.Total)
		fmt.Fprintf(w, "pressprout_consent_receipts_sampled{category=\"preferences\"} %d\n", snap.consent.Preferences)
		fmt.Fprintf(w, "pressprout_consent_receipts_sampled{category=\"analytics\"} %d\n", snap.consent.Analytics)
		fmt.Fprintf(w, "pressprout_consent_receipts_sampled{category=\"marketing\"} %d\n", snap.consent.Marketing)
	}

	if len(snap.searchConsoles) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_search_console_clicks gauge\n")
		for _, sc := range snap.searchConsoles {
			fmt.Fprintf(w, "pressprout_search_console_clicks{provider=%s,window=%s} %s\n", promLabel(sc.Provider), promLabel(sc.Window), promFloat(sc.Clicks))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_impressions gauge\n")
		for _, sc := range snap.searchConsoles {
			fmt.Fprintf(w, "pressprout_search_console_impressions{provider=%s,window=%s} %s\n", promLabel(sc.Provider), promLabel(sc.Window), promFloat(sc.Impressions))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_ctr gauge\n")
		for _, sc := range snap.searchConsoles {
			fmt.Fprintf(w, "pressprout_search_console_ctr{provider=%s,window=%s} %s\n", promLabel(sc.Provider), promLabel(sc.Window), promFloat(sc.CTR))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_position gauge\n")
		for _, sc := range snap.searchConsoles {
			fmt.Fprintf(w, "pressprout_search_console_position{provider=%s,window=%s} %s\n", promLabel(sc.Provider), promLabel(sc.Window), promFloat(sc.Position))
		}
		var hasBing bool
		for _, sc := range snap.searchConsoles {
			if sc.HasBingCrawl {
				hasBing = true
				break
			}
		}
		if hasBing {
			fmt.Fprintf(w, "# TYPE pressprout_search_console_indexed_pages gauge\n")
			for _, sc := range snap.searchConsoles {
				if sc.HasBingCrawl {
					fmt.Fprintf(w, "pressprout_search_console_indexed_pages{provider=%s} %d\n", promLabel(sc.Provider), sc.IndexedPages)
				}
			}
			fmt.Fprintf(w, "# TYPE pressprout_search_console_crawl_errors gauge\n")
			for _, sc := range snap.searchConsoles {
				if sc.HasBingCrawl {
					fmt.Fprintf(w, "pressprout_search_console_crawl_errors{provider=%s} %d\n", promLabel(sc.Provider), sc.CrawlErrors)
				}
			}
		}
	}

	if len(snap.searchQueries) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_search_console_top_query_clicks gauge\n")
		for _, q := range snap.searchQueries {
			fmt.Fprintf(w, "pressprout_search_console_top_query_clicks{provider=%s,window=%s,query=%s} %s\n",
				promLabel(q.Provider), promLabel(q.Window), promLabel(q.Query), promFloat(q.Clicks))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_top_query_impressions gauge\n")
		for _, q := range snap.searchQueries {
			fmt.Fprintf(w, "pressprout_search_console_top_query_impressions{provider=%s,window=%s,query=%s} %s\n",
				promLabel(q.Provider), promLabel(q.Window), promLabel(q.Query), promFloat(q.Impressions))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_top_query_ctr gauge\n")
		for _, q := range snap.searchQueries {
			fmt.Fprintf(w, "pressprout_search_console_top_query_ctr{provider=%s,window=%s,query=%s} %s\n",
				promLabel(q.Provider), promLabel(q.Window), promLabel(q.Query), promFloat(q.CTR))
		}
		fmt.Fprintf(w, "# TYPE pressprout_search_console_top_query_position gauge\n")
		for _, q := range snap.searchQueries {
			fmt.Fprintf(w, "pressprout_search_console_top_query_position{provider=%s,window=%s,query=%s} %s\n",
				promLabel(q.Provider), promLabel(q.Window), promLabel(q.Query), promFloat(q.Position))
		}
	}

	if snap.ga4 != nil {
		win := promLabel(snap.ga4.Window)
		fmt.Fprintf(w, "# TYPE pressprout_ga4_visitors gauge\npressprout_ga4_visitors{window=%s} %s\n", win, promFloat(snap.ga4.Visitors))
		fmt.Fprintf(w, "# TYPE pressprout_ga4_sessions gauge\npressprout_ga4_sessions{window=%s} %s\n", win, promFloat(snap.ga4.Sessions))
		fmt.Fprintf(w, "# TYPE pressprout_ga4_pageviews gauge\npressprout_ga4_pageviews{window=%s} %s\n", win, promFloat(snap.ga4.Pageviews))
		fmt.Fprintf(w, "# TYPE pressprout_ga4_engagement_rate gauge\npressprout_ga4_engagement_rate{window=%s} %s\n", win, promFloat(snap.ga4.EngagementRate))
	}
	if len(snap.ga4Channels) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_ga4_channel_sessions gauge\n")
		for _, ch := range snap.ga4Channels {
			fmt.Fprintf(w, "pressprout_ga4_channel_sessions{window=%s,channel=%s} %s\n", promLabel(ch.Window), promLabel(ch.Label), promFloat(ch.Value))
		}
	}
	if len(snap.ga4Countries) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_ga4_country_visitors gauge\n")
		for _, co := range snap.ga4Countries {
			fmt.Fprintf(w, "pressprout_ga4_country_visitors{window=%s,country=%s} %s\n", promLabel(co.Window), promLabel(co.Label), promFloat(co.Value))
		}
	}
	if len(snap.pageSpeed) > 0 {
		fmt.Fprintf(w, "# TYPE pressprout_pagespeed_score gauge\n")
		for _, ps := range snap.pageSpeed {
			st := promLabel(ps.Strategy)
			fmt.Fprintf(w, "pressprout_pagespeed_score{strategy=%s,category=\"performance\"} %d\n", st, ps.Performance)
			fmt.Fprintf(w, "pressprout_pagespeed_score{strategy=%s,category=\"accessibility\"} %d\n", st, ps.Accessibility)
			fmt.Fprintf(w, "pressprout_pagespeed_score{strategy=%s,category=\"best_practices\"} %d\n", st, ps.BestPractices)
			fmt.Fprintf(w, "pressprout_pagespeed_score{strategy=%s,category=\"seo\"} %d\n", st, ps.SEO)
		}
	}
}
