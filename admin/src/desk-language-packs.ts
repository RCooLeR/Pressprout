import catalogLocales from "./desk-locales.json";

// The desk speaks English in code: every message's key is its English source text. Translations
// live in src/locales/<tag>.json, one file per BCP 47 tag, grouped by catalog namespace:
//   {"features/content/trash-messages": {"Delete permanently": "Видалити назавжди", ...}, ...}
// A value is a string, or an object of plural forms for a message defined with definePlural.
// Adding a language means adding its catalog file; build.mjs lists the files in
// src/desk-locales.json, and the desk loads only the catalogs of the language in use.

export type DeskLocale = string;
export type PluralForms = Partial<Record<Intl.LDMLPluralRule, string>> & {other: string};
type CatalogEntry = string | PluralForms;
type LocaleCatalog = Readonly<Record<string, Readonly<Record<string, CatalogEntry>>>>;

/** The source language: messages are written in it and need no catalog. */
export const sourceLocale = "en";

/** Every desk language: English and each catalog in src/locales, by tag. */
export const deskLocales: readonly DeskLocale[] = [sourceLocale, ...(catalogLocales as string[]).filter(tag => tag !== sourceLocale)];

const catalogs = new Map<DeskLocale, LocaleCatalog>();
const pending = new Map<DeskLocale, Promise<void>>();

/** The tags whose catalogs a message in this locale may use, most specific first, then English. */
export function deskFallbackChain(locale: DeskLocale): DeskLocale[] {
  const chain: DeskLocale[] = [];
  let candidate = locale;
  while (candidate) {
    if (candidate !== sourceLocale && deskLocales.includes(candidate)) chain.push(candidate);
    const separator = candidate.lastIndexOf("-");
    candidate = separator < 0 ? "" : candidate.slice(0, separator);
  }
  return [...chain, sourceLocale];
}

/** Whether every catalog this locale reads is loaded, so its messages render synchronously. */
export function deskLocaleReady(locale: DeskLocale): boolean {
  return deskFallbackChain(locale).every(tag => tag === sourceLocale || catalogs.has(tag));
}

/** Loads the catalogs of a locale and its parent languages. English needs none. */
export function loadDeskLocale(locale: DeskLocale): Promise<void> {
  return Promise.all(deskFallbackChain(locale).filter(tag => tag !== sourceLocale).map(tag => {
    if (catalogs.has(tag)) return undefined;
    let request = pending.get(tag);
    if (!request) {
      // esbuild bundles every file in src/locales and splits each into its own chunk.
      request = import(`./locales/${tag}.json`).then((module: {default: LocaleCatalog}) => {
        catalogs.set(tag, module.default);
      }).finally(() => pending.delete(tag));
      pending.set(tag, request);
    }
    return request;
  })).then(() => undefined);
}

function candidates(tag: string): string[] {
  const names: string[] = [];
  const add = (name: string) => {
    for (let candidate = name; candidate; candidate = candidate.includes("-") ? candidate.slice(0, candidate.lastIndexOf("-")) : "") {
      if (!names.includes(candidate)) names.push(candidate);
    }
  };
  const locale = new Intl.Locale(tag);
  add(locale.baseName);
  // A Taiwanese Chinese reader can use a Traditional Chinese catalog.
  add(locale.maximize().baseName);
  return names;
}

/** The first desk language that serves one of the reader's preferences: the tag, its script or region parents, then its language. */
export function pickDeskLocale(tags: readonly string[]): DeskLocale | undefined {
  for (const tag of tags) {
    try {
      const match = candidates(tag).find(candidate => deskLocales.includes(candidate));
      if (match) return match;
    } catch { /* Ignore malformed language preferences. */ }
  }
}

/** A language's own name ("Українська", "Polski"), for language choices. */
export function languageName(locale: DeskLocale): string {
  try {
    const name = new Intl.DisplayNames([locale], {type: "language"}).of(locale);
    return name ? name.charAt(0).toLocaleUpperCase(locale) + name.slice(1) : locale;
  } catch {
    return locale;
  }
}

/** A catalog: its English messages by key, and the namespace its translations use. */
export type MessageCatalog<K extends string = string> = Readonly<Record<K, string>>;
const namespaces = new WeakMap<object, string>();

// Legacy catalogs keep their translations inline until scripts/convert-catalogs.mjs moves them to
// src/locales; the next commit removes this bridge.
type LegacyTranslations = Readonly<Record<string, Readonly<Record<string, string>>>>;
const legacyTranslations = new WeakMap<object, LegacyTranslations>();
export type CatalogTranslations<C> = Partial<Record<string, Partial<Record<Extract<keyof C, string>, string>>>>;

const includes = new WeakMap<object, readonly object[]>();
type KeysOf<C> = C extends unknown ? Extract<keyof C, string> : never;

/**
 * Declares a feature's messages by their English text under a namespace that is unique in the
 * desk (by convention the module's path below src/). Translations come from src/locales. A
 * catalog can include others: their messages keep their own translations unless it lists a key
 * again under its own namespace.
 */
export function defineMessages<const K extends string, const I extends readonly MessageCatalog[] = []>(namespace: string, keys: readonly K[],
  include?: I): MessageCatalog<K | KeysOf<I[number]>>;
export function defineMessages<C extends Readonly<Record<string, string>>>(uk: C, translations?: CatalogTranslations<C>): C;
export function defineMessages(first: string | Readonly<Record<string, string>>, second?: readonly string[] | CatalogTranslations<Readonly<Record<string, string>>>,
  include: readonly MessageCatalog[] = []) {
  if (typeof first !== "string") {
    legacyTranslations.set(first, {...(second as LegacyTranslations | undefined), uk: first});
    return first;
  }
  const catalog = Object.freeze(Object.assign({}, ...include.map(parent => Object.fromEntries(Object.keys(parent).map(key => [key, key]))),
    Object.fromEntries((second as readonly string[]).map(key => [key, key]))));
  namespaces.set(catalog, first);
  if (include.length) includes.set(catalog, include);
  return catalog;
}

function entry(locale: DeskLocale, namespace: string, key: string): [CatalogEntry, DeskLocale] | undefined {
  for (const tag of deskFallbackChain(locale)) {
    const messages = catalogs.get(tag)?.[namespace];
    if (messages && Object.hasOwn(messages, key)) return [messages[key], tag];
  }
}

/** The translation of a catalog message, or undefined when the locale's chain has none. */
export function catalogTranslation(locale: DeskLocale, catalog: object, key: string): string | undefined {
  const namespace = namespaces.get(catalog);
  if (namespace === undefined) {
    const legacy = legacyTranslations.get(catalog) ?? {uk: catalog as Readonly<Record<string, string>>};
    for (const tag of deskFallbackChain(locale)) {
      const messages = legacy[tag];
      if (messages && Object.hasOwn(messages, key)) return messages[key];
    }
    return undefined;
  }
  const found = entry(locale, namespace, key);
  if (found) return typeof found[0] === "string" ? found[0] : found[0].other;
  for (const parent of includes.get(catalog) ?? []) {
    if (Object.hasOwn(parent, key)) {
      const translation = catalogTranslation(locale, parent, key);
      if (translation !== undefined) return translation;
    }
  }
  return undefined;
}

type MessageValues = Readonly<Record<string,string|number>>;

export function fillDeskMessage(template: string, values?: MessageValues) {
  // Replace placeholders once so authored strings may contain braces or dollars.
  return values ? template.replace(/\{(\w+)\}/g, (match,name:string) =>
    Object.hasOwn(values,name) ? String(values[name]) : match) : template;
}

/** A counted message: its English plural forms, translated by the "other" form under a namespace. */
export interface PluralMessage {
  readonly namespace: string;
  readonly key: string;
  readonly en: PluralForms;
}
type LegacyPlural = {en: PluralForms} & Partial<Record<string, PluralForms>>;
export type PluralCatalog = PluralMessage | LegacyPlural;

/** Declares a counted message. Catalogs translate it by its English "other" form with the forms their language needs. */
export function definePlural(namespace: string, en: PluralForms): PluralMessage {
  return Object.freeze({namespace, key: en.other, en: Object.freeze({...en})});
}

const pluralRules = new Map<DeskLocale,Intl.PluralRules>();
const numberFormats = new Map<DeskLocale,Intl.NumberFormat>();
const dateFormats = new Map<string,Intl.DateTimeFormat>();

function rules(locale: DeskLocale) {
  let value = pluralRules.get(locale);
  if (!value) {value = new Intl.PluralRules(locale); pluralRules.set(locale,value);}
  return value;
}

/** Formats a number for the desk language. */
export function formatDeskNumber(locale: DeskLocale, value: number) {
  let format = numberFormats.get(locale);
  if (!format) {format = new Intl.NumberFormat(locale); numberFormats.set(locale,format);}
  return format.format(value);
}

/** Formats a date for the desk language; formatters are cached per locale and options. */
export function formatDeskDate(locale: DeskLocale, value: Date | number, options: Intl.DateTimeFormatOptions = {dateStyle: "medium"}) {
  const id = locale + "\0" + JSON.stringify(options);
  let format = dateFormats.get(id);
  if (!format) {format = new Intl.DateTimeFormat(locale, options); dateFormats.set(id,format);}
  return format.format(value);
}

export function deskPlural(locale: DeskLocale, message: PluralCatalog, count: number, values?: MessageValues) {
  let forms: PluralForms = message.en;
  let formsLocale = sourceLocale;
  if (typeof message.namespace === "string") {
    const plural = message as PluralMessage;
    const found = entry(locale, plural.namespace, plural.key);
    if (found) [forms, formsLocale] = typeof found[0] === "string" ? [{other: found[0]}, found[1]] : [found[0], found[1]];
  } else {
    const legacy = message as LegacyPlural;
    const tag = deskFallbackChain(locale).find(candidate => legacy[candidate]);
    if (tag) [forms, formsLocale] = [legacy[tag]!, tag];
  }
  return fillDeskMessage(forms[rules(formsLocale).select(count)] ?? forms.other,{...values,count:formatDeskNumber(locale,count)});
}
