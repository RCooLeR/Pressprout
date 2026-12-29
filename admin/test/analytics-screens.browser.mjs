import assert from "node:assert/strict";
import test from "node:test";
import {editorSession, id, isoDay, model, openDesk, origin, operatorSession} from "./analytics-fixture.mjs";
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
    for (const name of ["Views", "Listing views", "Entrances", "Site searches", "404 errors"]) await page.getByRole("heading", {name, level: 2}).first().waitFor();
    await page.getByText("360 from other sites").waitFor();
    assert.ok(requests.includes(`GET /api/v1/analytics/overview?from=${daysAgo(29)}&to=${today()}`), requests.join("\n"));
    // Listing pages, with the referrer categories above the top hosts.
    await page.getByRole("heading", {name: "Top listings", level: 2}).waitFor();
    await page.getByText("Journal", {exact: true}).waitFor();
    assert.equal(await page.getByRole("link", {name: "All listing views"}).getAttribute("href"), "/admin/analytics/listings");
    for (const name of ["Search engines", "Social networks", "Direct or unknown", "Other sites"]) await page.getByRole("rowheader", {name}).waitFor();
    await page.getByRole("row").filter({hasText: "google.com"}).getByText("Search engines").waitFor();
    await page.getByText(/^\+100% against /).waitFor();
    await page.getByText("Filtered bot requests in this period: 77.", {exact: false}).waitFor();

    // Top lists link to the full reports and keep the range.
    const top = page.getByRole("link", {name: "Planting a shade bed"});
    assert.equal(await top.getAttribute("href"), `/admin/analytics/articles/${id(1)}`);
    await page.getByText("Not public").waitFor();
    await page.getByText("214 searches for 160 other terms, each searched fewer than 3 times.").waitFor();

    // The chart's numbers are a table for screen readers; the toggle shows it.
    const toggle = page.getByRole("button", {name: "Show as table"});
    await toggle.click();
    await page.getByRole("button", {name: "Hide table"}).waitFor();
    const chartTable = page.getByRole("table", {name: "Views per day"});
    assert.equal(await chartTable.getByRole("row").count(), 31);
    for (const name of ["Article views", "Listing views"]) await chartTable.getByRole("columnheader", {name}).waitFor();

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

test("Analytics hides incomplete comparisons and recovers from malformed dates", {timeout: 90_000}, async () => {
  const {browser, page, requests, errors} = await openDesk();
  try {
    await page.goto(origin + "/admin/analytics?from=2026-13-01&to=" + today());
    await page.getByText(/^\+100% against /).waitFor();
    assert.ok(requests.includes(`GET /api/v1/analytics/overview?from=${daysAgo(29)}&to=${today()}`));
    await page.goto(origin + `/admin/analytics?from=${daysAgo(399)}&to=${today()}`);
    await page.getByRole("heading", {name: "Top articles"}).waitFor();
    assert.equal(await page.getByText(/compared with|% against|No views in the period before/).count(), 0);
    await page.goto(origin + `/admin/analytics/articles/${id(1)}?from=${daysAgo(729)}&to=${today()}`);
    await page.getByText("Busiest day").waitFor();
    assert.equal(await page.getByText("Period before").count(), 0);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Listing views: labelled rows, term kinds and the CSV link", {timeout: 90_000}, async () => {
  const {browser, page, requests, errors} = await openDesk();
  try {
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Listing views");
    await page.waitForURL(origin + "/admin/analytics/listings");
    const table = page.getByRole("table", {name: "Listing views"});
    await table.getByRole("cell", {name: /^Home page/}).waitFor();
    await table.getByRole("cell", {name: /^Latest articles/}).waitFor();
    await table.getByRole("cell", {name: /^Journal/}).waitFor();
    await table.getByRole("cell", {name: /^Posts page/}).waitFor();
    await table.getByRole("cell", {name: /^Recipes archive/}).waitFor();
    await table.getByRole("cell", {name: /^content\/gone archive/}).waitFor();
    const category = table.getByRole("row").filter({hasText: "Composting"});
    await category.getByText("Category", {exact: true}).waitFor();
    await table.getByRole("row").filter({hasText: "Shade"}).getByText("Tag", {exact: true}).waitFor();
    await table.getByText("Deleted term").waitFor();
    await category.getByText("60").waitFor();
    await page.getByText("9 items").first().waitFor();
    assert.equal(await page.getByRole("link", {name: "Download CSV"}).getAttribute("href"), `/api/v1/analytics/export.csv?report=listings&from=${daysAgo(29)}&to=${today()}`);
    assert.ok(requests.some(request => request.startsWith("GET /api/v1/analytics/listings?")), requests.join("\n"));
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Article views list, one article's statistics, referrers, searches and 404s", {timeout: 90_000}, async () => {
  const data = model();
  data.setting.not_found_monitor = false;
  const {browser, page, errors} = await openDesk({data});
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
    await sources.getByRole("cell", {name: /Hosts not listed/}).waitFor();
    // Shares are of entrances: 220 of 800, with the category beside the host.
    const google = sources.getByRole("row").filter({hasText: "google.com"});
    await google.getByText("28%").waitFor();
    await google.getByText("Search engines").waitFor();
    await page.getByText("800 entrances: 280 from other sites, 520 direct or unknown.", {exact: false}).waitFor();
    const categories = page.getByRole("table", {name: "Where visitors came from"});
    await categories.getByRole("row").filter({hasText: "Direct or unknown"}).getByText("65%").waitFor();
    await categories.getByRole("row").filter({hasText: "Social networks"}).getByText("4%").waitFor();

    await page.goto(origin + "/admin/analytics/searches");
    const terms = page.getByRole("table", {name: "Site searches"});
    await terms.getByRole("row").nth(1).getByText("tomatoes").waitFor();
    await page.getByRole("link", {name: "Without results first"}).click();
    await page.waitForURL(origin + "/admin/analytics/searches?sort=empty");
    await terms.getByRole("row").nth(1).getByText("greywater").waitFor();
    await page.getByText("4 searches were counted without their term", {exact: false}).waitFor();
    data.expired = true;
    await page.reload();
    await page.getByText("Search terms have expired for this period.").waitFor();

    await page.goto(origin + "/admin/analytics/not-found");
    const notice = page.getByText("The 404 monitor is off, so no new missing pages are counted.", {exact: false}).first();
    await notice.waitFor();
    assert.equal(await page.getByText("--not-found-monitor", {exact: false}).count(), 0, "the notice names no server flag");
    assert.equal(await page.getByRole("link", {name: "Turn it on in Analytics settings."}).getAttribute("href"), "/admin/analytics/settings");
    await page.getByRole("cell", {name: "/old/guide"}).waitFor();
    const botPath = page.getByRole("cell", {name: "/wp-login.php"});
    assert.equal(await botPath.count(), 0);
    await page.getByRole("checkbox", {name: /Hide common bot probes/}).uncheck();
    await botPath.waitFor();
    assert.equal(await page.getByRole("link", {name: "Open SEO › 404 report"}).getAttribute("href"), "/admin/tools/404");
    data.probes = true;
    await page.reload();
    await page.getByText("All listed paths are hidden by the bot filter.").waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Operators turn the 404 monitor off and on; analysts read reports and editors see no Analytics", {timeout: 90_000}, async () => {
  const operator = await openDesk({session: operatorSession});
  try {
    const {page, data} = operator;
    await page.goto(origin + "/admin/analytics/settings");
    // Statistics follow the Analytics module (Settings › Modules); the screen keeps the 404 monitor.
    await page.getByText("Article views and site searches are counted while the Analytics module is on.", {exact: false}).waitFor();
    assert.equal(await page.getByRole("checkbox", {name: "Count article views and site searches"}).count(), 0);
    const monitor = page.getByRole("checkbox", {name: "Count missing pages for the 404 report"});
    assert.equal(await monitor.isChecked(), true);
    assert.equal(await page.getByRole("button", {name: "Save changes"}).isDisabled(), true);
    await monitor.uncheck();
    assert.equal(await page.getByRole("button", {name: "Save changes"}).isDisabled(), false);
    await monitor.check();
    assert.equal(await page.getByRole("button", {name: "Save changes"}).isDisabled(), true);
    await monitor.uncheck();
    await page.getByRole("button", {name: "Save changes"}).click();
    await page.getByText("Settings saved.").waitFor();
    assert.deepEqual(data.saved, [{tag: '"0"', body: {not_found_monitor: false, excluded_ips: ""}}]);
    await page.goto(origin + "/admin/analytics/not-found");
    await page.getByText("The 404 monitor is off, so no new missing pages are counted.", {exact: false}).waitFor();
    assert.equal(await page.getByRole("link", {name: "Turn it on in Analytics settings."}).getAttribute("href"), "/admin/analytics/settings");
  } finally {
    await operator.browser.close();
  }

  // The analytics capability holds the reports and their settings.
  const analyst = await openDesk({session: {...editorSession, capabilities: ["content", "analytics"]}});
  try {
    const {page} = analyst;
    await page.goto(origin + "/admin/analytics");
    await page.getByRole("heading", {name: "Analytics", level: 1}).waitFor();
    assert.ok(await menuEntry(page, "Searches").count());
    assert.equal(await page.locator('nav.rc-admin-menu a[href="/admin/analytics/settings"]').count(), 1, "analysts reach the settings");
  } finally {
    await analyst.browser.close();
  }

  const editor = await openDesk({session: editorSession});
  try {
    const {page} = editor;
    await page.goto(origin + "/admin/");
    await page.locator("nav.rc-admin-menu").waitFor();
    assert.equal(await page.locator('nav.rc-admin-menu a[href="/admin/analytics"]').count(), 0, "no Analytics section without the analytics capability");
    assert.equal(await page.locator('nav.rc-admin-menu a[href="/admin/analytics/announcements"]').count(), 0);
  } finally {
    await editor.browser.close();
  }
});

test("Announcement charts follow the selection, custom dates and calendar months", {timeout: 90_000}, async () => {
  const {page, browser, errors} = await openDesk();
  const route = "/admin/analytics/announcements";
  const requests = [];
  try {
    await page.route(origin + "/api/v1/analytics/announcements**", request => {
      const query = new URL(request.request().url()).searchParams;
      const from = query.get("from"), to = query.get("to");
      requests.push({from, to});
      const days = [
        {date: daysAgo(5), views: 8, clicks: 2, dismissals: 1},
        {date: daysAgo(3), views: 2, clicks: 0, dismissals: 1},
        {date: today(), views: 10, clicks: 1, dismissals: 0},
      ].filter(day => day.date >= from && day.date <= to);
      return request.fulfill({json: {from, to, items: [
        {id: id(1), label: "New issue", days},
        {id: id(2), label: "Launch", days: [{date: daysAgo(4), views: 12, clicks: 3, dismissals: 5}]},
        {id: id(3), label: "Coming soon", days: []},
      ]}});
    });
    await page.goto(origin + "/admin/analytics");
    // The statistics are an entry of the Announcements section, which flies out under the pointer.
    const entry = page.locator('.rc-admin-menu-sub a[href="' + route + '"]');
    await page.locator(".rc-admin-menu-section").filter({has: entry}).locator(".rc-admin-menu-top").hover();
    await entry.click();
    const main = page.locator("main");
    const list = main.getByRole("region", {name: "All announcements"});
    const picker = main.getByRole("combobox", {name: /^Announcements/});
    const totals = main.locator(".ps-an-tile-value");
    const charts = main.locator(".ps-an-chart");
    await list.waitFor();
    assert.equal(await main.getByRole("link", {name: "Settings"}).getAttribute("href"), "/admin/settings/announcements");
    assert.deepEqual(requests, [{from: daysAgo(29), to: today()}]);
    assert.deepEqual(await totals.allTextContents(), ["32", "6", "7"]);
    assert.equal(await charts.count(), 3);
    await list.getByRole("link", {name: /New issue/}).click();
    await page.waitForURL(origin + route + "?announcement=" + id(1));
    assert.equal(await picker.inputValue(), id(1));
    assert.deepEqual(await totals.allTextContents(), ["20", "3", "2"]);
    assert.equal(requests.length, 1);
    await page.getByLabel("From", {exact: true}).fill(daysAgo(5));
    await page.getByLabel("To", {exact: true}).fill(daysAgo(3));
    await main.getByRole("button", {name: "Apply"}).click();
    await charts.first().locator(".ps-an-column").nth(2).waitFor();
    await list.getByText("20%", {exact: true}).waitFor();
    assert.deepEqual(requests.at(-1), {from: daysAgo(5), to: daysAgo(3)});
    assert.equal(new URL(page.url()).searchParams.get("announcement"), id(1));
    assert.deepEqual(await totals.allTextContents(), ["10", "2", "2"]);
    for (const [index, values] of [["8", "0", "2"], ["2", "0", "0"], ["1", "0", "1"]].entries()) {
      const chart = charts.nth(index);
      await chart.getByRole("button", {name: "Show as table"}).click();
      assert.deepEqual(await chart.locator("tbody td").allTextContents(), values);
      await chart.getByRole("button", {name: "Hide table"}).click();
    }
    await picker.selectOption(id(3));
    await main.getByText(/No views in this period/).waitFor();
    assert.deepEqual(await totals.allTextContents(), ["0", "0", "0"]);
    await picker.selectOption(id(2));
    await page.reload();
    await list.waitFor();
    assert.equal(await picker.inputValue(), id(2));
    assert.deepEqual(requests.at(-1), {from: daysAgo(5), to: daysAgo(3)});
    assert.deepEqual(await totals.allTextContents(), ["12", "3", "5"]);
    await picker.selectOption("");
    await main.getByRole("combobox", {name: /^Period/}).selectOption("365");
    await main.getByRole("button", {name: "Apply"}).click();
    await page.waitForURL(origin + route + "?range=365");
    await main.getByText(/Monthly totals/).waitFor();
    assert.deepEqual(requests.at(-1), {from: daysAgo(364), to: today()});
    assert.deepEqual(await totals.allTextContents(), ["32", "6", "7"]);
    const months = new Set(Array.from({length: 365}, (_, index) => daysAgo(index).slice(0, 7)));
    assert.equal(await charts.first().locator(".ps-an-column").count(), months.size);
    const values = await charts.first().locator("tbody td").allTextContents();
    assert.equal(values.reduce((sum, value) => sum + Number(value), 0), 32);
    await page.setViewportSize({width: 390, height: 844});
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.ok(await list.locator(".ps-announcement-scroll").evaluate(el => el.scrollWidth <= el.clientWidth));
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("The announcement report respects the modules and an analyst's access", {timeout: 90_000}, async () => {
  const session = {...editorSession, modules: ["analytics", "announcements"], capabilities: ["analytics"]};
  const {page, browser, errors} = await openDesk({session});
  try {
    let failed = false;
    await page.route(origin + "/api/v1/analytics/announcements**", route => {
      if (!failed) {
        failed = true;
        return route.fulfill({status: 503, json: {title: "Unavailable"}});
      }
      return route.fulfill({json: {from: daysAgo(29), to: today(), items: []}});
    });
    await page.goto(origin + "/admin/analytics/announcements");
    await page.getByRole("button", {name: "Retry"}).click();
    await page.getByText("No announcements yet.").waitFor();
    assert.equal(await page.locator('main a[href="/admin/settings/announcements"]').count(), 0);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
  const off = await openDesk({session: {...session, modules: ["analytics"]}});
  try {
    await off.page.goto(origin + "/admin/analytics");
    await off.page.getByRole("heading", {name: "Analytics", level: 1}).waitFor();
    assert.equal(await off.page.locator('nav.rc-admin-menu a[href="/admin/analytics/announcements"]').count(), 0);
  } finally {
    await off.browser.close();
  }
});

test("A chart over a long range fits a phone in English and German", {timeout: 90_000}, async () => {
  const {browser, page, errors} = await openDesk({viewport: {width: 390, height: 844}});
  try {
    for (const language of ["en", "de"]) {
      await page.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
      for (const [path, count] of [["analytics", 400], ["analytics/articles/" + id(1), 730]]) {
        await page.goto(`${origin}/admin/${path}?from=${daysAgo(count - 1)}&to=${today()}`);
        const screen = page.locator(`main.ps-analytics[lang="${language}"]`);
        await screen.locator(".ps-an-column").last().waitFor({state: "attached"});
        const {columns, overflow} = await screen.locator(".ps-an-plot").evaluate(plot => ({columns: plot.childElementCount,
          overflow: plot.lastElementChild.getBoundingClientRect().right - plot.getBoundingClientRect().right}));
        assert.equal(columns, count);
        assert.ok(overflow <= 0, `${path} in ${language}: the last day ends ${overflow}px outside the plot`);
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390, `${path} in ${language}`);
      }
    }
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
