import assert from "node:assert/strict";
import test from "node:test";
import {id, openDesk, origin} from "./downloads-fixture.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("All downloads shows state views, access and lifetime counts, searches, pages and revokes", {timeout: 90_000}, async () => {
  const {browser, page, requests, errors, data} = await openDesk();
  try {
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "All downloads");
    await page.waitForURL(origin + "/admin/downloads");
    assert.ok(await menuEntry(page, "Logs").count());
    const table = page.getByRole("table", {name: "Downloads"});
    const row = name => table.getByRole("row").filter({has: page.getByRole("link", {name, exact: true})});
    await row("Field guide").waitFor();

    // Views count every state; the list asks for the newest first.
    const views = page.getByRole("list", {name: "Filter downloads by state"});
    for (const [name, count] of [["All", 4], ["Active", 2], ["Expired", 1], ["Revoked", 1]]) {
      await views.getByRole("link", {name: `${name} (${count})`}).waitFor();
    }
    assert.ok(requests.includes("GET /api/v1/downloads/packages?limit=20&order=newest"), requests.join("\n"));
    const guide = row("Field guide");
    for (const text of ["2", "1,284", "Terms", "212 of 500 grants", "3 per grant", "Active"]) {
      await guide.getByText(text, {exact: true}).first().waitFor();
    }
    await row("Planting calendar").getByText("Password", {exact: true}).waitFor();
    await row("Planting calendar").getByText("5 per account", {exact: true}).waitFor();
    await row("Seed catalogue 2026").getByText("Private", {exact: true}).waitFor();
    await row("Member handbook").getByText(/^Expired /).waitFor();
    await row("Member handbook").getByText("— Expired").waitFor();

    // Row actions lead to the edit screen's statistics and to the log filtered by the download.
    await guide.hover();
    assert.equal(await guide.getByRole("link", {name: "Statistics of “Field guide”"}).getAttribute("href"), `/admin/downloads/${id(1)}?box=statistics`);
    assert.equal(await guide.getByRole("link", {name: "Log of “Field guide”"}).getAttribute("href"), `/admin/downloads/logs?package=${id(1)}`);
    assert.equal(await row("Seed catalogue 2026").getByRole("button", {name: /^Revoke/}).count(), 0, "a revoked download has no Revoke action");

    // A view keeps the state in the address; a search keeps both.
    await views.getByRole("link", {name: "Expired (1)"}).click();
    await page.waitForURL(origin + "/admin/downloads?status=expired");
    await row("Member handbook").waitFor();
    assert.equal(await row("Field guide").count(), 0);
    await page.getByRole("searchbox", {name: "Search downloads"}).fill("hand");
    await page.getByRole("button", {name: "Search downloads"}).click();
    await page.waitForURL(origin + "/admin/downloads?status=expired&s=hand");
    await page.getByText("Search results for “hand”").waitFor();
    await page.getByRole("searchbox", {name: "Search downloads"}).fill("nothing");
    await page.getByRole("button", {name: "Search downloads"}).click();
    await page.getByText("No downloads match this search.").waitFor();

    // Screen options: one per page walks the cursor pages.
    await page.goto(origin + "/admin/downloads");
    await row("Field guide").waitFor();
    await page.getByRole("button", {name: "Screen options"}).click();
    await page.getByRole("spinbutton", {name: "Number of items per page"}).fill("1");
    await page.getByRole("button", {name: "Apply"}).first().click();
    await page.getByRole("link", {name: "Field guide", exact: true}).waitFor();
    await page.getByRole("button", {name: "Next page"}).first().click();
    await row("Planting calendar").waitFor();
    assert.ok(requests.includes(`GET /api/v1/downloads/packages?after=${id(1)}&limit=1&order=newest`), requests.join("\n"));
    await page.evaluate(() => localStorage.removeItem("pressprout-downloads-per-page"));

    // Revoking from the row asks first; cancelling changes nothing.
    await page.goto(origin + "/admin/downloads");
    await row("Planting calendar").waitFor();
    page.once("dialog", dialog => dialog.dismiss());
    await row("Planting calendar").hover();
    await row("Planting calendar").getByRole("button", {name: "Revoke “Planting calendar”"}).click();
    assert.deepEqual(data.revoked, []);

    // Bulk revoke skips the already revoked download and reports what it revoked.
    for (const name of ["Field guide", "Planting calendar", "Seed catalogue 2026"]) {
      await table.getByRole("checkbox", {name: `Select ${name}`}).check();
    }
    await page.getByRole("combobox", {name: "Bulk actions"}).first().selectOption("revoke");
    let question = "";
    page.once("dialog", dialog => { question = dialog.message(); void dialog.accept(); });
    await page.getByRole("button", {name: "Apply"}).first().click();
    await page.getByRole("status").filter({hasText: "2 downloads revoked."}).waitFor();
    assert.match(question, /Revoke 2 downloads\?/);
    assert.deepEqual(data.revoked, [id(1), id(2)]);
    // Wait for the reloaded list rather than reading it right after the notice.
    await views.getByRole("link", {name: "Revoked (3)"}).waitFor();
    await row("Field guide").getByText("— Revoked").waitFor();

    // Phone width: the table keeps its own layout without widening the page.
    await page.setViewportSize({width: 390, height: 844});
    await page.mouse.move(1, 1);
    await row("Field guide").waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("All downloads explains an empty site and asks to sign in again when access is gone", {timeout: 60_000}, async () => {
  let denied = false;
  const {browser, page} = await openDesk({extra: async (route, url) => {
    if (url.pathname === "/api/v1/downloads/packages" && denied) { await route.fulfill({status: 403, json: {title: "Forbidden", detail: "Downloads require a site operator."}}); return true; }
    if (url.pathname === "/api/v1/downloads/packages") { await route.fulfill({json: {items: []}}); return true; }
    if (url.pathname === "/api/v1/downloads/packages/counts") { await route.fulfill({json: {all: 0, active: 0, expired: 0, revoked: 0}}); return true; }
    return false;
  }});
  try {
    await page.goto(origin + "/admin/downloads");
    await page.getByText("No downloads yet.").waitFor();
    await page.getByText("Choose Add new, or prepare one from a file’s details in the Media Library.").waitFor();
    assert.equal(await page.getByRole("link", {name: "Add new", exact: true}).first().getAttribute("href"), "/admin/downloads/new");
    denied = true;
    await page.goto(origin + "/admin/downloads?s=x");
    await page.getByText("Your access to downloads changed. Sign in again.").waitFor();
  } finally {
    await browser.close();
  }
});
