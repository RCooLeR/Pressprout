import type {Range} from "./analytics-api";

// The reports' date range lives in the address, so a link opens the same report: ?range=7, 30
// (the default), 90 or 365 for the last days up to today, or ?from=&to= for chosen days. Days are
// whole UTC days, as the server counts them; it keeps 730 of them.

export type Preset = "7" | "30" | "90" | "365";
export const presets: readonly Preset[] = ["7", "30", "90", "365"];
export const retainedDays = 730;
const dayPattern = /^\d{4}-\d{2}-\d{2}$/;
const dayMs = 86_400_000;

export interface ChosenRange extends Range {preset: Preset | "custom"}

export function utcDay(time: number): string {
  return new Date(time).toISOString().slice(0, 10);
}

export function addDays(day: string, count: number): string {
  return utcDay(Date.parse(day + "T00:00:00Z") + count * dayMs);
}

export function dayCount(range: Range): number {
  return Math.round((Date.parse(range.to + "T00:00:00Z") - Date.parse(range.from + "T00:00:00Z")) / dayMs) + 1;
}

function validDay(day: string) {
  return dayPattern.test(day) && utcDay(Date.parse(day + "T00:00:00Z")) === day;
}

/** Chosen days, if they are real days in order within the retained window up to today. */
export function customRange(from: string, to: string, now = Date.now()): Range | undefined {
  const today = utcDay(now);
  if (!validDay(from) || !validDay(to) || from > to || to > today || from < addDays(today, 1 - retainedDays)) return undefined;
  return {from, to};
}

export function presetRange(preset: Preset, now = Date.now()): ChosenRange {
  const to = utcDay(now);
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
