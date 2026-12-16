import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The Analytics helpers without a browser: date ranges in the address, shares, changes and links.
async function load() {
  const {outputFiles} = await build({bundle: true, format: "esm", platform: "browser", write: false, stdin: {
    contents: `export * from './features/analytics/analytics-range'; export {share, publicURL} from './features/analytics/analytics-format';
      export {percentChange} from './features/analytics/ui/stat-tile'; export {exportHref, canViewAnalytics} from './features/analytics/analytics-api';`,
    resolveDir: fileURLToPath(new URL("../src/", import.meta.url)), loader: "ts",
  }});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("ranges come from the address: presets up to today, chosen days within two years", async () => {
  const {readRange, rangeQuery, presetRange, customRange, dayCount, addDays} = await load();
  const now = Date.parse("2026-11-28T23:30:00Z");
  const range = query => readRange(new URLSearchParams(query), now);
  assert.deepEqual(range(""), {preset: "30", from: "2026-10-30", to: "2026-11-28"});
  assert.deepEqual(range("range=7"), {preset: "7", from: "2026-11-22", to: "2026-11-28"});
  assert.deepEqual(range("range=365"), {preset: "365", from: "2025-11-29", to: "2026-11-28"});
  assert.deepEqual(range("range=12"), range(""), "an unknown preset falls back to 30 days");
  assert.deepEqual(range("from=2026-11-01&to=2026-11-03&range=7"), {preset: "custom", from: "2026-11-01", to: "2026-11-03"}, "chosen days win");
  assert.deepEqual(range("from=2026-11-03&to=2026-11-01"), range(""), "a reversed range is ignored");
  assert.deepEqual(range("from=2026-13-01&to=2026-11-01&range=7"), range("range=7"));
  assert.deepEqual(range("from=2026-01-01&to=2026-01-32"), range(""));
  assert.equal(customRange("2024-02-29", "2024-03-01", Date.parse("2025-03-01"))?.from, "2024-02-29");
  assert.deepEqual(range("from=2026-02-30&to=2026-03-01"), range(""), "an impossible day is ignored");
  assert.deepEqual(range("from=2026-11-01&to=2026-11-29"), range(""), "a day after today is ignored");
  assert.equal(customRange(addDays("2026-11-28", -729), "2026-11-28", now)?.from, "2024-11-29", "730 days are kept");
  assert.equal(customRange(addDays("2026-11-28", -730), "2026-11-28", now), undefined);
  assert.deepEqual(rangeQuery(presetRange("30", now)), {});
  assert.deepEqual(rangeQuery(presetRange("90", now)), {range: "90"});
  assert.deepEqual(rangeQuery({preset: "custom", from: "2026-11-01", to: "2026-11-03"}), {from: "2026-11-01", to: "2026-11-03"});
  assert.equal(dayCount({from: "2026-10-30", to: "2026-11-28"}), 30);
  assert.equal(addDays("2026-03-28", 2), "2026-03-30", "UTC days do not shift at daylight saving changes");
});

test("shares, changes, links and access", async () => {
  const {share, percentChange, publicURL, exportHref, canViewAnalytics} = await load();
  assert.equal(share(1, 3), 33);
  assert.equal(share(5, 0), 0);
  assert.equal(percentChange(150, 100), 50);
  assert.equal(percentChange(50, 100), -50);
  assert.equal(percentChange(10, 0), undefined, "no base, no percentage");
  assert.equal(publicURL("https://example.test", "/en/guide"), "https://example.test/en/guide");
  assert.equal(publicURL("https://example.test", undefined), undefined);
  assert.equal(exportHref("articles", {from: "2026-11-01", to: "2026-11-03"}), "/api/v1/analytics/export.csv?report=articles&from=2026-11-01&to=2026-11-03");
  const session = {username: "e", role: "editor", public_origin: "", capabilities:["content"]};
  assert.equal(canViewAnalytics(session), false);
  assert.equal(canViewAnalytics({...session, capabilities: ["content", "analytics"]}), true);
});

test("today ends at the site's midnight", async () => {
  const {setSiteTimeZone, siteToday, presetRange} = await load();
  const late = Date.parse("2026-11-29T22:30:00Z");
  setSiteTimeZone("Europe/Kyiv");
  assert.equal(siteToday(late), "2026-11-30");
  assert.equal(presetRange("7", late).to, "2026-11-30");
  setSiteTimeZone("America/Los_Angeles");
  assert.equal(siteToday(late), "2026-11-29");
  setSiteTimeZone(undefined);
  assert.equal(siteToday(late), "2026-11-29");
});
