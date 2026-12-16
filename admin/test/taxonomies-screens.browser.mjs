import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry} from "./desk-menu.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";

// The taxonomy screens against a mocked API: the two-pane Categories screen (add with parent,
// description and another language, search, sorting, pages, quick edit, bulk and row delete),
// the edit screen (languages, conflict review, translations, delete) and Tags in Ukrainian and
// Polish at phone and desktop widths.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://terms.localhost";
const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

function termStore() {
  const terms = new Map();
  const add = (number, kind, localizations, extra = {}) => terms.set(id(number), {term_id:id(number), kind, localizations:new Map(Object.entries(localizations)), counts:{}, ...extra});
  add(1, "category", {en:{label:"Growing", slug:"growing", description:""}, uk:{label:"Вирощування", slug:"vyroshchuvannia", description:""}}, {counts:{en:12}});
  add(2, "category", {en:{label:"Seeds", slug:"seeds", description:""}}, {parent_id:id(1), counts:{en:5},
    usage:{articles:6, published:5, menus:1, menu_items:2, schedules:2}});
  add(3, "category", {en:{label:"Soil", slug:"soil", description:"Beds and compost"}, uk:{label:"Ґрунт", slug:"grunt", description:""}});
  add(4, "category", {en:{label:"Notices", slug:"notices", description:""}}, {counts:{en:3}, inUse:true,
    usage:{articles:3, published:3, menus:0, menu_items:0, schedules:1}});
  add(10, "tag", {en:{label:"Heirloom", slug:"heirloom", description:""}, uk:{label:"Старовинні сорти", slug:"starovynni", description:""}});
  let next = 20;
  const view = (term, locale) => {
    const localization = term.localizations.get(locale);
    return {term_id:term.term_id, kind:term.kind, locale, label:localization.label, slug:localization.slug,
      ...(localization.description ? {description:localization.description} : {}), ...(term.parent_id ? {parent_id:term.parent_id} : {})};
  };
  return {terms, view, newID: () => id(next++)};
}

async function openScreens(browser, {viewport = {width:1280, height:900}, language, styles = false, conflictOnce = false} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const store = termStore();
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
    const reply = (json, status = 200) => route.fulfill({status, json});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      (styles ? '<link rel="stylesheet" href="/admin.css">' : "") + '<body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    const body = request.postData() ? request.postDataJSON() : undefined;
    if (method !== "GET") writes.push({method, path, query:url.search, body});
    if (path === "/api/v1/session") return reply({username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin:"https://public.example"});
    if (path === "/api/v1/types") return reply({items:[{type_id:id(90), key:"post", label:"Post"}]});
    if (path === "/api/v1/site/reading") return reply({version:1, default_locale:"en", locales:[{locale:"en"}, {locale:"uk"}], posts_per_page:20, feed_items:20, feed_content:"links"});
    if (path === "/api/v1/taxonomy/terms" && method === "GET") {
      assert.equal(url.searchParams.get("counts"), "1");
      const locale = url.searchParams.get("locale"), kind = url.searchParams.get("kind");
      return reply({items:[...store.terms.values()].filter(term => term.kind === kind && term.localizations.has(locale))
        .map(term => ({...store.view(term, locale), count:term.counts[locale] ?? 0}))});
    }
    if (path === "/api/v1/taxonomy/terms" && method === "POST") {
      const slug = decodeURIComponent(body.slug);
      if (!body.term_id) {
        const term = {term_id:store.newID(), kind:body.kind, localizations:new Map([[body.locale, {label:body.label, slug, description:body.description ?? ""}]]),
          counts:{}, ...(body.parent_id ? {parent_id:body.parent_id} : {})};
        store.terms.set(term.term_id, term);
        return reply(store.view(term, body.locale), 201);
      }
      const term = store.terms.get(body.term_id);
      const current = term.localizations.get(body.locale);
      if (conflict) {
        conflict = false;
        current.label = `${current.label} (renamed)`;
        term.parent_id = id(4);
        return reply({current:{...current, parent_id:term.parent_id}}, 409);
      }
      if (body.expected && (body.expected.label !== current.label || body.expected.slug !== current.slug)) return reply({title:"stale expectation"}, 500);
      term.localizations.set(body.locale, {label:body.label, slug, description:body.description ?? current.description});
      if (body.parent_id !== undefined) term.parent_id = body.parent_id || undefined;
      return reply(store.view(term, body.locale));
    }
    const translations = /^\/api\/v1\/taxonomy\/terms\/([^/]+)\/translations$/.exec(path);
    if (translations) {
      const term = store.terms.get(translations[1]);
      if (!term) return reply({title:"Not found"}, 404);
      if (method === "POST") {
        term.localizations.set(body.locale, {label:body.label, slug:decodeURIComponent(body.slug), description:body.description ?? ""});
        return reply(store.view(term, body.locale), 201);
      }
      return reply({items:[...term.localizations.keys()].sort().map(locale => {
        const {description, parent_id, ...summary} = store.view(term, locale);
        return summary;
      })});
    }
    if (/\/aliases$/.test(path)) return method === "DELETE" ? route.fulfill({status:204}) :
      reply({items:path.includes(id(1)) && url.searchParams.get("locale") === "en" ? ["growing-old"] : []});
    const none = {revision:"receipt", articles:0, published:0, menus:0, menu_items:0, schedules:0};
    const usage = /^\/api\/v1\/taxonomy\/terms\/([^/]+)\/usage$/.exec(path);
    if (usage) return reply(store.terms.get(usage[1])?.usage ?? none);
    const single = /^\/api\/v1\/taxonomy\/terms\/([^/]+)$/.exec(path);
    if (single && method === "DELETE") {
      const term = store.terms.get(single[1]);
      const displayed = store.view(term, url.searchParams.get("locale"));
      assert.deepEqual(body.expected_state, {label:displayed.label, slug:displayed.slug, description:displayed.description ?? "",
        parent_id:displayed.parent_id || "00000000-0000-0000-0000-000000000000"});
      // A term deletion rewrites the articles that use it; one that cannot be rewritten keeps the term.
      if (term.inUse) return reply({type:"urn:pressprout:problem:taxonomy-term-in-use", status:409, title:"In use", articles:2, menus:0,
        changed:{articles:1, published:1, menu_items:0, menus:0}}, 409);
      term.localizations.delete(url.searchParams.get("locale"));
      const {articles, published, menus, menu_items, schedules} = term.usage ?? none;
      return reply({articles, published, menus, menu_items, schedules});
    }
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  page.on("pageerror", error => errors.push(error.message));
  return {page, store, writes, errors, context};
}

const rowNames = page => page.locator(".ps-terms-list tbody .ps-term-name").allInnerTexts();
const accept = (page, questions = []) => page.once("dialog", dialog => { questions.push(dialog.message()); return dialog.accept(); });

test("direct category and confirmed tag merge use complete rows", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes} = await openScreens(browser);
    store.terms.get(id(2)).localizations.get("en").description = "Seed bank";
    await page.route(/\/taxonomy\/terms\?/, async route => {
      await new Promise(resolve => setTimeout(resolve, 250));
      await route.fallback();
    });
    await page.goto(origin + `/admin/taxonomies/category/${id(2)}?locale=en`);
    const form = page.getByRole("region", {name:"Edit category",exact:true});
    assert.equal(await form.getByLabel("Description", {exact:true}).inputValue(),"Seed bank");
    assert.equal(await form.getByLabel("Parent category", {exact:true}).inputValue(),id(1));
    store.terms.set(id(11),{term_id:id(11),kind:"tag",localizations:new Map([["en",{label:"Legacy",slug:"legacy",description:""}]]),counts:{}});
    await page.goto(origin + `/admin/taxonomies/tag/${id(11)}?locale=en`);
    await page.getByLabel("Merge into").selectOption(id(10));
    accept(page);
    await page.getByRole("button",{name:"Merge tags",exact:true}).click();
    await page.getByText("Tags merged.",{exact:true}).waitFor();
    assert.equal(writes.at(-1).body.merge_into.usage_revision,"receipt");
    assert.equal(writes.at(-1).body.merge_into.term_id,id(10));
  } finally { await browser.close(); }
});

test("categories: add with parent and translation, search, sort, pages, quick edit and deletion", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openScreens(browser);
    // The former address opens Categories, and the menu shows it under Articles.
    await page.goto(origin + "/admin/taxonomies");
    await page.getByRole("heading", {name:"Categories", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/taxonomies/category");
    assert.equal(await menuEntry(page, "Categories").getAttribute("aria-current"), "page");
    assert.equal(await menuEntry(page, "Tags").count(), 1);
    await page.getByRole("link", {name:"Edit Growing", exact:true}).waitFor();
    assert.deepEqual(await rowNames(page), ["Growing", "Seeds", "Notices", "Soil"]);
    const table = page.getByRole("table", {name:"Categories in English", exact:true});
    const seedsRow = table.getByRole("row").filter({has:page.getByRole("link", {name:"Edit Seeds", exact:true})});
    assert.equal((await seedsRow.locator(".ps-term-depth").innerText()).trim(), "—");
    assert.equal(await seedsRow.getByRole("link", {name:"Add the Українська translation", exact:true}).innerText(), "+ uk");
    assert.equal(await table.getByRole("link", {name:"Edit the Українська translation: Вирощування", exact:true}).getAttribute("href"),
      `/admin/taxonomies/category/${id(1)}?locale=uk`);
    assert.equal(await table.getByRole("link", {name:"Published articles with Growing: 12", exact:true}).getAttribute("href"),
      `/admin/articles?category=${id(1)}&lang=en&status=published`);

    // Add: parent, description and the Ukrainian name in one form.
    const form = page.getByRole("region", {name:"Add new category", exact:true});
    await form.getByLabel("Name", {exact:true}).fill("Compost");
    await form.getByLabel("Parent category", {exact:true}).selectOption({label:"Soil"});
    await form.getByLabel("Description", {exact:true}).fill("Kitchen scraps");
    await form.getByRole("textbox", {name:"Name in Українська", exact:true}).fill("Компост");
    await form.getByRole("button", {name:"Add new category", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Category added."}).waitFor();
    const created = writes.find(write => write.path === "/api/v1/taxonomy/terms");
    assert.deepEqual(created.body, {kind:"category", locale:"en", label:"Compost", slug:"compost", description:"Kitchen scraps", parent_id:id(3)});
    assert.deepEqual(writes.find(write => write.path.endsWith("/translations")).body, {locale:"uk", label:"Компост", slug:encodeURIComponent("компост")});
    await page.getByRole("link", {name:"Edit Compost", exact:true}).waitFor();
    assert.deepEqual(await rowNames(page), ["Growing", "Seeds", "Notices", "Soil", "Compost"]);
    await auditExpandedLayout(page, "Categories two-pane screen");
    assert.equal(await form.getByLabel("Name", {exact:true}).inputValue(), "");

    // Search, sorting and pages live in the address.
    const search = page.getByRole("searchbox", {name:"Search categories", exact:true});
    await search.fill("seed");
    await search.press("Enter");
    await page.waitForURL(/[?&]s=seed/);
    assert.deepEqual(await rowNames(page), ["Seeds"]);
    await search.fill("zzz");
    await search.press("Enter");
    await table.getByText("No categories found.", {exact:true}).waitFor();
    await search.fill("");
    await search.press("Enter");
    await page.getByRole("link", {name:"Edit Growing", exact:true}).waitFor();
    await table.getByRole("link", {name:"Count", exact:true}).click();
    await page.waitForURL(/orderby=count/);
    assert.deepEqual(await rowNames(page), ["Compost", "Soil", "Notices", "Seeds", "Growing"]);
    await table.getByRole("link", {name:"Count", exact:true}).click();
    await page.waitForURL(/order=desc/);
    assert.equal((await rowNames(page))[0], "Growing");
    await page.getByRole("button", {name:"Screen options", exact:true}).click();
    await page.getByLabel("Number of items per page", {exact:true}).fill("2");
    await page.getByRole("form", {name:"Screen options", exact:true}).getByRole("button", {name:"Apply", exact:true}).click();
    await page.getByText("1 of 3", {exact:true}).first().waitFor();
    await page.getByRole("link", {name:"Next page", exact:true}).first().click();
    await page.waitForURL(/paged=2/);
    assert.equal((await rowNames(page)).length, 2);
    await page.getByLabel("Number of items per page", {exact:true}).fill("20");
    await page.getByRole("form", {name:"Screen options", exact:true}).getByRole("button", {name:"Apply", exact:true}).click();
    await page.goto(origin + "/admin/taxonomies/category?locale=en");
    await page.getByRole("link", {name:"Edit Soil", exact:true}).waitFor();

    // Quick edit sends the name and slug with the values it started from.
    await page.getByRole("button", {name:"Quick edit Soil", exact:true}).click();
    const quick = page.getByRole("form", {name:"Quick edit Soil", exact:true});
    await quick.getByLabel("Name", {exact:true}).fill("Soil and beds");
    await quick.getByRole("button", {name:"Update category", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Category updated."}).waitFor();
    assert.deepEqual(writes.at(-1).body, {kind:"category", locale:"en", label:"Soil and beds", slug:"soil", term_id:id(3), expected:{label:"Soil", slug:"soil"}});
    await page.getByRole("link", {name:"Edit Soil and beds", exact:true}).waitFor();

    // Bulk delete: one term goes, the one in use stays with the reason and a way to its articles.
    await table.getByRole("checkbox", {name:"Select Notices", exact:true}).check();
    await table.getByRole("checkbox", {name:"Select Compost", exact:true}).check();
    await page.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("delete");
    const questions = [];
    accept(page, questions);
    await page.locator(".ps-terms-list").getByRole("button", {name:"Apply", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Terms deleted: 1."}).waitFor();
    assert.deepEqual(questions, ["Delete the selected terms (2, English)? New article revisions without them: 3 (live on the site: 3). Menu items removed: 0. Earlier revisions keep them. Scheduled publications that get a new version without them: 1. Saved custom fields and redirects from earlier archive addresses in this language will be deleted. Child categories move up one level only when the last translation of their parent is deleted."]);
    const inUse = page.getByRole("alert").filter({hasText:"“Notices” stays: some articles could not get a revision without it (articles: 2)."});
    await inUse.waitFor();
    assert.equal(await inUse.getByRole("link", {name:"Show these articles", exact:true}).getAttribute("href"), `/admin/articles?category=${id(4)}&lang=en`);
    assert.deepEqual(writes.filter(write => write.method === "DELETE").map(write => write.query), ["?locale=en", "?locale=en"]);
    await page.getByRole("link", {name:"Edit Compost", exact:true}).waitFor({state:"detached"});

    // A dismissed confirmation deletes nothing; it counted the articles and menu items that would change.
    const before = writes.length;
    const dismissed = new Promise(resolve => page.once("dialog", dialog => { resolve(dialog.message()); return dialog.dismiss(); }));
    await page.getByRole("button", {name:"Delete Seeds", exact:true}).click();
    assert.equal(await dismissed, "Delete “Seeds” in English? Articles that get a new revision without it: 6 (live on the site: 5). " +
      "Menu items removed: 2. Earlier revisions keep it. Scheduled publications that get a new version without it: 2. Saved custom fields and redirects from earlier archive addresses in this language will be deleted. Child categories move up one level only when the last translation of their parent is deleted.");
    await page.getByRole("button", {name:"Delete Seeds", exact:true}).and(page.locator(":enabled")).waitFor();
    assert.equal(writes.length, before);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("edit screen: parent choices, conflict review, translations and delete", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openScreens(browser, {conflictOnce:true});
    await page.goto(origin + `/admin/taxonomies/category/${id(1)}?locale=en`);
    await page.getByRole("heading", {name:"Edit category", exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Categories").getAttribute("aria-current"), "page");
    const editor = page.getByRole("region", {name:"Edit category", exact:true});
    assert.equal(await editor.getByLabel("Name", {exact:true}).inputValue(), "Growing");
    const parent = editor.getByLabel("Parent category", {exact:true});
    assert.deepEqual(await parent.locator("option").allInnerTexts(), ["None", "Notices", "Soil"]);
    const languages = page.getByRole("region", {name:"Languages", exact:true});
    await languages.getByRole("cell", {name:"Вирощування", exact:true}).waitFor();
    const addresses = page.getByRole("region", {name:"Archive addresses", exact:true});
    await addresses.getByRole("link", {name:"/_pressprout/terms/en/category/growing-old", exact:true}).waitFor();
    await addresses.getByRole("button", {name:"Release /_pressprout/terms/en/category/growing-old", exact:true}).waitFor();
    assert.equal(await page.getByRole("link", {name:"View archive", exact:true}).getAttribute("href"), "https://public.example/_pressprout/terms/en/category/growing");
    await auditExpandedLayout(page, "Category edit screen");

    // A save over someone else's edit asks for a review, then keeps this operator's changes.
    await editor.getByLabel("Description", {exact:true}).fill("Planting\nand seasons");
    await parent.selectOption({label:"Soil"});
    await editor.getByRole("button", {name:"Update", exact:true}).click();
    const review = page.getByRole("region", {name:"Review the current term", exact:true});
    assert.equal(writes.at(-1).body.expected_state.parent_id, "00000000-0000-0000-0000-000000000000");
    await review.getByText("Notices", {exact:true}).waitFor();
    await review.getByText("Growing (renamed)", {exact:true}).waitFor();
    await review.getByRole("button", {name:"Keep my edits", exact:true}).click();
    assert.equal(await editor.getByLabel("Name", {exact:true}).inputValue(), "Growing (renamed)");
    await editor.getByRole("button", {name:"Update", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Category updated."}).waitFor();
    assert.deepEqual(writes.at(-1).body, {kind:"category", locale:"en", label:"Growing (renamed)", slug:"growing", term_id:id(1),
      description:"Planting\nand seasons", parent_id:id(3), expected_state:{parent_id:id(4), label:"Growing (renamed)", slug:"growing", description:""}});

    // A missing language is added from the Languages box.
    await page.goto(origin + `/admin/taxonomies/category/${id(2)}?locale=en`);
    const seedsLanguages = page.getByRole("region", {name:"Languages", exact:true});
    await seedsLanguages.getByRole("textbox", {name:"Name in Українська", exact:true}).fill("Насіння");
    await seedsLanguages.getByRole("button", {name:"Add the Українська translation", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Translation added."}).waitFor();
    assert.deepEqual(writes.at(-1).body, {locale:"uk", label:"Насіння", slug:encodeURIComponent("насіння")});
    await seedsLanguages.getByRole("link", {name:"Edit the Українська translation: Насіння", exact:true}).waitFor();

    // A language tab without a translation opens the form that adds it.
    await page.goto(origin + `/admin/taxonomies/category/${id(4)}?locale=en`);
    await page.getByRole("link", {name:"+ Українська uk", exact:true}).click();
    await page.getByText("“Notices” has no Українська translation yet.", {exact:true}).waitFor();
    await page.getByRole("region", {name:"Edit category", exact:true}).getByLabel("Name", {exact:true}).fill("Оголошення");
    await page.getByRole("button", {name:"Add translation", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Translation added."}).waitFor();
    assert.equal(await page.getByRole("region", {name:"Edit category", exact:true}).getByLabel("Name", {exact:true}).inputValue(), "Оголошення");

    // Deleting from the edit screen returns to the list with a notice that says what changed.
    await page.goto(origin + `/admin/taxonomies/category/${id(2)}?locale=en`);
    await page.getByRole("region", {name:"Edit category", exact:true}).getByLabel("Name", {exact:true}).waitFor();
    const questions = [];
    accept(page, questions);
    await page.getByRole("button", {name:"Delete", exact:true}).click();
    await page.waitForURL(/\/admin\/taxonomies\/category\?locale=en$/);
    await page.getByRole("status").filter({hasText:"Category deleted. Articles updated: 6. Menu items removed: 2. Scheduled publications updated: 2."}).waitFor();
    assert.match(questions[0], /^Delete “Seeds” in English\? Articles that get a new revision without it: 6/);
    await page.goto(origin + `/admin/taxonomies/category/${id(3)}?locale=en`);
    await page.getByRole("region", {name:"Edit category", exact:true}).getByLabel("Name", {exact:true}).waitFor();
    accept(page, questions);
    await page.getByRole("button", {name:"Delete", exact:true}).click();
    await page.waitForURL(/\/admin\/taxonomies\/category\?locale=en$/);
    await page.getByRole("status").filter({hasText:"Category deleted."}).waitFor();
    assert.equal(questions[1], "Delete “Soil” in English? No article or menu uses it in this language. Saved custom fields and redirects from earlier archive addresses in this language will be deleted. Child categories move up one level only when the last translation of their parent is deleted.");
    // The notice can come before the list reloads.
    await page.getByRole("link", {name:"Edit Soil", exact:true}).waitFor({state:"detached"});
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("tags in Ukrainian and Polish fit phone and desktop widths", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const phone = await openScreens(browser, {viewport:{width:390, height:844}, language:"uk", styles:true});
    await phone.page.goto(origin + "/admin/taxonomies/tag");
    await phone.page.getByRole("heading", {name:"Позначки", exact:true}).waitFor();
    const form = phone.page.getByRole("region", {name:"Додати нову позначку", exact:true});
    await form.waitFor();
    assert.equal(await form.getByLabel("Батьківська категорія", {exact:true}).count(), 0);
    await phone.page.getByRole("link", {name:"Редагувати «Heirloom»", exact:true}).waitFor();
    assert.equal(await phone.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "no sideways scrolling at 390 px");
    const list = phone.page.locator(".ps-terms-list");
    const [formBox, listBox] = [await form.boundingBox(), await list.boundingBox()];
    assert.ok(formBox.y + formBox.height <= listBox.y + 1, "the add form sits above the list on a phone");
    assert.deepEqual(phone.errors, []);
    await phone.context.close();

    const desktop = await openScreens(browser, {viewport:{width:1440, height:900}, language:"pl", styles:true});
    await desktop.page.goto(origin + "/admin/taxonomies/tag");
    await desktop.page.getByRole("heading", {name:"Tagi", exact:true}).waitFor();
    assert.equal(await menuEntry(desktop.page, "Tagi").getAttribute("aria-current"), "page");
    const wide = desktop.page.getByRole("region", {name:"Dodaj nowy tag", exact:true});
    await desktop.page.getByRole("link", {name:"Edytuj „Heirloom”", exact:true}).waitFor();
    const [wideForm, wideList] = [await wide.boundingBox(), await desktop.page.locator(".ps-terms-list").boundingBox()];
    assert.ok(wideForm.x + wideForm.width <= wideList.x, "the add form sits beside the list on a desktop");
    assert.equal(await desktop.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    assert.deepEqual(desktop.errors, []);
  } finally { await browser.close(); }
});
