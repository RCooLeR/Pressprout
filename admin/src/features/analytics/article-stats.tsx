import {PostBox, ScreenHeader} from "@rcooler/react-admin";
import {APIError, can} from "../../api";
import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {readArticle} from "./analytics-api";
import {formatLongDay, publicURL, share} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {ReportProblem, StatusChip, useChartLabels, useDayFormat} from "./report-parts";
import {BarChart} from "./ui/bar-chart";
import type {ChartSeries} from "./ui/bar-chart";
import {percentChange} from "./ui/stat-tile";
import {useReport} from "./ui/use-report";

const tones: ChartSeries["tone"][] = ["primary", "secondary", "tertiary", "quaternary"];

// Analytics › Articles › one article: views per day stacked by language (the article and its
// translations), a row per language with its address, and the totals against the period before.
export function AnalyticsArticle({id, session, location}: {id: string; session: Session; location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const format = useDayFormat();
  const range = readRange(location.query);
  const report = useReport(signal => readArticle(id, range, signal), [id, range.from, range.to]);
  const chartLabels = useChartLabels(t("Views per day by language"));
  const data = report.data;
  const main = data?.items.find(item => item.content_id === id) ?? data?.items[0];
  const total = data?.items.reduce((sum, item) => sum + item.views, 0) ?? 0;
  const best = data?.days.reduce<typeof data.days[number] | undefined>((top, day) => !top || day.views > top.views ? day : top, undefined);
  const missing = report.error instanceof APIError && report.error.status === 404;
  // Languages past the fourth share the last colour; the table names every one.
  const series = (data?.items ?? []).map((item, index) => ({label: item.locale, tone: tones[Math.min(index, tones.length - 1)]}));
  const change = data?.comparison_available ? percentChange(total, data.previous_views) : undefined;
  const live = main?.status === "published" ? publicURL(session.public_origin, main.path, session.site_languages) : undefined;

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <p className="ps-an-crumbs"><a href={deskHref("analytics/articles", rangeQuery(range))}>{t("Article views")}</a>
      {main && <> › <bdi>{main.title || t("Untitled")}</bdi></>}</p>
    <ScreenHeader title={t("Article statistics")} actions={main && main.status !== "deleted" && <>
      <a className="rc-button" href={deskHref("articles/" + main.content_id)}>{can(session, "content") ? t("Edit article") : t("Open article")}</a>
      {live && <a className="rc-button" href={live} target="_blank" rel="noopener noreferrer">{t("View article")}</a>}
    </>}>
      {main && <p className="ps-an-lead"><bdi>{main.title || t("Untitled")}</bdi> {main.type_label && <>· <bdi>{main.type_label}</bdi></>} <StatusChip status={main.status}/></p>}
    </ScreenHeader>
    <RangeBar path={"analytics/articles/" + id} range={range}/>
    {missing && <p className="ps-an-empty" role="status">{t("This article has no statistics.")}</p>}
    {report.error !== undefined && !missing && <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/>}
    {!data && report.pending && <p role="status">{t("Loading statistics…")}</p>}
    {data && <>
      <PostBox title={t("Views per day")} className="ps-an-box">
        <BarChart days={format.days(data.days, day => day.by_item)} series={series} labels={chartLabels} format={format.count}/>
      </PostBox>
      <div className="ps-an-columns is-wide-first">
        <PostBox title={t("By language")} className="ps-an-box">
          <table className="ps-an-table">
            <thead><tr><th scope="col">{t("Language")}</th><th scope="col">{t("Address")}</th>
              <th scope="col" className="ps-an-number">{t("Views")}</th><th scope="col" className="ps-an-number">{t("Share")}</th></tr></thead>
            <tbody>{data.items.map(item => {
              const address = item.status === "published" ? publicURL(session.public_origin, item.path, session.site_languages) : undefined;
              return <tr key={item.content_id}>
                <td><span className="ps-an-lang">{item.locale}</span> <StatusChip status={item.status}/></td>
                <td>{address ? <a href={address} target="_blank" rel="noopener noreferrer"><bdi>{item.path}</bdi></a>
                  : item.content_id === id ? <span className="ps-muted">—</span>
                  : <a href={deskHref("analytics/articles/" + item.content_id, rangeQuery(range))}><bdi>{item.title || t("Untitled")}</bdi></a>}</td>
                <td className="ps-an-number">{format.count(item.views)}</td>
                <td className="ps-an-number">{share(item.views, total)}%</td>
              </tr>;
            })}</tbody>
          </table>
        </PostBox>
        <PostBox title={t("Summary")} className="ps-an-box">
          <dl className="ps-an-facts">
            <dt>{t("Views")}</dt><dd>{format.count(total)}</dd>
            {data.comparison_available && <><dt>{t("Period before")}</dt><dd>{format.count(data.previous_views)}{change !== undefined && <> ({(change > 0 ? "+" : "") + change}%)</>}</dd></>}
            {best && best.views > 0 && <><dt>{t("Busiest day")}</dt><dd>{t("{day}: {count} views", {day: formatLongDay(best.date, format.locale), count: format.count(best.views)})}</dd></>}
          </dl>
        </PostBox>
      </div>
    </>}
  </main>;
}
