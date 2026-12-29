import type {TreeNode} from "../menus/ui/tree-moves";
import {findPath, nodeAt} from "../menus/ui/tree-moves";
import type {PageTreeItem, PageTreeNodeData, SectionNavigation, SectionTheme, SiteSection} from "./pages-api";

// The page tree screen's model, without React: the nested tree, each language's state, the
// section a page inherits from and where its values come from. Product rules live in the API.

/** The tree allows eight levels, as the server does. */
export const maxPageTreeDepth = 8;

export interface PageNode extends TreeNode<PageNode> {
  id: string;
  data: PageTreeNodeData;
}

/** Nests the API's flat list (parents first, siblings in order). */
export function buildPageTree(nodes: readonly PageTreeNodeData[]): PageNode[] {
  const roots: PageNode[] = [];
  const byID = new Map<string, PageNode>();
  for (const data of nodes) {
    const node: PageNode = {id: data.translation_group_id, data, children: []};
    byID.set(node.id, node);
    const parent = data.parent_group_id ? byID.get(data.parent_group_id) : undefined;
    (parent ? parent.children : roots).push(node);
  }
  return roots;
}

/** A parent must leave room for one more level. Keep the path to distinguish repeated titles. */
export function placementParents(nodes: readonly PageNode[], title: (data: PageTreeNodeData) => string, depthLimit = maxPageTreeDepth) {
  const choices: {id: string; label: string}[] = [];
  function visit(branch: readonly PageNode[], path: string, depth: number) {
    if (depth >= depthLimit) return;
    for (const node of branch) {
      const label = path + title(node.data);
      choices.push({id: node.id, label});
      visit(node.children, label + " › ", depth + 1);
    }
  }
  visit(nodes, "", 1);
  return choices;
}

/** Where a moved node sits in a rearranged tree: its parent (undefined at the top) and index. */
export function placementOf(nodes: readonly PageNode[], id: string): {parent?: string; position: number} | undefined {
  const path = findPath(nodes, id);
  if (!path) return undefined;
  const parent = path.length > 1 ? nodeAt(nodes, path.slice(0, -1))?.id : undefined;
  return {parent, position: path[path.length - 1]};
}

export type LanguageState = "published" | "changed" | "draft" | "scheduled" | "trash" | "missing";

/** One language of a page: published, published with a newer draft, a draft, scheduled, in Trash or missing. */
export function languageState(item: PageTreeItem | undefined): LanguageState {
  if (!item) return "missing";
  if (item.trashed) return "trash";
  if (item.scheduled) return "scheduled";
  if (item.published_revision) return item.draft_revision > item.published_revision ? "changed" : "published";
  return "draft";
}

/** The item to name a page by: the chosen language, else the site's default, else the first. */
export function displayItem(data: PageTreeNodeData, locale: string, fallback: string): PageTreeItem | undefined {
  return data.items.find(item => item.locale === locale) ?? data.items.find(item => item.locale === fallback) ?? data.items[0];
}

/** The parent of each placed group, from the API's flat list. */
export function parentMap(nodes: readonly PageTreeNodeData[]): Map<string, string | undefined> {
  return new Map(nodes.map(node => [node.translation_group_id, node.parent_group_id]));
}

/** The sections on a group's way to the top, nearest first, its own section included. */
export function sectionChain(group: string, parents: ReadonlyMap<string, string | undefined>, sections: readonly SiteSection[]): SiteSection[] {
  const byRoot = new Map(sections.map(section => [section.root_group_id, section]));
  const chain: SiteSection[] = [];
  const seen = new Set<string>();
  for (let current: string | undefined = group; current && !seen.has(current); current = parents.get(current)) {
    seen.add(current);
    const section = byRoot.get(current);
    if (section) chain.push(section);
  }
  return chain;
}

/** Where an effective value comes from: a section's key, the layout family, or the theme default. */
export type ValueSource = {kind: "section"; key: string} | {kind: "layout"; key: string} | {kind: "theme"};

export interface EffectiveValue<V> {value: V; source: ValueSource}

export interface EffectiveSection {
  layout: EffectiveValue<string>;
  tokenSet: EffectiveValue<string>;
  navigation: EffectiveValue<Exclude<SectionNavigation, "">> & {menuKey: string};
}

/**
 * The values a section's pages get, as the server resolves them: each one from the nearest section
 * that sets it, a token set from the layout family next, then the theme default. A layout or token
 * set the active theme does not declare counts as unset, as it renders that way.
 */
export function effectiveSection(chain: readonly SiteSection[], theme: SectionTheme): EffectiveSection {
  const layouts = new Map(theme.section_layouts.map(layout => [layout.key, layout]));
  const sets = new Set(theme.token_sets.map(set => set.key));
  const first = (pick: (section: SiteSection) => string | undefined) => chain.find(section => !!pick(section));
  const layoutSection = first(section => section.layout);
  const layoutKey = layoutSection?.layout ?? "";
  const layout: EffectiveValue<string> = layoutSection && layouts.has(layoutKey)
    ? {value: layoutKey, source: {kind: "section", key: layoutSection.key}} : {value: "", source: {kind: "theme"}};
  const setSection = first(section => section.token_set);
  let tokenSet: EffectiveValue<string> = {value: "", source: {kind: "theme"}};
  if (setSection?.token_set && sets.has(setSection.token_set)) tokenSet = {value: setSection.token_set, source: {kind: "section", key: setSection.key}};
  else if (layout.value) {
    const fromLayout = layouts.get(layout.value)?.token_set;
    if (fromLayout && sets.has(fromLayout)) tokenSet = {value: fromLayout, source: {kind: "layout", key: layout.value}};
  }
  const navigationSection = first(section => section.navigation);
  const navigation = navigationSection
    ? {value: navigationSection.navigation as Exclude<SectionNavigation, "">, menuKey: navigationSection.menu_key ?? "", source: {kind: "section", key: navigationSection.key} as ValueSource}
    : {value: "tree" as const, menuKey: "", source: {kind: "theme"} as ValueSource};
  return {layout, tokenSet, navigation};
}

/** A key suggestion from a title: lowercase ASCII words joined by hyphens, up to 48 characters. */
export function suggestSectionKey(title: string): string {
  const words = title.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase().match(/[a-z0-9]+/g) ?? [];
  let key = words.join("-").slice(0, 48).replace(/-+$/, "");
  if (!/^[a-z]/.test(key)) key = key ? `section-${key}`.slice(0, 48).replace(/-+$/, "") : "";
  return key;
}

/** The key rule the server applies: lowercase letters and digits, single hyphens, a letter first. */
export function validSectionKey(key: string): boolean {
  return key.length <= 48 && /^[a-z][a-z0-9]*(-[a-z0-9]+)*$/.test(key);
}
