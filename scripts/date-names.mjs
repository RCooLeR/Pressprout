#!/usr/bin/env node
// Adds a language's month and weekday names to the host's public text catalog
// (internal/i18n/locales/<tag>.json), from the CLDR data of Node's Intl, so public dates and the
// desk's date previews (which read the same CLDR names) agree.
//
//   node scripts/date-names.mjs de
//
// Namespaces: "dates" (standalone month and weekday names), "dates.genitive" (the month after a
// day number) and "dates.short" (abbreviations), each keyed by the English name.

import {existsSync, readFileSync, writeFileSync} from "node:fs";

const tag = process.argv[2];
if (!tag || Intl.getCanonicalLocales(tag)[0] !== tag || tag === "en") {
  console.error("usage: node scripts/date-names.mjs <canonical BCP 47 tag other than en>");
  process.exit(1);
}
const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const shortMonths = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const shortDays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const monthDates = months.map((_, index) => new Date(Date.UTC(2026, index, 15)));
// 1 November 2026 is a Sunday.
const dayDates = days.map((_, index) => new Date(Date.UTC(2026, 10, 1 + index)));
const format = (dates, options) => dates.map(date => new Intl.DateTimeFormat(tag, {calendar: "gregory", timeZone: "UTC", ...options}).format(date));
const genitive = monthDates.map(date => new Intl.DateTimeFormat(tag, {calendar: "gregory", timeZone: "UTC", day: "numeric", month: "long"})
  .formatToParts(date).find(part => part.type === "month")?.value);
const zip = (keys, values) => Object.fromEntries(keys.map((key, index) => [key, values[index]]));

const file = `internal/i18n/locales/${tag}.json`;
const raw = existsSync(file) ? readFileSync(file, "utf8") : "{}";
const eol = raw.includes("\r\n") ? "\r\n" : "\n";
const catalog = JSON.parse(raw);
catalog["dates"] = {...zip(months, format(monthDates, {month: "long"})), ...zip(days, format(dayDates, {weekday: "long"}))};
catalog["dates.genitive"] = zip(months, genitive);
catalog["dates.short"] = {...zip(shortMonths, format(monthDates, {month: "short"})), ...zip(shortDays, format(dayDates, {weekday: "short"}))};
writeFileSync(file, (JSON.stringify(catalog, null, 2) + "\n").replaceAll("\n", eol));
console.log(`Wrote the date names of ${tag} to ${file}.`);
