// The theme endpoints the Appearance screens read and write. Every request takes an abort signal;
// the screens abort on unmount and when a newer request replaces an older one.
import {api} from "../../api";
import {catalogPages} from "../../desk/catalog-pages";
import type {Article, JSONInteger, ThemeRelease, ThemeSelection} from "../../api";

export type {ThemeRelease, ThemeSelection};

export const selectionPath = "/themes/selection";
const releasesPath = "/themes/releases";

/** A resolved template or partial and the release that supplies it, as "id@version". */
export interface TemplateSource {name: string; package: string}

export interface ThemeLocation {location: string; label?: string; templates: string[]}

export type ThemeTokenType = "color" | "length" | "font" | "choice";

/** A design token: a typed value the theme reads as the CSS custom property --theme-<key>. */
export interface ThemeToken {key: string; type: ThemeTokenType; label: string; value: string; options?: string[]}

export interface ThemeDetails extends ThemeRelease {
  name?: string;
  description?: string;
  author?: string;
  screenshot: boolean;
  theme_api: string;
  default_locale: string;
  visual: boolean;
  /** A site's generated child that only changes token values of parents[0]. */
  customized: boolean;
  /** The merged design tokens, in key order. */
  tokens: ThemeToken[];
  /** Inherited releases, nearest first. */
  parents: (ThemeRelease & {name?: string})[];
  templates: TemplateSource[];
  partials: TemplateSource[];
  layouts: {key: string; label: string}[];
  navigation: ThemeLocation[];
  locales: string[];
  assets: string[];
}

export interface ThemeActivation {
  generation: JSONInteger;
  release: ThemeRelease | null;
  mode?: "override" | "inherit";
  actor_id?: string;
  actor?: string;
  activated_at?: string;
}

const gardenSuffix = (gardenKey?: string) => (gardenKey && gardenKey !== "all" ? `?garden=${encodeURIComponent(gardenKey)}` : "");

/** Rollback checks require the complete installed catalog. */
export async function loadAllReleases(signal: AbortSignal): Promise<ThemeRelease[]> {
  return catalogPages<ThemeRelease>(releasesPath, signal);
}

function releaseAddress(release: ThemeRelease, suffix = "") {
  return `${releasesPath}/${encodeURIComponent(release.id)}/${encodeURIComponent(release.version)}${suffix}?` +
    new URLSearchParams({digest: release.digest});
}

export function loadDetails(release: ThemeRelease, signal: AbortSignal) {
  return api<ThemeDetails>(releaseAddress(release), "GET", undefined, undefined, signal);
}

/** Same-origin, so the desk's img-src 'self' policy allows it. */
export function screenshotURL(release: ThemeRelease) {
  return "/api/v1" + releaseAddress(release, "/screenshot");
}

export function loadSelection(signal: AbortSignal, gardenKey?: string) {
  return api<ThemeSelection>(selectionPath + gardenSuffix(gardenKey), "GET", undefined, undefined, signal);
}

export function activateRelease(release: ThemeRelease, generation: JSONInteger, signal: AbortSignal, gardenKey?: string) {
  return api<ThemeSelection>(selectionPath + gardenSuffix(gardenKey), "PUT", {id: release.id, version: release.version, digest: release.digest}, generation, signal);
}

/** Saves token values as a generated child of base; the same values give the same release. */
export function saveCustomization(base: ThemeRelease, values: Record<string, string>, signal: AbortSignal) {
  return api<{release: ThemeRelease}>("/themes/customizations", "POST",
    {base: {id: base.id, version: base.version, digest: base.digest}, values}, undefined, signal);
}

export function rollBack(generation: JSONInteger, restoreDefault: boolean, signal: AbortSignal, gardenKey?: string, inherit = false) {
  const payload = inherit ? {inherit: true} : restoreDefault ? {restore_default: true} : {};
  return api<ThemeSelection>(selectionPath + "/rollback" + gardenSuffix(gardenKey), "POST", payload, generation, signal);
}

export function loadHistory(before: string, signal: AbortSignal, gardenKey?: string) {
  const query = new URLSearchParams({limit: "20"});
  if (before) query.set("before", before);
  if (gardenKey && gardenKey !== "all") query.set("garden", gardenKey);
  return api<{items: ThemeActivation[]; next?: string}>(`${selectionPath}/history?${query}`, "GET", undefined, undefined, signal);
}

/** Recent or matching articles for a theme preview link. */
export function findArticles(search: string, signal: AbortSignal) {
  const query = new URLSearchParams({limit: "8"});
  if (search.trim()) query.set("q", search.trim());
  return api<{items: Article[] | null}>(`/content?${query}`, "GET", undefined, undefined, signal);
}

export function createPreviewLink(article: Article, release: ThemeRelease, signal: AbortSignal) {
  return api<{id: string; url: string; expires_at: string}>(`/content/${article.content_id}/previews`, "POST",
    {revision: article.draft_revision, theme: {id: release.id, version: release.version}}, undefined, signal);
}
