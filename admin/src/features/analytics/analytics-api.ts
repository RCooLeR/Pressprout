import {api, APIError, can} from "../../api";
import type {Session} from "../../api";

// The Analytics endpoints. Reads need a site-wide operator, editor or publisher grant and the
// collection setting an operator; the server checks both on each request. Counts are daily totals
// without visitor data: no IP address, browser, cookie or full referrer is ever stored.

export interface Totals {
  views: number;
  listing_views: number;
  search_views: number;
  social_views: number;
  referred_views: number;
  direct_views: number;
  internal_views: number;
  other_referrer_views: number;
  searches: number;
  empty_searches: number;
  other_searches: number;
  bot_requests: number;
}

// Days are counted in the site time zone. Entrances are the page views that arrived from another
// site or with no referrer (direct_views + referred_views).
export interface DayTotals extends Totals {date: string; not_found_expired?: boolean; not_found: number; entrances: number}
export interface RangeTotals extends Totals {not_found: number; entrances: number}

export type ArticleStatus = "published" | "unpublished" | "deleted";

export interface ArticleViews {
  content_id: string;
  locale: string;
  title: string;
  path?: string;
  status: ArticleStatus;
  type_label?: string;
  views: number;
}

export type ReferrerCategory = "search" | "social" | "other";
export interface ReferrerViews {host: string; views: number; category: ReferrerCategory}
export type ListingKind = "home" | "archive" | "posts" | "type" | "term";
/** A listing page. ref: "" for home and archive, the posts page's content id, "namespace/key" for a type, the term id. */
export interface Listing {kind: ListingKind; ref: string; locale: string; views: number; title?: string; group?: string}
export interface SearchTerm {locale: string; term: string; searches: number; empty: number}

export interface Overview {
  not_found_monitor: boolean;
  from: string;
  to: string;
  comparison_available: boolean;
  previous_from: string;
  previous_to: string;
  totals: RangeTotals;
  previous: RangeTotals;
  days: DayTotals[];
  top_articles: ArticleViews[];
  top_listings: Listing[];
  top_referrers: ReferrerViews[];
  top_searches: SearchTerm[];
  hidden_terms: number;
  hidden_searches: number;
  retention: {not_found_from: string; search_from: string; days: number; search_days: number; not_found_days: number; term_threshold: number};
}

interface Page<T> {from: string; to: string; page: number; per_page: number; total: number; items: T[]}
export type ArticlesPage = Page<ArticleViews>;
export interface ReferrersPage extends Page<ReferrerViews> {
  totals: Totals;
  categories: {search: number; social: number; direct: number; other: number};
  entrances: number;
}
export interface ListingsPage extends Page<Listing> {listing_views: number}
export interface SearchesPage extends Page<SearchTerm> {
  search_from: string;
  hidden_terms: number; hidden_searches: number; searches: number; empty_searches: number; other_searches: number; threshold: number; search_days: number;
}

export interface ArticleStats {
  content_id: string;
  from: string;
  to: string;
  items: ArticleViews[];
  comparison_available: boolean;
  days: {date: string; views: number; by_item: number[]}[];
  previous_views: number;
}

export interface NotFoundStats {
  enabled: boolean;
  from: string;
  to: string;
  total: number;
  days: {date: string; hits: number}[];
  items: {path: string; hits: number; last_seen: string}[];
  can_redirect: boolean;
}

/** The 404 monitor switch and site-level excluded IPs; statistics follow the Analytics module (Settings › Modules). */
export interface CollectionSetting {not_found_monitor: boolean; excluded_ips: string; version: number}

/** Current browser exclusion cookie state and server-resolved caller IP status. */
export interface BrowserExclusionStatus {
  excluded: boolean;
  cookie_name: string;
  shared_origin: boolean;
  client_address: string;
  client_ip_excluded: boolean;
  env_excluded_ips: string;
}

/** The summary the Overview dashboard widget reads: views for the last 7 days in the site time zone. */
export interface Summary {
  from: string;
  to: string;
  views: number;
  listing_views: number;
  entrances: number;
  previous_views: number;
  days: {date: string; views: number}[];
  top_articles: ArticleViews[];
}

export interface Range {from: string; to: string}
export interface AnnouncementDay {date: string; views: number; clicks: number; dismissals: number}
export interface AnnouncementReport extends Range {
  items: {id: string; label: string; days: AnnouncementDay[]}[];
}
export type ExportReport = "days" | "articles" | "listings" | "referrers" | "searches";

function query(values: Readonly<Record<string, string | number | undefined>>) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) if (value !== undefined && value !== "") params.set(key, String(value));
  const text = params.toString();
  return text ? "?" + text : "";
}

/** Whether the reader may open Analytics. */
export function canViewAnalytics(session: Session) {
  return can(session, "analytics");
}

export function accessLost(error: unknown) {
  return error instanceof APIError && (error.status === 401 || error.status === 403);
}

export const readOverview = (range: Range, signal?: AbortSignal) =>
  api<Overview>("/analytics/overview" + query({from: range.from, to: range.to}), "GET", undefined, undefined, signal);

export const readArticles = (range: Range, page: number, perPage: number, locale: string, signal?: AbortSignal) =>
  api<ArticlesPage>("/analytics/articles" + query({from: range.from, to: range.to, page, per_page: perPage, locale}), "GET", undefined, undefined, signal);

export const readArticle = (id: string, range: Range, signal?: AbortSignal) =>
  api<ArticleStats>(`/analytics/articles/${encodeURIComponent(id)}` + query({from: range.from, to: range.to}), "GET", undefined, undefined, signal);

export const readListings = (range: Range, page: number, perPage: number, signal?: AbortSignal) =>
  api<ListingsPage>("/analytics/listings" + query({from: range.from, to: range.to, page, per_page: perPage}), "GET", undefined, undefined, signal);

export const readAnnouncements = (range: Range, signal?: AbortSignal) =>
  api<AnnouncementReport>("/analytics/announcements" + query({from: range.from, to: range.to}), "GET", undefined, undefined, signal);

export const readReferrers = (range: Range, page: number, perPage: number, signal?: AbortSignal) =>
  api<ReferrersPage>("/analytics/referrers" + query({from: range.from, to: range.to, page, per_page: perPage}), "GET", undefined, undefined, signal);

export const readSearches = (range: Range, page: number, perPage: number, emptyFirst: boolean, signal?: AbortSignal) =>
  api<SearchesPage>("/analytics/searches" + query({from: range.from, to: range.to, page, per_page: perPage, sort: emptyFirst ? "empty" : ""}),
    "GET", undefined, undefined, signal);

export const readNotFound = (signal?: AbortSignal) => api<NotFoundStats>("/analytics/not-found", "GET", undefined, undefined, signal);

export const readSetting = (signal?: AbortSignal) => api<CollectionSetting>("/analytics/settings", "GET", undefined, undefined, signal);

export const saveSetting = (notFoundMonitor: boolean, excludedIPs: string, version: number) =>
  api<CollectionSetting>("/analytics/settings", "PUT", {not_found_monitor: notFoundMonitor, excluded_ips: excludedIPs}, version);

export const readBrowserExclusion = (signal?: AbortSignal) =>
  api<BrowserExclusionStatus>("/analytics/browser-exclusion", "GET", undefined, undefined, signal);

export const saveBrowserExclusion = (excluded: boolean) =>
  api<BrowserExclusionStatus>("/analytics/browser-exclusion", "PUT", {excluded});

export function exportHref(report: ExportReport, range: Range) {
  return "/api/v1/analytics/export.csv" + query({report, from: range.from, to: range.to});
}
