import type {ReactNode} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {formatCount, formatShortDay} from "./analytics-format";
import {analyticsMessages} from "./analytics-messages";
import type {ArticleStatus} from "./analytics-api";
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
      {session.can_operate && <> <a href={deskHref("analytics/settings")}>{t("Turn it on in Analytics settings.")}</a></>}</p>
  </Notice>;
}

export function StatusChip({status}: {status: ArticleStatus}) {
  const t = useMessages(analyticsMessages);
  if (status === "published") return null;
  return <span className={`ps-an-chip is-${status}`}>{status === "deleted" ? t("Deleted") : t("Not public")}</span>;
}

export function useChartLabels(caption: string): BarChartLabels {
  const t = useMessages(analyticsMessages);
  return {caption, day: t("Day (UTC)"), total: t("Views"), showTable: t("Show as table"), hideTable: t("Hide table")};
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
