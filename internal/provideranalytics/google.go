package provideranalytics

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/RCooLeR/Pressprout/internal/outboundhttp"
)

const (
	defaultGoogleAuthBase    = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultGoogleTokenURL    = "https://oauth2.googleapis.com/token"
	defaultGoogleUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"
	defaultGA4DataBase       = "https://analyticsdata.googleapis.com/v1beta"
	defaultGA4AdminBase      = "https://analyticsadmin.googleapis.com/v1beta"
	defaultSearchConsoleBase = "https://www.googleapis.com/webmasters/v3"
	defaultPageSpeedBase     = "https://www.googleapis.com/pagespeedonline/v5/runPagespeed"
	googleAnalyticsScope     = "https://www.googleapis.com/auth/analytics.readonly"
	googleWebmastersScope    = "https://www.googleapis.com/auth/webmasters.readonly"
	googleUserInfoEmailScope = "https://www.googleapis.com/auth/userinfo.email"
	maxProviderResponseBytes = 4 << 20
)

// Endpoints allows overriding upstream URLs in unit tests.
type Endpoints struct {
	GoogleTokenURL    string
	GoogleUserInfoURL string
	GA4DataBase       string
	GA4AdminBase      string
	SearchConsoleBase string
	PageSpeedBase     string
	ClarityBase       string
	BingBase          string
	MetaGraphBase     string
}

func (e Endpoints) googleTokenURL() string {
	if e.GoogleTokenURL != "" {
		return e.GoogleTokenURL
	}
	return defaultGoogleTokenURL
}
func (e Endpoints) googleUserInfoURL() string {
	if e.GoogleUserInfoURL != "" {
		return e.GoogleUserInfoURL
	}
	return defaultGoogleUserInfoURL
}
func (e Endpoints) ga4DataBase() string {
	if e.GA4DataBase != "" {
		return strings.TrimRight(e.GA4DataBase, "/")
	}
	return defaultGA4DataBase
}
func (e Endpoints) ga4AdminBase() string {
	if e.GA4AdminBase != "" {
		return strings.TrimRight(e.GA4AdminBase, "/")
	}
	return defaultGA4AdminBase
}
func (e Endpoints) searchConsoleBase() string {
	if e.SearchConsoleBase != "" {
		return strings.TrimRight(e.SearchConsoleBase, "/")
	}
	return defaultSearchConsoleBase
}
func (e Endpoints) pageSpeedBase() string {
	if e.PageSpeedBase != "" {
		return e.PageSpeedBase
	}
	return defaultPageSpeedBase
}

// GoogleAuthURL builds the Google OAuth 2.0 consent redirect URL.
func GoogleAuthURL(clientID, redirectURI, state string) string {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("include_granted_scopes", "true")
	q.Set("scope", strings.Join([]string{googleAnalyticsScope, googleWebmastersScope, googleUserInfoEmailScope}, " "))
	q.Set("state", state)
	return defaultGoogleAuthBase + "?" + q.Encode()
}

type googleTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// ExchangeGoogleCode exchanges an OAuth authorization code for tokens and returns the user's email if available.
func (s *Service) ExchangeGoogleCode(ctx context.Context, clientID, clientSecret, code, redirectURI string) (accessToken, refreshToken string, expiry time.Time, email string, err error) {
	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoints.googleTokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", time.Time{}, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok googleTokenResponse
	if err := s.doJSON(req, &tok); err != nil {
		return "", "", time.Time{}, "", err
	}
	if tok.AccessToken == "" {
		return "", "", time.Time{}, "", fmt.Errorf("google token exchange failed: %s %s", tok.Error, tok.ErrorDesc)
	}
	exp := time.Now().UTC().Add(time.Duration(max(tok.ExpiresIn-60, 60)) * time.Second)
	email, _ = s.fetchGoogleUserEmail(ctx, tok.AccessToken)
	return tok.AccessToken, tok.RefreshToken, exp, email, nil
}

// RefreshGoogleToken refreshes an expired OAuth access token using a stored refresh token.
func (s *Service) RefreshGoogleToken(ctx context.Context, clientID, clientSecret, refreshToken string) (string, time.Time, error) {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoints.googleTokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok googleTokenResponse
	if err := s.doJSON(req, &tok); err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("google token refresh failed: %s %s", tok.Error, tok.ErrorDesc)
	}
	exp := time.Now().UTC().Add(time.Duration(max(tok.ExpiresIn-60, 60)) * time.Second)
	return tok.AccessToken, exp, nil
}

func (s *Service) fetchGoogleUserEmail(ctx context.Context, accessToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.googleUserInfoURL(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	var out struct {
		Email string `json:"email"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return "", err
	}
	return out.Email, nil
}

type googleServiceAccountKey struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// ValidateServiceAccountJSON verifies that raw JSON is a valid Google service account credential.
func ValidateServiceAccountJSON(raw string) (string, error) {
	var key googleServiceAccountKey
	if err := json.Unmarshal([]byte(raw), &key); err != nil {
		return "", fmt.Errorf("invalid service account JSON: %w", err)
	}
	if strings.TrimSpace(key.ClientEmail) == "" || strings.TrimSpace(key.PrivateKey) == "" {
		return "", errors.New("service account JSON must include client_email and private_key")
	}
	if _, err := parseRSAPrivateKey(key.PrivateKey); err != nil {
		return "", fmt.Errorf("invalid service account private_key: %w", err)
	}
	return key.ClientEmail, nil
}

func parseRSAPrivateKey(pemText string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, errors.New("missing PEM block")
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rsaKey, ok := parsed.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("private key is not RSA")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

// ServiceAccountToken mints a short-lived Google OAuth 2.0 access token via RS256 JWT assertion.
func (s *Service) ServiceAccountToken(ctx context.Context, rawJSON string, scopes []string) (string, time.Time, error) {
	var key googleServiceAccountKey
	if err := json.Unmarshal([]byte(rawJSON), &key); err != nil {
		return "", time.Time{}, fmt.Errorf("invalid service account JSON: %w", err)
	}
	priv, err := parseRSAPrivateKey(key.PrivateKey)
	if err != nil {
		return "", time.Time{}, err
	}
	tokenURI := key.TokenURI
	if s.endpoints.GoogleTokenURL != "" {
		tokenURI = s.endpoints.GoogleTokenURL
	} else if tokenURI == "" {
		tokenURI = defaultGoogleTokenURL
	}
	now := time.Now().UTC()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss":   key.ClientEmail,
		"scope": strings.Join(scopes, " "),
		"aud":   tokenURI,
		"iat":   now.Unix(),
		"exp":   now.Add(55 * time.Minute).Unix(),
	})
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		return "", time.Time{}, err
	}
	assertion := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok googleTokenResponse
	if err := s.doJSON(req, &tok); err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("service account token failed: %s %s", tok.Error, tok.ErrorDesc)
	}
	exp := time.Now().UTC().Add(time.Duration(max(tok.ExpiresIn-60, 60)) * time.Second)
	return tok.AccessToken, exp, nil
}

// ListGA4Properties discovers GA4 properties accessible with the current Google token.
func (s *Service) ListGA4Properties(ctx context.Context, accessToken string) ([]DiscoveredGoogleProperty, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.ga4AdminBase()+"/accountSummaries?pageSize=200", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	var out struct {
		AccountSummaries []struct {
			DisplayName       string `json:"displayName"`
			PropertySummaries []struct {
				Property    string `json:"property"`
				DisplayName string `json:"displayName"`
			} `json:"propertySummaries"`
		} `json:"accountSummaries"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return nil, err
	}
	var props []DiscoveredGoogleProperty
	for _, acc := range out.AccountSummaries {
		for _, p := range acc.PropertySummaries {
			id := strings.TrimPrefix(p.Property, "properties/")
			if id == "" {
				continue
			}
			props = append(props, DiscoveredGoogleProperty{
				PropertyID:  id,
				DisplayName: p.DisplayName,
				AccountName: acc.DisplayName,
			})
		}
	}
	return props, nil
}

// ListSearchConsoleSites discovers verified sites in Google Search Console.
func (s *Service) ListSearchConsoleSites(ctx context.Context, accessToken string) ([]DiscoveredSearchSite, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoints.searchConsoleBase()+"/sites", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	var out struct {
		SiteEntry []struct {
			SiteURL         string `json:"siteUrl"`
			PermissionLevel string `json:"permissionLevel"`
		} `json:"siteEntry"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return nil, err
	}
	sites := make([]DiscoveredSearchSite, 0, len(out.SiteEntry))
	for _, item := range out.SiteEntry {
		if item.SiteURL == "" {
			continue
		}
		sites = append(sites, DiscoveredSearchSite{
			SiteURL:         item.SiteURL,
			PermissionLevel: item.PermissionLevel,
		})
	}
	return sites, nil
}

type ga4RunReportResponse struct {
	Rows []struct {
		DimensionValues []struct {
			Value string `json:"value"`
		} `json:"dimensionValues"`
		MetricValues []struct {
			Value string `json:"value"`
		} `json:"metricValues"`
	} `json:"rows"`
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// FetchGA4Report runs batched GA4 Data API queries covering Site Kit–style key metrics,
// time series, channel/location/device breakdowns, top pages, and new/returning groups.
func (s *Service) FetchGA4Report(ctx context.Context, accessToken, propertyID, propertyName string, days int) (*GA4Report, error) {
	propertyID = strings.TrimPrefix(strings.TrimSpace(propertyID), "properties/")
	if propertyID == "" {
		return nil, errors.New("GA4 property ID is required")
	}
	if days < 1 || days > 365 {
		days = 28
	}
	now := time.Now().UTC()
	curEnd := now.AddDate(0, 0, -1)
	curStart := curEnd.AddDate(0, 0, -(days - 1))
	prevEnd := curStart.AddDate(0, 0, -1)
	prevStart := prevEnd.AddDate(0, 0, -(days - 1))
	dateRanges := []map[string]string{
		{"startDate": curStart.Format("2006-01-02"), "endDate": curEnd.Format("2006-01-02")},
		{"startDate": prevStart.Format("2006-01-02"), "endDate": prevEnd.Format("2006-01-02")},
	}
	curOnly := dateRanges[:1]

	// Batch 1 (up to 5 reports per GA4 batchRunReports call):
	// 0: Totals (cur + prev)
	// 1: Daily time series (cur + prev)
	// 2: Channels (cur)
	// 3: Countries (cur)
	// 4: Devices (cur)
	batch1 := map[string]any{
		"requests": []map[string]any{
			{
				"dateRanges": dateRanges,
				"metrics": []map[string]string{
					{"name": "activeUsers"},
					{"name": "newUsers"},
					{"name": "sessions"},
					{"name": "screenPageViews"},
					{"name": "engagementRate"},
					{"name": "averageSessionDuration"},
					{"name": "keyEvents"},
				},
			},
			{
				"dateRanges": dateRanges,
				"dimensions": []map[string]string{{"name": "date"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}, {"name": "screenPageViews"}},
				"orderBys":   []map[string]any{{"dimension": map[string]string{"dimensionName": "date"}}},
			},
			{
				"dateRanges": curOnly,
				"dimensions": []map[string]string{{"name": "sessionDefaultChannelGroup"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}, {"name": "engagedSessions"}, {"name": "keyEvents"}},
				"orderBys":   []map[string]any{{"metric": map[string]string{"metricName": "activeUsers"}, "desc": true}},
			},
			{
				"dateRanges": curOnly,
				"dimensions": []map[string]string{{"name": "country"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}},
				"orderBys":   []map[string]any{{"metric": map[string]string{"metricName": "activeUsers"}, "desc": true}},
				"limit":      8,
			},
			{
				"dateRanges": curOnly,
				"dimensions": []map[string]string{{"name": "deviceCategory"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}},
				"orderBys":   []map[string]any{{"metric": map[string]string{"metricName": "activeUsers"}, "desc": true}},
				"limit":      5,
			},
		},
	}

	// Batch 2:
	// 0: Top pages (cur)
	// 1: New vs Returning visitor groups (cur + prev)
	// 2: Top cities (cur)
	batch2 := map[string]any{
		"requests": []map[string]any{
			{
				"dateRanges": curOnly,
				"dimensions": []map[string]string{{"name": "pagePath"}, {"name": "pageTitle"}},
				"metrics":    []map[string]string{{"name": "screenPageViews"}, {"name": "activeUsers"}, {"name": "engagementRate"}},
				"orderBys":   []map[string]any{{"metric": map[string]string{"metricName": "screenPageViews"}, "desc": true}},
				"limit":      15,
			},
			{
				"dateRanges": dateRanges,
				"dimensions": []map[string]string{{"name": "newVsReturning"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}, {"name": "sessions"}, {"name": "screenPageViews"}},
			},
			{
				"dateRanges": curOnly,
				"dimensions": []map[string]string{{"name": "city"}},
				"metrics":    []map[string]string{{"name": "activeUsers"}},
				"orderBys":   []map[string]any{{"metric": map[string]string{"metricName": "activeUsers"}, "desc": true}},
				"limit":      5,
			},
		},
	}

	res1, err := s.runGA4Batch(ctx, accessToken, propertyID, batch1)
	if err != nil {
		return nil, err
	}
	res2, err := s.runGA4Batch(ctx, accessToken, propertyID, batch2)
	if err != nil {
		return nil, err
	}

	rep := &GA4Report{
		PropertyID:   propertyID,
		PropertyName: propertyName,
		Days:         days,
		FetchedAt:    time.Now().UTC(),
	}

	// Parse batch 1 report 0: Totals (GA4 adds implicit dateRange dimension when 2 dateRanges are given).
	if len(res1) > 0 {
		var cur, prev [7]float64
		for _, row := range res1[0].Rows {
			idx := 0
			if len(row.DimensionValues) > 0 && row.DimensionValues[0].Value == "date_range_1" {
				idx = 1
			}
			target := &cur
			if idx == 1 {
				target = &prev
			}
			for m := 0; m < 7 && m < len(row.MetricValues); m++ {
				target[m] = parseFloat(row.MetricValues[m].Value)
			}
		}
		rep.Visitors = makeComparison(cur[0], prev[0])
		rep.NewVisitors = makeComparison(cur[1], prev[1])
		curRet := max(cur[0]-cur[1], 0)
		prevRet := max(prev[0]-prev[1], 0)
		rep.ReturningVisitors = makeComparison(curRet, prevRet)
		if cur[0] > 0 {
			rep.ReturningShare = (curRet / cur[0]) * 100
		}
		rep.Sessions = makeComparison(cur[2], prev[2])
		rep.Pageviews = makeComparison(cur[3], prev[3])
		rep.EngagementRate = makeComparison(cur[4]*100, prev[4]*100)
		rep.AvgSessionDuration = makeComparison(cur[5], prev[5])
		rep.KeyEvents = makeComparison(cur[6], prev[6])
	}

	// Parse batch 1 report 1: Daily time series aligned by day index [0..days-1].
	if len(res1) > 1 {
		curByDate := map[string][2]float64{}
		prevByDate := map[string][2]float64{}
		for _, row := range res1[1].Rows {
			if len(row.DimensionValues) == 0 || len(row.MetricValues) < 2 {
				continue
			}
			d := row.DimensionValues[0].Value
			rangeTag := "date_range_0"
			if len(row.DimensionValues) > 1 {
				rangeTag = row.DimensionValues[1].Value
			}
			vals := [2]float64{parseFloat(row.MetricValues[0].Value), parseFloat(row.MetricValues[1].Value)}
			if rangeTag == "date_range_1" {
				prevByDate[d] = vals
			} else {
				curByDate[d] = vals
			}
		}
		rep.Series = make([]TimeSeriesPoint, 0, days)
		for i := 0; i < days; i++ {
			cd := curStart.AddDate(0, 0, i)
			pd := prevStart.AddDate(0, 0, i)
			cv := curByDate[cd.Format("20060102")]
			pv := prevByDate[pd.Format("20060102")]
			rep.Series = append(rep.Series, TimeSeriesPoint{
				Date:           cd.Format("2006-01-02"),
				Value:          cv[0],
				PreviousValue:  pv[0],
				Secondary:      cv[1],
				PreviousSecond: pv[1],
			})
		}
	}

	// Parse batch 1 report 2: Channels + highlight sources.
	if len(res1) > 2 {
		var totalUsers, totalEngaged, totalEvents float64
		type chRow struct {
			name                   string
			users, engaged, events float64
		}
		var rows []chRow
		for _, row := range res1[2].Rows {
			if len(row.DimensionValues) == 0 || len(row.MetricValues) < 3 {
				continue
			}
			u := parseFloat(row.MetricValues[0].Value)
			e := parseFloat(row.MetricValues[1].Value)
			k := parseFloat(row.MetricValues[2].Value)
			totalUsers += u
			totalEngaged += e
			totalEvents += k
			rows = append(rows, chRow{row.DimensionValues[0].Value, u, e, k})
		}
		var bestEngaged, bestConvert *chRow
		for i := range rows {
			r := &rows[i]
			share := 0.0
			if totalUsers > 0 {
				share = (r.users / totalUsers) * 100
			}
			rep.Channels = append(rep.Channels, BreakdownItem{
				Label:     r.name,
				Value:     r.users,
				Share:     share,
				Secondary: r.engaged,
			})
			if bestEngaged == nil || r.engaged > bestEngaged.engaged {
				bestEngaged = r
			}
			if r.events > 0 && (bestConvert == nil || r.events > bestConvert.events) {
				bestConvert = r
			}
		}
		if len(rep.Channels) > 8 {
			rep.Channels = rep.Channels[:8]
		}
		if len(rep.Channels) > 0 {
			top := rep.Channels[0]
			rep.TopTrafficSource = &top
		}
		if bestEngaged != nil && totalEngaged > 0 {
			rep.MostEngagedSource = &BreakdownItem{
				Label:     bestEngaged.name,
				Value:     bestEngaged.engaged,
				Share:     (bestEngaged.engaged / totalEngaged) * 100,
				Secondary: totalEngaged,
			}
		}
		if bestConvert != nil && totalEvents > 0 {
			rep.TopConvertingSource = &BreakdownItem{
				Label:     bestConvert.name,
				Value:     bestConvert.events,
				Share:     (bestConvert.events / totalEvents) * 100,
				Secondary: totalEvents,
			}
		}
	}

	// Locations & Devices
	if len(res1) > 3 {
		rep.Locations = parseBreakdown(res1[3])
	}
	if len(res1) > 4 {
		rep.Devices = parseBreakdown(res1[4])
	}

	// Top pages
	if len(res2) > 0 {
		for _, row := range res2[0].Rows {
			if len(row.DimensionValues) < 2 || len(row.MetricValues) < 3 {
				continue
			}
			rep.TopContent = append(rep.TopContent, TopPageItem{
				Path:           row.DimensionValues[0].Value,
				Title:          row.DimensionValues[1].Value,
				Views:          parseFloat(row.MetricValues[0].Value),
				Users:          parseFloat(row.MetricValues[1].Value),
				EngagementRate: parseFloat(row.MetricValues[2].Value) * 100,
			})
		}
	}

	// Top cities for visitor group cards
	var topCities []BreakdownItem
	if len(res2) > 2 {
		topCities = parseBreakdown(res2[2])
		if len(topCities) > 3 {
			topCities = topCities[:3]
		}
	}

	// New vs Returning visitor groups
	if len(res2) > 1 {
		type grpVals struct{ users, sessions, views float64 }
		curGrp := map[string]grpVals{}
		prevGrp := map[string]grpVals{}
		for _, row := range res2[1].Rows {
			if len(row.DimensionValues) == 0 || len(row.MetricValues) < 3 {
				continue
			}
			name := strings.ToLower(row.DimensionValues[0].Value)
			if name != "new" && name != "returning" {
				continue
			}
			rangeTag := "date_range_0"
			if len(row.DimensionValues) > 1 {
				rangeTag = row.DimensionValues[1].Value
			}
			v := grpVals{
				users:    parseFloat(row.MetricValues[0].Value),
				sessions: parseFloat(row.MetricValues[1].Value),
				views:    parseFloat(row.MetricValues[2].Value),
			}
			if rangeTag == "date_range_1" {
				prevGrp[name] = v
			} else {
				curGrp[name] = v
			}
		}
		for _, def := range []struct{ key, title string }{
			{"new", "New visitors"},
			{"returning", "Returning visitors"},
		} {
			c, p := curGrp[def.key], prevGrp[def.key]
			if c.users == 0 && p.users == 0 {
				continue
			}
			cVPU, pVPU := safeDiv(c.sessions, c.users), safeDiv(p.sessions, p.users)
			cPPV, pPPV := safeDiv(c.views, c.sessions), safeDiv(p.views, p.sessions)
			share := 0.0
			if rep.Pageviews.Current > 0 {
				share = (c.views / rep.Pageviews.Current) * 100
			}
			top3 := rep.TopContent
			if len(top3) > 3 {
				top3 = top3[:3]
			}
			rep.VisitorGroups = append(rep.VisitorGroups, VisitorGroupCard{
				Name:           def.title,
				Visitors:       makeComparison(c.users, p.users),
				VisitsPerUser:  makeComparison(cVPU, pVPU),
				PagesPerVisit:  makeComparison(cPPV, pPPV),
				Pageviews:      makeComparison(c.views, p.views),
				PageviewsShare: share,
				TopCities:      topCities,
				TopContent:     top3,
			})
		}
	}

	return rep, nil
}

func safeDiv(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

func parseBreakdown(r ga4RunReportResponse) []BreakdownItem {
	var total float64
	out := make([]BreakdownItem, 0, len(r.Rows))
	for _, row := range r.Rows {
		if len(row.DimensionValues) == 0 || len(row.MetricValues) == 0 {
			continue
		}
		label := row.DimensionValues[0].Value
		if label == "" || label == "(not set)" {
			continue
		}
		val := parseFloat(row.MetricValues[0].Value)
		total += val
		out = append(out, BreakdownItem{Label: label, Value: val})
	}
	for i := range out {
		if total > 0 {
			out[i].Share = (out[i].Value / total) * 100
		}
	}
	return out
}

func (s *Service) runGA4Batch(ctx context.Context, accessToken, propertyID string, payload any) ([]ga4RunReportResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/properties/%s:batchRunReports", s.endpoints.ga4DataBase(), url.PathEscape(propertyID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		Reports []ga4RunReportResponse `json:"reports"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return nil, err
	}
	return out.Reports, nil
}

type gscQueryResponse struct {
	Rows []struct {
		Keys        []string `json:"keys"`
		Clicks      float64  `json:"clicks"`
		Impressions float64  `json:"impressions"`
		CTR         float64  `json:"ctr"`
		Position    float64  `json:"position"`
	} `json:"rows"`
}

// FetchSearchConsoleReport queries Google Search Console for impressions, clicks, CTR, position,
// daily series vs previous period, top queries, top pages, and devices.
func (s *Service) FetchSearchConsoleReport(ctx context.Context, accessToken, siteURL string, days int) (*SearchConsoleReport, error) {
	siteURL = strings.TrimSpace(siteURL)
	if siteURL == "" {
		return nil, errors.New("Search Console site URL is required")
	}
	if days < 1 || days > 365 {
		days = 28
	}
	// Search Console data lags ~2 days.
	curEnd := time.Now().UTC().AddDate(0, 0, -2)
	curStart := curEnd.AddDate(0, 0, -(days - 1))
	prevEnd := curStart.AddDate(0, 0, -1)
	prevStart := prevEnd.AddDate(0, 0, -(days - 1))

	curDays, err := s.queryGSC(ctx, accessToken, siteURL, curStart, curEnd, []string{"date"}, 500)
	if err != nil {
		return nil, err
	}
	prevDays, err := s.queryGSC(ctx, accessToken, siteURL, prevStart, prevEnd, []string{"date"}, 500)
	if err != nil {
		return nil, err
	}
	queries, err := s.queryGSC(ctx, accessToken, siteURL, curStart, curEnd, []string{"query"}, 20)
	if err != nil {
		return nil, err
	}
	pages, err := s.queryGSC(ctx, accessToken, siteURL, curStart, curEnd, []string{"page"}, 20)
	if err != nil {
		return nil, err
	}
	devices, err := s.queryGSC(ctx, accessToken, siteURL, curStart, curEnd, []string{"device"}, 5)
	if err != nil {
		return nil, err
	}

	curMap := map[string][2]float64{}
	var curClicks, curImpr, curPosSum float64
	var curPosCount int
	for _, r := range curDays.Rows {
		if len(r.Keys) == 0 {
			continue
		}
		curMap[r.Keys[0]] = [2]float64{r.Impressions, r.Clicks}
		curClicks += r.Clicks
		curImpr += r.Impressions
		if r.Impressions > 0 {
			curPosSum += r.Position * r.Impressions
			curPosCount++
		}
	}
	prevMap := map[string][2]float64{}
	var prevClicks, prevImpr, prevPosSum float64
	for _, r := range prevDays.Rows {
		if len(r.Keys) == 0 {
			continue
		}
		prevMap[r.Keys[0]] = [2]float64{r.Impressions, r.Clicks}
		prevClicks += r.Clicks
		prevImpr += r.Impressions
		if r.Impressions > 0 {
			prevPosSum += r.Position * r.Impressions
		}
	}

	series := make([]TimeSeriesPoint, 0, days)
	for i := 0; i < days; i++ {
		cd := curStart.AddDate(0, 0, i).Format("2006-01-02")
		pd := prevStart.AddDate(0, 0, i).Format("2006-01-02")
		cv := curMap[cd]
		pv := prevMap[pd]
		series = append(series, TimeSeriesPoint{
			Date:           cd,
			Value:          cv[0], // Impressions
			PreviousValue:  pv[0],
			Secondary:      cv[1], // Clicks
			PreviousSecond: pv[1],
		})
	}
	curCTR := safeDiv(curClicks, curImpr) * 100
	prevCTR := safeDiv(prevClicks, prevImpr) * 100
	curPos := safeDiv(curPosSum, curImpr)
	if curPosCount == 0 {
		curPos = 0
	}
	prevPos := safeDiv(prevPosSum, prevImpr)

	rep := &SearchConsoleReport{
		SiteURL:     siteURL,
		Days:        days,
		Clicks:      makeComparison(curClicks, prevClicks),
		Impressions: makeComparison(curImpr, prevImpr),
		CTR:         makeComparison(curCTR, prevCTR),
		Position:    makeComparison(curPos, prevPos),
		Series:      series,
		FetchedAt:   time.Now().UTC(),
	}
	for _, r := range queries.Rows {
		if len(r.Keys) == 0 {
			continue
		}
		rep.TopQueries = append(rep.TopQueries, TopQueryItem{
			Query:       r.Keys[0],
			Clicks:      r.Clicks,
			Impressions: r.Impressions,
			CTR:         r.CTR * 100,
			Position:    r.Position,
		})
	}
	for _, r := range pages.Rows {
		if len(r.Keys) == 0 {
			continue
		}
		rep.TopPages = append(rep.TopPages, TopPageItem{
			Path:        r.Keys[0],
			Clicks:      r.Clicks,
			Impressions: r.Impressions,
			CTR:         r.CTR * 100,
			Position:    r.Position,
		})
	}
	var devTotal float64
	for _, r := range devices.Rows {
		devTotal += r.Clicks
	}
	for _, r := range devices.Rows {
		if len(r.Keys) == 0 {
			continue
		}
		rep.Devices = append(rep.Devices, BreakdownItem{
			Label:     strings.Title(strings.ToLower(r.Keys[0])),
			Value:     r.Clicks,
			Share:     safeDiv(r.Clicks, devTotal) * 100,
			Secondary: r.Impressions,
		})
	}
	return rep, nil
}

func (s *Service) queryGSC(ctx context.Context, accessToken, siteURL string, start, end time.Time, dims []string, limit int) (gscQueryResponse, error) {
	payload := map[string]any{
		"startDate":  start.Format("2006-01-02"),
		"endDate":    end.Format("2006-01-02"),
		"dimensions": dims,
		"rowLimit":   limit,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return gscQueryResponse{}, err
	}
	endpoint := fmt.Sprintf("%s/sites/%s/searchAnalytics/query", s.endpoints.searchConsoleBase(), url.PathEscape(siteURL))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return gscQueryResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	var out gscQueryResponse
	if err := s.doJSON(req, &out); err != nil {
		return gscQueryResponse{}, err
	}
	return out, nil
}

// FetchPageSpeed fetches Google PageSpeed Insights metrics for mobile or desktop.
func (s *Service) FetchPageSpeed(ctx context.Context, targetURL, strategy, apiKey string) (*PageSpeedStrategyReport, error) {
	if strategy != "desktop" {
		strategy = "mobile"
	}
	u, err := url.Parse(s.endpoints.pageSpeedBase())
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("url", targetURL)
	q.Set("strategy", strategy)
	q.Add("category", "performance")
	q.Add("category", "accessibility")
	q.Add("category", "best-practices")
	q.Add("category", "seo")
	if strings.TrimSpace(apiKey) != "" {
		q.Set("key", strings.TrimSpace(apiKey))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		LighthouseResult struct {
			Categories map[string]struct {
				Score *float64 `json:"score"`
			} `json:"categories"`
			Audits map[string]struct {
				ID           string   `json:"id"`
				Title        string   `json:"title"`
				DisplayValue string   `json:"displayValue"`
				NumericValue float64  `json:"numericValue"`
				Score        *float64 `json:"score"`
				Details      struct {
					Type string `json:"type"`
				} `json:"details"`
			} `json:"audits"`
		} `json:"lighthouseResult"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return nil, err
	}
	scoreOf := func(cat string) int {
		if c, ok := out.LighthouseResult.Categories[cat]; ok && c.Score != nil {
			return int(math.Round(*c.Score * 100))
		}
		return 0
	}
	ratingOf := func(s *float64) string {
		if s == nil {
			return "good"
		}
		if *s >= 0.9 {
			return "good"
		}
		if *s >= 0.5 {
			return "needs-improvement"
		}
		return "poor"
	}
	rep := &PageSpeedStrategyReport{
		Strategy:      strategy,
		URL:           targetURL,
		Performance:   scoreOf("performance"),
		Accessibility: scoreOf("accessibility"),
		BestPractices: scoreOf("best-practices"),
		SEO:           scoreOf("seo"),
		FetchedAt:     time.Now().UTC(),
	}
	vitalDefs := []struct{ id, label string }{
		{"largest-contentful-paint", "Largest Contentful Paint (LCP)"},
		{"first-contentful-paint", "First Contentful Paint (FCP)"},
		{"total-blocking-time", "Total Blocking Time (TBT)"},
		{"cumulative-layout-shift", "Cumulative Layout Shift (CLS)"},
		{"speed-index", "Speed Index"},
		{"server-response-time", "Time to First Byte (TTFB)"},
	}
	for _, vd := range vitalDefs {
		if a, ok := out.LighthouseResult.Audits[vd.id]; ok && a.DisplayValue != "" {
			rep.Vitals = append(rep.Vitals, PageSpeedVital{
				ID:           vd.id,
				Label:        vd.label,
				DisplayValue: a.DisplayValue,
				NumericValue: a.NumericValue,
				Rating:       ratingOf(a.Score),
			})
		}
	}
	var opps []PageSpeedOpportunity
	for _, a := range out.LighthouseResult.Audits {
		if a.Score != nil && *a.Score < 0.9 && (a.Details.Type == "opportunity" || a.DisplayValue != "") {
			if a.ID == "largest-contentful-paint" || a.ID == "first-contentful-paint" || a.ID == "total-blocking-time" || a.ID == "cumulative-layout-shift" || a.ID == "speed-index" {
				continue
			}
			opps = append(opps, PageSpeedOpportunity{
				ID:           a.ID,
				Title:        a.Title,
				DisplayValue: a.DisplayValue,
				Score:        int(math.Round(*a.Score * 100)),
			})
		}
	}
	sort.Slice(opps, func(i, j int) bool {
		if opps[i].Score != opps[j].Score {
			return opps[i].Score < opps[j].Score
		}
		return opps[i].Title < opps[j].Title
	})
	if len(opps) > 6 {
		opps = opps[:6]
	}
	rep.Opportunities = opps
	return rep, nil
}

func (s *Service) doJSON(req *http.Request, out any) error {
	resp, err := s.httpClient().Do(req)
	if err != nil {
		// Dashboard errors are visible to users. A transport error can include
		// the full request URL, including provider credentials.
		return fmt.Errorf("provider request failed (%s)", outboundhttp.SanitizeError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractAPIError(body)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("upstream error (%d): %s", resp.StatusCode, msg)
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, out)
}

func extractAPIError(body []byte) string {
	var envelope struct {
		Error any    `json:"error"`
		Msg   string `json:"message"`
		Desc  string `json:"error_description"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		if envelope.Desc != "" {
			return envelope.Desc
		}
		if envelope.Msg != "" {
			return envelope.Msg
		}
		switch v := envelope.Error.(type) {
		case string:
			return v
		case map[string]any:
			if m, ok := v["message"].(string); ok && m != "" {
				return m
			}
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > 200 {
		trimmed = trimmed[:200]
	}
	return trimmed
}
