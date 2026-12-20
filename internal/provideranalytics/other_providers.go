package provideranalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const defaultMetaGraphBase = "https://graph.facebook.com/v21.0"

func (e Endpoints) metaGraphBase() string {
	if e.MetaGraphBase != "" {
		return strings.TrimRight(e.MetaGraphBase, "/")
	}
	return defaultMetaGraphBase
}

// FetchMetaStats fetches Meta Pixel stats and optional Ad Account insights via Meta Graph API.
func (s *Service) FetchMetaStats(ctx context.Context, accessToken, pixelID, adAccountID string, days int) (*ExternalLiveStats, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, errors.New("Meta Graph API access token is required")
	}
	if days < 1 || days > 90 {
		days = 28
	}
	out := &ExternalLiveStats{
		Source:    "Meta Graph API",
		FetchedAt: time.Now().UTC(),
	}

	if adAccountID = strings.TrimSpace(adAccountID); adAccountID != "" {
		if !strings.HasPrefix(adAccountID, "act_") {
			adAccountID = "act_" + adAccountID
		}
		preset := "last_28d"
		if days <= 7 {
			preset = "last_7d"
		} else if days >= 90 {
			preset = "last_90d"
		}
		endpoint := fmt.Sprintf("%s/%s/insights?fields=impressions,reach,clicks,ctr,spend,cpm&date_preset=%s&access_token=%s",
			s.endpoints.metaGraphBase(), url.PathEscape(adAccountID), preset, url.QueryEscape(accessToken))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data []struct {
				Impressions string `json:"impressions"`
				Reach       string `json:"reach"`
				Clicks      string `json:"clicks"`
				CTR         string `json:"ctr"`
				Spend       string `json:"spend"`
				CPM         string `json:"cpm"`
			} `json:"data"`
		}
		if err := s.doJSON(req, &resp); err != nil {
			return nil, err
		}
		if len(resp.Data) > 0 {
			d := resp.Data[0]
			out.Metrics = append(out.Metrics,
				NamedStat{Key: "impressions", Label: "Ad impressions", Value: d.Impressions},
				NamedStat{Key: "reach", Label: "Reach", Value: d.Reach},
				NamedStat{Key: "clicks", Label: "Ad clicks", Value: d.Clicks},
				NamedStat{Key: "ctr", Label: "CTR", Value: d.CTR + "%"},
				NamedStat{Key: "spend", Label: "Spend", Value: d.Spend},
			)
		}
	}

	if pixelID = strings.TrimSpace(pixelID); pixelID != "" {
		start := time.Now().UTC().AddDate(0, 0, -days).Unix()
		endpoint := fmt.Sprintf("%s/%s/stats?aggregation=event&start_time=%d&access_token=%s",
			s.endpoints.metaGraphBase(), url.PathEscape(pixelID), start, url.QueryEscape(accessToken))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err == nil {
			var resp struct {
				Data []struct {
					Data []struct {
						Value string  `json:"value"`
						Count float64 `json:"count"`
					} `json:"data"`
				} `json:"data"`
			}
			if err := s.doJSON(req, &resp); err == nil {
				counts := map[string]float64{}
				var total float64
				for _, bucket := range resp.Data {
					for _, item := range bucket.Data {
						counts[item.Value] += item.Count
						total += item.Count
					}
				}
				if total > 0 {
					out.Metrics = append(out.Metrics, NamedStat{
						Key:   "pixel_events",
						Label: "Pixel events",
						Value: fmt.Sprintf("%.0f", total),
					})
					for name, c := range counts {
						out.Breakdowns = append(out.Breakdowns, BreakdownItem{
							Label: name,
							Value: c,
							Share: safeDiv(c, total) * 100,
						})
					}
				}
			}
		}
	}
	return out, nil
}

// FetchPlausibleStats fetches Plausible Stats API v1 aggregate, timeseries, and top pages.
func (s *Service) FetchPlausibleStats(ctx context.Context, apiKey, domain, apiHost string, days int) (*ExternalLiveStats, error) {
	return s.fetchPlausibleStats(ctx, apiKey, domain, apiHost, days, time.Now().UTC())
}

func (s *Service) fetchPlausibleStats(ctx context.Context, apiKey, domain, apiHost string, days int, today time.Time) (*ExternalLiveStats, error) {
	apiKey = strings.TrimSpace(apiKey)
	domain = strings.TrimSpace(domain)
	if apiKey == "" || domain == "" {
		return nil, errors.New("Plausible API key and domain are required")
	}
	base := strings.TrimRight(strings.TrimSpace(apiHost), "/")
	if base == "" {
		base = "https://plausible.io"
	}
	if !validAPIHost(base) {
		return nil, storage.ErrInvalid
	}
	if today.IsZero() || (days != 7 && days != 28 && days != 90) {
		return nil, storage.ErrInvalid
	}
	dates := today.AddDate(0, 0, 1-days).Format(time.DateOnly) + "," + today.Format(time.DateOnly)
	query := url.Values{"site_id": {domain}, "period": {"custom"}, "date": {dates}}.Encode()
	aggURL := base + "/api/v1/stats/aggregate?" + query + "&metrics=visitors,pageviews,bounce_rate,visit_duration&compare=previous_period"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, aggURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	var agg struct {
		Results map[string]struct {
			Value  float64  `json:"value"`
			Change *float64 `json:"change"`
		} `json:"results"`
	}
	if err := s.doJSON(req, &agg); err != nil {
		return nil, err
	}

	out := &ExternalLiveStats{
		Source:    "Plausible Stats API",
		FetchedAt: time.Now().UTC(),
		Metrics: []NamedStat{
			{Key: "visitors", Label: "Visitors", Value: fmt.Sprintf("%.0f", agg.Results["visitors"].Value), Change: agg.Results["visitors"].Change},
			{Key: "pageviews", Label: "Pageviews", Value: fmt.Sprintf("%.0f", agg.Results["pageviews"].Value), Change: agg.Results["pageviews"].Change},
			{Key: "bounce_rate", Label: "Bounce rate", Value: fmt.Sprintf("%.1f%%", agg.Results["bounce_rate"].Value), Change: agg.Results["bounce_rate"].Change},
			{Key: "visit_duration", Label: "Visit duration", Value: fmt.Sprintf("%.0fs", agg.Results["visit_duration"].Value), Change: agg.Results["visit_duration"].Change},
		},
	}

	// Timeseries
	tsURL := base + "/api/v1/stats/timeseries?" + query + "&metrics=visitors,pageviews"
	if tsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, tsURL, nil); err == nil {
		tsReq.Header.Set("Authorization", "Bearer "+apiKey)
		var ts struct {
			Results []struct {
				Date      string  `json:"date"`
				Visitors  float64 `json:"visitors"`
				Pageviews float64 `json:"pageviews"`
			} `json:"results"`
		}
		if s.doJSON(tsReq, &ts) == nil {
			for _, r := range ts.Results {
				out.Series = append(out.Series, TimeSeriesPoint{Date: r.Date, Value: r.Visitors, Secondary: r.Pageviews})
			}
		}
	}

	// Top pages
	pgURL := base + "/api/v1/stats/breakdown?" + query + "&property=event:page&metrics=visitors,pageviews&limit=10"
	if pgReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pgURL, nil); err == nil {
		pgReq.Header.Set("Authorization", "Bearer "+apiKey)
		var pg struct {
			Results []struct {
				Page      string  `json:"page"`
				Visitors  float64 `json:"visitors"`
				Pageviews float64 `json:"pageviews"`
			} `json:"results"`
		}
		if s.doJSON(pgReq, &pg) == nil {
			for _, r := range pg.Results {
				out.TopPages = append(out.TopPages, TopPageItem{Path: r.Page, Users: r.Visitors, Views: r.Pageviews})
			}
		}
	}
	return out, nil
}

// FetchMatomoStats fetches visits summary and top pages from a Matomo instance Reporting API.
func (s *Service) FetchMatomoStats(ctx context.Context, tokenAuth, siteID, baseURL string, days int) (*ExternalLiveStats, error) {
	tokenAuth = strings.TrimSpace(tokenAuth)
	siteID = strings.TrimSpace(siteID)
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if tokenAuth == "" || siteID == "" || base == "" {
		return nil, errors.New("Matomo base URL, site ID, and API token are required")
	}
	if !validAPIHost(base) {
		return nil, storage.ErrInvalid
	}
	if days < 1 || days > 90 {
		days = 28
	}
	form := url.Values{}
	form.Set("module", "API")
	form.Set("method", "VisitsSummary.get")
	form.Set("idSite", siteID)
	form.Set("period", "range")
	form.Set("date", fmt.Sprintf("last%d", days))
	form.Set("format", "JSON")
	form.Set("token_auth", tokenAuth)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/index.php", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var sum map[string]any
	if err := s.doJSON(req, &sum); err != nil {
		return nil, err
	}
	return &ExternalLiveStats{
		Source:    "Matomo Reporting API",
		FetchedAt: time.Now().UTC(),
		Metrics: []NamedStat{
			{Key: "visits", Label: "Visits", Value: fmt.Sprintf("%.0f", anyFloat(sum["nb_visits"]))},
			{Key: "unique_visitors", Label: "Unique visitors", Value: fmt.Sprintf("%.0f", anyFloat(sum["nb_uniq_visitors"]))},
			{Key: "actions", Label: "Actions", Value: fmt.Sprintf("%.0f", anyFloat(sum["nb_actions"]))},
			{Key: "bounce_rate", Label: "Bounce rate", Value: anyString(sum["bounce_rate"])},
			{Key: "avg_time", Label: "Avg time on site", Value: fmt.Sprintf("%.0fs", anyFloat(sum["avg_time_on_site"]))},
		},
	}, nil
}

// FetchUmamiStats fetches website stats from Umami Cloud or self-hosted Umami API.
func (s *Service) FetchUmamiStats(ctx context.Context, apiToken, websiteID, apiHost string, days int) (*ExternalLiveStats, error) {
	apiToken = strings.TrimSpace(apiToken)
	websiteID = strings.TrimSpace(websiteID)
	if apiToken == "" || websiteID == "" {
		return nil, errors.New("Umami API token and website ID are required")
	}
	base := strings.TrimRight(strings.TrimSpace(apiHost), "/")
	if base == "" {
		base = "https://api.umami.is/v1"
	}
	if !validAPIHost(base) {
		return nil, storage.ErrInvalid
	}
	if days < 1 || days > 90 {
		days = 28
	}
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -days)
	endpoint := fmt.Sprintf("%s/websites/%s/stats?startAt=%d&endAt=%d",
		base, url.PathEscape(websiteID), start.UnixMilli(), end.UnixMilli())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-umami-api-key", apiToken)
	req.Header.Set("Authorization", "Bearer "+apiToken)
	var raw map[string]json.RawMessage
	if err := s.doJSON(req, &raw); err != nil {
		return nil, err
	}
	statVal := func(key string) float64 {
		b, ok := raw[key]
		if !ok {
			return 0
		}
		var obj struct {
			Value float64 `json:"value"`
		}
		if json.Unmarshal(b, &obj) == nil && obj.Value != 0 {
			return obj.Value
		}
		var n float64
		_ = json.Unmarshal(b, &n)
		return n
	}
	return &ExternalLiveStats{
		Source:    "Umami API",
		FetchedAt: time.Now().UTC(),
		Metrics: []NamedStat{
			{Key: "visitors", Label: "Visitors", Value: fmt.Sprintf("%.0f", statVal("visitors"))},
			{Key: "pageviews", Label: "Pageviews", Value: fmt.Sprintf("%.0f", statVal("pageviews"))},
			{Key: "visits", Label: "Visits", Value: fmt.Sprintf("%.0f", statVal("visits"))},
			{Key: "bounces", Label: "Bounces", Value: fmt.Sprintf("%.0f", statVal("bounces"))},
		},
	}, nil
}

// providerReferrerDomains maps each provider hub to referrer host suffixes in first-party analytics.
var providerReferrerDomains = map[string][]string{
	ProviderGoogle:    {"google.", "news.google.", "youtube.com", "youtu.be"},
	ProviderMicrosoft: {"bing.com", "msn.com", "duckduckgo.com", "copilot.microsoft.com"},
	ProviderMeta:      {"facebook.com", "fb.com", "instagram.com", "threads.net", "messenger.com"},
	ProviderLinkedIn:  {"linkedin.com", "lnkd.in"},
	ProviderTikTok:    {"tiktok.com"},
	ProviderPinterest: {"pinterest."},
	ProviderX:         {"t.co", "x.com", "twitter.com"},
	ProviderReddit:    {"reddit.com", "redd.it"},
	ProviderSnapchat:  {"snapchat.com"},
}

func hostMatchesProvider(host, provider string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	patterns := providerReferrerDomains[provider]
	for _, p := range patterns {
		if strings.HasSuffix(p, ".") {
			if strings.Contains(host, p) {
				return true
			}
		} else if host == p || strings.HasSuffix(host, "."+p) {
			return true
		}
	}
	return false
}

func providerConsentCategory(provider string) string {
	switch provider {
	case ProviderMeta, ProviderLinkedIn, ProviderTikTok, ProviderPinterest, ProviderX, ProviderReddit, ProviderSnapchat:
		return "marketing"
	default:
		return "analytics"
	}
}
