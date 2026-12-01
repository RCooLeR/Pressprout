import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {createServer} from "node:http";
import {chromium} from "playwright";

const directory = process.env.PRESSPROUT_SIGNAL_DESK_FIXTURES;
if (!directory) throw new Error("Export TestSignalDeskHTMXExample fixtures first; see README.");
const assets = JSON.parse(await readFile(join(directory, "assets.json"), "utf8"));
const fixture = name => readFile(join(directory, name), "utf8");

test("Signal Desk native pages and progressive previews", async t => {
  const requests = [], pending = new Set();
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://fixture.test");
    requests.push({path: url.pathname, query: url.search, htmx: request.headers["hx-request"]});
    if (Object.hasOwn(assets, url.pathname)) {
      response.setHeader("content-type", url.pathname.endsWith("/preview") ? "text/javascript" : "text/css");
      return response.end(assets[url.pathname]);
    }
    if (url.pathname === "/favicon.ico") return response.end();
    if (url.pathname === "/media/cover.svg") {
      response.setHeader("content-type", "image/svg+xml");
      return response.end('<svg xmlns="http://www.w3.org/2000/svg" width="960" height="480"><rect width="960" height="480" fill="#275b6e"/><path d="M0 420 Q300 40 960 260" stroke="#dddad1" stroke-width="80" fill="none"/></svg>');
    }
    if (url.pathname === "/404") {
      response.setHeader("content-type", "text/html; charset=utf-8");
      return response.end(await fixture("404.html"));
    }
    const match = /^\/_pressprout\/(en|uk|ar|ja)\/(river|archive|search)$/.exec(url.pathname);
    if (!match) {response.writeHead(404); return response.end();}
    const [, locale, kind] = match;
    const query = url.searchParams.get("q") ?? "start";
    const suffix = ["river", "second", "slow", "fast"].includes(query) ? query : "start";
    let body = await fixture(kind === "river" ? `article-${locale}.html` : kind === "archive" ? `archive-${locale}-${url.searchParams.has("after") ? "second" : "start"}.html` : `search-${locale}-${suffix}.html`);
    if (request.headers["hx-request"]) {
      if (query === "slow") await new Promise(resolve => {
        const finish = () => {pending.delete(finish); resolve();};
        pending.add(finish);
        response.on("close", finish);
      });
      if (query === "network") return response.destroy();
      if (query === "error") response.statusCode = 500;
      if (query === "redirect") {
        response.writeHead(302, {location: "/_pressprout/en/search?q=river"});
        return response.end();
      }
      if (query === "hx") response.setHeader("HX-Redirect", "/admin");
      if (query === "locale") body = await fixture("search-ar-start.html");
      if (query === "kind") body = await fixture("archive-en-start.html");
      if (query === "missing") body = "<html lang=en><body><p>No result fragment.</p></body></html>";
      if (query === "script") body = body.replace('<h2 id="results-heading"', '<script>window.signalAttack=1</script><h2 id="results-heading"');
      if (query === "directive") body = body.replace('class="dispatch-list', 'hx-get="/admin" class="dispatch-list');
    }
    response.setHeader("content-type", "text/html; charset=utf-8");
    response.end(body);
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel: "chrome", headless: true});
  t.after(async () => {
    for (const finish of pending) finish();
    await browser.close();
    await new Promise(resolve => server.close(resolve));
  });
  const route = (locale = "en", kind = "search", query = "start") => `${origin}/_pressprout/${locale}/${kind}${kind === "search" ? `?q=${query}` : ""}`;
  const enhanced = page => page.locator("#preview-controls:visible").waitFor();
  const title = page => page.locator(".dispatch-list h2 a").first().textContent();
  const submit = async (page, query) => {
    await page.locator("#signal-query").fill(query);
    await page.locator("#signal-query").press("Enter");
  };

  await t.test("no-JavaScript reading, GET form, pagination and keyboard", async () => {
    const context = await browser.newContext({javaScriptEnabled: false});
    const page = await context.newPage();
    await page.goto(route("en", "river"));
    assert.equal(await page.locator("article h1").textContent(), "Rivers after rain");
    assert.match(await page.locator(".article-body").textContent(), /Follow the river/);
    assert.equal(await page.locator('.language-choices a[hreflang="uk"]').getAttribute("href"), "/_pressprout/uk/river");
    assert.equal(await page.locator('.language-choices a[hreflang="fr"]').count(), 0);
    assert.match(await page.locator(".language-choices").textContent(), /Edition unavailable/);
    assert.equal(await page.locator(".story-cover").evaluate(image => image.complete && image.naturalWidth > 0), true);
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".skip-link").evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("main").evaluate(node => node === document.activeElement), true);
    await page.goto(route());
    assert.equal(await page.locator("#preview-controls").isVisible(), false);
    await submit(page, "river");
    await page.waitForURL(/q=river/);
    assert.equal(await title(page), "River observations");
    assert.match(page.url(), /scope=all/);
    assert.match(page.url(), /mode=hybrid/);
    await page.goto(route("en", "archive"));
    await page.locator(".next-page").click();
    await page.waitForURL(/after=next-cursor/);
    assert.equal(await title(page), "City after dark");
    assert.equal(requests.some(request => request.htmx), false);
    await context.close();
  });

  await t.test("HTMX GET/swap, retained focus, native open/back metadata", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [], origins = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => origins.push(new URL(request.url()).origin));
    await page.goto(route());
    await enhanced(page);
    const metadata = () => page.evaluate(() => ({url: location.href, title: document.title, lang: document.documentElement.lang, canonical: document.querySelector('link[rel="canonical"]')?.href, h1: document.querySelector("h1").textContent}));
    const initial = await metadata();
    await submit(page, "river");
    await page.locator("#preview-status").filter({hasText: "Preview updated"}).waitFor();
    assert.equal(await title(page), "River observations");
    assert.equal(await page.locator("#signal-query").evaluate(node => node === document.activeElement), true);
    assert.deepEqual(await metadata(), initial);
    const request = requests.findLast(request => request.htmx);
    assert.equal(request.path, "/_pressprout/en/search");
    assert.match(request.query, /q=river&scope=all&mode=hybrid/);
    assert.match(await page.locator("#preview-full").getAttribute("href"), /q=river&scope=all&mode=hybrid/);
    await page.locator(".next-page").click();
    await page.locator(".dispatch-list h2 a").filter({hasText: "City after dark"}).waitFor();
    assert.equal(await page.locator("#results-heading").evaluate(node => node === document.activeElement), true);
    assert.equal(page.url(), initial.url);
    await page.locator("#preview-full").click();
    await page.waitForURL(/q=second/);
    assert.match(await page.title(), /second/);
    await page.goBack();
    await page.waitForURL(initial.url);
    await enhanced(page);
    assert.equal(await title(page), "Rivers after rain");
    assert.deepEqual(await page.evaluate(() => [localStorage.length, sessionStorage.getItem("htmx-history-cache"), document.cookie]), [0, null, ""]);
    assert.deepEqual(await page.evaluate(() => Object.keys(sessionStorage)), ["htmx-current-path-for-history"]);
    assert.equal(await page.evaluate(() => sessionStorage.getItem("htmx-current-path-for-history")), "/_pressprout/en/search?q=start");
    assert.deepEqual(errors, []);
    assert.ok(origins.every(value => value === origin));
    await context.close();
  });

  await t.test("cancel, edit invalidation, stale responses and rejection", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(route());
    await enhanced(page);
    await submit(page, "slow");
    await page.locator("#preview-cancel:enabled").waitFor();
    await page.locator("#preview-cancel").click();
    await page.locator("#preview-status").filter({hasText: "Update cancelled"}).waitFor();
    assert.equal(await title(page), "Rivers after rain");
    assert.equal(await page.locator("#signal-query").evaluate(node => node === document.activeElement), true);
    await submit(page, "slow");
    await page.locator("#preview-cancel:enabled").waitFor();
    await submit(page, "fast");
    await page.locator(".dispatch-list h2 a").filter({hasText: "Fresh fast result"}).waitFor();
    for (const finish of pending) finish();
    for (const query of ["error", "network", "redirect", "hx", "locale", "kind", "missing", "script", "directive"]) {
      await submit(page, query);
      await page.locator("#preview-status").filter({hasText: "could not update"}).waitFor();
      assert.equal(await title(page), "Fresh fast result", query);
      assert.equal(await page.locator("#preview-cancel").isDisabled(), true);
      assert.equal(new URL(page.url()).pathname, "/_pressprout/en/search");
    }
    assert.equal(await page.evaluate(() => window.signalAttack), undefined);
    assert.equal(requests.some(request => request.path === "/admin"), false);
    assert.deepEqual(errors, []);
    await context.close();
  });

  await t.test("archive preview and exact-path request boundary", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    await page.goto(route("en", "archive"));
    await enhanced(page);
    await page.locator(".next-page").click();
    await page.locator(".dispatch-list h2 a").filter({hasText: "City after dark"}).waitFor();
    assert.equal(page.url(), route("en", "archive"));
    assert.match(await page.locator("#preview-full").getAttribute("href"), /after=next-cursor/);
    await page.goto(route());
    await enhanced(page);
    const count = requests.filter(request => request.htmx).length;
    await page.evaluate(() => {
      document.querySelector(".next-page").href = "/_pressprout/api/v1/content";
      document.querySelector("main").addEventListener("click", event => {
        window.signalFallback = !event.defaultPrevented;
        event.preventDefault();
      });
    });
    await page.locator(".next-page").click();
    assert.equal(await page.evaluate(() => window.signalFallback), true);
    assert.equal(requests.filter(request => request.htmx).length, count);
    await context.close();
  });

  await t.test("mobile Arabic, Ukrainian, CJK fallback, dark and 404", async () => {
    const context = await browser.newContext({viewport: {width: 390, height: 844}, colorScheme: "dark"});
    const page = await context.newPage();
    for (const locale of ["ar", "uk", "ja"]) {
      await page.goto(route(locale));
      await enhanced(page);
      await submit(page, "river");
      await page.locator(".dispatch-list h2 a").filter({hasText: "River observations"}).waitFor();
      assert.equal(await page.locator("html").getAttribute("lang"), locale);
      assert.equal(await page.locator("html").getAttribute("dir"), locale === "ar" ? "rtl" : null);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    }
    await page.goto(route("ar", "river"));
    assert.equal(await page.locator(".story-cover").evaluate(image => image.complete && image.naturalWidth > 0), true);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    if (process.env.PRESSPROUT_SIGNAL_DESK_SCREENSHOT) await page.screenshot({path: process.env.PRESSPROUT_SIGNAL_DESK_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
    await page.goto(`${origin}/404`);
    assert.ok(await page.locator("h1").textContent());
    await context.close();
    if (process.env.PRESSPROUT_SIGNAL_DESK_SCREENSHOT) {
      const desktop = await browser.newPage({viewport: {width: 1365, height: 1000}});
      await desktop.goto(route("en", "archive"));
      await enhanced(desktop);
      await desktop.screenshot({path: process.env.PRESSPROUT_SIGNAL_DESK_SCREENSHOT, fullPage: true});
      await desktop.close();
    }
  });
});
