import type {ListColumn} from "@rcooler/react-admin";
import type {ContentType, GardenSummary} from "../../../api";
import type {DeskLocale} from "../../../desk-language-packs";
import {formatDeskDateTime} from "../../../desk-time";
import {hasUnpublishedChanges, libraryState} from "./library-api";
import type {LibraryItem, LibraryState} from "./library-api";
import type {libraryMessages} from "./library-messages";

// The columns of the article list: title with its state and row actions, author, type,
// categories, the state of every language edition, and the date WordPress readers expect
// (published, scheduled for, or last modified).

type Translate = (key: Extract<keyof typeof libraryMessages, string>, values?: Record<string, string | number>) => string;

export interface LibraryColumnContext {
  t: Translate;
  locale: DeskLocale;
  types: ContentType[];
  /** A type's name in the desk language (built-in types are translated). */
  typeName: (type: ContentType) => string;
  /** Optional gardens map + label for the Garden column shown when viewing All gardens. */
  gardens?: readonly GardenSummary[];
  gardenHeader?: string;
  showGardenColumn?: boolean;
  trash: boolean;
  /** The article open in the editor, marked in the list. */
  currentID?: string;
  /** Locales in use on the site's articles; a row shows the ones it has no edition in. */
  locales: string[];
  articleHref: (id: string) => string;
  filterHref: (change: {author?: string; category?: string}) => string;
}

const stateSuffix: Record<Exclude<LibraryState, "published">, "Draft" | "Private" | "Scheduled"> =
  {draft: "Draft", private: "Private", scheduled: "Scheduled"};

export function articleTitle(item: LibraryItem, t: Translate) {
  return item.title || t("Untitled article");
}

function TitleCell({item, context}: {item: LibraryItem; context: LibraryColumnContext}) {
  const {t, trash} = context;
  const state = libraryState(item);
  const title = articleTitle(item, t);
  const lang = item.title ? item.locale : undefined;
  return <>
    <strong className="ps-row-title-text" lang={lang}>
      {trash ? title : <a className="ps-row-title" href={context.articleHref(item.content_id)} data-content-id={item.content_id} lang={lang}
        aria-current={context.currentID === item.content_id ? "true" : undefined}>{title}</a>}
    </strong>
    {!trash && state !== "published" && <span className="ps-row-state"> — {t(stateSuffix[state])}</span>}
    {!trash && hasUnpublishedChanges(item) && <small className="ps-row-note">{t("Unpublished changes")}</small>}
    {!trash && item.published_revision && item.scheduled_at &&
      <small className="ps-row-note">{t(item.schedule_action === "withdraw" ? "Scheduled withdrawal" : "Scheduled update")}</small>}
  </>;
}

function LanguagesCell({item, context}: {item: LibraryItem; context: LibraryColumnContext}) {
  const {t} = context;
  const translations = item.translations ?? [];
  const present = new Set([item.locale, ...translations.map(edition => edition.locale)]);
  // Without the list of editions (an older server), a row shows only its own language.
  const missing = item.translations ? context.locales.filter(locale => !present.has(locale)) : [];
  const chip = (locale: string, state: LibraryState) => <>
    <bdi>{locale}</bdi>{state !== "published" && <> <span className="ps-locale-state">{t(state)}</span></>}
  </>;
  return <ul className="ps-locale-chips">
    <li><span className={`ps-locale-chip is-${context.trash ? "draft" : libraryState(item)}`}>
      {chip(item.locale, context.trash ? "draft" : libraryState(item))}</span></li>
    {translations.map(edition => <li key={edition.content_id}>
      <a className={`ps-locale-chip is-${edition.state}`} href={context.articleHref(edition.content_id)}
        title={t("{locale} translation: {title}", {locale: edition.locale, title: edition.title || t("Untitled article")})}>
        {chip(edition.locale, edition.state)}
      </a>
    </li>)}
    {missing.map(locale => <li key={locale}>
      <span className="ps-locale-chip is-missing">
        <span className="rc-visually-hidden">{t("No {locale} translation", {locale})}</span><bdi aria-hidden="true">{locale}</bdi>
      </span>
    </li>)}
  </ul>;
}

function DateCell({item, context}: {item: LibraryItem; context: LibraryColumnContext}) {
  const {t, locale, trash} = context;
  const state = libraryState(item);
  const [label, value] = !trash && item.published_revision && item.published_at ? [t("Published on"), item.published_at] :
    !trash && state === "scheduled" ? [t("Scheduled for"), item.scheduled_at] : [t("Last modified"), item.modified_at];
  const text = formatDeskDateTime(value, locale);
  if (text === "—") return <span className="ps-muted">—</span>;
  return <><span className="ps-muted">{label}</span><br/><time dateTime={value}>{text}</time></>;
}

export function libraryColumns(context: LibraryColumnContext): ListColumn<LibraryItem>[] {
  const {t, types, trash} = context;
  const typeLabels = new Map(types.map(type => [type.type_id, context.typeName(type)]));
  const gardenNames = new Map((context.gardens ?? []).map(g => [g.garden_id, g.name]));
  const cols: ListColumn<LibraryItem>[] = [
    {key: "title", header: t("Title"), primary: true, sortable: true, render: item => <TitleCell item={item} context={context}/>},
    {key: "author", header: t("Owner"), sortable: true, render: item => item.author ?
      item.owner_id && !trash ? <a href={context.filterHref({author: item.owner_id})}>{item.author}</a> : item.author :
      <span className="ps-muted">{item.owner_id ? t("Unknown owner") : "—"}</span>},
    {key: "type", header: t("Type"), render: item => typeLabels.get(item.type_id) ?? item.type_key ?? "—"},
  ];
  if (context.showGardenColumn) {
    cols.push({key: "garden", header: context.gardenHeader ?? "Garden", render: item => (item.garden_id && gardenNames.get(item.garden_id)) || "—"});
  }
  cols.push(
    {key: "categories", header: t("Categories"), render: item => item.categories?.length ?
      item.categories.map((term, index) => <span key={term.term_id}>{index > 0 && ", "}
        {trash ? term.label : <a href={context.filterHref({category: term.term_id})} lang={item.locale}>{term.label}</a>}</span>) :
      <span className="ps-muted">—</span>},
    {key: "languages", header: t("Languages"), render: item => <LanguagesCell item={item} context={context}/>},
    {key: "date", header: t("Date"), sortable: true, render: item => <DateCell item={item} context={context}/>},
  );
  return cols;
}

/** Columns that Screen options can hide; the title always shows. */
export const optionalLibraryColumns = ["author", "type", "categories", "languages", "date"] as const;
