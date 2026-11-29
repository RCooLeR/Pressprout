// The WordPress date and time format letters the server's General settings accept
// (internal/content/dates.go). The desk uses this copy for previews; the tables and rules match.

export const dateFormatPresets = ["F j, Y", "j F Y", "Y-m-d", "d.m.Y", "m/d/Y", "d/m/Y"] as const;
export const timeFormatPresets = ["g:i a", "g:i A", "H:i"] as const;
export const defaultGeneral = {time_zone: "UTC", date_format: "Y-m-d", time_format: "H:i", week_start: 1} as const;
export const maxFormatLength = 64;

const letters = "djmnYyFMDlSNHGhgisaATPO";

/** One line of at most 64 characters with at least one format letter; a backslash escapes the next character. */
export function validDateFormat(format: string) {
  const characters = Array.from(format);
  if (!characters.length || characters.length > maxFormatLength || /[\p{Cc}\u2028\u2029]/u.test(format)) return false;
  let escaped = false, count = 0;
  for (const character of characters) {
    if (escaped) escaped = false;
    else if (character === "\\") escaped = true;
    else if (letters.includes(character)) count++;
  }
  return !escaped && count > 0;
}

interface Names {months: string[]; genitive?: string[]; shortMonths: string[]; days: string[]; shortDays: string[]; english?: boolean}

const english: Names = {
  months: ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"],
  shortMonths: ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"],
  days: ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"],
  shortDays: ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"], english: true,
};
const ukrainian: Names = {
  months: ["січень", "лютий", "березень", "квітень", "травень", "червень", "липень", "серпень", "вересень", "жовтень", "листопад", "грудень"],
  genitive: ["січня", "лютого", "березня", "квітня", "травня", "червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"],
  shortMonths: ["січ.", "лют.", "бер.", "квіт.", "трав.", "черв.", "лип.", "серп.", "вер.", "жовт.", "лист.", "груд."],
  days: ["неділя", "понеділок", "вівторок", "середа", "четвер", "пʼятниця", "субота"],
  shortDays: ["нд", "пн", "вт", "ср", "чт", "пт", "сб"],
};
const polish: Names = {
  months: ["styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"],
  genitive: ["stycznia", "lutego", "marca", "kwietnia", "maja", "czerwca", "lipca", "sierpnia", "września", "października", "listopada", "grudnia"],
  shortMonths: ["sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"],
  days: ["niedziela", "poniedziałek", "wtorek", "środa", "czwartek", "piątek", "sobota"],
  shortDays: ["niedz.", "pon.", "wt.", "śr.", "czw.", "pt.", "sob."],
};

function namesFor(locale: string): Names {
  const language = locale.toLowerCase().split("-")[0];
  return language === "uk" ? ukrainian : language === "pl" ? polish : english;
}

/** The wall-clock fields of an instant in an IANA time zone. */
export interface ZonedParts {year: number; month: number; day: number; weekday: number; hour: number; minute: number; second: number; zone: string; offset: string}

export function zonedParts(instant: Date, timeZone: string): ZonedParts {
  const format = new Intl.DateTimeFormat("en-US", {timeZone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric",
    weekday: "short", hour: "numeric", minute: "numeric", second: "numeric", timeZoneName: "short"});
  const parts = Object.fromEntries(format.formatToParts(instant).map(part => [part.type, part.value]));
  const offsetName = new Intl.DateTimeFormat("en-US", {timeZone, timeZoneName: "longOffset"}).formatToParts(instant)
    .find(part => part.type === "timeZoneName")?.value ?? "GMT";
  const offset = offsetName === "GMT" ? "+00:00" : offsetName.replace("GMT", "");
  return {year: Number(parts.year), month: Number(parts.month), day: Number(parts.day),
    weekday: ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"].indexOf(parts.weekday), hour: Number(parts.hour) % 24,
    minute: Number(parts.minute), second: Number(parts.second), zone: parts.timeZoneName ?? "UTC", offset};
}

const two = (value: number) => String(value).padStart(2, "0");
const twelve = (hour: number) => hour % 12 === 0 ? 12 : hour % 12;
function ordinal(day: number) {
  if (day % 100 >= 11 && day % 100 <= 13) return "th";
  return ["th", "st", "nd", "rd"][day % 10] ?? "th";
}

/** Formats wall-clock parts like the server's FormatDate. */
export function formatDate(parts: ZonedParts, format: string, locale: string) {
  const names = namesFor(locale);
  let out = "", escaped = false, afterDay = false;
  for (const character of Array.from(format)) {
    if (escaped) { out += character; escaped = false; continue; }
    switch (character) {
      case "\\": escaped = true; break;
      case "d": out += two(parts.day); afterDay = true; break;
      case "j": out += String(parts.day); afterDay = true; break;
      case "m": out += two(parts.month); break;
      case "n": out += String(parts.month); break;
      case "Y": out += String(parts.year); break;
      case "y": out += two(parts.year % 100); break;
      case "F": out += (afterDay && names.genitive ? names.genitive : names.months)[parts.month - 1]; break;
      case "M": out += names.shortMonths[parts.month - 1]; break;
      case "D": out += names.shortDays[parts.weekday]; break;
      case "l": out += names.days[parts.weekday]; break;
      case "S": if (names.english) out += ordinal(parts.day); break;
      case "N": out += String((parts.weekday + 6) % 7 + 1); break;
      case "H": out += two(parts.hour); break;
      case "G": out += String(parts.hour); break;
      case "h": out += two(twelve(parts.hour)); break;
      case "g": out += String(twelve(parts.hour)); break;
      case "i": out += two(parts.minute); break;
      case "s": out += two(parts.second); break;
      case "a": out += parts.hour < 12 ? "am" : "pm"; break;
      case "A": out += parts.hour < 12 ? "AM" : "PM"; break;
      case "T": out += parts.zone; break;
      case "P": out += parts.offset; break;
      case "O": out += parts.offset.replace(":", ""); break;
      default: out += character;
    }
  }
  return out;
}

/** The IANA zones this browser knows, UTC first, then grouped by region in name order. */
export function timeZoneChoices(current: string): string[] {
  const known = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  // Browsers can list a zone under a name the IANA database later replaced; offer the current one too.
  const renamed = known.flatMap(zone => currentZoneNames[zone] ? [currentZoneNames[zone]] : []);
  return [...new Set(["UTC", ...[...known, ...renamed].filter(zone => zone !== "UTC").sort(), ...(current ? [current] : [])])];
}

const currentZoneNames: Record<string, string> = {"Europe/Kiev": "Europe/Kyiv", "Asia/Calcutta": "Asia/Kolkata", "Asia/Saigon": "Asia/Ho_Chi_Minh",
  "Asia/Katmandu": "Asia/Kathmandu", "Asia/Rangoon": "Asia/Yangon", "Atlantic/Faeroe": "Atlantic/Faroe", "Pacific/Truk": "Pacific/Chuuk"};

export function validTimeZone(zone: string) {
  if (!zone || zone === "Local" || zone.length > 64 || /[\\ ]/.test(zone) || zone.startsWith("/")) return false;
  try { new Intl.DateTimeFormat("en", {timeZone: zone}); return true; } catch { return false; }
}

/** A plain address such as owner@example.com, as the server's mail check accepts. */
export function validAdminEmail(value: string) {
  return value === "" || (value.length <= 254 && /^[\x21-\x7e]+$/.test(value) && /^[^@<>()\[\],;:"\s]+@[^@<>()\[\],;:"\s]+\.[^@<>()\[\],;:"\s.]+$/.test(value));
}
