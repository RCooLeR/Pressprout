import {api} from "../../api";

// The page tree and site sections API (/api/v1/page-tree, /api/v1/site-sections). The tree is
// shared by every language: a node is a translation group, and each language is an item.

export interface PageTreeItem {
  content_id: string;
  locale: string;
  /** The draft title. */
  title: string;
  /** The published canonical path. */
  path?: string;
  draft_revision: number;
  published_revision?: number;
  scheduled?: boolean;
  trashed?: boolean;
}

export interface PageTreeNodeData {
  translation_group_id: string;
  parent_group_id?: string;
  ordinal: number;
  type_id: string;
  items: PageTreeItem[];
}

export type SectionNavigation = "" | "tree" | "menu" | "none";

export interface SiteSection {
  key: string;
  root_group_id: string;
  layout?: string;
  token_set?: string;
  navigation?: SectionNavigation;
  menu_key?: string;
  type_ids: string[];
  version: number;
  updated_at?: string;
}

export interface PageTreeData {
  version: number;
  /** Parents before children, siblings in order. */
  nodes: PageTreeNodeData[];
  /** Pages not placed in the tree. */
  outside: PageTreeNodeData[];
  outside_truncated?: boolean;
  outside_next?: string;
  sections: SiteSection[];
}

export interface SectionLayoutOffer {key: string; label: string; token_set?: string}
export interface TokenSetOffer {key: string; label: string; values: Record<string, string>}
export interface TokenOffer {key: string; type: string; label: string; value: string}

/** What the active theme offers site sections. */
export interface SectionTheme {
  section_layouts: SectionLayoutOffer[];
  token_sets: TokenSetOffer[];
  tokens: TokenOffer[];
}

export interface SiteSectionList {
  sections: SiteSection[];
  theme: SectionTheme;
}

export interface SiteSectionInput {
  expected_tree_version: number;
  key?: string;
  root_group_id?: string;
  layout: string;
  token_set: string;
  navigation: SectionNavigation;
  menu_key: string;
  type_ids: string[];
}

export function loadPageTree(signal?: AbortSignal, after = "", outsideType = "", garden = "") {
  const query = new URLSearchParams();
  if (garden && garden !== "all") query.set("garden", garden);
  if (outsideType) query.set("outside_type_id", outsideType);
  if (after) query.set("outside_after", after);
  return api<PageTreeData>("/page-tree" + (query.size ? "?" + query : ""), "GET", undefined, undefined, signal);
}

/** Places a group under parent (undefined for the top level) at position; returns the tree version afterwards. */
export const placePage = (group: string, parent: string | undefined, position: number, version: number) =>
  api<{version: number}>(`/page-tree/${group}`, "PUT", {parent_group_id: parent, position}, version);

export const removePage = (group: string, version: number) => api<{version: number}>(`/page-tree/${group}`, "DELETE", undefined, version);

const gardenQuery = (garden?: string) => (garden && garden !== "all" ? `?garden=${encodeURIComponent(garden)}` : "");

export const loadSiteSections = (signal?: AbortSignal, garden = "") =>
  api<SiteSectionList>("/site-sections" + gardenQuery(garden), "GET", undefined, undefined, signal);

export const createSiteSection = (input: SiteSectionInput, garden = "") =>
  api<SiteSection>("/site-sections" + gardenQuery(garden), "POST", input);

export const saveSiteSection = (key: string, input: SiteSectionInput, version: number, garden = "") =>
  api<SiteSection>(`/site-sections/${encodeURIComponent(key)}${gardenQuery(garden)}`, "PUT", input, version);

export const deleteSiteSection = (key: string, version: number, garden = "") =>
  api<null>(`/site-sections/${encodeURIComponent(key)}${gardenQuery(garden)}`, "DELETE", undefined, version);
