import {api, APIError, errorText} from "../../api";
import {suggestTermSlug} from "../../taxonomy-values";

// The taxonomy API as the screens use it: whole vocabularies per language, saves with the
// localization read before, translations, deletion and archive addresses.

export interface Term {
  term_id: string;
  kind: string;
  locale: string;
  label: string;
  slug: string;
  description?: string;
  parent_id?: string;
  /** Articles published in the term's language whose published revision has the term. */
  count?: number;
}

/** A full snapshot represents a top-level category with the nil UUID. */
export const rootParent = "00000000-0000-0000-0000-000000000000";

export interface TermLocalization {
  parent_id?: string;
  label: string;
  slug: string;
  description?: string;
}

interface Page<T> {items: T[]; next?: string}

const endpoint = "/taxonomy/terms";
const pageSize = "100";

/** Every term of a taxonomy in a language (optionally scoped to a garden), with counts. */
export async function loadTerms(kind: string, locale: string, signal?: AbortSignal, gardenKey?: string): Promise<Term[]> {
  const items: Term[] = [];
  let after = "";
  do {
    const query = new URLSearchParams({locale, kind, limit: pageSize, counts: "1"});
    if (gardenKey && gardenKey !== "all") query.set("garden", gardenKey);
    if (after) query.set("after", after);
    const page = await api<Page<Term>>(`${endpoint}?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
    after = page.next ?? "";
  } while (after);
  return items;
}

/** Every localization of a term, in locale order. */
export async function loadTranslations(termID: string, signal?: AbortSignal): Promise<Term[]> {
  const items: Term[] = [];
  let after = "";
  do {
    const query = new URLSearchParams({limit: pageSize});
    if (after) query.set("after", after);
    const page = await api<Page<Term>>(`${endpoint}/${encodeURIComponent(termID)}/translations?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
    after = page.next ?? "";
  } while (after);
  return items;
}

/** The slug to send: the one typed, or one derived from the name; percent-encoded. */
export function encodeSlug(slug: string, label: string) {
  return encodeURIComponent(slug.trim() || suggestTermSlug(label));
}

export interface SaveTermInput {
  termID?: string;
  gardenID?: string;
  kind: string;
  locale: string;
  label: string;
  slug: string;
  /** Left out to keep the stored description. */
  description?: string;
  /** Left out to keep the stored parent; "" for none. */
  parentID?: string;
  expected?: TermLocalization;
}

export function saveTerm(input: SaveTermInput): Promise<Term> {
  const body: Record<string, unknown> = {kind: input.kind, locale: input.locale, label: input.label.trim(), slug: encodeSlug(input.slug, input.label)};
  if (input.termID) body.term_id = input.termID;
  if (input.gardenID) body.garden_id = input.gardenID;
  if (input.description !== undefined) body.description = input.description;
  if (input.parentID !== undefined) body.parent_id = input.parentID;
  if (input.expected?.parent_id) body.expected_state = input.expected;
  else if (input.expected) body.expected = input.expected;
  return api<Term>(endpoint, "POST", body);
}

export function addTranslation(termID: string, input: {locale: string; label: string; slug: string; description?: string}): Promise<Term> {
  return api<Term>(`${endpoint}/${encodeURIComponent(termID)}/translations`, "POST", {
    locale: input.locale, label: input.label.trim(), slug: encodeSlug(input.slug, input.label),
    ...(input.description ? {description: input.description} : {}),
  });
}

/** What deleting one localization of a term changes, for the confirmation. */
export interface TermUsage {
  revision?: string;
  /** Articles in the language whose current draft or live revision has the term. */
  articles: number;
  /** Of those, articles whose live revision has it: the public article changes. */
  published: number;
  menus: number;
  menu_items: number;
  /** Pending scheduled publications that get a new version without the term so they still run when due. */
  schedules: number;
}

/** What a deletion changed: articles with new revisions, removed menu items and rewritten scheduled publications. */
export interface TermDeletion {articles: number; published: number; menu_items: number; menus: number; schedules: number}

export function loadTermUsage(termID: string, locale: string, signal?: AbortSignal): Promise<TermUsage> {
  return api<TermUsage>(`${endpoint}/${encodeURIComponent(termID)}/usage?${new URLSearchParams({locale})}`, "GET", undefined, undefined, signal);
}

/** Deletes one localization like WordPress: the articles and menus that use it lose it. */
export async function deleteTerm(termID: string, locale: string, expected: TermLocalization, merge?: {target: Term; revision: string}): Promise<TermDeletion> {
  const expected_state = {label: expected.label, slug: expected.slug, description: expected.description ?? "", parent_id: expected.parent_id || rootParent};
  const merge_into = merge && {term_id: merge.target.term_id, usage_revision: merge.revision,
    expected_state: {label: merge.target.label, slug: merge.target.slug, description: merge.target.description ?? "", parent_id: rootParent}};
  const result = await api<Partial<TermDeletion> | null>(`${endpoint}/${encodeURIComponent(termID)}?${new URLSearchParams({locale})}`, "DELETE", {expected_state, merge_into});
  return {articles: result?.articles ?? 0, published: result?.published ?? 0, menu_items: result?.menu_items ?? 0, menus: result?.menus ?? 0, schedules: result?.schedules ?? 0};
}

export async function loadAliases(termID: string, locale: string, signal?: AbortSignal): Promise<string[]> {
  const items: string[] = [];
  let after = "";
  do {
    const query = new URLSearchParams({locale, limit: pageSize});
    if (after) query.set("after", after);
    const page = await api<Page<string>>(`${endpoint}/${encodeURIComponent(termID)}/aliases?${query}`, "GET", undefined, undefined, signal);
    items.push(...page.items);
    after = page.next ?? "";
  } while (after);
  return items;
}

export async function releaseAlias(termID: string, locale: string, slug: string): Promise<void> {
  await api<null>(`${endpoint}/${encodeURIComponent(termID)}/aliases?${new URLSearchParams({locale, slug})}`, "DELETE");
}

export interface SiteLanguages {
  defaultLocale: string;
  /** The languages readers can choose, default first. */
  locales: string[];
}

export async function loadSiteLanguages(signal?: AbortSignal, gardenKey?: string): Promise<SiteLanguages> {
  const qs = gardenKey && gardenKey !== "all" ? `?garden=${encodeURIComponent(gardenKey)}` : "";
  const reading = await api<{default_locale: string; locales: {locale: string}[]}>(`/site/reading${qs}`, "GET", undefined, undefined, signal);
  const locales = reading.locales.map(entry => entry.locale);
  return {defaultLocale: reading.default_locale, locales: [reading.default_locale, ...locales.filter(locale => locale !== reading.default_locale)]};
}

/** A refused request, sorted by what the screen can say about it. */
export type TermProblem =
  | {kind: "changed"; current: TermLocalization}
  | {kind: "in-use"; articles: number; menus: number}
  | {kind: "translation-exists"}
  | {kind: "slug-taken"}
  | {kind: "parent"}
  | {kind: "missing"}
  | {kind: "other"; message: string};

export function termProblem(error: unknown): TermProblem {
  if (error instanceof APIError) {
    const payload = (error.payload ?? {}) as {type?: string; current?: TermLocalization; articles?: number; menus?: number};
    const type = payload.type ?? "";
    if (payload.current && (type.endsWith(":taxonomy-localization-changed") || (error.status === 409 && payload.current.parent_id))) return {kind: "changed", current: payload.current};
    if (type.endsWith(":taxonomy-term-in-use")) return {kind: "in-use", articles: payload.articles ?? 0, menus: payload.menus ?? 0};
    if (type.endsWith(":taxonomy-translation-exists")) return {kind: "translation-exists"};
    if (type.endsWith(":taxonomy-parent")) return {kind: "parent"};
    if (error.status === 409) return {kind: "slug-taken"};
    if (error.status === 404) return {kind: "missing"};
  }
  return {kind: "other", message: errorText(error)};
}
