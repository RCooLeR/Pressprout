import type {TreeNode} from "../menus/ui/tree-moves";
import {findPath, nodeAt} from "../menus/ui/tree-moves";
import type {PageTreeItem, PageTreeNodeData} from "./pages-api";

// The page tree screen's model, without React: the nested tree and each language's state.
// Product rules live in the API.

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
