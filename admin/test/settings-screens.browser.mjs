import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// The Settings screens against a mocked API: General (site address, languages, per-language site
// title and tagline, validation, save, conflict review), Discussion (visitor comment limits),
// the Settings and Tools menu entries for operators and editors, Ukrainian and Polish, and phone width.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://settings.localhost";
const toolsEntries = ["Import", "Export", "Redirects", "404 report", "Backups", "Diagnostics"];
const settingsEntries = ["General settings", "Reading settings", "Discussion settings", "Site options"];

async function openDesk(browser, {operator = true, language, viewport = {width:1280, height:900}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const state = {
    reading: {version:3, default_locale:"en", posts_per_page:20, feed_items:20, feed_content:"links",
      locales:[{locale:"en", site_title:"Garden Commons"}, {locale:"uk", content_id:"70000000-0000-4000-8000-000000000001"}]},
    discussion: {version:0, client_limit:5, site_limit:120},
  };
  const writes = [];
  const context = await browser.newContext({locale:"en-US", viewport});
  if (language) await context.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    const reply = (json, status = 200, headers = {}) => route.fulfill({status, json, headers});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      '<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    if (path === "/api/v1/session") return reply({username:operator ? "operator" : "editor", role:operator ? "admin" : "editor", can_edit:true,
      can_publish:operator, can_operate:operator, can_moderate_discussion:true, public_origin:"https://public.example"});
    if (path === "/api/v1/types") return reply({items:[{type_id:"70000000-0000-4000-8000-000000000090", key:"post", label:"Post"}]});
    for (const [name, resource] of [["reading", "/api/v1/site/reading"], ["discussion", "/api/v1/site/discussion"]]) {
      if (path !== resource) continue;
      if (method === "GET") return reply(state[name], 200, {ETag:`"${state[name].version}"`});
      const body = request.postDataJSON();
      writes.push({path, tag:request.headers()["if-match"], body});
      if (request.headers()["if-match"] !== `"${state[name].version}"`) return reply({title:"Changed."}, 409);
      if (name === "discussion") state.discussion = {version:state.discussion.version + 1, ...body};
      else {
        const prior = new Map(state.reading.locales.map(entry => [entry.locale, entry]));
        state.reading = {...state.reading, version:state.reading.version + 1, default_locale:body.default_locale,
          locales:body.locales.map(entry => {
            const before = prior.get(entry.locale) ?? {};
            const next = {...before, ...entry};
            for (const key of ["site_title", "tagline"]) if (next[key] === "") delete next[key];
            if (!("content_id" in entry)) delete next.content_id;
            return next;
          })};
      }
      return reply(state[name], 200, {ETag:`"${state[name].version}"`});
    }
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  return {page, state, writes, context};
}

const overflows = page => page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);

test("General settings edit each language's title and tagline and reconcile a conflict", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, writes} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/general");
    await page.getByRole("heading", {name:"General settings", exact:true}).waitFor();
    for (const name of [...settingsEntries, ...toolsEntries]) assert.equal(await menuEntry(page, name).count(), 1, name);
    assert.equal(await page.getByRole("link", {name:"https://public.example"}).getAttribute("href"), "https://public.example");
    await page.getByText("en (default)", {exact:true}).waitFor();
    assert.equal(await page.getByRole("link", {name:"Add languages and choose the default in Reading settings."}).getAttribute("href"), "/admin/settings/reading");
    const english = page.getByRole("group", {name:"Site profile for en", exact:true});
    const ukrainian = page.getByRole("group", {name:"Site profile for uk", exact:true});
    assert.equal(await english.getByLabel("Site title", {exact:true}).inputValue(), "Garden Commons");
    const save = page.getByRole("button", {name:"Save changes", exact:true});
    assert.equal(await save.isDisabled(), true);
    const title = "🌿".repeat(120);
    await ukrainian.getByLabel("Site title", {exact:true}).fill(title + "🌿");
    await ukrainian.getByRole("status").filter({hasText:"Enter up to 120 characters."}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await ukrainian.getByLabel("Site title", {exact:true}).fill(title);
    await ukrainian.getByLabel("Tagline", {exact:true}).fill("   ");
    assert.equal(await save.isDisabled(), true);
    await ukrainian.getByRole("status").filter({hasText:"Enter text on one line or leave this field empty."}).waitFor();
    await ukrainian.getByLabel("Tagline", {exact:true}).fill("Ростемо разом");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1), {path:"/api/v1/site/reading", tag:'"3"', body:{default_locale:"en", locales:[
      {locale:"en"}, {locale:"uk", content_id:"70000000-0000-4000-8000-000000000001", site_title:title, tagline:"Ростемо разом"}]}});
    assert.equal(state.reading.posts_per_page, 20, "General never sends Reading's fields");

    // Someone renames the English edition meanwhile; keeping my edit rebases it on the new title.
    state.reading = {...state.reading, version:9, locales:state.reading.locales.map(entry => entry.locale === "en" ? {...entry, site_title:"Saved elsewhere"} : entry)};
    await ukrainian.getByLabel("Tagline", {exact:true}).fill("");
    await save.click();
    await page.getByRole("alert").filter({hasText:"These settings changed elsewhere. Your edits are still here."}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("button", {name:"Review saved settings", exact:true}).click();
    await page.getByRole("heading", {name:"Latest saved settings"}).waitFor();
    await page.getByText("Saved elsewhere", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Keep my changes", exact:true}).click();
    assert.equal(await english.getByLabel("Site title", {exact:true}).inputValue(), "Saved elsewhere");
    assert.equal(await ukrainian.getByLabel("Tagline", {exact:true}).inputValue(), "");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1).body.locales, [{locale:"en"}, {locale:"uk", content_id:"70000000-0000-4000-8000-000000000001", tagline:""}]);
    assert.equal(writes.at(-1).tag, '"9"');
    assert.equal(state.reading.locales[1].tagline, undefined);

    await page.getByRole("combobox", {name:"Interface language"}).selectOption("uk");
    await page.getByRole("heading", {name:"Загальні налаштування", exact:true}).waitFor();
    await page.getByRole("group", {name:"Профіль сайту для uk", exact:true}).getByLabel("Назва сайту", {exact:true}).waitFor();
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "General settings fit a phone");
  } finally { await browser.close(); }
});

test("Discussion settings validate and save the visitor comment limits", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, writes} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/general");
    await page.getByRole("heading", {name:"General settings", exact:true}).waitFor();
    await openMenuEntry(page, "Discussion settings");
    await page.getByRole("heading", {name:"Discussion settings", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/settings/discussion");
    const client = page.getByLabel("Comments per visitor group", {exact:true});
    const site = page.getByLabel("Comments across the site", {exact:true});
    const save = page.getByRole("button", {name:"Save changes", exact:true});
    assert.equal(await client.inputValue(), "5");
    assert.equal(await site.inputValue(), "120");
    await client.fill("0");
    await page.getByRole("status").filter({hasText:"Enter a whole number from 1 to 255."}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await client.fill("8");
    await site.fill("7");
    await page.getByRole("status").filter({hasText:"Enter a whole number from the group limit up to 100,000."}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await site.fill("180");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1), {path:"/api/v1/site/discussion", tag:'"0"', body:{client_limit:8, site_limit:180}});

    state.discussion = {version:4, client_limit:9, site_limit:200};
    await client.fill("10");
    await save.click();
    await page.getByRole("alert").filter({hasText:"These settings changed elsewhere."}).waitFor();
    await page.getByRole("button", {name:"Review saved settings", exact:true}).click();
    await page.getByText("Comments per group: 9 · across the site: 200", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Use saved settings", exact:true}).click();
    assert.equal(await client.inputValue(), "9");
    assert.equal(await site.inputValue(), "200");
    assert.equal(await save.isDisabled(), true);
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "Discussion settings fit a phone");
  } finally { await browser.close(); }
});

test("Settings and tools stay out of an editor's desk and speak Polish", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const editor = await openDesk(browser, {operator:false});
    await editor.page.goto(origin + "/admin/");
    await editor.page.locator("nav.rc-admin-menu").waitFor();
    for (const name of [...settingsEntries, ...toolsEntries]) assert.equal(await menuEntry(editor.page, name).count(), 0, name);
    await editor.page.goto(origin + "/admin/settings/discussion");
    await editor.page.getByRole("heading", {name:"This screen is not available"}).waitFor();
    assert.equal(editor.writes.length, 0);
    await editor.context.close();

    const polish = await openDesk(browser, {language:"pl"});
    await polish.page.goto(origin + "/admin/settings/discussion");
    await polish.page.getByRole("heading", {name:"Ustawienia dyskusji", exact:true}).waitFor();
    await polish.page.getByRole("button", {name:"Zapisz zmiany", exact:true}).waitFor();
    for (const name of ["Ustawienia ogólne", "Ustawienia dyskusji", "Import", "Eksport", "Przekierowania", "Raport błędów 404", "Kopie zapasowe"]) {
      assert.equal(await menuEntry(polish.page, name).count(), 1, name);
    }
  } finally { await browser.close(); }
});
