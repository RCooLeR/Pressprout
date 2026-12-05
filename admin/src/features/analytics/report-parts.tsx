import type {ReactNode} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText, can} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {formatCount, formatShortDay, share} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import type {ArticleStatus, Listing, ReferrerCategory} from "./analytics-api";
import type {BarChartLabels, ChartDay} from "./ui/bar-chart";

// Pieces every Analytics screen shares: the load error, the collection-off notice, the status
// chip of an article that is no longer public, and chart texts.

export function ReportProblem({error, retry, what}: {error: unknown; retry: () => void; what: string}) {
  const t = useMessages(analyticsMessages);
  return <Notice tone="error" inline>
    <p>{what} <span lang="en">{errorText(error)}</span></p>
    <button type="button" className="rc-button" onClick={retry}>{t("Retry")}</button>
  </Notice>;
}

export function CollectionOff({session}: {session: Session}) {
  const t = useMessages(analyticsMessages);
  return <Notice tone="warning">
    <p>{t("Statistics collection is off. The reports show what was counted before.")}
      {can(session, "analytics") && <> <a href={deskHref("analytics/settings")}>{t("Turn it on in Analytics settings.")}</a></>}</p>
  </Notice>;
}

export function StatusChip({status}: {status: ArticleStatus}) {
  const t = useMessages(analyticsMessages);
  if (status === "published") return null;
  return <span className={`ps-an-chip is-${status}`}>{status === "deleted" ? t("Deleted") : t("Not public")}</span>;
}

/** The label of a listing page: what it lists, with a chip for a term's kind. */
export function ListingName({item}: {item: Listing}) {
  const t = useMessages(analyticsMessages);
  switch (item.kind) {
    case "home": return <>{t("Home page")}</>;
    case "archive": return <>{t("Latest articles")}</>;
    case "posts": return <bdi>{item.title || t("Posts page")}</bdi>;
    case "type": return <bdi>{t("{title} archive", {title: item.title || item.ref})}</bdi>;
    case "term": return item.title
      ? <><bdi>{item.title}</bdi> <span className="ps-an-chip">{item.group === "tag" ? t("Tag") : t("Category")}</span></>
      : <span className="ps-an-chip is-deleted">{t("Deleted term")}</span>;
  }
}

export function useCategoryNames(): Record<ReferrerCategory | "direct", string> {
  const t = useMessages(analyticsMessages);
  return {search: t("Search engines"), social: t("Social networks"), direct: t("Direct or unknown"), other: t("Other sites")};
}

export function CategoryChip({category}: {category: ReferrerCategory}) {
  const names = useCategoryNames();
  return <span className={`ps-an-chip is-${category}`}>{names[category]}</span>;
}

export type CategoryViews = Readonly<Record<ReferrerCategory | "direct", number>>;

/** The four referrer categories with their views and their share of the entrances. */
export function CategoryShares({views, entrances, count, caption}: {views: CategoryViews; entrances: number; count: (value: number) => string; caption: string}) {
  const t = useMessages(analyticsMessages);
  const names = useCategoryNames();
  const order = ["search", "social", "direct", "other"] as const;
  return <table className="ps-an-table ps-an-categories">
    <caption className="visually-hidden">{caption}</caption>
    <thead><tr><th scope="col">{t("Source")}</th><th scope="col" className="ps-an-number">{t("Views")}</th><th scope="col" className="ps-an-share-cell">{t("Share")}</th></tr></thead>
    <tbody>{order.map(key => {
      const percent = share(views[key], entrances);
      return <tr key={key}>
        <th scope="row">{names[key]}</th>
        <td className="ps-an-number">{count(views[key])}</td>
        <td className="ps-an-share-cell"><span className="ps-an-share"><span className="ps-an-share-track" aria-hidden="true">
          <span className="ps-an-share-bar" style={{inlineSize: `${percent}%`}}/></span>{percent}%</span></td>
      </tr>;
    })}</tbody>
  </table>;
}

export function useChartLabels(caption: string): BarChartLabels {
  const t = useMessages(analyticsMessages);
  return {caption, day: t("Day"), total: t("Views"), showTable: t("Show as table"), hideTable: t("Hide table")};
}

export function useDayFormat() {
  const {locale} = useDeskLanguage();
  return {
    locale,
    count: (value: number) => formatCount(value, locale),
    days: <T extends {date: string}>(days: readonly T[], values: (day: T) => readonly number[]): ChartDay[] =>
      days.map(day => ({key: day.date, label: formatShortDay(day.date, locale), values: values(day)})),
  };
}

export function Lead({children}: {children: ReactNode}) {
  return <p className="ps-an-lead">{children}</p>;
}
