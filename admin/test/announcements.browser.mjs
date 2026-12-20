import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {chromium} from "playwright";
import {openDesk, operatorSession, origin} from "./analytics-fixture.mjs";

test("operators prepare, prioritize and publish announcements with version checks", {timeout: 60_000}, async () => {
  const session = {...operatorSession, modules: ["announcements"], site_languages: {default: "en", locales: ["en", "uk"]}};
  const {browser, page, errors} = await openDesk({session});
  let saved = {items: [], version: 0};
  const writes = [];
  try {
    await page.route(origin + "/api/v1/site/announcements", route => {
      const request = route.request();
      if (request.method() === "PUT") {
        writes.push(request.headers()["if-match"]);
        if (writes.at(-1) !== '"' + saved.version + '"') return route.fulfill({status: 409, json: {title: "Conflict"}});
        saved = {...request.postDataJSON(), version: saved.version + 1};
      }
      return route.fulfill({json: saved});
    });
    await page.goto(origin + "/admin/settings/announcements");
    const main = page.locator("main");
    const button = name => main.getByRole("button", {name, exact: true});
    await main.getByText("No announcements yet.").waitFor();
    await button("Add announcement").click();
    const first = main.locator(".rc-postbox").first();
    await first.getByLabel("Title", {exact: true}).fill("Product news");
    await first.getByLabel("Message *").fill("Try the new editor");
    await first.getByLabel("Link text").fill("Read more");
    await first.getByLabel("Link URL").fill("/changes");
    await first.getByLabel("Display").selectOption("card");
    await first.getByLabel("Language").selectOption("uk");
    await first.getByLabel("Path").fill("/uk");
    await first.getByRole("switch", {name: "Include subpages"}).click();
    await first.getByLabel("From (UTC)").fill("2035-12-24T09:00:00");
    await first.getByLabel("To (UTC)").fill("2035-12-25T09:00:00");
    assert.equal(await first.locator(".ps-announcement-preview").getAttribute("data-placement"), "card");
    assert.equal(await first.locator(".ps-badge").textContent(), "Draft");
    await first.getByRole("switch", {name: /Publish/}).click();
    assert.equal(await first.locator(".ps-badge").textContent(), "Scheduled");
    await button("Add announcement").click();
    await first.getByLabel("Message *").fill("Second message");
    await first.getByRole("button", {name: /box down/}).click();
    await button("Save changes").click();
    await main.getByText("Settings saved.").waitFor();
    assert.deepEqual(writes, ['"0"']);
    assert.deepEqual(saved.items[0], {title: "Product news", message: "Try the new editor", link_label: "Read more",
      link_url: "/changes", locale: "uk", path: "/uk", descendants: true, placement: "card", enabled: true,
      delay_seconds: 0, starts_at: "2035-12-24T09:00:00Z", ends_at: "2035-12-25T09:00:00Z"});
    assert.equal(saved.items[1].enabled, false);
    await page.setViewportSize({width: 390, height: 844});
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "phone layout overflows");
    await first.getByRole("button", {name: "Remove"}).click();
    saved.version++;
    await button("Save changes").click();
    await button("Review saved settings").click();
    await button("Use saved settings").click();
    assert.equal(await main.locator(".ps-announcements .rc-postbox").count(), 2);
    assert.deepEqual(writes, ['"0"', '"1"']);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("public announcements use plain text, expire and respect dismissal on cached pages", {timeout: 60_000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({viewport: {width: 360, height: 720}});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    const base = "/_pressprout/announcements/";
    const assets = new URL("../../internal/httpserver/announcements/", import.meta.url);
    const script = await readFile(new URL("runtime.js", assets));
    const css = await readFile(new URL("style.css", assets));
    const message = {title: "Offer", message: "<em>Plain text</em>", link_label: "Details", link_url: "/offer",
      key: "launch", placement: "bar", close_label: "Close", delay_seconds: 0};
    const queries = [];
    await page.route("http://public.localhost/**", route => {
      const url = new URL(route.request().url());
      if (url.pathname === base + "runtime.js") return route.fulfill({contentType: "text/javascript", body: script});
      if (url.pathname === base + "style.css") return route.fulfill({contentType: "text/css", body: css});
      if (url.pathname === base + "current") {
        queries.push(Object.fromEntries(url.searchParams));
        return route.fulfill({json: message});
      }
      return route.fulfill({contentType: "text/html", body: '<!doctype html><body><main>Article</main><script data-consent-config="/consent"></script><script defer src="' +
        base + 'runtime.js" data-locale="uk"></script></body>'});
    });
    const panel = page.locator("pressprout-announcement");
    await page.goto("http://public.localhost/uk/новини?tracking=ignored#heading");
    await panel.locator(".bar").waitFor();
    assert.equal(await panel.getByRole("button", {name: "Close"}).textContent(), "×");
    assert.deepEqual(queries, [{locale: "uk", path: "/uk/новини"}]);
    assert.equal(await panel.locator("em").count(), 0);
    assert.equal(await panel.locator("#message").textContent(), message.message);
    assert.equal(await panel.getByRole("link", {name: "Details"}).getAttribute("href"), "http://public.localhost/offer");
    await panel.getByRole("button", {name: "Close"}).click();
    await panel.waitFor({state: "detached"});
    await page.reload();
    await page.waitForFunction(() => performance.getEntriesByType("resource").some(entry => entry.name.includes("/current?")));
    assert.equal(await panel.count(), 0);
    message.key = "offer";
    message.placement = "dialog";
    await page.reload();
    await panel.getByRole("dialog", {name: "Offer"}).waitFor();
    await page.keyboard.press("Escape");
    await panel.waitFor({state: "detached"});
    message.key = "another";
    await page.reload();
    await panel.getByRole("dialog").waitFor();
    await page.evaluate(() => {
      const banner = document.createElement("div");
      banner.className = "consent-banner";
      banner.textContent = "Privacy settings";
      document.body.append(banner);
    });
    await panel.waitFor({state: "detached"});
    message.key = "notice";
    message.placement = "card";
    message.expires_in_ms = 1200;
    await page.reload();
    await panel.locator(".card").waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await panel.waitFor({state: "detached"});
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
