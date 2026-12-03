import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { chromium } from "playwright";

const browser = await chromium.launch({ headless: true, executablePath: process.env.READER_CHROME || undefined });
const page = await browser.newPage();
const requests = [];
let delayTypes = false, releaseTypes, typesStarted;
const typesGate = new Promise((resolve) => { releaseTypes = resolve; });
const typesSeen = new Promise((resolve) => { typesStarted = resolve; });
let releaseSlow, slowStarted;
const slowGate = new Promise((resolve) => { releaseSlow = resolve; });
const slowSeen = new Promise((resolve) => { slowStarted = resolve; });
const item = { id: "1", locale: "en", title: "Quiet story", excerpt: "", canonical_url: "http://127.0.0.1:18080/en/story", published_at: "" };
try {
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.hostname === "reader.test") {
      const name = url.pathname === "/" ? "index.html" : url.pathname.slice(1);
      return route.fulfill({ body: await readFile(`public/${name}`), contentType: name.endsWith(".css") ? "text/css" : name.endsWith(".js") ? "text/javascript" : "text/html" });
    }
    requests.push(url);
    const endpoint = url.pathname.split("/").pop();
    const locale = url.searchParams.get("locale");
    let data;
    if (endpoint === "locales") data = { default_locale: "en", locales: ["en", "ar"] };
    else if (endpoint === "site") data = { site_title: "Reader", tagline: "Stories" };
    else if (endpoint === "navigation") data = { items: [] };
    else if (endpoint === "types") {
      if (delayTypes && locale === "ar") { typesStarted(); await typesGate; }
      data = { items: locale === "en" ? [{ selector: "site/docs", label: "Docs" }] : [] };
    }
    else if (endpoint === "resolve") { const ar = url.searchParams.get("path") === "/ar/story"; data = { ...item, locale: ar ? "ar" : "en", title: ar ? "قصة هادئة" : item.title, body: { format: "pressprout.public-blocks", version: 1, blocks: [{type:"paragraph", paragraphs:[[{text:"<script>unsafe</script>", href:"javascript:alert(1)"}]]}], incomplete: true }, fields: {}, translations: ar ? [] : [{locale:"ar",url:"http://127.0.0.1:18080/ar/story"}], posts_page: false }; }
    else if (endpoint === "search") {
      if (url.searchParams.get("q") === "slow") { slowStarted(); await slowGate; }
      data = url.searchParams.get("q") === "new" ? { items: [] } : url.searchParams.has("after") ? { items: [item] } : { items: [], next_cursor: "next" };
    }
    else data = { items: [item] };
    try { await route.fulfill({ status: 200, contentType: "application/json", headers: { "access-control-allow-origin": "*" }, body: JSON.stringify(data) }); } catch { /* an obsolete request may already be aborted */ }
  });
  await page.goto("http://reader.test/");
  await page.getByRole("heading", { name: "Latest stories" }).waitFor();
  if (process.env.READER_SCREENSHOTS) await page.screenshot({path: `${process.env.READER_SCREENSHOTS}/vue-desktop.png`, fullPage:true});
  await page.getByLabel("Search stories").fill("quiet words");
  await page.getByLabel("Story type").selectOption("site/docs");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page.getByRole("button", { name: /More stories/ }).click();
  await page.getByRole("button", { name: "Quiet story" }).click();
  await page.getByRole("heading", { name: "Quiet story" }).waitFor();
  assert.equal(await page.locator(".article-body script").count(), 0);
  assert.equal(await page.locator(".article-body a").count(), 0);
  await page.getByRole("button", {name:"AR", exact:true}).click();
  await page.getByRole("heading", {name:"قصة هادئة"}).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("path"), "/ar/story");
  await page.goBack();
  await page.getByRole("heading", { name: "Quiet story" }).waitFor();
  await page.getByRole("button", { name: /Back to search results/ }).click();
  await page.getByRole("button", { name: /More stories/ }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("q"), "quiet words");
  assert.ok(requests.some((u) => u.pathname.endsWith("/search") && u.searchParams.get("after") === "next" && u.searchParams.get("q") === "quiet words" && u.searchParams.get("type") === "site/docs"));
  await page.getByLabel("Language").selectOption("ar");
  await page.getByLabel("البحث عن المقالات").waitFor();
  assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
  if (process.env.READER_SCREENSHOTS) { await page.setViewportSize({width:390,height:844}); await page.screenshot({path: `${process.env.READER_SCREENSHOTS}/vue-mobile-ar.png`, fullPage:true}); }
  assert.equal(new URL(page.url()).searchParams.get("q"), "quiet words");
  assert.equal(new URL(page.url()).searchParams.has("type"), false);
  await page.goBack();
  await page.getByLabel("Story type").waitFor();
  assert.equal(await page.getByLabel("Story type").inputValue(), "site/docs");
  await page.getByLabel("Search stories").fill("slow");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await slowSeen;
  await page.getByLabel("Search stories").fill("new");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page.getByText("No stories match your search.").waitFor();
  releaseSlow();
  await page.waitForTimeout(200);
  assert.equal(await page.getByText("No stories match your search.").count(), 1);
  delayTypes = true;
  await page.getByLabel("Language").selectOption("ar");
  await typesSeen;
  await page.goBack();
  await page.waitForFunction(() => new URL(location.href).searchParams.get("q") === "slow");
  releaseTypes();
  await page.waitForTimeout(200);
  assert.equal(new URL(page.url()).searchParams.get("q"), "slow");
  assert.equal(new URL(page.url()).searchParams.get("locale"), "en");
  console.log("PASS search pagination, detail/back, locale, history and stale requests");
} finally { await browser.close(); }
