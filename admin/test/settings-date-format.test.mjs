import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The General settings date previews match the server's formatter (internal/content/dates_test.go).
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export * from './features/settings/date-format';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts",
  }});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("date previews use the server's format letters, names and genitive months", async () => {
  const {formatDate, zonedParts} = await load();
  const parts = zonedParts(new Date(Date.UTC(2026, 10, 1, 14, 5, 9)), "UTC");
  for (const [format, locale, want] of [
    ["Y-m-d", "en", "2026-11-01"],
    ["F j, Y", "en", "November 1, 2026"],
    ["jS M y", "en", "1st Nov 26"],
    ["jS F Y", "fa", "1 نوامبر 2026"],
    ["j F Y", "uk", "1 листопада 2026"],
    ["F Y", "uk", "листопад 2026"],
    ["l, d.m.Y", "pl", "niedziela, 01.11.2026"],
    ["D N", "en", "Sun 7"],
    ["g:i a", "en", "2:05 pm"],
    ["h:i:s A", "en", "02:05:09 PM"],
    ["G \\h i", "uk", "14 h 05"],
    ["P O", "en", "+00:00 +0000"],
  ]) assert.equal(formatDate(parts, format, locale), want, format);
});

test("previews convert to the chosen zone, including its offset", async () => {
  const {formatDate, zonedParts} = await load();
  const kyiv = zonedParts(new Date(Date.UTC(2026, 9, 31, 22, 30)), "Europe/Kyiv");
  assert.equal(formatDate(kyiv, "j F Y H:i P", "uk"), "1 листопада 2026 00:30 +02:00");
});

test("formats, zones and the administration email are checked like the server", async () => {
  const {validDateFormat, validTimeZone, validAdminEmail, timeZoneChoices} = await load();
  for (const [format, valid] of [["Y", true], ["\\Y", false], ["Y\\", false], ["", false], ["день j", true], ["Y".repeat(65), false], ["Y\nm", false]]) {
    assert.equal(validDateFormat(format), valid, JSON.stringify(format));
  }
  assert.equal(validTimeZone("Europe/Kyiv"), true);
  assert.equal(validTimeZone("Local"), false);
  assert.equal(validTimeZone("Mars/Base"), false);
  assert.equal(validAdminEmail(""), true);
  assert.equal(validAdminEmail("owner@example.com"), true);
  assert.equal(validAdminEmail("Owner <owner@example.com>"), false);
  assert.equal(timeZoneChoices("Europe/Kyiv")[0], "UTC");
});
