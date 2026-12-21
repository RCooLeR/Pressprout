import {PostBox, ScreenHeader} from "@rcooler/react-admin";
import {can, type Session} from "../../api";
import {useMessages} from "../../desk-language";
import {deskShellMessages} from "../../desk-shell-messages";
import {deskHref, navigate, type DeskLocation} from "../../desk/router";
import {modulesMessages} from "../settings/modules-messages";
import {readAnnouncements, type AnnouncementDay, type AnnouncementReport} from "./analytics-api";
import {formatLongDay, formatShortDay} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {addDays, dayCount, rangeQuery, readRange} from "./analytics-range";
import {providerMessages} from "./provider-messages";
import {RangeBar} from "./range-bar";
import {Lead, ReportProblem, useChartLabels, useDayFormat} from "./report-parts";
import {BarChart} from "./ui/bar-chart";
import {useReport} from "./ui/use-report";

const path = "analytics/announcements";
type Counts = Omit<AnnouncementDay, "date">;
const zero = (): Counts => ({views: 0, clicks: 0, dismissals: 0});

function add(total: Counts, day: Counts) {
  total.views += day.views;
  total.clicks += day.clicks;
  total.dismissals += day.dismissals;
}

// Fill gaps before drawing the bars. For longer ranges the first and last calendar
// months only include the selected days. The comparison always covers every item.
function summarize(report: AnnouncementReport, selected: string, locale: string) {
  const length = dayCount(report);
  const monthly = length > 90;
  const keyFor = (date: string) => monthly ? date.slice(0, 7) : date;
  const buckets = new Map<string, Counts>();
  for (let offset = 0; offset < length; offset++) {
    const key = keyFor(addDays(report.from, offset));
    if (!buckets.has(key)) buckets.set(key, zero());
  }
  const total = zero();
  const rows = report.items.map(item => {
    const counts = zero();
    for (const day of item.days) {
      const bucket = buckets.get(keyFor(day.date));
      if (!bucket) continue;
      add(counts, day);
      if (!selected || item.id === selected) {
        add(total, day);
        add(bucket, day);
      }
    }
    return {id: item.id, counts};
  });
  const month = new Intl.DateTimeFormat(locale, {timeZone: "UTC", calendar: "gregory", month: "short", year: "2-digit"});
  const points = Array.from(buckets, ([key, counts]) => ({
    key, counts, label: monthly ? month.format(new Date(key + "-01T00:00:00Z")) : formatShortDay(key, locale),
  }));
  return {monthly, rows, total, points};
}

export function AnalyticsAnnouncements({session, location}: {session: Session; location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const modules = useMessages(modulesMessages);
  const provider = useMessages(providerMessages);
  const shell = useMessages(deskShellMessages);
  const format = useDayFormat();
  const title = modules("Announcements");
  const chart = useChartLabels(title);
  const range = readRange(location.query);
  const requested = location.query.get("announcement");
  const report = useReport(signal => readAnnouncements(range, signal), [range.from, range.to]);
  const data = !report.pending && report.error === undefined ? report.data : undefined;
  const names = new Map(report.data?.items.map((item, index) =>
    [item.id, item.label ? (index + 1) + ". " + item.label : "#" + item.id.slice(0, 8)]));
  const selected = requested && names.has(requested) ? requested : "";
  const href = (id: string) => deskHref(path, {...rangeQuery(range), ...(id ? {announcement: id} : {})});
  const summary = data?.items.length ? summarize(data, selected, format.locale) : undefined;
  const percent = new Intl.NumberFormat(format.locale, {style: "percent", maximumFractionDigits: 1});
  const metrics = [
    {key: "views", label: t("Views"), tone: "primary"},
    {key: "clicks", label: provider("Clicks"), tone: "secondary"},
    {key: "dismissals", label: t("Dismissals"), tone: "tertiary"},
  ] as const;

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={title} actions={can(session, "settings") &&
      <a className="rc-button" href={deskHref("settings/announcements")}>{shell("Settings")}</a>}>
      <Lead>{t("Only actions recorded with analytics consent appear here.")}</Lead>
    </ScreenHeader>
    <RangeBar path={path} range={range} extra={selected ? {announcement: selected} : undefined}>
      <label className="ps-an-announcement-filter">{title}
        <select className="form-select" value={selected} disabled={!names.size}
          onChange={event => navigate(href(event.target.value))}>
          <option value="">{t("All announcements")}</option>
          {Array.from(names, ([id, name]) => <option key={id} value={id}>{name}</option>)}
        </select>
      </label>
    </RangeBar>
    {report.pending && <p role="status">{t("Loading statistics…")}</p>}
    {report.error !== undefined && <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/>}
    {data && !summary && <p className="ps-an-empty">{t("No announcements yet.")}</p>}
    {data && summary && <>
      <p className="ps-an-period" role="status"><strong><bdi>{names.get(selected) ?? t("All announcements")}</bdi></strong>
        {" · "}{summary.monthly ? t("Monthly totals") : t("Daily totals")}
        {" · "}{formatLongDay(data.from, format.locale)}{data.to !== data.from && <> – {formatLongDay(data.to, format.locale)}</>}
        {metrics.every(metric => !summary.total[metric.key]) && <> · {t("No views in this period.")}</>}
      </p>
      <div className="ps-an-columns ps-an-announcement-charts">
        {metrics.map(metric => <PostBox key={metric.key} className="ps-an-box" title={metric.label}
          actions={<strong className="ps-an-tile-value">{format.count(summary.total[metric.key])}</strong>}>
          <BarChart series={[metric]} format={format.count}
            days={summary.points.map(point => ({key: point.key, label: point.label, values: [point.counts[metric.key]]}))}
            labels={{...chart, caption: metric.label, total: metric.label, day: summary.monthly ? t("Month") : chart.day}}/>
        </PostBox>)}
      </div>
      <section className="ps-announcement-report ps-an-announcement-list" aria-label={t("All announcements")}>
        <div className="ps-announcement-scroll">
          <table>
            <thead><tr>
              <th scope="col">{title}</th>
              {metrics.map(metric => <th scope="col" key={metric.key}>{metric.label}</th>)}
              <th scope="col">{provider("CTR")}</th>
            </tr></thead>
            <tbody>{summary.rows.map(({id, counts}) => <tr key={id}>
              <th scope="row"><a href={href(id)} aria-current={selected === id ? "true" : undefined}><bdi>{names.get(id)}</bdi></a></th>
              {metrics.map(metric => <td key={metric.key} data-label={metric.label}>{format.count(counts[metric.key])}</td>)}
              <td data-label={provider("CTR")}>{counts.views ? percent.format(counts.clicks / counts.views) : "—"}</td>
            </tr>)}</tbody>
          </table>
        </div>
      </section>
    </>}
  </main>;
}
