import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// The Content types screens against a mocked API: the type list and settings with the per-type
// menu sections, the field group builder (field types, choices, conditional logic, flexible
// content, clone, save and merge), field groups of the other locations, and Import and export.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://types.localhost";
const id = number => `71000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const site = id(99);

function store() {
  const types = new Map([
    [id(1), {type:{type_id:id(1), namespace:"core", key:"post", label:"Post"}, version:3, fields:[]}],
    [id(2), {type:{type_id:id(2), namespace:"library", key:"book", label:"Book", settings:{plural_label:"Books"}}, version:7, settingsVersion:1,
      fields:[{id:id(10), key:"isbn", label:"ISBN", kind:"text", max_length:17}]}],
    [id(3), {type:{type_id:id(3), namespace:"site", key:"event", label:"Event", settings:{hide_from_menu:true}}, version:2, settingsVersion:1,
      fields:[{id:id(30), key:"rating", label:"Rating", kind:"integer", presentation:{control:"range", range_min:"0", range_max:"10", range_step:"1"}}]}],
  ]);
  const groups = new Map([["options/brand", {title:"Brand", version:2, fields:[{id:id(20), key:"tagline", label:"Tagline", kind:"text"}]}]]);
  return {types, groups};
}

async function openDesk(browser, {viewport = {width:1280, height:900}, styles = false, conflicts = {}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const data = store();
  const writes = [];
  const errors = [];
  const context = await browser.newContext({locale:"en-US", viewport});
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
    const body = method === "PUT" || method === "POST" ? request.postDataJSON() : undefined;
    if (method !== "GET") writes.push({method, path, body, tag:request.headers()["if-match"]});
    if (path === "/api/v1/session") return reply({username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin:"https://public.example"});
    if (path === "/api/v1/types" && method === "POST") {
      const {fields, ...type} = body;
      data.types.set(type.type_id, {type, fields, version:1});
      return reply({version:1, definition:{...body, site_id:site}}, 201);
    }
    if (path === "/api/v1/types") return reply({items:[...data.types.values()].map(entry => entry.type)});
    const settings = /^\/api\/v1\/types\/([^/]+)\/settings$/.exec(path);
    if (settings) {
      const entry = data.types.get(settings[1]);
      if (!entry) return reply({detail:"The resource was not found."}, 404);
      if (method === "PUT") {
        if (conflicts.settings && conflicts.settings-- > 0) return reply({detail:"These type settings have changed. Reload them before saving again."}, 412, {ETag:`"9"`});
        assert.equal(request.headers()["if-match"], `"${entry.settingsVersion ?? 0}"`);
        entry.settingsVersion = (entry.settingsVersion ?? 0) + 1;
        entry.type = {...entry.type, settings:body};
      }
      return reply({type_id:entry.type.type_id, version:entry.settingsVersion ?? 0, settings:entry.type.settings ?? {}});
    }
    const schema = /^\/api\/v1\/types\/([^/]+)$/.exec(path);
    if (schema) {
      const entry = data.types.get(schema[1]);
      if (!entry) return reply({detail:"The resource was not found."}, 404);
      if (method === "PUT") {
        if (conflicts.schema && conflicts.schema-- > 0) {
          entry.version++;
          entry.fields = [...entry.fields, {id:id(11), key:"publisher", label:"Publisher", kind:"text"}];
          return reply({detail:"This version has changed. Reload it before saving again."}, 412);
        }
        assert.equal(request.headers()["if-match"], `"${entry.version}"`);
        if (!entry.update) entry.version++;
        delete entry.update;
        entry.fields = body.fields;
      }
      const {type} = entry;
      return reply({version:entry.version, update:entry.update, definition:{site_id:site, type_id:type.type_id, namespace:type.namespace, key:type.key, label:type.label, fields:entry.fields}});
    }
    if (path === "/api/v1/options") return reply({items:[...data.groups].filter(([key]) => key.startsWith("options/")).map(([key, group]) => ({key:key.split("/")[1], title:group.title, version:group.version}))});
    const taxonomy = /^\/api\/v1\/taxonomy\/field-groups\/(category|tag)$/.exec(path);
    if (taxonomy) return reply({items:[...data.groups].filter(([key]) => key.startsWith(taxonomy[1] + "/")).map(([key, group]) => ({kind:taxonomy[1], key:key.split("/")[1], title:group.title, version:group.version}))});
    if (path === "/api/v1/user-field-groups") return reply({items:[]});
    const group = /^\/api\/v1\/field-groups\/([a-z]+)\/([a-z0-9-]+)$/.exec(path);
    if (group) {
      const key = `${group[1]}/${group[2]}`;
      const current = data.groups.get(key);
      if (method === "PUT") {
        const expected = Number(request.headers()["if-match"].replaceAll('"', ""));
        if ((current?.version ?? 0) !== expected) return reply({detail:"This field group has changed. Reload it before saving again."}, 412, {ETag:`"${current?.version ?? 0}"`});
        if (body.fields.some(field => field.key === "clash")) return reply({detail:"Saved values no longer fit this definition."}, 409);
        data.groups.set(key, {title:body.title, version:expected + 1, fields:body.fields});
      } else if (!current) {
        return reply({detail:"The field group was not found."}, 404);
      }
      const saved = data.groups.get(key);
      return reply({location:group[1], key:group[2], title:saved.title, version:saved.version, fields:saved.fields}, 200, {ETag:`"${saved.version}"`});
    }
    if (path === "/api/v1/site/reading") return reply({version:1, default_locale:"en", locales:[{locale:"en"}], posts_per_page:20, feed_items:20, feed_content:"links"});
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", error => errors.push(error.message));
  return {page, data, writes, errors, context};
}

const field = (scope, name) => scope.getByLabel(name, {exact:true});
const button = (scope, name) => scope.getByRole("button", {name, exact:true});
const group = (scope, name) => scope.getByRole("group", {name, exact:true});

test("content types: list, settings, per-type menu sections and a stale save", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser, {conflicts:{settings:1}});
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Content types");
    assert.equal(new URL(page.url()).pathname, "/admin/types");
    const list = page.getByRole("table", {name:"Content types list"});
    await list.getByRole("link", {name:"Book", exact:true}).waitFor();
    await list.getByRole("row").filter({hasText:"library/book"}).getByText("1", {exact:true}).waitFor();
    assert.equal(await list.getByText("/_pressprout/{locale}/archive/library/book", {exact:true}).count(), 1);
    // Book and Post have their own sections; Event is hidden from the menu.
    assert.equal(await menuEntry(page, "All Books").getAttribute("href"), "/admin/articles?type=book");
    assert.equal(await menuEntry(page, "Add new Book").getAttribute("href"), "/admin/articles/new?type=book");
    assert.equal(await menuEntry(page, "All posts").count(), 1);
    assert.equal(await menuEntry(page, "All Event").count(), 0);
    await page.getByRole("link", {name:"Hidden from the menu", exact:false}).click();
    await list.getByRole("link", {name:"Event", exact:true}).waitFor();
    assert.equal(await list.getByRole("link", {name:"Book", exact:true}).count(), 0);

    await page.goto(origin + `/admin/types/${id(2)}`);
    await page.getByRole("heading", {name:"Edit content type: Book"}).waitFor();
    assert.equal(await field(page, "Singular label").inputValue(), "Book");
    assert.equal(await field(page, "Singular label").getAttribute("readonly"), "");
    await field(page, "Plural label").fill("Novels");
    await field(page, "Menu label").fill(" Library");
    await page.getByText("Labels cannot start or end with spaces or contain line breaks.").waitFor();
    assert.equal(await button(page, "Save type").isDisabled(), true);
    await field(page, "Menu label").fill("Library");
    await field(page, "Menu position").fill("4");
    await page.getByRole("checkbox", {name:"Discussion", exact:true}).uncheck();
    await button(page, "Save type").click();
    await page.getByText("These type settings changed elsewhere. Reload them before saving again.").waitFor();
    assert.equal(writes.length, 1);
    await button(page, "Reload settings").click();
    await field(page, "Plural label").fill("Novels");
    await field(page, "Menu label").fill("Library");
    await field(page, "Menu position").fill("4");
    await page.getByRole("checkbox", {name:"Discussion", exact:true}).uncheck();
    await button(page, "Save type").click();
    await page.getByText("Type settings saved.", {exact:true}).waitFor();
    assert.deepEqual(writes.at(-1).body, {plural_label:"Novels", menu_label:"Library", menu_position:4,
      supports:["editor", "featured_image", "categories", "tags", "seo"]});
    assert.equal(writes.at(-1).tag, '"1"');
    assert.equal(data.types.get(id(2)).settingsVersion, 2);
    await menuEntry(page, "All Novels").waitFor();
    await menuEntry(page, "Library").first().waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("author credits add an ordered public text field once", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/types/fields/type/" + id(2));
    await button(page, "Add author credits").click();
    await group(page, "Author credits").waitFor();
    assert.equal(await button(page, "Add author credits").count(), 0);
    await button(page, "Save schema").click();
    await page.getByText("Schema updated.", {exact:true}).waitFor();
    const value = JSON.stringify(writes);
    assert.match(value, /"key":"author_credits"/);
    assert.match(value, /"text_editor":"textarea"/);
    assert.match(value, /"public":true/);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("register required fields and retry only settings", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser, {conflicts:{settings:1}});
    await page.goto(origin + "/admin/types/new");
    await field(page, "Type label").fill("Product");
    await button(page, "Next step").click();
    await page.getByRole("checkbox", {name:"Discussion", exact:true}).uncheck();
    await button(page, "Next step").click();
    await button(page, "Add field").first().click();
    await field(group(page, "New field"), "Field label").fill("SKU");
    const sku = group(page, "SKU");
    await sku.getByRole("tab", {name:"Validation"}).click();
    await field(sku, "Required").click();
    await button(page, "Create type").click();
    await button(page, "Retry settings").waitFor();
    await button(page, "Back").click();
    assert.equal(await page.getByRole("checkbox", {name:"Discussion", exact:true}).isChecked(), false);
    await button(page, "Next step").click();
    await button(page, "Retry settings").click();
    await page.getByText("Version 1", {exact:true}).waitFor();
    assert.deepEqual(writes.map(write => write.method), ["POST", "PUT", "PUT"]);
    assert.equal(writes[0].body.fields[0].required, true);
    assert.equal(writes[0].body.fields[0].key, "sku");
    assert.deepEqual(writes[1].body, writes[2].body);
    assert.equal(writes[2].body.archive_slug, "product");
    assert.equal(writes[2].body.supports.includes("discussion"), false);
    await button(page, "Add field").first().click();
    const added = group(page, "New field");
    await added.getByRole("tab", {name:"Validation"}).click();
    assert.equal(await field(added, "Required").isDisabled(), true);
    await added.getByRole("tab", {name:"General"}).click();
    await field(added, "Field type").selectOption({label:"Repeater"});
    await added.getByRole("tab", {name:"Validation"}).click();
    assert.equal(await field(added, "Minimum rows").isDisabled(), true);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("resume pending cleanup then edit conditional and hidden fields", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser);
    const entry = data.types.get(id(2));
    entry.fields.push({id:id(11), key:"format", label:"Format", kind:"text"}, {id:id(12), key:"old", label:"Old", kind:"text"});
    entry.update = {phase:"cleanup", base_version:6, target_version:7, definition:{...entry.type, site_id:site, fields:entry.fields}};
    await page.goto(origin + "/admin/types/fields/type/" + id(2));
    await page.getByText(/pending .*cleanup/).waitFor();
    await button(page, "Resume").click();
    await page.getByText("Schema updated.", {exact:true}).waitFor();
    assert.equal(writes[0].tag, '"7"');
    const isbn = group(page, "ISBN");
    await isbn.getByRole("button", {name:/^ISBN/}).click();
    await isbn.getByRole("tab", {name:"Conditional logic"}).click();
    await field(isbn, "Show this field only when").check();
    await field(group(isbn, "Group 1"), "Comparison value").fill("paper");
    await isbn.getByRole("tab", {name:"Validation"}).click();
    await field(isbn, "Required").click();
    const old = group(page, "Old");
    await old.getByRole("button", {name:/^Old/}).click();
    await old.getByRole("tab", {name:"Presentation"}).click();
    await field(old, "Hide from editor").click();
    await button(page, "Save schema").click();
    await page.getByText("Version 8", {exact:true}).waitFor();
    assert.equal(writes[1].body.fields[0].required, true);
    assert.equal(writes[1].body.fields[2].presentation.hidden, true);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("field group builder: types, choices, conditional logic, flexible content, clone and a merge", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser, {conflicts:{schema:1}});
    await page.goto(origin + `/admin/types/fields/type/${id(2)}`);
    await page.getByRole("heading", {name:"Book fields", exact:true}).waitFor();
    const isbn = group(page, "ISBN");
    // Rows start closed, as in ACF; the label opens the field's settings.
    assert.equal(await field(isbn, "Field name").count(), 0);
    await isbn.getByRole("button", {name:/^ISBN/}).click();
    assert.equal(await field(isbn, "Field type").isDisabled(), true, "an existing field keeps its type");
    await isbn.getByRole("tab", {name:"Validation", exact:true}).click();
    assert.equal(await field(isbn, "Required").isDisabled(), true);
    await isbn.getByRole("button", {name:"Close field", exact:true}).click();

    await button(page, "Add field").first().click();
    let added = group(page, "New field");
    await field(added, "Field type").selectOption({label:"Select"});
    // A new field's name follows its label until the name is edited.
    await field(added, "Field label").fill("Format");
    added = group(page, "Format");
    assert.equal(await field(added, "Field name").inputValue(), "format");
    const format = group(page, "Format");
    await field(format, "Choices").fill("paperback : Paperback\nhardcover : Hardcover\nhardcover");
    await format.getByText("Use distinct choice values.").waitFor();
    await field(format, "Choices").fill("paperback : Paperback\nhardcover : Hardcover");

    await button(page, "Add field").first().click();
    await field(group(page, "New field"), "Field type").selectOption({label:"True / False"});
    await field(group(page, "New field"), "Field name").fill("signed");
    const signed = group(page, "signed");
    await signed.getByRole("tab", {name:"Conditional logic", exact:true}).click();
    await field(signed, "Show this field only when").check();
    await field(group(signed, "Group 1"), "Condition field").selectOption({label:"Format"});
    await field(group(signed, "Group 1"), "Comparison value").fill("hardcover");

    // Browse fields: the type picker confirms its choice with Select field.
    await button(page, "Add field").first().click();
    await button(group(page, "New field"), "Browse fields").click();
    const picker = page.getByRole("dialog", {name:"Select field type"});
    await picker.getByRole("searchbox", {name:"Search field types"}).fill("flexible");
    await picker.getByRole("button", {name:/Flexible content/}).click();
    await button(picker, "Select field").click();
    await field(group(page, "New field"), "Field name").fill("sections");
    await page.getByRole("region", {name:"Layout 1", exact:true}).waitFor();
    await button(group(page, "sections"), "Add layout").click();
    await page.getByRole("region", {name:"Layout 2", exact:true}).waitFor();

    // Clone the Brand options page's tagline into the type.
    await button(page, "Clone fields").click();
    const clone = page.getByRole("region", {name:"Clone fields from another group"});
    await field(clone, "Source field group").selectOption({label:"Brand"});
    await clone.getByRole("checkbox", {name:/Tagline/}).check();
    await button(clone, "Clone selected fields").click();
    await group(page, "Tagline").waitFor();

    // Expand, collapse and reopen.
    // A reopened field keeps the settings tab it showed last.
    const settings = name => group(page, name).getByRole("tablist", {name:`Settings of ${name}`});
    await button(page, "Expand all fields").click();
    assert.equal(await settings("ISBN").isVisible(), true);
    assert.equal(await group(page, "ISBN").getByRole("tab", {name:"Validation", exact:true}).getAttribute("aria-selected"), "true");
    await button(page, "Collapse all fields").click();
    assert.equal(await settings("ISBN").count(), 0);
    await group(page, "ISBN").getByRole("button", {name:/^ISBN/}).click();
    assert.equal(await settings("ISBN").isVisible(), true);

    // Someone saved a publisher field meanwhile: keep the edits on top of it.
    await button(page, "Save schema").click();
    await button(page, "Keep my edits").click();
    await group(page, "Publisher").waitFor();
    await button(page, "Save schema").click();
    await page.getByRole("status").filter({hasText:"Schema updated."}).waitFor();
    const saved = data.types.get(id(2)).fields;
    const byKey = key => saved.find(entry => entry.key === key);
    assert.deepEqual(saved.map(entry => entry.key), ["isbn", "publisher", "format", "signed", "sections", "layout_1", "layout_2", "tagline"]);
    assert.deepEqual(byKey("format").choices, [{value:"paperback", label:"Paperback"}, {value:"hardcover", label:"Hardcover"}]);
    assert.equal(byKey("format").kind, "text");
    assert.deepEqual(byKey("signed").conditions, [[{field_id:byKey("format").id, operator:"==", value:"hardcover"}]]);
    assert.equal(byKey("signed").kind, "boolean");
    assert.deepEqual([byKey("sections").kind, byKey("sections").layout, byKey("sections").one_layout], ["container", "flexible", true]);
    assert.equal(byKey("layout_2").parent_id, byKey("sections").id);
    assert.notEqual(byKey("tagline").id, id(20), "a clone has its own identity");
    assert.equal(writes.filter(write => write.method === "PUT").at(-1).tag, '"8"', "the merged save names the newer version");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("a saved range can grow but not shrink", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser);
    await page.goto(origin + `/admin/types/fields/type/${id(3)}`);
    const rating = group(page, "Rating");
    await rating.getByRole("button", {name:/^Rating/}).click();
    await field(rating, "Maximum").fill("5");
    await button(page, "Save schema").click();
    await page.getByRole("alert").filter({hasText:"Rating: A saved range can only grow."}).waitFor();
    assert.equal(writes.filter(write => write.method === "PUT").length, 0);
    await field(rating, "Maximum").fill("20");
    await button(page, "Save schema").click();
    await page.getByRole("status").filter({hasText:"Schema updated."}).waitFor();
    assert.equal(data.types.get(id(3)).fields[0].presentation.range_max, "20");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("a saved field can be needed to publish, and a retired private one can be deleted", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser);
    const entry = data.types.get(id(3));
    entry.fields = [entry.fields[0], {id:id(41), key:"note", label:"Note", kind:"text", retired:true, public:true}, {id:id(42), key:"aside", label:"Aside", kind:"text"}];
    await page.goto(origin + `/admin/types/fields/type/${id(3)}`);
    const puts = () => writes.filter(write => write.method === "PUT").map(write => write.body);
    const save = async () => {
      const before = puts().length;
      await button(page, "Save schema").click();
      await page.getByRole("status").filter({hasText:"Schema updated."}).waitFor();
      assert.equal(puts().length, before + 1);
    };
    const aside = group(page, "Aside");
    await aside.getByRole("button", {name:/^Aside/}).click();
    await aside.getByRole("tab", {name:"Validation"}).click();
    assert.match(await aside.getByRole("link", {name:"Articles without a value"}).getAttribute("href"), new RegExp(`[?&]without=${id(42)}`));
    await field(aside, "Needed to publish").click();
    await save();
    assert.equal(entry.fields[2].required_to_publish, true);
    assert.equal(puts().at(-1).deleted_field_ids, undefined);

    // A field that pages may still show has to be made private first.
    const note = group(page, "Note");
    await note.getByRole("button", {name:/^Note/}).click();
    await note.getByRole("tab", {name:"Presentation"}).click();
    assert.equal(await button(note, "Delete field").isDisabled(), true);
    await note.getByLabel("Public in themes").uncheck();
    assert.equal(await button(note, "Delete field").isDisabled(), true);
    await save();
    page.once("dialog", dialog => { assert.match(dialog.message(), /“Note”.*Earlier versions keep its values/); dialog.dismiss(); });
    await button(note, "Delete field").click();
    assert.equal(await note.count(), 1);
    page.once("dialog", dialog => dialog.accept());
    await button(note, "Delete field").click();
    await note.waitFor({state:"detached"});
    await save();
    assert.deepEqual(puts().at(-1).deleted_field_ids, [id(41)]);
    assert.deepEqual(entry.fields.map(item => item.id), [entry.fields[0].id, id(42)]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Tab rows group the fields after them and save as editor tabs", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, errors} = await openDesk(browser);
    await page.goto(origin + `/admin/types/fields/type/${id(3)}`);
    await group(page, "Rating").waitFor();
    // "Add tab" adds a field under a new Tab row at the end.
    await button(page, "Add tab").click();
    const newTab = page.getByRole("group", {name:"Tab New tab", exact:true});
    await field(newTab, "Tab label").fill("Scores");
    await field(group(page, "New field"), "Field label").fill("Comment");
    // "Start a tab here" puts the first field under its own tab, in the same tab set.
    await group(page, "Rating").getByRole("button", {name:"Move", exact:true}).click();
    await button(page, "Start a tab here").click();
    const ratingTab = page.getByRole("group", {name:"Tab New tab", exact:true});
    await field(ratingTab, "Tab label").fill("Rating");
    await field(page.getByRole("group", {name:"Tab Rating", exact:true}), "Tab placement").selectOption("left");
    assert.equal(await field(page.getByRole("group", {name:"Tab Scores", exact:true}), "Tab placement").inputValue(), "left");
    // Removing the first tab leaves its field without one.
    await page.getByRole("group", {name:"Tab Rating", exact:true}).getByRole("button", {name:"Remove tab", exact:true}).click();
    assert.equal(await page.getByRole("group", {name:"Tab Rating", exact:true}).count(), 0);
    await button(page, "Save schema").click();
    await page.getByRole("status").filter({hasText:"Schema updated."}).waitFor();
    const [rating, comment] = data.types.get(id(3)).fields;
    assert.equal(rating.editor_tab, undefined);
    assert.equal(comment.key, "comment");
    assert.deepEqual([comment.editor_tab.label, comment.editor_tab.placement], ["Scores", "left"]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("private schema conflict keeps a newer group title and names omitted nested references", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data} = await openDesk(browser);
    const book = data.types.get(id(2));
    book.fields.push({id:id(50),key:"rows",kind:"container",layout:"repeater",label:"Rows"},
      {id:id(51),key:"note",kind:"text",label:"Note",parent_id:id(50)},
      {id:id(52),key:"image",kind:"reference",reference_editor:"image",label:"Cover photo",parent_id:id(50)});
    await page.goto(origin + "/admin/types/fields/options/brand");
    await button(page, "Expand all fields").click();
    await field(group(page,"Tagline"), "Field label").fill("Motto");
    Object.assign(data.groups.get("options/brand"), {title:"New brand", version:3});
    await button(page, "Save schema").click();
    await button(page, "Keep my edits").click();
    assert.equal(await field(page, "Field group title").inputValue(), "New brand");
    await button(page, "Clone fields").click();
    const clone = page.getByRole("region", {name:"Clone fields from another group"});
    await field(clone, "Source field group").selectOption("type/"+id(2));
    await clone.getByRole("checkbox", {name:/ISBN/}).check();
    assert.equal(await clone.getByText(/References are left out/).count(), 0);
    await clone.getByRole("checkbox", {name:/Rows/}).check();
    await clone.getByRole("status").filter({hasText:"Cover photo"}).waitFor();
    await button(clone, "Clone selected fields").click();
    await button(page, "Save schema").click();
    await page.getByText("Field group saved.").waitFor();
    const saved = data.groups.get("options/brand");
    assert.equal(saved.title, "New brand");
    assert.deepEqual(saved.fields.map(item => item.label), ["Motto", "ISBN", "Rows", "Note"]);
    await page.reload();
    await group(page,"Motto").waitFor();
    await field(page, "Field group title").fill("Local");
    Object.assign(saved, {title:"Remote", version:5});
    await button(page, "Save schema").click();
    await page.getByRole("alert").filter({hasText:/Both editors changed.*Remote/}).waitFor();
  } finally { await browser.close(); }
});

test("schema merge preserves the selected reference editor and concurrent label", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data} = await openDesk(browser, {conflicts:{schema:1}});
    const book = data.types.get(id(2));
    book.fields = [{id:id(10), key:"photo", kind:"reference", label:"Photo"}];
    await page.goto(origin + "/admin/types/fields/type/" + id(2));
    await button(page, "Expand all fields").click();
    await field(page, "Instructions").fill("Choose a portrait");
    await page.getByText("Stored as", {exact:true}).click();
    await field(page, "Reference editor").selectOption("image");
    book.fields[0].label = "Portrait";
    await button(page, "Save schema").click();
    await button(page, "Keep my edits").click();
    await group(page, "Portrait").waitFor();
    await button(page, "Save schema").click();
    await page.getByText("Schema updated.").waitFor();
    assert.equal(book.fields[0].reference_editor, "image");
    assert.equal(book.fields[0].instructions, "Choose a portrait");
    await page.reload();
    await group(page, "Portrait").waitFor();
    if (!await field(group(page, "Portrait"), "Reference editor").count()) await button(page, "Expand all fields").click();
    assert.equal(await field(group(page, "Portrait"), "Reference editor").inputValue(), "image");
  } finally { await browser.close(); }
});

test("field groups of options pages, terms and profiles, and import and export", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, data, writes, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/types/fields");
    const list = page.getByRole("table", {name:"Field groups list"});
    await list.getByRole("link", {name:"Brand", exact:true}).waitFor();
    await list.getByText("Content type is Book", {exact:true}).waitFor();
    await list.getByText("Options page", {exact:true}).waitFor();
    await page.getByRole("link", {name:"Add new field group", exact:true}).first().click();
    await field(page, "Location").selectOption({label:"Tag terms"});
    await field(page, "Field group title").fill("Season");
    await field(page, "Key").fill("Season");
    await button(page, "Create field group").click();
    await page.getByText("Enter a key of lowercase letters, digits and hyphens.").first().waitFor();
    await field(page, "Key").fill("season");
    await button(page, "Create field group").click();
    await page.getByRole("heading", {name:"Season", exact:true}).waitFor();
    assert.deepEqual(writes.at(-1), {method:"PUT", path:"/api/v1/field-groups/tag/season", body:{title:"Season", fields:[]}, tag:'"0"'});
    await page.getByText("Field group created.", {exact:true}).waitFor();
    assert.equal(await field(page, "Location").inputValue(), "Taxonomy term");

    await button(page, "Add field").first().click();
    const added = group(page, "New field");
    const types = await field(added, "Field type").locator("option").allTextContents();
    assert.ok(types.includes("Repeater") && !types.includes("Image") && !types.includes("Relationship"), types.join());
    assert.equal(await field(added, "Public in themes").count(), 0);
    await field(added, "Field name").fill("clash");
    await field(page, "Field group title").fill("Seasons");
    await button(page, "Save schema").click();
    await page.getByRole("alert").filter({hasText:"Saved values no longer fit this definition."}).waitFor();
    await field(group(page, "clash"), "Field name").fill("note");
    await button(page, "Save schema").click();
    await page.getByRole("status").filter({hasText:"Field group saved."}).waitFor();
    assert.deepEqual(data.groups.get("tag/season").title, "Seasons");
    assert.equal(data.groups.get("tag/season").version, 2);
    assert.equal(data.groups.get("tag/season").fields[0].key, "note");

    await openMenuEntry(page, "Import and export");
    await page.getByRole("heading", {name:"Export a field group"}).waitFor();
    const download = page.waitForEvent("download");
    await button(page, "Download JSON").click();
    const file = await download;
    assert.match(file.suggestedFilename(), /^pressprout-field-group-options-brand\.json$/);
    const exported = {format:"pressprout.field-group", version:1, location:"users", key:"author-card", title:"Author card",
      source_version:4, fields:[{id:id(30), key:"bio", label:"Biography", kind:"text", text_editor:"textarea"}]};
    await field(page, "Field group export file").setInputFiles({name:"group.json", mimeType:"application/json", buffer:Buffer.from(JSON.stringify(exported))});
    await page.getByText("Ready to create Author card.").waitFor();
    await button(page, "Import field group").click();
    await page.getByText("Field group imported.").waitFor();
    assert.deepEqual(data.groups.get("users/author-card").fields, exported.fields);
    await field(page, "Field group export file").setInputFiles({name:"group.json", mimeType:"application/json", buffer:Buffer.from("{}")});
    await page.getByText("Select a Pressprout field group export.").waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("type screens fit a phone in Ukrainian with the desk stylesheet", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors, context} = await openDesk(browser, {viewport:{width:390, height:844}, styles:true});
    await context.addInitScript(() => localStorage.setItem("pressprout.desk.language", "uk"));
    for (const address of ["/admin/types", `/admin/types/${id(2)}`, `/admin/types/fields/type/${id(2)}`, "/admin/types/fields"]) {
      await page.goto(origin + address);
      await page.locator("main h1").first().waitFor();
      await page.waitForTimeout(150);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      assert.ok(overflow <= 1, `${address} scrolls sideways by ${overflow}px`);
    }
    await page.goto(origin + `/admin/types/fields/type/${id(2)}`);
    await page.getByRole("heading", {name:"Поля: Book", exact:false}).or(page.getByRole("heading", {name:/Book/})).first().waitFor();
    await page.getByRole("button", {name:"Зберегти схему", exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
