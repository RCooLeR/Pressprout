import type {SiteLanguages} from "../../api";
import {publicURLDisplay} from "../settings/permalinks";

// Number and day formats for the reports, in the desk language. Days are calendar days in the site time zone.

const numbers = new Map<string, Intl.NumberFormat>();
const shortDays = new Map<string, Intl.DateTimeFormat>();
const longDays = new Map<string, Intl.DateTimeFormat>();

function cached<T>(map: Map<string, T>, locale: string, make: () => T): T {
  let value = map.get(locale);
  if (!value) {
    value = make();
    map.set(locale, value);
  }
  return value;
}

export function formatCount(value: number, locale: string): string {
  return cached(numbers, locale, () => new Intl.NumberFormat(locale)).format(value);
}

/** "28 Nov" for a YYYY-MM-DD day. */
export function formatShortDay(day: string, locale: string): string {
  return cached(shortDays, locale, () => new Intl.DateTimeFormat(locale, {timeZone: "UTC", day: "numeric", month: "short"}))
    .format(new Date(day + "T00:00:00Z"));
}

/** "28 November 2026" for a YYYY-MM-DD day. */
export function formatLongDay(day: string, locale: string): string {
  return cached(longDays, locale, () => new Intl.DateTimeFormat(locale, {timeZone: "UTC", day: "numeric", month: "long", year: "numeric"}))
    .format(new Date(day + "T00:00:00Z"));
}

/** A share of a total as a whole percentage, "0" for an empty total. */
export function share(part: number, total: number): number {
  return total > 0 ? Math.round(part / total * 100) : 0;
}

/** The site's own address for a public path. */
export function publicURL(origin: string, path?: string, languages?: SiteLanguages): string | undefined {
  if (!path || !origin) return undefined;
  if (languages) return publicURLDisplay(origin, path, languages);
  try {
    return new URL(path, origin).toString();
  } catch {
    return undefined;
  }
}
