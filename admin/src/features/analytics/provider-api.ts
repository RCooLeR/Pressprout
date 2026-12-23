import {api, can} from "../../api";
import type {Session} from "../../api";
import {moduleOn} from "../../desk/modules";

export type ProviderID =
  | "google"
  | "microsoft"
  | "meta"
  | "linkedin"
  | "tiktok"
  | "pinterest"
  | "x"
  | "reddit"
  | "snapchat"
  | "plausible"
  | "matomo"
  | "umami"
  | "posthog"
  | "hotjar"
  | "cloudflare";

/** Whether the reader manages the visitor tags and declared services, which belong to the Consent module. */
export const managesVisitorTags = (session: Session) => can(session, "settings") && moduleOn(session, "consent");

export interface ProviderMeta {
  id: ProviderID;
  name: string;
  badge: string;
  badgeBg: string;
  badgeColor: string;
  consoleLabel: string;
  consoleURL: string;
  supportsLiveAPI: boolean;
  apiKind?: "google" | "microsoft" | "meta" | "plausible" | "matomo" | "umami";
  apiHelp?: string;
}

export const providerCatalog: Readonly<Record<ProviderID, ProviderMeta>> = {
  google: {
    id: "google", name: "Google", badge: "G", badgeBg: "#e8f0fe", badgeColor: "#1a73e8",
    consoleLabel: "Google Analytics", consoleURL: "https://analytics.google.com/",
    supportsLiveAPI: true, apiKind: "google",
  },
  microsoft: {
    id: "microsoft", name: "Microsoft", badge: "MS", badgeBg: "#e6f4fb", badgeColor: "#0a7ab8",
    consoleLabel: "Microsoft Clarity", consoleURL: "https://clarity.microsoft.com/",
    supportsLiveAPI: true, apiKind: "microsoft",
  },
  meta: {
    id: "meta", name: "Meta", badge: "Meta", badgeBg: "#e7f3ff", badgeColor: "#1877f2",
    consoleLabel: "Meta Events Manager", consoleURL: "https://business.facebook.com/events_manager2",
    supportsLiveAPI: true, apiKind: "meta",
    apiHelp: "Connect a Meta System User Access Token (and optional Ad Account ID) to pull live Pixel events and Ad Insights.",
  },
  linkedin: {
    id: "linkedin", name: "LinkedIn", badge: "in", badgeBg: "#e8f1f8", badgeColor: "#0a66c2",
    consoleLabel: "LinkedIn Campaign Manager", consoleURL: "https://www.linkedin.com/campaignmanager",
    supportsLiveAPI: false,
    apiHelp: "Tracks consent status, LinkedIn Insight Tag health, and first-party referral traffic from LinkedIn.",
  },
  tiktok: {
    id: "tiktok", name: "TikTok", badge: "TT", badgeBg: "#f3e8ff", badgeColor: "#6b21a8",
    consoleLabel: "TikTok Events Manager", consoleURL: "https://ads.tiktok.com/i18n/events_manager",
    supportsLiveAPI: false,
    apiHelp: "Tracks consent status, TikTok Pixel health, and first-party referral traffic from TikTok.",
  },
  pinterest: {
    id: "pinterest", name: "Pinterest", badge: "Pin", badgeBg: "#fde8e8", badgeColor: "#bd081c",
    consoleLabel: "Pinterest Ads Manager", consoleURL: "https://ads.pinterest.com/",
    supportsLiveAPI: false,
  },
  x: {
    id: "x", name: "X (Twitter)", badge: "X", badgeBg: "#eef0f2", badgeColor: "#111827",
    consoleLabel: "X Ads Manager", consoleURL: "https://ads.x.com/",
    supportsLiveAPI: false,
  },
  reddit: {
    id: "reddit", name: "Reddit", badge: "r/", badgeBg: "#fff1eb", badgeColor: "#d93a00",
    consoleLabel: "Reddit Ads Manager", consoleURL: "https://ads.reddit.com/",
    supportsLiveAPI: false,
  },
  snapchat: {
    id: "snapchat", name: "Snapchat", badge: "Snap", badgeBg: "#fef9c3", badgeColor: "#854d0e",
    consoleLabel: "Snapchat Ads Manager", consoleURL: "https://ads.snapchat.com/",
    supportsLiveAPI: false,
  },
  plausible: {
    id: "plausible", name: "Plausible", badge: "PL", badgeBg: "#eef2ff", badgeColor: "#4f46e5",
    consoleLabel: "Plausible Dashboard", consoleURL: "https://plausible.io/",
    supportsLiveAPI: true, apiKind: "plausible",
    apiHelp: "Add a Plausible Stats API key to load live visitors, pageviews, bounce rate, and top pages right inside Pressprout.",
  },
  matomo: {
    id: "matomo", name: "Matomo", badge: "MT", badgeBg: "#e0f2fe", badgeColor: "#0369a1",
    consoleLabel: "Matomo Analytics", consoleURL: "https://matomo.org/",
    supportsLiveAPI: true, apiKind: "matomo",
    apiHelp: "Add a Matomo auth token (token_auth) to pull live visits, unique visitors, and bounce rate from your Matomo instance.",
  },
  umami: {
    id: "umami", name: "Umami", badge: "UM", badgeBg: "#f3f4f6", badgeColor: "#1f2937",
    consoleLabel: "Umami Cloud", consoleURL: "https://cloud.umami.is/",
    supportsLiveAPI: true, apiKind: "umami",
    apiHelp: "Add an Umami API key (and optional self-hosted API base URL) to pull live website stats.",
  },
  posthog: {
    id: "posthog", name: "PostHog", badge: "PH", badgeBg: "#fef3c7", badgeColor: "#b45309",
    consoleLabel: "PostHog App", consoleURL: "https://app.posthog.com/",
    supportsLiveAPI: false,
  },
  hotjar: {
    id: "hotjar", name: "Hotjar", badge: "HJ", badgeBg: "#fee2e2", badgeColor: "#dc2626",
    consoleLabel: "Hotjar Dashboard", consoleURL: "https://insights.hotjar.com/",
    supportsLiveAPI: false,
  },
  cloudflare: {
    id: "cloudflare", name: "Cloudflare", badge: "CF", badgeBg: "#ffedd5", badgeColor: "#c2410c",
    consoleLabel: "Cloudflare Web Analytics", consoleURL: "https://dash.cloudflare.com/",
    supportsLiveAPI: false,
  },
};

export const orderedProviders: readonly ProviderID[] = [
  "google", "microsoft", "meta", "linkedin", "tiktok",
  "pinterest", "x", "reddit", "snapchat",
  "plausible", "matomo", "umami", "posthog", "hotjar", "cloudflare",
];

export interface LinkedTag {
  id: string;
  kind: string;
  name: string;
  tag_id?: string;
  category: string;
  enabled: boolean;
  destination?: string;
}

export interface ProviderConnectionView {
  provider: ProviderID;
  enabled: boolean;
  config: Record<string, unknown>;
  has_secrets: Record<string, boolean>;
  connected: boolean;
  version: number;
  updated_at?: string;
  linked_services: LinkedTag[];
}

export interface MetricComparison {
  current: number;
  previous: number;
  change?: number;
}

export interface TimeSeriesPoint {
  date: string;
  value: number;
  previous_value: number;
  secondary?: number;
  previous_secondary?: number;
}

export interface BreakdownItem {
  label: string;
  value: number;
  share: number;
  secondary?: number;
}

export interface TopPageItem {
  path: string;
  title?: string;
  views: number;
  users?: number;
  clicks?: number;
  impressions?: number;
  ctr?: number;
  position?: number;
  engagement_rate?: number;
}

export interface TopQueryItem {
  query: string;
  clicks: number;
  impressions: number;
  ctr: number;
  position: number;
}

export interface VisitorGroupCard {
  name: string;
  visitors: MetricComparison;
  visits_per_user: MetricComparison;
  pages_per_visit: MetricComparison;
  pageviews: MetricComparison;
  pageviews_share: number;
  top_cities?: BreakdownItem[];
  top_content?: TopPageItem[];
}

export interface GA4Report {
  property_id: string;
  property_name?: string;
  days: number;
  visitors: MetricComparison;
  new_visitors: MetricComparison;
  returning_visitors: MetricComparison;
  returning_share: number;
  sessions: MetricComparison;
  pageviews: MetricComparison;
  engagement_rate: MetricComparison;
  avg_session_duration: MetricComparison;
  key_events: MetricComparison;
  top_traffic_source?: BreakdownItem;
  most_engaged_source?: BreakdownItem;
  top_converting_source?: BreakdownItem;
  series: TimeSeriesPoint[];
  channels: BreakdownItem[];
  locations: BreakdownItem[];
  devices: BreakdownItem[];
  top_content: TopPageItem[];
  visitor_groups: VisitorGroupCard[];
  fetched_at: string;
  cached: boolean;
  error?: string;
}

export interface SearchConsoleReport {
  site_url: string;
  days: number;
  clicks: MetricComparison;
  impressions: MetricComparison;
  ctr: MetricComparison;
  position: MetricComparison;
  series: TimeSeriesPoint[];
  top_queries: TopQueryItem[];
  top_pages: TopPageItem[];
  devices: BreakdownItem[];
  fetched_at: string;
  cached: boolean;
  error?: string;
}

export interface PageSpeedVital {
  id: string;
  label: string;
  display_value: string;
  numeric_value: number;
  rating: "good" | "needs-improvement" | "poor";
}

export interface PageSpeedOpportunity {
  id: string;
  title: string;
  display_value?: string;
  score: number;
}

export interface PageSpeedStrategyReport {
  strategy: "mobile" | "desktop";
  url: string;
  performance: number;
  accessibility: number;
  best_practices: number;
  seo: number;
  vitals: PageSpeedVital[];
  opportunities: PageSpeedOpportunity[];
  fetched_at: string;
  cached: boolean;
  error?: string;
}

export interface PageSpeedReport {
  url: string;
  mobile?: PageSpeedStrategyReport;
  desktop?: PageSpeedStrategyReport;
}

export interface ClarityUXSignal {
  key: string;
  label: string;
  count: number;
  session_rate: number;
}

export interface ClarityReport {
  project_id: string;
  days: number;
  sessions: number;
  distinct_users: number;
  pages_per_session: number;
  total_time_sec: number;
  active_time_sec: number;
  avg_scroll_depth: number;
  ux_signals: ClarityUXSignal[];
  top_pages: TopPageItem[];
  referrers: BreakdownItem[];
  devices: BreakdownItem[];
  countries: BreakdownItem[];
  browsers: BreakdownItem[];
  operating_systems: BreakdownItem[];
  fetched_at: string;
  expires_at?: string;
  cached: boolean;
  error?: string;
}

export interface BingWebmasterReport {
  site_url: string;
  clicks: MetricComparison;
  impressions: MetricComparison;
  ctr: MetricComparison;
  position: MetricComparison;
  series: TimeSeriesPoint[];
  top_queries: TopQueryItem[];
  top_pages: TopPageItem[];
  crawl_errors: number;
  indexed_pages: number;
  fetched_at: string;
  cached: boolean;
  error?: string;
}

export interface FirstPartyPlatformStats {
  referrals_unavailable?: boolean;
  referred_views: number;
  previous_views: number;
  matched_hosts?: BreakdownItem[];
  consent_category: string;
  consent_total: number;
  consent_accepted: number;
  consent_accept_rate: number;
}

export interface ExternalLiveStats {
  source: string;
  metrics: {key: string; label: string; value: string; change?: number}[];
  series?: TimeSeriesPoint[];
  top_pages?: TopPageItem[];
  breakdowns?: BreakdownItem[];
  fetched_at: string;
  cached: boolean;
  error?: string;
}

export interface GoogleDashboardData {
  auth_failed?: boolean;
  connection: ProviderConnectionView;
  days: number;
  ga4?: GA4Report;
  search_console?: SearchConsoleReport;
  pagespeed?: PageSpeedReport;
  first_party: FirstPartyPlatformStats;
}

export interface MicrosoftDashboardData {
  connection: ProviderConnectionView;
  days: number;
  clarity?: ClarityReport;
  bing?: BingWebmasterReport;
  first_party: FirstPartyPlatformStats;
}

export interface GenericProviderDashboardData {
  connection: ProviderConnectionView;
  days: number;
  live?: ExternalLiveStats;
  first_party: FirstPartyPlatformStats;
}

export interface GoogleDiscoveryResult {
  properties: {property_id: string; display_name: string; account_name?: string}[];
  sites: {site_url: string; permission_level: string}[];
  errors?: string[];
}

export interface SaveProviderPayload {
  enabled?: boolean;
  config?: Record<string, unknown>;
  secrets?: Record<string, string>;
  clear_secrets?: string[];
}

export function listProviderIntegrations(signal?: AbortSignal) {
  return api<{linked: ProviderID[]; providers: ProviderConnectionView[]}>("/analytics/integrations", "GET", undefined, undefined, signal);
}

export function readProviderConnection(provider: ProviderID, signal?: AbortSignal) {
  return api<ProviderConnectionView>(`/analytics/integrations/${provider}`, "GET", undefined, undefined, signal);
}

export function saveProviderConnection(provider: ProviderID, version: number, body: SaveProviderPayload) {
  return api<ProviderConnectionView>(`/analytics/integrations/${provider}`, "PUT", body, version);
}

export function deleteProviderConnection(provider: ProviderID) {
  return api<void>(`/analytics/integrations/${provider}`, "DELETE");
}

export function startGoogleOAuth() {
  return api<{auth_url: string; redirect_uri: string}>("/analytics/integrations/google/oauth/start", "POST", {});
}

export function discoverGoogleProperties() {
  return api<GoogleDiscoveryResult>("/analytics/integrations/google/discover", "GET");
}

export function runGooglePageSpeed(url?: string) {
  return api<PageSpeedReport>("/analytics/integrations/google/pagespeed", "POST", url ? {url} : {});
}

export function readGoogleDashboard(days: number, refresh = false, signal?: AbortSignal) {
  return api<GoogleDashboardData>(`/analytics/integrations/google/dashboard?days=${days}&refresh=${refresh ? "1" : "0"}`, "GET", undefined, undefined, signal);
}

export function readMicrosoftDashboard(days: number, refresh = false, signal?: AbortSignal) {
  return api<MicrosoftDashboardData>(`/analytics/integrations/microsoft/dashboard?days=${days}&refresh=${refresh ? "1" : "0"}`, "GET", undefined, undefined, signal);
}

export function readGenericProviderDashboard(provider: ProviderID, days: number, refresh = false, signal?: AbortSignal) {
  return api<GenericProviderDashboardData>(`/analytics/integrations/${provider}/dashboard?days=${days}&refresh=${refresh ? "1" : "0"}`, "GET", undefined, undefined, signal);
}
