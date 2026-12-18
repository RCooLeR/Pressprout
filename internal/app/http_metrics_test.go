package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/provideranalytics"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestHTTPDurationHistogramExactBoundaries(t *testing.T) {
	for _, boundary := range []struct {
		duration time.Duration
		label    string
	}{
		{10 * time.Millisecond, "0.01"}, {50 * time.Millisecond, "0.05"}, {250 * time.Millisecond, "0.25"}, {time.Second, "1"}, {5 * time.Second, "5"},
	} {
		t.Run(boundary.label, func(t *testing.T) {
			metrics := &httpRequestMetrics{}
			metrics.observe(boundary.duration)
			metrics.observe(boundary.duration + time.Nanosecond)
			reply := httptest.NewRecorder()
			operationsHandler(nil, metricsSources{http: metrics}).ServeHTTP(reply, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			want := fmt.Sprintf("pressprout_http_request_duration_seconds_bucket{le=%q} 1\n", boundary.label)
			if reply.Code != 200 || !strings.Contains(reply.Body.String(), want) ||
				!strings.Contains(reply.Body.String(), "pressprout_http_request_duration_seconds_count 2\n") ||
				!strings.Contains(reply.Body.String(), "pressprout_http_request_duration_seconds_bucket{le=\"+Inf\"} 2\n") {
				t.Fatalf("histogram did not retain the exact %s boundary: %s", boundary.duration, reply.Body)
			}
		})
	}
}

type stubAnalyticsMetricsStore struct {
	enabled       bool
	loc           *time.Location
	days          []storage.AnalyticsDayTotals
	notFound      map[int64]int64
	referrers     []storage.AnalyticsReferrerCount
	searches      storage.AnalyticsSearchReport
	articles      []storage.AnalyticsArticleTotal
	notFoundPaths []storage.NotFoundHit
	consent       storage.ConsentAcceptanceSummary
	providerCache map[string]storage.AnalyticsProviderCacheEntry
	queries       atomic.Int32
}

func (s *stubAnalyticsMetricsStore) ModuleOn(context.Context, string) bool { return s.enabled }

func (s *stubAnalyticsMetricsStore) SiteLocation(context.Context, uuid.UUID) (*time.Location, error) {
	return s.loc, nil
}

func (s *stubAnalyticsMetricsStore) AnalyticsDays(context.Context, uuid.UUID, int64, int64) ([]storage.AnalyticsDayTotals, error) {
	s.queries.Add(1)
	return s.days, nil
}

func (s *stubAnalyticsMetricsStore) AnalyticsNotFoundDays(context.Context, uuid.UUID, uuid.UUID, int64, int64) (map[int64]int64, error) {
	return s.notFound, nil
}

func (s *stubAnalyticsMetricsStore) AnalyticsReferrers(context.Context, uuid.UUID, int64, int64, int, int) ([]storage.AnalyticsReferrerCount, int, error) {
	return s.referrers, len(s.referrers), nil
}

func (s *stubAnalyticsMetricsStore) AnalyticsSearches(context.Context, uuid.UUID, int64, int64, bool, int, int) (storage.AnalyticsSearchReport, error) {
	return s.searches, nil
}

func (s *stubAnalyticsMetricsStore) AnalyticsArticles(context.Context, uuid.UUID, int64, int64, string, int, int) ([]storage.AnalyticsArticleTotal, int, error) {
	return s.articles, len(s.articles), nil
}

func (s *stubAnalyticsMetricsStore) NotFoundReport(context.Context, uuid.UUID, uuid.UUID, int) ([]storage.NotFoundHit, error) {
	return s.notFoundPaths, nil
}

func (s *stubAnalyticsMetricsStore) SummarizeConsentReceipts(context.Context, uuid.UUID) (storage.ConsentAcceptanceSummary, error) {
	return s.consent, nil
}

func (s *stubAnalyticsMetricsStore) ReadAnalyticsProviderCache(_ context.Context, _ uuid.UUID, provider, reportKey, rangeKey string) (storage.AnalyticsProviderCacheEntry, error) {
	if s.providerCache == nil {
		return storage.AnalyticsProviderCacheEntry{}, storage.ErrNotFound
	}
	entry, ok := s.providerCache[provider+"|"+reportKey+"|"+rangeKey]
	if !ok {
		return storage.AnalyticsProviderCacheEntry{}, storage.ErrNotFound
	}
	return entry, nil
}

func TestAnalyticsMetricsExportAndCaching(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	today := storage.SiteDay(now, time.UTC)

	stub := &stubAnalyticsMetricsStore{
		enabled: true,
		loc:     time.UTC,
		days: []storage.AnalyticsDayTotals{
			{
				Day: today,
				AnalyticsTotals: storage.AnalyticsTotals{
					Views:         10,
					ListingViews:  4,
					DirectViews:   5,
					ReferredViews: 6,
					InternalViews: 3,
					SearchViews:   4,
					SocialViews:   1,
					Searches:      3,
					EmptySearches: 1,
					BotRequests:   20,
				},
			},
			{
				Day: today - 3,
				AnalyticsTotals: storage.AnalyticsTotals{
					Views:         25,
					ListingViews:  5,
					DirectViews:   10,
					ReferredViews: 15,
					InternalViews: 5,
					SearchViews:   12,
					SocialViews:   2,
					Searches:      7,
					EmptySearches: 2,
					BotRequests:   40,
				},
			},
			{
				Day: today - 20,
				AnalyticsTotals: storage.AnalyticsTotals{
					Views:         100,
					ListingViews:  20,
					DirectViews:   50,
					ReferredViews: 50,
					InternalViews: 20,
					SearchViews:   30,
					SocialViews:   10,
					Searches:      15,
					EmptySearches: 5,
					BotRequests:   200,
				},
			},
			// Outside 30d window: must be ignored.
			{
				Day:             today - 35,
				AnalyticsTotals: storage.AnalyticsTotals{Views: 999},
			},
		},
		notFound: map[int64]int64{
			today:      2,
			today - 4:  5,
			today - 15: 10,
			today - 31: 500,
		},
	}

	cache := newAnalyticsMetricsCache(stub, site, host)
	currentTime := now
	cache.now = func() time.Time { return currentTime }

	recorder := analytics.NewRecorder(nil)
	req := httptest.NewRequest(http.MethodGet, "https://aegrail.com/en/post", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "Mozilla/5.0 Firefox/140.0")
	req.Header.Set("Referer", "https://www.google.com/")
	recorder.View(req, site, host, "aegrail.com", uuid.New(), "en")

	staffReq := httptest.NewRequest(http.MethodGet, "https://aegrail.com/en/post", nil)
	staffReq.Header.Set("Accept", "text/html")
	staffReq.Header.Set("User-Agent", "Mozilla/5.0 Firefox/140.0")
	staffReq.AddCookie(&http.Cookie{Name: "__Host-pressprout", Value: "tok"})
	recorder.View(staffReq, site, host, "aegrail.com", uuid.New(), "en")

	notFound := httpserver.NewNotFoundRecorder(nil)
	handler := operationsHandler(nil, metricsSources{
		publicOrigin:   "https://aegrail.com",
		environment:    "production",
		analytics:      recorder,
		notFound:       notFound,
		analyticsCache: cache,
	})

	scrape := func() string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("/metrics HTTP %d", rec.Code)
		}
		return rec.Body.String()
	}

	body := scrape()
	wantLines := []string{
		`pressprout_site_info{public_origin="https://aegrail.com",environment="production"} 1`,
		`pressprout_analytics_views_total{kind="article"} 1`,
		`pressprout_analytics_views_total{kind="listing"} 0`,
		`pressprout_analytics_views_by_source_total{source="search"} 1`,
		`pressprout_analytics_excluded_requests_total{reason="staff"} 1`,
		`pressprout_analytics_not_found_total 0`,
		`pressprout_analytics_module_enabled 1`,
		`pressprout_analytics_period_views{window="today"} 14`,
		`pressprout_analytics_period_views{window="7d"} 44`,
		`pressprout_analytics_period_views{window="30d"} 164`,
		`pressprout_analytics_period_article_views{window="30d"} 135`,
		`pressprout_analytics_period_listing_views{window="30d"} 29`,
		`pressprout_analytics_period_entrances{window="today"} 11`,
		`pressprout_analytics_period_entrances{window="7d"} 36`,
		`pressprout_analytics_period_entrances{window="30d"} 136`,
		`pressprout_analytics_period_search_views{window="30d"} 46`,
		`pressprout_analytics_period_social_views{window="30d"} 13`,
		`pressprout_analytics_period_bot_requests{window="30d"} 260`,
		`pressprout_analytics_period_not_found{window="today"} 2`,
		`pressprout_analytics_period_not_found{window="7d"} 7`,
		`pressprout_analytics_period_not_found{window="30d"} 17`,
	}
	for _, want := range wantLines {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("missing metric line %q in:\n%s", want, body)
		}
	}

	// Second scrape within 60s TTL must hit cache without querying store again.
	currentTime = currentTime.Add(30 * time.Second)
	_ = scrape()
	if got := stub.queries.Load(); got != 1 {
		t.Fatalf("expected 1 cached DB query within TTL, got %d", got)
	}

	// Scrape after TTL expiry refreshes from store.
	currentTime = currentTime.Add(31 * time.Second)
	_ = scrape()
	if got := stub.queries.Load(); got != 2 {
		t.Fatalf("expected 2 DB queries after TTL expiry, got %d", got)
	}
}

func TestAnalyticsTopAndProviderMetricsExport(t *testing.T) {
	site, host := uuid.New(), uuid.New()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

	mustMarshal := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	gscReport := provideranalytics.SearchConsoleReport{
		SiteURL:     "https://kahanets.org/",
		Days:        28,
		Clicks:      provideranalytics.MetricComparison{Current: 420},
		Impressions: provideranalytics.MetricComparison{Current: 12500},
		CTR:         provideranalytics.MetricComparison{Current: 3.36},
		Position:    provideranalytics.MetricComparison{Current: 8.4},
		TopQueries: []provideranalytics.TopQueryItem{
			{Query: "графік відключень", Clicks: 150, Impressions: 3200, CTR: 4.69, Position: 3.2},
			{Query: "quoted \"term\"\nwith\\slash", Clicks: 10, Impressions: 200, CTR: 5.0, Position: 11.5},
		},
	}
	bingReport := provideranalytics.BingWebmasterReport{
		SiteURL:      "https://kahanets.org/",
		Clicks:       provideranalytics.MetricComparison{Current: 42},
		Impressions:  provideranalytics.MetricComparison{Current: 980},
		CTR:          provideranalytics.MetricComparison{Current: 4.29},
		Position:     provideranalytics.MetricComparison{Current: 6.1},
		IndexedPages: 84,
		CrawlErrors:  2,
		TopQueries: []provideranalytics.TopQueryItem{
			{Query: "kahanets app", Clicks: 21, Impressions: 310, CTR: 6.77, Position: 2.1},
		},
	}
	ga4Report := provideranalytics.GA4Report{
		PropertyID:     "12345",
		Days:           28,
		Visitors:       provideranalytics.MetricComparison{Current: 2100},
		Sessions:       provideranalytics.MetricComparison{Current: 3400},
		Pageviews:      provideranalytics.MetricComparison{Current: 6800},
		EngagementRate: provideranalytics.MetricComparison{Current: 64.5},
		Channels: []provideranalytics.BreakdownItem{
			{Label: "Organic Search", Value: 1400},
			{Label: "Direct", Value: 1200},
		},
		Locations: []provideranalytics.BreakdownItem{
			{Label: "Ukraine", Value: 1850},
			{Label: "Poland", Value: 140},
		},
	}
	psMobile := provideranalytics.PageSpeedStrategyReport{
		Strategy: "mobile", Performance: 94, Accessibility: 98, BestPractices: 100, SEO: 100,
	}

	stub := &stubAnalyticsMetricsStore{
		enabled: true,
		loc:     time.UTC,
		referrers: []storage.AnalyticsReferrerCount{
			{Host: "google.com", Views: 88},
			{Host: "t.me", Views: 25},
			{Host: "github.com", Views: 14},
		},
		searches: storage.AnalyticsSearchReport{
			Items: []storage.AnalyticsSearchCount{
				{Locale: "uk", Term: "графік світла", Searches: 19, Empty: 4},
				{Locale: "en", Term: "schedule\tnow", Searches: 7, Empty: 0},
			},
		},
		articles: []storage.AnalyticsArticleTotal{
			{ContentID: uuid.New(), Locale: "uk", Path: "/uk/schedule", Title: "Графік \"світла\"", Status: "published", Views: 312},
			// Duplicate sanitized label key must deduplicate instead of emitting invalid Prometheus duplicates.
			{ContentID: uuid.New(), Locale: "uk", Path: "/uk/schedule", Title: "Графік \"світла\"", Status: "published", Views: 8},
		},
		notFoundPaths: []storage.NotFoundHit{
			{Path: "/old-link", Hits: 41},
		},
		consent: storage.ConsentAcceptanceSummary{
			Total: 200, Preferences: 150, Analytics: 130, Marketing: 40,
		},
		providerCache: map[string]storage.AnalyticsProviderCacheEntry{
			"google|search_console|28d": {PayloadJSON: mustMarshal(gscReport)},
			"microsoft|bing|28d":        {PayloadJSON: mustMarshal(bingReport)},
			"google|ga4|28d":            {PayloadJSON: mustMarshal(ga4Report)},
			"google|pagespeed_mobile|default": {
				PayloadJSON: mustMarshal(psMobile),
			},
		},
	}

	cache := newAnalyticsMetricsCache(stub, site, host)
	cache.now = func() time.Time { return now }

	rec := httptest.NewRecorder()
	operationsHandler(nil, metricsSources{
		publicOrigin:   "https://kahanets.org",
		environment:    "production",
		analyticsCache: cache,
	}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics HTTP %d", rec.Code)
	}
	body := rec.Body.String()

	wantLines := []string{
		`pressprout_analytics_top_referrer_views{window="7d",host="google.com",category="search"} 88`,
		`pressprout_analytics_top_referrer_views{window="30d",host="t.me",category="social"} 25`,
		`pressprout_analytics_top_referrer_views{window="30d",host="github.com",category="other"} 14`,
		`pressprout_analytics_top_search_term_searches{window="30d",locale="uk",term="графік світла"} 19`,
		`pressprout_analytics_top_search_term_empty{window="30d",locale="uk",term="графік світла"} 4`,
		`pressprout_analytics_top_search_term_searches{window="30d",locale="en",term="schedule now"} 7`,
		`pressprout_analytics_top_article_views{window="30d",locale="uk",path="/uk/schedule",title="Графік \"світла\""} 320`,
		`pressprout_analytics_top_not_found_hits{path="/old-link"} 41`,
		`pressprout_consent_receipts_sampled{category="total"} 200`,
		`pressprout_consent_receipts_sampled{category="analytics"} 130`,
		`pressprout_search_console_clicks{provider="google",window="28d"} 420`,
		`pressprout_search_console_impressions{provider="google",window="28d"} 12500`,
		`pressprout_search_console_ctr{provider="google",window="28d"} 3.36`,
		`pressprout_search_console_position{provider="google",window="28d"} 8.4`,
		`pressprout_search_console_clicks{provider="bing",window="28d"} 42`,
		`pressprout_search_console_indexed_pages{provider="bing"} 84`,
		`pressprout_search_console_crawl_errors{provider="bing"} 2`,
		`pressprout_search_console_top_query_clicks{provider="google",window="28d",query="графік відключень"} 150`,
		`pressprout_search_console_top_query_clicks{provider="google",window="28d",query="quoted \"term\" with\\slash"} 10`,
		`pressprout_search_console_top_query_impressions{provider="bing",window="28d",query="kahanets app"} 310`,
		`pressprout_ga4_visitors{window="28d"} 2100`,
		`pressprout_ga4_engagement_rate{window="28d"} 64.5`,
		`pressprout_ga4_channel_sessions{window="28d",channel="Organic Search"} 1400`,
		`pressprout_ga4_country_visitors{window="28d",country="Ukraine"} 1850`,
		`pressprout_pagespeed_score{strategy="mobile",category="performance"} 94`,
	}
	for _, want := range wantLines {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("missing metric line %q in:\n%s", want, body)
		}
	}

	// Ensure UTF-8 Cyrillic was never Go-%q escaped to \uXXXX and NaN/Inf clamp cleanly.
	if strings.Contains(body, `\u04`) {
		t.Fatalf("Prometheus labels must keep UTF-8 literal, found \\u escape in:\n%s", body)
	}
	if promFloat(math.NaN()) != "0" || promFloat(math.Inf(1)) != "0" {
		t.Fatalf("promFloat did not clamp NaN/Inf to 0")
	}
}
