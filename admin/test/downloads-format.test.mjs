import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The Downloads helpers without a browser: UTC day windows, states, log results, exact counts.
async function load() {
  const {outputFiles} = await build({bundle: true, format: "esm", platform: "browser", write: false, stdin: {
    contents: `export * from './features/downloads/download-format'; export {query, logExportHref} from './features/downloads/downloads-api';`,
    resolveDir: fileURLToPath(new URL("../src/", import.meta.url)), loader: "ts",
  }});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}



test("day windows cover whole UTC days and refuse more than 31 days or a reversed order", async () => {
  const {dayWindow, lastDays, windowDays, utcDay, expiryAfterDay} = await load();
  assert.deepEqual(dayWindow("2026-11-01", "2026-11-03"), {fromDay: "2026-11-01", throughDay: "2026-11-03",
    from: "2026-11-01T00:00:00.000Z", until: "2026-11-04T00:00:00.000Z"});
  assert.ok(dayWindow("2026-11-01", "2026-12-01"), "31 days are allowed");
  assert.equal(dayWindow("2026-11-01", "2026-12-02"), undefined, "32 days are not");
  assert.equal(dayWindow("2026-11-03", "2026-11-01"), undefined);
  assert.equal(dayWindow("2026-02-30", "2026-03-01"), undefined, "an impossible date is refused");
  assert.equal(dayWindow("2026-11-1", "2026-11-03"), undefined);
  const now = Date.parse("2026-11-28T23:59:00Z");
  assert.deepEqual(lastDays(7, now), dayWindow("2026-11-22", "2026-11-28"));
  assert.deepEqual(windowDays(lastDays(3, now)), ["2026-11-26", "2026-11-27", "2026-11-28"]);
  assert.equal(utcDay("2026-11-28"), Date.parse("2026-11-28T00:00:00Z"));
  assert.equal(expiryAfterDay("2026-12-31"), "2027-01-01T00:00:00.000Z");
  assert.equal(expiryAfterDay("31.12.2026"), undefined);
});

test("states follow revocation, expiry and used-up grants; log results follow the response", async () => {
  const {downloadState, grantState, logResult} = await load();
  const now = Date.parse("2026-11-28T12:00:00Z");
  assert.equal(downloadState({revoked: false}, now), "active");
  assert.equal(downloadState({revoked: false, expires_at: "2026-11-28T12:00:00Z"}, now), "expired");
  assert.equal(downloadState({revoked: true, expires_at: "2026-11-01T00:00:00Z"}, now), "revoked", "revoked wins over expired");
  const grant = {revoked: false, current: true, expires_at: "2026-11-29T00:00:00Z", download_limit: 3, downloads_used: 2};
  assert.equal(grantState(grant, now), "active");
  assert.equal(grantState({...grant, downloads_used: 3}, now), "used");
  assert.equal(grantState({...grant, download_limit: 0, downloads_used: 99}, now), "active", "zero is unlimited");
  assert.equal(grantState({...grant, current: false}, now), "revoked", "a revoked package revokes its grants");
  assert.equal(grantState({...grant, expires_at: "2026-11-28T11:00:00Z"}, now), "expired");
  const entry = {event: "get", range_requested: false};
  assert.equal(logResult({...entry, status_code: 200}), "full");
  assert.equal(logResult({...entry, status_code: 206}), "partial");
  assert.equal(logResult({...entry, event: "head", status_code: 304}), "not-modified");
  assert.equal(logResult({...entry, status_code: 429}), "failed");
  assert.equal(logResult(entry), "unfinished");
  assert.equal(logResult({...entry, event: "grant_issued"}), "none");
});

test("counts stay exact and sizes use decimal units", async () => {
  const {formatCount, formatBytes, isZero, exact} = await load();
  const big = {toString: () => "9223372036854775807"};
  assert.equal(formatCount(big, "en-US"), "9,223,372,036,854,775,807");
  assert.equal(exact(big), 9223372036854775807n);
  assert.equal(isZero(undefined), true);
  assert.equal(isZero(0), true);
  assert.equal(isZero(big), false);
  assert.equal(formatBytes(512, "en-US"), "512 B");
  assert.equal(formatBytes(4_402_118, "en-US"), "4.4 MB");
  assert.equal(formatBytes(352_000_000, "en-US"), "352 MB");
  assert.equal(formatBytes(1_500_000_000_000, "uk"), "1,5 TB");
});

test("API queries leave empty values out and the export link carries the filters", async () => {
  const {query, logExportHref} = await load();
  assert.equal(query({status: "", s: "field guide", after: undefined, limit: 20}), "?s=field+guide&limit=20");
  assert.equal(query({}), "");
  assert.equal(logExportHref({package: "", event: "get", from: "2026-11-01T00:00:00.000Z", until: "2026-11-02T00:00:00.000Z"}),
    "/api/v1/downloads/log.csv?event=get&from=2026-11-01T00%3A00%3A00.000Z&until=2026-11-02T00%3A00%3A00.000Z");

});
