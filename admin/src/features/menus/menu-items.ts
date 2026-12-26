import {newID} from "../../blocks";
import type {MenuEntry} from "./menus-api";
import {countNodes, treeHeight} from "./ui/tree-moves";

// The editable form of a menu's entries. Items carry a stable id for moves and React keys; the
// saved form (MenuEntry) has none. Limits match internal/storage/navigation.go.

export const maxMenuItems = 300;
export const maxMenuDepth = 4;
export const maxLabelLength = 160;
export const maxNameLength = 160;

export type MenuItemKind = "article" | "term" | "url" | "group";

export interface MenuItem {
  id: string;
  label: string;
  kind: MenuItemKind;
  contentID: string;
  fallbackDefaultLocale: boolean;
  termID: string;
  query: string;
  url: string;
  newTab: boolean;
  rel: string;
  title: string;
  /** CSS class names for the theme, as typed; saved with single spaces. */
  className: string;
  children: MenuItem[];
}

export function newMenuItem(values: Partial<Omit<MenuItem, "id" | "children">> = {}): MenuItem {
  return {id: newID(), label: "", kind: "url", contentID: "", fallbackDefaultLocale: false, termID: "", query: "", url: "", newTab: false, rel: "", title: "", className: "", children: [], ...values};
}

export function editableItems(entries: readonly MenuEntry[]): MenuItem[] {
  return entries.map(entry => newMenuItem({
    label: entry.label,
    kind: entry.group ? "group" : entry.content_id ? "article" : entry.term_id ? "term" : "url",
    contentID: entry.content_id ?? "", fallbackDefaultLocale: entry.fallback_default_locale ?? false, termID: entry.term_id ?? "", query: entry.query ?? "", url: entry.url ?? "",
    newTab: entry.new_tab ?? false, rel: entry.rel ?? "", title: entry.title ?? "", className: entry.class ?? "",
  })).map((item, index) => ({...item, children: editableItems(entries[index].children ?? [])}));
}

/** The class tokens of an item, as the server stores them: single spaces, no padding. */
export const classTokens = (className: string) => className.trim().split(/\s+/).filter(Boolean);

export function savedEntries(items: readonly MenuItem[]): MenuEntry[] {
  return items.map(item => {
    const entry: MenuEntry = {label: item.label};
    if (item.kind === "group") entry.group = true;
    else {
      if (item.kind === "article") {
        entry.content_id = item.contentID;
        if (item.fallbackDefaultLocale) entry.fallback_default_locale = true;
        if (item.query.trim()) entry.query = item.query.trim();
      }
      else if (item.kind === "term") {
        entry.term_id = item.termID;
        if (item.query.trim()) entry.query = item.query.trim();
      }
      else entry.url = item.url;
      if (item.newTab) entry.new_tab = true;
      if (item.rel) entry.rel = item.rel;
      if (item.title) entry.title = item.title;
    }
    const className = classTokens(item.className).join(" ");
    if (className) entry.class = className;
    if (item.children.length) entry.children = savedEntries(item.children);
    return entry;
  });
}

export function itemCount(items: readonly MenuItem[]) { return countNodes(items); }
export function itemsDepth(items: readonly MenuItem[]) { return Math.max(0, ...items.map(item => treeHeight(item))); }

/** Each problem is an English message key of the menus catalog. */
export type ItemProblem =
  | "Enter a navigation label."
  | "Use 160 characters or fewer."
  | "Use a site path such as /about, a section link such as #map, or an HTTPS address."
  | "Use an address of 2048 bytes or fewer."
  | "Use query parameters starting with ? such as ?edition=2026 (up to 512 bytes, no spaces or #)."
  | "Enter a plain-text title or leave it blank."
  | "Use relationship words such as nofollow, separated by spaces."
  | "Remove opener to open this link in a new tab."
  | "Use CSS class names such as menu-cta, separated by spaces, up to 160 characters."
  | "Add a sub item to this group before saving.";

const characters = (value: string) => Array.from(value).length;
const controls = /\p{Cc}/u;

export function labelProblem(label: string): ItemProblem | "" {
  if (!label.trim() || controls.test(label)) return "Enter a navigation label.";
  if (characters(label) > maxLabelLength) return "Use 160 characters or fewer.";
  return "";
}

/** Site paths, section links and HTTPS addresses, as the server accepts them. */
export function urlProblem(url: string): ItemProblem | "" {
  const sectionLink = /^#\S*$/.test(url);
  const sitePath = url.startsWith("/") && !url.startsWith("//") && !/\s/.test(url);
  const https = /^https:\/\/[^\s/?#]+/i.test(url) && !/\s/.test(url);
  if (!sectionLink && !sitePath && !https) return "Use a site path such as /about, a section link such as #map, or an HTTPS address.";
  if (new TextEncoder().encode(url).length > 2048) return "Use an address of 2048 bytes or fewer.";
  return "";
}

export function titleProblem(title: string): ItemProblem | "" {
  if (title && (!title.trim() || controls.test(title))) return "Enter a plain-text title or leave it blank.";
  if (characters(title) > maxLabelLength) return "Use 160 characters or fewer.";
  return "";
}

export function relProblem(rel: string, newTab: boolean): ItemProblem | "" {
  if (!rel) return "";
  const tokens = rel.split(" ").filter(Boolean);
  const seen = new Set<string>();
  for (const token of tokens) {
    const key = token.toLowerCase();
    if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(token) || seen.has(key)) return "Use relationship words such as nofollow, separated by spaces.";
    seen.add(key);
  }
  if (!tokens.length || rel.length > 160) return "Use relationship words such as nofollow, separated by spaces.";
  if (newTab && seen.has("opener")) return "Remove opener to open this link in a new tab.";
  return "";
}

/** Distinct CSS class names a stylesheet can select without escaping (content.ValidNavigationClass). */
export function classProblem(className: string): ItemProblem | "" {
  const tokens = classTokens(className);
  if (!tokens.length) return "";
  if (tokens.join(" ").length > 160 || new Set(tokens).size !== tokens.length ||
    tokens.some(token => !/^-?[A-Za-z_][A-Za-z0-9_-]{0,63}$/.test(token))) return "Use CSS class names such as menu-cta, separated by spaces, up to 160 characters.";
  return "";
}

export function queryProblem(query: string): ItemProblem | "" {
  const trimmed = query.trim();
  if (!trimmed) return "";
  if (!trimmed.startsWith("?") || trimmed.length < 2 || /[\s#\\]/.test(trimmed) || controls.test(trimmed) || new TextEncoder().encode(trimmed).length > 512) {
    return "Use query parameters starting with ? such as ?edition=2026 (up to 512 bytes, no spaces or #).";
  }
  return "";
}

export interface ItemProblems {
  label: ItemProblem | "";
  url: ItemProblem | "";
  query: ItemProblem | "";
  title: ItemProblem | "";
  rel: ItemProblem | "";
  className: ItemProblem | "";
  group: ItemProblem | "";
}

export function itemProblems(item: MenuItem): ItemProblems {
  return {
    label: labelProblem(item.label),
    url: item.kind === "url" ? urlProblem(item.url) : "",
    query: item.kind === "article" || item.kind === "term" ? queryProblem(item.query) : "",
    title: item.kind === "group" ? "" : titleProblem(item.title),
    rel: item.kind === "group" ? "" : relProblem(item.rel, item.newTab),
    className: classProblem(item.className),
    group: item.kind === "group" && item.children.length === 0 ? "Add a sub item to this group before saving." : "",
  };
}

export function hasProblems(problems: ItemProblems) { return Object.values(problems).some(Boolean); }

/** The ids of items that cannot be saved as they are. */
export function invalidItems(items: readonly MenuItem[]): string[] {
  return items.flatMap(item => [...(hasProblems(itemProblems(item)) ? [item.id] : []), ...invalidItems(item.children)]);
}

/** A key from a menu name: lowercase ASCII words joined by hyphens, starting with a letter. */
export function suggestMenuKey(name: string): string {
  const ascii = name.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase();
  const words = ascii.replace(/[^a-z0-9]+/g, " ").trim().split(" ").filter(Boolean);
  let key = words.join("-").replace(/^[0-9-]+/, "");
  if (key.length > 48) key = key.slice(0, 48).replace(/-+$/, "");
  return key;
}

export const menuKeyPattern = /^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/;
export function validMenuKey(key: string) { return key.length <= 48 && menuKeyPattern.test(key); }

export function nameProblem(name: string): "" | "Use 160 characters or fewer." | "Enter a plain-text name on one line." {
  if (characters(name) > maxNameLength) return "Use 160 characters or fewer.";
  if (name && (!name.trim() || controls.test(name))) return "Enter a plain-text name on one line.";
  return "";
}
