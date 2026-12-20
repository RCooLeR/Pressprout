// The hierarchy needs all terms in one language, including parents from later pages.
import {canonicalLocale} from "../../canonical-locale";

export interface TreeTerm {
  term_id: string;
  label: string;
  slug: string;
  description?: string;
  parent_id?: string;
  count?: number;
}

export type TermSortKey = "name" | "slug" | "count";
export interface TermOrder {
  key: TermSortKey;
  direction: "asc" | "desc";
}

export interface TermRow<T> {
  term: T;
  /** Levels below the top; 0 outside the hierarchical order. */
  depth: number;
}

export const defaultTermOrder: TermOrder = {key: "name", direction: "asc"};

export function parseTermOrder(orderby: string | null, order: string | null): TermOrder {
  const key: TermSortKey = orderby === "slug" || orderby === "count" ? orderby : "name";
  return {key, direction: order === "desc" ? "desc" : "asc"};
}

function comparator<T extends TreeTerm>(order: TermOrder, locale: string) {
  const collator = new Intl.Collator(canonicalLocale(locale) || undefined, {sensitivity: "base", numeric: true});
  const sign = order.direction === "desc" ? -1 : 1;
  // The chosen column follows the direction; ties always read by name, then id.
  return (left: T, right: T) => {
    const primary = order.key === "count" ? (left.count ?? 0) - (right.count ?? 0)
      : order.key === "slug" ? collator.compare(left.slug, right.slug) : collator.compare(left.label, right.label);
    if (primary !== 0) return sign * primary;
    const byName = collator.compare(left.label, right.label);
    if (byName !== 0) return byName;
    return left.term_id < right.term_id ? -1 : left.term_id > right.term_id ? 1 : 0;
  };
}

/**
 * Terms in display order. A hierarchical taxonomy sorted by name lists every child under its
 * parent, siblings by name; a term whose parent is not in the set starts a branch of its own.
 * Any other order, and a search result, is a flat list.
 */
export function orderTerms<T extends TreeTerm>(terms: readonly T[], order: TermOrder, locale: string, hierarchical: boolean): TermRow<T>[] {
  const compare = comparator<T>(order, locale);
  if (!hierarchical || order.key !== "name") return [...terms].sort(compare).map(term => ({term, depth: 0}));
  const ids = new Set(terms.map(term => term.term_id));
  const children = new Map<string, T[]>();
  const roots: T[] = [];
  for (const term of terms) {
    const parent = term.parent_id && term.parent_id !== term.term_id && ids.has(term.parent_id) ? term.parent_id : "";
    if (!parent) roots.push(term);
    else {
      const siblings = children.get(parent);
      if (siblings) siblings.push(term);
      else children.set(parent, [term]);
    }
  }
  const rows: TermRow<T>[] = [];
  const visited = new Set<string>();
  const walk = (branch: T[]) => {
    const pending: TermRow<T>[] = [];
    const enqueue = (siblings: T[], depth: number) => {
      siblings.sort(compare);
      for (let i = siblings.length - 1; i >= 0; i--) pending.push({term: siblings[i], depth});
    };
    enqueue(branch, 0);
    while (pending.length) {
      const {term, depth} = pending.pop()!;
      if (visited.has(term.term_id)) continue;
      visited.add(term.term_id);
      rows.push({term, depth});
      const nested = children.get(term.term_id);
      if (nested) enqueue(nested, depth + 1);
    }
  };
  walk(roots);
  // A cycle cannot be stored, but a list read across two saves could still show one: keep
  // every term visible.
  walk(terms.filter(term => !visited.has(term.term_id)));
  return rows;
}

/** Terms whose name, slug or description contains the query, ignoring case. */
export function filterTerms<T extends TreeTerm>(terms: readonly T[], query: string, locale: string): T[] {
  const tag = canonicalLocale(locale) || undefined;
  const fold = (value: string) => value.normalize("NFC").toLocaleLowerCase(tag);
  const needle = fold(query.trim());
  if (!needle) return [...terms];
  return terms.filter(term => [term.label, term.slug, term.description ?? ""].some(value => fold(value).includes(needle)));
}

/** The term and every term below it: none of them can become its parent. */
export function subtreeOf(terms: readonly TreeTerm[], termID: string): Set<string> {
  const below = new Map<string, string[]>();
  for (const term of terms) {
    if (!term.parent_id) continue;
    const siblings = below.get(term.parent_id);
    if (siblings) siblings.push(term.term_id);
    else below.set(term.parent_id, [term.term_id]);
  }
  const found = new Set<string>();
  const pending = [termID];
  while (pending.length) {
    const id = pending.pop() as string;
    if (found.has(id)) continue;
    found.add(id);
    for (const child of below.get(id) ?? []) pending.push(child);
  }
  return found;
}

/** Parent choices in tree order, without the excluded terms. */
export function parentChoices<T extends TreeTerm>(terms: readonly T[], locale: string, excluded: ReadonlySet<string> = new Set()): TermRow<T>[] {
  return orderTerms(terms.filter(term => !excluded.has(term.term_id)), defaultTermOrder, locale, true);
}

export interface TermPage<T> {
  rows: T[];
  page: number;
  pageCount: number;
  total: number;
}

/** One page of rows; a page past the end shows the last page. */
export function pageOf<T>(rows: readonly T[], page: number, perPage: number): TermPage<T> {
  const size = Number.isFinite(perPage) ? Math.max(1, Math.floor(perPage)) : 1;
  const pageCount = Math.max(1, Math.ceil(rows.length / size));
  const current = Math.min(Math.max(1, Math.floor(page) || 1), pageCount);
  return {rows: rows.slice((current - 1) * size, current * size), page: current, pageCount, total: rows.length};
}
