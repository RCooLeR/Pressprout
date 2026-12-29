import {useEffect, useMemo, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {Article} from "./api";
import {PublicationEventLink} from "./publication-events";
import {scheduleOffset, zonedScheduleInstants} from "./scheduling-time";
import {useDeskLanguage, useMessages} from "./desk-language";
import {isScheduleMessage, scheduleMessages} from "./schedule-messages";
import type {ScheduleMessage} from "./schedule-messages";
import {deskTimeZone} from "./desk-time";

import {readSchedule, type Schedule, type ScheduleAction} from "./schedule-api";
import {PublicationCanceled, useUnpreparedPictures} from "./features/editor/unprepared-pictures";

export function instantLabel(instant: string, zone: string, locale: string) {
  const date = new Date(instant);
  const localTime = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short", timeZone: zone}).format(date);
  return `${localTime} ${scheduleOffset(date, zone)}`;
}

const actionLabels = {publish: "Publish", replace: "Replace live edition", withdraw: "Withdraw live edition"} as const;
export const scheduleIssues: Record<string, ScheduleMessage> = {
  edition_changed: "The pinned edition changed before this action ran.",
  window_elapsed: "The publication window ended before launch.",
  grant_revoked: "The scheduler’s publication permission changed before this action ran.",
  route_conflict: "Another page or garden uses the planned address.",
  review_required: "This revision needed an approved review.",
  revision_unavailable: "The planned revision is no longer available.",
  invalid_publication: "The article no longer meets the rules for publication.",
};

export function ScheduleOccurrence({label, instants, value, disabled, timeZone, onChange}: {
  label: string; instants: Date[]; value: string; disabled: boolean; timeZone?: string; onChange: (instant: string) => void;
}) {
  const t = useMessages(scheduleMessages);
  const zone = timeZone || deskTimeZone();
  if (instants.length < 2) return null;
  return <label>{label}<select value={value} onChange={event => onChange(event.target.value)} disabled={disabled}>
    <option value="">{t("Choose an occurrence")}</option>
    {instants.map((instant, index) => <option key={instant.toISOString()} value={instant.toISOString()}>
      {t(index === 0 ? "First occurrence" : "Second occurrence")} ({scheduleOffset(instant, zone)})
    </option>)}
  </select></label>;
}

export function chooseInstant(instants: Date[], occurrence: string) {
  return instants.length > 1 ? instants.find(instant => instant.toISOString() === occurrence) : instants[0];
}

export function Scheduling({article, path, visibility, blocked, canOpenEvents, onStale}: {
  article: Article; path: string; visibility: string; blocked: boolean; canOpenEvents: boolean; onStale: () => Promise<void>;
}) {
  const t = useMessages(scheduleMessages);
  const {locale} = useDeskLanguage();
  const [schedule, setSchedule] = useState<Schedule | null>();
  const [due, setDue] = useState("");
  const [end, setEnd] = useState("");
  const [selectedAction, setSelectedAction] = useState<ScheduleAction>();
  const [occurrence, setOccurrence] = useState<{instant: string; version: number}>();
  const [endOccurrence, setEndOccurrence] = useState<{instant: string; version: number}>();
  const [problem, setProblem] = useState<string | {refresh: string}>("");
  const [notice, setNotice] = useState<ScheduleMessage | "">("");
  const [warnings, setWarnings] = useState<string[]>([]);
  const pictures = useUnpreparedPictures();
  const [busy, setBusy] = useState(false);
  const endpoint = `/content/${article.content_id}/schedule`;
  const zone = deskTimeZone();
  const instants = useMemo(() => zonedScheduleInstants(due, zone), [due, zone]);
  const endInstants = useMemo(() => zonedScheduleInstants(end, zone), [end, zone]);
  const selectedInstant = occurrence?.version === article.version ? occurrence.instant : "";
  const selectedEnd = endOccurrence?.version === article.version ? endOccurrence.instant : "";
  const liveEdition = article.published_revision && article.generation ? {
    expected_public_revision: article.published_revision, expected_publication_generation: article.generation,
  } : null;
  const action = liveEdition ? selectedAction ?? "replace" : "publish";
  const withdrawing = action === "withdraw";
  const disabled = blocked || busy;

  useEffect(() => {
    let active = true;
    readSchedule(article.content_id).then(result => { if (active) setSchedule(result); }, error => { if (active) setProblem(errorText(error)); });
    return () => { active = false; };
  }, [article.content_id, article.version]);

  /** revision is the one that a new schedule publishes. */
  const update = async (method: "PUT" | "DELETE", body: unknown, revision?: number) => {
    setBusy(true); setProblem(""); setNotice(""); setWarnings([]);
    try {
      if (revision) await pictures.check(article.content_id, revision);
      const saved = await api<Schedule>(endpoint, method, body, article.version);
      setSchedule(saved);
      setWarnings(method === "PUT" ? saved.warnings ?? [] : []);
      const withdrawal = saved.action === "withdraw";
      if (method === "PUT") setNotice(withdrawal ? "Withdrawal scheduled." : "Publication scheduled.");
      else setNotice(withdrawal ? "Scheduled withdrawal canceled." : "Scheduled publication canceled.");
      setOccurrence(undefined);
      setEndOccurrence(undefined);
      if (method === "PUT") { setDue(""); setEnd(""); }
    } catch (error) {
      if (error instanceof PublicationCanceled) return;
      setProblem(errorText(error));
      if (error instanceof APIError && (error.status === 412 || error.status === 409)) {
        setOccurrence(undefined);
        setEndOccurrence(undefined);
        try { setSchedule(await readSchedule(article.content_id)); await onStale(); }
        catch (refreshError) { setProblem({refresh: errorText(refreshError)}); }
      }
    } finally { setBusy(false); }
  };

  const submit = (move?: Schedule) => {
    if (!move && !withdrawing && !path) { setProblem("Enter a publication path before scheduling."); return; }
    const date = chooseInstant(instants, selectedInstant);
    if (instants.length > 1 && !date) {
      setProblem("Choose which occurrence of this local time to schedule.");
      return;
    }
    if (!date || date <= new Date()) {
      setProblem("Choose a valid future time in your local time zone.");
      return;
    }
    if (move) {
      if (move.end_at && date >= new Date(move.end_at)) {
        setProblem("Choose a valid end time after publication. If the local time repeats, choose its occurrence.");
        return;
      }
      const {action, generation, timezone, revision, path, visibility, end_at, expected_public_revision, expected_publication_generation} = move;
      const edition = action === "publish" ? {} : {expected_public_revision, expected_publication_generation};
      void update("PUT", {action, expected_generation:generation, timezone, due_at:date.toISOString(), ...edition,
        ...(action === "withdraw" ? {} : {revision, path, visibility, end_at})}, action === "withdraw" ? undefined : revision);
      return;
    }
    const endDate = withdrawing || !end ? undefined : chooseInstant(endInstants, selectedEnd);
    if (!withdrawing && end && (!endDate || endDate <= date)) {
      setProblem("Choose a valid end time after publication. If the local time repeats, choose its occurrence.");
      return;
    }
    const intent = {action, due_at: date.toISOString(), timezone: zone, expected_generation: schedule?.generation ?? 0};
    const edition = action === "publish" ? {} : liveEdition;
    void update("PUT", withdrawing ? {...intent, ...edition} : {
      ...intent, ...edition, revision: article.draft_revision, path, visibility, end_at: endDate?.toISOString(),
    }, withdrawing ? undefined : article.draft_revision);
  };

  return <details className="ps-panel ps-metabox ps-schedule" lang={locale}>
    {pictures.dialog}
    <summary id="article-schedule-title">{t("Schedule publication")}</summary>
    {problem && <p className="ps-notice" role="alert">{typeof problem === "object"
      ? <>{t("Could not refresh the schedule.")} <span lang="en">{problem.refresh}</span></>
      : isScheduleMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {notice && <p role="status">{t(notice)}</p>}
    {warnings.includes("cover-not-prepared") && <p role="alert">{t("The featured image is not prepared for the public site, so the article will be published without it. Prepare it in the media library before the publication time.")}</p>}
    {warnings.includes("content-pictures-not-prepared") && <p role="alert">{t("Some pictures in the article are not prepared for the public site, so visitors will not see them. Prepare them in the media library before the publication time.")}</p>}
    {schedule === undefined && !problem && <p role="status">{t("Loading schedule…")}</p>}
    {schedule && <>
      <p><strong>{isScheduleMessage(schedule.state) ? t(schedule.state) : schedule.state}</strong> · {t(actionLabels[schedule.action] ?? "Publish")} · {t("Revision")} {String(schedule.revision)}</p>
      <p className="ps-muted">{instantLabel(schedule.due_at, schedule.timezone, locale)} ({schedule.timezone}) · {schedule.path}</p>
      {schedule.end_at && <p>{t("Window ends")} {instantLabel(schedule.end_at, schedule.timezone, locale)}.</p>}
      {schedule.window_started_at && <p>{t("Window opened")} {instantLabel(schedule.window_started_at, schedule.timezone, locale)}.</p>}
      {schedule.failure_reason && <p>{scheduleIssues[schedule.failure_reason] ? t(scheduleIssues[schedule.failure_reason]) : schedule.failure_reason}</p>}
      {canOpenEvents && schedule.window_publication_event_id && <p><PublicationEventLink id={schedule.window_publication_event_id} label={t("View publication event")}/></p>}
      {canOpenEvents && schedule.state === "completed" && schedule.publication_event_id &&
        <p><PublicationEventLink id={schedule.publication_event_id} label={t("View publication event")}/></p>}
      {schedule.state === "pending" && <button type="button" disabled={disabled} onClick={() => {
        if (window.confirm(t("Cancel this scheduled action?"))) void update("DELETE", {expected_generation: schedule.generation});
      }}>{t("Cancel schedule")}</button>}
    </>}
    <form onSubmit={event => { event.preventDefault(); submit(); }}>
      {liveEdition && <label>{t("Scheduled action")}<select value={action} onChange={event => {
        setSelectedAction(event.target.value === "withdraw" ? "withdraw" : "replace");
        setProblem("");
      }} disabled={disabled}>
        <option value="replace">{t("Replace live edition with this draft")}</option>
        <option value="withdraw">{t("Withdraw live edition")}</option>
      </select></label>}
      <label>{t(withdrawing ? "Withdraw at" : "Publish at")}<input type="datetime-local" required value={due} onChange={event => {
        setDue(event.target.value); setOccurrence(undefined); setProblem("");
      }} disabled={disabled} /></label>
      <p className="ps-muted">{zone} · {withdrawing ? t("Applies only to the current live edition.") :
        <a href="#article-publication-visibility">{t("Uses the path and visibility in Publish.")}</a>}</p>
      <ScheduleOccurrence label={t("Occurrence")} instants={instants} value={selectedInstant} disabled={disabled} timeZone={zone} onChange={instant => {
        setOccurrence({instant, version: article.version}); setProblem("");
      }} />
      {schedule?.state === "pending" && <>
        <button type="button" disabled={disabled} onClick={() => submit(schedule)}>{t("Change time")}</button>
        <p className="ps-muted">{t("Only the scheduled time changes. The saved action, revision, path, visibility and end time stay the same.")}</p>
      </>}
      {!withdrawing && <>
        <label>{t("End at (optional)")}<input type="datetime-local" value={end} onChange={event => {
          setEnd(event.target.value); setEndOccurrence(undefined); setProblem("");
        }} disabled={disabled} /></label>
        <ScheduleOccurrence label={t("End time occurrence")} instants={endInstants} value={selectedEnd} disabled={disabled} timeZone={zone} onChange={instant => {
          setEndOccurrence({instant, version: article.version}); setProblem("");
        }} />
      </>}
      <button type="submit" disabled={disabled || schedule === undefined}>{t(schedule?.state === "pending" ? "Replace schedule" : "Schedule")}</button>
    </form>
  </details>;
}
