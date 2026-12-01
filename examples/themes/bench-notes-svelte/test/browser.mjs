import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile, readdir} from "node:fs/promises";
import {join} from "node:path";
import {createServer} from "node:http";
import {chromium} from "playwright";

const directory = process.env.PRESSPROUT_BENCH_NOTES_FIXTURES;
if (!directory) throw new Error("Export TestBenchNotesSvelteExample fixtures first; see README.");
const assets = JSON.parse(await readFile(join(directory, "assets.json"), "utf8"));
const pages = new Set((await readdir(directory)).filter(name => name.endsWith(".html")).map(name => `/${name}`));

test("Bench Notes native sheets and Svelte batch planner", async t => {
  const server = createServer(async (request, response) => {
    const path = new URL(request.url, "http://fixture.test").pathname;
    if (Object.hasOwn(assets, path)) {
      response.setHeader("content-type", path.endsWith("/batch-planner") ? "text/javascript" : "text/css");
      return response.end(assets[path]);
    }
    if (!pages.has(path)) {response.writeHead(404); return response.end();}
    response.setHeader("content-type", "text/html; charset=utf-8");
    response.end(await readFile(join(directory, path.slice(1))));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel: "chrome", headless: true});
  t.after(async () => {await browser.close(); await new Promise(resolve => server.close(resolve));});
  const quantities = page => page.locator(".planned-materials dd bdi:first-child").allTextContents();

  await t.test("no-JavaScript published table, article, native languages and navigation", async () => {
    const context = await browser.newContext({javaScriptEnabled: false});
    const page = await context.newPage();
    await page.goto(`${origin}/en.html`);
    assert.match(await page.locator("h1").textContent(), /stitched pocket notebook/);
    assert.match(await page.locator(".article-body").textContent(), /reclaimed paper/);
    assert.equal(await page.locator(".published-materials tbody tr").count(), 3);
    assert.match(await page.locator(".published-materials").textContent(), /7.5/);
    assert.match(await page.locator(".base-batch").textContent(), /12/);
    assert.equal(await page.locator(".batch-planner").count(), 0);
    assert.equal(await page.locator('.language-choices a[hreflang="uk"]').getAttribute("href"), "/uk/notebook");
    assert.equal(await page.locator('.language-choices a[hreflang="fr"]').count(), 0);
    assert.match(await page.locator(".language-choices").textContent(), /Edition unavailable/);
    await page.keyboard.press("Tab");
    assert.equal(await page.locator(".skip-link").evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("main").evaluate(node => node === document.activeElement), true);
    assert.equal(await page.locator(".site-navigation a").count(), 2);
    await context.close();
  });

  await t.test("exact local estimates, invalid input, reset and unchanged published values", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [], requests = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("request", request => requests.push(request.url()));
    await page.goto(`${origin}/en.html`);
    const input = page.getByRole("textbox", {name: "Pieces to make"});
    await input.waitFor();
    const published = await page.locator(".published-materials").textContent();
    const article = await page.locator(".article-body").textContent();
    assert.equal(await input.inputValue(), "12");
    assert.deepEqual(await quantities(page), ["120", "7.5", "12"]);
    await input.fill("24");
    await page.getByRole("status").filter({hasText: /Estimated batch size: 24\s*$/}).waitFor();
    assert.deepEqual(await quantities(page), ["240", "15", "24"]);
    assert.equal(await input.evaluate(node => node === document.activeElement), true);
    for (const value of ["", "0", "-1", "1.5", "01", "1e3", "1001"]) {
      await input.fill(value);
      await page.waitForFunction(() => document.querySelector("#bench-target").getAttribute("aria-invalid") === "true");
      assert.equal(await page.locator(".planned-materials").count(), 0);
      assert.match(await page.getByRole("status").textContent(), /Enter a whole number/);
    }
    await page.getByRole("button", {name: "Use original"}).focus();
    await page.keyboard.press("Enter");
    await page.getByRole("status").filter({hasText: /Estimated batch size: 12\s*$/}).waitFor();
    assert.equal(await input.inputValue(), "12");
    assert.deepEqual(await quantities(page), ["120", "7.5", "12"]);
    assert.equal(await page.getByRole("button", {name: "Use original"}).evaluate(node => node === document.activeElement), true);
    assert.equal(await page.locator(".published-materials").textContent(), published);
    assert.equal(await page.locator(".article-body").textContent(), article);
    assert.equal(requests.every(url => url.startsWith(origin)), true);
    assert.deepEqual(await context.cookies(), []);
    assert.equal(await page.evaluate(() => localStorage.length), 0);
    assert.deepEqual(errors, []);
    if (process.env.PRESSPROUT_BENCH_NOTES_SCREENSHOT) {
      await page.evaluate(() => {document.activeElement?.blur(); scrollTo(0, 0);});
      await page.screenshot({path: process.env.PRESSPROUT_BENCH_NOTES_SCREENSHOT, fullPage: true});
    }
    await context.close();
  });

  await t.test("partial/malformed source stays native; tiny positive estimates never become zero", async () => {
    const context = await browser.newContext();
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    for (const name of ["no-fields", "missing-base", "incomplete", "null", "wrong-kind", "malformed", "too-many"]) {
      await page.goto(`${origin}/${name}.html`);
      assert.equal(await page.locator(".batch-planner").count(), 0, name);
      assert.match(await page.locator(".article-body").textContent(), /reclaimed paper/);
      if (name !== "no-fields") assert.equal(await page.locator(".published-materials").isVisible(), true, `${name} published data hidden`);
    }
    await page.goto(`${origin}/tiny.html`);
    const input = page.getByRole("textbox", {name: "Pieces to make"});
    await input.waitFor();
    await input.fill("1");
    await page.getByRole("status").filter({hasText: /Estimated batch size: 1\s*$/}).waitFor();
    assert.deepEqual(await quantities(page), ["< 0.000001"]);
    assert.match(await page.locator(".published-materials").textContent(), /0.000001/);
    await page.goto(`${origin}/max-rows.html`);
    await page.locator(".batch-planner").waitFor();
    await page.locator("#bench-target").fill("1000");
    await page.getByRole("status").filter({hasText: /Estimated batch size: 1,000\s*$/}).waitFor();
    assert.equal((await quantities(page)).length, 32);
    assert.equal((await quantities(page)).every(value => value === "83.333333"), true);
    await page.goto(`${origin}/escaped.html`);
    await page.locator(".batch-planner").waitFor();
    assert.match(await page.locator(".planned-materials").textContent(), /<script>window.benchAttack/);
    assert.equal(await page.evaluate(() => window.benchAttack), undefined);
    assert.deepEqual(errors, []);
    await context.close();
  });

  await t.test("mobile Arabic, Ukrainian, CJK fallback and native discovery", async () => {
    const context = await browser.newContext({viewport: {width: 390, height: 844}, reducedMotion: "reduce"});
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    for (const locale of ["uk", "ar", "ja"]) {
      await page.goto(`${origin}/${locale}.html`);
      await page.locator(".batch-planner").waitFor();
      await page.locator("#bench-target").fill("24");
      await page.waitForFunction(() => document.querySelector("#bench-target").getAttribute("aria-invalid") === "false");
      if (locale === "ar") {
        assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
        if (process.env.PRESSPROUT_BENCH_NOTES_SCREENSHOT) await page.screenshot({path: process.env.PRESSPROUT_BENCH_NOTES_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
      }
      if (locale === "ja") assert.equal(await page.getByRole("heading", {name: "Plan a batch", exact: true}).count(), 1);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${locale} overflow`);
    }
    await page.locator('label[for="bench-target"]').evaluate(node => {node.textContent = "A deliberately long localized label for the number of pieces in your planned workshop batch";});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, "long label overflow");
    for (const name of ["archive", "search", "404"]) {
      await page.goto(`${origin}/${name}.html`);
      assert.equal(await page.locator("main h1").count(), 1);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true, `${name} overflow`);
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
