import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// Trusted admin extensions in the desk menu: an extension that declares a section gets a top-level
// section of its own with its views in declared order, one without a section stays under Tools,
// a disabled package shows neither, and every extension view renders in the core page frame.
const root = fileURLToPath(new URL("../", import.meta.url));
const site = "31000000-0000-4000-8000-000000000001", actor = "31000000-0000-4000-8000-000000000002";
const {outputFiles} = await build({
  absWorkingDir: root,
  stdin: {
    contents: `
import {mountDesk} from "./src/sdk";
import type {AdminViewProps, ExtensionManifest} from "./src/sdk-public";
const owner = (ID: string) => ({ID, Version: "1.0.0", Digest: "a".repeat(64)});
const view = (id: string, en: string) => ({id, version: 1 as const, title: {en}, aggregates: [], commands: []});
function Body(props: AdminViewProps) { return <p>Body of {props.viewId}</p>; }
const manifest: ExtensionManifest = {api: "pressprout.admin", version: 1, extensions: [
  {owner: owner("example.stats"), widgets: [], views: [view("example.stats.summary", "Summary"), view("example.stats.followers", "Followers")],
    section: {title: {en: "Technical statistics", uk: "Технічна статистика"}, icon: "analytics", order: 76}},
  {owner: owner("example.tools"), widgets: [], views: [view("example.tools.probe", "Probe tool")]},
]};
await mountDesk(document.getElementById("pressprout-admin")!, {manifest,
  views: {"example.stats.summary": Body, "example.stats.followers": Body, "example.tools.probe": Body}});
`,
    resolveDir: root,
    loader: "tsx",
  },
  bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic",
});
const css = await readFile(new URL("../dist/admin.css", import.meta.url));

async function desk(t, {active}) {
  const origin = "http://extensions.localhost";
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  t.after(() => browser.close());
  const context = await browser.newContext({locale: "en-US", viewport: {width: 1280, height: 900}});
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await context.route(origin + "/**", async route => {
    const path = new URL(route.request().url()).pathname;
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType: "text/html",
      body: '<!doctype html><meta charset="utf-8"><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType: "text/javascript", body: outputFiles[0].text});
    if (path === "/admin.css") return route.fulfill({contentType: "text/css", body: css});
    if (path === "/api/v1/session") return route.fulfill({json: {username: "operator", role: "admin", site_id: site, user_id: actor,
      capabilities: ["content", "publish", "seo", "media", "menus", "taxonomy", "discussion", "forms", "themes", "analytics", "downloads", "users", "settings"],
      public_origin: "https://public.example"}});
    if (path === "/api/v1/modules/admin") return route.fulfill({json: {site_id: site, user_id: actor,
      modules: active.map(ID => ({package: {ID, Version: "1.0.0", Digest: "a".repeat(64)}, generation: "1", aggregates: [], commands: []}))}});
    return route.fulfill({json: {items: []}});
  });
  const sections = page.locator("nav.rc-admin-menu > .rc-admin-menu-list > .rc-admin-menu-section");
  const section = label => sections.filter({has: page.locator(":scope > .rc-admin-menu-top .rc-admin-menu-label", {hasText: label})});
  const labels = () => sections.locator(":scope > .rc-admin-menu-top .rc-admin-menu-label").allTextContents();
  const items = label => section(label).locator(":scope > .rc-admin-menu-sub li a").allTextContents();
  return {origin, page, errors, section, labels, items};
}

// The frame's padding and where the page title starts beside the menu, to compare an extension view
// with a core screen (whose title sits in a ScreenHeader row, so only its inline start is compared).
const frame = page => page.locator(".ps-screen > main.ps-main#main").evaluate(main => {
  const style = getComputedStyle(main), menu = document.querySelector("nav.rc-admin-menu").getBoundingClientRect();
  return {padding: [style.paddingTop, style.paddingInlineStart, style.paddingBottom],
    titleStart: Math.round(main.querySelector("h1").getBoundingClientRect().left - menu.right)};
});

test("a declared section lists the extension's views at the top level and the views get the core frame", {timeout: 60_000}, async t => {
  const {origin, page, errors, section, labels, items} = await desk(t, {active: ["example.stats", "example.tools"]});
  await page.goto(origin + "/admin/no-such-screen");
  // Extension entries follow the module catalog, which loads after the core menu.
  await section("Technical statistics").waitFor();
  const core = await frame(page);
  assert.notEqual(core.padding[0], "0px");
  const top = await labels();
  assert.equal(top[top.indexOf("Tools") + 1], "Technical statistics", `order 76 sits between Tools and Settings: ${top}`);
  assert.equal(top[top.indexOf("Technical statistics") + 1], "Settings", `${top}`);
  assert.deepEqual(await items("Technical statistics"), ["Summary", "Followers"], "views in declared order, labelled by title");
  const tools = await items("Tools");
  assert.ok(tools.includes("Probe tool"), `a view without a section stays in Tools: ${tools}`);
  assert.ok(!tools.includes("Summary") && !tools.includes("Followers"), `${tools}`);
  const icon = name => section(name).locator(":scope > .rc-admin-menu-top svg path").getAttribute("d");
  assert.equal(await icon("Technical statistics"), await icon("Analytics"), "the declared desk icon");

  // The section's link opens its first view, current in its own section, inside the core frame.
  await section("Technical statistics").locator(":scope > .rc-admin-menu-top").click();
  await page.waitForURL(origin + "/admin/extensions/example/stats/summary");
  const screen = page.locator('.ps-screen[data-screen="example.stats.summary"] > main.ps-main#main');
  await screen.getByRole("heading", {level: 1, name: "Summary"}).waitFor();
  await screen.getByText("Body of example.stats.summary").waitFor();
  assert.equal(await section("Technical statistics").getAttribute("class").then(value => value.includes("is-current")), true);
  assert.equal(await section("Technical statistics").locator('a[aria-current="page"]').textContent(), "Summary");
  assert.deepEqual(await frame(page), core, "same padding and heading position as a core screen");
  await section("Technical statistics").locator(":scope > .rc-admin-menu-sub a", {hasText: "Followers"}).click();
  await page.locator('.ps-screen[data-screen="example.stats.followers"] > main.ps-main').getByRole("heading", {name: "Followers"}).waitFor();
  assert.deepEqual(errors, []);
});

test("a disabled package keeps its section out of the menu and its view shows the framed fallback", {timeout: 60_000}, async t => {
  const {origin, page, errors, section, labels, items} = await desk(t, {active: ["example.tools"]});
  await page.goto(origin + "/admin/extensions/example/stats/summary");
  await page.locator(".ps-screen > main.ps-main#main").getByText("This extension view is unavailable.", {exact: false}).waitFor();
  await section("Tools").waitFor();
  await page.waitForFunction(() => [...document.querySelectorAll("nav.rc-admin-menu .rc-admin-menu-sub a")]
    .some(link => link.textContent === "Probe tool"));
  assert.ok(!(await labels()).includes("Technical statistics"), `${await labels()}`);
  assert.ok((await items("Tools")).includes("Probe tool"));
  assert.deepEqual(errors, []);
});

test("a bookmarked extension retries the installed catalog in place", {timeout: 60_000}, async t => {
  const {origin, page, errors, section} = await desk(t, {active: ["example.stats"]});
  let release;
  const paused = new Promise(resolve => { release = resolve; });
  let attempts = 0;
  await page.route(origin + "/api/v1/modules/admin", async route => {
    if (++attempts > 1) return route.fallback();
    await paused;
    return route.fulfill({status: 503, json: {title: "Unavailable"}});
  });
  await page.goto(origin + "/admin/extensions/example/stats/summary");
  await page.getByText("Loading installed extensions…").waitFor();
  release();
  await page.getByText("Could not load installed extensions.").waitFor();
  await page.getByRole("button", {name: "Refresh extension availability"}).click();
  await section("Technical statistics").waitFor();
  await page.getByText("Body of example.stats.summary").waitFor();
  assert.equal(attempts, 2);
  assert.deepEqual(errors, []);
});
