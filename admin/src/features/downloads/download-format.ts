import type {Count, DownloadGrant, DownloadLogEntry, DownloadState, DownloadSummary, LimitsImpact} from "./downloads-api";
import {deskTimeZone} from "../../desk-time";
import {formatDateTimeInput, zonedScheduleInstants} from "../../scheduling-time";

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

const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;
/** Decimal units in the desk language: 4,402,118 bytes is 4.4 MB (4,4 МБ). */
export function formatBytes(value: Count, locale: string) {
  let size = Number(exact(value));
  let unit = 0;
  while (size >= 1000 && unit < units.length - 1) { size /= 1000; unit++; }
  const digits = unit === 0 || size >= 100 ? 0 : 1;
  return new Intl.NumberFormat(locale, {style: "unit", unit: units[unit], unitDisplay: "short", maximumFractionDigits: digits}).format(size);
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

const isoDay = /^[1-9]\d{3}-\d{2}-\d{2}$/;
/** Midnight UTC of a YYYY-MM-DD day, or NaN. */
export function utcDay(value: string) {
  if (!isoDay.test(value)) return NaN;
  const time = Date.parse(value + "T00:00:00Z");
  return Number.isFinite(time) && new Date(time).toISOString().slice(0, 10) === value ? time : NaN;
}
export function dayOf(time: number, timeZone = "UTC") {
  if (timeZone === "UTC") return new Date(time).toISOString().slice(0, 10);
  try {
    const parts = new Intl.DateTimeFormat("en-CA", {timeZone, year: "numeric", month: "2-digit", day: "2-digit"}).formatToParts(new Date(time));
    const get = (type: string) => parts.find(part => part.type === type)?.value ?? "";
    return `${get("year")}-${get("month")}-${get("day")}`;
  } catch {
    return new Date(time).toISOString().slice(0, 10);
  }
}

export interface DayWindow {fromDay: string; throughDay: string; from: string; until: string}

/** Whole UTC days from fromDay through throughDay; undefined when out of order or longer than 31 days. */
export function dayWindow(fromDay: string, throughDay: string): DayWindow | undefined {
  const start = utcDay(fromDay);
  const end = utcDay(throughDay);
  if (!Number.isFinite(start) || !Number.isFinite(end) || throughDay === "9999-12-31" || end < start || end - start >= maxWindowDays * dayMs) return undefined;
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

const zoneFormats = new Map<string, Intl.DateTimeFormat>();
/** A date and time in a given IANA time zone (default: site time zone), in the reader's language. */
export function formatDownloadDate(value: string, locale: string, withTime = true, timeZone = deskTimeZone()) {
  const key = `${timeZone}|${locale}|${withTime}`;
  let format = zoneFormats.get(key);
  if (!format) {
    format = new Intl.DateTimeFormat(locale, withTime ? {timeZone, dateStyle: "medium", timeStyle: "short"} : {timeZone, dateStyle: "medium"});
    zoneFormats.set(key, format);
  }
  const instant = Date.parse(value);
  return Number.isFinite(instant) ? format.format(instant) : "—";
}

/** A date and time in UTC, in the reader's language. */
export function formatUTC(value: string, locale: string, withTime = true) {
  return formatDownloadDate(value, locale, withTime, "UTC");
}

/** The expiry an "Available through" day means: the next midnight in timeZone (default UTC). */
export function expiryAfterDay(day: string, timeZone = "UTC") {
  const time = utcDay(day);
  if (!Number.isFinite(time) || day === "9999-12-31") return undefined;
  if (timeZone === "UTC") return new Date(time + dayMs).toISOString();
  const nextDay = new Date(time + dayMs).toISOString().slice(0, 10);
  const midnight = zonedScheduleInstants(`${nextDay}T00:00:00`, timeZone)[0]
    ?? zonedScheduleInstants(`${nextDay}T01:00:00`, timeZone)[0];
  return midnight?.toISOString();
}

/** The most UTF-8 bytes a version's notes and a title may hold, as the server enforces. */
export const maxNotesBytes = 4096;
export const maxLabelBytes = 255;
const encoder = new TextEncoder();
export const utf8Bytes = (text: string) => encoder.encode(text).length;

const inputTime = /^[1-9]\d{3}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?$/;
/** The value a datetime-local input shows for an RFC 3339 instant in timeZone (default UTC); empty for none. */
export function expiryInputValue(value?: string, timeZone = "UTC") {
  const time = value ? Date.parse(value) : NaN;
  if (!Number.isFinite(time)) return "";
  if (timeZone === "UTC") {
    const seconds = new Date(time).toISOString().slice(0, 19);
    return inputTime.test(seconds) ? seconds.replace(/:00$/, "") : "";
  }
  const formatted = formatDateTimeInput(value, timeZone, true);
  return inputTime.test(formatted) ? formatted : "";
}
/** Keep the server's exact instant, including microseconds, for quota-only edits. */
export function expiryFromInput(value: string, original?: string, timeZone = "UTC") {
  if (!inputTime.test(value)) return undefined;
  const seconds = value.length === 16 ? value + ":00" : value;
  if (timeZone === "UTC") {
    const time = Date.parse(seconds + "Z");
    if (!Number.isFinite(time) || new Date(time).toISOString().slice(0, 19) !== seconds) return undefined;
    return original && expiryInputValue(original) === seconds.replace(/:00$/, "") ? original : seconds + "Z";
  }
  const resolved = zonedScheduleInstants(seconds, timeZone)[0];
  if (!resolved) return undefined;
  return original && expiryInputValue(original, timeZone) === seconds.replace(/:00$/, "")
    ? original
    : resolved.toISOString().replace(/\.000Z$/, "Z");
}

/** One line of what a limits change does to grants already issued. */
export type ImpactLine = {kind: "stopped" | "shortened" | "accounts"; count: Count} | {kind: "quota"};
const reached = (value: boolean | Count) => value === true || (typeof value !== "boolean" && !isZero(value));

/** The consequences to confirm, in order; empty when the change affects no issued grant, account or quota. */
export function impactLines(impact: LimitsImpact): ImpactLine[] {
  const lines: ImpactLine[] = [];
  if (!isZero(impact.exhausted_grants)) lines.push({kind: "stopped", count: impact.exhausted_grants});
  if (!isZero(impact.shortened_grants)) lines.push({kind: "shortened", count: impact.shortened_grants});
  if (!isZero(impact.exhausted_accounts)) lines.push({kind: "accounts", count: impact.exhausted_accounts});
  if (reached(impact.quota_reached)) lines.push({kind: "quota"});
  return lines;
}
/** Whether saving needs a confirmation: any affected grant, any account at its limit, or a reached quota. */
export const impactNeedsConfirmation = (impact: LimitsImpact) =>
  !isZero(impact.affected_grants) || !isZero(impact.exhausted_accounts) || reached(impact.quota_reached);
