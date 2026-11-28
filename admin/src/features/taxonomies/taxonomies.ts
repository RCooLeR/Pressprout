import {deskHref} from "../../desk/router";

// The taxonomies the desk manages, one screen each. Categories and tags apply to every content
// type today; a type-specific taxonomy joins this list with its own key and the menu section of
// its type once the API registers taxonomies (the Custom types session owns that registry).
export type TaxonomyKey = "category" | "tag";

export interface TaxonomyDescriptor {
  key: TaxonomyKey;
  /** Terms can have a parent, as categories can. */
  hierarchical: boolean;
  /** The screen id; also what the menu entry points at. */
  screen: string;
  /** The address under /admin/. */
  path: string;
  /** Position in the Articles menu, after All articles (10) and New article (20). */
  menuOrder: number;
}

export const taxonomyDescriptors: readonly TaxonomyDescriptor[] = [
  {key: "category", hierarchical: true, screen: "taxonomy-category", path: "taxonomies/category", menuOrder: 30},
  {key: "tag", hierarchical: false, screen: "taxonomy-tag", path: "taxonomies/tag", menuOrder: 31},
];

export const taxonomyIndexPath = "taxonomies";

export function termListHref(taxonomy: TaxonomyDescriptor, query?: Readonly<Record<string, string | number | undefined>>) {
  return deskHref(taxonomy.path, query);
}

export function termEditHref(taxonomy: TaxonomyDescriptor, termID: string, locale: string) {
  return deskHref(`${taxonomy.path}/${encodeURIComponent(termID)}`, {locale});
}

/**
 * The article list filtered by a term in its language (the Content lists addresses: category takes
 * any term id). A term's count leads to its published articles; an in-use refusal to all of them.
 */
export function termArticlesHref(termID: string, locale: string, options: {published?: boolean} = {}) {
  return deskHref("articles", {category: termID, lang: locale, status: options.published ? "published" : undefined});
}

/** The public archive path of a localization. */
export function archivePath(locale: string, kind: string, slug: string) {
  return `/_pressprout/terms/${encodeURIComponent(locale)}/${kind}/${encodeURIComponent(slug)}`;
}

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const isTermID = (value: string) => uuidPattern.test(value);

/** A canonical BCP 47 tag, or undefined for anything the API would refuse. */
export function canonicalLocale(value: string | null | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const locale = Intl.getCanonicalLocales(value.trim())[0];
    return locale && locale.length <= 35 ? locale : undefined;
  } catch {
    return undefined;
  }
}

/** The language's own name ("Українська", "Polski"), for language switchers. */
export function languageName(locale: string): string {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(locale);
    return name ? name.charAt(0).toLocaleUpperCase(locale) + name.slice(1) : locale;
  } catch {
    return locale;
  }
}
