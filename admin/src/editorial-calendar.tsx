import {useEffect, useMemo, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "./api";
import {EditorialCampaigns} from "./editorial-campaigns";
import {useDeskLanguage, useMessages} from "./desk-language";
import {canonicalZone, deskTimeZone, timeZoneNames} from "./desk-time";
import {SiteLanguageSelect} from "./site-language-select";
import {isScheduleMessage, scheduleMessages} from "./schedule-messages";

interface CalendarItem {
  schedule_id: string;
  content_id: string;
  title: string;
  locale: string;
  revision: number;
  due_at: string;
  timezone: string;
  state: string;
  visibility: string;
  action: "publish" | "replace" | "withdraw";
  end_at?: string;
  projected?: boolean;
}

const calendarKey = (item: CalendarItem) => item.schedule_id + "/" + item.due_at;

interface CalendarPage {items: CalendarItem[]; next?: string}
interface CalendarFilters {from: string; through: string; timezone: string; state: string; locale: string; mine: boolean}

const stateLabels = {pending: "Pending", completed: "Completed", failed: "Failed", canceled: "Canceled"} as const;
const dayInMs = 86_400_000;

function civilDateFormatter(timeZone: string) {
  return new Intl.DateTimeFormat("en", {timeZone, year:"numeric", month:"2-digit", day:"2-digit"});
}

function civilDate(instant: Date, formatter: Intl.DateTimeFormat) {
  const parts = formatter.formatToParts(instant);
  const value = (key: string) => parts.find(part => part.type === key)?.value;
  return `${value("year")}-${value("month")}-${value("day")}`;
}

function offsetDate(date: string, days: number) {
  return new Date(Date.parse(date + "T00:00:00Z") + days * dayInMs).toISOString().slice(0, 10);
}

/** timeZone when this browser can format it, so a site zone it does not know falls back. */
function knownZone(timeZone?: string) {
  if (!timeZone) return undefined;
  const zone = canonicalZone(timeZone);
  try { civilDateFormatter(zone); return zone; } catch { return undefined; }
}

/** Every civil date from through, at most 62 days. */
function civilDays(from: string, through: string) {
  const days: string[] = [];
  for (let date = from; date <= through && days.length < 62; date = offsetDate(date, 1)) days.push(date);
  return days;
}

/** A civil date (YYYY-MM-DD) as a UTC instant, for formatting it without shifting the day. */
const civilInstant = (date: string) => new Date(date + "T00:00:00Z");

/** The next seven days in timeZone: the site's zone from General settings, else the browser's. */
export function defaultFilters(timeZone = deskTimeZone()): CalendarFilters {
  const today = civilDate(new Date(), civilDateFormatter(timeZone));
  return {from:today, through:offsetDate(today, 6), timezone:timeZone, state:"pending", locale:"", mine:false};
}

export function EditorialCalendar({onOpen, canEdit, canPublish, timeZone, due, campaign}: {due?: string | null; campaign?: string | null; onOpen: (id: string) => void; canEdit: boolean; canPublish: boolean; timeZone?: string}) {
  const t = useMessages(scheduleMessages);
  const {locale} = useDeskLanguage();
  const [filters, setFilters] = useState(() => {
    const initial = defaultFilters(knownZone(timeZone) ?? deskTimeZone());
    if (!due || !Number.isFinite(Date.parse(due))) return initial;
    const date = civilDate(new Date(due), civilDateFormatter(initial.timezone));
    return {...initial, from:date, through:date};
  });
  const [request, setRequest] = useState<{filters: CalendarFilters; after?: string}>(() => ({filters}));
  const [result, setResult] = useState<CalendarPage & {filters?: CalendarFilters}>({items:[]});
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [forbidden, setForbidden] = useState(false);
  const active = request.filters;
  const dayFormat = useMemo(() => civilDateFormatter(active.timezone), [active.timezone]);
  const timeFormat = useMemo(() => new Intl.DateTimeFormat(locale, {
    timeZone:active.timezone, hour:"numeric", minute:"2-digit", timeZoneName:"shortOffset",
  }), [locale, active.timezone]);

  useEffect(() => {
    const abort = new AbortController();
    const {from, through, timezone, state, locale, mine} = request.filters;
    const query = new URLSearchParams({from, through, timezone, state});
    if (locale) query.set("locale", locale);
    if (mine) query.set("mine", "1");
    if (request.after) query.set("after", request.after);
    setPending(true); setProblem(""); setForbidden(false);
    if (!request.after) setResult({items:[]});
    api<CalendarPage>(`/editorial-calendar?${query}`, "GET", undefined, undefined, abort.signal).then(page => {
      if (abort.signal.aborted) return;
      setResult(previous => {
        const items = request.after ? [...previous.items, ...page.items] : page.items;
        return {...page, filters:request.filters, items:[...new Map(items.map(item => [calendarKey(item), item])).values()]};
      });
    }).catch(error => {
      if (abort.signal.aborted) return;
      setForbidden(error instanceof APIError && error.status === 403);
      setProblem(errorText(error));
    }).finally(() => { if (!abort.signal.aborted) setPending(false); });
    return () => abort.abort();
  }, [request]);

  const show = (event: FormEvent) => {
    event.preventDefault();
    const next = {...filters, timezone:filters.timezone.trim(), locale:filters.locale.trim()};
    try { new Intl.DateTimeFormat(undefined, {timeZone:next.timezone}); }
    catch { setProblem("Choose a valid time zone."); return; }
    setRequest({filters:next});
  };
  const changeRange = (direction: -1 | 1) => {
    const days = (Date.parse(active.through) - Date.parse(active.from)) / dayInMs + 1;
    if (!Number.isInteger(days) || days < 1 || days > 62) return;
    const next = {...active, from:offsetDate(active.from, direction * days), through:offsetDate(active.through, direction * days)};
    setFilters(next);
    setRequest({filters:next});
  };
  const groups = new Map<string, CalendarItem[]>();
  // A successful response has already validated the zone and civil interval.
  for (const item of result.filters === active ? result.items : []) {
    const date = civilDate(new Date(item.due_at), dayFormat);
    const day = groups.get(date);
    if (day) day.push(item);
    else groups.set(date, [item]);
  }
  // Filter values and day grouping use civil dates in the selected zone.
  // Switching the interface language changes only the presentation.
  const zonedTime = (instant: string) => timeFormat.format(new Date(instant));
  const last = result.items.at(-1);
  const incompleteFrom = result.next && last && civilDate(new Date(last.due_at), dayFormat);
  const dayHeading = new Intl.DateTimeFormat(locale, {weekday: "short", day: "numeric", month: "short", timeZone: "UTC"});
  const dayName = new Intl.DateTimeFormat(locale, {dateStyle: "full", timeZone: "UTC"});
  const period = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeZone: "UTC"});
  const today = civilDate(new Date(), dayFormat);
  const zones = timeZoneNames();
  const zonedDate = (instant: string) => civilDate(new Date(instant), dayFormat);
  const actionLabel = {publish:"Publish", replace:"Replace live revision", withdraw:"Withdraw"} as const;

  return <main className="ps-main ps-types" id="main" lang={locale} aria-labelledby="calendar-heading">
    <div className="ps-page-heading"><h1 id="calendar-heading">{t("Editorial calendar")}</h1></div>
    <form className="ps-panel ps-calendar-filters" onSubmit={show}>
      <div className="ps-form-row">
        <label>{t("From")}<input type="date" required value={filters.from} onChange={event => setFilters({...filters, from:event.target.value})}/></label>
        <label>{t("Through")}<input type="date" required min={filters.from} value={filters.through} onChange={event => setFilters({...filters, through:event.target.value})}/></label>
        <label>{t("Time zone")}<select required value={filters.timezone} onChange={event => setFilters({...filters, timezone:event.target.value})}>
          {(zones.includes(filters.timezone) ? zones : [filters.timezone, ...zones]).map(zone => <option key={zone} value={zone}>{zone}</option>)}
        </select></label>
        <label>{t("Schedule state")}<select aria-label={t("Schedule state")} value={filters.state}
          onChange={event => setFilters({...filters, state:event.target.value})}>
          {Object.entries(stateLabels).map(([state, label]) => <option key={state} value={state}>{t(label)}</option>)}
        </select></label>
        <label>{t("Locale")}<SiteLanguageSelect value={filters.locale} anyLabel={t("All languages")} onChange={tag => setFilters({...filters, locale:tag})}/></label>
      </div>
      <label><input type="checkbox" checked={filters.mine} onChange={event => setFilters({...filters, mine:event.target.checked})}/> {t("Only articles I own")}</label>
      <div className="ps-actions">
        <button type="submit" className="ps-primary">{t("Show dates")}</button>
      </div>
    </form>
    <div className="ps-range-navigation ps-actions">
      <strong>{period.formatRange(civilInstant(active.from), civilInstant(active.through))}</strong>
      <button type="button" disabled={pending || !!problem} onClick={() => changeRange(-1)}>{t("Previous dates")}</button>
      <button type="button" disabled={pending || !!problem} onClick={() => changeRange(1)}>{t("Next dates")}</button>
    </div>
    {pending && <p role="status">{t("Loading schedules…")}</p>}
    {problem && <p className="ps-notice" role="alert">{isScheduleMessage(problem) ? t(problem) : <span lang="en">{problem}</span>}
      {forbidden && <> {t("Clear the locale filter or contact a site operator if you need access.")}</>}
    </p>}
    {!pending && !problem && !groups.size && <p role="status">{t("No schedules in these dates. Change the dates or filters, or open an article to schedule it.")}</p>}
    {!problem && result.filters === active && <div className="ps-calendar-grid">{civilDays(active.from, active.through).map(date => {
      const items = groups.get(date) ?? [];
      return <section key={date} className={`ps-calendar-day${date === today ? " is-today" : ""}`} aria-label={dayName.format(civilInstant(date))}>
      <h2><time dateTime={date}>{dayHeading.format(civilInstant(date))}</time></h2>
      {incompleteFrom && date >= incompleteFrom ? <p className="ps-muted">{t("Load more schedules to see the rest of this day.")}</p> : !items.length && <p className="ps-muted ps-calendar-empty">{t("Nothing scheduled")}</p>}
      {items.length > 0 && <ul className="ps-list">{items.map(item => <li key={calendarKey(item)}>
        <time dateTime={item.due_at}>{zonedTime(item.due_at)}</time>{" · "}
        <button type="button" lang={item.title ? item.locale : locale} className="ps-quiet" onClick={() => onOpen(item.content_id)}>{item.title || t("Untitled article")}</button>
        <span className="ps-muted"> {item.projected ? t("Withdrawal if publication succeeds") : t(actionLabel[item.action])} · {item.locale} · {t("Revision")} {String(item.revision)} · {isScheduleMessage(item.visibility) ? t(item.visibility) : item.visibility}</span>
        {item.action !== "withdraw" && item.end_at && <span className="ps-muted"> · {t("Ends")}{" "}
          <time dateTime={item.end_at}>{zonedDate(item.end_at)} {zonedTime(item.end_at)}</time></span>}
      </li>)}</ul>}
    </section>;
    })}</div>}
    {result.filters === active && result.next && <button type="button" disabled={pending}
      onClick={() => setRequest({filters:active, after:result.next})}>{t("Load more schedules")}</button>}
    <div className="ps-calendar-campaigns"><EditorialCampaigns initial={campaign ?? undefined} onOpen={onOpen} canEdit={canEdit} canPublish={canPublish}
      onAuthorized={() => setRequest({filters:active})}/></div>
  </main>;
}
