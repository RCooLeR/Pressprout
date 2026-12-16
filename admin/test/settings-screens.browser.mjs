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
const settingsEntries = ["General settings", "Reading settings", "Discussion settings", "Search settings", "Permalink settings", "Site options"];
const typeID = number => `70000000-0000-4000-8000-0000000000${number}`;

async function openDesk(browser, {operator = true, language, viewport = {width:1280, height:900}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const state = {
    reading: {version:3, default_locale:"en", posts_per_page:20, feed_items:20, feed_content:"links",
      locales:[{locale:"en", site_title:"Garden Commons"}, {locale:"uk", content_id:"70000000-0000-4000-8000-000000000001"}]},
    discussion: {version:0, client_limit:5, site_limit:120},
    general: {version:0, time_zone:"UTC", date_format:"Y-m-d", time_format:"H:i", week_start:1, admin_email:""},
    search: {version:0, mode:"runtime", profile_id:"", runtime_profile:{id:"a".repeat(64), model:"embeddinggemma:300m", dimensions:768},
      effective_mode:"hybrid", reason:"index_ready", indexes:[{locale:"en", ready:true}]},
    types: {
      [typeID(90)]: {version:2, settings:{plural_label:"Posts", menu_position:5}},
      [typeID(91)]: {version:0, settings:{}},
    },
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
    if (path === "/api/v1/session") return reply({username:operator ? "operator" : "editor", role:operator ? "admin" : "editor", capabilities:["content","discussion",...(operator ? ["publish"] : []),...(operator ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])],
         public_origin:"https://public.example",
      site_languages:{default:"en", locales:["en", "uk"]}});
    if (path === "/api/v1/types") return reply({items:[{type_id:typeID(90), namespace:"core", key:"post", label:"Post", settings:state.types[typeID(90)].settings},
      {type_id:typeID(91), namespace:"library", key:"book", label:"Book"}]});
    const typeSettings = path.match(/^\/api\/v1\/types\/([^/]+)\/settings$/);
    if (typeSettings && state.types[typeSettings[1]]) {
      const current = state.types[typeSettings[1]];
      if (method === "GET") return reply({type_id:typeSettings[1], ...current}, 200, {ETag:`"${current.version}"`});
      const body = request.postDataJSON();
      writes.push({path, tag:request.headers()["if-match"], body});
      if (body.archive_slug === "news") return reply({title:"An article already uses /en/news."}, 422);
      state.types[typeSettings[1]] = {version:current.version + 1, settings:body};
      return reply({type_id:typeSettings[1], ...state.types[typeSettings[1]]}, 200, {ETag:`"${current.version + 1}"`});
    }
    for (const [name, resource] of [["reading", "/api/v1/site/reading"], ["discussion", "/api/v1/site/discussion"], ["general", "/api/v1/site/general"], ["search", "/api/v1/site/search"]]) {
      if (path !== resource) continue;
      if (method === "GET") return reply(state[name], 200, {ETag:`"${state[name].version}"`});
      await state.beforeSave?.(name);
      const body = request.postDataJSON();
      writes.push({path, tag:request.headers()["if-match"], body});
      if (request.headers()["if-match"] !== `"${state[name].version}"`) return reply({title:"Changed."}, 409);
      if (name === "discussion") state.discussion = {version:state.discussion.version + 1, ...body};
      else if (name === "search") state.search = {...state.search, version:state.search.version + 1, ...body,
        effective_mode:body.mode === "keyword" ? "keyword" : "hybrid", reason:body.mode === "keyword" ? "keyword_only" : "index_ready"};
      else if (name === "general") state.general = {version:state.general.version + 1, ...body};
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

test("Search settings select only provisioned profiles, survive reload and reconcile stale saves", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, writes} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/search");
    await page.getByRole("heading", {name:"Search settings", exact:true}).waitFor();
    const mode = page.getByLabel("Search mode", {exact:true});
    const profile = page.getByLabel("Embedding profile", {exact:true});
    const save = page.getByRole("button", {name:"Save changes", exact:true});
    await page.getByText("The index is ready. Model failures and busy requests still use keyword results.", {exact:true}).waitFor();
    state.search = {...state.search, reason:"index_partial", indexes:[{locale:"en", ready:true}, {locale:"uk", ready:false}]};
    await page.reload();
    await page.getByText("Ranked search is available in some languages. Other languages use keyword search.", {exact:true}).waitFor();
    await page.getByText("en: Ready", {exact:true}).waitFor();
    await page.getByText("uk: Not ready", {exact:true}).waitFor();
    state.search = {...state.search, reason:"index_unavailable", effective_mode:"keyword", indexes:[{locale:"en", ready:false}]};
    await page.reload();
    await page.getByText("The vector index is unavailable. Readers receive keyword results.", {exact:true}).waitFor();
    assert.equal(await mode.inputValue(), "runtime");
    assert.equal(await profile.isDisabled(), true);
    assert.equal(await page.getByLabel(/origin|database|credential|DSN/i).count(), 0);
    await mode.selectOption("keyword");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1), {path:"/api/v1/site/search", tag:'"0"', body:{mode:"keyword", profile_id:""}});
    await page.reload();
    await mode.waitFor();
    assert.equal(await mode.inputValue(), "keyword");
    await mode.selectOption("hybrid");
    assert.equal(await profile.isDisabled(), false);
    assert.equal(await profile.locator("option").count(), 1);
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1).body, {mode:"hybrid", profile_id:"a".repeat(64)});
    state.search = {...state.search, version:3, mode:"runtime", profile_id:""};
    await mode.selectOption("keyword");
    await save.click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.", {exact:true}).waitFor();
    assert.equal(await mode.inputValue(), "keyword");
    await page.getByRole("button", {name:"Review saved settings", exact:true}).click();
    await page.getByRole("button", {name:"Keep my changes", exact:true}).click();
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.equal(writes.at(-1).tag, '"3"');
    state.search = {...state.search, mode:"hybrid", profile_id:"b".repeat(64), effective_mode:"keyword", reason:"profile_unavailable"};
    await page.reload();
    await page.getByText("The selected profile is no longer available. Choose the server's current profile or use keyword search.", {exact:true}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await profile.selectOption("a".repeat(64));
    assert.equal(await save.isDisabled(), false);
    await mode.selectOption("keyword");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    delete state.search.runtime_profile;
    state.search.reason="runtime_unavailable";
    await page.reload();
    await mode.waitFor();
    assert.equal(await mode.locator('option[value="hybrid"]').isDisabled(), true);
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "Search settings fit a phone");
  } finally { await browser.close(); }
});

test("Search settings use Ukrainian, Polish and Arabic labels on a phone", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    for (const [language, title, modeLabel] of [["uk", "Налаштування пошуку", "Режим пошуку"],
      ["pl", "Ustawienia wyszukiwania", "Tryb wyszukiwania"], ["ar", "إعدادات البحث", "وضع البحث"]]) {
      const {page, writes, context} = await openDesk(browser, {language, viewport:{width:390, height:844}});
      await page.goto(origin + "/admin/settings/search");
      await page.getByRole("heading", {name:title, exact:true}).waitFor();
      const mode = page.getByLabel(modeLabel, {exact:true});
      await mode.selectOption("keyword");
      await page.locator('main form button[type="submit"]').click();
      await page.waitForFunction(() => document.querySelector('main form button[type="submit"]')?.disabled);
      assert.deepEqual(writes.at(-1).body, {mode:"keyword", profile_id:""});
      assert.equal(await overflows(page), false, `${language} search settings fit a phone`);
      assert.equal(await page.getByText("Search settings", {exact:true}).count(), 0, `${language} does not fall back to English`);
      await context.close();
    }
  } finally { await browser.close(); }
});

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
    // Discussion settings come with the discussion capability editors hold.
    for (const name of [...settingsEntries, ...toolsEntries].filter(name => name !== "Discussion settings")) assert.equal(await menuEntry(editor.page, name).count(), 0, name);
    await editor.page.goto(origin + "/admin/settings/general");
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

test("General settings lock both saves and preserve a concurrent week start", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/general");
    const title = page.getByRole("group", {name:"Site profile for en", exact:true}).getByLabel("Site title", {exact:true});
    const zone = page.getByLabel("Timezone", {exact:true});
    const button = name => page.getByRole("button", {name, exact:true});
    const save = button("Save changes");
    await title.fill("New garden");
    await zone.selectOption("Europe/Kyiv");
    const locks = [];
    state.beforeSave = async name => locks.push([name, await title.isDisabled(), await zone.isDisabled()]);
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(locks, [["general", true, true], ["reading", true, true]]);
    delete state.beforeSave;
    assert.equal(await title.inputValue(), "New garden");
    assert.equal(state.reading.locales[0].site_title, "New garden");

    await page.getByLabel("Administration email address", {exact:true}).fill("garden@example.com");
    state.general = {...state.general, version:2, week_start:0};
    await save.click();
    await button("Review saved settings").click();
    await page.getByText("Week starts on: Sunday", {exact:true}).waitFor();
    await button("Keep my changes").click();
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.equal(state.general.week_start, 0);
    assert.equal(state.general.admin_email, "garden@example.com");
  } finally { await browser.close(); }
});

test("General settings save the time zone, date and time formats, week start and administration email", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, writes} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/general");
    await page.getByRole("heading", {name:"General settings", exact:true}).waitFor();
    const save = page.getByRole("button", {name:"Save changes", exact:true});
    const zone = page.getByLabel("Timezone", {exact:true});
    assert.equal(await zone.inputValue(), "UTC");
    await zone.selectOption("Europe/Kyiv");
    await page.getByText(/^Local time is \d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.$/).waitFor();
    const dates = page.getByRole("group", {name:"Date format", exact:true});
    await dates.getByRole("radio", {name:/j F Y/}).check();
    const times = page.getByRole("group", {name:"Time format", exact:true});
    await times.getByLabel("Custom time format", {exact:true}).fill("G \\h");
    await times.getByText(/^Preview: \d{1,2} h$/).waitFor();
    await times.getByLabel("Custom time format", {exact:true}).fill("--");
    await times.getByRole("status").filter({hasText:"Use at least one format letter"}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await times.getByLabel("Custom time format", {exact:true}).fill("G:i");
    await page.getByLabel("Week starts on", {exact:true}).selectOption({label:"Sunday"});
    await page.getByLabel("Administration email address", {exact:true}).fill("owner at example");
    await page.getByRole("status").filter({hasText:"Enter one address such as owner@example.com"}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByLabel("Administration email address", {exact:true}).fill(" owner@example.com ");
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    assert.deepEqual(writes.at(-1), {path:"/api/v1/site/general", tag:'"0"', body:{time_zone:"Europe/Kyiv", date_format:"j F Y", time_format:"G:i", week_start:0, admin_email:"owner@example.com"}});
    assert.equal(writes.filter(write => write.path === "/api/v1/site/reading").length, 0, "an unchanged profile is not sent");
    assert.equal(state.general.version, 1);
    assert.equal(await save.isDisabled(), true);
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "General settings fit a phone");
  } finally { await browser.close(); }
});

test("Permalinks edit each type's template, archive and slug and keep the other type settings", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, writes} = await openDesk(browser);
    await page.goto(origin + "/admin/settings/permalinks");
    await page.getByRole("heading", {name:"Permalink settings", exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Permalink settings").count(), 1);
    const posts = page.locator(".ps-permalinks-type").filter({has:page.getByRole("heading", {name:"Posts"})});
    const books = page.locator(".ps-permalinks-type").filter({has:page.getByRole("heading", {name:"Book"})});
    await posts.getByText("Readers find it at /_pressprout/en/archive/core/post · /_pressprout/uk/archive/core/post.", {exact:true}).waitFor();
    const save = page.getByRole("button", {name:"Save changes", exact:true});
    assert.equal(await save.isDisabled(), true);
    await posts.getByLabel("Archive slug", {exact:true}).fill("/news");
    await posts.getByRole("status").filter({hasText:"Use a path such as books or library/books"}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await posts.getByLabel("Archive slug", {exact:true}).fill("journal");
    // The default language has no prefix; Ukrainian adds its code.
    await posts.getByText("Readers find it at /journal · /uk/journal.", {exact:true}).waitFor();
    await posts.getByLabel("Permalink template", {exact:true}).fill("/{locale}/{base}/{year}/{slug}");
    await posts.getByText("Example: /journal/2026/sample · /uk/journal/2026/sample", {exact:true}).waitFor();
    await books.getByLabel("List this type's published articles on an archive page", {exact:true}).uncheck();
    assert.equal(await books.getByLabel("Archive slug", {exact:true}).isDisabled(), true);
    await save.click();
    await page.getByRole("status").filter({hasText:"Settings saved."}).waitFor();
    const postWrite = writes.find(write => write.path === `/api/v1/types/${typeID(90)}/settings`);
    assert.deepEqual(postWrite, {path:`/api/v1/types/${typeID(90)}/settings`, tag:'"2"', body:{plural_label:"Posts", menu_position:5,
      path_template:"/{locale}/{base}/{year}/{slug}", archive_slug:"journal"}});
    assert.deepEqual(writes.find(write => write.path === `/api/v1/types/${typeID(91)}/settings`).body, {archive_disabled:true});
    assert.equal(state.types[typeID(90)].version, 3);

    await posts.getByLabel("Archive slug", {exact:true}).fill("news");
    await save.click();
    await page.getByRole("alert").filter({hasText:"Could not save Posts."}).waitFor();
    await page.getByText("An article already uses /en/news.", {exact:false}).waitFor();
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "Permalinks fit a phone");
  } finally { await browser.close(); }
});

test("Form builder loads writable roots and preserves delivery on a title edit", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page} = await openDesk(browser);
    const form = {key:"contact", version:3, definition:{
      key:"contact", title:"Contact", locale:"en", type_id:typeID(90), field_ids:[typeID(12)], enabled:true,
      notification_action:{key:"notify-office", version:5},
    }};
    const updates = [];
    const reply = json => route => route.fulfill({json});
    await page.route(origin + "/api/v1/recaptcha/settings", reply({settings:{enabled:false, site_key:"", version:1}}));
    await page.route(origin + "/api/v1/forms", reply({items:[form]}));
    await page.route(origin + "/api/v1/types/" + typeID(90), reply({definition:{fields:[
      {id:typeID(12), key:"message", label:"Message", kind:"text"},
      {id:typeID(13), key:"child", label:"Nested", kind:"text", parent_id:typeID(14)},
    ]}}));
    await page.route(origin + "/api/v1/forms/contact", route => {
      updates.push(route.request().postDataJSON());
      return route.fulfill({json:form});
    });
    await page.goto(origin + "/admin/tools/forms");
    await page.getByLabel("Content type", {exact:true}).selectOption(typeID(90));
    const message = page.getByRole("checkbox", {name:/Message/});
    await message.waitFor();
    assert.equal(await page.getByRole("checkbox", {name:/Nested/}).count(), 0);
    await page.getByRole("button", {name:"Edit", exact:true}).click();
    assert.equal(await message.isChecked(), true);
    assert.equal(await page.getByLabel("Notification action").inputValue(), "keep");
    await page.getByLabel("Title", {exact:true}).fill("Contact the office");
    await page.getByRole("button", {name:"Save form", exact:true}).click();
    await page.getByText("Form saved.", {exact:true}).waitFor();
    assert.deepEqual(updates, [{expected_version:3, title:"Contact the office", locale:"en", type_id:typeID(90),
      field_ids:[typeID(12)], enabled:true, clear_notification:false}]);
  } finally { await browser.close(); }
});

test("Webhook edits preserve disabled status and refresh delivery references", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page} = await openDesk(browser);
    const id = typeID(70);
    const hook = {webhook_id:id, name:"Deploy", target_url:"https://example.com/hook", events:["content.published"], enabled:false, has_secret:true};
    const attempts = ["failed", "delivered"].map((outcome, i) => ({
      delivery_id:typeID(71 + i), job_id:typeID(75), event_name:"webhook.test", outcome,
      duration_ms:2, status_code:i ? 200 : 500, created_at:"2026-01-01T00:00:00Z",
    }));
    const updates = [];
    let removed = false;
    await page.route(origin + "/api/v1/webhooks**", route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (path === "/api/v1/webhooks") return route.fulfill({json:{items:removed ? [] : [hook]}});
      if (path === `/api/v1/webhooks/${id}/deliveries`) return route.fulfill({json:{items:attempts}});
      if (path === `/api/v1/webhooks/${id}/test` && request.method() === "POST") {
        attempts.push({...attempts[1], delivery_id:typeID(73), job_id:typeID(76)});
        return route.fulfill({status:202, json:{}});
      }
      if (path === `/api/v1/webhooks/${id}` && request.method() === "PUT") {
        updates.push(request.postDataJSON());
        Object.assign(hook, updates.at(-1));
        return route.fulfill({json:hook});
      }
      return route.abort();
    });
    const button = name => page.getByRole("button", {name, exact:true});
    await page.goto(origin + "/admin/tools/webhooks");
    await page.getByText("Enable the webhook before sending a test.").waitFor();
    assert.ok(await button("Send test: Deploy").isDisabled());
    await button("Deliveries: Deploy").click();
    const reference = page.getByText(typeID(75), {exact:true});
    await reference.nth(1).waitFor();
    await button("Edit: Deploy").click();
    await page.getByLabel("form.submitted").check();
    await button("Save changes").click();
    await page.getByText("Webhook updated.").waitFor();
    assert.deepEqual(updates[0], {name:hook.name, target_url:hook.target_url, events:["content.published","form.submitted"], enabled:false});
    await button("Enable: Deploy").click();
    await button("Send test: Deploy").click();
    await page.getByText("Test webhook enqueued.").waitFor();
    assert.deepEqual(updates[1], {...updates[0], enabled:true});
    await button("Refresh").click();
    await page.getByText(typeID(76), {exact:true}).waitFor();
    assert.equal(await reference.count(), 2);
    removed = true;
    await button("Refresh").click();
    await page.getByText("No outbound webhooks configured yet.").waitFor();
    await reference.first().waitFor({state:"hidden"});
  } finally { await browser.close(); }
});
