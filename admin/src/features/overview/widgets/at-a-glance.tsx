import type {ReactNode} from "react";
import type {ContentType, Session} from "../../../api";
import {DeskIcon} from "../../../desk-icons";
import type {DeskIconName} from "../../../desk-icons";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {deskPlural} from "../../../desk-language-packs";
import type {PluralCatalog} from "../../../desk-language-packs";
import {deskHref} from "../../../desk/router";
import {pageCount} from "../overview-api";
import type {ContentCounts, MediaMonths, OverviewPaths, Page, TypeCount, UserCounts, ViewCounts} from "../overview-api";
import {useSummaries, useSummary} from "../overview-data";
import type {Summary} from "../overview-data";
import {overviewMessages} from "../overview-messages";
import type {OverviewMessage} from "../overview-messages";
import {LoadProblem} from "../ui/load-problem";

const mediaFiles: PluralCatalog = {
  en: {one: "{count} media file", other: "{count} media files"},
  uk: {one: "{count} медіафайл", few: "{count} медіафайли", many: "{count} медіафайлів", other: "{count} медіафайлу"},
  pl: {one: "{count} plik multimediów", few: "{count} pliki multimediów", many: "{count} plików multimediów", other: "{count} pliku multimediów"},
};
const users: PluralCatalog = {
  en: {one: "{count} user", other: "{count} users"},
  uk: {one: "{count} користувач", few: "{count} користувачі", many: "{count} користувачів", other: "{count} користувача"},
  pl: {one: "{count} użytkownik", few: "{count} użytkowników", many: "{count} użytkowników", other: "{count} użytkownika"},
};
const pendingReviews: PluralCatalog = {
  en: {one: "{count} pending review", other: "{count} pending reviews"},
  uk: {one: "{count} рецензія в очікуванні", few: "{count} рецензії в очікуванні", many: "{count} рецензій в очікуванні", other: "{count} рецензії в очікуванні"},
  pl: {one: "{count} oczekująca recenzja", few: "{count} oczekujące recenzje", many: "{count} oczekujących recenzji", other: "{count} oczekującej recenzji"},
};

const views: {status: keyof ViewCounts; label: OverviewMessage}[] = [
  {status: "published", label: "Published"}, {status: "drafts", label: "Drafts"},
  {status: "scheduled", label: "Scheduled"}, {status: "private", label: "Private"},
];

// Counts per content type, media, users and pending reviews, each a link to the filtered list.
// Every count loads on its own; operators also see media and users.
export function AtAGlance({session, types, paths}: {session: Session; types: ContentType[]; paths: OverviewPaths}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const store = useSummaries();
  const counts = useSummary<ContentCounts>(paths.counts);
  const reviews = useSummary<Page<unknown>>(paths.reviews);
  const media = useSummary<MediaMonths>(session.can_operate ? paths.media : null);
  const people = useSummary<UserCounts>(session.can_operate ? paths.users : null);
  const number = new Intl.NumberFormat(locale);

  const typeRow = (count: TypeCount) => {
    const type = types.find(item => item.type_id === count.type_id);
    const label = type?.settings?.plural_label || type?.label || count.key;
    const parts = views.filter(view => Number(count.counts[view.status] ?? 0) > 0).map(view =>
      <a key={view.status} href={deskHref("articles", {type: count.key, status: view.status})}>
        {t(view.label)} ({number.format(Number(count.counts[view.status]))})
      </a>);
    if (count.counts.trash) parts.push(<a key="trash" href={deskHref("trash", {type: count.key})}>{t("Trash")} ({number.format(count.counts.trash)})</a>);
    return <li key={count.type_id} className="ps-glance-type">
      <a className="ps-glance-count" href={deskHref("articles", {type: count.key})}>
        <DeskIcon name="articles"/><span><strong>{number.format(count.counts.all)}</strong> <bdi>{label}</bdi></span>
      </a>
      {parts.length > 0 && <span className="ps-glance-views">{parts.flatMap((part, index) => index ? [" · ", part] : [part])}</span>}
    </li>;
  };
  const single = <T,>(key: string, summary: Summary<T>, icon: DeskIconName, href: string, text: (data: T) => string): ReactNode => {
    if (summary.state === "idle") return null;
    return <li key={key} className="ps-glance-type">
      {summary.state === "ready" ? <a className="ps-glance-count" href={href}><DeskIcon name={icon}/><span>{text(summary.data)}</span></a> :
        summary.state === "failed" ? <LoadProblem compact message={t("Could not load this count.")} detail={summary.detail}
          retryLabel={t("Retry")} onRetry={() => store.reload([key])}/> :
        <span className="ps-glance-count ps-muted" role="status"><DeskIcon name={icon}/>{t("Loading…")}</span>}
    </li>;
  };
  const ordered = counts.state === "ready" ? [...counts.data.types].sort((a, b) => order(a) - order(b)) : [];
  function order(count: TypeCount) {
    const index = types.findIndex(type => type.type_id === count.type_id);
    return index < 0 ? types.length : index;
  }

  return <div className="ps-glance">
    {counts.state === "failed" && <LoadProblem message={t("Could not load the article counts.")} detail={counts.detail}
      retryLabel={t("Retry")} onRetry={() => store.reload([paths.counts])}/>}
    {counts.state === "loading" && <p className="ps-muted" role="status">{t("Loading…")}</p>}
    {counts.state === "ready" && ordered.length === 0 && <p className="ps-muted">{t("No articles yet.")}</p>}
    <ul className="ps-glance-list">
      {ordered.map(typeRow)}
      {single(paths.media, media, "media", deskHref("media"),
        data => deskPlural(locale, mediaFiles, (data.items ?? []).reduce((sum, month) => sum + month.files, 0)))}
      {single(paths.users, people, "users", deskHref("users"), data => deskPlural(locale, users, data.total))}
      {single(paths.reviews, reviews, "reviews", deskHref("reviews"), data => {
        const shown = pageCount(data);
        return shown.endsWith("+") ? t("{count} pending reviews", {count: shown}) : deskPlural(locale, pendingReviews, Number(shown));
      })}
    </ul>
    {counts.state === "ready" && counts.data.locales.length > 1 &&
      <p className="ps-glance-note">{t("Languages in use: {locales}", {locales: counts.data.locales.join(", ")})}</p>}
  </div>;
}
