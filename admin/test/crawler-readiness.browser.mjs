import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

const namespace = "features/seo/crawler-readiness-messages";
const origin = "http://readiness.localhost";
const publicOrigin = "https://public.example";
const enabled = {
  public_origin: publicOrigin, robots_url: publicOrigin + "/robots.txt", sitemap_url: publicOrigin + "/sitemap.xml",
  runtime: {public_content_api: true, public_api_path: "/_pressprout/api/v1", schema_url: publicOrigin + "/_pressprout/api/v1/openapi.json", llms_txt: true, llms_txt_url: publicOrigin + "/llms.txt", configured_routes: [
    {path: "/uk/Україна", html_url: publicOrigin + "/uk/%D0%A3%D0%BA%D1%80%D0%B0%D1%97%D0%BD%D0%B0", markdown_url: publicOrigin + "/_pressprout/api/v1/content/resolve?format=markdown&path=%2Fuk%2F%25D0%25A3%25D0%25BA%25D1%2580%25D0%25B0%25D1%2597%25D0%25BD%25D0%25B0"},
    {path: "/configured-but-unavailable", html_url: publicOrigin + "/configured-but-unavailable", markdown_url: publicOrigin + "/_pressprout/api/v1/content/resolve?format=markdown&path=%2Fconfigured-but-unavailable"},
  ]},
};

test("crawler readiness reports configuration without probing or changing policy", {timeout: 90000}, async t => {
  const root = fileURLToPath(new URL("../", import.meta.url));
  const {outputFiles} = await build({absWorkingDir: root, entryPoints: ["src/main.tsx", "styles/desk.scss"],
    plugins: [deskSassPlugin()], bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic", outdir: "readiness-browser", external: ["/admin/*"]});
  const javascript = outputFiles.find(file => file.path.endsWith("main.js")).text;
  const css = outputFiles.find(file => file.path.endsWith("desk.css")).text;
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  t.after(() => browser.close());
  const errors = [], requests = [], writes = [];
  let runtimeStatus = 200, seoStatus = 200, operator = true, report = enabled;
  let delayRuntime, delaySEO;
  async function open(locale = "en", width = 1400) {
    const context = await browser.newContext({locale, viewport: {width, height: 1000}});
    await context.route("**/*", async route => {
      const request = route.request(), url = new URL(request.url());
      requests.push(url.href);
      if (request.method() !== "GET") writes.push(request.method() + " " + url.pathname);
      assert.equal(url.origin, origin, "the screen must not probe the public origin");
      if (/^\/admin\/[^.]*$/.test(url.pathname)) return route.fulfill({contentType: "text/html", body: '<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname === "/bundle.js") return route.fulfill({contentType: "text/javascript", body: javascript});
      if (url.pathname === "/api/v1/session") return route.fulfill({json: {username: "operator", role: operator ? "admin" : "editor", capabilities:[...(operator ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : []),...(!operator ? ["content"] : [])],  public_origin: publicOrigin}});
      if (url.pathname === "/api/v1/site/crawler-readiness") {
        if (delayRuntime) await delayRuntime;
        return route.fulfill({status: runtimeStatus, json: runtimeStatus === 200 ? report : {title: "Runtime unavailable"}});
      }
      if (url.pathname === "/api/v1/site/seo") {
        if (delaySEO) await delaySEO;
        return route.fulfill({status: seoStatus, json: seoStatus === 200 ? {version: 1, settings: {robots_txt: "User-agent: *\nDisallow: /private"}} : {title: "SEO unavailable"}});
      }
      return route.fulfill({json: {items: [], layouts: []}});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(7000);
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(origin + "/admin/seo/crawler-readiness");
    const catalog = locale === "en" ? null : JSON.parse(await readFile(new URL(`../src/locales/${locale}.json`, import.meta.url), "utf8"));
    const text = key => catalog?.[namespace][key] ?? key;
    if (operator) await page.getByRole("heading", {name: text("Crawler readiness"), exact: true}).waitFor();
    return {page, context, text};
  }

  await t.test("enabled runtime, configured routes, native links and keyboard", async () => {
    const {page, context} = await open();
    await page.getByText("Custom robots rules", {exact: true}).waitFor();
    assert.equal(await page.getByText("Enabled", {exact: true}).count(), 2);
    assert.ok(await page.getByText("/configured-but-unavailable", {exact: true}).isVisible());
    const markdown = page.getByRole("link", {name: "Markdown", exact: true}).first();
    assert.equal(await markdown.getAttribute("href"), enabled.runtime.configured_routes[0].markdown_url);
    assert.match(await markdown.getAttribute("rel"), /noopener/);
    assert.equal(await markdown.getAttribute("target"), "_blank");
    await markdown.focus();
    assert.equal(await markdown.evaluate(node => node === document.activeElement), true);
    assert.equal(await page.getByRole("button", {name: /Save/}).count(), 0);
    assert.ok(requests.every(url => new URL(url).origin === origin));
    await context.close();
  });

  await t.test("unknown and disabled are distinct without enabled links", async () => {
    for (const runtime of [null, {public_content_api: false, public_api_path: "/_pressprout/api/v1", llms_txt: false, configured_routes: []}]) {
      report = {...enabled, runtime};
      const {page, context} = await open();
      await page.getByText(runtime ? "Disabled" : "Not reported", {exact: true}).first().waitFor();
      assert.equal(await page.getByText(runtime ? "Disabled" : "Not reported", {exact: true}).count(), 2);
      assert.equal(await page.getByRole("link", {name: "OpenAPI", exact: true}).count(), 0);
      assert.equal(await page.getByRole("link", {name: "llms.txt", exact: true}).count(), 0);
      await context.close();
    }
    report = enabled;
  });

  await t.test("independent errors, loading and retries", async () => {
    seoStatus = 503;
    let release;
    delaySEO = new Promise(resolve => {release = resolve;});
    let state = await open();
    await state.page.getByText("Enabled", {exact: true}).first().waitFor();
    assert.ok(await state.page.getByText("Loading SEO settings…", {exact: true}).isVisible());
    release(); delaySEO = undefined;
    await state.page.getByText("Could not load SEO settings.", {exact: false}).waitFor();
    seoStatus = 200;
    await state.page.getByRole("button", {name: "Retry", exact: true}).click();
    await state.page.getByText("Custom robots rules", {exact: true}).waitFor();
    await state.context.close();
    runtimeStatus = 503;
    state = await open();
    await state.page.getByText("Custom robots rules", {exact: true}).waitFor();
    await state.page.getByText("Could not load server configuration.", {exact: false}).waitFor();
    runtimeStatus = 200;
    await state.page.getByRole("button", {name: "Retry", exact: true}).click();
    await state.page.getByText("Enabled", {exact: true}).first().waitFor();
    await state.context.close();
    delayRuntime = new Promise(resolve => {release = resolve;});
    state = await open();
    await state.page.getByText("Custom robots rules", {exact: true}).waitFor();
    assert.ok(await state.page.getByText("Loading server configuration…", {exact: true}).isVisible());
    release(); delayRuntime = undefined;
    await state.page.getByText("Enabled", {exact: true}).first().waitFor();
    await state.context.close();
  });

  await t.test("all supplied RTL languages and Ukrainian fit mobile", async () => {
    for (const locale of ["uk", "ar", "fa", "he"]) {
      const {page, context, text} = await open(locale, 390);
      await page.getByText(text("Enabled"), {exact: true}).first().waitFor();
      assert.equal(await page.locator("html").getAttribute("dir"), locale === "uk" ? "ltr" : "rtl");
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
      if (process.env.PRESSPROUT_CRAWLER_SCREENSHOT && locale === "ar") await page.screenshot({path: process.env.PRESSPROUT_CRAWLER_SCREENSHOT.replace(/\.png$/, "-ar.png"), fullPage: true});
      await context.close();
    }
    if (process.env.PRESSPROUT_CRAWLER_SCREENSHOT) {
      const {page, context} = await open();
      await page.getByText("Enabled", {exact: true}).first().waitFor();
      await page.screenshot({path: process.env.PRESSPROUT_CRAWLER_SCREENSHOT, fullPage: true});
      await context.close();
    }
  });

  await t.test("nonoperators cannot open the route or request its data", async () => {
    operator = false;
    const before = requests.filter(url => url.endsWith("/site/crawler-readiness")).length;
    const {page, context} = await open();
    await page.getByRole("heading", {name: "Crawler readiness", exact: true}).waitFor({state: "hidden"});
    assert.equal(requests.filter(url => url.endsWith("/site/crawler-readiness")).length, before);
    await context.close();
  });
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
});
