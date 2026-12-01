import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {createServer} from "node:http";
import {chromium} from "playwright";

const directory = process.env.PRESSPROUT_READING_ROOM_FIXTURES;
if (!directory) throw new Error("Export real theme fixtures using TestReadingRoomReactExample first; see README.");
const assets = JSON.parse(await readFile(join(directory, "assets.json"), "utf8"));
const pages = new Set(["/en.html", "/uk.html", "/ar.html", "/ja.html", "/archive.html", "/search.html", "/404.html"]);

test("native pages and React reading controls", async t => {
  const server = createServer(async (request, response) => {
    const path = new URL(request.url, "http://fixture.test").pathname;
    if (Object.hasOwn(assets, path)) {
      response.setHeader("content-type", path.endsWith("/reading-tools") ? "text/javascript" : "text/css");
      return response.end(assets[path]);
    }
    if (!pages.has(path)) { response.writeHead(404); return response.end(); }
    response.setHeader("content-type", "text/html; charset=utf-8");
    response.end(await readFile(join(directory, path.slice(1))));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel: "chrome", headless: true});
  t.after(async () => { await browser.close(); await new Promise(resolve => server.close(resolve)); });

  await t.test("no-JavaScript reading, navigation and languages", async () => {
    const context = await browser.newContext({javaScriptEnabled: false});
    const page = await context.newPage();
    await page.goto(`${origin}/en.html`);
    assert.equal(await page.locator("article h1").textContent(), "A quieter way to read the world");
    assert.equal(await page.locator('.language-choices a[hreflang="uk"]').getAttribute("href"), "/uk/attention");
    assert.equal(await page.locator('.language-choices a[hreflang="fr"]').count(), 0);
    assert.equal(await page.locator(".article-body h2").count(), 2);
    assert.equal(await page.locator(".reading-tools").count(), 0);
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".skip-link").evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("main").evaluate(node => node === document.activeElement), true);
    await context.close();
  });

  await t.test("keyboard controls and exact article preservation", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(`${origin}/en.html`);
    const before = await page.locator(".article-body").textContent();
    const summary = page.locator(".reading-tools summary");
    await summary.waitFor();
    await summary.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("button", {name: "Larger", exact: true}).click();
    assert.equal(await page.locator("html").getAttribute("data-reading-size"), "large");
    await page.getByRole("button", {name: "Dark", exact: true}).click();
    assert.equal(await page.locator("html").getAttribute("data-reading-appearance"), "dark");
    assert.equal(await page.getByRole("button", {name: "Dark", exact: true}).getAttribute("aria-pressed"), "true");
    await page.locator(".reading-tools__outline a").first().click();
    assert.match(new URL(page.url()).hash, /^#/);
    assert.equal(await page.locator(".article-body").textContent(), before);
    assert.deepEqual(errors, []);
    assert.deepEqual(await context.cookies(), []);
    assert.equal(await page.evaluate(() => localStorage.length), 0);
    if (process.env.PRESSPROUT_READING_ROOM_SCREENSHOT) {
      await page.evaluate(() => { document.activeElement?.blur(); scrollTo(0, 0); });
      await page.screenshot({path: process.env.PRESSPROUT_READING_ROOM_SCREENSHOT, fullPage: true});
    }
    await context.close();
  });

  await t.test("mobile RTL, CJK, long labels, archive and search", async () => {
    const context = await browser.newContext({viewport: {width: 390, height: 844}, colorScheme: "dark", reducedMotion: "reduce"});
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    for (const name of ["ar", "uk", "ja", "archive", "search", "404"]) {
      await page.goto(`${origin}/${name}.html`);
      if (name === "ar") {
        assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
        await page.getByText("خيارات القراءة", {exact: false}).click();
        await page.getByRole("button", {name: "أكبر", exact: true}).click();
        if (process.env.PRESSPROUT_READING_ROOM_SCREENSHOT) await page.screenshot({path: process.env.PRESSPROUT_READING_ROOM_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
      }
      if (name === "uk") {
        await page.locator(".reading-tools summary").click();
        await page.getByRole("button", {name: "Як у системі", exact: true}).evaluate(button => {
          button.textContent = "Дуже довгий підпис налаштування відображення на пристрої";
        });
      }
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${name}: horizontal overflow`);
      assert.equal(await page.locator("main h1").count(), 1);
    }
    await page.goto(`${origin}/search.html`);
    assert.equal(await page.locator('input[name="scope"]').getAttribute("value"), "all");
    assert.equal(await page.locator('form[role="search"]').getAttribute("method"), "get");
    assert.deepEqual(errors, []);
    await context.close();
  });
});
