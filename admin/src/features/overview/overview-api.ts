import type {Session} from "../../api";
import {moduleOn} from "../../desk/modules";
import {deskTimeZone} from "../../desk-time";
import {defaultFilters} from "../../editorial-calendar";
import {deskHref} from "../../desk/router";
import {canViewAnalytics} from "../analytics/analytics-api";

// What the overview reads, and the shapes it uses of each response. The overview owns
// /content/counts, /content/recent-edits and /site/health; the other addresses belong to the
// features that own those lists and are only read here.

export interface ViewCounts {all: number; mine: number; published: number; drafts: number; scheduled: number; private: number; trash?: number}
export interface TypeCount {type_id: string; key: string; counts: ViewCounts}
export interface ContentCounts {types: TypeCount[]; locales: string[]; missing_translations?: {locale: string; missing: number}[]}

/** The publication state every article row carries. */
export interface ArticleState {
  content_id: string; type_id: string; type_key?: string; locale: string; title: string;
  draft_revision: number; published_revision?: number; visibility?: string;
}
export interface RecentEdit extends ArticleState {modified_at: string; editor: string; scheduled_at?: string}
export interface LibraryItem extends ArticleState {modified_at: string; published_at?: string; scheduled_at?: string}
export interface LibraryPage {items: LibraryItem[]; total: number}
export interface CalendarItem {
  schedule_id: string; content_id: string; title: string; locale: string; due_at: string;
  action: "publish" | "replace" | "withdraw"; state: string;
}
export interface Page<T> {items?: T[]; next?: string}
export interface UserCounts {total: number}
export interface MediaMonths {items?: {month: string; files: number}[]}
export interface MailHealth {
  checked_at: string;
  counts: Partial<Record<"queued" | "leased" | "accepted" | "failed" | "unknown", number>>;
  oldest_due_at?: string;
  workers: {worker_id: string; reported_at: string; transport?: {configuration?: string}}[];
}
export interface BackupStatus {
  latest_complete_at?: string;
  configured: boolean; available: boolean;
  items: {state: "complete" | "incomplete" | "invalid"; this_site: boolean; created_at?: string}[];
}
export interface ThemeSelection {active: {id: string; version: string} | null}
export interface TraceSamples {enabled: boolean; items?: unknown[]}
/** GET /analytics/summary: views for the last 7 days in the site time zone, newest day last. */
export interface AnalyticsSummary {
  enabled: boolean; from: string; to: string; views: number; previous_views: number; listing_views: number; entrances: number;
  days: {date: string; views: number}[];
  top_articles: {content_id: string; locale: string; title: string; path?: string; status: "published" | "unpublished" | "deleted"; type_label?: string; views: number}[];
}
export interface SiteHealth {
  overdue_publication?: string;
  database: {engine: "postgres" | "mysql" | "mariadb"; server_version: string};
  schema: {version: number; required: number; dirty: boolean};
}

/** Whether the overview may read the statistics summary. */
export const readsStatistics = (session: Session) => canViewAnalytics(session) && moduleOn(session, "analytics");

/** Failed publications are counted over this many days, today included. */
export const failedWindowDays = 30;
/** Counts stop at this many items and show "100+". */
export const countLimit = 100;

function shiftDate(date: string, days: number) {
  return new Date(Date.parse(date + "T00:00:00Z") + days * 86_400_000).toISOString().slice(0, 10);
}

/** The addresses of one visit; dates follow the site's time zone, like the calendar. */
export function overviewPaths(userID?: string) {
  const {from: today, through, timezone} = defaultFilters(deskTimeZone());
  const calendar = (query: Record<string, string>) => "/editorial-calendar?" + new URLSearchParams({...query, timezone});
  return {
    timezone,
    counts: "/content/counts",
    reviews: `/reviews?pending=true&limit=${countLimit}`,
    week: calendar({from: today, through, state: "pending"}),
    failed: calendar({from: shiftDate(today, 1 - failedWindowDays), through: today, state: "failed", limit: String(countLimit)}),
    mail: "/mail?state=unknown&limit=50",
    published: "/content?" + new URLSearchParams({page: "1", per_page: "5", status: "published", orderby: "date", order: "desc"}),
    edits: "/content/recent-edits?limit=5",
    drafts: userID ? "/content?" + new URLSearchParams({page: "1", per_page: "3", status: "drafts", author: userID, orderby: "date", order: "desc"}) : null,
    users: "/users/counts",
    media: "/media/files/months",
    health: "/site/health",
    backups: "/backups",
    mailHealth: "/mail/health",
    theme: "/themes/selection",
    traces: "/diagnostics?view=summary",
    analytics: "/analytics/summary",
  };
}
export type OverviewPaths = ReturnType<typeof overviewPaths>;

/** "N" or "N+" for a first page that has more. */
export function pageCount(page: Page<unknown>) {
  return `${page.items?.length ?? 0}${page.next ? "+" : ""}`;
}

export const articleHref = (id: string) => deskHref(`articles/${encodeURIComponent(id)}`);

/** The state an article row shows: live, private, scheduled or draft, and whether its draft is ahead. */
export function articleState(item: ArticleState & {scheduled_at?: string}) {
  const live = item.visibility === "public";
  const state = live ? "published" : item.visibility === "private" ? "private" : item.scheduled_at ? "scheduled" : "draft";
  const ahead = (live || item.visibility === "private") && Number(item.draft_revision) > Number(item.published_revision ?? 0);
  return {state, ahead} as const;
}
