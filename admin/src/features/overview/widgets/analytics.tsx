import {useMemo} from "react";
import type {Session} from "../../../api";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {deskHref} from "../../../desk/router";
import {canViewAnalytics} from "../../analytics/analytics-api";
import {overviewPaths} from "../overview-api";
import type {AnalyticsSummary} from "../overview-api";
import {useSummaries, useSummary} from "../overview-data";
import {overviewMessages} from "../overview-messages";
import {LoadProblem} from "../ui/load-problem";
import type {OverviewWidget} from "../overview-widgets";

// The Analytics box: views for the last 7 days against the 7 before, one bar per day, listing
// views and entrances, the top 3 articles and a link to the full statistics. Readers who may open
// Analytics (operators, and editors the session allows) see it at the end of the second column;
// everyone else gets no box, no Screen options entry and no request. It shows no numbers until the
// summary has loaded and says so when nothing was viewed.
export function analyticsWidget(session: Session, title: string): OverviewWidget | null {
  if (!canViewAnalytics(session)) return null;
  const path = overviewPaths(session.user_id).analytics;
  return {id: "analytics", title, column: 1, render: () => <AnalyticsBox path={path}/>};
}

function AnalyticsBox({path}: {path: string}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const store = useSummaries();
  const summary = useSummary<AnalyticsSummary>(path);
  const number = useMemo(() => new Intl.NumberFormat(locale), [locale]);
  const day = useMemo(() => new Intl.DateTimeFormat(locale, {timeZone: "UTC", weekday: "short", day: "numeric", month: "short"}), [locale]);
  const dayName = (date: string) => day.format(new Date(date + "T00:00:00Z"));

  if (summary.state === "failed") return <LoadProblem message={t("Could not load the statistics.")} detail={summary.detail}
    retryLabel={t("Retry")} onRetry={() => store.reload([path])}/>;
  if (summary.state !== "ready") return <p className="ps-muted" role="status">{t("Loading…")}</p>;

  const data = summary.data;
  const days = data.days ?? [];
  const top = (data.top_articles ?? []).slice(0, 3);
  const peak = Math.max(1, ...days.map(item => item.views));
  const change = data.previous_views > 0 ? Math.round((data.views - data.previous_views) * 100 / data.previous_views) : null;
  const trend = change === null ? (data.views > 0 ? t("No views in the previous 7 days.") : "") :
    change > 0 ? t("Up {percent}% from the previous 7 days", {percent: number.format(change)}) :
    change < 0 ? t("Down {percent}% from the previous 7 days", {percent: number.format(-change)}) : t("No change from the previous 7 days");
  const tone = change === null || change === 0 ? "flat" : change > 0 ? "up" : "down";

  return <div className="ps-analytics-box">
    {!data.enabled && <p className="ps-analytics-off" role="status">{t("Statistics collection is off.")}</p>}
    {data.views === 0 && days.every(item => item.views === 0) ? <p className="ps-muted">{t("No views in the last 7 days.")}</p> : <>
      <p className="ps-analytics-total">
        <strong>{number.format(data.views)}</strong> <span>{t("Views in the last 7 days")}</span>
        {trend && <span className="ps-analytics-trend" data-tone={tone}>{trend}</span>}
      </p>
      <div className="ps-analytics-bars" role="img" aria-label={t("Views per day")}>
        {days.map(item => <span key={item.date} className="ps-analytics-bar" data-date={item.date}
          style={{height: `${Math.max(item.views ? 6 : 2, Math.round(item.views * 100 / peak))}%`}}
          title={`${dayName(item.date)}: ${number.format(item.views)}`}/>)}
      </div>
      <table className="rc-visually-hidden">
        <caption>{t("Views per day")}</caption>
        <thead><tr><th scope="col">{t("Day")}</th><th scope="col">{t("Views")}</th></tr></thead>
        <tbody>{days.map(item => <tr key={item.date}><th scope="row">{dayName(item.date)}</th><td>{number.format(item.views)}</td></tr>)}</tbody>
      </table>
      <dl className="ps-analytics-facts">
        <div><dt>{t("Listing views")}</dt><dd>{number.format(data.listing_views)}</dd></div>
        <div><dt>{t("Entrances")}</dt><dd>{number.format(data.entrances)}</dd></div>
      </dl>
      {top.length > 0 && <>
        <h3 className="ps-analytics-heading">{t("Top articles")}</h3>
        <ol className="ps-analytics-top">
          {top.map(item => <li key={`${item.content_id}/${item.locale}`}>
            <a href={deskHref(`analytics/articles/${encodeURIComponent(item.content_id)}`)}>{item.title || t("Untitled article")}</a>
            <span className="ps-muted">{number.format(item.views)}</span>
          </li>)}
        </ol>
      </>}
    </>}
    <p className="ps-analytics-all"><a href={deskHref("analytics")}>{t("View all statistics")}</a></p>
  </div>;
}
