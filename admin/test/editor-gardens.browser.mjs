import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// The editor's lists belong to the garden of the item: categories, tags, reusable sections, files and
// languages. So do uploads, new terms and a draft composed with AI. The simulated server keeps the rules of the real one: a list without a garden is the main
// garden's (terms) or everything the account reads (sections, files), an account that does not read a
// garden gets 404 for its terms, and an item refuses what belongs to another garden.
const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `52000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://gardens.localhost";

let bundle;
async function desk() {
  if (!bundle) {
    const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
      bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"gardens-test", external:["/admin/*"]});
    bundle = {javascript:outputFiles.find(file => file.path.endsWith("main.js")).text, css:outputFiles.find(file => file.path.endsWith("desk.css")).text};
  }
  return bundle;
}

const main = id(901), orchard = id(902), greenhouse = id(903);
const languages = {[main]:["en", "uk"], [orchard]:["en", "fr"], [greenhouse]:["ko", "ja"]};
const garden = (garden_id, key, name) => ({garden_id, key, name, main:garden_id === main, address:key, full_address:garden_id === main ? "/" : `/${key}`,
  segments_before_language:garden_id === main ? 0 : 1, state:"active", effective_state:"active", all_types:true,
  languages:{default:languages[garden_id][0], locales:languages[garden_id]}});
const gardens = [garden(main, "main", "Main garden"), garden(orchard, "orchard", "Orchard"), garden(greenhouse, "greenhouse", "Greenhouse")];
const types = [{type_id:id(1), key:"page", label:"Page", namespace:"core"}, {type_id:id(2), key:"reusable-section", label:"Reusable block", namespace:"core"}];

const term = (number, garden_id, kind, label, extra) => ({term_id:id(number), garden_id, kind, label, slug:label.toLowerCase(), locales:["en", "fr"], ...extra});
const fixtureTerms = () => [
  term(11, main, "category", "News"), term(12, main, "category", "Events"), term(13, main, "tag", "Volunteers"),
  term(21, orchard, "category", "Apples"), term(22, orchard, "category", "Pears"), term(23, orchard, "category", "Cider", {parent_id:id(21)}),
  term(31, greenhouse, "category", "Orchids", {locales:["ko"]}),
  term(24, orchard, "tag", "Harvest"), term(25, orchard, "tag", "Pruning"), term(26, orchard, "tag", "Winter", {locales:["en"]}),
];
const sections = [
  {content_id:id(31), garden_id:main, title:"Main opening hours"}, {content_id:id(32), garden_id:orchard, title:"Orchard opening hours"},
  {content_id:id(33), garden_id:main, all_gardens:true, title:"Shared address"},
].map(item => ({revision:1, locale:"en", approved:true, latest_approved:{revision:1, title:item.title}, ...item}));
const file = (number, garden_id, name, extra) => ({file_id:id(number), version_id:id(number + 100), garden_id, name, bytes:2048, detected_type:"image/png",
  editorial:true, featured_rendition:false, inline_rendition:false, ...extra});
const fixtureFiles = () => [file(41, main, "main-gate.png"), file(42, orchard, "apple-tree.png"), file(43, main, "logo.png", {all_gardens:true})];

const accounts = {
  administrator:{user:8, role:"admin", reads:[main, orchard, greenhouse], grants:[{role:"admin", all_gardens:true, all_locales:true}], capabilities:["content","publish","seo","media","menus","taxonomy","users","settings"]},
  // An account of the orchard only, as the session of a garden's editor reads.
  gardener:{user:7, role:"editor", reads:[orchard], capabilities:["content","publish","seo","media"],
    grants:[{role:"editor", all_gardens:false, gardens:[orchard], all_locales:true}]},
  // The administrator of the orchard, who also manages its categories and tags.
  warden:{user:5, role:"editor", reads:[orchard, main], manages:[orchard], capabilities:["content","publish","seo","media","taxonomy"],
    grants:[{role:"custom:warden", all_gardens:false, gardens:[orchard], all_locales:true}, {role:"viewer", all_gardens:false, gardens:[main], all_locales:true}]},
  // Two grants for two gardens, neither of them the main one.
  neighbor:{user:6, role:"editor", reads:[orchard, greenhouse], capabilities:["content","publish","seo","media"],
    grants:[{role:"editor", all_gardens:false, gardens:[orchard], all_locales:true}, {role:"editor", all_gardens:false, gardens:[greenhouse], all_locales:true}]},
};

function serve(context, state) {
  const usable = (item, where) => item.garden_id === where || item.all_gardens;
  return context.route(origin + "/**", async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method(), query = url.searchParams;
    const reply = (json, status = 200) => route.fulfill({json, status});
    const {javascript, css} = await desk();
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
    // ?garden=<key> or ?garden_id=<uuid>, as the server reads them.
    const asked = query.get("garden_id") ?? gardens.find(item => item.key === query.get("garden"))?.garden_id;
    const {account} = state;
    if (query.has("garden_id") && !gardens.some(item => item.garden_id === asked)) return reply({title:"Invalid garden_id parameter."}, 400);
    if (path === "/api/v1/session") return reply({username:"ruslana", site_id:id(9), user_id:id(account.user), public_origin:"https://garden.example",
      site_languages:{default:"en", locales:languages[main]}, role:account.role,
        gardens:gardens.map(item => ({...item, manages_terms:account.manages ? account.manages.includes(item.garden_id) : account.capabilities.includes("taxonomy")})), capabilities:account.capabilities, grants:account.grants ?? [],
      ai_composition:true});
    if (path === "/api/v1/session/preferences/editor") return reply({version:1, preferences:{editors:[{content_id:state.article.content_id, editor:"block"}]}});
    if (path === "/api/v1/types") return reply({items:types});
    if (path === `/api/v1/types/${id(1)}`) return reply({version:1, definition:{...types[0], site_id:id(9), fields:[]}});
    // Only the settings right reads these; every session has the languages.
    if (path === "/api/v1/site/reading") return reply({title:"This account cannot perform this action."}, 403);
    if (path === "/api/v1/taxonomy/terms" && method === "POST") {
      const input = request.postDataJSON();
      const created = {term_id:id(60 + state.created.length), garden_id:input.garden_id ?? main, kind:input.kind, label:input.label, slug:input.slug,
        ...(input.parent_id ? {parent_id:input.parent_id} : {}), locales:[input.locale]};
      const parent = state.terms.find(item => item.term_id === input.parent_id);
      if (input.parent_id && parent?.garden_id !== created.garden_id) return reply({title:"Choose a valid category parent."}, 422);
      state.created.push(created);
      state.terms.push(created);
      return reply(created, 201);
    }
    if (path === "/api/v1/taxonomy/terms") {
      const where = asked ?? main;
      state.termReads.push(where);
      if (!account.reads.includes(where)) return reply({title:"The resource was not found."}, 404);
      const found = state.terms.filter(item => item.garden_id === where && item.kind === query.get("kind") && item.locales.includes(query.get("locale")));
      // Two to a page, so that a list which stops at the first page shows it.
      const start = Number(query.get("after") ?? 0);
      return reply({items:found.slice(start, start + 2), ...(found.length > start + 2 ? {next:String(start + 2)} : {})});
    }
    if (path === "/api/v1/sections") return reply({items:sections.filter(item => asked ? usable(item, asked) : account.reads.includes(item.garden_id) || item.all_gardens)});
    if (path === "/api/v1/media/selections") return reply({items:state.files.filter(item => asked ? usable(item, asked) : account.reads.includes(item.garden_id) || item.all_gardens)});
    if (path === "/api/v1/media/selections/summaries") return reply({items:state.files.filter(item => query.get("ids").split(",").includes(item.version_id))});
    if (path === "/api/v1/media/files" && method === "POST") {
      const where = asked ?? main;
      if (!account.reads.includes(where)) return reply({title:"Uploading files requires media access."}, 403);
      const uploaded = file(70 + state.files.length, where, query.get("name"));
      state.files.unshift(uploaded);
      return reply(uploaded, 201);
    }
    if (path === "/api/v1/content/ai-compose") {
      state.composed.push(request.postDataJSON().garden_id);
      return reply({title:"The assistant is busy."}, 503);
    }
    const item = `/api/v1/content/${state.article.content_id}`;
    const refused = (changes, where) => changes.term_ids.some(entry => state.terms.find(known => known.term_id === entry)?.garden_id !== where) ||
      changes.featured_image_version_id && !usable(state.files.find(known => known.version_id === changes.featured_image_version_id), where);
    if ((path === "/api/v1/content" || path === item + "/translations") && method === "POST") {
      const changes = request.postDataJSON(), where = path === item + "/translations" ? state.article.garden_id : changes.garden_id ?? main;
      if (!account.reads.includes(where)) return reply({title:"This account cannot perform this action."}, 403);
      if (refused(changes, where)) return reply({title:"The submitted content is invalid."}, 422);
      // The answer to a creation, field by field as the server sends it (TestTranslationCreationHTTPMCPContract compares it with a read).
      state.saved = {content_id:id(5), type_id:changes.type_id ?? state.article.type_id, garden_id:where, locale:changes.locale, version:1, draft_revision:1,
        generation:0, trashed:false, translation_group_id:id(6), title:changes.title, slug:changes.slug, body:changes.body, values:changes.values,
        schema_version:1, term_ids:changes.term_ids, layout_key:""};
      state.writes.push({path, changes});
      return reply(state.saved, 201);
    }
    if (path === "/api/v1/content") return reply({items:[state.article], total:1, page:1});
    if (path === item) {
      if (method === "PUT") {
        const changes = request.postDataJSON();
        if (refused(changes, state.article.garden_id)) return reply({title:"The submitted content is invalid."}, 422);
        state.writes.push({path, changes});
        state.article = {...state.article, ...changes, version:state.article.version + 1, draft_revision:state.article.draft_revision + 1};
      }
      return reply(state.article);
    }
    if (path === `/api/v1/content/${id(5)}`) return reply(state.saved);
    if (path === `/api/v1/content/${id(32)}/revisions/1`) return reply({title:"Orchard opening hours"});
    if (path.endsWith("/texts")) return reply({version_id:path.split("/")[5], locale:"en", alt:"", caption:"", revision:0});
    if (path.endsWith("/schedule") || path.endsWith("/preview") || path.endsWith("/thumbnail")) return reply({title:"Not found"}, 404);
    return reply({items:[], layouts:[]});
  });
}

async function open(account, {where = orchard, term_ids = [id(21), id(23), id(24)], blocks = [], address} = {}) {
  await desk(); // Build before the first navigation, which would otherwise wait for it.
  const state = {account:accounts[account], terms:fixtureTerms(), files:fixtureFiles(), termReads:[], created:[], composed:[], writes:[],
    article:{content_id:id(4), garden_id:where, type_id:id(1), type_key:"page", locale:"en", title:"Autumn in the orchard", slug:"autumn", version:3, draft_revision:3,
      generation:1, visibility:"public", schema_version:1, term_ids, featured_image_version_id:null, values:[],
      body:{format:"pressprout.blocks", version:1, blocks:[{id:id(301), type:"core.paragraph", version:1, attrs:{text:"The first apples are ripe."}}, ...blocks]}}};
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1100}});
  await serve(context, state);
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.goto(origin + (address ?? `/admin/articles/${state.article.content_id}`));
  await page.locator(".ps-article-title textarea").waitFor();
  const button = (name, within = page) => within.getByRole("button", {name, exact:true});
  const categories = page.locator(".ps-taxonomy-category"), tags = page.locator(".ps-taxonomy-tag");
  return {browser, page, state, errors, button, categories, tags, title:page.locator(".ps-article-title textarea"),
    offered:async () => (await categories.locator(".ps-category-tree label").allTextContents()).sort(),
    ticked:() => categories.locator(".ps-category-tree label").filter({has:page.locator("input:checked")}).allTextContents(),
    save:async (name = "Save draft", done = "Draft saved.") => { await button(name).click(); await page.getByText(done, {exact:true}).waitFor(); }};
}

test("an account of one garden chooses among its categories and tags", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories, tags, offered, ticked, save} = await open("gardener");
  try {
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).waitFor();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    assert.deepEqual(await ticked(), ["Apples", "Cider"]);
    await button("Remove tag: Harvest", tags).waitFor();
    assert.equal(await page.getByText("The resource was not found.").count(), 0);
    assert.equal(await button("Add new category", categories).count(), 0, "an account without the right creates no terms");
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    await categories.getByRole("checkbox", {name:"Cider", exact:true}).uncheck();
    await tags.getByLabel("Tag name", {exact:true}).fill("pruning");
    await button("Pruning", tags).click();
    await save();
    assert.deepEqual(state.writes[0].changes.term_ids, [id(21), id(22), id(24), id(25)]);
    assert.deepEqual([...new Set(state.termReads)], [orchard]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("an administrator chooses and creates terms in the garden of the page", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories, tags, offered, ticked, save} = await open("administrator");
  try {
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).waitFor();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    assert.deepEqual(await ticked(), ["Apples", "Cider"]);
    await button("Add new category", categories).click();
    await categories.getByLabel("Label", {exact:true}).fill("Plums");
    await categories.getByLabel("Parent category", {exact:true}).selectOption({value:id(22)});
    await button("Create and select", categories).click();
    await categories.getByRole("checkbox", {name:"Plums", exact:true}).waitFor();
    await tags.getByLabel("Tag name", {exact:true}).fill("Grafting");
    await button("Add tag", tags).and(page.locator(":enabled")).click();
    await button("Remove tag: Grafting", tags).waitFor();
    assert.deepEqual(state.created.map(item => [item.garden_id, item.kind, item.label, item.parent_id]),
      [[orchard, "category", "Plums", id(22)], [orchard, "tag", "Grafting", undefined]]);
    await save();
    assert.deepEqual(state.writes[0].changes.term_ids, [id(21), id(23), id(24), id(60), id(61)]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("the administrator of a garden creates terms there and in no other garden", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories} = await open("warden");
  try {
    await button("Add new category", categories).click();
    await categories.getByLabel("Label", {exact:true}).fill("Plums");
    await button("Create and select", categories).click();
    await categories.getByRole("checkbox", {name:"Plums", exact:true}).waitFor();
    assert.deepEqual(state.created.map(item => [item.garden_id, item.label]), [[orchard, "Plums"]]);
    // The Categories screen opens in the garden that the account manages, not in the main one.
    page.once("dialog", dialog => dialog.accept());
    await page.goto(origin + "/admin/taxonomies/category");
    await page.getByRole("table").getByText("Apples", {exact:true}).waitFor();
    assert.equal(await page.getByText("Events", {exact:true}).count(), 0);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
  const other = await open("warden", {where:main, term_ids:[id(11)]});
  try {
    await other.categories.getByRole("checkbox", {name:"Events", exact:true}).waitFor();
    assert.equal(await other.button("Add new category", other.categories).count(), 0);
    assert.deepEqual(other.errors, []);
  } finally {await other.browser.close();}
});

test("a new page takes the terms and languages of the chosen garden, and drops them with it", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories, title, offered, save} = await open("administrator", {address:"/admin/articles/new?garden=orchard"});
  try {
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).waitFor();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    const language = page.locator(".ps-language-box select");
    assert.deepEqual(await language.locator("option").evaluateAll(options => options.map(option => option.value)), ["en", "fr"]);
    await title.fill("Pear varieties");
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    // Another garden has other terms, so those of the first do not go along.
    const switcher = page.getByRole("combobox", {name:"Switch garden", exact:true});
    await switcher.selectOption("main");
    await categories.getByRole("checkbox", {name:"Events", exact:true}).waitFor();
    assert.deepEqual(await offered(), ["Events", "News"]);
    assert.equal(await title.inputValue(), "Pear varieties");
    await switcher.selectOption("orchard");
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    await page.getByText("Compose with AI", {exact:true}).click();
    await page.getByLabel("Composition brief", {exact:true}).fill("Which pears keep over the winter.");
    const composed = page.waitForResponse(response => response.url().endsWith("/ai-compose"));
    await button("Share brief and compose proposal").click();
    await composed;
    assert.deepEqual(state.composed, [orchard]);
    await save("Create draft", "Draft created.");
    assert.deepEqual(state.writes.map(({changes}) => [changes.garden_id, changes.term_ids]), [[orchard, [id(22)]]]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("an account of one garden works in it without choosing one", {timeout:120_000}, async () => {
  const {browser, page, state, errors, categories, title, offered, save} = await open("gardener", {address:"/admin/articles/new"});
  try {
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    assert.equal(await page.getByLabel("Switch garden", {exact:true}).count(), 0, "one garden leaves nothing to switch");
    assert.equal(await page.getByRole("combobox", {name:"Garden", exact:true}).count(), 0);
    await title.fill("Pear varieties");
    await save("Create draft", "Draft created.");
    assert.deepEqual(state.writes.map(({changes}) => [changes.garden_id, changes.term_ids]), [[orchard, [id(22)]]]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a new page asks for its garden when none is chosen and the main one is not the account's", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories, title, offered, save} = await open("neighbor", {address:"/admin/articles/new"});
  try {
    const field = page.getByRole("combobox", {name:"Garden", exact:true});
    const switcher = page.getByRole("combobox", {name:"Switch garden", exact:true});
    assert.deepEqual(await switcher.locator("option").allTextContents(), ["All gardens", "Orchard", "Greenhouse"]);
    assert.deepEqual(await field.locator("option").allTextContents(), ["Choose a garden", "Orchard", "Greenhouse"]);
    assert.equal(await field.inputValue(), "");
    assert.equal(await categories.count(), 0, "no terms before the garden is known");
    await title.fill("Seedlings");
    await button("Create draft").click();
    assert.equal(await field.evaluate(element => element.validity.valueMissing && element === document.activeElement), true);
    assert.deepEqual(state.writes, []);
    // The languages and terms follow the garden.
    await field.selectOption({label:"Greenhouse"});
    const language = page.locator(".ps-language-box select");
    assert.deepEqual(await language.locator("option").evaluateAll(options => options.map(option => option.value)), ["ko", "ja"]);
    assert.equal(await language.inputValue(), "ko");
    await categories.getByRole("checkbox", {name:"Orchids", exact:true}).check();
    await field.selectOption({label:"Orchard"});
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    assert.equal(await language.inputValue(), "en");
    assert.equal(await title.inputValue(), "Seedlings");
    await save("Create draft", "Draft created.");
    assert.deepEqual(state.writes.map(({changes}) => [changes.garden_id, changes.locale, changes.term_ids]), [[orchard, "en", [id(22)]]]);
    assert.equal(state.termReads.includes(main), false);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a new page of an administrator shows the main garden and takes another one", {timeout:120_000}, async () => {
  const {browser, page, state, errors, title, save} = await open("administrator", {address:"/admin/articles/new"});
  try {
    const field = page.getByRole("combobox", {name:"Garden", exact:true});
    assert.equal(await field.inputValue(), main);
    assert.equal(await field.locator("option").count(), 3);
    await title.fill("Opening day");
    await save("Create draft", "Draft created.");
    await page.goto(origin + "/admin/articles/new");
    await title.fill("Harvest day");
    await field.selectOption(orchard);
    await save("Create draft", "Draft created.");
    assert.deepEqual(state.writes.map(({changes}) => [changes.title, changes.garden_id]), [["Opening day", undefined], ["Harvest day", orchard]]);
    assert.equal(await field.count(), 0, "a saved page stays in its garden");
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("each account keeps its own choice of garden in a shared browser", {timeout:120_000}, async () => {
  const {browser, page, state, errors} = await open("administrator");
  try {
    const switcher = page.getByRole("combobox", {name:"Switch garden", exact:true});
    const choice = async (account, address = "/admin/media") => {
      state.account = accounts[account];
      await page.goto(origin + address);
      return switcher.inputValue();
    };
    assert.equal(await choice("administrator"), "all");
    await switcher.selectOption("greenhouse");
    assert.equal(await choice("neighbor"), "all", "the next person starts with their own choice");
    await switcher.selectOption("orchard");
    assert.equal(await choice("administrator"), "greenhouse");
    assert.equal(await choice("neighbor"), "orchard");
    // An address with a garden of somebody else opens the account's own view.
    assert.equal(await choice("neighbor", "/admin/media?garden=main"), "all");
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a translation keeps the terms of its garden and offers its languages", {timeout:120_000}, async () => {
  // Winter has no French name, so only the other terms go along. Cider is on the second page of the list.
  const {browser, page, state, errors, button, categories, tags, title, offered, ticked, save} = await open("administrator", {term_ids:[id(21), id(23), id(24), id(26)]});
  try {
    const select = page.getByRole("combobox", {name:"Article languages", exact:true});
    await select.locator('option[value="new:fr"]').waitFor({state:"attached"});
    assert.equal(await select.locator('option[value="new:uk"]').count(), 0, "the main garden's languages are not the orchard's");
    await select.selectOption("new:fr");
    await page.getByRole("heading", {name:"New translation", exact:true}).waitFor();
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).waitFor();
    await categories.getByRole("checkbox", {name:"Cider", exact:true}).and(page.locator(":checked")).waitFor();
    assert.deepEqual(await ticked(), ["Apples", "Cider"]);
    await title.fill("L’automne au verger");
    await save("Create draft", "Translation draft created.");
    assert.deepEqual(state.writes.map(({changes}) => [changes.locale, changes.term_ids]), [["fr", [id(21), id(23), id(24)]]]);
    // The editor goes on with the new edition without loading it again: its terms, new terms and uploads.
    await page.getByRole("heading", {name:"New translation", exact:true}).waitFor({state:"detached"});
    await categories.getByRole("checkbox", {name:"Pears", exact:true}).check();
    assert.deepEqual(await offered(), ["Apples", "Cider", "Pears"]);
    await tags.getByLabel("Tag name", {exact:true}).fill("Taille");
    await button("Add tag", tags).and(page.locator(":enabled")).click();
    await button("Remove tag: Taille", tags).waitFor();
    await button("Set featured image").click();
    const dialog = page.getByRole("dialog", {name:"Featured image", exact:true});
    await dialog.getByRole("tab", {name:"Upload files", exact:true}).click();
    await dialog.locator('input[type="file"]').setInputFiles({name:"verger.png", mimeType:"image/png", buffer:Buffer.from("picture")});
    await button("verger.png", dialog).waitFor();
    await button("Set featured image", dialog).click();
    assert.deepEqual([state.created[0].garden_id, state.files[0].garden_id], [orchard, orchard]);
    assert.equal(await page.getByText("Invalid garden_id parameter.").count(), 0);
    assert.deepEqual([...new Set(state.termReads)], [orchard]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

for (const account of ["administrator", "gardener"]) {
  test(`${account}: sections and pictures come from the garden of the page, and an upload goes there`, {timeout:120_000}, async () => {
    const {browser, page, state, errors, button, save} = await open(account, {blocks:[{id:id(302), type:"core.section", version:1, attrs:{section_id:id(32), revision:1}}]});
    try {
      await button("Set featured image").click();
      const dialog = page.getByRole("dialog", {name:"Featured image", exact:true});
      await button("apple-tree.png", dialog).waitFor();
      assert.equal(await button("logo.png", dialog).count(), 1, "a file shared with all gardens");
      assert.equal(await button("main-gate.png", dialog).count(), 0);
      await dialog.getByRole("tab", {name:"Upload files", exact:true}).click();
      await dialog.locator('input[type="file"]').setInputFiles({name:"basket.png", mimeType:"image/png", buffer:Buffer.from("picture")});
      await button("basket.png", dialog).waitFor();
      assert.deepEqual([state.files[0].name, state.files[0].garden_id], ["basket.png", orchard]);
      await button("Set featured image", dialog).click();
      await dialog.waitFor({state:"detached"});
      await save();
      assert.equal(state.writes[0].changes.featured_image_version_id, state.files[0].version_id);

      await page.locator(".ps-section-pin").filter({hasText:"Orchard opening hours"}).waitFor();
      await button("Choose reusable block").click();
      const saved = page.getByLabel("Saved reusable block", {exact:true});
      await saved.locator("option").nth(1).waitFor({state:"attached"});
      const titles = (await saved.locator("option").allTextContents()).join("\n");
      assert.match(titles, /Orchard opening hours/);
      assert.match(titles, /Shared address/);
      assert.doesNotMatch(titles, /Main opening hours/);
      assert.deepEqual(errors, []);
    } finally {await browser.close();}
  });
}

test("a page of the main garden keeps the main garden's lists", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, categories, offered, ticked, save} = await open("administrator", {where:main, term_ids:[id(11), id(13)]});
  try {
    await categories.getByRole("checkbox", {name:"Events", exact:true}).check();
    assert.deepEqual(await offered(), ["Events", "News"]);
    assert.deepEqual((await ticked()).sort(), ["Events", "News"]);
    const select = page.getByRole("combobox", {name:"Article languages", exact:true});
    await select.locator('option[value="new:uk"]').waitFor({state:"attached"});
    await button("Set featured image").click();
    const dialog = page.getByRole("dialog", {name:"Featured image", exact:true});
    await button("main-gate.png", dialog).waitFor();
    await button("Cancel", dialog).click();
    await save();
    assert.deepEqual(state.writes[0].changes.term_ids, [id(11), id(12), id(13)]);
    assert.deepEqual([...new Set(state.termReads)], [main]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
