// Add a pack here. Each module's catalog maps its English source messages to Ukrainian and
// carries its other translations beside them through defineMessages.
export const deskLanguagePacks = {
  en: {name:"English", title:"Pressprout Admin", languageLabel:"Interface language", auto:"Browser default"},
  uk: {name:"Українська", title:"Панель керування Pressprout", languageLabel:"Мова інтерфейсу", auto:"Як у браузері"},
  pl: {
    name:"Polski", title:"Panel administracyjny Pressprout", languageLabel:"Język interfejsu", auto:"Domyślny język przeglądarki",
    coverage:"Logowanie, nawigacja i podstawowa edycja są dostępne po polsku. Pozostałe narzędzia mogą wyświetlać tekst angielski.",
  },
} satisfies Record<string,{
  name:string; title:string; languageLabel:string; auto:string;
  coverage?:string;
}>;

export type DeskLocale = keyof typeof deskLanguagePacks;
export const deskLocales = Object.keys(deskLanguagePacks) as DeskLocale[];

// English is the source and Ukrainian the catalog's own values; every other pack translates
// a catalog's English keys beside it. Missing entries fall back to English.
export type TranslatedLocale = Exclude<DeskLocale, "en" | "uk">;
export type CatalogTranslations<C> = Partial<Record<TranslatedLocale, Partial<Record<Extract<keyof C, string>, string>>>>;
const catalogTranslations = new WeakMap<object, CatalogTranslations<Readonly<Record<string, string>>>>();

// A feature declares its catalog once, with its Polish (and later languages) next to the
// Ukrainian, so no shared language file changes when a feature adds messages.
export function defineMessages<C extends Readonly<Record<string, string>>>(uk: C, translations: CatalogTranslations<C> = {}): C {
  catalogTranslations.set(uk, translations as CatalogTranslations<Readonly<Record<string, string>>>);
  return uk;
}

export function catalogTranslation(locale: TranslatedLocale, catalog: object, key: string): string | undefined {
  const messages = catalogTranslations.get(catalog)?.[locale];
  return messages && Object.hasOwn(messages, key) ? messages[key] : undefined;
}

export function pickDeskLocale(tags: readonly string[]): DeskLocale | undefined {
  for (const tag of tags) {
    try {
      let candidate = new Intl.Locale(tag).baseName;
      while (candidate) {
        if (Object.hasOwn(deskLanguagePacks,candidate)) return candidate as DeskLocale;
        const separator = candidate.lastIndexOf("-");
        candidate = separator < 0 ? "" : candidate.slice(0,separator);
      }
    } catch { /* Ignore malformed language preferences. */ }
  }
}

type MessageValues = Readonly<Record<string,string|number>>;

export function fillDeskMessage(template: string, values?: MessageValues) {
  // Replace placeholders once so authored strings may contain braces or dollars.
  return values ? template.replace(/\{(\w+)\}/g, (match,name:string) =>
    Object.hasOwn(values,name) ? String(values[name]) : match) : template;
}

export type PluralForms = Partial<Record<Intl.LDMLPluralRule,string>> & {other:string};
export type PluralCatalog = Partial<Record<DeskLocale,PluralForms>> & {en:PluralForms};
const pluralRules = new Map<DeskLocale,Intl.PluralRules>();
const numberFormats = new Map<DeskLocale,Intl.NumberFormat>();

export function deskPlural(locale: DeskLocale, forms: PluralCatalog, count: number, values?: MessageValues) {
  const messageLocale = forms[locale] ? locale : "en";
  const messages = forms[messageLocale] ?? forms.en;
  let rules = pluralRules.get(messageLocale);
  if (!rules) {rules = new Intl.PluralRules(messageLocale); pluralRules.set(messageLocale,rules);}
  let numbers = numberFormats.get(locale);
  if (!numbers) {numbers = new Intl.NumberFormat(locale); numberFormats.set(locale,numbers);}
  return fillDeskMessage(messages[rules.select(count)] ?? messages.other,{...values,count:numbers.format(count)});
}
