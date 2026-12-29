import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// The admin menu in the order of src/desk/menu-sections.ts (insights, content and engagement, design
// and growth, AI and system), and flyouts near the bottom of the window opening upward so their last
// entries stay on screen, unfolded and folded.
test("menu sections keep their groups in order and low flyouts open upward", {timeout: 60_000}, async () => {
  const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  const origin = "http://menu.localhost";
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale: "en-US", viewport: {width: 1280, height: 560}});
    const page = await context.newPage();
    page.setDefaultTimeout(5_000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await context.route(origin + "/**", async route => {
      const path = new URL(route.request().url()).pathname;
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType: "text/html",
        body: '<!doctype html><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType: "text/javascript", body: outputFiles[0].text});
      if (path === "/admin.css") return route.fulfill({contentType: "text/css", body: css});
      if (path === "/api/v1/session") return route.fulfill({json: {username: "operator", role: "admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
            public_origin: "https://public.example"}});
      return route.fulfill({json: {items: []}});
    });
    await page.goto(origin + "/admin/");
    const sections = page.locator("nav.rc-admin-menu > .rc-admin-menu-list > .rc-admin-menu-section");
    await sections.first().waitFor();
    const labels = await sections.locator(":scope > .rc-admin-menu-top .rc-admin-menu-label").allTextContents();
    assert.deepEqual(labels, ["Overview", "Analytics",
      "Media", "Editorial", "Forms", "Announcements", "Downloads",
      "Appearance", "Content types", "SEO",
      "AI & Agents", "Users", "Tools", "Settings", "Security"]);

    // The lowest section with a submenu flies out upward and stays inside the window.
    const check = async () => {
      const low = sections.filter({has: page.locator(":scope > .rc-admin-menu-sub li a")}).last();
      await low.locator(":scope > .rc-admin-menu-top").hover();
      await page.waitForFunction(() => {
        const items = [...document.querySelectorAll("nav.rc-admin-menu .rc-admin-menu-section")].filter(item => item.querySelector(":scope > .rc-admin-menu-sub li a"));
        return items.at(-1)?.matches(":hover");
      });
      const geometry = await low.evaluate(section => {
        const flyout = section.querySelector(":scope > .rc-admin-menu-sub").getBoundingClientRect();
        const box = section.getBoundingClientRect();
        return {up: section.dataset.flyout, top: flyout.top, bottom: flyout.bottom, sectionBottom: box.bottom, height: innerHeight};
      });
      assert.equal(geometry.up, "up", JSON.stringify(geometry));
      assert.ok(geometry.bottom <= geometry.height + 0.5 && geometry.top >= 0, `flyout inside the window: ${JSON.stringify(geometry)}`);
      assert.ok(Math.abs(geometry.bottom - geometry.sectionBottom) < 1, `flyout ends at its section: ${JSON.stringify(geometry)}`);
      // A section near the top keeps the ordinary downward flyout.
      const high = sections.filter({hasText: "Analytics"}).first();
      await high.locator(":scope > .rc-admin-menu-top").hover();
      assert.equal(await high.evaluate(section => section.dataset.flyout ?? ""), "");
    };
    await check();
    // Folded (icons only): every submenu is a flyout and follows the same rule.
    await page.getByRole("button", {name: "Collapse menu"}).click();
    await page.locator('nav.rc-admin-menu[data-folded="true"]').waitFor();
    await check();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
