// Times in the desk: the site's time zone from General settings, else the browser's, always under
// the zone's current IANA name, so every screen shows the same clock.

// IANA renamed these zones; browsers may still report or list the old name.
const renamedZones: Readonly<Record<string, string>> = {
  "Europe/Kiev": "Europe/Kyiv",
  "Europe/Uzhgorod": "Europe/Kyiv",
  "Europe/Zaporozhye": "Europe/Kyiv",
  "Asia/Calcutta": "Asia/Kolkata",
  "Asia/Katmandu": "Asia/Kathmandu",
  "Asia/Rangoon": "Asia/Yangon",
  "Asia/Saigon": "Asia/Ho_Chi_Minh",
  "Atlantic/Faeroe": "Atlantic/Faroe",
  "America/Buenos_Aires": "America/Argentina/Buenos_Aires",
  "Pacific/Ponape": "Pacific/Pohnpei",
  "Pacific/Truk": "Pacific/Chuuk",
};

/** The zone's current IANA name, when this browser can format it: "Europe/Kiev" becomes "Europe/Kyiv". */
export function canonicalZone(zone: string): string {
  const renamed = renamedZones[zone];
  return renamed && usableZone(renamed) ? renamed : zone;
}

function usableZone(zone: string | undefined): string | undefined {
  if (!zone) return undefined;
  try {
    new Intl.DateTimeFormat("en", {timeZone: zone});
    return zone;
  } catch {
    return undefined;
  }
}

/** The browser's own zone, under its current name. */
export const browserTimeZone = canonicalZone(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");

/** Every zone this browser knows, current names only, sorted. */
export function timeZoneNames(): string[] {
  const known = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  return [...new Set(["UTC", ...known].map(canonicalZone))].sort((a, b) => a === "UTC" ? -1 : b === "UTC" ? 1 : a.localeCompare(b));
}

let siteZone: string | undefined;

/** Remembers the site time zone the desk session reports. The app shell calls it with every session. */
export function setDeskTimeZone(zone: string | undefined) {
  siteZone = usableZone(zone ? canonicalZone(zone) : undefined);
}

/** The zone desk screens show times in: the site's, else the browser's. */
export function deskTimeZone(): string {
  return siteZone ?? browserTimeZone;
}

/** A date and time in the desk language and the desk time zone: "12 груд. 2026 р., 14:37". */
export function formatDeskDateTime(value: string | number | Date | undefined, locale: string, options: {seconds?: boolean} = {}): string {
  if (value === undefined || value === "") return "—";
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: options.seconds ? "medium" : "short", timeZone: deskTimeZone()}).format(date);
}
