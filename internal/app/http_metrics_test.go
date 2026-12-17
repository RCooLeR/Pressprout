package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/analytics"
	"github.com/RCooLeR/Pressprout/internal/httpserver"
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
	enabled  bool
	loc      *time.Location
	days     []storage.AnalyticsDayTotals
	notFound map[int64]int64
	queries  atomic.Int32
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
