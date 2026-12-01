import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {createServer} from "node:http";
import {chromium} from "playwright";

const directory = process.env.PRESSPROUT_FIELD_ATLAS_FIXTURES;
if (!directory) throw new Error("Export TestFieldAtlasVueExample fixtures first; see README.");
const assets = JSON.parse(await readFile(join(directory, "assets.json"), "utf8"));
const pages = new Set(["en", "uk", "ar", "ja"].flatMap(locale => [`/${locale}.html`, `/archive-${locale}.html`]).concat(["/search.html", "/empty.html", "/404.html"]));

test("Field Atlas native pages and bounded discovery", async t => {
  const server = createServer(async (request, response) => {
    const path = new URL(request.url, "http://fixture.test").pathname;
    if (Object.hasOwn(assets, path)) {
      response.setHeader("content-type", path.endsWith("/atlas-tools") ? "text/javascript" : "text/css");
      return response.end(assets[path]);
    }
    if (path === "/unsafe.html" || path === "/oversized.html") {
      let body = await readFile(join(directory, "archive-en.html"), "utf8");
      if (path === "/unsafe.html") body = body.replace('href="/en/entry-0"', 'href="javascript:alert(1)"');
      else {
        const entry = body.match(/<li data-atlas-entry>[\s\S]*?<\/li>/)[0];
        body = body.replace(/(<ol class="field-grid" data-atlas-list>)[\s\S]*?(<\/ol>)/, `$1${entry.repeat(201)}$2`);
      }
      response.setHeader("content-type", "text/html; charset=utf-8");
      return response.end(body);
    }
    if (!pages.has(path)) {response.writeHead(404); return response.end();}
    response.setHeader("content-type", "text/html; charset=utf-8");
    response.end(await readFile(join(directory, path.slice(1))));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel: "chrome", headless: true});
  t.after(async () => {await browser.close(); await new Promise(resolve => server.close(resolve));});
  const visible = page => page.locator("[data-atlas-entry]:visible h2 a");
  const paths = page => visible(page).evaluateAll(links => links.map(link => link.getAttribute("href")));

  await t.test("no-JavaScript article, index, languages and keyboard navigation", async () => {
    const context = await browser.newContext({javaScriptEnabled: false});
    const page = await context.newPage();
    await page.goto(`${origin}/en.html`);
    assert.equal(await page.locator("article h1").textContent(), "Rivers after rain");
    assert.match(await page.locator(".article-body").textContent(), /Follow the river/);
    assert.equal(await page.locator('.language-choices a[hreflang="uk"]').getAttribute("href"), "/uk/river");
    assert.equal(await page.locator('.language-choices a[hreflang="fr"]').count(), 0);
    assert.match(await page.locator(".language-choices").textContent(), /Edition unavailable/);
    await page.goto(`${origin}/archive-en.html`);
    assert.equal(await visible(page).count(), 5);
    assert.equal(await page.locator(".atlas-tools").count(), 0);
    assert.equal(await page.locator(".next-page").getAttribute("href"), "/archive-en.html?after=retained-cursor");
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".skip-link").evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("main").evaluate(node => node === document.activeElement), true);
    assert.equal(await page.locator(".site-navigation a").count(), 2);
    await context.close();
  });

  await t.test("locale-aware filtering, stable sorting, reset and intact pagination", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [], requests = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => requests.push(request.url()));
    await page.goto(`${origin}/archive-en.html`);
    const filter = page.getByRole("searchbox", {name: "Find a title or phrase"});
    await filter.waitFor();
    const original = await paths(page);
    await page.evaluate(() => {window.atlasOriginal = Array.from(document.querySelector("[data-atlas-list]").children);});
    await filter.fill("ＲＩＶＥＲＳ");
    await page.getByRole("status").filter({hasText: "2 of 5"}).waitFor();
    assert.deepEqual(await paths(page), ["/en/entry-0", "/en/entry-2"]);
    assert.equal(await filter.evaluate(node => node === document.activeElement), true);
    await filter.fill("weather");
    await page.getByRole("status").filter({hasText: "2 of 5"}).waitFor();
    assert.equal(await visible(page).count(), 2, "excerpt filtering");
    await filter.fill("not on this page");
    await page.getByRole("status").filter({hasText: "0 of 5"}).waitFor();
    assert.equal(await visible(page).count(), 0);
    assert.equal(await page.locator(".next-page").isVisible(), true);
    assert.equal(await page.locator(".next-page").getAttribute("href"), "/archive-en.html?after=retained-cursor");
    await page.getByRole("button", {name: "Reset view"}).click();
    await page.getByRole("status").filter({hasText: "5 of 5"}).waitFor();
    await page.getByRole("combobox").selectOption("newest");
    await page.waitForFunction(() => document.querySelector('[data-atlas-entry]:not([hidden]) h2 a').getAttribute("href") === "/en/entry-1");
    assert.deepEqual(await paths(page), ["/en/entry-1", "/en/entry-4", "/en/entry-0", "/en/entry-2", "/en/entry-3"]);
    await page.getByRole("combobox").selectOption("title");
    await page.waitForFunction(() => document.querySelector('[data-atlas-entry]:not([hidden]) h2 a').getAttribute("href") === "/en/entry-4");
    assert.deepEqual(await paths(page), ["/en/entry-4", "/en/entry-1", "/en/entry-3", "/en/entry-0", "/en/entry-2"]);
    await page.getByRole("button", {name: "Reset view"}).focus();
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => document.querySelector('[data-atlas-entry]:not([hidden]) h2 a').getAttribute("href") === "/en/entry-0");
    assert.deepEqual(await paths(page), original);
    assert.equal(await page.evaluate(() => Array.from(document.querySelector("[data-atlas-list]").children).every((node, index) => node === window.atlasOriginal[index])), true);
    assert.equal(await page.getByRole("button", {name: "Reset view"}).evaluate(node => node === document.activeElement), true);
    assert.deepEqual(errors, []);
    assert.equal(requests.every(url => url.startsWith(origin)), true);
    assert.deepEqual(await context.cookies(), []);
    assert.equal(await page.evaluate(() => localStorage.length), 0);
    assert.equal(await page.evaluate(() => window.atlasAttack), undefined);
    if (process.env.PRESSPROUT_FIELD_ATLAS_SCREENSHOT) {
      await page.evaluate(() => {document.activeElement?.blur(); scrollTo(0, 0);});
      await page.screenshot({path: process.env.PRESSPROUT_FIELD_ATLAS_SCREENSHOT, fullPage: true});
    }
    await context.close();
  });

  await t.test("mobile RTL, CJK fallback, native search and empty boundaries", async () => {
    const context = await browser.newContext({viewport: {width: 390, height: 844}, reducedMotion: "reduce"});
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    for (const [locale, query] of [["uk", "РІЧКИ"], ["ar", "أنهار"], ["ja", "雨上がり"]]) {
      await page.goto(`${origin}/archive-${locale}.html`);
      const filter = page.locator(".atlas-tools input");
      await filter.waitFor();
      if (locale === "ja") assert.equal(await page.getByRole("heading", {name: "Explore this page"}).count(), 1, "English interface fallback");
      if (locale === "ar") assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
      await filter.fill(query);
      await page.waitForFunction(() => document.querySelectorAll('[data-atlas-entry]:not([hidden])').length === 2);
      assert.equal(await visible(page).count(), 2);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${locale} archive overflow`);
      if (locale === "ar" && process.env.PRESSPROUT_FIELD_ATLAS_SCREENSHOT) await page.screenshot({path: process.env.PRESSPROUT_FIELD_ATLAS_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
    }
    for (const name of ["en", "uk", "ar", "ja", "search", "empty", "404"]) {
      await page.goto(`${origin}/${name}.html`);
      assert.equal(await page.locator("main h1").count(), 1);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${name} page overflow`);
      if (["en", "uk", "ar", "ja"].includes(name)) assert.equal(await page.locator("script").count(), 0, "articles need no script");
      if (name === "ja") assert.match(await page.locator(".article-body").evaluate(node => getComputedStyle(node).fontFamily), /system-ui/);
      assert.equal(await page.evaluate(() => window.atlasAttack), undefined);
    }
    await page.goto(`${origin}/archive-en.html`);
    await page.locator(".atlas-tools input").waitFor();
    await page.locator(".atlas-tools label span").first().evaluate(node => {node.textContent = "A deliberately long localized discovery label that should wrap without losing the control";});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, "long label overflow");
    await page.goto(`${origin}/search.html`);
    assert.match((await page.locator('[role="status"]').allTextContents()).join(" "), /Keyword results/);
    assert.equal(await page.locator('.search-results [lang="ar"]').getAttribute("dir"), "rtl");
    await page.getByRole("button", {name: "Search", exact: true}).click();
    const search = new URL(page.url()).searchParams;
    assert.equal(search.get("scope"), "all");
    assert.equal(search.get("mode"), "hybrid");
    assert.equal(search.get("q"), "river");
    await page.goto(`${origin}/empty.html`);
    assert.equal(await page.locator(".atlas-tools").count(), 0);
    assert.match(await page.locator(".native-empty").textContent(), /No entries/);
    for (const name of ["unsafe", "oversized"]) {
      await page.goto(`${origin}/${name}.html`);
      assert.equal(await page.locator(".atlas-tools").count(), 0, `${name} stays native`);
      assert.equal(await page.locator(".next-page").isVisible(), true);
    }
    assert.deepEqual(errors, []);
    await context.close();
  });
});
