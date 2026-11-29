import assert from "node:assert/strict";
import test from "node:test";
import {editorSession, id, isoDay, openDesk, origin, operatorSession} from "./analytics-fixture.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

const dayMs = 86_400_000;
const today = () => isoDay(Math.floor(Date.now() / dayMs) * dayMs);
const daysAgo = count => isoDay(Math.floor(Date.now() / dayMs) * dayMs - count * dayMs);

test("Analytics overview: totals, the range in the address, top lists and the chart table", {timeout: 90_000}, async () => {
  const {browser, page, requests, errors} = await openDesk();
  try {
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Referrers");
    await page.waitForURL(origin + "/admin/analytics/referrers");
    await page.goto(origin + "/admin/analytics");
    await page.getByRole("heading", {name: "Analytics", level: 1}).waitFor();
    assert.ok(requests.includes(`GET /api/v1/analytics/overview?from=${daysAgo(29)}&to=${today()}`), requests.join("\n"));
    for (const name of ["Views", "From other sites", "Site searches", "404 errors"]) await page.getByRole("heading", {name, level: 2}).first().waitFor();
    await page.getByText(/^\+100% against /).waitFor();
    await page.getByText("Filtered bot requests in this period: 77.", {exact: false}).waitFor();

    // Top lists link to the full reports and keep the range.
    const top = page.getByRole("link", {name: "Planting a shade bed"});
    assert.equal(await top.getAttribute("href"), `/admin/analytics/articles/${id(1)}`);
    await page.getByText("Not public").waitFor();
    await page.getByText("214 searches for 160 other terms, each searched fewer than 3 times.").waitFor();
    await page.getByRole("cell", {name: "Direct or unknown"}).waitFor();

    // The chart's numbers are a table for screen readers; the toggle shows it.
    const toggle = page.getByRole("button", {name: "Show as table"});
    await toggle.click();
    await page.getByRole("button", {name: "Hide table"}).waitFor();
    assert.equal(await page.getByRole("table", {name: "Views per day"}).getByRole("row").count(), 31);

    // A preset goes to the address and the request.
    await page.getByRole("combobox", {name: /^Period/}).selectOption("7");
    await page.getByRole("button", {name: "Apply"}).click();
    await page.waitForURL(origin + "/admin/analytics?range=7");
    await page.waitForFunction(from => document.body.innerText.includes(from), new Intl.DateTimeFormat("en-US", {timeZone: "UTC", day: "numeric", month: "long", year: "numeric"}).format(new Date(daysAgo(6) + "T00:00:00Z")));
    assert.ok(requests.includes(`GET /api/v1/analytics/overview?from=${daysAgo(6)}&to=${today()}`), requests.join("\n"));
    assert.equal(await page.getByRole("link", {name: "All article views"}).getAttribute("href"), "/admin/analytics/articles?range=7");

    // Chosen days: a reversed range is refused before any request.
    await page.getByLabel("From", {exact: true}).fill(daysAgo(2));
    await page.getByLabel("To", {exact: true}).fill(daysAgo(4));
    await page.getByRole("button", {name: "Apply"}).click();
    await page.getByRole("alert").getByText("Choose both dates in order, within the last two years.").waitFor();
    await page.getByLabel("To", {exact: true}).fill(daysAgo(1));
    await page.getByRole("button", {name: "Apply"}).click();
    await page.waitForURL(origin + `/admin/analytics?from=${daysAgo(2)}&to=${daysAgo(1)}`);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Article views list, one article's statistics, referrers, searches and 404s", {timeout: 90_000}, async () => {
  const {browser, page, errors} = await openDesk();
  try {
    await page.goto(origin + "/admin/analytics/articles");
    const table = page.getByRole("table", {name: "Article views"});
    await table.getByRole("link", {name: "Planting a shade bed"}).waitFor();
    await table.getByText("Untitled").waitFor();
    await table.getByText("Deleted").waitFor();
    const row = table.getByRole("row").filter({has: page.getByRole("link", {name: "Planting a shade bed"})});
    await row.hover();
    assert.equal(await row.getByRole("link", {name: "Edit"}).getAttribute("href"), `/admin/articles/${id(1)}`);
    assert.equal(await row.getByRole("link", {name: "View", exact: true}).getAttribute("href"), "https://public.example/en/shade-bed");
    const deleted = table.getByRole("row").filter({hasText: "Deleted"});
    await deleted.hover();
    assert.equal(await deleted.getByRole("link", {name: "Edit"}).count(), 0, "a deleted article has no editor");
    // 43 rows at 20 per page.
    await page.getByText("43 items").first().waitFor();
    await page.getByRole("link", {name: "Next page"}).first().click();
    await page.waitForURL(origin + "/admin/analytics/articles?paged=2");
    await table.getByRole("link", {name: "Note 17"}).waitFor();

    await page.goto(origin + `/admin/analytics/articles/${id(1)}`);
    await page.getByRole("heading", {name: "Article statistics", level: 1}).waitFor();
    await page.getByRole("link", {name: "/uk/tinova-klumba"}).waitFor();
    assert.equal(await page.getByRole("link", {name: "Edit article"}).getAttribute("href"), `/admin/articles/${id(1)}`);
    await page.getByRole("button", {name: "Show as table"}).click();
    const chart = page.getByRole("table", {name: "Views per day by language"});
    await chart.getByRole("columnheader", {name: "uk"}).waitFor();
    await page.getByText("Busiest day").waitFor();
    await page.goto(origin + `/admin/analytics/articles/${id(404)}`);
    await page.getByText("This article has no statistics.").waitFor();

    await page.goto(origin + "/admin/analytics/referrers");
    const sources = page.getByRole("table", {name: "Referrers"});
    await sources.getByRole("cell", {name: /Direct or unknown/}).waitFor();
    await sources.getByText("google.com").waitFor();
    await sources.getByRole("cell", {name: /Other sites/}).waitFor();
    // Shares are of views from outside the site: 220 of 800.
    await sources.getByRole("row").filter({hasText: "google.com"}).getByText("28%").waitFor();

    await page.goto(origin + "/admin/analytics/searches");
    const terms = page.getByRole("table", {name: "Site searches"});
    await terms.getByRole("row").nth(1).getByText("tomatoes").waitFor();
    await page.getByRole("link", {name: "Without results first"}).click();
    await page.waitForURL(origin + "/admin/analytics/searches?sort=empty");
    await terms.getByRole("row").nth(1).getByText("greywater").waitFor();
    await page.getByText("4 searches were counted without their term", {exact: false}).waitFor();

    await page.goto(origin + "/admin/analytics/not-found");
    await page.getByText("The 404 monitor is off", {exact: false}).first().waitFor();
    await page.getByRole("cell", {name: "/wp-login.php"}).waitFor();
    assert.equal(await page.getByRole("link", {name: "Open Tools › 404 report"}).getAttribute("href"), "/admin/tools/404");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Operators turn collection off and on; editors read reports without the setting", {timeout: 90_000}, async () => {
  const operator = await openDesk({session: operatorSession});
  try {
    const {page, data} = operator;
    await page.goto(origin + "/admin/analytics/settings");
    const box = page.getByRole("checkbox", {name: "Count article views and site searches"});
    await box.waitFor();
    assert.equal(await box.isChecked(), true);
    assert.equal(await page.getByRole("button", {name: "Save changes"}).isDisabled(), true);
    await box.uncheck();
    await page.getByRole("button", {name: "Save changes"}).click();
    await page.getByText("Settings saved.").waitFor();
    assert.deepEqual(data.saved, [{tag: '"0"', body: {enabled: false}}]);
    await page.goto(origin + "/admin/analytics");
    await page.getByText("Statistics collection is off.", {exact: false}).waitFor();
    assert.equal(await page.getByRole("link", {name: "Turn it on in Analytics settings."}).getAttribute("href"), "/admin/analytics/settings");
  } finally {
    await operator.browser.close();
  }

  const editor = await openDesk({session: editorSession});
  try {
    const {page} = editor;
    await page.goto(origin + "/admin/analytics");
    await page.getByRole("heading", {name: "Analytics", level: 1}).waitFor();
    assert.ok(await menuEntry(page, "Searches").count());
    assert.equal(await menuEntry(page, "Settings").filter({has: page.locator(`[href="/admin/analytics/settings"]`)}).count(), 0);
    assert.equal(await page.locator('nav.rc-admin-menu a[href="/admin/analytics/settings"]').count(), 0, "no settings entry for editors");
  } finally {
    await editor.browser.close();
  }

  const scoped = await openDesk({session: {...editorSession, can_view_analytics: false, locale: "en"}});
  try {
    const {page} = scoped;
    await page.goto(origin + "/admin/");
    await page.locator("nav.rc-admin-menu").waitFor();
    assert.equal(await page.locator('nav.rc-admin-menu a[href="/admin/analytics"]').count(), 0, "no Analytics section without a site-wide grant");
  } finally {
    await scoped.browser.close();
  }
});
