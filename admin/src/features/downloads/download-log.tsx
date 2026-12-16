import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {ListTable, Notice, ScreenHeader} from "@rcooler/react-admin";
import type {ListColumn} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {dayWindow, formatCount, lastDays, logResult, shortID} from "./download-format";
import type {DayWindow, LogResult} from "./download-format";
import {accessLost, downloadEvents, listDownloads, logExportHref, readLog} from "./downloads-api";
import type {DownloadEvent, DownloadLogEntry, DownloadSummary, LogFilter} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";
import type {BadgeTone} from "./ui/badge";

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const pageSize = 50;

/** The log's filters from the address; days default to the last seven, today included. */
export function parseLogQuery(params: URLSearchParams, now = Date.now()): {pack: string; event: DownloadEvent | ""; window: DayWindow} {
  const pack = (params.get("package") ?? "").toLowerCase();
  const event = params.get("event") ?? "";
  return {
    pack: uuid.test(pack) ? pack : "",
    event: (downloadEvents as readonly string[]).includes(event) ? event as DownloadEvent : "",
    window: dayWindow(params.get("from") ?? "", params.get("through") ?? "") ?? lastDays(7, now),
  };
}

const utcTime = new Map<string, Intl.DateTimeFormat>();
function formatTime(value: string, locale: string) {
  let format = utcTime.get(locale);
  if (!format) {
    format = new Intl.DateTimeFormat(locale, {timeZone: "UTC", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23"});
    utcTime.set(locale, format);
  }
  return format.format(new Date(value));
}

// The download log: grant issuance and revocation, download revocation and every authorized GET
// and HEAD, newest first, filtered by download, event and UTC days (at most 31), with a CSV
// export of the same filters. The audit holds no address, browser or account, so neither does this.
export function DownloadLog({location, close}: {location: DeskLocation; close: (message?: string) => void}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const {pack, event, window: period} = parseLogQuery(location.query);
  const [draft, setDraft] = useState({pack, event, from: period.fromDay, through: period.throughDay});
  const [invalid, setInvalid] = useState(false);
  const [choices, setChoices] = useState<DownloadSummary[]>([]);
  const [moreChoices, setMoreChoices] = useState("");
  const [choicesBusy, setChoicesBusy] = useState(false);
  const [choicesFailed, setChoicesFailed] = useState(false);
  const choiceRead = useRef<AbortController | null>(null);
  const [items, setItems] = useState<DownloadLogEntry[]>([]);
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(1);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [revision, setRevision] = useState(0);
  const read = useRef<AbortController | null>(null);
  const filter: LogFilter = {package: pack, event, from: period.from, until: period.until};
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to downloads changed. Sign in again."));
    return true;
  };

  const load = async (target: number, known: string[]) => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true);
    setProblem("");
    try {
      const found = await readLog({...filter, before: known[target - 1] ?? "", limit: pageSize}, request.signal);
      if (request.signal.aborted) return;
      setItems(found.items);
      setNext(found.next ?? "");
      setPage(target);
      if (found.next) setCursors(previous => [...previous.slice(0, target), found.next as string]);
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    setDraft({pack, event, from: period.fromDay, through: period.throughDay});
    setCursors([""]);
    void load(1, [""]);
    return () => read.current?.abort();
  }, [pack, event, period.from, period.until, revision]);
  const loadChoices = async (after = "") => {
    const request = new AbortController();
    choiceRead.current = request;
    setChoicesBusy(true);
    setChoicesFailed(false);
    try {
      const found = await listDownloads({limit: 100, after}, request.signal);
      if (request.signal.aborted) return;
      setChoices(previous => after ? [...previous, ...found.items] : found.items);
      setMoreChoices(found.next ?? "");
    } catch (error) {
      if (!request.signal.aborted && !deny(error)) setChoicesFailed(true);
    } finally {
      if (!request.signal.aborted) setChoicesBusy(false);
    }
  };
  useEffect(() => {
    void loadChoices();
    return () => choiceRead.current?.abort();
  }, []);

  const apply = (submitted: FormEvent) => {
    submitted.preventDefault();
    if (!dayWindow(draft.from, draft.through)) { setInvalid(true); return; }
    setInvalid(false);
    navigate(deskHref("downloads/logs", {package: draft.pack, event: draft.event, from: draft.from, through: draft.through}));
  };
  const eventLabel: Record<DownloadEvent, string> = {
    get: t("Download"), head: t("HEAD request"), grant_issued: t("Grant issued"), grant_revoked: t("Grant revoked"), package_revoked: t("Download revoked"),
    package_changed: t("Download changed"), version_removed: t("Version removed"),
  };
  const filterEventLabel: Record<DownloadEvent, string> = {...eventLabel, get: t("Downloads (GET)"), head: t("HEAD requests")};
  const result = (entry: DownloadLogEntry) => {
    const kind = logResult(entry);
    const shown: Record<LogResult, [string, BadgeTone] | undefined> = {
      full: [t("{code} Full", {code: entry.status_code ?? 200}), "ok"],
      partial: [t("{code} Partial", {code: entry.status_code ?? 206}), "info"],
      "not-modified": [t("304 Not modified"), "off"],
      failed: [t("{code} Failed", {code: entry.status_code ?? 0}), "warn"],
      unfinished: [t("Unfinished"), "off"],
      none: undefined,
    };
    const badge = shown[kind];
    return badge ? <Badge tone={badge[1]}>{badge[0]}</Badge> : <span className="ps-muted">—</span>;
  };
  // The entries carry no ID of their own; their place on the page keys them.
  const rows = items.map((entry, index) => ({...entry, row: `${page}-${index}`}));
  const columns: ListColumn<DownloadLogEntry & {row: string}>[] = [
    {key: "time", header: t("Time (UTC)"), primary: true, render: entry => <time dateTime={entry.occurred_at}>{formatTime(entry.occurred_at, locale)}</time>},
    {key: "download", header: t("Download"), render: entry => <a href={deskHref("downloads/" + entry.package_id)}><bdi>{entry.label}</bdi></a>},
    {key: "file", header: t("File"), render: entry => entry.file_name ? <bdi>{entry.file_name}</bdi> : <span className="ps-muted">—</span>},
    {key: "event", header: t("Event"), render: entry => <>{eventLabel[entry.event]}{entry.range_requested && <span className="ps-dl-meta"> · {t("range")}</span>}</>},
    {key: "result", header: t("Result"), render: result},
    {key: "bytes", header: t("Bytes"), className: "ps-dl-number", render: entry => entry.bytes_written === undefined ? <span className="ps-muted">—</span> : formatCount(entry.bytes_written, locale)},
    {key: "grant", header: t("Grant"), render: entry => entry.grant_id ? <code title={entry.grant_id}>{shortID(entry.grant_id)}…</code> : entry.event === "get" || entry.event === "head" ? t("Public") : <span className="ps-muted">—</span>},
  ];
  const known = choices.some(choice => choice.package_id === draft.pack);

  return <main className="ps-main ps-download-log" id="main">
    <ScreenHeader title={t("Download log")} actions={<a className="rc-button" href={logExportHref(filter)} download>{t("Export CSV")}</a>}>
      <p className="ps-dl-lead">{t("The log contains no IP addresses, browsers or reader names.")}</p>
    </ScreenHeader>
    <ListTable label={t("Download log")} rows={rows} rowKey={entry => entry.row}
      columns={columns} className="ps-dl-table ps-dl-log-table"
      filters={<form className="ps-dl-filters" onSubmit={apply} aria-label={t("Filter the log")}>
        <label>{t("Download")}<select value={draft.pack} onChange={change => setDraft(previous => ({...previous, pack: change.target.value}))}>
          <option value="">{t("All downloads")}</option>
          {draft.pack && !known && <option value={draft.pack}>{shortID(draft.pack)}…</option>}
          {choices.map(choice => <option key={choice.package_id} value={choice.package_id}>{choice.label}</option>)}
        </select></label>
        {(moreChoices || choicesFailed) && <button type="button" className="rc-button" disabled={choicesBusy}
          onClick={() => void loadChoices(moreChoices)}>{choicesFailed ? t("Retry") : t("Load more")}</button>}
        {choicesFailed && <span role="alert">{t("Could not load downloads.")}</span>}
        <label>{t("Event")}<select value={draft.event} onChange={change => setDraft(previous => ({...previous, event: change.target.value as DownloadEvent | ""}))}>
          <option value="">{t("All events")}</option>
          {downloadEvents.map(name => <option key={name} value={name}>{filterEventLabel[name]}</option>)}
        </select></label>
        <label>{t("From (UTC)")}<input type="date" value={draft.from} max="9999-12-30" onChange={change => { const from = change.target.value; setDraft(previous => ({...previous, from})); setInvalid(false); }}/></label>
        <label>{t("Through (UTC)")}<input type="date" value={draft.through} min={draft.from} max="9999-12-30" onChange={change => { const through = change.target.value; setDraft(previous => ({...previous, through})); setInvalid(false); }}/></label>
        <button type="submit" className="rc-button">{t("Filter")}</button>
        {invalid && <p className="ps-dl-error" role="alert">{t("Choose both dates in order, covering at most 31 days.")}</p>}
      </form>}
      pagination={{page, hasNext: !!next, disabled: pending, labels: labels.paginationLabels, onPage: target => void load(target, cursors)}}
      loading={pending} labels={{...labels.listTable, loading: t("Loading the log…")}}
      empty={t("No log entries for these filters.")}
      problem={problem ? <Notice tone="error" inline>
        <p>{t("Could not load the log.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button>
      </Notice> : undefined}/>
    <p className="ps-dl-note">{t("Times are UTC. The export holds every entry of these filters with the same columns, plus the version ID.")}</p>
  </main>;
}
