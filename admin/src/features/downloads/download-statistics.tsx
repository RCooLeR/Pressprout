import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {dayWindow, formatBytes, formatCount, formatUTC, lastDays, utcDay, windowDays} from "./download-format";
import type {DayWindow} from "./download-format";
import {readDaily, readStatistics} from "./downloads-api";
import type {DownloadDaily, DownloadStatistics} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {DayBars} from "./ui/day-bars";

// Statistics for one download over whole UTC days: completed downloads per day and the report's
// counters (grants, GET, HEAD, range, full, partial, not modified, failed, unfinished, bytes).
// Both come from the audit, which stores no reader data. Windows are at most 31 days.

const counters = [
  ["grants_issued", "Grants issued"],
  ["get_requests", "GET requests"],
  ["head_requests", "HEAD requests"],
  ["range_requests", "Range requests"],
  ["full_responses", "Full responses"],
  ["partial_responses", "Partial responses"],
  ["not_modified", "Not modified"],
  ["failed_responses", "Failed responses"],
  ["unfinished_requests", "Unfinished requests"],
] as const;

type Range = "7" | "30" | "custom";
interface Report {period: DayWindow; daily?: DownloadDaily; totals?: DownloadStatistics; error?: string}

export function DownloadStatisticsBox({id, deny}: {id: string; deny: (error: unknown) => boolean}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const [range, setRange] = useState<Range>("7");
  const [period, setPeriod] = useState<DayWindow>(() => lastDays(7));
  const [from, setFrom] = useState(period.fromDay);
  const [through, setThrough] = useState(period.throughDay);
  const [invalid, setInvalid] = useState(false);
  const [revision, setRevision] = useState(0);
  const [report, setReport] = useState<Report>();
  const current = report?.period === period ? report : undefined;

  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(15_000)]);
    const bounds = {from: period.from, until: period.until};
    Promise.all([readDaily(id, bounds, signal), readStatistics(id, bounds, signal)]).then(([daily, totals]) => {
      if (!request.signal.aborted) setReport({period, daily, totals});
    }, error => {
      if (!request.signal.aborted && !deny(error)) setReport({period, error: errorText(error)});
    });
    return () => request.abort();
  }, [id, period, revision, deny]);

  const choose = (next: Range) => {
    if (next === "custom") return;
    const chosen = lastDays(next === "7" ? 7 : 30);
    setRange(next);
    setInvalid(false);
    setFrom(chosen.fromDay);
    setThrough(chosen.throughDay);
    setPeriod(chosen);
  };
  const showDates = (event: FormEvent) => {
    event.preventDefault();
    const chosen = dayWindow(from, through);
    if (!chosen) { setInvalid(true); return; }
    setInvalid(false);
    setRange("custom");
    setPeriod(chosen);
  };

  const daily = current?.daily;
  const byDay = new Map(daily?.days.map(day => [day.day, day]) ?? []);
  const short = new Intl.DateTimeFormat(locale, {timeZone: "UTC", day: "numeric", month: "short"});
  const bars = windowDays(period).map(day => {
    const found = byDay.get(day);
    const transfers = found ? Number(found.transfers) : 0;
    return {key: day, label: short.format(new Date(utcDay(day))), value: transfers, text: formatCount(found?.transfers ?? 0, locale),
      detail: formatBytes(found?.bytes ?? 0, locale)};
  });
  const totals = current?.totals;
  const completed = totals ? BigInt(String(totals.full_responses)) + BigInt(String(totals.partial_responses)) : 0n;

  return <div className="ps-dl-box ps-dl-statistics">
    <div className="ps-dl-ranges" role="group" aria-label={t("Statistics period")}>
      <button type="button" className={range === "7" ? "rc-button rc-button-primary" : "rc-button"} aria-pressed={range === "7"} onClick={() => choose("7")}>{t("Last 7 days")}</button>
      <button type="button" className={range === "30" ? "rc-button rc-button-primary" : "rc-button"} aria-pressed={range === "30"} onClick={() => choose("30")}>{t("Last 30 days")}</button>
    </div>
    <form className="ps-dl-dates" onSubmit={showDates}>
      <label>{t("From (UTC)")}<input type="date" value={from} max="9999-12-30" onChange={event => { setFrom(event.target.value); setInvalid(false); }}/></label>
      <label>{t("Through (UTC)")}<input type="date" value={through} min={from} max="9999-12-30" onChange={event => { setThrough(event.target.value); setInvalid(false); }}/></label>
      <button type="submit" className="rc-button">{t("Show date range")}</button>
      <button type="button" className="rc-button" disabled={!current} onClick={() => setRevision(previous => previous + 1)}>{t("Refresh statistics")}</button>
    </form>
    {invalid && <p className="ps-dl-error" role="alert">{t("Choose both dates in order, covering at most 31 days.")}</p>}
    {!current && <p role="status">{t("Loading statistics…")}</p>}
    {current?.error && <Notice tone="error" inline><p>{t("Could not load the statistics.")} <span lang="en">{current.error}</span></p></Notice>}
    {daily && totals && <>
      <p className="ps-dl-help">{t("{from} to {through}, whole UTC days.", {from: formatUTC(period.from, locale, false),
        through: formatUTC(new Date(utcDay(period.throughDay)).toISOString(), locale, false)})}</p>
      <DayBars bars={bars} caption={t("Downloads per day")} dayHeader={t("Day (UTC)")} valueHeader={t("Downloads")} detailHeader={t("Bytes sent")}/>
      <div className="ps-dl-tiles">
        <div className="ps-dl-tile"><strong>{completed.toLocaleString(locale)}</strong><span>{t("Downloads")}</span></div>
        <div className="ps-dl-tile"><strong>{formatBytes(totals.bytes_written, locale)}</strong><span>{t("Bytes written")}</span></div>
      </div>
      <dl className="ps-dl-counters">{counters.map(([key, label]) => <div key={key}>
        <dt>{t(label)}</dt><dd>{formatCount(totals[key], locale)}</dd>
      </div>)}
        <div><dt>{t("Exact bytes written")}</dt><dd>{formatCount(totals.bytes_written, locale)}</dd></div>
      </dl>
      <p className="ps-dl-help">{t("Downloads are GET responses with the whole file or a part of it. GET, HEAD and range counts overlap; a resumed download counts once per request.")}</p>
    </>}
  </div>;
}
