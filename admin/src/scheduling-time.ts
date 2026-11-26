const minuteMs = 60_000;
const minutesPerDay = 24 * 60;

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
