import {loadTermUsage} from "./term-api";
import type {Term, TermDeletion, TermUsage} from "./term-api";
import type {taxonomiesMessages} from "./taxonomies-messages";

// Deleting a term works like WordPress: the articles and menus that use it in the shown language
// lose it (each article gets a new revision; live articles change on the site). The confirmation
// says how many articles and menu items change, and how many pending scheduled publications get
// a new version without the term, from the server's usage counts.

type Translate = (key: Extract<keyof typeof taxonomiesMessages, string>, values?: Readonly<Record<string, string | number>>) => string;

export const noUsage: TermUsage = {articles: 0, published: 0, menus: 0, menu_items: 0, schedules: 0};

/** Sums the usage of several terms; an article with two of them counts twice (two revisions' worth of change). */
export function totalUsage(usages: readonly TermUsage[]): TermUsage {
  return usages.reduce((sum, usage) => ({articles: sum.articles + usage.articles, published: sum.published + usage.published,
    menus: sum.menus + usage.menus, menu_items: sum.menu_items + usage.menu_items, schedules: sum.schedules + (usage.schedules ?? 0)}), noUsage);
}

/** The confirmation text; without counts (the usage request failed) it says what happens in words. */
export function deletionQuestion(t: Translate, chosen: readonly Pick<Term, "label" | "kind">[], language: string, usage?: TermUsage): string {
  return usageQuestion(t, chosen, language, usage) + " " + t("Saved custom fields and redirects from earlier archive addresses in this language will be deleted.") +
    (chosen.some(term => term.kind === "category") ? " " + t("Child categories move up one level only when the last translation of their parent is deleted.") : "");
}

function usageQuestion(t: Translate, chosen: readonly Pick<Term, "label">[], language: string, usage?: TermUsage): string {
  if (chosen.length === 1) {
    const name = chosen[0].label;
    if (!usage) return t("Delete “{name}” in {language}? It is removed from the articles and menus that use it in this language. Earlier revisions keep it.", {name, language});
    if (!usage.articles && !usage.menu_items && !usage.schedules) return t("Delete “{name}” in {language}? No article or menu uses it in this language.", {name, language});
    return t("Delete “{name}” in {language}? Articles that get a new revision without it: {articles} (live on the site: {published}). Menu items removed: {items}. Earlier revisions keep it.",
      {name, language, articles: usage.articles, published: usage.published, items: usage.menu_items}) +
      (usage.schedules > 0 ? " " + t("Scheduled publications that get a new version without it: {schedules}.", {schedules: usage.schedules}) : "");
  }
  if (!usage) return t("Delete the selected terms ({count}, {language})? They are removed from the articles and menus that use them in this language. Earlier revisions keep them.",
    {count: chosen.length, language});
  return t("Delete the selected terms ({count}, {language})? New article revisions without them: {articles} (live on the site: {published}). Menu items removed: {items}. Earlier revisions keep them.",
    {count: chosen.length, language, articles: usage.articles, published: usage.published, items: usage.menu_items}) +
    (usage.schedules > 0 ? " " + t("Scheduled publications that get a new version without them: {schedules}.", {schedules: usage.schedules}) : "");
}

/** Reads the usage of every chosen term; undefined when any request fails, so the question falls back to words. */
export async function chosenUsage(chosen: readonly Pick<Term, "term_id">[], locale: string): Promise<TermUsage | undefined> {
  try {
    return totalUsage(await Promise.all(chosen.map(term => loadTermUsage(term.term_id, locale))));
  } catch {
    return undefined;
  }
}

/** The line after "Category deleted." when articles, menus or scheduled publications changed; empty otherwise. */
export function deletionSummary(t: Translate, changed: Pick<TermDeletion, "articles" | "menu_items" | "schedules">): string {
  const parts: string[] = [];
  if (changed.articles || changed.menu_items) parts.push(t("Articles updated: {articles}. Menu items removed: {items}.",
    {articles: changed.articles, items: changed.menu_items}));
  if (changed.schedules > 0) parts.push(t("Scheduled publications updated: {schedules}.", {schedules: changed.schedules}));
  return parts.join(" ");
}
