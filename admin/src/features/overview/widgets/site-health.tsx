import {can, readsDrafts} from "../../../api";
import {useMemo} from "react";
import type {Session} from "../../../api";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {definePlural, deskPlural} from "../../../desk-language-packs";
import type {PluralCatalog} from "../../../desk-language-packs";
import {deskHref} from "../../../desk/router";
import {failedWindowDays} from "../overview-api";
import type {BackupStatus, CalendarItem, MailHealth, OverviewPaths, Page, SiteHealth, ThemeSelection, TraceSamples} from "../overview-api";
import {useSummaries, useSummary} from "../overview-data";
import type {Summary} from "../overview-data";
import {overviewMessages} from "../overview-messages";
import type {OverviewMessage} from "../overview-messages";
import {LoadProblem} from "../ui/load-problem";
import {backupsCheck, databaseCheck, mailCheck, publicationsCheck, schemaCheck, themeCheck, tracesCheck} from "./health-checks";
import type {HealthLevel, HealthResult} from "./health-checks";

const issues: PluralCatalog = definePlural("features/overview/widgets/site-health", {one: "{count} item needs attention", other: "{count} items need attention"});
const levelLabels: Record<HealthLevel, OverviewMessage> = {good: "Good", recommended: "Recommended", critical: "Critical"};
const levelMarks: Record<HealthLevel, string> = {good: "✓", recommended: "!", critical: "×"};

interface Row {
  key: string; label: OverviewMessage; path: string; summary: Summary<unknown>;
  check: (data: never) => HealthResult; link?: {label: OverviewMessage; href: string};
}

// Operators' checks, one row per source: database schema and server, backups, mail transport,
// the active theme, request sampling and failed scheduled publications. Each row loads on its
// own and offers Retry when its request fails; the summary counts what needs attention.
export function SiteHealthWidget({session, paths}: {session: Session; paths: OverviewPaths}) {
  const t = useMessages(overviewMessages);
  const {locale} = useDeskLanguage();
  const store = useSummaries();
  const drafts = readsDrafts(session);
  const health = useSummary<SiteHealth>(paths.health);
  const backups = useSummary<BackupStatus>(paths.backups);
  const mail = useSummary<MailHealth>(paths.mailHealth);
  const theme = useSummary<ThemeSelection>(can(session, "themes") ? paths.theme : null);
  const traces = useSummary<TraceSamples>(paths.traces);
  const failed = useSummary<Page<CalendarItem>>(drafts ? paths.failed : null);
  const now = useMemo(() => Date.now(), [backups]);
  const dates = useMemo(() => new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}), [locale]);

  const overdue = health.state === "ready" ? health.data.overdue_publication : undefined;
  const rows: Row[] = [
    {key: "schema", label: "Database schema", path: paths.health, summary: health, check: schemaCheck},
    {key: "database", label: "Database", path: paths.health, summary: health, check: databaseCheck},
    {key: "backups", label: "Backups", path: paths.backups, summary: backups, check: (data: BackupStatus) => backupsCheck(data, now),
      link: {label: "Backups", href: deskHref("tools/backups")}},
    {key: "mail", label: "Mail transport", path: paths.mailHealth, summary: mail, check: mailCheck, link: {label: "Mail", href: deskHref("tools/mail")}},
    ...can(session, "themes") ? [{key: "theme", label: "Active theme", path: paths.theme, summary: theme, check: themeCheck,
      link: {label: "Themes", href: deskHref("themes")}} satisfies Row] : [],
    {key: "traces", label: "Request diagnostics", path: paths.traces, summary: traces, check: tracesCheck,
      link: {label: "Diagnostics", href: deskHref("tools/diagnostics")}},
    ...overdue ? [{key:"overdue", label:"Overdue publications", path:paths.health, summary:health,
      check: () => ({level:"critical", message:"Still pending since {date}", at:overdue}),
      link:drafts ? {label:"Calendar", href:deskHref("calendar", {due:overdue})} : undefined} satisfies Row] : [],
    ...drafts ? [{key: "publications", label: "Scheduled publications", path: paths.failed, summary: failed,
      check: (data: Page<CalendarItem>) => publicationsCheck(data, failedWindowDays), link: {label: "Calendar", href: deskHref("calendar")}} satisfies Row] : [],
  ];
  const results = rows.map(row => row.summary.state === "ready" ? (row.check as (data: unknown) => HealthResult)(row.summary.data) : undefined);
  const pending = rows.some(row => row.summary.state === "loading" || row.summary.state === "idle");
  const attention = results.filter(result => result && result.level !== "good").length;
  const unavailable = rows.filter(row => row.summary.state === "failed").length;
  const summary = pending ? t("Checking…") : attention ? deskPlural(locale, issues, attention) :
    unavailable ? t("Some checks could not run.") : t("No problems found.");
  const tone = attention ? (results.some(result => result?.level === "critical") ? "critical" : "recommended") : pending || unavailable ? "neutral" : "good";

  return <div className="ps-health">
    <p className="ps-health-summary" data-tone={tone} role="status">{summary}</p>
    <table className="ps-health-table">
      <tbody>
        {rows.map((row, index) => {
          const result = results[index];
          return <tr key={row.key} data-check={row.key}>
            <th scope="row">{t(row.label)}</th>
            <td>
              {row.summary.state === "failed" ? <LoadProblem compact message={t("Could not load this check.")} detail={row.summary.detail}
                retryLabel={t("Retry")} onRetry={() => store.reload([row.path])}/> :
                !result ? <span className="ps-muted">{t("Checking…")}</span> : <>
                  <span className="ps-health-level" data-level={result.level}><span aria-hidden="true">{levelMarks[result.level]}</span> {t(levelLabels[result.level])}</span>
                  {" "}<span className="ps-health-text">{t(result.message, {...result.values, ...(result.at ? {date: dates.format(new Date(result.at))} : {})})}</span>
                  {row.link && <> · <a href={row.link.href}>{t(row.link.label)}</a></>}
                </>}
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}
