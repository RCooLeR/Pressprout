import {useId, useMemo} from "react";
import type {ReactNode} from "react";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {deskHref} from "../../../desk/router";
import {articleHref, articleState} from "../overview-api";
import type {CalendarItem, LibraryPage, OverviewPaths, Page, RecentEdit} from "../overview-api";
import {useSummaries, useSummary} from "../overview-data";
import type {Summary} from "../overview-data";
import {overviewMessages} from "../overview-messages";
import type {OverviewMessage} from "../overview-messages";
import {LoadProblem} from "../ui/load-problem";

const listLimit = 5;
const actionLabels: Record<CalendarItem["action"], OverviewMessage> = {publish: "Publication", replace: "Replacement", withdraw: "Withdrawal"};
const stateLabels: Record<ReturnType<typeof articleState>["state"], OverviewMessage> = {
  published: "Published", private: "Private", scheduled: "Scheduled", draft: "Draft",
};

// Publishing soon (the pending schedule of the next 7 days), recently published articles and the
// drafts saved last. Each list loads on its own.
export function Activity({paths}: {paths: OverviewPaths}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const store = useSummaries();
  const id = useId();
  const week = useSummary<Page<CalendarItem>>(paths.week);
  const published = useSummary<LibraryPage>(paths.published);
  const edits = useSummary<{items: RecentEdit[]}>(paths.edits);
  const formats = useMemo(() => ({
    due: new Intl.DateTimeFormat(locale, {timeZone: paths.timezone, weekday: "short", day: "numeric", month: "short", hour: "numeric", minute: "2-digit"}),
    instant: new Intl.DateTimeFormat(locale, {day: "numeric", month: "short", hour: "numeric", minute: "2-digit"}),
  }), [locale, paths.timezone]);

  const section = <T,>(key: string, heading: OverviewMessage, summary: Summary<T>, path: string, rows: (data: T) => ReactNode[], empty: OverviewMessage) =>
    <section className="ps-activity-section" aria-labelledby={`${id}-${key}`}>
      <h3 id={`${id}-${key}`}>{t(heading)}</h3>
      {summary.state === "loading" && <p className="ps-muted" role="status">{t("Loading…")}</p>}
      {summary.state === "failed" && <LoadProblem message={t("Could not load this list.")} detail={summary.detail}
        retryLabel={t("Retry")} onRetry={() => store.reload([path])}/>}
      {summary.state === "ready" && (() => {
        const items = rows(summary.data);
        return items.length ? <ul className={`ps-activity-list ps-activity-${key}`}>{items}</ul> : <p className="ps-muted">{t(empty)}</p>;
      })()}
    </section>;
  const title = (item: {title: string; locale: string}) =>
    <strong lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</strong>;

  return <div className="ps-activity">
    {section("soon", "Publishing soon", week, paths.week, data => (data.items ?? []).slice(0, listLimit).map(item =>
      <li key={item.schedule_id}>
        <time dateTime={item.due_at}>{formats.due.format(new Date(item.due_at))}</time>
        <span className="ps-activity-item">
          <a href={articleHref(item.content_id)}>{title(item)}</a>
          <span className="ps-activity-meta">{item.locale} · {t(actionLabels[item.action] ?? "Publication")}</span>
        </span>
      </li>), "Nothing is scheduled for the next 7 days.")}
    {section("published", "Recently published", published, paths.published, data => data.items.slice(0, listLimit).map(item =>
      <li key={item.content_id}>
        {item.published_at ? <time dateTime={item.published_at}>{formats.instant.format(new Date(item.published_at))}</time> : <span/>}
        <span className="ps-activity-item">
          <a href={articleHref(item.content_id)}>{title(item)}</a>
          <span className="ps-activity-meta">{item.locale}</span>
        </span>
      </li>), "Nothing is published yet.")}
    {section("edits", "Recent edits", edits, paths.edits, data => data.items.slice(0, listLimit).map(item => {
      const {state, ahead} = articleState(item);
      return <li key={item.content_id}>
        <time dateTime={item.modified_at}>{formats.instant.format(new Date(item.modified_at))}</time>
        <span className="ps-activity-item">
          <a href={articleHref(item.content_id)}>{title(item)}</a>
          <span className="ps-activity-meta">
            <span className="ps-state" data-live={state === "published" || undefined} data-tone={state === "draft" ? "draft" : undefined}>{t(stateLabels[state])}</span>
            {ahead && <span className="ps-state" data-tone="draft">{t("Unpublished changes")}</span>}
            {item.locale}{item.editor && <> · {item.editor}</>}
          </span>
        </span>
      </li>;
    }), "No articles yet.")}
    <p className="ps-activity-links">
      <a href={deskHref("articles")}>{t("All articles")}</a>
      <a href={deskHref("calendar")}>{t("Open calendar")}</a>
    </p>
  </div>;
}
