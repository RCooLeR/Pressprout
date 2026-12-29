const minuteMs = 60_000;
const hourMs = 3_600_000;
const minutesPerDay = 24 * 60;
const civilFormatters = new Map<string, Intl.DateTimeFormat>();

function civilFormatter(timeZone: string): Intl.DateTimeFormat {
  let formatter = civilFormatters.get(timeZone);
  if (!formatter) {
    formatter = new Intl.DateTimeFormat("en-CA", {
      timeZone,
      year: "numeric", month: "2-digit", day: "2-digit",
      hour: "2-digit", minute: "2-digit", second: "2-digit",
      hourCycle: "h23",
    });
    civilFormatters.set(timeZone, formatter);
  }
  return formatter;
}

function civilParts(date: Date, timeZone: string): {
  year: string; month: string; day: string; hour: string; minute: string; second: string;
} {
  const parts = civilFormatter(timeZone).formatToParts(date);
  const get = (type: string) => parts.find(part => part.type === type)?.value ?? "00";
  const rawHour = get("hour");
  return {
    year: get("year"), month: get("month"), day: get("day"),
    hour: rawHour === "24" ? "00" : rawHour, minute: get("minute"), second: get("second"),
  };
}

function offsetMinutesAt(date: Date, timeZone: string): number {
  const p = civilParts(date, timeZone);
  const observed = Date.UTC(Number(p.year), Number(p.month) - 1, Number(p.day), Number(p.hour), Number(p.minute), Number(p.second));
  const actual = Math.floor(date.getTime() / 1000) * 1000;
  return Math.round((actual - observed) / minuteMs);
}

/** Resolves a YYYY-MM-DDTHH:mm (or :ss) wall-clock time in an IANA time zone into 0, 1, or 2 UTC Dates. */
export function zonedScheduleInstants(localValue: string, timeZone: string): Date[] {
  if (!localValue) return [];
  const withSeconds = localValue.length === 16 ? localValue + ":00" : localValue;
  if (!/^[1-9]\d{3}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}$/.test(withSeconds)) return [];
  const wallTime = new Date(withSeconds + ".000Z");
  if (!Number.isFinite(wallTime.getTime()) || wallTime.toISOString() !== withSeconds + ".000Z") return [];
  if (timeZone === "UTC") return [wallTime];
  let offsets: Set<number>;
  try {
    offsets = new Set<number>();
    for (let hours = -18; hours <= 18; hours += 3) {
      offsets.add(offsetMinutesAt(new Date(wallTime.getTime() + hours * hourMs), timeZone));
    }
  } catch {
    return [];
  }
  const instants: Date[] = [];
  for (const offset of [...offsets].sort((a, b) => a - b)) {
    const candidate = new Date(wallTime.getTime() + offset * minuteMs);
    const p = civilParts(candidate, timeZone);
    if (`${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}:${p.second}` === withSeconds) {
      instants.push(candidate);
    }
  }
  return instants;
}

/** Formats an RFC 3339 instant as YYYY-MM-DDTHH:mm (or :ss when withSeconds is true) in an IANA time zone. */
export function formatDateTimeInput(value: string | undefined, timeZone: string, withSeconds = false): string {
  if (!value) return "";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  try {
    const p = civilParts(date, timeZone);
    const base = `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`;
    return withSeconds && p.second !== "00" ? `${base}:${p.second}` : base;
  } catch {
    return "";
  }
}

export function localScheduleInstants(localMinute: string): Date[] {
  if (!localMinute) return [];
  const wallTime = new Date(localMinute + ":00.000Z");
  if (!Number.isFinite(wallTime.getTime()) || wallTime.toISOString() !== localMinute + ":00.000Z") return [];

  const instants: Date[] = [];
  // A timezone offset is less than one day. Check each candidate minute so
  // the result does not depend on the size of an offset change.
  for (let offset = -minutesPerDay; offset <= minutesPerDay; offset++) {
    const candidate = new Date(wallTime.getTime() + offset * minuteMs);
    if (candidate.getTimezoneOffset() === offset) instants.push(candidate);
  }
  return instants;
}

export function scheduleOffset(date: Date, timeZone: string): string {
  const offset = new Intl.DateTimeFormat("en", {timeZone, timeZoneName: "longOffset"})
    .formatToParts(date).find(part => part.type === "timeZoneName");
  return offset?.value.replace("GMT", "UTC") ?? "";
}
