// Redirect requests of the Tools screens. The site-wide list is read-only; an article redirect is
// changed through its article's endpoint with the article's version, which the list carries.
import {api, APIError} from "../../api";
import type {Article, ArticleSummary} from "../../api";

export interface SiteRedirect {
  path: string; status: number; content_id: string; locale: string; version: number; title: string; target_path?: string; public: boolean;
}
export interface SiteRedirectPage {items: SiteRedirect[]; next?: string}
export interface PrefixRedirect {source: string; target: string; status: number; version: number}
export interface PrefixRedirectPage {items: PrefixRedirect[]; next?: string}
export interface ExternalRedirect {source: string; target: string; target_garden_id?: string; status: number; version: number}
export interface ExternalRedirectPage {items: ExternalRedirect[]; next?: string}
export interface Destination {content_id: string; title: string; locale: string; path?: string}

export const redirectStatuses = [301, 302, 307, 308] as const;
export const statusLabels = {301: "301 Permanent", 302: "302 Temporary", 307: "307 Temporary, keep method", 308: "308 Permanent, keep method"} as const;
export const isStale = (error: unknown) => error instanceof APIError && (error.status === 409 || error.status === 412);

const gardenParam = (gardenKey?: string) => (gardenKey ? `?garden=${encodeURIComponent(gardenKey)}` : "");

export function listRedirects(after: string, search: string, signal: AbortSignal, gardenKey = "") {
  const query = new URLSearchParams({limit: "50"});
  if (after) query.set("after", after);
  if (search) query.set("q", search);
  if (gardenKey) query.set("garden", gardenKey);
  return api<SiteRedirectPage>(`/redirects?${query}`, "GET", undefined, undefined, signal);
}

const articleRedirects = (id: string) => `/content/${encodeURIComponent(id)}/redirects`;

/** Adds or changes an article redirect; with no version it reads the article's current one. */
export async function saveArticleRedirect(id: string, path: string, status: number, version?: number) {
  const expected = version ?? (await api<Article>(`/content/${encodeURIComponent(id)}`)).version;
  return api<{version: number}>(articleRedirects(id), "PUT", {path, status, expected_version: expected, create_only: version === undefined || undefined});
}

export const removeArticleRedirect = (id: string, path: string, version: number) =>
  api<{version: number}>(articleRedirects(id), "DELETE", {path, expected_version: version});

export function listPrefixRedirects(after: string, signal: AbortSignal, gardenKey = "") {
  const query = new URLSearchParams({limit: "50"});
  if (after) query.set("after", after);
  if (gardenKey) query.set("garden", gardenKey);
  return api<PrefixRedirectPage>(`/redirects/patterns?${query}`, "GET", undefined, undefined, signal);
}

export const savePrefixRedirect = (rule: Omit<PrefixRedirect, "version">, expectedVersion: number, gardenKey = "") =>
  api<PrefixRedirect>(`/redirects/patterns${gardenParam(gardenKey)}`, "PUT", {...rule, expected_version: expectedVersion});

export const removePrefixRedirect = (source: string, version: number, gardenKey = "") =>
  api<null>(`/redirects/patterns${gardenParam(gardenKey)}`, "DELETE", {source, expected_version: version});

export function listExternalRedirects(after: string, signal: AbortSignal, gardenKey = "") {
  const query = new URLSearchParams({limit: "50"});
  if (after) query.set("after", after);
  if (gardenKey) query.set("garden", gardenKey);
  return api<ExternalRedirectPage>(`/redirects/external${query.size ? "?" + query : ""}`, "GET", undefined, undefined, signal);
}

export const saveExternalRedirect = (rule: Omit<ExternalRedirect, "version">, expectedVersion: number, gardenKey = "") =>
  api<ExternalRedirect>(`/redirects/external${gardenParam(gardenKey)}`, "PUT", {
    source: rule.source,
    target: rule.target,
    ...(rule.target_garden_id ? {target_garden_id: rule.target_garden_id} : {}),
    status: rule.status,
    expected_version: expectedVersion,
  });

export const removeExternalRedirect = (source: string, version: number, gardenKey = "") =>
  api<null>(`/redirects/external${gardenParam(gardenKey)}`, "DELETE", {source, expected_version: version});

/** Public articles a redirect can lead to, by title. */
export async function searchDestinations(term: string, after: string | undefined, signal: AbortSignal, gardenKey = "") {
  const query = new URLSearchParams({limit: "20", state: "redirect-destinations"});
  if (term) query.set("q", term);
  if (after) query.set("after", after);
  if (gardenKey) query.set("garden", gardenKey);
  const page = await api<{items: ArticleSummary[]; next?: string}>(`/content?${query}`, "GET", undefined, undefined, signal);
  return {items: page.items.map(item => ({content_id: item.content_id, title: item.title, locale: item.locale, path: item.path})), next: page.next};
}
