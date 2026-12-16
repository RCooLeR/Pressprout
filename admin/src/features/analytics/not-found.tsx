import {useState} from "react";
import {can} from "../../api";
import {Notice, Pagination, PostBox, ScreenHeader} from "@rcooler/react-admin";
import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {usePagedRows} from "../../desk/paged-rows";
import {deskHref} from "../../desk/router";
import {isBotProbePath} from "../settings/bot-probes";
import {readNotFound} from "./analytics-api";
import {formatLongDay} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {Lead, ReportProblem, useChartLabels, useDayFormat} from "./report-parts";
import {BarChart} from "./ui/bar-chart";
import {useReport} from "./ui/use-report";

// Analytics › Not found: the existing 404 report's last 30 days as a chart and its busiest
// missing paths. Redirects are created in Tools › 404 report, which operators can open from here.
export function AnalyticsNotFound({session}: {session: Session}) {
  const t = useMessages(analyticsMessages);
  const format = useDayFormat();
  const report = useReport(signal => readNotFound(signal), []);
  const labels = useAdminPatternLabels();
  // Scanner noise is hidden at first, so the list starts with broken links that matter.
  const [hideBots, setHideBots] = useState(true);
  const chartLabels = useChartLabels(t("404 errors per day"));
  const data = report.data;
  const visibleItems = data ? (hideBots ? data.items.filter(item => !isBotProbePath(item.path)) : data.items) : [];
  const hiddenBotCount = data ? data.items.filter(item => isBotProbePath(item.path)).length : 0;
  const paged = usePagedRows(visibleItems, 50, String(hideBots));

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Not found")} actions={data?.can_redirect && <a className="rc-button" href={deskHref("tools/404")}>{t("Open Tools › 404 report")}</a>}>
      {data && !data.enabled && <Notice tone="info"><p>{t("The 404 monitor is off, so no new missing pages are counted.")}
        {can(session, "analytics") && <> <a href={deskHref("analytics/settings")}>{t("Turn it on in Analytics settings.")}</a></>}</p></Notice>}
      <Lead>{t("Missing public pages from the 404 report, which keeps 30 days. Requests from bots are included: they show which old addresses still get visits.")}</Lead>
    </ScreenHeader>
    {report.error !== undefined && <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/>}
    {!data && report.pending && <p role="status">{t("Loading statistics…")}</p>}
    {data && <>
      <p className="ps-an-period">{t("{from} to {to}: {count} missing page requests.", {from: formatLongDay(data.from, format.locale),
        to: formatLongDay(data.to, format.locale), count: format.count(data.total)})}</p>
      <PostBox title={t("404 errors per day")} className="ps-an-box">
        <BarChart days={format.days(data.days, day => [day.hits])} series={[{label: t("404 errors"), tone: "secondary"}]}
          labels={{...chartLabels, total: t("404 errors")}} format={format.count}/>
      </PostBox>
      <PostBox title={t("Most requested missing paths")} className="ps-an-box">
        <p>{t("The list ranks up to 100 paths. The CSV in Tools includes all retained paths.")}</p>
        {hiddenBotCount > 0 && <p style={{marginBottom: "0.75rem"}}>
          <label style={{display: "inline-flex", alignItems: "center", gap: "0.45rem", fontWeight: 500}}>
            <input type="checkbox" className="form-check-input" checked={hideBots} onChange={event => setHideBots(event.target.checked)}/>
            <span>{hideBots ? t("Hide common bot probes ({count} hidden)", {count: hiddenBotCount}) : t("Hide common bot probes")}</span>
          </label>
        </p>}
        {visibleItems.length ? <table className="ps-an-table">
          <thead><tr><th scope="col">{t("Path")}</th><th scope="col" className="ps-an-number">{t("Requests")}</th><th scope="col">{t("Last seen")}</th></tr></thead>
          <tbody>{paged.rows.map(item => <tr key={item.path}>
            <td><code className="ps-an-path">{item.path}</code></td>
            <td className="ps-an-number">{format.count(item.hits)}</td>
            <td><time dateTime={item.last_seen}>{formatLongDay(item.last_seen.slice(0, 10), format.locale)}</time></td>
          </tr>)}</tbody>
        </table> : <p className="ps-an-empty">{data.items.length ? t("All listed paths are hidden by the bot filter.") : t("No missing pages were counted in the last 30 days.")}</p>}
        {paged.pageCount > 1 && <Pagination page={paged.page} pageCount={paged.pageCount} total={paged.total} labels={labels.paginationLabels} onPage={paged.setPage}/>}
      </PostBox>
    </>}
  </main>;
}
