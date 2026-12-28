import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";

// Appearance → Menus against a mocked API: the menu selector, the add-items accordion (pages,
// posts, terms, custom links), drag and drop with depth, the keyboard moves, item settings,
// create, rename, display locations, delete, the conflict review, Manage locations, and the
// screen in Ukrainian and Polish at phone and desktop widths.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://menus.localhost";
const id = number => `71000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const types = [{type_id:id(901), key:"page", label:"Page"}, {type_id:id(902), key:"post", label:"Post"}, {type_id:id(903), key:"recipe", label:"Recipe"}];
const articles = [
  {content_id:id(1), title:"About the garden", type_id:id(901), locale:"en", published:true, date:5},
  {content_id:id(2), title:"Volunteer workdays", type_id:id(901), locale:"en", published:true, date:9},
  {content_id:id(3), title:"Seed library rules", type_id:id(901), locale:"en", published:false, date:7},
  {content_id:id(4), title:"Spring sowing", type_id:id(902), locale:"en", published:true, date:8},
];
const terms = [
  {term_id:id(11), kind:"category", locale:"en", label:"Growing", slug:"growing", count:3},
  {term_id:id(12), kind:"category", locale:"en", label:"Seeds", slug:"seeds", parent_id:id(11), count:0},
  {term_id:id(13), kind:"tag", locale:"en", label:"Heirloom", slug:"heirloom", count:1},
  {term_id:id(14), kind:"category", locale:"en", label:"Pears", slug:"pears", count:2, garden:"orchard"},
];

function navigationStore() {
  const menus = new Map([
    ["en/main", {locale:"en", key:"main", name:"Main menu", version:3, entries:[{label:"Home", url:"/"}, {label:"About", content_id:id(1)}, {label:"Contact", url:"/contact"}]}],
    ["en/links", {locale:"en", key:"links", name:"", version:1, entries:[{label:"Map", url:"#map"}]}],
    ["uk/main", {locale:"uk", key:"main", name:"Головне меню", version:1, entries:[{label:"Головна", url:"/uk/"}]}],
  ]);
  const assigned = new Map([["en/aside", "links"]]);
  // The active theme names footer (navigation_locations); primary keeps the desk's own name.
  const declared = [{location:"footer", label:"Footer links", templates:["page.html"]}, {location:"primary", templates:[]}];
  const locations = locale => {
    const rows = declared.map(row => ({...row, menu_key:assigned.get(`${locale}/${row.location}`) ?? "", declared:true}));
    for (const [key, menu] of assigned) {
      const [where, location] = key.split("/");
      if (where === locale && !declared.some(row => row.location === location)) rows.push({location, templates:[], menu_key:menu, declared:false});
    }
    rows.sort((a, b) => (a.location === "primary" ? -1 : b.location === "primary" ? 1 : a.declared === b.declared ? 0 : a.declared ? -1 : 1));
    return {locale, theme:{id:"garden", version:"1.0.0", digest:"a".repeat(64)}, locations:rows};
  };
  return {menus, assigned, locations};
}

async function openDesk(browser, {viewport = {width:1280, height:900}, language, styles = true, conflictOnce = false, gardens, account = {}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const store = navigationStore();
  const writes = [];
  const errors = [];
  let conflict = conflictOnce;
  const context = await browser.newContext({locale:"en-US", viewport});
  if (language) await context.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    const reply = (json, status = 200, headers = {}) => route.fulfill({status, json, headers});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      (styles ? '<link rel="stylesheet" href="/admin.css">' : "") + '<body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    const body = method === "PUT" ? request.postDataJSON() : undefined;
    if (method !== "GET") writes.push({method, path, body, ifMatch:request.headers()["if-match"], ...(url.searchParams.has("garden") ? {garden:url.searchParams.get("garden")} : {})});
    if (path === "/api/v1/session") return reply({...(gardens ? {gardens} : {}), site_languages:{default:"en", locales:["uk", "en"]}, username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin:"https://public.example", ...account});
    if (path === "/api/v1/types") return reply({items:types});
    // The reading settings belong to accounts with the settings right; the session has the languages.
    if (path === "/api/v1/site/reading") return reply({title:"This account cannot perform this action."}, 403);
    if (path === "/api/v1/content" && url.searchParams.has("page")) {
      const locale = url.searchParams.get("locale"), type = types.find(entry => entry.type_id === url.searchParams.get("type_id") || entry.key === url.searchParams.get("type_key"));
      const search = (url.searchParams.get("q") ?? "").toLowerCase();
      let items = articles.filter(article => article.locale === locale && article.type_id === type?.type_id && article.title.toLowerCase().includes(search));
      items = url.searchParams.get("orderby") === "title" ? items.sort((a, b) => a.title.localeCompare(b.title)) : items.sort((a, b) => b.date - a.date);
      const perPage = Number(url.searchParams.get("per_page")), page = Number(url.searchParams.get("page"));
      return reply({total:items.length, page, per_page:perPage, items:items.slice((page - 1) * perPage, page * perPage).map(article => ({
        content_id:article.content_id, title:article.title, type_id:article.type_id, ...(article.published ? {published_revision:1} : {})}))});
    }
    if (path === "/api/v1/content/summaries") {
      const ids = url.searchParams.get("ids").split(",");
      return reply({items:articles.filter(article => ids.includes(article.content_id)).map(({content_id, title, type_id, locale}) => ({content_id, title, type_id, locale}))});
    }
    if (path === "/api/v1/taxonomy/terms") {
      const garden = url.searchParams.get("garden") ?? "main";
      return reply({items:terms.filter(term => term.kind === url.searchParams.get("kind") && term.locale === url.searchParams.get("locale") && (term.garden ?? "main") === garden)});
    }
    const list = /^\/api\/v1\/navigation\/([^/]+)$/.exec(path);
    if (list) return reply({items:[...store.menus.values()].filter(menu => menu.locale === list[1]).sort((a, b) => a.key.localeCompare(b.key))
      .map(({key, name, version}) => ({key, name, version}))});
    const single = /^\/api\/v1\/navigation\/([^/]+)\/([^/]+)$/.exec(path);
    if (single) {
      const [, locale, key] = single;
      const current = store.menus.get(`${locale}/${key}`) ?? {locale, key, name:"", version:0, entries:[]};
      if (method === "GET") return reply(current, 200, {ETag:`"${current.version}"`});
      if (request.headers()["if-match"] !== `"${current.version}"`) return reply({title:"Stale", detail:"This version has changed. Reload it before saving again."}, 412);
      if (method === "DELETE") {
        store.menus.delete(`${locale}/${key}`);
        for (const [location, menu] of store.assigned) if (menu === key && location.startsWith(`${locale}/`)) store.assigned.delete(location);
        return route.fulfill({status:204});
      }
      if (conflict) {
        conflict = false;
        store.menus.set(`${locale}/${key}`, {...current, version:current.version + 1, entries:[...current.entries, {label:"Added elsewhere", url:"/elsewhere"}]});
        return reply({title:"Stale", detail:"This version has changed. Reload it before saving again."}, 412);
      }
      const updated = {...current, version:current.version + 1, entries:body.entries, name:body.name ?? current.name};
      store.menus.set(`${locale}/${key}`, updated);
      return reply(updated, 200, {ETag:`"${updated.version}"`});
    }
    const located = /^\/api\/v1\/navigation-locations\/([^/]+)$/.exec(path);
    if (located) {
      if (method === "PUT" && store.failAssignment) {
        store.failAssignment = false;
        return reply({title:"Unavailable", detail:"Try again later."}, 503);
      }
      if (method === "PUT") for (const {location, menu_key, expected_menu_key} of body.assignments) {
        const current = store.assigned.get(`${located[1]}/${location}`) ?? "";
        if (expected_menu_key !== current && menu_key !== current) return reply({title:"Location changed"}, 409);
        if (menu_key) store.assigned.set(`${located[1]}/${location}`, menu_key); else store.assigned.delete(`${located[1]}/${location}`);
      }
      return reply(store.locations(located[1]));
    }
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  page.on("pageerror", error => errors.push(error.message));
  return {page, store, writes, errors, context};
}

const structure = page => page.locator(".rc-sortable-tree-row").evaluateAll(rows => rows.map(row =>
  `${"-".repeat(Number(row.dataset.depth))}${row.querySelector(".ps-menus-item-label").textContent}`));
const bar = (page, label) => page.locator(".ps-menus-item-bar").filter({has:page.locator(".ps-menus-item-label", {hasText:new RegExp(`^${label}$`)})});
const settings = (page, label) => page.getByRole("button", {name:`${label}: item settings`, exact:true});
const saved = (page, text) => page.locator(".rc-notice-success").filter({hasText:text}).waitFor();

async function drag(page, label, target, {dx = 0, above = false} = {}) {
  const from = await bar(page, label).boundingBox();
  const to = await bar(page, target).boundingBox();
  const startX = from.x + 50, startY = from.y + from.height / 2;
  await page.mouse.move(startX, startY);
  await page.mouse.down();
  await page.mouse.move(startX, startY + (to.y > from.y ? 8 : -8), {steps:2});
  await page.mouse.move(startX + dx, above ? to.y + 4 : to.y + to.height - 4, {steps:6});
  await page.locator(".rc-sortable-tree-drop:not(.is-invalid)").waitFor();
  await page.mouse.up();
}

const garden = (number, key, name, locales) => ({garden_id:id(number), key, name, main:key === "main", address:key, full_address:key === "main" ? "/" : `/${key}`,
  segments_before_language:0, state:"active", effective_state:"active", all_types:true, languages:{default:locales[0], locales}});
const gardens = [garden(31, "main", "Main garden", ["en", "uk"]), garden(32, "orchard", "Orchard", ["en", "fr"])];

test("menus: the administrator of a garden edits its menus in its languages", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser, {gardens, account:{username:"gardener", role:"garden-admin", capabilities:["content", "publish", "menus", "media"],
      grants:[{role:"garden-admin", all_gardens:false, gardens:[id(32)], all_locales:true, all_types:true}]}});
    await page.goto(origin + "/admin/menus?menu=main");
    await bar(page, "Contact").waitFor();
    assert.equal(await page.getByText("This account cannot perform this action.").count(), 0);
    const languages = page.getByRole("navigation", {name:"Menu language", exact:true});
    assert.deepEqual(await languages.locator("bdi").allTextContents(), ["en", "fr"]);
    await page.getByLabel("Menu name", {exact:true}).fill("Orchard menu");
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await saved(page, /saved/i);
    assert.equal(writes.find(write => write.method === "PUT").body.name, "Orchard menu");
    assert.equal(writes.find(write => write.method === "PUT").garden, "orchard");
    await page.getByRole("link", {name:"Manage locations", exact:true}).click();
    await page.getByText("Footer links", {exact:true}).first().waitFor();
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("menus: a menu of another garden offers the categories of that garden", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser, {gardens});
    await page.goto(origin + "/admin/menus?garden=orchard&menu=main");
    await bar(page, "Contact").waitFor();
    const sources = page.getByRole("region", {name:"Add menu items", exact:true});
    await sources.getByRole("button", {name:"Categories", exact:true}).click();
    await sources.getByRole("checkbox", {name:"Pears", exact:true}).check();
    assert.equal(await sources.getByRole("checkbox", {name:"Growing", exact:true}).count(), 0);
    await sources.getByRole("button", {name:"Add to menu", exact:true}).click();
    // The new item knows its category, and the link to it stays in the garden.
    await settings(page, "Pears").click();
    assert.equal(await page.getByRole("link", {name:"Pears", exact:true}).getAttribute("href"), `/admin/taxonomies/category/${id(14)}?locale=en&garden=orchard`);
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await saved(page, /saved/i);
    assert.equal(writes.find(write => write.method === "PUT").body.entries.at(-1).term_id, id(14));
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("menus: select, add from every source, drag with depth, keyboard moves, settings and save", {timeout:120_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Menus");
    await page.getByRole("heading", {name:"Menus", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/menus");
    assert.equal(await menuEntry(page, "Menus").getAttribute("aria-current"), "page");
    assert.equal(await page.getByRole("link", {name:"Edit menus", exact:true}).getAttribute("aria-current"), "page");
    await bar(page, "Map").waitFor();
    assert.equal(await page.getByLabel("Select a menu to edit:", {exact:true}).inputValue(), "links", "the first saved menu opens");
    // The selector opens another menu through its own address.
    await page.getByLabel("Select a menu to edit:", {exact:true}).selectOption("main");
    await page.getByRole("button", {name:"Select", exact:true}).click();
    await page.waitForURL(/menu=main/);
    await bar(page, "Contact").waitFor();
    assert.deepEqual(await structure(page), ["Home", "About", "Contact"]);
    assert.equal(await page.getByLabel("Menu name", {exact:true}).inputValue(), "Main menu");
    assert.equal(await bar(page, "About").locator(".ps-menus-item-type").innerText(), "Page", "the linked article's type");

    // Pages: Most recent shows drafts with a mark; add two at once.
    const sources = page.getByRole("region", {name:"Add menu items", exact:true});
    const pages = sources.getByRole("tabpanel");
    await pages.getByRole("checkbox", {name:"Volunteer workdays", exact:true}).check();
    await pages.getByRole("checkbox", {name:"Seed library rules", exact:true}).check();
    assert.equal(await pages.locator(".ps-menus-draft").count(), 1);
    await pages.getByRole("button", {name:"Add to menu", exact:true}).click();
    assert.deepEqual(await structure(page), ["Home", "About", "Contact", "Volunteer workdays", "Seed library rules"]);
    // View all sorts by title; Search finds by words in the title.
    await sources.getByRole("tab", {name:"View all", exact:true}).click();
    // The tab loads its list after the click; the recent list has another title first.
    await pages.locator(".ps-menus-checklist li:first-child label").filter({hasText:"About the garden"}).waitFor();
    assert.deepEqual(await pages.locator(".ps-menus-checklist label").allInnerTexts(), ["About the garden", "Seed library rules", "Volunteer workdays"]);
    await sources.getByRole("tab", {name:"Search", exact:true}).click();
    await pages.getByRole("searchbox", {name:"Search Page", exact:true}).fill("seed");
    await pages.getByRole("button", {name:"Search", exact:true}).click();
    await pages.getByRole("checkbox", {name:"Seed library rules", exact:true}).waitFor();
    assert.equal(await pages.getByRole("checkbox").count(), 2, "one result and Select all");
    // Posts, then Categories (View all as a tree) and a custom link.
    await sources.getByRole("button", {name:"Post", exact:true}).click();
    await sources.getByRole("checkbox", {name:"Spring sowing", exact:true}).check();
    await sources.getByRole("button", {name:"Add to menu", exact:true}).click();
    await sources.getByRole("button", {name:"Categories", exact:true}).click();
    await sources.getByRole("checkbox", {name:"Growing", exact:true}).waitFor();
    assert.equal(await sources.getByRole("checkbox", {name:"Seeds", exact:true}).count(), 0, "Most used leaves out unused terms");
    await sources.getByRole("tab", {name:"View all", exact:true}).click();
    await sources.getByRole("checkbox", {name:"Seeds", exact:true}).waitFor();
    await sources.getByRole("checkbox", {name:"Growing", exact:true}).check();
    await sources.getByRole("button", {name:"Add to menu", exact:true}).click();
    await sources.getByRole("button", {name:"Custom links", exact:true}).click();
    await sources.getByLabel("URL", {exact:true}).fill("javascript:alert(1)");
    await sources.getByLabel("Link text", {exact:true}).fill("Help");
    await sources.getByRole("button", {name:"Add to menu", exact:true}).click();
    await sources.getByText("Use a site path such as /about, a section link such as #map, or an HTTPS address.", {exact:true}).waitFor();
    await sources.getByLabel("URL", {exact:true}).fill("/help");
    await sources.getByRole("button", {name:"Add to menu", exact:true}).click();
    assert.deepEqual(await structure(page), ["Home", "About", "Contact", "Volunteer workdays", "Seed library rules", "Spring sowing", "Growing", "Help"]);
    assert.equal(await bar(page, "Growing").locator(".ps-menus-item-type").innerText(), "Category");
    assert.equal(await bar(page, "Spring sowing").locator(".ps-menus-item-type").innerText(), "Post");

    // Drag: Contact to the top; Volunteer workdays under About, one level right; its sub items travel along.
    await drag(page, "Contact", "Home", {above:true});
    assert.deepEqual((await structure(page)).slice(0, 3), ["Contact", "Home", "About"]);
    await drag(page, "Volunteer workdays", "About", {dx:34});
    assert.deepEqual((await structure(page)).slice(0, 4), ["Contact", "Home", "About", "-Volunteer workdays"]);
    await drag(page, "Seed library rules", "Volunteer workdays", {dx:68});
    assert.deepEqual((await structure(page)).slice(0, 5), ["Contact", "Home", "About", "-Volunteer workdays", "--Seed library rules"]);
    await drag(page, "About", "Contact", {above:true});
    assert.deepEqual((await structure(page)).slice(0, 5), ["About", "-Volunteer workdays", "--Seed library rules", "Contact", "Home"]);
    // Escape cancels a drag.
    const box = await bar(page, "Home").boundingBox();
    await page.mouse.move(box.x + 50, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 50, box.y - 60, {steps:4});
    await page.keyboard.press("Escape");
    await page.mouse.up();
    assert.deepEqual((await structure(page)).slice(3, 5), ["Contact", "Home"]);

    // Keyboard moves from the item settings, announced, with focus kept on the move.
    await settings(page, "Help").click();
    const help = page.getByRole("group", {name:"Move Help", exact:true});
    await help.getByRole("button", {name:"Up one", exact:true}).click();
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), "Up one");
    await page.getByRole("status").filter({hasText:"Help moved up one."}).waitFor();
    await help.getByRole("button", {name:"Under Spring sowing", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Help is now a sub item of Spring sowing."}).waitFor();
    assert.equal(await bar(page, "Help").locator(".ps-menus-item-sub").innerText(), "sub item");
    await help.getByRole("button", {name:"Out from under Spring sowing", exact:true}).focus();
    await page.keyboard.press("Enter");
    await help.getByRole("button", {name:"To the top", exact:true}).click();
    assert.equal((await structure(page))[0], "Help");
    await help.getByRole("button", {name:"Down one", exact:true}).click();
    assert.deepEqual((await structure(page)).slice(0, 3), ["About", "-Volunteer workdays", "--Seed library rules"]);
    assert.equal((await structure(page))[3], "Help");

    // Settings: label, title attribute, new tab; Cancel reverts; invalid values block the save.
    const helpID = await bar(page, "Help").evaluate(element => element.closest("[data-menu-item]").dataset.menuItem);
    const helpSettings = page.locator(`[data-menu-item="${helpID}"] fieldset`);
    await helpSettings.getByLabel("Navigation label", {exact:true}).fill("Get help");
    await settings(page, "Get help").waitFor();
    await page.getByRole("button", {name:"Cancel", exact:true}).click();
    await settings(page, "Help").waitFor();
    assert.equal(await settings(page, "Help").evaluate(element => element === document.activeElement), true);
    await settings(page, "Help").click();
    await helpSettings.getByLabel("Navigation label", {exact:true}).fill("Get help");
    await helpSettings.getByLabel("Title attribute", {exact:true}).fill("Ask the volunteers");
    await helpSettings.getByLabel("Open link in a new tab", {exact:true}).check();
    await helpSettings.getByLabel("CSS classes (optional)", {exact:true}).fill("menu-cta a:hover");
    await helpSettings.getByLabel("URL", {exact:true}).fill("ftp://help");
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await page.getByText("Fix the marked fields before saving.", {exact:true}).waitFor();
    await helpSettings.getByText("Use CSS class names such as menu-cta, separated by spaces, up to 160 characters.", {exact:true}).waitFor();
    assert.equal(await helpSettings.getByLabel("URL", {exact:true}).evaluate(element => element === document.activeElement), true);
    await helpSettings.getByLabel("URL", {exact:true}).fill("/help");
    await helpSettings.getByLabel("CSS classes (optional)", {exact:true}).fill("  menu-cta   is-new ");
    // Remove a parent: its sub item moves up into its place.
    await settings(page, "Volunteer workdays").click();
    await page.locator(".ps-menus-item").filter({has:settings(page, "Volunteer workdays")}).getByRole("button", {name:"Remove", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Volunteer workdays removed."}).waitFor();
    assert.deepEqual((await structure(page)).slice(0, 2), ["About", "-Seed library rules"]);
    await auditExpandedLayout(page, "Menus edit screen with an open item");

    await page.getByLabel("Menu name", {exact:true}).fill("Main navigation");
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await saved(page, "Menu “Main navigation” saved.");
    const put = writes.find(write => write.method === "PUT" && write.path === "/api/v1/navigation/en/main");
    assert.equal(put.ifMatch, '"3"');
    assert.equal(put.body.name, "Main navigation");
    assert.deepEqual(put.body.entries.map(entry => entry.label), ["About", "Get help", "Contact", "Home", "Spring sowing", "Growing"]);
    assert.deepEqual(put.body.entries[0], {label:"About", content_id:id(1), children:[{label:"Seed library rules", content_id:id(3)}]});
    assert.deepEqual(put.body.entries[1], {label:"Get help", url:"/help", new_tab:true, title:"Ask the volunteers", class:"menu-cta is-new"});
    assert.deepEqual(put.body.entries[5], {label:"Growing", term_id:id(11)});
    assert.equal(store.menus.get("en/main").version, 4);
    assert.equal(await page.getByRole("button", {name:"Save menu", exact:true}).first().isDisabled(), true);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("menus: create with a location, conflicts, display locations, delete and Manage locations", {timeout:120_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes, errors} = await openDesk(browser, {conflictOnce:true});
    await page.goto(origin + "/admin/menus?locale=en&menu=main");
    await bar(page, "Home").waitFor();
    store.assigned.set("uk/footer", "main");
    const footer = page.getByRole("checkbox", {name:/^Footer links footer/});
    const retryAssignment = async key => {
      await page.getByText("The menu was saved, but its display locations could not be updated.", {exact:false}).waitFor();
      assert.equal(await footer.isChecked(), true);
      const version = store.menus.get(key).version;
      await page.getByRole("button", {name:"Retry display locations"}).first().click();
      await saved(page, "saved.");
      assert.equal(store.menus.get(key).version, version);
      assert.equal(store.assigned.get("uk/footer"), "main");
    };
    await footer.check();
    store.failAssignment = true;
    // A newer version on the server opens the review; keeping the edits saves over it.
    await settings(page, "Home").click();
    await page.getByLabel("Navigation label", {exact:true}).fill("Start");
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await page.getByRole("heading", {name:"This menu changed since you opened it.", exact:true}).waitFor();
    await page.getByText("Review the current menu", {exact:true}).click();
    await page.getByText("Added elsewhere", {exact:false}).waitFor();
    await page.getByRole("button", {name:"Keep my edits", exact:true}).click();
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await retryAssignment("en/main");
    assert.equal(store.assigned.get("en/footer"), "main");
    assert.equal(writes.filter(write => write.method === "PUT" && write.path.endsWith("/en/main")).at(-1).ifMatch, '"4"');
    assert.deepEqual(store.menus.get("en/main").entries.map(entry => entry.label), ["Start", "About", "Contact"]);

    // Create: the key follows the name until edited; a display location stays pending until the menu has items.
    await page.getByRole("link", {name:"create a new menu", exact:true}).click();
    await page.getByRole("heading", {name:"Create a new menu", exact:true}).waitFor();
    assert.equal(await page.getByRole("region", {name:"Add menu items", exact:true}).getByRole("button", {name:"Page", exact:true}).isDisabled(), true);
    await page.getByRole("button", {name:"Create menu", exact:true}).click();
    await page.getByText("Enter a menu name.", {exact:true}).waitFor();
    await page.getByLabel("Menu name", {exact:true}).fill("Links");
    assert.equal(await page.getByLabel("Menu key", {exact:true}).inputValue(), "links");
    await page.getByRole("button", {name:"Create menu", exact:true}).click();
    await page.getByText("A menu with this key already exists in this language.", {exact:true}).waitFor();
    await page.getByLabel("Menu name", {exact:true}).fill("Footer links");
    assert.equal(await page.getByLabel("Menu key", {exact:true}).inputValue(), "footer-links");
    await footer.check();
    await page.getByRole("button", {name:"Create menu", exact:true}).click();
    await saved(page, "Menu “Footer links” created.");
    await page.waitForURL(/menu=footer-links/);
    assert.deepEqual(writes.find(write => write.path === "/api/v1/navigation/en/footer-links").body, {entries:[], name:"Footer links"});
    assert.equal(writes.find(write => write.path === "/api/v1/navigation/en/footer-links").ifMatch, '"0"');
    assert.equal(store.assigned.get("en/footer"), "main");
    await page.getByText("This menu has no items yet.", {exact:false}).waitFor();
    assert.equal(await footer.isChecked(), true);
    assert.equal(await page.getByRole("button", {name:"Save menu"}).first().isDisabled(), true);
    const pages = page.getByRole("tabpanel");
    await pages.getByRole("checkbox", {name:"Volunteer workdays", exact:true}).check();
    await pages.getByRole("button", {name:"Add to menu", exact:true}).click();
    store.failAssignment = true;

    // Display locations from the menu settings: primary now shows this menu.
    await page.getByRole("checkbox", {name:"Primary menu primary", exact:true}).check();
    await page.getByRole("button", {name:"Save menu", exact:true}).first().click();
    await retryAssignment("en/footer-links");
    assert.equal(store.assigned.get("en/footer"), "footer-links");
    assert.equal(store.assigned.get("en/primary"), "footer-links");

    // Delete asks first, sends the version and frees the locations.
    await page.getByRole("button", {name:"Delete menu", exact:true}).click();
    await page.getByRole("button", {name:"Keep it", exact:true}).click();
    await page.getByRole("button", {name:"Delete menu", exact:true}).click();
    await page.locator(".ps-menus-confirm").getByRole("button", {name:"Delete menu", exact:true}).click();
    await saved(page, "Menu “Footer links” deleted.");
    assert.equal(writes.find(write => write.method === "DELETE").ifMatch, '"2"');
    assert.equal(store.menus.has("en/footer-links"), false);
    assert.equal(store.assigned.has("en/footer"), false);
    await bar(page, "Map").waitFor();

    // Manage locations: each row's menu, stale rows from an earlier theme, and one save for the changes.
    await page.getByRole("link", {name:"Manage locations", exact:true}).click();
    await page.getByRole("columnheader", {name:"Theme location", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/menus/locations");
    await page.locator("code").filter({hasText:"garden 1.0.0"}).waitFor();
    // Rows name each location by the theme's label (or the desk's name for primary), the key beside it.
    const primary = page.getByLabel("Primary menu", {exact:true});
    await page.getByLabel("Footer links", {exact:true}).waitFor();
    await page.getByRole("row").filter({hasText:"Footer links"}).locator("code").filter({hasText:"footer"}).waitFor();
    assert.equal(await primary.inputValue(), "");
    await page.getByText("Shown by page.html", {exact:true}).waitFor();
    await page.getByText("Not used by the active theme", {exact:true}).waitFor();
    assert.equal(await page.getByLabel("aside", {exact:true}).inputValue(), "links");
    await page.getByText("No menu in this language has the key “footer”, so this location shows no menu.", {exact:true}).waitFor();
    await primary.selectOption("main");
    await page.getByLabel("aside", {exact:true}).selectOption("");
    await page.getByRole("button", {name:"Save changes", exact:true}).click();
    await saved(page, "Menu locations saved.");
    assert.deepEqual(writes.at(-1).body, {assignments:[{location:"primary", expected_menu_key:"", menu_key:"main"}, {location:"aside", expected_menu_key:"links", menu_key:""}]});
    assert.equal(await page.getByLabel("aside", {exact:true}).count(), 0, "a cleared stale location leaves the list");
    assert.equal(await page.getByRole("row").filter({hasText:"primary"}).getByRole("link", {name:"Edit", exact:true}).getAttribute("href"), "/admin/menus?locale=en&menu=main");
    // Use new menu preselects the location in the create form.
    await page.getByRole("row").filter({hasText:"footer"}).getByRole("link", {name:"Use new menu", exact:true}).click();
    await page.getByRole("heading", {name:"Create a new menu", exact:true}).waitFor();
    assert.equal(await page.getByRole("checkbox", {name:"Footer links footer", exact:true}).isChecked(), true);

    // Another language has its own menus.
    await page.getByRole("link", {name:/^Українська/}).click();
    await page.waitForURL(/locale=uk/);
    await bar(page, "Головна").waitFor();
    assert.equal(await page.getByLabel("Menu name", {exact:true}).inputValue(), "Головне меню");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("menus: cancelling a pending replacement leaves the occupied location alone", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes} = await openDesk(browser);
    store.assigned.set("en/footer", "main");
    await page.goto(origin + "/admin/menus?locale=en&action=create&location=footer");
    await page.getByLabel("Menu name", {exact:true}).fill("Replacement");
    await page.getByRole("button", {name:"Create menu", exact:true}).click();
    await page.getByText("This menu has no items yet.", {exact:false}).waitFor();
    const footer = page.getByRole("checkbox", {name:/^Footer links footer/});
    assert.equal(await footer.isChecked(), true);
    await footer.uncheck();
    await page.getByRole("link", {name:"Manage locations", exact:true}).click();
    assert.equal(await page.getByLabel("Footer links", {exact:true}).inputValue(), "main");
    assert.equal(writes.some(write => write.path.includes("navigation-locations")), false);
  } finally {
    await browser.close();
  }
});

test("menus: stale location clears preserve a replacement and same-key fallback is visible", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes} = await openDesk(browser);
    store.menus.set("en/primary", {...store.menus.get("en/main"), key:"primary", name:"Summer"});
    store.assigned.set("en/primary", "primary");
    await page.goto(origin + "/admin/menus?locale=en&menu=primary");
    const primary = page.getByRole("checkbox", {name:/^Primary menu/});
    await page.getByText(/Without an assignment this location still shows/).waitFor();
    await primary.uncheck();
    store.assigned.set("en/primary", "links");
    await page.getByRole("button", {name:"Save menu"}).first().click();
    await page.getByText(/Location changed/).waitFor();
    assert.deepEqual(writes.at(-1).body.assignments, [{location:"primary", expected_menu_key:"primary", menu_key:""}]);
    assert.equal(store.assigned.get("en/primary"), "links");
    store.assigned.delete("en/primary");
    page.once("dialog", dialog => dialog.accept());
    await page.reload();
    await page.getByText(/Without an assignment this location still shows/).waitFor();
    assert.equal(await primary.isDisabled(), true);
    assert.equal(await primary.isChecked(), true);
  } finally { await browser.close(); }
});

test("menus: discard location edits on conflict and restore cancelled CSS classes", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store} = await openDesk(browser, {conflictOnce:true});
    store.menus.get("en/main").entries[0].class = "original";
    await page.goto(origin + "/admin/menus?locale=en&menu=main");
    const footer = page.getByRole("checkbox", {name:/^Footer links footer/});
    await footer.check();
    await page.getByLabel("Menu name", {exact:true}).fill("Changed");
    const save = page.getByRole("button", {name:"Save menu"}).first();
    await save.click();
    await page.getByText("Review the current menu", {exact:true}).click();
    await page.locator(".ps-menus-conflict").getByText("Main menu", {exact:true}).waitFor();
    await page.locator(".ps-menus-conflict").getByText("original", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Use the current menu"}).click();
    assert.equal(await footer.isChecked(), false);
    assert.equal(await save.isDisabled(), true);
    await settings(page, "Home").click();
    const classes = page.getByLabel("CSS classes (optional)", {exact:true});
    await classes.fill("cancelled");
    await page.getByRole("button", {name:"Cancel", exact:true}).click();
    await settings(page, "About").click();
    await page.getByLabel("Navigation label", {exact:true}).fill("About us");
    await save.click();
    await saved(page, "Menu “Main menu” saved.");
    await page.reload();
    await settings(page, "Home").click();
    assert.equal(await classes.inputValue(), "original");
  } finally {
    await browser.close();
  }
});

test("menus: Ukrainian and Polish at phone and desktop widths", {timeout:120_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    for (const [language, heading, toggle, move] of [["uk", "Меню", "«About»: налаштування пункту", "На одну нижче"], ["pl", "Menu", "„About”: ustawienia pozycji", "O jedną niżej"]]) {
      const {page, errors, context} = await openDesk(browser, {language, viewport:{width:390, height:844}});
      await page.goto(origin + "/admin/menus?locale=en&menu=main");
      await page.getByRole("heading", {name:heading, exact:true}).waitFor();
      await bar(page, "About").waitFor();
      await page.getByRole("button", {name:toggle, exact:true}).click();
      await page.getByRole("button", {name:move, exact:true}).click();
      assert.deepEqual(await structure(page), ["Home", "Contact", "About"]);
      for (const width of [390, 880, 1440]) {
        await page.setViewportSize({width, height:900});
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `${language} at ${width}`);
      }
      await page.setViewportSize({width:390, height:844});
      await page.goto(origin + "/admin/menus/locations?locale=en");
      await page.locator(".ps-menus-locations-table").waitFor();
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `${language} locations at 390`);
      assert.deepEqual(errors, []);
      await context.close();
    }
  } finally {
    await browser.close();
  }
});
