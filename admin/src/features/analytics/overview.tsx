import {PostBox, ScreenHeader} from "@rcooler/react-admin";
import {canSiteWide} from "../../api";
import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {exportHref, readOverview} from "./analytics-api";
import {formatLongDay} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {CategoryChip, CategoryShares, Lead, ListingName, ReportProblem, StatusChip, useChartLabels, useDayFormat} from "./report-parts";
import {BarChart} from "./ui/bar-chart";
import {StatTile, percentChange} from "./ui/stat-tile";
import {useReport} from "./ui/use-report";

// Analytics › Overview, like Jetpack Stats: totals for the range against the period before it,
// views per day, and the top articles, referrers and searches, each linking to its full report.
export function AnalyticsOverview({session, location}: {session: Session; location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const range = readRange(location.query);
  const report = useReport(signal => readOverview(range, signal), [range.from, range.to]);
  const format = useDayFormat();
  const chartLabels = useChartLabels(t("Views per day"));
  const data = report.data;
  const linked = rangeQuery(range);
  const change = (current: number, previous: number) => {
    if (!data?.comparison_available) return undefined;
    const percent = percentChange(current, previous);
    if (percent === undefined) return t("No views in the period before");
    return t("{change} against {previous}", {change: (percent > 0 ? "+" : "") + percent + "%", previous: format.count(previous)});
  };

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Analytics")} actions={<a className="rc-button" href={exportHref("days", range)} download>{t("Download CSV")}</a>}>

      <Lead>{t("Views of your articles and listing pages, and site searches, counted on the server without cookies or personal data.")}</Lead>
    </ScreenHeader>
    <RangeBar path="analytics" range={range}/>
    {report.error !== undefined && <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/>}
    {!data && report.pending && <p role="status">{t("Loading statistics…")}</p>}
    {data && <>
      {data.comparison_available && <p className="ps-an-period">{t("{from} to {to}, compared with {previousFrom} to {previousTo}.", {
        from: formatLongDay(data.from, format.locale), to: formatLongDay(data.to, format.locale),
        previousFrom: formatLongDay(data.previous_from, format.locale), previousTo: formatLongDay(data.previous_to, format.locale)})}</p>}
      <div className="ps-an-tiles">
        <StatTile label={t("Views")} value={format.count(data.totals.views)} detail={change(data.totals.views, data.previous.views)}/>
        <StatTile label={t("Listing views")} value={format.count(data.totals.listing_views)}
          detail={change(data.totals.listing_views, data.previous.listing_views)}/>
        <StatTile label={t("Entrances")} value={format.count(data.totals.entrances)}
          detail={t("{count} from other sites", {count: format.count(data.totals.referred_views)})}/>
        <StatTile label={t("Site searches")} value={format.count(data.totals.searches)}
          detail={t("{count} without results", {count: format.count(data.totals.empty_searches)})}/>
        <StatTile label={t("404 errors")} value={data.to < data.retention.not_found_from ? "—" : format.count(data.totals.not_found)}
          detail={<>{data.from < data.retention.not_found_from && <span>{data.to < data.retention.not_found_from ? t("404 history has expired for this period.") : t("404 counts cover {from} to {to}.", {from: data.retention.not_found_from, to: data.to})} </span>}<a href={deskHref(canSiteWide(session, "seo") ? "tools/404" : "analytics/not-found")}>{data.not_found_monitor ? t("Open the 404 report") : t("The 404 monitor is off")}</a></>}/>
      </div>
      <PostBox title={t("Views per day")} className="ps-an-box">
        <BarChart days={format.days(data.days, day => [day.views, day.listing_views])}
          series={[{label: t("Article views"), tone: "primary"}, {label: t("Listing views"), tone: "secondary"}]}
          labels={chartLabels} format={format.count}/>
      </PostBox>
      <div className="ps-an-columns">
        <PostBox title={t("Top articles")} className="ps-an-box">
          {data.top_articles.length ? <table className="ps-an-table">
            <thead><tr><th scope="col">{t("Article")}</th><th scope="col" className="ps-an-number">{t("Views")}</th></tr></thead>
            <tbody>{data.top_articles.map(item => <tr key={item.content_id}>
              <td><a href={deskHref("analytics/articles/" + item.content_id, linked)}><bdi>{item.title || t("Untitled")}</bdi></a>
                <span className="ps-an-lang">{item.locale}</span> <StatusChip status={item.status}/></td>
              <td className="ps-an-number">{format.count(item.views)}</td>
            </tr>)}</tbody>
          </table> : <p className="ps-an-empty">{t("No article views in this period.")}</p>}
          <p className="ps-an-more"><a href={deskHref("analytics/articles", linked)}>{t("All article views")}</a></p>
        </PostBox>
        <PostBox title={t("Top listings")} className="ps-an-box">
          {data.top_listings.length ? <table className="ps-an-table">
            <thead><tr><th scope="col">{t("Listing")}</th><th scope="col" className="ps-an-number">{t("Views")}</th></tr></thead>
            <tbody>{data.top_listings.map(item => <tr key={`${item.kind}\u0000${item.ref}\u0000${item.locale}`}>
              <td><ListingName item={item}/><span className="ps-an-lang">{item.locale}</span></td>
              <td className="ps-an-number">{format.count(item.views)}</td>
            </tr>)}</tbody>
          </table> : <p className="ps-an-empty">{t("No listing views in this period.")}</p>}
          <p className="ps-an-more"><a href={deskHref("analytics/listings", linked)}>{t("All listing views")}</a></p>
        </PostBox>
        <PostBox title={t("Referrers")} className="ps-an-box">
          <CategoryShares caption={t("Where visitors came from")} count={format.count} entrances={data.totals.entrances} views={{
            search: data.totals.search_views, social: data.totals.social_views, direct: data.totals.direct_views,
            other: Math.max(0, data.totals.referred_views - data.totals.search_views - data.totals.social_views)}}/>
          {data.top_referrers.length > 0 && <table className="ps-an-table">
            <thead><tr><th scope="col">{t("Source")}</th><th scope="col" className="ps-an-number">{t("Views")}</th></tr></thead>
            <tbody>{data.top_referrers.map(item => <tr key={item.host}>
              <td><bdi>{item.host}</bdi> <CategoryChip category={item.category}/></td>
              <td className="ps-an-number">{format.count(item.views)}</td>
            </tr>)}</tbody>
          </table>}
          <p className="ps-an-note">{t("Links between your own pages: {count} views.", {count: format.count(data.totals.internal_views)})}</p>
          <p className="ps-an-more"><a href={deskHref("analytics/referrers", linked)}>{t("All referrers")}</a></p>
        </PostBox>
        <PostBox title={t("Searches")} className="ps-an-box">
          {data.from < data.retention.search_from && data.to >= data.retention.search_from && <p>{t("Search terms cover {from} to {to}.", {from: data.retention.search_from, to: data.to})}</p>}
          {data.to < data.retention.search_from ? <p>{t("Search terms have expired for this period.")}</p> : data.top_searches.length ? <table className="ps-an-table">
            <thead><tr><th scope="col">{t("Search term")}</th><th scope="col" className="ps-an-number">{t("Searches")}</th>
              <th scope="col" className="ps-an-number">{t("No results")}</th></tr></thead>
            <tbody>{data.top_searches.map(item => <tr key={item.locale + "\u0000" + item.term}>
              <td><bdi>{item.term}</bdi> <span className="ps-an-lang">{item.locale}</span></td>
              <td className="ps-an-number">{format.count(item.searches)}</td><td className="ps-an-number">{format.count(item.empty)}</td>
            </tr>)}</tbody>
          </table> : <p className="ps-an-empty">{t("No search term reached {count} searches in this period.", {count: data.retention.term_threshold})}</p>}
          {data.hidden_terms > 0 && <p className="ps-an-note">{t("{searches} searches for {terms} other terms, each searched fewer than {count} times.", {
            searches: format.count(data.hidden_searches), terms: format.count(data.hidden_terms), count: data.retention.term_threshold})}</p>}
          <p className="ps-an-more"><a href={deskHref("analytics/searches", linked)}>{t("All searches")}</a></p>
        </PostBox>
      </div>
      <p className="ps-an-note">{t("Bots, link previews, prefetches and visitors who ask not to be tracked (Do Not Track or Global Privacy Control) are not counted. Filtered bot requests in this period: {count}.", {count: format.count(data.totals.bot_requests)})}</p>
    </>}
  </main>;
}
