package provideranalytics

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/outboundhttp"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// Service orchestrates external analytics provider credentials, caching, discovery, and dashboards.
type Service struct {
	store     *storage.Store
	secrets   *SecretBox
	client    *http.Client
	endpoints Endpoints
}

// NewService constructs a provideranalytics Service.
func NewService(store *storage.Store, secrets *SecretBox) *Service {
	return &Service{
		store:   store,
		secrets: secrets,
		client:  outboundhttp.NewPublicClient(25 * time.Second),
	}
}

// WithEndpoints returns a copy configured with custom upstream URLs (used in tests).
func (s *Service) WithEndpoints(client *http.Client, e Endpoints) *Service {
	cp := *s
	cp.client = client
	cp.endpoints = e
	return &cp
}

func (s *Service) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return outboundhttp.NewPublicClient(25 * time.Second)
}

func validAPIHost(host string) bool {
	u, err := outboundhttp.ValidatePublicURL(host, true)
	return err == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// LinkedProviders returns the ordered list of provider hub IDs currently linked for a site
// (from active GA4 measurement, consent vendor services, or enabled provider connections).
func (s *Service) LinkedProviders(ctx context.Context, siteID uuid.UUID) []string {
	found := map[string]bool{}
	if m, err := s.store.GetMeasurementSetting(ctx, siteID); err == nil && m.Enabled && strings.TrimSpace(m.ID) != "" {
		found[ProviderGoogle] = true
	}
	if cs, err := s.store.GetConsentSetting(ctx, siteID); err == nil {
		for _, svc := range cs.Services {
			if p := ProviderForServiceKind(svc.Kind); p != "" {
				found[p] = true
			}
		}
	}
	if conns, err := s.store.ListAnalyticsProviderConnections(ctx, siteID); err == nil {
		for _, c := range conns {
			if c.Enabled && slices.Contains(AllProviders, c.Provider) {
				found[c.Provider] = true
			}
		}
	}
	out := make([]string, 0, len(found))
	for _, p := range AllProviders {
		if found[p] {
			out = append(out, p)
		}
	}
	return out
}

// LinkedTagsForProvider returns all consent & measurement tags belonging to one provider.
func (s *Service) LinkedTagsForProvider(ctx context.Context, siteID uuid.UUID, provider string) []LinkedTag {
	var tags []LinkedTag
	if provider == ProviderGoogle {
		if m, err := s.store.GetMeasurementSetting(ctx, siteID); err == nil && (m.Enabled || strings.TrimSpace(m.ID) != "") {
			tags = append(tags, LinkedTag{
				ID:       "ga4",
				Kind:     "ga4",
				Name:     "Google Analytics 4",
				TagID:    m.ID,
				Category: "analytics",
				Enabled:  m.Enabled && strings.TrimSpace(m.ID) != "",
			})
		}
	}
	if cs, err := s.store.GetConsentSetting(ctx, siteID); err == nil {
		for _, svc := range cs.Services {
			if ProviderForServiceKind(svc.Kind) != provider {
				continue
			}
			tags = append(tags, LinkedTag{
				ID:          svc.ID,
				Kind:        svc.Kind,
				Name:        svc.Name,
				TagID:       svc.TagID,
				Category:    svc.Category,
				Enabled:     true,
				Destination: svc.Destination,
			})
		}
	}
	return tags
}

// ConnectionView returns a sanitized, secret-free view of a provider's configuration.
func (s *Service) ConnectionView(ctx context.Context, siteID uuid.UUID, provider string) (ProviderConnectionView, error) {
	if !slices.Contains(AllProviders, provider) {
		return ProviderConnectionView{}, storage.ErrInvalid
	}
	tags := s.LinkedTagsForProvider(ctx, siteID, provider)
	view := ProviderConnectionView{
		Provider:       provider,
		Config:         map[string]any{},
		HasSecrets:     map[string]bool{},
		LinkedServices: tags,
	}
	conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, provider)
	if errors.Is(err, storage.ErrNotFound) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	view.Enabled = conn.Enabled
	view.Version = conn.Version
	view.UpdatedAt = conn.UpdatedAt
	_ = json.Unmarshal(conn.ConfigJSON, &view.Config)
	if view.Config == nil {
		view.Config = map[string]any{}
	}

	switch provider {
	case ProviderGoogle:
		var sec GoogleSecrets
		if err := s.secrets.OpenJSON(siteID, provider, conn.SecretsEnc, &sec); err == nil {
			view.HasSecrets["oauth_client_secret"] = sec.OAuthClientSecret != ""
			view.HasSecrets["oauth_refresh_token"] = sec.OAuthRefreshToken != ""
			view.HasSecrets["service_account_json"] = sec.ServiceAccountJSON != ""
			view.HasSecrets["pagespeed_api_key"] = sec.PageSpeedAPIKey != ""
			view.Connected = sec.OAuthRefreshToken != "" || sec.ServiceAccountJSON != ""
		}
	case ProviderMicrosoft:
		var sec MicrosoftSecrets
		if err := s.secrets.OpenJSON(siteID, provider, conn.SecretsEnc, &sec); err == nil {
			view.HasSecrets["clarity_api_token"] = sec.ClarityAPIToken != ""
			view.HasSecrets["bing_api_key"] = sec.BingAPIKey != ""
			view.Connected = sec.ClarityAPIToken != "" || sec.BingAPIKey != ""
		}
	default:
		var sec GenericProviderSecrets
		if err := s.secrets.OpenJSON(siteID, provider, conn.SecretsEnc, &sec); err == nil {
			view.HasSecrets["access_token"] = sec.AccessToken != ""
			view.HasSecrets["api_key"] = sec.APIKey != ""
			view.Connected = sec.AccessToken != "" || sec.APIKey != ""
		}
	}
	return view, nil
}

// SaveProviderInput carries partial config + secret updates (omitted secret fields keep existing values;
// explicit clear_secrets keys wipe individual stored secrets).
type SaveProviderInput struct {
	Enabled      *bool             `json:"enabled,omitempty"`
	Config       map[string]any    `json:"config,omitempty"`
	Secrets      map[string]string `json:"secrets,omitempty"`
	ClearSecrets []string          `json:"clear_secrets,omitempty"`
}

// SaveConnection merges config and encrypted secrets and invalidates cached reports for that provider.
func (s *Service) SaveConnection(ctx context.Context, siteID uuid.UUID, provider string, expectedVersion int64, in SaveProviderInput) (ProviderConnectionView, error) {
	if !slices.Contains(AllProviders, provider) {
		return ProviderConnectionView{}, storage.ErrInvalid
	}
	existing, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, provider)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return ProviderConnectionView{}, err
	}
	enabled := true
	if errors.Is(err, storage.ErrNotFound) {
		existing = storage.AnalyticsProviderConnection{Provider: provider, ConfigJSON: []byte("{}")}
	} else {
		enabled = existing.Enabled
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	cfg := map[string]any{}
	_ = json.Unmarshal(existing.ConfigJSON, &cfg)
	for k, v := range in.Config {
		if strings.EqualFold(k, "api_host") && v != nil {
			host, ok := v.(string)
			if !ok || (host != "" && !validAPIHost(host)) {
				return ProviderConnectionView{}, storage.ErrInvalid
			}
		}
		cfg[k] = v
	}

	var sealed []byte
	switch provider {
	case ProviderGoogle:
		var sec GoogleSecrets
		if err := s.secrets.OpenJSON(siteID, provider, existing.SecretsEnc, &sec); err != nil {
			return ProviderConnectionView{}, err
		}
		for _, k := range in.ClearSecrets {
			switch k {
			case "oauth_client_secret":
				sec.OAuthClientSecret = ""
			case "oauth_refresh_token", "oauth":
				sec.OAuthRefreshToken = ""
				sec.OAuthAccessToken = ""
				sec.OAuthTokenExpiry = time.Time{}
				delete(cfg, "connected_email")
			case "service_account_json":
				sec.ServiceAccountJSON = ""
			case "pagespeed_api_key":
				sec.PageSpeedAPIKey = ""
			}
		}
		if v := strings.TrimSpace(in.Secrets["oauth_client_secret"]); v != "" {
			sec.OAuthClientSecret = v
		}
		if v := strings.TrimSpace(in.Secrets["service_account_json"]); v != "" {
			email, vErr := ValidateServiceAccountJSON(v)
			if vErr != nil {
				return ProviderConnectionView{}, fmt.Errorf("%w: %v", storage.ErrInvalid, vErr)
			}
			sec.ServiceAccountJSON = v
			cfg["auth_mode"] = "service_account"
			cfg["connected_email"] = email
		}
		if v := strings.TrimSpace(in.Secrets["pagespeed_api_key"]); v != "" {
			sec.PageSpeedAPIKey = v
		}
		sealed, err = s.secrets.SealJSON(siteID, provider, sec)
	case ProviderMicrosoft:
		var sec MicrosoftSecrets
		if err := s.secrets.OpenJSON(siteID, provider, existing.SecretsEnc, &sec); err != nil {
			return ProviderConnectionView{}, err
		}
		for _, k := range in.ClearSecrets {
			switch k {
			case "clarity_api_token":
				sec.ClarityAPIToken = ""
			case "bing_api_key":
				sec.BingAPIKey = ""
			}
		}
		if v := strings.TrimSpace(in.Secrets["clarity_api_token"]); v != "" {
			sec.ClarityAPIToken = v
		}
		if v := strings.TrimSpace(in.Secrets["bing_api_key"]); v != "" {
			sec.BingAPIKey = v
		}
		sealed, err = s.secrets.SealJSON(siteID, provider, sec)
	default:
		var sec GenericProviderSecrets
		if err := s.secrets.OpenJSON(siteID, provider, existing.SecretsEnc, &sec); err != nil {
			return ProviderConnectionView{}, err
		}
		for _, k := range in.ClearSecrets {
			switch k {
			case "access_token":
				sec.AccessToken = ""
			case "api_key":
				sec.APIKey = ""
			}
		}
		if v := strings.TrimSpace(in.Secrets["access_token"]); v != "" {
			sec.AccessToken = v
		}
		if v := strings.TrimSpace(in.Secrets["api_key"]); v != "" {
			sec.APIKey = v
		}
		sealed, err = s.secrets.SealJSON(siteID, provider, sec)
	}
	if err != nil {
		return ProviderConnectionView{}, err
	}

	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return ProviderConnectionView{}, err
	}
	_, err = s.store.SaveAnalyticsProviderConnection(ctx, siteID, expectedVersion, storage.AnalyticsProviderConnection{
		Provider:   provider,
		Enabled:    enabled,
		ConfigJSON: cfgBytes,
		SecretsEnc: sealed,
	})
	if err != nil {
		return ProviderConnectionView{}, err
	}
	_ = s.store.DeleteAnalyticsProviderCache(ctx, siteID, provider)
	return s.ConnectionView(ctx, siteID, provider)
}

// CompleteGoogleOAuth exchanges the callback authorization code and stores encrypted tokens.
func (s *Service) CompleteGoogleOAuth(ctx context.Context, siteID uuid.UUID, code, redirectURI string) (ProviderConnectionView, error) {
	conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderGoogle)
	if err != nil {
		return ProviderConnectionView{}, err
	}
	var cfg GoogleConfig
	_ = json.Unmarshal(conn.ConfigJSON, &cfg)
	var sec GoogleSecrets
	if err := s.secrets.OpenJSON(siteID, ProviderGoogle, conn.SecretsEnc, &sec); err != nil {
		return ProviderConnectionView{}, err
	}
	if cfg.OAuthClientID == "" || sec.OAuthClientSecret == "" {
		return ProviderConnectionView{}, errors.New("Google OAuth Client ID and Secret must be saved first")
	}
	accessTok, refreshTok, expiry, email, err := s.ExchangeGoogleCode(ctx, cfg.OAuthClientID, sec.OAuthClientSecret, code, redirectURI)
	if err != nil {
		return ProviderConnectionView{}, err
	}
	sec.OAuthAccessToken = accessTok
	if refreshTok != "" {
		sec.OAuthRefreshToken = refreshTok
	}
	sec.OAuthTokenExpiry = expiry
	cfg.AuthMode = "oauth"
	if email != "" {
		cfg.ConnectedEmail = email
	}
	cfgBytes, _ := json.Marshal(cfg)
	sealed, err := s.secrets.SealJSON(siteID, ProviderGoogle, sec)
	if err != nil {
		return ProviderConnectionView{}, err
	}
	_, err = s.store.SaveAnalyticsProviderConnection(ctx, siteID, conn.Version, storage.AnalyticsProviderConnection{
		Provider:   ProviderGoogle,
		Enabled:    true,
		ConfigJSON: cfgBytes,
		SecretsEnc: sealed,
	})
	if err != nil {
		return ProviderConnectionView{}, err
	}
	_ = s.store.DeleteAnalyticsProviderCache(ctx, siteID, ProviderGoogle)
	return s.ConnectionView(ctx, siteID, ProviderGoogle)
}

// GoogleAccessToken returns a valid Google OAuth2 bearer token via OAuth refresh or Service Account JWT.
func (s *Service) GoogleAccessToken(ctx context.Context, siteID uuid.UUID) (string, GoogleConfig, GoogleSecrets, error) {
	conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderGoogle)
	if err != nil {
		return "", GoogleConfig{}, GoogleSecrets{}, err
	}
	var cfg GoogleConfig
	_ = json.Unmarshal(conn.ConfigJSON, &cfg)
	var sec GoogleSecrets
	if err := s.secrets.OpenJSON(siteID, ProviderGoogle, conn.SecretsEnc, &sec); err != nil {
		return "", cfg, sec, err
	}

	// Prefer Service Account when configured and selected (or when no OAuth refresh token exists).
	if sec.ServiceAccountJSON != "" && (cfg.AuthMode == "service_account" || sec.OAuthRefreshToken == "") {
		tok, _, err := s.ServiceAccountToken(ctx, sec.ServiceAccountJSON, []string{googleAnalyticsScope, googleWebmastersScope})
		return tok, cfg, sec, err
	}

	if sec.OAuthRefreshToken != "" {
		if sec.OAuthAccessToken != "" && time.Now().UTC().Before(sec.OAuthTokenExpiry) {
			return sec.OAuthAccessToken, cfg, sec, nil
		}
		tok, exp, err := s.RefreshGoogleToken(ctx, cfg.OAuthClientID, sec.OAuthClientSecret, sec.OAuthRefreshToken)
		if err != nil {
			return "", cfg, sec, err
		}
		sec.OAuthAccessToken = tok
		sec.OAuthTokenExpiry = exp
		sealed, err := s.secrets.SealJSON(siteID, ProviderGoogle, sec)
		if err != nil {
			return "", cfg, sec, err
		}
		if err := s.store.RefreshAnalyticsProviderSecrets(ctx, siteID, conn, sealed); err != nil {
			return "", cfg, sec, err
		}
		return tok, cfg, sec, nil
	}

	return "", cfg, sec, errors.New("Google API credentials are not connected yet")
}

// DiscoverGoogle discovers GA4 properties and Search Console sites accessible to the site's credentials.
func (s *Service) DiscoverGoogle(ctx context.Context, siteID uuid.UUID) (GoogleDiscoveryResult, error) {
	tok, _, _, err := s.GoogleAccessToken(ctx, siteID)
	if err != nil {
		return GoogleDiscoveryResult{}, err
	}
	res := GoogleDiscoveryResult{
		Properties: []DiscoveredGoogleProperty{},
		Sites:      []DiscoveredSearchSite{},
	}
	props, err := s.ListGA4Properties(ctx, tok)
	if err != nil {
		res.Errors = append(res.Errors, "GA4 discovery: "+err.Error())
	} else {
		res.Properties = props
	}
	sites, err := s.ListSearchConsoleSites(ctx, tok)
	if err != nil {
		res.Errors = append(res.Errors, "Search Console discovery: "+err.Error())
	} else {
		res.Sites = sites
	}
	return res, nil
}

// GoogleDashboard fetches (or reads from cache) GA4, Search Console, PageSpeed, and first-party metrics.
func (s *Service) GoogleDashboard(ctx context.Context, siteID uuid.UUID, publicOrigin string, days int, forceRefresh bool) (GoogleDashboard, error) {
	if days != 7 && days != 28 && days != 90 {
		days = 28
	}
	view, err := s.ConnectionView(ctx, siteID, ProviderGoogle)
	if err != nil {
		return GoogleDashboard{}, err
	}
	dash := GoogleDashboard{
		Connection: view,
		Days:       days,
		FirstParty: s.firstPartyStats(ctx, siteID, ProviderGoogle, days, s.siteToday(ctx, siteID)),
	}
	rangeKey := fmt.Sprintf("%dd", days)

	tok, cfg, sec, authErr := s.GoogleAccessToken(ctx, siteID)
	dash.AuthFailed = view.Connected && authErr != nil
	if authErr == nil && cfg.GA4PropertyID != "" {
		var rep GA4Report
		if !forceRefresh && s.readCache(ctx, siteID, ProviderGoogle, "ga4", rangeKey, &rep) {
			rep.Cached = true
			dash.GA4 = &rep
		} else {
			fresh, err := s.FetchGA4Report(ctx, tok, cfg.GA4PropertyID, cfg.GA4PropertyName, days)
			if err != nil {
				dash.GA4 = &GA4Report{PropertyID: cfg.GA4PropertyID, Days: days, Error: err.Error()}
			} else {
				dash.GA4 = fresh
				s.writeCache(ctx, siteID, ProviderGoogle, "ga4", rangeKey, fresh, 30*time.Minute)
			}
		}
	}

	if authErr == nil && cfg.SearchConsoleSite != "" {
		var rep SearchConsoleReport
		if !forceRefresh && s.readCache(ctx, siteID, ProviderGoogle, "search_console", rangeKey, &rep) {
			rep.Cached = true
			dash.SearchConsole = &rep
		} else {
			fresh, err := s.FetchSearchConsoleReport(ctx, tok, cfg.SearchConsoleSite, days)
			if err != nil {
				dash.SearchConsole = &SearchConsoleReport{SiteURL: cfg.SearchConsoleSite, Days: days, Error: err.Error()}
			} else {
				dash.SearchConsole = fresh
				s.writeCache(ctx, siteID, ProviderGoogle, "search_console", rangeKey, fresh, time.Hour)
			}
		}
	}

	psURL := strings.TrimSpace(cfg.PageSpeedURL)
	if psURL == "" {
		psURL = strings.TrimSpace(publicOrigin)
	}
	if psURL != "" && (cfg.PageSpeedEnabled || sec.PageSpeedAPIKey != "") {
		ps := &PageSpeedReport{URL: psURL}
		for _, strat := range []string{"mobile", "desktop"} {
			key := "pagespeed_" + strat
			var rep PageSpeedStrategyReport
			if !forceRefresh && s.readCache(ctx, siteID, ProviderGoogle, key, "default", &rep) && rep.matches(psURL, strat) {
				rep.Cached = true
				if strat == "mobile" {
					ps.Mobile = &rep
				} else {
					ps.Desktop = &rep
				}
			} else {
				fresh, err := s.FetchPageSpeed(ctx, psURL, strat, sec.PageSpeedAPIKey)
				if err != nil {
					fresh = &PageSpeedStrategyReport{Strategy: strat, URL: psURL, Error: err.Error()}
				} else {
					s.writeCache(ctx, siteID, ProviderGoogle, key, "default", fresh, 6*time.Hour)
				}
				if strat == "mobile" {
					ps.Mobile = fresh
				} else {
					ps.Desktop = fresh
				}
			}
		}
		dash.PageSpeed = ps
	}
	return dash, nil
}

func (r PageSpeedStrategyReport) matches(target, strategy string) bool {
	return r.URL == target && r.Strategy == strategy
}

// RunPageSpeed returns an ad hoc test without replacing the configured dashboard's reports.
func (s *Service) RunPageSpeed(ctx context.Context, siteID uuid.UUID, targetURL string) (*PageSpeedReport, error) {
	var apiKey string
	if conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderGoogle); err == nil {
		var sec GoogleSecrets
		if s.secrets.OpenJSON(siteID, ProviderGoogle, conn.SecretsEnc, &sec) == nil {
			apiKey = sec.PageSpeedAPIKey
		}
	}
	ps := &PageSpeedReport{URL: targetURL}
	for _, strat := range []string{"mobile", "desktop"} {
		fresh, err := s.FetchPageSpeed(ctx, targetURL, strat, apiKey)
		if err != nil {
			fresh = &PageSpeedStrategyReport{Strategy: strat, URL: targetURL, Error: err.Error()}
		}
		if strat == "mobile" {
			ps.Mobile = fresh
		} else {
			ps.Desktop = fresh
		}
	}
	return ps, nil
}

// MicrosoftDashboard fetches Clarity Live Insights (heavily cached for 6h due to Clarity's 10/day quota),
// Bing Webmaster Tools stats, and first-party Microsoft/Bing referral & consent stats.
func (s *Service) MicrosoftDashboard(ctx context.Context, siteID uuid.UUID, publicOrigin string, days int, forceRefresh bool) (MicrosoftDashboard, error) {
	if days != 7 && days != 28 && days != 90 {
		days = 28
	}
	view, err := s.ConnectionView(ctx, siteID, ProviderMicrosoft)
	if err != nil {
		return MicrosoftDashboard{}, err
	}
	dash := MicrosoftDashboard{
		Connection: view,
		Days:       days,
		FirstParty: s.firstPartyStats(ctx, siteID, ProviderMicrosoft, days, s.siteToday(ctx, siteID)),
	}
	conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderMicrosoft)
	if err != nil {
		return dash, nil
	}
	var cfg MicrosoftConfig
	_ = json.Unmarshal(conn.ConfigJSON, &cfg)
	var sec MicrosoftSecrets
	_ = s.secrets.OpenJSON(siteID, ProviderMicrosoft, conn.SecretsEnc, &sec)

	projectID := cfg.ClarityProjectID
	if projectID == "" {
		for _, tag := range view.LinkedServices {
			if tag.Kind == "clarity" && tag.TagID != "" {
				projectID = tag.TagID
				break
			}
		}
	}

	if sec.ClarityAPIToken != "" {
		var rep ClarityReport
		if !forceRefresh && s.readCache(ctx, siteID, ProviderMicrosoft, "clarity", "3d", &rep) {
			rep.Cached = true
			dash.Clarity = &rep
		} else {
			fresh, err := s.FetchClarityReport(ctx, sec.ClarityAPIToken, projectID, 3)
			if err != nil {
				dash.Clarity = &ClarityReport{ProjectID: projectID, Days: 3, Error: err.Error()}
			} else {
				dash.Clarity = fresh
				s.writeCache(ctx, siteID, ProviderMicrosoft, "clarity", "3d", fresh, 6*time.Hour)
			}
		}
	}

	bingSite := strings.TrimSpace(cfg.BingSiteURL)
	if bingSite == "" {
		bingSite = strings.TrimSpace(publicOrigin)
	}
	if sec.BingAPIKey != "" && bingSite != "" {
		rangeKey := fmt.Sprintf("%dd", days)
		var rep BingWebmasterReport
		if !forceRefresh && s.readCache(ctx, siteID, ProviderMicrosoft, "bing", rangeKey, &rep) {
			rep.Cached = true
			dash.Bing = &rep
		} else {
			fresh, err := s.FetchBingWebmasterReport(ctx, sec.BingAPIKey, bingSite, days)
			if err != nil {
				dash.Bing = &BingWebmasterReport{SiteURL: bingSite, Error: err.Error()}
			} else {
				dash.Bing = fresh
				s.writeCache(ctx, siteID, ProviderMicrosoft, "bing", rangeKey, fresh, time.Hour)
			}
		}
	}
	return dash, nil
}

// GenericDashboard builds the dashboard for Meta, LinkedIn, TikTok, Plausible, Matomo, Umami, etc.
func (s *Service) GenericDashboard(ctx context.Context, siteID uuid.UUID, provider string, days int, forceRefresh bool) (GenericProviderDashboard, error) {
	if !slices.Contains(AllProviders, provider) {
		return GenericProviderDashboard{}, storage.ErrInvalid
	}
	if days != 7 && days != 28 && days != 90 {
		days = 28
	}
	view, err := s.ConnectionView(ctx, siteID, provider)
	if err != nil {
		return GenericProviderDashboard{}, err
	}
	today := s.siteToday(ctx, siteID)
	dash := GenericProviderDashboard{
		Connection: view,
		Days:       days,
		FirstParty: s.firstPartyStats(ctx, siteID, provider, days, today),
	}
	conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, provider)
	if err != nil {
		return dash, nil
	}
	var cfg GenericProviderConfig
	_ = json.Unmarshal(conn.ConfigJSON, &cfg)
	var sec GenericProviderSecrets
	_ = s.secrets.OpenJSON(siteID, provider, conn.SecretsEnc, &sec)

	// Inherit tag_id / destination from linked consent service when not repeated in provider config.
	tagID := ""
	tagDest := ""
	if len(view.LinkedServices) > 0 {
		tagID = view.LinkedServices[0].TagID
		tagDest = view.LinkedServices[0].Destination
	}

	rangeKey := liveRangeKey(conn, days, tagID, tagDest)
	if provider == ProviderPlausible {
		// Invalidate old preset reports without creating a cache row for every date.
		rangeKey = liveRangeKey(conn, days, tagID, "custom/"+today.Location().String()+"/"+tagDest)
	}
	var cached ExternalLiveStats
	if !forceRefresh && s.readCache(ctx, siteID, provider, "live", rangeKey, &cached) &&
		(provider != ProviderPlausible || !today.IsZero() && !cached.FetchedAt.Before(today)) {
		cached.Cached = true
		dash.Live = &cached
		return dash, nil
	}

	var fresh *ExternalLiveStats
	var fetchErr error
	switch provider {
	case ProviderMeta:
		if sec.AccessToken != "" {
			fresh, fetchErr = s.FetchMetaStats(ctx, sec.AccessToken, tagID, cfg.AdAccountID, days)
		}
	case ProviderPlausible:
		if sec.APIKey != "" {
			domain := cfg.Domain
			if domain == "" {
				domain = tagID
			}
			fresh, fetchErr = s.fetchPlausibleStats(ctx, sec.APIKey, domain, cfg.APIHost, days, today)
		}
	case ProviderMatomo:
		if sec.APIKey != "" {
			sid := cfg.SiteID
			if sid == "" {
				sid = tagID
			}
			host := cfg.APIHost
			if host == "" {
				host = tagDest
			}
			fresh, fetchErr = s.FetchMatomoStats(ctx, sec.APIKey, sid, host, days)
		}
	case ProviderUmami:
		if sec.APIKey != "" {
			sid := cfg.SiteID
			if sid == "" {
				sid = tagID
			}
			fresh, fetchErr = s.FetchUmamiStats(ctx, sec.APIKey, sid, cfg.APIHost, days)
		}
	}

	if fetchErr != nil {
		dash.Live = &ExternalLiveStats{Source: provider, Error: fetchErr.Error(), FetchedAt: time.Now().UTC()}
	} else if fresh != nil {
		dash.Live = fresh
		s.writeCache(ctx, siteID, provider, "live", rangeKey, fresh, 30*time.Minute)
	}
	return dash, nil
}

func liveRangeKey(conn storage.AnalyticsProviderConnection, days int, tagID, destination string) string {
	// The connection version covers explicit overrides. Linked tags can change independently.
	identity, _ := json.Marshal([]any{conn.Version, conn.UpdatedAt.UTC(), days, tagID, destination})
	return fmt.Sprintf("%x", sha256.Sum256(identity))
}

func (s *Service) siteToday(ctx context.Context, siteID uuid.UUID) time.Time {
	loc, err := s.store.SiteLocation(ctx, siteID)
	if err != nil {
		return time.Time{}
	}
	if loc == nil {
		loc = time.UTC
	}
	year, month, day := time.Now().In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, loc)
}

func (s *Service) firstPartyStats(ctx context.Context, siteID uuid.UUID, provider string, days int, day time.Time) FirstPartyPlatformStats {
	cat := providerConsentCategory(provider)
	out := FirstPartyPlatformStats{ConsentCategory: cat}
	if day.IsZero() {
		out.ReferralsUnavailable = true
		return out
	}
	if summary, err := s.store.ConsentReceiptsBetween(ctx, siteID, day.AddDate(0, 0, 1-days), day.AddDate(0, 0, 1)); err == nil {
		out.ConsentTotal = summary.Total
		switch cat {
		case "marketing":
			out.ConsentAccepted = summary.Marketing
		case "preferences":
			out.ConsentAccepted = summary.Preferences
		default:
			out.ConsentAccepted = summary.Analytics
		}
		if summary.Total > 0 {
			out.ConsentAcceptRate = (float64(out.ConsentAccepted) / float64(summary.Total)) * 100
		}
	}
	today := storage.SiteDay(day, day.Location())
	start := today - int64(days) + 1
	hosts := make(map[string]int64)
	var current, previous int64
	err := s.store.VisitAnalyticsReferrerDays(ctx, siteID, start-int64(days), today, func(r storage.AnalyticsReferrerDayRow) error {
		if hostMatchesProvider(r.Host, provider) {
			if r.Day >= start {
				hosts[r.Host] += r.Views
				current += r.Views
			} else {
				previous += r.Views
			}
		}
		return nil
	})
	if err != nil {
		out.ReferralsUnavailable = true
		return out
	}
	out.ReferredViews, out.PreviousViews = current, previous
	for host, views := range hosts {
		if views > 0 {
			out.MatchedHosts = append(out.MatchedHosts, BreakdownItem{Label: host, Value: float64(views), Share: float64(views) * 100 / float64(current)})
		}
	}
	slices.SortFunc(out.MatchedHosts, func(a, b BreakdownItem) int {
		if a.Value > b.Value {
			return -1
		}
		if a.Value < b.Value {
			return 1
		}
		return strings.Compare(a.Label, b.Label)
	})
	out.MatchedHosts = out.MatchedHosts[:min(200, len(out.MatchedHosts))]
	return out
}

// RefreshMetricsCache refreshes stale 28-day cached reports for connected
// Google (GA4, Search Console) and Bing Webmaster providers so Prometheus
// /metrics exports remain current without waiting for a Desk visit.
// Clarity (strict daily quota) and PageSpeed are never auto-refreshed.
func (s *Service) RefreshMetricsCache(ctx context.Context, siteID uuid.UUID, publicOrigin string, maxAge time.Duration) {
	if s == nil || s.store == nil || s.secrets == nil || siteID == uuid.Nil {
		return
	}
	if maxAge <= 0 {
		maxAge = 2 * time.Hour
	}
	modules := s.store.Modules(ctx)
	if !modules.On(builtinmodules.Analytics) && !modules.On(builtinmodules.Consent) {
		return
	}

	const rangeKey = "28d"
	if conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderGoogle); err == nil && conn.Enabled {
		var cfg GoogleConfig
		_ = json.Unmarshal(conn.ConfigJSON, &cfg)
		needGA4 := cfg.GA4PropertyID != "" && !s.isCacheFresh(ctx, siteID, ProviderGoogle, "ga4", rangeKey, maxAge)
		needGSC := cfg.SearchConsoleSite != "" && !s.isCacheFresh(ctx, siteID, ProviderGoogle, "search_console", rangeKey, maxAge)
		if needGA4 || needGSC {
			tok, resolvedCfg, _, authErr := s.GoogleAccessToken(ctx, siteID)
			if authErr != nil {
				slog.WarnContext(ctx, "background google analytics token refresh failed", "error", authErr)
			} else {
				if needGA4 && resolvedCfg.GA4PropertyID != "" {
					if fresh, err := s.FetchGA4Report(ctx, tok, resolvedCfg.GA4PropertyID, resolvedCfg.GA4PropertyName, 28); err != nil {
						slog.WarnContext(ctx, "background ga4 cache refresh failed", "error", err)
					} else {
						s.writeCache(ctx, siteID, ProviderGoogle, "ga4", rangeKey, fresh, 30*time.Minute)
					}
				}
				if needGSC && resolvedCfg.SearchConsoleSite != "" {
					if fresh, err := s.FetchSearchConsoleReport(ctx, tok, resolvedCfg.SearchConsoleSite, 28); err != nil {
						slog.WarnContext(ctx, "background search console cache refresh failed", "error", err)
					} else {
						s.writeCache(ctx, siteID, ProviderGoogle, "search_console", rangeKey, fresh, time.Hour)
					}
				}
			}
		}
	}

	if conn, err := s.store.ReadAnalyticsProviderConnection(ctx, siteID, ProviderMicrosoft); err == nil && conn.Enabled {
		var cfg MicrosoftConfig
		_ = json.Unmarshal(conn.ConfigJSON, &cfg)
		var sec MicrosoftSecrets
		if s.secrets.OpenJSON(siteID, ProviderMicrosoft, conn.SecretsEnc, &sec) == nil {
			bingSite := strings.TrimSpace(cfg.BingSiteURL)
			if bingSite == "" {
				bingSite = strings.TrimSpace(publicOrigin)
			}
			if sec.BingAPIKey != "" && bingSite != "" && !s.isCacheFresh(ctx, siteID, ProviderMicrosoft, "bing", rangeKey, maxAge) {
				if fresh, err := s.FetchBingWebmasterReport(ctx, sec.BingAPIKey, bingSite, 28); err != nil {
					slog.WarnContext(ctx, "background bing webmaster cache refresh failed", "error", err)
				} else {
					s.writeCache(ctx, siteID, ProviderMicrosoft, "bing", rangeKey, fresh, time.Hour)
				}
			}
		}
	}
}

func (s *Service) isCacheFresh(ctx context.Context, siteID uuid.UUID, provider, reportKey, rangeKey string, maxAge time.Duration) bool {
	entry, err := s.store.ReadAnalyticsProviderCache(ctx, siteID, provider, reportKey, rangeKey)
	if err != nil || entry.FetchedAt.IsZero() {
		return false
	}
	return time.Since(entry.FetchedAt) < maxAge
}

func (s *Service) readCache(ctx context.Context, siteID uuid.UUID, provider, reportKey, rangeKey string, out any) bool {
	entry, err := s.store.ReadAnalyticsProviderCache(ctx, siteID, provider, reportKey, rangeKey)
	if err != nil || time.Now().UTC().After(entry.ExpiresAt) {
		return false
	}
	return json.Unmarshal(entry.PayloadJSON, out) == nil
}

func (s *Service) writeCache(ctx context.Context, siteID uuid.UUID, provider, reportKey, rangeKey string, value any, ttl time.Duration) {
	raw, err := json.Marshal(value)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	_ = s.store.WriteAnalyticsProviderCache(ctx, siteID, storage.AnalyticsProviderCacheEntry{
		Provider:    provider,
		ReportKey:   reportKey,
		RangeKey:    rangeKey,
		PayloadJSON: raw,
		FetchedAt:   now,
		ExpiresAt:   now.Add(ttl),
	})
}
