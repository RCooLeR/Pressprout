import {ListTable, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {exportHref, readListings} from "./analytics-api";
import type {Listing} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {Lead, ListingName, ReportProblem, useDayFormat} from "./report-parts";
import {useReport} from "./ui/use-report";

const perPage = 20;

function pageFrom(query: URLSearchParams) {
  const page = Number(query.get("paged") ?? "1");
  return Number.isInteger(page) && page > 0 && page <= 100000 ? page : 1;
}

// Analytics › Listing views: views of the pages that list content, by listing and language in
// the range, busiest first, with numbered pages.
export function AnalyticsListings({location}: {location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const labels = useAdminPatternLabels();
  const format = useDayFormat();
  const range = readRange(location.query);
  const page = pageFrom(location.query);
  const report = useReport(signal => readListings(range, page, perPage, signal), [range.from, range.to, page]);
  const data = report.data;
  const total = data?.total ?? 0;

  const columns: ListColumn<Listing>[] = [
    {key: "listing", header: t("Listing"), primary: true, render: item => <ListingName item={item}/>},
    {key: "language", header: t("Language"), render: item => <span className="ps-an-lang">{item.locale}</span>},
    {key: "views", header: t("Views"), className: "ps-an-number", render: item => format.count(item.views)},
  ];

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Listing views")} actions={<a className="rc-button" href={exportHref("listings", range)} download>{t("Download CSV")}</a>}>
      <Lead>{t("Listing pages are the language home pages, the latest articles, the posts page, type archives and category and tag archives. Each language counts on its own.")}</Lead>
    </ScreenHeader>
    <RangeBar path="analytics/listings" range={range}/>
    <ListTable label={t("Listing views")} rows={data?.items ?? []} rowKey={item => `${item.kind}\u0000${item.ref}\u0000${item.locale}`}
      columns={columns} className="ps-an-list"
      loading={report.pending} labels={{...labels.listTable, loading: t("Loading statistics…")}}
      empty={t("No listing views in this period.")}
      problem={report.error !== undefined ? <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/> : undefined}
      pagination={{page, pageCount: Math.max(1, Math.ceil(total / perPage)), total, labels: labels.paginationLabels, disabled: report.pending,
        hrefFor: target => deskHref("analytics/listings", {...rangeQuery(range), ...(target > 1 ? {paged: String(target)} : {})})}}/>
  </main>;
}
