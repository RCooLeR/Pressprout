import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {createServer} from "node:http";
import {chromium} from "playwright";

const directory = process.env.PRESSPROUT_EXHIBIT_FIXTURES;
if (!directory) throw new Error("Export TestExhibitBootstrapExample fixtures first; see README.");
const assets = JSON.parse(await readFile(join(directory, "assets.json"), "utf8"));
const pages = new Set(["en", "uk", "ar", "ja", "archive", "search", "404"].map(name => `/${name}.html`));
const picture = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1200 720"><rect width="1200" height="720" fill="#d9c7aa"/><path d="M0 720V160L660 0v720" fill="#aa4930"/><circle cx="775" cy="300" r="230" fill="#ede1c7"/><path d="M760 720V390l440-150v480" fill="#3e4b3c"/><path d="M0 690L900 180" stroke="#201e1b" stroke-width="5"/></svg>`;

test("Exhibit native pages and image viewer", async t => {
  const requests = [];
  const server = createServer(async (request, response) => {
    requests.push(request.url);
    const path = new URL(request.url, "http://fixture.test").pathname;
    if (Object.hasOwn(assets, path)) {
      response.setHeader("content-type", path.endsWith("/gallery") ? "text/javascript" : "text/css");
      return response.end(assets[path]);
    }
    if (["/fixture-image.svg", "/fixture-detail.svg"].includes(path)) {
      response.setHeader("content-type", "image/svg+xml");
      return response.end(path === "/fixture-detail.svg" ? picture.replace("0 0 1200 720", "0 420 1200 300") : picture);
    }
    if (!pages.has(path)) { response.writeHead(404); return response.end(); }
    response.setHeader("content-type", "text/html; charset=utf-8");
    response.end(await readFile(join(directory, path.slice(1))));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel: "chrome", headless: true});
  t.after(async () => { await browser.close(); await new Promise(resolve => server.close(resolve)); });

  await t.test("native no-JavaScript article, images, language links and keyboard", async () => {
    const context = await browser.newContext({javaScriptEnabled: false});
    const page = await context.newPage();
    await page.goto(`${origin}/en.html`);
    assert.equal(await page.locator("article h1").textContent(), "The shape of an ordinary afternoon");
    assert.equal(await page.locator('.exhibit-languages a[hreflang="uk"]').getAttribute("href"), "/uk/afternoon");
    assert.equal(await page.locator('.exhibit-languages a[hreflang="fr"]').count(), 0);
    assert.equal(await page.locator(".exhibit-body figure img").count(), 2);
    assert.equal(await page.locator("[data-exhibit-open]").count(), 0);
    assert.equal(await page.getByRole("dialog").count(), 0);
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".exhibit-skip").evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("main").evaluate(node => node === document.activeElement), true);
    await context.close();
  });

  await t.test("viewer preserves delivery URL, native content, keyboard focus and private state", async () => {
    const context = await browser.newContext({viewport: {width: 1440, height: 1000}});
    const page = await context.newPage();
    const errors = [], urls = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => urls.push(request.url()));
    await page.goto(`${origin}/en.html`);
    const button = page.getByRole("button", {name: "View image", exact: true});
    await button.waitFor();
    assert.equal(await button.count(), 1, "decorative image receives no extra button");
    const original = page.locator(".exhibit-body figure img").first();
    const originalURL = await original.getAttribute("src");
    const caption = await page.locator(".exhibit-body figcaption").first().textContent();
    const textBefore = await page.locator(".exhibit-body").textContent();
    await button.focus();
    assert.equal(await button.evaluate(node => getComputedStyle(node).outlineStyle), "solid");
    assert.equal(await button.evaluate(node => getComputedStyle(node).outlineWidth), "3px");
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", {name: "Image viewer"});
    await dialog.waitFor();
    assert.equal(await dialog.getAttribute("aria-modal"), "true");
    assert.equal(await dialog.locator("img").getAttribute("src"), origin + originalURL);
    assert.equal(await dialog.locator("img").getAttribute("alt"), await original.getAttribute("alt"));
    assert.equal(await dialog.locator(".exhibit-dialog-caption").textContent(), caption);
    await page.keyboard.press("Tab");
    assert.equal(await page.getByRole("button", {name: "Close", exact: true}).evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Escape");
    await dialog.waitFor({state: "hidden"});
    assert.equal(await button.evaluate(node => node === document.activeElement), true);
    assert.equal(await page.locator(".exhibit-body").textContent(), textBefore);
    assert.equal(await original.getAttribute("src"), originalURL);
    assert.equal(await page.locator(".exhibit-dialog-image").getAttribute("src"), null);
    assert.equal(await page.evaluate(() => typeof window.jQuery), "undefined");
    assert.equal(await page.evaluate(() => localStorage.length), 0);
    assert.deepEqual(await context.cookies(), []);
    assert.equal(urls.every(url => url.startsWith(origin)), true);
    assert.equal(requests.some(url => url.includes("original")), false);
    assert.deepEqual(errors, []);
    if (process.env.PRESSPROUT_EXHIBIT_SCREENSHOT) {
      await page.evaluate(() => { document.activeElement?.blur(); scrollTo(0, 0); });
      await page.screenshot({path: process.env.PRESSPROUT_EXHIBIT_SCREENSHOT, fullPage: true});
    }
    await context.close();
  });

  await t.test("hostile caption remains text and unavailable rendition reports failure", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    // Change only fixture text before the trusted script initializes. This is
    // equivalent to native text escaping, not an arbitrary theme HTML contract.
    await page.route("**/en.html", async route => {
      const response = await route.fetch();
      const html = (await response.text()).replace("Study no. 08 — light, texture and the spaces between.", "&lt;img src=x onerror=window.exhibitAttack=1&gt;");
      await route.fulfill({response, body: html});
    });
    await page.goto(`${origin}/en.html`);
    const button = page.getByRole("button", {name: "View image", exact: true});
    await button.click();
    assert.equal(await page.locator(".exhibit-dialog-caption").textContent(), "<img src=x onerror=window.exhibitAttack=1>");
    assert.equal(await page.locator(".exhibit-dialog-caption img").count(), 0);
    assert.equal(await page.evaluate(() => window.exhibitAttack), undefined);
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({state: "hidden"});
    await page.locator(".exhibit-body figure img").first().evaluate(image => { image.src = "/missing-rendition.svg?grant=fixture"; });
    await button.click();
    await page.getByRole("status").filter({hasText: "could not be loaded"}).waitFor();
    await page.getByRole("button", {name: "Close", exact: true}).click();
    assert.equal(await button.evaluate(node => node === document.activeElement), true);
    await context.close();
  });

  await t.test("mobile Arabic, dark appearance, CJK, long labels and native discovery", async () => {
    const context = await browser.newContext({viewport: {width: 390, height: 844}, colorScheme: "dark", reducedMotion: "reduce"});
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    for (const name of ["ar", "uk", "ja", "archive", "search", "404"]) {
      await page.goto(`${origin}/${name}.html`);
      assert.equal(await page.locator("main h1").count(), 1);
      if (name === "ar") {
        assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
        assert.equal(await page.locator('link[href$="/bootstrap-rtl"]').count(), 1);
        await page.locator("[data-exhibit-open]").click();
        assert.equal(await page.getByRole("dialog").isVisible(), true);
        await page.keyboard.press("Escape");
        if (process.env.PRESSPROUT_EXHIBIT_SCREENSHOT) {
          await page.evaluate(() => { document.activeElement?.blur(); scrollTo(0, 0); });
          await page.screenshot({path: process.env.PRESSPROUT_EXHIBIT_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
        }
      }
      if (name === "uk") await page.locator("[data-exhibit-open]").evaluate(button => { button.textContent = "Дуже довгий підпис кнопки перегляду зображення в окремому вікні"; });
      if (name === "ja") assert.match(await page.locator(".exhibit-body").evaluate(node => getComputedStyle(node).fontFamily), /system-ui/);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${name}: horizontal overflow`);
    }
    await page.goto(`${origin}/search.html`);
    assert.equal(await page.locator('form[role="search"]').getAttribute("method"), "get");
    assert.equal(await page.locator('input[name="scope"]').getAttribute("value"), "all");
    assert.equal(await page.locator('input[name="mode"]').getAttribute("value"), "hybrid");
    assert.match(await page.getByRole("status").textContent(), /keyword results/);
    assert.deepEqual(errors, []);
    await context.close();
  });
});
