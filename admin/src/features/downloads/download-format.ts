import type {Count, DownloadGrant, DownloadLogEntry, DownloadState, DownloadSummary} from "./downloads-api";

// Pure helpers shared by the Downloads screens: exact counts, sizes, UTC dates and windows,
// and the states the lists show. No React, so the unit tests load them directly.

export const dayMs = 86_400_000;
/** The statistics and log windows: at most 31 days, as the server enforces. */
export const maxWindowDays = 31;

export const exact = (value: Count) => BigInt(String(value));
export const isZero = (value?: Count) => value === undefined || String(value) === "0";

export function formatCount(value: Count, locale: string) {
  return exact(value).toLocaleString(locale);
}

const units = ["B", "KB", "MB", "GB", "TB"] as const;
/** Decimal units, like the media library: 4,402,118 bytes is 4.4 MB. */
export function formatBytes(value: Count, locale: string) {
  let size = Number(exact(value));
  let unit = 0;
  while (size >= 1000 && unit < units.length - 1) { size /= 1000; unit++; }
  const digits = unit === 0 || size >= 100 ? 0 : 1;
  return `${size.toLocaleString(locale, {maximumFractionDigits: digits})} ${units[unit]}`;
}

export function downloadState(item: Pick<DownloadSummary, "revoked" | "expires_at">, now = Date.now()): DownloadState {
  if (item.revoked) return "revoked";
  return item.expires_at && Date.parse(item.expires_at) <= now ? "expired" : "active";
}

export type GrantState = "active" | "used" | "expired" | "revoked";
/** A grant is revoked by itself or with its package; used up once a limited grant spent every transfer. */
export function grantState(grant: DownloadGrant, now = Date.now()): GrantState {
  if (grant.revoked || !grant.current) return "revoked";
  if (Date.parse(grant.expires_at) <= now) return "expired";
  return !isZero(grant.download_limit) && exact(grant.downloads_used) >= exact(grant.download_limit) ? "used" : "active";
}

export type LogResult = "full" | "partial" | "not-modified" | "failed" | "unfinished" | "none";
export function logResult(entry: DownloadLogEntry): LogResult {
  if (entry.event !== "get" && entry.event !== "head") return "none";
  const status = entry.status_code;
  if (status === undefined) return "unfinished";
  if (status >= 400) return "failed";
  if (status === 304) return "not-modified";
  return status === 206 ? "partial" : "full";
}

export const shortID = (id: string) => id.slice(0, 8);

const isoDay = /^\d{4}-\d{2}-\d{2}$/;
/** Midnight UTC of a YYYY-MM-DD day, or NaN. */
export function utcDay(value: string) {
  if (!isoDay.test(value)) return NaN;
  const time = Date.parse(value + "T00:00:00Z");
  return Number.isFinite(time) && new Date(time).toISOString().slice(0, 10) === value ? time : NaN;
}
export const dayOf = (time: number) => new Date(time).toISOString().slice(0, 10);

export interface DayWindow {fromDay: string; throughDay: string; from: string; until: string}

/** Whole UTC days from fromDay through throughDay; undefined when out of order or longer than 31 days. */
export function dayWindow(fromDay: string, throughDay: string): DayWindow | undefined {
  const start = utcDay(fromDay);
  const end = utcDay(throughDay);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start || end - start >= maxWindowDays * dayMs) return undefined;
  return {fromDay, throughDay, from: new Date(start).toISOString(), until: new Date(end + dayMs).toISOString()};
}

/** The last count whole UTC days, today included. */
export function lastDays(count: number, now = Date.now()): DayWindow {
  const today = Math.floor(now / dayMs) * dayMs;
  return dayWindow(dayOf(today - (count - 1) * dayMs), dayOf(today)) as DayWindow;
}

/** Days the server reports for a window, oldest first; days it left out count zero. */
export function windowDays(window: DayWindow) {
  const days: string[] = [];
  for (let time = utcDay(window.fromDay); time <= utcDay(window.throughDay); time += dayMs) days.push(dayOf(time));
  return days;
}

const utcFormats = new Map<string, Intl.DateTimeFormat>();
/** A date and time in UTC, in the reader's language. */
export function formatUTC(value: string, locale: string, withTime = true) {
  const key = `${locale}|${withTime}`;
  let format = utcFormats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat(locale, withTime ? {timeZone: "UTC", dateStyle: "medium", timeStyle: "short"} : {timeZone: "UTC", dateStyle: "medium"});
    utcFormats.set(key, format);
  }
  return format.format(new Date(value));
}

/** The expiry a "Available through" day means: the next midnight UTC. */
export function expiryAfterDay(day: string) {
  const time = utcDay(day);
  return Number.isFinite(time) ? new Date(time + dayMs).toISOString() : undefined;
}
