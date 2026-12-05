import {can} from "../../../api";
import type {Session} from "../../../api";
import {DeskIcon} from "../../../desk-icons";
import type {DeskIconName} from "../../../desk-icons";
import {useMessages} from "../../../desk-language";
import {deskHref} from "../../../desk/router";
import {failedWindowDays, pageCount} from "../overview-api";
import type {CalendarItem, ContentCounts, OverviewPaths, Page} from "../overview-api";
import {useSummary} from "../overview-data";
import type {Summary} from "../overview-data";
import {overviewMessages} from "../overview-messages";
import type {OverviewMessage} from "../overview-messages";

type Tone = "warning" | "critical";

// The cards above the widgets: queues that wait for someone. Review, schedule and mail counts are
// always shown (mail only to operators); failed publications and missing translations appear
// only when there is something to show.
export function NeedsAttention({session, paths}: {session: Session; paths: OverviewPaths}) {
  const t = useMessages(overviewMessages);
  const reviews = useSummary<Page<unknown>>(paths.reviews);
  const week = useSummary<Page<CalendarItem>>(paths.week);
  const mail = useSummary<Page<unknown>>(can(session, "settings") ? paths.mail : null);
  const failed = useSummary<Page<CalendarItem>>(paths.failed);
  const counts = useSummary<ContentCounts>(paths.counts);

  const value = (summary: Summary<Page<unknown>>) => summary.state === "ready" ? pageCount(summary.data) :
    summary.state === "failed" ? "—" : "…";
  const card = (key: string, summary: Summary<Page<unknown>>, icon: DeskIconName, label: OverviewMessage, link: OverviewMessage,
    href: string, tone?: Tone, note?: string) => {
    const shown = value(summary);
    const alert = tone && summary.state === "ready" && (summary.data.items?.length ?? 0) > 0 ? tone : undefined;
    return <a key={key} className="ps-overview-card" href={href} data-tone={alert} data-card={key}>
      <span className="ps-overview-card-label"><DeskIcon name={icon}/>{t(label)}</span>
      <strong>{shown}</strong>
      {summary.state === "failed" && <span className="rc-visually-hidden">{t("Could not load this count.")}</span>}
      <span className="ps-overview-card-link">{note ? `${note} · ` : ""}{t(link)}</span>
    </a>;
  };
  const failedCount = failed.state === "ready" ? failed.data.items?.length ?? 0 : 0;
  const gaps = counts.state === "ready" ? (counts.data.missing_translations ?? []).filter(gap => gap.missing > 0) : [];
  const missing = gaps.reduce((sum, gap) => sum + gap.missing, 0);

  return <section className="ps-overview-cards" aria-label={t("Needs attention")}>
    {card("reviews", reviews, "reviews", "Waiting for review", "Open reviews", deskHref("reviews"))}
    {card("scheduled", week, "calendar", "Scheduled in the next 7 days", "Open calendar", deskHref("calendar"))}
    {can(session, "settings") && card("mail", mail, "mail", "Mail with unknown outcome", "Check mail", deskHref("tools/mail", {state: "unknown"}), "warning")}
    {failedCount > 0 && card("failed", failed, "calendar", "Failed publications", "Open calendar", deskHref("calendar"), "critical",
      t("Last {days} days", {days: failedWindowDays}))}
    {missing > 0 && <a className="ps-overview-card" href={deskHref("articles")} data-card="translations">
      <span className="ps-overview-card-label"><DeskIcon name="articles"/>{t("Missing translations")}</span>
      <strong>{missing}</strong>
      <span className="ps-overview-card-link">{gaps.map(gap => `${gap.locale} ${gap.missing}`).join(" · ")} · {t("Open articles")}</span>
    </a>}
  </section>;
}
