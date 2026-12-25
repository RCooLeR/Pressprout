import {can} from "../../api";
import {ListTable, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn, RowAction} from "@rcooler/react-admin";
import type {Session} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {exportHref, readArticles} from "./analytics-api";
import type {ArticleViews} from "./analytics-api";
import {publicURL} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import {rangeQuery, readRange} from "./analytics-range";
import {RangeBar} from "./range-bar";
import {Lead, ReportProblem, StatusChip, useDayFormat} from "./report-parts";
import {useReport} from "./ui/use-report";

const perPage = 20;

function pageFrom(query: URLSearchParams) {
  const page = Number(query.get("paged") ?? "1");
  return Number.isInteger(page) && page > 0 && page <= 100000 ? page : 1;
}

// Analytics › Articles: views by article and language in the range, busiest first, with numbered
// pages. A row opens the article's own statistics; Edit and View go to the editor and the site.
export function AnalyticsArticles({session, location}: {session: Session; location: DeskLocation}) {
  const t = useMessages(analyticsMessages);
  const labels = useAdminPatternLabels();
  const format = useDayFormat();
  const range = readRange(location.query);
  const page = pageFrom(location.query);
  const report = useReport(signal => readArticles(range, page, perPage, "", signal), [range.from, range.to, page]);
  const linked = rangeQuery(range);
  const data = report.data;
  const total = data?.total ?? 0;

  const columns: ListColumn<ArticleViews>[] = [
    {key: "title", header: t("Article"), primary: true, render: item => <>
      <a className="ps-an-title" href={deskHref("analytics/articles/" + item.content_id, linked)}><bdi>{item.title || t("Untitled")}</bdi></a>
      {" "}<StatusChip status={item.status}/>
    </>},
    {key: "language", header: t("Language"), render: item => <span className="ps-an-lang">{item.locale}</span>},
    {key: "type", header: t("Type"), render: item => item.type_label ? <bdi>{item.type_label}</bdi> : <span className="ps-muted">—</span>},
    {key: "views", header: t("Views"), className: "ps-an-number", render: item => format.count(item.views)},
  ];
  const rowActions = (item: ArticleViews): RowAction[] => {
    const actions: RowAction[] = [{key: "stats", label: t("Stats"), href: deskHref("analytics/articles/" + item.content_id, linked)}];
    if (item.status !== "deleted") actions.push({key: "edit", label: can(session, "content") ? t("Edit") : t("Open"), href: deskHref("articles/" + item.content_id)});
    const live = item.status === "published" ? publicURL(session.public_origin, item.path, session.site_languages) : undefined;
    if (live) actions.push({key: "view", label: t("View"), href: live});
    return actions;
  };

  return <main id="main" className="ps-main ps-analytics" lang={format.locale}>
    <ScreenHeader title={t("Article views")} actions={<a className="rc-button" href={exportHref("articles", range)} download>{t("Download CSV")}</a>}>
      <Lead>{t("Each language of an article counts on its own. The CSV holds views by article, language and day.")}</Lead>
    </ScreenHeader>
    <RangeBar path="analytics/articles" range={range}/>
    <ListTable label={t("Article views")} rows={data?.items ?? []} rowKey={item => item.content_id} rowLabel={item => item.title}
      columns={columns} rowActions={rowActions} className="ps-an-list"
      loading={report.pending} labels={{...labels.listTable, loading: t("Loading statistics…")}}
      empty={t("No article views in this period.")}
      problem={report.error !== undefined ? <ReportProblem error={report.error} retry={report.retry} what={t("Could not load the statistics.")}/> : undefined}
      pagination={{page, pageCount: Math.max(1, Math.ceil(total / perPage)), total, labels: labels.paginationLabels, disabled: report.pending,
        hrefFor: target => deskHref("analytics/articles", {...linked, ...(target > 1 ? {paged: String(target)} : {})})}}/>
  </main>;
}
