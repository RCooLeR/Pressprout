import assert from "node:assert/strict";
import test from "node:test";
import {id, isoDay, model, openDesk, origin, today} from "./downloads-fixture.mjs";

const day = 86_400_000;

function entries() {
  const at = minutes => new Date(Date.now() - minutes * 60_000).toISOString();
  return [
    {occurred_at: at(1), package_id: id(1), label: "Field guide", grant_id: id(901), version_id: id(11), file_name: "field-guide-v2.pdf",
      event: "get", range_requested: false, status_code: 200, bytes_written: 4402118},
    {occurred_at: at(2), package_id: id(1), label: "Field guide", grant_id: id(901), version_id: id(11), file_name: "field-guide-v2.pdf",
      event: "grant_issued", range_requested: false},
    {occurred_at: at(3), package_id: id(2), label: "Planting calendar", grant_id: id(902), version_id: id(12), file_name: "planting-calendar.xlsx",
      event: "get", range_requested: true, status_code: 206, bytes_written: 524288},
    {occurred_at: at(4), package_id: id(2), label: "=Planting calendar", grant_id: id(902), version_id: id(12), file_name: "planting-calendar.xlsx",
      event: "head", range_requested: false, status_code: 304, bytes_written: 0},
    {occurred_at: at(5), package_id: id(1), label: "Field guide", grant_id: id(900), version_id: id(10), file_name: "field-guide.pdf",
      event: "get", range_requested: false},
    {occurred_at: at(6), package_id: id(3), label: "Seed catalogue 2026", event: "package_revoked", range_requested: false},
  ];
}

test("Download log filters by download, event and days, pages by cursor and links the CSV export", {timeout: 90_000}, async () => {
  const log = entries();
  const {browser, page, requests, errors} = await openDesk({extra: async (route, url) => {
    if (url.pathname !== "/api/v1/downloads/log") return false;
    const event = url.searchParams.get("event");
    const pack = url.searchParams.get("package");
    const rows = log.filter(entry => (!event || entry.event === event) && (!pack || entry.package_id === pack));
    const before = url.searchParams.get("before");
    const start = before ? Number(before.split("_")[1]) : 0;
    const limit = Number(url.searchParams.get("limit"));
    const page = rows.slice(start, start + 4);
    await route.fulfill({json: {from: url.searchParams.get("from"), until: url.searchParams.get("until"), items: page,
      ...(rows.length > start + 4 && limit === 50 ? {next: `1_${start + 4}`} : {})}});
    return true;
  }});
  try {
    await page.goto(origin + "/admin/downloads/logs");
    await page.getByRole("heading", {name: "Download log"}).waitFor();
    await page.getByText("no IP addresses, browsers or reader names", {exact: false}).waitFor();
    const table = page.getByRole("table", {name: "Download log"});
    await table.getByRole("row").filter({hasText: "4,402,118"}).getByText("200 Full").waitFor();
    await table.getByRole("row").filter({hasText: "524,288"}).getByText("206 Partial").waitFor();
    await table.getByRole("row").filter({hasText: "524,288"}).getByText("range").waitFor();
    await table.getByRole("row").filter({hasText: "HEAD request"}).getByText("304 Not modified").waitFor();
    const week = new Date(today().getTime() - 6 * day).toISOString();
    const until = new Date(today().getTime() + day).toISOString();
    const first = `GET /api/v1/downloads/log?from=${encodeURIComponent(week)}&until=${encodeURIComponent(until)}&limit=50`;
    assert.ok(requests.includes(first), requests.join("\n"));

    // The second page continues from the server's cursor.
    await page.getByRole("button", {name: "Next page"}).first().click();
    await table.getByRole("row").filter({hasText: "Download revoked"}).waitFor();
    const eventNames = await page.getByRole("combobox", {name: "Event"}).locator("option").allTextContents();
    assert.ok(eventNames.includes("Download changed") && eventNames.includes("Version removed"), eventNames.join(", "));
    await table.getByRole("row").filter({hasText: "field-guide.pdf"}).getByText("Unfinished").waitFor();
    assert.ok(requests.includes(first.replace("&limit=50", "&before=1_4&limit=50")), requests.join("\n"));

    // Filters go to the address; the export link carries the same filters.
    await page.getByRole("combobox", {name: "Download"}).selectOption({label: "Field guide"});
    await page.getByRole("combobox", {name: "Event"}).selectOption({label: "Downloads (GET)"});
    const from = isoDay(today().getTime() - 2 * day);
    await page.getByLabel("From (UTC)").fill(from);
    await page.getByRole("button", {name: "Filter", exact: true}).click();
    await page.waitForURL(origin + `/admin/downloads/logs?package=${id(1)}&event=get&from=${from}&through=${isoDay(today().getTime())}`);
    await table.getByRole("row").filter({hasText: "4,402,118"}).waitFor();
    assert.equal(await table.getByRole("row").filter({hasText: "Planting calendar"}).count(), 0);
    const href = await page.getByRole("link", {name: "Export CSV"}).getAttribute("href");
    const exported = new URL(href, origin);
    assert.equal(exported.pathname, "/api/v1/downloads/log.csv");
    assert.equal(exported.searchParams.get("package"), id(1));
    assert.equal(exported.searchParams.get("event"), "get");
    assert.equal(exported.searchParams.get("from"), new Date(today().getTime() - 2 * day).toISOString());
    assert.equal(exported.searchParams.get("until"), until);

    // A window longer than 31 days stays in the form with an alert.
    await page.getByLabel("From (UTC)").fill(isoDay(today().getTime() - 60 * day));
    await page.getByRole("button", {name: "Filter", exact: true}).click();
    await page.getByRole("alert").filter({hasText: "covering at most 31 days"}).waitFor();

    // A download older than the filter's list still filters through its address.
    await page.goto(origin + `/admin/downloads/logs?package=${id(88)}`);
    assert.equal(await page.getByRole("combobox", {name: "Download"}).inputValue(), id(88));
    await page.getByText("No log entries for these filters.").waitFor();

    await page.setViewportSize({width: 390, height: 844});
    await page.goto(origin + "/admin/downloads/logs");
    await table.getByRole("row").nth(1).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Download log reaches packages after the first hundred and labels public requests", {timeout: 90_000}, async () => {
  const data = model();
  for (let n = 5; n <= 101; n++) data.packages.push({...data.packages[0], package_id: id(n), label: "Book " + n});
  const {browser, page, errors} = await openDesk({data, extra: async (route, url) => {
    if (url.pathname !== "/api/v1/downloads/log") return false;
    await route.fulfill({json: {items: [{...entries()[0], grant_id: undefined}]}});
    return true;
  }});
  try {
    await page.goto(origin + "/admin/downloads/logs");
    await page.getByRole("table", {name: "Download log"}).getByText("Public", {exact: true}).waitFor();
    await page.getByRole("button", {name: "Load more"}).click();
    const pick = page.getByRole("combobox", {name: "Download"});
    await pick.selectOption({label: "Book 101"});
    assert.equal(await pick.inputValue(), id(101));
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
