import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {openOverview, timezoneId} from "./overview-fixture.mjs";

test("the overview summarizes existing desk queues and keeps the theme choice", {timeout:60_000}, async () => {
  const fixture = await openOverview();
  const {page, nav, requests} = fixture;
  try {
    await page.goto("http://desk.localhost/admin/");
    const button = name => page.getByRole("button", {name, exact:true});

    await fixture.openOverview();
    await page.locator(".ps-overview-card strong").filter({hasText:"2+"}).waitFor();
    await page.locator('.ps-overview-card[data-card="translations"]').waitFor();
    assert.deepEqual(await page.locator(".ps-overview-card strong").allTextContents(), ["2+", "1", "1", "2"]);
    assert.match(await page.locator('.ps-overview-card[data-card="translations"]').textContent(), /uk 2/);
    const calendar = requests.find(item => item.path === "/api/v1/editorial-calendar" && item.query.state === "pending");
    assert.deepEqual(calendar.query, {from:"2026-10-01", through:"2026-10-07", timezone:timezoneId, state:"pending"});
    const failed = requests.find(item => item.path === "/api/v1/editorial-calendar" && item.query.state === "failed");
    assert.deepEqual(failed.query, {from:"2026-09-02", through:"2026-10-01", timezone:timezoneId, state:"failed", limit:"100"});
    assert.equal(requests.find(item => item.path === "/api/v1/mail").query.state, "unknown");
    assert.equal(requests.find(item => item.path === "/api/v1/reviews").query.pending, "true");
    // One request per address, although two widgets read the review queue.
    assert.equal(requests.filter(item => item.path === "/api/v1/reviews").length, 1);

    const edits = page.locator(".ps-activity-edits li");
    await edits.first().waitFor();
    await auditExpandedLayout(page, "Overview populated attention and recent work");
    assert.equal(await fixture.main.getByRole("link", {name:"New article", exact:true}).getAttribute("href"), "/admin/articles/new");
    assert.deepEqual(await edits.nth(0).locator(".ps-state").allTextContents(), ["Published", "Unpublished changes"]);
    assert.deepEqual(await edits.nth(1).locator(".ps-state").allTextContents(), ["Draft"]);
    assert.match(await page.locator(".ps-activity-soon time").textContent(), /9:00/);
    assert.match(await fixture.box("At a glance").textContent(), /2 Post.*Published \(1\).*Drafts \(1\).*Trash \(1\)/);
    assert.equal(await fixture.box("At a glance").getByRole("link", {name:/Drafts/}).getAttribute("href"), "/admin/articles?type=post&status=drafts");
    assert.match(await fixture.box("At a glance").textContent(), /8 media files.*6 users.*2\+ pending reviews/);
    await page.locator(".ps-health-summary").filter({hasText:"1 item needs attention"}).waitFor();

    await page.locator('.ps-overview-card[data-card="mail"]').click();
    assert.equal(await nav.getByRole("link", {name:"Mail", exact:true}).getAttribute("aria-current"), "page");
    assert.equal(new URL(page.url()).search, "?state=unknown");
    await fixture.openOverview();
    await edits.nth(0).getByRole("link").click();
    await page.getByRole("heading", {name:"Edit article", exact:true}).waitFor();
    assert.equal(await page.getByLabel("Title", {exact:true}).inputValue(), "Live with edits");
    assert.equal(await nav.getByRole("link", {name:"All articles", exact:true}).getAttribute("aria-current"), "page");

    await button("Switch to dark theme").click();
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), "dark");
    await page.reload();
    await button("Switch to light theme").waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), "dark");
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).colorScheme), "dark");

    fixture.state.operate = false;
    requests.length = 0;
    await page.reload();
    await fixture.openOverview();
    await page.locator(".ps-overview-card strong").filter({hasText:"2+"}).waitFor();
    await fixture.box("At a glance").getByText("2 Post").waitFor();
    assert.equal(await page.locator(".ps-overview-card").count(), 2);
    assert.equal(requests.some(item => item.path === "/api/v1/mail"), false);
    assert.equal(requests.some(item => ["/api/v1/site/health", "/api/v1/users/counts", "/api/v1/media/files/months"].includes(item.path)), false);
    assert.equal(await fixture.box("Site health").count(), 0);
    assert.deepEqual(fixture.pageErrors, []);
  } finally {
    await fixture.browser.close();
  }
});
