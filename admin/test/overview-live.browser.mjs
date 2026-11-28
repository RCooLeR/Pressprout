import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import test from "node:test";
import {chromium} from "playwright";

// The overview against the real server of scripts/test-admin.ps1 (disposable PostgreSQL fixture):
// the summary endpoints answer, every widget loads without an error and a recent edit opens in the
// editor. Read-only, because the fixture is shared with the other gated cases (the Go HTTP contract
// saves a quick draft). Skipped in the mocked suite.
const disposable = process.env.PRESSPROUT_BROWSER_DISPOSABLE === "1";

test("the overview reads the real summary endpoints", {skip:!disposable && "needs the disposable browser fixture", timeout:120_000}, async () => {
  const admin = new URL(process.env.PRESSPROUT_BROWSER_ADMIN_ORIGIN ?? "");
  assert.match(admin.hostname, /(^|\.)localhost$/);
  const password = (await readFile(process.env.PRESSPROUT_BROWSER_PASSWORD_FILE ?? "", "utf8")).trim();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await (await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}})).newPage();
    page.setDefaultTimeout(15_000);
    const failures = [];
    page.on("response", response => {
      const path = new URL(response.url()).pathname;
      if (path.startsWith("/api/v1/") && response.status() >= 500) failures.push(`${response.status()} ${path}`);
    });
    await page.goto(new URL("/admin/", admin).href);
    await page.getByLabel("Username", {exact:true}).fill("browser-admin");
    await page.getByLabel("Password", {exact:true}).fill(password);
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await page.getByRole("button", {name:"Sign out", exact:true}).waitFor();
    await page.goto(new URL("/admin/overview", admin).href);
    await page.getByRole("heading", {name:"Overview", exact:true, level:1}).waitFor();

    const box = title => page.locator("section.rc-postbox", {has:page.getByRole("heading", {name:title, exact:true, level:2})});
    await box("At a glance").locator(".ps-glance-type").first().waitFor();
    await box("Activity").locator(".ps-activity-edits li").first().waitFor();
    const health = box("Site health");
    await health.locator('tr[data-check="schema"]').getByText("as this build requires").waitFor();
    await health.locator('tr[data-check="database"]').getByText(/PostgreSQL \d+/).waitFor();
    await health.locator(".ps-health-summary:not(:has-text('Checking'))").waitFor();
    await box("Quick draft").getByLabel("Title", {exact:true}).waitFor();
    assert.equal(await page.locator(".ps-load-problem").count(), 0, String(await page.locator(".ps-load-problem").allTextContents()));

    const latest = box("Activity").locator(".ps-activity-edits li a").first();
    const title = (await latest.textContent()).trim();
    await latest.click();
    await page.getByRole("heading", {name:"Edit article", exact:true}).waitFor();
    if (title !== "Untitled article") assert.equal(await page.getByLabel("Title", {exact:true}).inputValue(), title);
    assert.deepEqual(failures, []);
  } finally {
    await browser.close();
  }
});
