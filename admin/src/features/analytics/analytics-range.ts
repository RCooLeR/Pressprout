import type {Range} from "./analytics-api";

// The reports' date range lives in the address, so a link opens the same report: ?range=7, 30
// (the default), 90 or 365 for the last days up to today, or ?from=&to= for chosen days. Days are
// whole days in the site time zone, as the server counts them; it keeps 730 of them.

export type Preset = "7" | "30" | "90" | "365";
export const presets: readonly Preset[] = ["7", "30", "90", "365"];
export const retainedDays = 730;
const dayPattern = /^\d{4}-\d{2}-\d{2}$/;
const dayMs = 86_400_000;

export interface ChosenRange extends Range {preset: Preset | "custom"}

export function utcDay(time: number): string {
  return new Date(time).toISOString().slice(0, 10);
}

// The site time zone (General settings) from the session: the server counts days in it, so the
// reports' "today" ends at the site's midnight, not the reader's or UTC's.
let siteTimeZone: string | undefined;

/** Remembers the site time zone the desk session reports; screens call it as they render. */
export function setSiteTimeZone(zone: string | undefined) {
  siteTimeZone = zone || undefined;
}

/** Today's date (YYYY-MM-DD) in the site time zone, or in UTC when the session names none. */
export function siteToday(now = Date.now()): string {
  if (!siteTimeZone) return utcDay(now);
  try {
    const parts = new Intl.DateTimeFormat("en-US", {timeZone: siteTimeZone, year: "numeric", month: "2-digit", day: "2-digit"}).formatToParts(now);
    const part = (type: string) => parts.find(item => item.type === type)?.value ?? "";
    const day = `${part("year")}-${part("month")}-${part("day")}`;
    return dayPattern.test(day) ? day : utcDay(now);
  } catch {
    return utcDay(now);
  }
}

export function addDays(day: string, count: number): string {
  return utcDay(Date.parse(day + "T00:00:00Z") + count * dayMs);
}

export function dayCount(range: Range): number {
  return Math.round((Date.parse(range.to + "T00:00:00Z") - Date.parse(range.from + "T00:00:00Z")) / dayMs) + 1;
}

function validDay(day: string) {
  if (!dayPattern.test(day)) return false;
  const time = Date.parse(day + "T00:00:00Z");
  return Number.isFinite(time) && utcDay(time) === day;
}

/** Chosen days, if they are real days in order within the retained window up to today. */
export function customRange(from: string, to: string, now = Date.now()): Range | undefined {
  const today = siteToday(now);
  if (!validDay(from) || !validDay(to) || from > to || to > today || from < addDays(today, 1 - retainedDays)) return undefined;
  return {from, to};
}

export function presetRange(preset: Preset, now = Date.now()): ChosenRange {
  const to = siteToday(now);
  return {preset, from: addDays(to, 1 - Number(preset)), to};
}

export function readRange(query: URLSearchParams, now = Date.now()): ChosenRange {
  const chosen = customRange(query.get("from") ?? "", query.get("to") ?? "", now);
  if (chosen) return {...chosen, preset: "custom"};
  const preset = query.get("range") ?? "";
  return presetRange((presets as readonly string[]).includes(preset) ? preset as Preset : "30", now);
}

/** The address query for a range; the default (last 30 days) adds nothing. */
export function rangeQuery(range: ChosenRange): Record<string, string> {
  if (range.preset === "custom") return {from: range.from, to: range.to};
  return range.preset === "30" ? {} : {range: range.preset};
}
