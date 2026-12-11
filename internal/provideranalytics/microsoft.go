package provideranalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultClarityBase = "https://www.clarity.ms/export-data/api/v1/project-live-insights"
	defaultBingBase    = "https://ssl.bing.com/webmaster/api.svc/json"
)

func (e Endpoints) clarityBase() string {
	if e.ClarityBase != "" {
		return e.ClarityBase
	}
	return defaultClarityBase
}

func (e Endpoints) bingBase() string {
	if e.BingBase != "" {
		return strings.TrimRight(e.BingBase, "/")
	}
	return defaultBingBase
}

type clarityMetricBlock struct {
	MetricName  string                   `json:"metricName"`
	Information []map[string]any         `json:"information"`
}

func anyFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		return parseFloat(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	default:
		return 0
	}
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	default:
		return ""
	}
}

// FetchClarityReport fetches Microsoft Clarity Live Insights via the Clarity Data Export API.
// Clarity limits projects to 10 API calls per day, so callers should cache aggressively (e.g. 6h).
func (s *Service) FetchClarityReport(ctx context.Context, apiToken, projectID string, days int) (*ClarityReport, error) {
	apiToken = strings.TrimSpace(apiToken)
	if apiToken == "" {
		return nil, errors.New("Microsoft Clarity API token is required")
	}
	if days < 1 || days > 3 {
		days = 3
	}
	u, err := url.Parse(s.endpoints.clarityBase())
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("numOfDays", strconv.Itoa(days))
	q.Set("dimension1", "Device")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	var blocks []clarityMetricBlock
	if err := s.doJSON(req, &blocks); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	rep := &ClarityReport{
		ProjectID: projectID,
		Days:      days,
		FetchedAt: now,
		ExpiresAt: now.Add(6 * time.Hour),
	}

	uxDefs := map[string]string{
		"DeadClickCount":  "Dead clicks",
		"RageClickCount":  "Rage clicks",
		"QuickbackClick":  "Quick backs",
		"ExcessiveScroll": "Excessive scrolling",
		"ScriptErrorCount": "JavaScript errors",
		"ErrorClickCount": "Error clicks",
	}
	uxTotals := map[string]struct{ count, pctSum float64; n int }{}

	for _, b := range blocks {
		switch b.MetricName {
		case "Traffic":
			var devTotal float64
			for _, row := range b.Information {
				sess := anyFloat(row["totalSessionCount"])
				users := anyFloat(row["distinctUserCount"])
				pps := anyFloat(row["pagesPerSessionPercentage"])
				rep.Sessions += sess
				rep.DistinctUsers += users
				if pps > 0 && sess > 0 {
					rep.PagesPerSession += pps * sess
				}
				if dev := anyString(row["Device"]); dev != "" {
					devTotal += sess
					rep.Devices = append(rep.Devices, BreakdownItem{Label: dev, Value: sess, Secondary: users})
				}
			}
			if rep.Sessions > 0 {
				rep.PagesPerSession /= rep.Sessions
			}
			for i := range rep.Devices {
				rep.Devices[i].Share = safeDiv(rep.Devices[i].Value, devTotal) * 100
			}
		case "EngagementTime":
			var count float64
			for _, row := range b.Information {
				rep.TotalTimeSec += anyFloat(row["totalTime"])
				rep.ActiveTimeSec += anyFloat(row["activeTime"])
				count++
			}
			if count > 0 {
				rep.TotalTimeSec /= count
				rep.ActiveTimeSec /= count
			}
		case "ScrollDepth":
			var sum, n float64
			for _, row := range b.Information {
				if v := anyFloat(row["averageScrollDepth"]); v > 0 {
					sum += v
					n++
				}
			}
			if n > 0 {
				rep.AvgScrollDepth = sum / n
			}
		case "PopularPages":
			for _, row := range b.Information {
				uStr := anyString(row["url"])
				if uStr == "" {
					continue
				}
				rep.TopPages = append(rep.TopPages, TopPageItem{
					Path:  uStr,
					Views: anyFloat(row["visitsCount"]),
				})
			}
		case "ReferrerUrl":
			rep.Referrers = parseClarityList(b.Information, "name", "sessionsCount")
		case "Country":
			rep.Countries = parseClarityList(b.Information, "name", "sessionsCount")
		case "Browser":
			rep.Browsers = parseClarityList(b.Information, "name", "sessionsCount")
		case "OS":
			rep.OperatingSystems = parseClarityList(b.Information, "name", "sessionsCount")
		default:
			if _, ok := uxDefs[b.MetricName]; ok {
				acc := uxTotals[b.MetricName]
				for _, row := range b.Information {
					acc.count += anyFloat(row["subTotal"])
					acc.pctSum += anyFloat(row["sessionsWithMetricPercentage"])
					acc.n++
				}
				uxTotals[b.MetricName] = acc
			}
		}
	}

	uxOrder := []string{"DeadClickCount", "RageClickCount", "QuickbackClick", "ExcessiveScroll", "ScriptErrorCount", "ErrorClickCount"}
	for _, k := range uxOrder {
		if acc, ok := uxTotals[k]; ok {
			rate := 0.0
			if acc.n > 0 {
				rate = acc.pctSum / float64(acc.n)
			}
			rep.UXSignals = append(rep.UXSignals, ClarityUXSignal{
				Key:         k,
				Label:       uxDefs[k],
				Count:       acc.count,
				SessionRate: rate,
			})
		}
	}
	return rep, nil
}

func parseClarityList(rows []map[string]any, labelKey, countKey string) []BreakdownItem {
	var total float64
	out := make([]BreakdownItem, 0, len(rows))
	for _, r := range rows {
		label := anyString(r[labelKey])
		if label == "" {
			continue
		}
		v := anyFloat(r[countKey])
		total += v
		out = append(out, BreakdownItem{Label: label, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value > out[j].Value })
	if len(out) > 10 {
		out = out[:10]
	}
	for i := range out {
		out[i].Share = safeDiv(out[i].Value, total) * 100
	}
	return out
}

var bingDatePattern = regexp.MustCompile(`/Date\((\d+)`)

func parseBingDate(raw string) time.Time {
	if m := bingDatePattern.FindStringSubmatch(raw); len(m) == 2 {
		if ms, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return time.UnixMilli(ms).UTC()
		}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

// FetchBingWebmasterReport fetches search impressions, clicks, queries, pages, and crawl stats
// from the Bing Webmaster Tools JSON API.
func (s *Service) FetchBingWebmasterReport(ctx context.Context, apiKey, siteURL string, days int) (*BingWebmasterReport, error) {
	apiKey = strings.TrimSpace(apiKey)
	siteURL = strings.TrimSpace(siteURL)
	if apiKey == "" || siteURL == "" {
		return nil, errors.New("Bing Webmaster API key and site URL are required")
	}
	if days < 1 || days > 90 {
		days = 28
	}

	var trafficResp struct {
		D []struct {
			Date        string  `json:"Date"`
			Clicks      float64 `json:"Clicks"`
			Impressions float64 `json:"Impressions"`
		} `json:"d"`
	}
	if err := s.callBing(ctx, "GetRankAndTrafficStats", apiKey, siteURL, &trafficResp); err != nil {
		return nil, err
	}

	var queryResp struct {
		D []struct {
			Query              string  `json:"Query"`
			Clicks             float64 `json:"Clicks"`
			Impressions        float64 `json:"Impressions"`
			AvgClickPosition   float64 `json:"AvgClickPosition"`
			AvgImpressionPos   float64 `json:"AvgImpressionPosition"`
		} `json:"d"`
	}
	_ = s.callBing(ctx, "GetQueryStats", apiKey, siteURL, &queryResp)

	var pageResp struct {
		D []struct {
			Query            string  `json:"Query"` // Bing uses Query field for URL in GetPageStats
			Clicks           float64 `json:"Clicks"`
			Impressions      float64 `json:"Impressions"`
			AvgImpressionPos float64 `json:"AvgImpressionPosition"`
		} `json:"d"`
	}
	_ = s.callBing(ctx, "GetPageStats", apiKey, siteURL, &pageResp)

	var crawlResp struct {
		D []struct {
			CrawlErrors int64 `json:"CrawlErrors"`
			InIndex     int64 `json:"InIndex"`
		} `json:"d"`
	}
	_ = s.callBing(ctx, "GetCrawlStats", apiKey, siteURL, &crawlResp)

	type dayRow struct {
		date        time.Time
		impr, click float64
	}
	var allDays []dayRow
	for _, r := range trafficResp.D {
		t := parseBingDate(r.Date)
		if t.IsZero() {
			continue
		}
		allDays = append(allDays, dayRow{t, r.Impressions, r.Clicks})
	}
	sort.Slice(allDays, func(i, j int) bool { return allDays[i].date.Before(allDays[j].date) })

	cutoffCur := time.Now().UTC().AddDate(0, 0, -days)
	cutoffPrev := cutoffCur.AddDate(0, 0, -days)
	var curSlice, prevSlice []dayRow
	var curClicks, curImpr, prevClicks, prevImpr float64
	for _, d := range allDays {
		if !d.date.Before(cutoffCur) {
			curSlice = append(curSlice, d)
			curClicks += d.click
			curImpr += d.impr
		} else if !d.date.Before(cutoffPrev) {
			prevSlice = append(prevSlice, d)
			prevClicks += d.click
			prevImpr += d.impr
		}
	}

	series := make([]TimeSeriesPoint, 0, len(curSlice))
	for i, d := range curSlice {
		var prevImprVal, prevClickVal float64
		if i < len(prevSlice) {
			prevImprVal = prevSlice[i].impr
			prevClickVal = prevSlice[i].click
		}
		series = append(series, TimeSeriesPoint{
			Date:           d.date.Format("2006-01-02"),
			Value:          d.impr,
			PreviousValue:  prevImprVal,
			Secondary:      d.click,
			PreviousSecond: prevClickVal,
		})
	}

	rep := &BingWebmasterReport{
		SiteURL:     siteURL,
		Clicks:      makeComparison(curClicks, prevClicks),
		Impressions: makeComparison(curImpr, prevImpr),
		CTR:         makeComparison(safeDiv(curClicks, curImpr)*100, safeDiv(prevClicks, prevImpr)*100),
		Series:      series,
		FetchedAt:   time.Now().UTC(),
	}

	// Aggregate query stats across dates
	qAgg := map[string]*TopQueryItem{}
	for _, q := range queryResp.D {
		if q.Query == "" {
			continue
		}
		item, ok := qAgg[q.Query]
		if !ok {
			item = &TopQueryItem{Query: q.Query}
			qAgg[q.Query] = item
		}
		item.Clicks += q.Clicks
		item.Impressions += q.Impressions
		if q.AvgImpressionPos > 0 {
			item.Position = q.AvgImpressionPos
		}
	}
	for _, item := range qAgg {
		item.CTR = safeDiv(item.Clicks, item.Impressions) * 100
		rep.TopQueries = append(rep.TopQueries, *item)
	}
	sort.Slice(rep.TopQueries, func(i, j int) bool {
		if rep.TopQueries[i].Clicks != rep.TopQueries[j].Clicks {
			return rep.TopQueries[i].Clicks > rep.TopQueries[j].Clicks
		}
		return rep.TopQueries[i].Impressions > rep.TopQueries[j].Impressions
	})
	if len(rep.TopQueries) > 20 {
		rep.TopQueries = rep.TopQueries[:20]
	}

	pAgg := map[string]*TopPageItem{}
	for _, p := range pageResp.D {
		if p.Query == "" {
			continue
		}
		item, ok := pAgg[p.Query]
		if !ok {
			item = &TopPageItem{Path: p.Query}
			pAgg[p.Query] = item
		}
		item.Clicks += p.Clicks
		item.Impressions += p.Impressions
		if p.AvgImpressionPos > 0 {
			item.Position = p.AvgImpressionPos
		}
	}
	for _, item := range pAgg {
		item.CTR = safeDiv(item.Clicks, item.Impressions) * 100
		rep.TopPages = append(rep.TopPages, *item)
	}
	sort.Slice(rep.TopPages, func(i, j int) bool { return rep.TopPages[i].Clicks > rep.TopPages[j].Clicks })
	if len(rep.TopPages) > 20 {
		rep.TopPages = rep.TopPages[:20]
	}

	if len(crawlResp.D) > 0 {
		latest := crawlResp.D[len(crawlResp.D)-1]
		rep.CrawlErrors = latest.CrawlErrors
		rep.IndexedPages = latest.InIndex
	}
	return rep, nil
}

func (s *Service) callBing(ctx context.Context, method, apiKey, siteURL string, out any) error {
	endpoint := fmt.Sprintf("%s/%s?apikey=%s&siteUrl=%s",
		s.endpoints.bingBase(), method, url.QueryEscape(apiKey), url.QueryEscape(siteURL))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	return s.doJSON(req, out)
}
