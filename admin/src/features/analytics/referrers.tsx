import {ListTable, PostBox, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {exportHref, readReferrers} from "./analytics-api";
import type {ReferrerCategory} from "./analytics-api";
import {share} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {CategoryChip, CategoryShares, Lead, ReportProblem, useDayFormat} from "./report-parts";
import {useReport} from "./ui/use-report";

const perPage = 50;
interface Row {key: string; source: string; views: number; note?: string; category?: ReferrerCategory}

// Analytics › Referrers: the sites that sent visitors, reduced to their host name, with the
// views that came without a referrer and those from links between the site's own pages.
export function AnalyticsReferrers({location}: {location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const labels = useAdminPatternLabels();
  const format = useDayFormat();
  const range = readRange(location.query);
  const pageValue = Number(location.query.get("paged") ?? "1");
  const page = Number.isInteger(pageValue) && pageValue > 0 ? pageValue : 1;
  const report = useReport(signal => readReferrers(range, page, perPage, signal), [range.from, range.to, page]);
  const data = report.data;
  const totals = data?.totals;
  const rows: Row[] = data && totals ? [
    ...(page === 1 ? [{key: "direct", source: t("Direct or unknown"), views: totals.direct_views, note: t("No referrer: typed addresses, bookmarks, apps and private browsing.")}] : []),
    ...data.items.map(item => ({key: "host:" + item.host, source: item.host, views: item.views, category: item.category})),
    ...(page === 1 && totals.other_referrer_views > 0 ? [{key: "other", source: t("Hosts not listed"),
      views: totals.other_referrer_views, note: t("More than 500 sites in a day, or an address that is not a host name.")}] : []),
  ] : [];
  const base = data?.entrances ?? 0;
  const columns: ListColumn<Row>[] = [
    {key: "source", header: t("Source"), primary: true, render: row => <>
      {row.key.startsWith("host:") ? <bdi className="ps-an-host">{row.source}</bdi> : <strong>{row.source}</strong>}
      {row.category && <> <CategoryChip category={row.category}/></>}
      {row.note && <span className="ps-an-row-note">{row.note}</span>}
    </>},
    {key: "views", header: t("Views"), className: "ps-an-number", render: row => format.count(row.views)},
    {key: "share", header: t("Share"), className: "ps-an-share-cell", render: row => {
      const percent = share(row.views, base);
      return <span className="ps-an-share"><span className="ps-an-share-track" aria-hidden="true">
        <span className="ps-an-share-bar" style={{inlineSize: `${percent}%`}}/></span>{percent}%</span>;
    }},
  ];

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Referrers")} actions={<a className="rc-button" href={exportHref("referrers", range)} download>{t("Download CSV")}</a>}>
      <Lead>{t("Only the host name of a referring page is kept, never the full address. Shares are of entrances: page views that came from other sites or with no referrer.")}</Lead>
    </ScreenHeader>
    <RangeBar path="analytics/referrers" range={range}/>
    {data && totals && <>
      <p className="ps-an-period">{t("{entrances} entrances: {external} from other sites, {direct} direct or unknown. Links between your own pages: {internal}.", {
        entrances: format.count(data.entrances), external: format.count(totals.referred_views), direct: format.count(totals.direct_views),
        internal: format.count(totals.internal_views)})}</p>
      <PostBox title={t("Where visitors came from")} className="ps-an-box">
        <CategoryShares caption={t("Where visitors came from")} count={format.count} entrances={data.entrances} views={data.categories}/>
      </PostBox>
    </>}
    <ListTable label={t("Referrers")} rows={rows} rowKey={row => row.key} columns={columns} className="ps-an-list"
      loading={report.pending} labels={{...labels.listTable, loading: t("Loading statistics…")}}
      empty={t("No views in this period.")}
      problem={report.error !== undefined ? <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/> : undefined}
      pagination={{page, pageCount: Math.max(1, Math.ceil((data?.total ?? 0) / perPage)), labels: labels.paginationLabels,
        disabled: report.pending, hrefFor: target => deskHref("analytics/referrers", {...rangeQuery(range), ...(target > 1 ? {paged: String(target)} : {})})}}/>
  </main>;
}
