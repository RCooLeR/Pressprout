import {api} from "../../api";
import type {JSONInteger} from "../../api";

// The navigation API as the menus screen uses it: menus per language, theme locations, and
// the article, term and language lookups behind the add-items column.

export interface MenuEntry {
  label: string;
  content_id?: string;
  fallback_default_locale?: boolean;
  term_id?: string;
  query?: string;
  url?: string;
  group?: boolean;
  new_tab?: boolean;
  rel?: string;
  title?: string;
  /** CSS class names separated by single spaces; the theme's .Navigation items expose them as .Class. */
  class?: string;
  children?: MenuEntry[];
}

export interface Menu {
  locale: string;
  key: string;
  name: string;
  public?: boolean;
  version: number;
  entries: MenuEntry[];
}

export interface MenuSummary {
  key: string;
  name: string;
  public?: boolean;
  version: number;
}

export interface MenuHistoryEntry {
  version: number;
  actor_id: string;
  created_at: string;
  entries: MenuEntry[];
}

export interface MenuLocation {
  location: string;
  /** The active theme's name for the location (navigation_locations in theme.json). */
  label?: string;
  /** The assigned menu; "" shows the menu whose key is the location. */
  menu_key: string;
  /** The active theme's templates that show the location. */
  templates: string[];
  /** False for an assignment the active theme does not show. */
  declared: boolean;
  /** True when the location assignment is inherited from a parent or main garden. */
  inherited?: boolean;
  /** Garden ID supplying the inherited assignment. */
  inherited_from_garden_id?: string;
}

export interface MenuLocations {
  locale: string;
  theme: {id: string; version: string; digest: string} | null;
  theme_unavailable?: boolean;
  locations: MenuLocation[];
}

export interface SiteLanguages {
  defaultLocale: string;
  /** The languages readers can choose, default first. */
  locales: string[];
}

export interface ArticleChoice {
  content_id: string;
  title: string;
  type_id: string;
  /** Published in this language; false for drafts. */
  published: boolean;
}

export interface TermChoice {
  term_id: string;
  kind: "category" | "tag";
  label: string;
  slug: string;
  parent_id?: string;
  count?: number;
}

export interface ArticleSummary {
  content_id: string;
  title: string;
  type_id: string;
}

interface Page<T> {items: T[]; next?: string}

const gardenQuery = (garden?: string) => (garden && garden !== "all" ? `?garden=${encodeURIComponent(garden)}` : "");

const menuPath = (locale: string, key: string, garden = "") =>
  `/navigation/${encodeURIComponent(locale)}/${encodeURIComponent(key)}${gardenQuery(garden)}`;

/** Every saved menu of a language in a garden, in key order. */
export async function loadMenus(locale: string, signal?: AbortSignal, garden = ""): Promise<MenuSummary[]> {
  const items: MenuSummary[] = [];
  let after = "";
  do {
    const query = new URLSearchParams({limit: "100"});
    if (garden && garden !== "all") query.set("garden", garden);
    if (after) query.set("after", after);
    const page = await api<Page<MenuSummary>>(`/navigation/${encodeURIComponent(locale)}?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
    after = page.next ?? "";
  } while (after);
  return items;
}

export function loadMenu(locale: string, key: string, signal?: AbortSignal, garden = "") {
  return api<Menu>(menuPath(locale, key, garden), "GET", undefined, undefined, signal);
}

/** Replaces the menu's entries and, when given, its name and public exposure; version 0 creates it. */
export function saveMenu(locale: string, key: string, version: JSONInteger, entries: MenuEntry[], name?: string, garden = "", publicAPI?: boolean) {
  const payload: {entries: MenuEntry[]; name?: string; public?: boolean} = {entries};
  if (name !== undefined) payload.name = name;
  if (publicAPI !== undefined) payload.public = publicAPI;
  return api<Menu>(menuPath(locale, key, garden), "PUT", payload, version);
}

export function deleteMenu(locale: string, key: string, version: JSONInteger, garden = "") {
  return api<null>(menuPath(locale, key, garden), "DELETE", undefined, version);
}

export async function loadMenuHistory(locale: string, key: string, signal?: AbortSignal, garden = ""): Promise<MenuHistoryEntry[]> {
  const path = `/navigation/${encodeURIComponent(locale)}/${encodeURIComponent(key)}/history${gardenQuery(garden)}`;
  const res = await api<{items: MenuHistoryEntry[]}>(path, "GET", undefined, undefined, signal);
  return res.items ?? [];
}

export function restoreMenuVersion(locale: string, key: string, currentVersion: JSONInteger, targetVersion: number, garden = "") {
  const path = `/navigation/${encodeURIComponent(locale)}/${encodeURIComponent(key)}/history/${targetVersion}/restore${gardenQuery(garden)}`;
  return api<Menu>(path, "POST", {}, currentVersion);
}

export function loadLocations(locale: string, signal?: AbortSignal, garden = "") {
  return api<MenuLocations>(`/navigation-locations/${encodeURIComponent(locale)}${gardenQuery(garden)}`, "GET", undefined, undefined, signal);
}

/** Sets or clears ("" menu key) the named locations; the others keep their menus. */
export function assignLocations(locale: string, assignments: {location: string; menu_key: string; expected_menu_key: string}[], garden = "") {
  return api<MenuLocations>(`/navigation-locations/${encodeURIComponent(locale)}${gardenQuery(garden)}`, "PUT", {assignments});
}

export async function loadSiteLanguages(signal?: AbortSignal, garden = ""): Promise<SiteLanguages> {
  const reading = await api<{default_locale: string; locales: {locale: string}[]}>(`/site/reading${gardenQuery(garden)}`, "GET", undefined, undefined, signal);
  const locales = reading.locales.map(entry => entry.locale);
  return {defaultLocale: reading.default_locale, locales: [reading.default_locale, ...locales.filter(locale => locale !== reading.default_locale)]};
}

export type ArticleOrder = "recent" | "all" | "search";

export interface ArticlePage {
  items: ArticleChoice[];
  total: number;
  page: number;
  perPage: number;
  maxPage?: number;
}

interface LibraryItem {content_id: string; title: string; type_id: string; published_revision?: number; published_at?: string}

/** One page of a type's articles in a language: newest first, by title, or matching a search. */
export async function loadArticles(typeID: string, locale: string, order: ArticleOrder, page: number, search: string, signal?: AbortSignal): Promise<ArticlePage> {
  const perPage = order === "recent" ? 10 : 20;
  const query = new URLSearchParams({type_id: typeID, locale, page: String(page), per_page: String(perPage)});
  if (order === "all") query.set("orderby", "title"), query.set("order", "asc");
  else query.set("orderby", "date"), query.set("order", "desc");
  if (order === "search") query.set("q", search);
  const result = await api<{items: LibraryItem[]; total: number; page: number; per_page: number; max_page?: number}>(`/content?${query}`, "GET", undefined, undefined, signal);
  return {
    items: (result.items ?? []).map(item => ({content_id: item.content_id, title: item.title, type_id: item.type_id,
      published: item.published_revision !== undefined || item.published_at !== undefined})),
    total: result.total, page: result.page, perPage: result.per_page,
    maxPage: result.max_page,
  };
}

/** Every term of a taxonomy that a garden has in a language, with published-article counts. */
export async function loadTerms(kind: "category" | "tag", locale: string, signal?: AbortSignal, garden = ""): Promise<TermChoice[]> {
  const items: TermChoice[] = [];
  let after = "";
  do {
    const query = new URLSearchParams({locale, kind, limit: "100", counts: "1"});
    if (garden && garden !== "all") query.set("garden", garden);
    if (after) query.set("after", after);
    const page = await api<Page<TermChoice>>(`/taxonomy/terms?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
    after = page.next ?? "";
  } while (after);
  return items;
}

/** Titles and types of the articles a menu links, a hundred at a time; missing ones are left out. */
export async function loadArticleSummaries(ids: readonly string[], signal?: AbortSignal): Promise<ArticleSummary[]> {
  const items: ArticleSummary[] = [];
  for (let start = 0; start < ids.length; start += 100) {
    const query = new URLSearchParams({ids: ids.slice(start, start + 100).join(",")});
    const page = await api<{items: ArticleSummary[]}>(`/content/summaries?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
  }
  return items;
}
