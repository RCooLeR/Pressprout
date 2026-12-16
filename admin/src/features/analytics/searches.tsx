import {ListTable, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {exportHref, readSearches} from "./analytics-api";
import type {SearchTerm} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {Lead, ReportProblem, useDayFormat} from "./report-parts";
import {useReport} from "./ui/use-report";

const perPage = 50;

// Analytics › Searches: what visitors looked for with the site search, most searched or those
// without results first (content to write). A term shows only after it was searched three times
// in the range; terms that look like e-mail addresses or long numbers are never kept.
export function AnalyticsSearches({location}: {location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const labels = useAdminPatternLabels();
  const format = useDayFormat();
  const range = readRange(location.query);
  const emptyFirst = location.query.get("sort") === "empty";
  const pageValue = Number(location.query.get("paged") ?? "1");
  const page = Number.isInteger(pageValue) && pageValue > 0 ? pageValue : 1;
  const report = useReport(signal => readSearches(range, page, perPage, emptyFirst, signal), [range.from, range.to, page, emptyFirst]);
  const data = report.data;
  const linked = rangeQuery(range);
  const columns: ListColumn<SearchTerm>[] = [
    {key: "term", header: t("Search term"), primary: true, render: item => <bdi className="ps-an-term">{item.term}</bdi>},
    {key: "language", header: t("Language"), render: item => <span className="ps-an-lang">{item.locale}</span>},
    {key: "searches", header: t("Searches"), className: "ps-an-number", render: item => format.count(item.searches)},
    {key: "empty", header: t("No results"), className: "ps-an-number", render: item => item.empty ? <strong>{format.count(item.empty)}</strong> : "0"},
  ];

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Site searches")} actions={<a className="rc-button" href={exportHref("searches", range)} download>{t("Download CSV")}</a>}>
      <Lead>{t("Search terms are kept for 90 days. A term appears once it was searched at least {count} times in the period.", {count: data?.threshold ?? 3})}</Lead>
    </ScreenHeader>
    <RangeBar path="analytics/searches" range={range} extra={emptyFirst ? {sort: "empty"} : undefined}/>
    {data && <p className="ps-an-period">{t("{searches} searches, {empty} without results.", {searches: format.count(data.searches), empty: format.count(data.empty_searches)})}</p>}
    {data && data.from < data.search_from && data.to >= data.search_from && <p>{t("Search terms cover {from} to {to}.", {from: data.search_from, to: data.to})}</p>}
    <ListTable label={t("Site searches")} rows={data?.items ?? []} rowKey={item => item.locale + "\u0000" + item.term} rowLabel={item => item.term}
      columns={columns} className="ps-an-list"
      views={{label: t("Order the search terms"), views: [
        {key: "searches", label: t("Most searched"), current: !emptyFirst, href: deskHref("analytics/searches", linked)},
        {key: "empty", label: t("Without results first"), current: emptyFirst, href: deskHref("analytics/searches", {...linked, sort: "empty"})},
      ]}}
      loading={report.pending} labels={{...labels.listTable, loading: t("Loading statistics…")}}
      empty={data && data.to < data.search_from ? t("Search terms have expired for this period.") : t("No search term reached {count} searches in this period.", {count: data?.threshold ?? 3})}
      problem={report.error !== undefined ? <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/> : undefined}
      pagination={{page, pageCount: Math.max(1, Math.ceil((data?.total ?? 0) / perPage)), total: data?.total, labels: labels.paginationLabels,
        disabled: report.pending, hrefFor: target => deskHref("analytics/searches", {...linked, ...(emptyFirst ? {sort: "empty"} : {}), ...(target > 1 ? {paged: String(target)} : {})})}}/>
    {data && (data.hidden_terms > 0 || data.other_searches > 0) && <ul className="ps-an-notes">
      {data.hidden_terms > 0 && <li>{t("{searches} searches for {terms} other terms, each searched fewer than {count} times.", {
        searches: format.count(data.hidden_searches), terms: format.count(data.hidden_terms), count: data.threshold})}</li>}
      {data.other_searches > 0 && <li>{t("{count} searches were counted without their term: it looked like personal data, or the day already had 500 terms.", {
        count: format.count(data.other_searches)})}</li>}
    </ul>}
  </main>;
}
