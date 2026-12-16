package provideranalytics

import "time"

// Supported provider hub identifiers.
const (
	ProviderGoogle     = "google"
	ProviderMicrosoft  = "microsoft"
	ProviderMeta       = "meta"
	ProviderLinkedIn   = "linkedin"
	ProviderTikTok     = "tiktok"
	ProviderPinterest  = "pinterest"
	ProviderX          = "x"
	ProviderReddit     = "reddit"
	ProviderSnapchat   = "snapchat"
	ProviderPlausible  = "plausible"
	ProviderMatomo     = "matomo"
	ProviderUmami      = "umami"
	ProviderPostHog    = "posthog"
	ProviderHotjar     = "hotjar"
	ProviderCloudflare = "cloudflare"
)

// AllProviders lists provider hub IDs in menu display order.
var AllProviders = []string{
	ProviderGoogle,
	ProviderMicrosoft,
	ProviderMeta,
	ProviderLinkedIn,
	ProviderTikTok,
	ProviderPinterest,
	ProviderX,
	ProviderReddit,
	ProviderSnapchat,
	ProviderPlausible,
	ProviderMatomo,
	ProviderUmami,
	ProviderPostHog,
	ProviderHotjar,
	ProviderCloudflare,
}

// ProviderForServiceKind maps a consent ServiceKind to its analytics provider hub.
func ProviderForServiceKind(kind string) string {
	switch kind {
	case "ga4", "gtm", "google_ads":
		return ProviderGoogle
	case "clarity", "uet":
		return ProviderMicrosoft
	case "meta_pixel":
		return ProviderMeta
	case "linkedin_insight":
		return ProviderLinkedIn
	case "tiktok_pixel":
		return ProviderTikTok
	case "pinterest_tag":
		return ProviderPinterest
	case "x_pixel":
		return ProviderX
	case "reddit_pixel":
		return ProviderReddit
	case "snapchat_pixel":
		return ProviderSnapchat
	case "plausible":
		return ProviderPlausible
	case "matomo":
		return ProviderMatomo
	case "umami":
		return ProviderUmami
	case "posthog":
		return ProviderPostHog
	case "hotjar":
		return ProviderHotjar
	case "cloudflare_analytics":
		return ProviderCloudflare
	default:
		return ""
	}
}

// GoogleConfig holds non-secret Google integration settings.
type GoogleConfig struct {
	AuthMode             string `json:"auth_mode,omitempty"` // "oauth" or "service_account"
	OAuthClientID        string `json:"oauth_client_id,omitempty"`
	ConnectedEmail       string `json:"connected_email,omitempty"`
	GA4PropertyID        string `json:"ga4_property_id,omitempty"`
	GA4PropertyName      string `json:"ga4_property_name,omitempty"`
	SearchConsoleEnabled bool   `json:"search_console_enabled,omitempty"`
	SearchConsoleSite    string `json:"search_console_site,omitempty"`
	PageSpeedEnabled     bool   `json:"pagespeed_enabled,omitempty"`
	PageSpeedURL         string `json:"pagespeed_url,omitempty"`
	AdsCustomerID        string `json:"ads_customer_id,omitempty"`
}

// GoogleSecrets holds encrypted Google credentials. Never sent back in plain text.
type GoogleSecrets struct {
	OAuthClientSecret  string    `json:"oauth_client_secret,omitempty"`
	OAuthRefreshToken  string    `json:"oauth_refresh_token,omitempty"`
	OAuthAccessToken   string    `json:"oauth_access_token,omitempty"`
	OAuthTokenExpiry   time.Time `json:"oauth_token_expiry,omitzero"`
	ServiceAccountJSON string    `json:"service_account_json,omitempty"`
	PageSpeedAPIKey    string    `json:"pagespeed_api_key,omitempty"`
}

// MicrosoftConfig holds non-secret Microsoft integration settings.
type MicrosoftConfig struct {
	ClarityProjectID string `json:"clarity_project_id,omitempty"`
	BingEnabled      bool   `json:"bing_enabled,omitempty"`
	BingSiteURL      string `json:"bing_site_url,omitempty"`
	UETTagID         string `json:"uet_tag_id,omitempty"`
}

// MicrosoftSecrets holds encrypted Microsoft credentials.
type MicrosoftSecrets struct {
	ClarityAPIToken string `json:"clarity_api_token,omitempty"`
	BingAPIKey      string `json:"bing_api_key,omitempty"`
}

// GenericProviderConfig holds non-secret settings for Meta, LinkedIn, TikTok, Plausible, Matomo, Umami, etc.
type GenericProviderConfig struct {
	AccountID   string `json:"account_id,omitempty"`
	AdAccountID string `json:"ad_account_id,omitempty"`
	APIHost     string `json:"api_host,omitempty"`
	SiteID      string `json:"site_id,omitempty"`
	Domain      string `json:"domain,omitempty"`
}

// GenericProviderSecrets holds encrypted API tokens for non-Google/Microsoft providers.
type GenericProviderSecrets struct {
	AccessToken string `json:"access_token,omitempty"`
	APIKey      string `json:"api_key,omitempty"`
}

// ProviderConnectionView is the safe API projection returned to the Desk (never exposes secret values).
type ProviderConnectionView struct {
	Provider       string          `json:"provider"`
	Enabled        bool            `json:"enabled"`
	Config         map[string]any  `json:"config"`
	HasSecrets     map[string]bool `json:"has_secrets"`
	Connected      bool            `json:"connected"`
	Version        int64           `json:"version"`
	UpdatedAt      time.Time       `json:"updated_at,omitzero"`
	LinkedServices []LinkedTag     `json:"linked_services"`
}

// LinkedTag summarizes a configured consent/measurement tag belonging to a provider.
type LinkedTag struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	TagID       string `json:"tag_id,omitempty"`
	Category    string `json:"category"`
	Enabled     bool   `json:"enabled"`
	Destination string `json:"destination,omitempty"`
}

// MetricComparison holds a metric's current value, previous-period value, and percent change.
type MetricComparison struct {
	Current  float64  `json:"current"`
	Previous float64  `json:"previous"`
	Change   *float64 `json:"change,omitempty"`
}

// TimeSeriesPoint is one daily point comparing current vs previous period.
type TimeSeriesPoint struct {
	Date           string  `json:"date"`
	Value          float64 `json:"value"`
	PreviousValue  float64 `json:"previous_value"`
	Secondary      float64 `json:"secondary,omitempty"`
	PreviousSecond float64 `json:"previous_secondary,omitempty"`
}

// BreakdownItem is a named slice (channel, country, city, device, browser, OS).
type BreakdownItem struct {
	Label     string  `json:"label"`
	Value     float64 `json:"value"`
	Share     float64 `json:"share"`
	Secondary float64 `json:"secondary,omitempty"`
}

// TopPageItem holds page-level performance metrics.
type TopPageItem struct {
	Path           string  `json:"path"`
	Title          string  `json:"title,omitempty"`
	Views          float64 `json:"views"`
	Users          float64 `json:"users,omitempty"`
	Clicks         float64 `json:"clicks,omitempty"`
	Impressions    float64 `json:"impressions,omitempty"`
	CTR            float64 `json:"ctr,omitempty"`
	Position       float64 `json:"position,omitempty"`
	EngagementRate float64 `json:"engagement_rate,omitempty"`
}

// TopQueryItem holds search keyword performance.
type TopQueryItem struct {
	Query       string  `json:"query"`
	Clicks      float64 `json:"clicks"`
	Impressions float64 `json:"impressions"`
	CTR         float64 `json:"ctr"`
	Position    float64 `json:"position"`
}

// VisitorGroupCard models a Site Kit–style audience group card (New vs Returning visitors).
type VisitorGroupCard struct {
	Name           string           `json:"name"`
	Visitors       MetricComparison `json:"visitors"`
	VisitsPerUser  MetricComparison `json:"visits_per_user"`
	PagesPerVisit  MetricComparison `json:"pages_per_visit"`
	Pageviews      MetricComparison `json:"pageviews"`
	PageviewsShare float64          `json:"pageviews_share"`
	TopCities      []BreakdownItem  `json:"top_cities,omitempty"`
	TopContent     []TopPageItem    `json:"top_content,omitempty"`
}

// GA4Report holds GA4 Data API metrics for the Google dashboard.
type GA4Report struct {
	PropertyID          string             `json:"property_id"`
	PropertyName        string             `json:"property_name,omitempty"`
	Days                int                `json:"days"`
	Visitors            MetricComparison   `json:"visitors"`
	NewVisitors         MetricComparison   `json:"new_visitors"`
	ReturningVisitors   MetricComparison   `json:"returning_visitors"`
	ReturningShare      float64            `json:"returning_share"`
	Sessions            MetricComparison   `json:"sessions"`
	Pageviews           MetricComparison   `json:"pageviews"`
	EngagementRate      MetricComparison   `json:"engagement_rate"`
	AvgSessionDuration  MetricComparison   `json:"avg_session_duration"`
	KeyEvents           MetricComparison   `json:"key_events"`
	TopTrafficSource    *BreakdownItem     `json:"top_traffic_source,omitempty"`
	MostEngagedSource   *BreakdownItem     `json:"most_engaged_source,omitempty"`
	TopConvertingSource *BreakdownItem     `json:"top_converting_source,omitempty"`
	Series              []TimeSeriesPoint  `json:"series"`
	Channels            []BreakdownItem    `json:"channels"`
	Locations           []BreakdownItem    `json:"locations"`
	Devices             []BreakdownItem    `json:"devices"`
	TopContent          []TopPageItem      `json:"top_content"`
	VisitorGroups       []VisitorGroupCard `json:"visitor_groups"`
	FetchedAt           time.Time          `json:"fetched_at"`
	Cached              bool               `json:"cached"`
	Error               string             `json:"error,omitempty"`
}

// SearchConsoleReport holds Google Search Console metrics.
type SearchConsoleReport struct {
	SiteURL     string            `json:"site_url"`
	Days        int               `json:"days"`
	Clicks      MetricComparison  `json:"clicks"`
	Impressions MetricComparison  `json:"impressions"`
	CTR         MetricComparison  `json:"ctr"`
	Position    MetricComparison  `json:"position"`
	Series      []TimeSeriesPoint `json:"series"`
	TopQueries  []TopQueryItem    `json:"top_queries"`
	TopPages    []TopPageItem     `json:"top_pages"`
	Devices     []BreakdownItem   `json:"devices"`
	FetchedAt   time.Time         `json:"fetched_at"`
	Cached      bool              `json:"cached"`
	Error       string            `json:"error,omitempty"`
}

// PageSpeedVital holds one Core Web Vital metric.
type PageSpeedVital struct {
	ID           string  `json:"id"`
	Label        string  `json:"label"`
	DisplayValue string  `json:"display_value"`
	NumericValue float64 `json:"numeric_value"`
	Rating       string  `json:"rating"` // "good", "needs-improvement", "poor"
}

// PageSpeedOpportunity holds an actionable diagnostic suggestion.
type PageSpeedOpportunity struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	DisplayValue string `json:"display_value,omitempty"`
	Score        int    `json:"score"`
}

// PageSpeedStrategyReport holds Mobile or Desktop PageSpeed Insights results.
type PageSpeedStrategyReport struct {
	Strategy      string                 `json:"strategy"`
	URL           string                 `json:"url"`
	Performance   int                    `json:"performance"`
	Accessibility int                    `json:"accessibility"`
	BestPractices int                    `json:"best_practices"`
	SEO           int                    `json:"seo"`
	Vitals        []PageSpeedVital       `json:"vitals"`
	Opportunities []PageSpeedOpportunity `json:"opportunities"`
	FetchedAt     time.Time              `json:"fetched_at"`
	Cached        bool                   `json:"cached"`
	Error         string                 `json:"error,omitempty"`
}

// PageSpeedReport groups Mobile and Desktop PageSpeed results.
type PageSpeedReport struct {
	URL     string                   `json:"url"`
	Mobile  *PageSpeedStrategyReport `json:"mobile,omitempty"`
	Desktop *PageSpeedStrategyReport `json:"desktop,omitempty"`
}

// ClarityUXSignal represents a behavioral friction metric from Microsoft Clarity.
type ClarityUXSignal struct {
	Key         string  `json:"key"`
	Label       string  `json:"label"`
	Count       float64 `json:"count"`
	SessionRate float64 `json:"session_rate"`
}

// ClarityReport holds Microsoft Clarity Live Insights API metrics.
type ClarityReport struct {
	ProjectID        string            `json:"project_id"`
	Days             int               `json:"days"`
	Sessions         float64           `json:"sessions"`
	DistinctUsers    float64           `json:"distinct_users"`
	PagesPerSession  float64           `json:"pages_per_session"`
	TotalTimeSec     float64           `json:"total_time_sec"`
	ActiveTimeSec    float64           `json:"active_time_sec"`
	AvgScrollDepth   float64           `json:"avg_scroll_depth"`
	UXSignals        []ClarityUXSignal `json:"ux_signals"`
	TopPages         []TopPageItem     `json:"top_pages"`
	Referrers        []BreakdownItem   `json:"referrers"`
	Devices          []BreakdownItem   `json:"devices"`
	Countries        []BreakdownItem   `json:"countries"`
	Browsers         []BreakdownItem   `json:"browsers"`
	OperatingSystems []BreakdownItem   `json:"operating_systems"`
	FetchedAt        time.Time         `json:"fetched_at"`
	ExpiresAt        time.Time         `json:"expires_at,omitzero"`
	Cached           bool              `json:"cached"`
	Error            string            `json:"error,omitempty"`
}

// BingWebmasterReport holds Bing Webmaster Tools API metrics.
type BingWebmasterReport struct {
	SiteURL      string            `json:"site_url"`
	Clicks       MetricComparison  `json:"clicks"`
	Impressions  MetricComparison  `json:"impressions"`
	CTR          MetricComparison  `json:"ctr"`
	Position     MetricComparison  `json:"position"`
	Series       []TimeSeriesPoint `json:"series"`
	TopQueries   []TopQueryItem    `json:"top_queries"`
	TopPages     []TopPageItem     `json:"top_pages"`
	CrawlErrors  int64             `json:"crawl_errors"`
	IndexedPages int64             `json:"indexed_pages"`
	FetchedAt    time.Time         `json:"fetched_at"`
	Cached       bool              `json:"cached"`
	Error        string            `json:"error,omitempty"`
}

// FirstPartyPlatformStats holds Pressprout's own server-side referrer & consent metrics for a provider.
type FirstPartyPlatformStats struct {
	ReferralsUnavailable bool            `json:"referrals_unavailable,omitempty"`
	ReferredViews        int64           `json:"referred_views"`
	PreviousViews        int64           `json:"previous_views"`
	MatchedHosts         []BreakdownItem `json:"matched_hosts"`
	ConsentCategory      string          `json:"consent_category"`
	ConsentTotal         int64           `json:"consent_total"`
	ConsentAccepted      int64           `json:"consent_accepted"`
	ConsentAcceptRate    float64         `json:"consent_accept_rate"`
}

// ExternalLiveStats holds normalized metrics returned by Meta, Plausible, Matomo, Umami, etc.
type ExternalLiveStats struct {
	Source     string            `json:"source"`
	Metrics    []NamedStat       `json:"metrics"`
	Series     []TimeSeriesPoint `json:"series,omitempty"`
	TopPages   []TopPageItem     `json:"top_pages,omitempty"`
	Breakdowns []BreakdownItem   `json:"breakdowns,omitempty"`
	FetchedAt  time.Time         `json:"fetched_at"`
	Cached     bool              `json:"cached"`
	Error      string            `json:"error,omitempty"`
}

// NamedStat is one headline KPI tile for generic external providers.
type NamedStat struct {
	Key    string   `json:"key"`
	Label  string   `json:"label"`
	Value  string   `json:"value"`
	Change *float64 `json:"change,omitempty"`
}

// GoogleDashboard is the full response payload for Analytics › Google.
type GoogleDashboard struct {
	AuthFailed    bool                    `json:"auth_failed,omitempty"`
	Connection    ProviderConnectionView  `json:"connection"`
	Days          int                     `json:"days"`
	GA4           *GA4Report              `json:"ga4,omitempty"`
	SearchConsole *SearchConsoleReport    `json:"search_console,omitempty"`
	PageSpeed     *PageSpeedReport        `json:"pagespeed,omitempty"`
	FirstParty    FirstPartyPlatformStats `json:"first_party"`
}

// MicrosoftDashboard is the full response payload for Analytics › Microsoft.
type MicrosoftDashboard struct {
	Connection ProviderConnectionView  `json:"connection"`
	Days       int                     `json:"days"`
	Clarity    *ClarityReport          `json:"clarity,omitempty"`
	Bing       *BingWebmasterReport    `json:"bing,omitempty"`
	FirstParty FirstPartyPlatformStats `json:"first_party"`
}

// GenericProviderDashboard is the full response payload for Meta, LinkedIn, TikTok, Plausible, Matomo, etc.
type GenericProviderDashboard struct {
	Connection ProviderConnectionView  `json:"connection"`
	Days       int                     `json:"days"`
	Live       *ExternalLiveStats      `json:"live,omitempty"`
	FirstParty FirstPartyPlatformStats `json:"first_party"`
}

// DiscoveredGoogleProperty represents a GA4 property discovered via the Analytics Admin API.
type DiscoveredGoogleProperty struct {
	PropertyID  string `json:"property_id"`
	DisplayName string `json:"display_name"`
	AccountName string `json:"account_name,omitempty"`
}

// DiscoveredSearchSite represents a Search Console site discovered via the Webmasters API.
type DiscoveredSearchSite struct {
	SiteURL         string `json:"site_url"`
	PermissionLevel string `json:"permission_level"`
}

// GoogleDiscoveryResult lists GA4 properties and Search Console sites accessible by the current credentials.
type GoogleDiscoveryResult struct {
	Properties []DiscoveredGoogleProperty `json:"properties"`
	Sites      []DiscoveredSearchSite     `json:"sites"`
	Errors     []string                   `json:"errors,omitempty"`
}

func computeChange(current, previous float64) *float64 {
	if previous == 0 {
		if current == 0 {
			z := 0.0
			return &z
		}
		return nil
	}
	v := ((current - previous) / previous) * 100
	return &v
}

func makeComparison(current, previous float64) MetricComparison {
	return MetricComparison{
		Current:  current,
		Previous: previous,
		Change:   computeChange(current, previous),
	}
}
