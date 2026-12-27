import {api} from "../../../api";
import type {ArticleSummary, ContentType, SiteLanguages} from "../../../api";
import {publicURLDisplay, suggestedArticlePath} from "../../settings/permalinks";
import {filtersRequest, libraryRequest} from "./library-query";
import type {LibraryQuery} from "./library-query";

// The numbered article list (GET /api/v1/content?page=…) and its counts and filter choices
// (GET /api/v1/content/filters). Fields beyond ArticleSummary are optional so the list still
// renders the summaries an older server or a test double returns.

export type LibraryState = "published" | "private" | "scheduled" | "draft";

export interface LibraryTranslation {content_id: string; locale: string; title: string; state: LibraryState}
export interface LibraryTerm {term_id: string; label: string}

export interface LibraryItem extends ArticleSummary {
  slug?: string;
  owner_id?: string;
  author?: string;
  modified_at?: string;
  published_at?: string;
  scheduled_at?: string;
  schedule_generation?: number;
  schedule_action?: "publish" | "replace" | "withdraw" | string;
  categories?: LibraryTerm[];
  translations?: LibraryTranslation[];
}

export interface LibraryPage {items: LibraryItem[]; total: number}

export interface LibraryCounts {
  all: number; mine: number; published: number; drafts: number; scheduled: number; private: number; trash?: number;
}

export interface LibraryFilters {
  next?: string;
  counts?: LibraryCounts;
  authors: {user_id: string; username: string}[];
  months: string[];
  locales: string[];
  categories: {term_id: string; labels: Record<string, string>}[];
}

export const noLibraryFilters: LibraryFilters = {authors: [], months: [], locales: [], categories: []};

export async function loadLibraryPage(query: LibraryQuery, perPage: number, signal: AbortSignal, typeID?: string): Promise<LibraryPage> {
  const result = await api<{items?: LibraryItem[]; total?: number}>(`/content?${libraryRequest(query, perPage, typeID)}`, "GET", undefined, undefined, signal);
  const items = result.items ?? [];
  return {items, total: typeof result.total === "number" ? result.total : items.length};
}

/** Counts and choices are a convenience: without them the list still works, unfiltered by them. */
export async function loadLibraryFilters(query: LibraryQuery, signal: AbortSignal, previous: LibraryFilters = noLibraryFilters, typeID?: string): Promise<LibraryFilters> {
  const params = new URLSearchParams(filtersRequest(query, typeID));
  if (previous.next) params.set("after", previous.next);
  const search = params.toString();
  const result = await api<Partial<LibraryFilters>>(`/content/filters${search ? `?${search}` : ""}`, "GET", undefined, undefined, signal);
  const list = <T>(value: T[] | undefined) => Array.isArray(value) ? value : [];
  const counts = result.counts && typeof result.counts.all === "number" ? result.counts : undefined;
  if (result.next && result.next === previous.next) throw new Error("Invalid filter cursor.");
  const authors = [...previous.authors, ...list(result.authors)];
  const categories = [...previous.categories, ...list(result.categories)];
  return {counts, next: result.next, locales: list(result.locales),
    authors: [...new Map(authors.map(author => [author.user_id, author])).values()],
    months: [...new Set([...previous.months, ...list(result.months)])],
    categories: [...new Map(categories.map(term => [term.term_id, term])).values()]};
}

/** Where the article stands: live, live behind a password, waiting for its schedule, or a draft. */
export function libraryState(item: Pick<LibraryItem, "visibility" | "published_revision" | "scheduled_at">): LibraryState {
  if (item.published_revision && item.visibility === "public") return "published";
  if (item.published_revision && item.visibility === "private") return "private";
  if (item.scheduled_at) return "scheduled";
  return "draft";
}

/** The draft has revisions after the live one. */
export function hasUnpublishedChanges(item: Pick<LibraryItem, "published_revision" | "draft_revision">): boolean {
  return !!item.published_revision && item.draft_revision > item.published_revision;
}

/** The public address of a live article, preferring the server-computed public_url. */
export function publicArticleURL(item: Pick<LibraryItem, "visibility" | "published_revision" | "path" | "public_url">, origin: string | undefined, languages?: SiteLanguages): string | undefined {
  if (item.visibility !== "public" || !item.published_revision) return undefined;
  if (item.public_url && /^https?:\/\//i.test(item.public_url)) return item.public_url;
  if (!origin || !/^https?:\/\//i.test(origin) || !item.path?.startsWith("/") || item.path.startsWith("//")) return undefined;
  return languages ? publicURLDisplay(origin, item.path, languages) : (() => {
    try { return new URL(item.path.split("/").map(encodeURIComponent).join("/"), origin).href; }
    catch { return undefined; }
  })();
}

/** What the type's permalink template needs besides the article. */
export interface PathContext {types: readonly ContentType[]; timeZone?: string; defaultLocale?: string}

/**
 * The path a first publication uses when the article has none: the one the Publish box suggests from
 * the type's permalink template, or /locale/slug when the template cannot be filled.
 */
export function defaultArticlePath(item: Pick<LibraryItem, "locale" | "slug" | "path" | "last_path" | "content_id" | "type_id">, context: PathContext): string {
  if (item.path) return item.path;
  if (item.last_path) return item.last_path;
  const slug = (item.slug ?? "").trim() || item.content_id;
  const type = context.types.find(type => type.type_id === item.type_id);
  return suggestedArticlePath(type, item.locale, slug, context.timeZone, undefined, context.defaultLocale) || `/${item.locale}/${slug}`;
}
