import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry} from "./desk-menu.mjs";

// Pages › Page tree and Site sections against a mocked API: the menu entries under Pages, the
// shared tree with one state per language, keyboard moves saved against the tree version, a
// stale version, pages outside the tree, making a page a site section with inherited values,
// and a reader without menus or without content for every language.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://pages.localhost";
const id = number => `71000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const allCapabilities = ["content", "publish", "seo", "media", "menus", "taxonomy", "discussion", "forms", "themes", "analytics", "downloads", "users", "settings"];
const pageType = id(90), researcherType = id(91);

function treeStore() {
  const item = (number, locale, title, extra = {}) => ({content_id:id(number), locale, title, draft_revision:1, ...extra});
  const groups = new Map([
    [id(1), {translation_group_id:id(1), type_id:pageType, items:[item(101, "en", "Home", {published_revision:1, path:"/"}), item(102, "uk", "Головна", {published_revision:1, path:"/uk"})]}],
    [id(2), {translation_group_id:id(2), type_id:pageType, items:[item(103, "en", "Highly Cited Researchers", {published_revision:1, draft_revision:2, path:"/hcr"})]}],
    [id(3), {translation_group_id:id(3), type_id:pageType, items:[item(104, "en", "Methodology", {published_revision:1, path:"/hcr/method"}), item(105, "uk", "Методологія", {scheduled:true})]}],
    [id(4), {translation_group_id:id(4), type_id:pageType, items:[item(106, "en", "Questions")]}],
    [id(5), {translation_group_id:id(5), type_id:pageType, items:[item(107, "en", "About us", {published_revision:1, path:"/about"})]}],
  ]);
  // parent and order per placed group; group 5 is outside the tree.
  const placed = new Map([[id(1), {parent:undefined, ordinal:0}], [id(2), {parent:id(1), ordinal:0}], [id(3), {parent:id(2), ordinal:0}], [id(4), {parent:id(2), ordinal:1}]]);
  const sections = [];
  let version = 3;
  const children = parent => [...placed.entries()].filter(([, place]) => place.parent === parent).sort((a, b) => a[1].ordinal - b[1].ordinal).map(([group]) => group);
  const ordered = (parent = undefined) => children(parent).flatMap(group => [group, ...ordered(group)]);
  const read = () => ({version, sections, outside:[...groups.keys()].filter(group => !placed.has(group)).map(group => ({...groups.get(group), ordinal:0})),
    nodes:ordered().map(group => ({...groups.get(group), parent_group_id:placed.get(group).parent, ordinal:placed.get(group).ordinal}))});
  const renumber = parent => children(parent).forEach((group, index) => { placed.get(group).ordinal = index; });
  const place = (group, parent, position) => {
    const before = placed.get(group);
    placed.delete(group);
    if (before) renumber(before.parent);
    const siblings = children(parent);
    const at = Math.min(position, siblings.length);
    siblings.slice(at).forEach(other => { placed.get(other).ordinal += 1; });
    placed.set(group, {parent, ordinal:at});
    renumber(parent);
    version += 1;
  };
  return {read, place, groups, placed, sections, bump:() => { version += 1; }, get version() { return version; }};
}

const theme = {
  section_layouts:[{key:"campaign", label:"Campaign microsite", token_set:"campaign"}],
  token_sets:[{key:"campaign", label:"Campaign", values:{accent:"#00bb55"}}, {key:"wide", label:"Wide", values:{measure:"60rem"}}],
  tokens:[{key:"accent", type:"color", label:"Accent", value:"#556744"}, {key:"measure", type:"length", label:"Width", value:"42rem"}],
};

async function openDesk(browser, {capabilities = allCapabilities, locale, staleOnce = false, paged = false, styles = false, sections = true, viewport = {width:1280, height:900}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const store = treeStore();
  store.sectionsOn = sections;
  const writes = [];
  const errors = [];
  let stale = staleOnce;
  const context = await browser.newContext({locale:"en-US", viewport});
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
    const body = method === "PUT" || method === "POST" ? request.postDataJSON() : undefined;
    if (method !== "GET") writes.push({method, path, body, ifMatch:request.headers()["if-match"]});
    if (path === "/api/v1/session") return reply({username:"editor", role:"admin", capabilities, public_origin:"https://public.example",
      ...(locale ? {locale} : {}), modules:store.sectionsOn ? ["sections"] : [], site_languages:{default:"en", locales:["en", "uk", "fr"]}});
    if (path === "/api/v1/types") return reply({items:[{type_id:pageType, key:"page", namespace:"core", label:"Page", settings:{plural_label:"Pages"}},
      {type_id:researcherType, key:"researcher", namespace:"hcr", label:"Researcher"}]});
    if (path === "/api/v1/page-tree") {
      const tree = store.read();
      if (!store.sectionsOn) tree.sections = [];
      const type = url.searchParams.get("outside_type_id") ?? pageType;
      tree.outside = tree.outside.filter(group => group.type_id === type);
      if (type !== pageType && url.searchParams.has("outside_after")) return reply({title:"wrong cursor"}, 400);
      if (type !== pageType || !paged || !tree.outside.length || url.searchParams.get("outside_after") === id(0)) return reply(tree);
      const earlier = {translation_group_id:id(0), type_id:pageType, ordinal:0, items:[{content_id:id(110), locale:"en", title:"Earlier", draft_revision:1}]};
      return reply({...tree, outside:[earlier], outside_next:id(0), outside_truncated:true});
    }
    const node = /^\/api\/v1\/page-tree\/([^/]+)$/.exec(path);
    if (node && method === "DELETE") {
      if (store.sections.some(section => section.root_group_id === node[1])) return reply({type:"urn:pressprout:problem:site-section-root"}, 409);
      store.placed.delete(node[1]);
      store.bump();
      return reply({version:store.version});
    }
    if (node && method === "PUT") {
      if (node[1] === store.staleGroup) stale = true;
      if (stale) {
        stale = false;
        store.bump();
        return reply({type:"urn:pressprout:problem:stale", status:412, title:"stale"}, 412);
      }
      if (request.headers()["if-match"] !== `"${store.version}"`) return reply({title:"bad version"}, 500);
      store.place(node[1], body.parent_group_id, body.position);
      return reply({version:store.version});
    }
    if (path === "/api/v1/site-sections" && method === "GET") {
      await store.delaySections;
      return reply({sections:store.sections, theme});
    }
    if (path === "/api/v1/site-sections" && method === "POST") {
      const section = {key:body.key, root_group_id:body.root_group_id, layout:body.layout || undefined, token_set:body.token_set || undefined,
        navigation:body.navigation || undefined, menu_key:body.menu_key || undefined, type_ids:body.type_ids, version:1};
      store.sections.push(section);
      store.bump();
      return reply(section, 201);
    }
    if (path.startsWith("/api/v1/site-sections/") && method === "PUT") {
      const section = store.sections.find(item => path.endsWith("/" + item.key));
      if (request.headers()["if-match"] !== `"${section.version}"`) return reply({type:"urn:pressprout:problem:stale", status:412, title:"stale"}, 412);
      if (body.expected_tree_version !== store.version) return reply({type:"urn:pressprout:problem:section-tree-changed"}, 409);
      store.bump();
      Object.assign(section, body, {version:store.version});
      return reply(section);
    }
    if (path === "/api/v1/navigation/fr") return reply({items:[{key:"sommaire", name:"Sommaire"}]});
    if (path.startsWith("/api/v1/navigation/")) return reply(url.searchParams.get("after") === "first"
      ? {items:[{key:"hcr-nav", name:"HCR navigation"}]} : {items:[{key:"first", name:"First menu"}], next:"first"});
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  page.on("pageerror", error => errors.push(error.message));
  return {page, store, writes, errors, context};
}

const treeTitles = page => page.locator(".ps-page-tree .rc-sortable-tree-row .ps-page-tree-title strong").allInnerTexts();

test("page tree: interrupted refresh blocks edits and keyboard moves retain focus", async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const {page, store, errors} = await openDesk(browser);
  try {
    for (const number of [1,2,3,4]) store.place(id(number), undefined, number - 1);
    await page.goto(origin + "/admin/pages/tree");
    const row = page.locator(`[data-page-tree-node="${id(4)}"]`);
    await row.waitFor();
    await page.route(origin + "/api/v1/page-tree", route => route.fulfill({status:503, json:{title:"Unavailable"}}), {times:1});
    await page.getByRole("button", {name:"Remove Highly Cited Researchers from the tree"}).click();
    await page.getByText("Could not load the page tree.").waitFor();
    assert.equal(await page.locator("[data-move]:enabled").count(), 0);
    await page.getByRole("button", {name:"Retry"}).click();
    await row.waitFor();
    assert.deepEqual(await treeTitles(page), ["Home", "Methodology", "Questions"]);
    await page.route(origin + "/api/v1/page-tree/" + id(4), async route => {
      await new Promise(resolve => setTimeout(resolve, 100));
      await route.fallback();
    });
    await row.locator('[data-move="up"]').focus();
    for (const position of [2,1]) {
      await page.keyboard.press("Enter");
      await page.getByRole("status").filter({hasText:`Position ${position}.`}).waitFor({state:"attached"});
      await row.locator("[data-move]:focus").waitFor();
      assert.equal(await row.locator(":focus").getAttribute("data-move"), position === 2 ? "up" : "down");
    }
    assert.deepEqual(await treeTitles(page), ["Questions", "Home", "Methodology"]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("page tree: shared languages, keyboard moves, a stale version and pages outside the tree", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser, {staleOnce:true, paged:true});
    await page.goto(origin + "/admin/pages/tree");
    await page.getByRole("heading", {name:"Page tree", exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Page tree").getAttribute("aria-current"), "page");
    assert.equal(await menuEntry(page, "Site sections").count(), 1);
    await page.getByRole("list", {name:"Page structure", exact:true}).waitFor();
    assert.deepEqual(await treeTitles(page), ["Home", "Highly Cited Researchers", "Methodology", "Questions"]);
    // One state per site language, named for screen readers.
    const method = page.locator('[data-page-tree-node="' + id(3) + '"]');
    assert.equal(await method.getByText("English: Published", {exact:true}).count(), 1);
    assert.equal(await method.getByText("Українська: Scheduled", {exact:true}).count(), 1);
    const hcr = page.locator('[data-page-tree-node="' + id(2) + '"]');
    assert.equal(await hcr.getByText("English: Changed since publication", {exact:true}).count(), 1);
    assert.equal(await hcr.getByText("Українська: Not translated", {exact:true}).count(), 1);
    // Titles follow the chosen language, falling back to the default.
    await page.getByRole("radio", {name:"Українська", exact:true}).check();
    assert.deepEqual(await treeTitles(page), ["Головна", "Highly Cited Researchers", "Методологія", "Questions"]);
    await page.getByRole("radio", {name:"English", exact:true}).check();

    // The first move meets a newer tree: nothing is saved and the tree reloads.
    await page.locator('[data-page-tree-node="' + id(4) + '"] [data-move="up"]').click();
    await page.getByText("The tree changed while you were moving a page. Your move was not saved; try again.", {exact:true}).waitFor();
    assert.deepEqual(await treeTitles(page), ["Home", "Highly Cited Researchers", "Methodology", "Questions"]);
    await page.locator('[data-page-tree-node="' + id(4) + '"] [data-move="up"]').click();
    await page.getByRole("status").filter({hasText:"Questions is now under Highly Cited Researchers."}).waitFor({state:"attached"});
    await page.waitForFunction(() => document.querySelectorAll(".ps-page-tree .ps-page-tree-title strong")[2]?.textContent === "Questions");
    const moved = writes.filter(write => write.method === "PUT");
    assert.deepEqual(moved.at(-1), {method:"PUT", path:`/api/v1/page-tree/${id(4)}`, body:{parent_group_id:id(2), position:0}, ifMatch:'"4"'});
    await page.locator('[data-page-tree-node="' + id(3) + '"] [data-move="out"]').click();
    await page.waitForFunction(() => document.querySelectorAll(".ps-page-tree-item[data-depth='1']").length === 2);
    assert.deepEqual(writes.filter(write => write.method === "PUT").at(-1).body, {parent_group_id:id(1), position:1});

    // A page outside the tree joins at the end of the top level.
    const outside = page.getByRole("table", {name:"Pages outside the tree", exact:true});
    await outside.getByText("Earlier", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Next page"}).first().click();
    await outside.getByText("About us", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Add About us to the tree", exact:true}).click();
    await page.getByText("Every page is in the tree.", {exact:true}).waitFor();
    assert.equal((await treeTitles(page)).at(-1), "About us");
    assert.equal(writes.filter(write => write.method === "PUT").at(-1).body.parent_group_id, undefined);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("page tree: place a custom type under a page and keep the filter across writes", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes, errors} = await openDesk(browser, {paged:true});
    page.setDefaultTimeout(15_000);
    for (const [n, title] of [[6, "Jane Doe"], [7, "Sam Lee"], [8, "Jean Paul"]]) {
      store.groups.set(id(n), {translation_group_id:id(n), type_id:researcherType,
        items:[{content_id:id(110 + n), locale:"en", title, draft_revision:1}]});
    }
    await page.goto(origin + "/admin/pages/tree");
    const outside = page.locator(".ps-page-tree-outside");
    const filter = page.getByRole("combobox", {name:"Content type", exact:true});
    const parent = page.getByRole("combobox", {name:"Add under", exact:true});
    await page.getByRole("button", {name:"Next page"}).first().click();
    await outside.getByText("About us", {exact:true}).waitFor();
    await outside.locator("tbody input[type=checkbox]").check();
    await parent.selectOption({label:"Home › Highly Cited Researchers"});
    await filter.selectOption(researcherType);
    await outside.getByText("Jane Doe", {exact:true}).waitFor();
    assert.equal(await outside.getByText("About us").count(), 0);
    assert.equal(await outside.locator("input:checked").count(), 0);
    await page.getByRole("button", {name:"Add Jane Doe to the tree", exact:true}).click();
    await page.locator(`[data-page-tree-node="${id(6)}"]`).getByText("Type: Researcher").waitFor();
    assert.equal(await filter.inputValue(), researcherType);
    assert.equal(store.placed.get(id(6)).parent, id(2));
    assert.equal(await outside.getByText("Jane Doe").count(), 0);
    const rows = outside.locator("tbody input[type=checkbox]");
    await rows.nth(0).check();
    await page.getByRole("combobox", {name:"Bulk actions"}).first().selectOption("add");
    await rows.nth(1).check();
    await page.getByRole("button", {name:"Apply", exact:true}).first().click();
    await page.getByText("No results found.", {exact:true}).waitFor();
    assert.deepEqual(writes.map(write => write.body.parent_group_id), [id(2), id(2), id(2)]);
    assert.deepEqual(writes.map(write => write.ifMatch), ['"3"', '"4"', '"5"']);
    await filter.selectOption("");
    await outside.getByText("Earlier", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("page tree: bulk placement respects remaining capacity and reports a competing edit", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, writes, errors} = await openDesk(browser);
    page.setDefaultTimeout(20_000);
    store.placed.delete(id(4));
    const rows = page.locator(".ps-page-tree-outside tbody input[type=checkbox]");
    const apply = page.getByRole("button", {name:"Apply", exact:true}).first();
    const selectBoth = async () => {
      await rows.nth(0).check();
      await page.getByRole("combobox", {name:"Bulk actions"}).first().selectOption("add");
      await rows.nth(1).check();
    };
    store.staleGroup = id(5);
    await page.goto(origin + "/admin/pages/tree");
    await selectBoth();
    await apply.click();
    await page.getByText("Added 1 of 2 pages. Could not add “About us”. The tree changed. Review the updated tree and try again.").waitFor();
    await page.getByText("Spaces left in the tree: 1996", {exact:true}).waitFor();
    assert.deepEqual(writes.map(write => write.ifMatch), ['"3"', '"4"']);
    assert.ok(store.placed.has(id(4)));
    store.placed.delete(id(4));
    for (let n = 6; n < 2002; n++) {
      store.groups.set(id(n), {translation_group_id:id(n), type_id:pageType, items:[]});
      store.placed.set(id(n), {ordinal:n});
    }
    await page.reload();
    await page.getByText("Spaces left in the tree: 1", {exact:true}).waitFor();
    await selectBoth();
    await page.getByText(/Select fewer pages/).waitFor();
    assert.ok(await apply.isDisabled());
    assert.equal(writes.length, 2);
    await rows.nth(1).uncheck();
    await apply.click();
    await page.getByText("The page tree is full.", {exact:true}).waitFor();
    assert.equal(store.placed.size, 2000);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("site sections: make a page a section and see what its pages inherit", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, writes, errors} = await openDesk(browser, {styles:true});
    await page.goto(origin + "/admin/pages/tree");
    await page.getByRole("link", {name:"Make Highly Cited Researchers a site section", exact:true}).click();
    await page.getByRole("heading", {name:"New site section", exact:true}).waitFor();
    assert.equal(await page.getByLabel("Root page").inputValue(), id(2));
    assert.equal(await page.getByLabel("Key").inputValue(), "highly-cited-researchers");
    await page.getByLabel("Key").fill("hcr");
    await page.getByLabel("Layout").selectOption("campaign");
    // The layout's token set applies until the section picks its own.
    const values = page.getByRole("table").filter({hasText:"Setting"});
    await values.getByRole("row", {name:/Token set Campaign The layout's token set \(campaign\)/}).waitFor();
    await page.getByLabel("Token set").selectOption("wide");
    await values.getByRole("row", {name:/Token set Wide This section/}).waitFor();
    await page.getByRole("radio", {name:"Saved menu", exact:true}).check();
    await page.getByRole("combobox", {name:"Menu", exact:true}).selectOption("hcr-nav");
    await values.getByRole("row", {name:/Navigation Menu hcr-nav This section/}).waitFor();
    await page.getByRole("checkbox", {name:"Researcher", exact:true}).check();
    await page.getByRole("button", {name:"Create site section", exact:true}).click();
    await page.getByRole("heading", {name:"Site section hcr", exact:true}).waitFor();
    assert.deepEqual(writes.find(write => write.method === "POST").body, {expected_tree_version:3, key:"hcr", root_group_id:id(2), layout:"campaign", token_set:"wide",
      navigation:"menu", menu_key:"hcr-nav", type_ids:[researcherType]});

    // The tree marks the root and the pages below it.
    await page.goto(origin + "/admin/pages/tree");
    await page.locator('[data-page-tree-node="' + id(2) + '"]').getByText("Site section · hcr", {exact:true}).waitFor();
    assert.equal(await page.locator('[data-page-tree-node="' + id(3) + '"]').getByText("In site section hcr", {exact:true}).count(), 1);
    await page.goto(origin + "/admin/pages/sections");
    await page.getByRole("table", {name:"Site sections", exact:true}).getByText("Campaign microsite", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("site sections: refresh inheritance after a parent edit and a move without losing choices", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store} = await openDesk(browser);
    store.sections.push({key:"home", root_group_id:id(1), token_set:"wide", type_ids:[], version:1},
      {key:"parent", root_group_id:id(2), token_set:"wide", type_ids:[], version:2},
      {key:"child", root_group_id:id(3), token_set:"campaign", type_ids:[], version:3});
    await page.goto(origin + "/admin/pages/sections/edit/child");
    await page.getByLabel("Token set").selectOption("");
    const save = page.getByRole("button", {name:"Save section"});
    await page.getByRole("row", {name:/Token set Wide Site section parent/}).waitFor();
    store.sections[1].token_set = "campaign";
    store.bump();
    await save.click();
    await page.getByText(/Review the updated inherited settings/).waitFor();
    await page.getByRole("row", {name:/Token set Campaign Site section parent/}).waitFor();
    store.place(id(3), id(1), 1);
    await save.click();
    await page.getByRole("row", {name:/Token set Wide Site section home/}).waitFor();
    assert.equal(store.sections[2].token_set, "campaign");
    await save.click();
    await page.getByText("Site section saved.").waitFor();
    assert.equal(store.sections[2].token_set, "");
  } finally { await browser.close(); }
});

test("site sections: reload a conflict from another tab before editing again", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, context, store, writes} = await openDesk(browser);
    store.sections.push({key:"hcr", root_group_id:id(2), navigation:"menu", menu_key:"first", type_ids:[], version:1});
    const other = await context.newPage();
    await page.goto(origin + "/admin/pages/sections/hcr");
    await page.getByLabel("Layout").selectOption("campaign");
    await other.goto(origin + "/admin/pages/sections/edit/hcr");
    await other.getByRole("combobox", {name:"Menu", exact:true}).selectOption("hcr-nav");
    await other.getByRole("button", {name:"Save section"}).click();
    await other.getByText("Site section saved.").waitFor();
    const save = page.getByRole("button", {name:"Save section"});
    await save.click();
    let release;
    store.delaySections = new Promise(resolve => { release = resolve; });
    await page.getByRole("button", {name:"Reload", exact:true}).click();
    await page.getByText("Loading site sections…").waitFor();
    assert.equal(await save.count(), 0);
    release();
    assert.equal(await page.getByRole("combobox", {name:"Menu", exact:true}).inputValue(), "hcr-nav");
    assert.equal(await page.getByLabel("Layout").inputValue(), "");
    assert.ok(await save.isDisabled());
    await page.getByLabel("Layout").selectOption("campaign");
    await save.click();
    await page.getByText("Site section saved.").waitFor();
    assert.equal(writes.at(-1).ifMatch, '"4"');
    assert.equal(writes.at(-1).body.menu_key, "hcr-nav");
  } finally {
    await browser.close();
  }
});

test("site sections: edit the key new and bind a French-only menu", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store} = await openDesk(browser);
    await page.goto(origin + "/admin/pages/sections/new?root=" + id(2));
    await page.getByLabel("Key").fill("new");
    await page.getByRole("radio", {name:"Saved menu", exact:true}).check();
    await page.getByLabel("Menu language").selectOption("fr");
    await page.getByRole("combobox", {name:"Menu", exact:true}).selectOption("sommaire");
    await page.getByRole("button", {name:"Create site section"}).click();
    const heading = page.getByRole("heading", {name:"Site section new", exact:true});
    await heading.waitFor();
    assert.equal(store.sections[0].menu_key, "sommaire");
    await page.goto(origin + "/admin/pages/sections");
    await page.getByRole("link", {name:"new", exact:true}).click();
    await heading.waitFor();
    await page.goto(origin + "/admin/pages/tree");
    await page.getByRole("link", {name:"Section settings for Highly Cited Researchers"}).click();
    await heading.waitFor();
    await page.getByLabel("Token set").selectOption("wide");
    await page.getByRole("button", {name:"Save section"}).click();
    await page.getByText("Site section saved.").waitFor();
    assert.equal(store.sections[0].token_set, "wide");
    assert.equal(store.sections[0].menu_key, "sommaire");
  } finally {
    await browser.close();
  }
});

test("readers without menus or without content for every language", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const editor = await openDesk(browser, {capabilities:["content", "seo", "media", "taxonomy", "discussion", "forms"]});
    await editor.page.goto(origin + "/admin/pages/sections/new?root=" + id(2));
    await editor.page.getByRole("heading", {name:"New site section", exact:true}).waitFor();
    assert.ok(await editor.page.getByRole("radio", {name:"Saved menu", exact:true}).isDisabled());
    await editor.page.getByText("Showing a saved menu needs the menus capability.", {exact:true}).waitFor();
    assert.ok(await editor.page.getByRole("radio", {name:"Pages in this section", exact:true}).isEnabled());
    await editor.context.close();

    const translator = await openDesk(browser, {capabilities:["content", "seo"], locale:"uk"});
    await translator.page.goto(origin + "/admin/pages/tree");
    await translator.page.getByText("You can read the page tree. Changing it needs content access for every language.", {exact:true}).waitFor();
    await translator.page.getByRole("list", {name:"Page structure", exact:true}).waitFor();
    assert.equal(await translator.page.locator("[data-move]").count(), 0);
    assert.equal(await translator.page.getByRole("combobox", {name:"Add under"}).count(), 0);
    await translator.page.getByRole("combobox", {name:"Content type", exact:true}).selectOption(researcherType);
    await translator.page.getByText("No results found.", {exact:true}).waitFor();
    assert.equal(await translator.page.getByRole("button", {name:"Add About us to the tree", exact:true}).count(), 0);
    assert.deepEqual([...editor.errors, ...translator.errors], []);
  } finally {
    await browser.close();
  }
});

test("with site sections off the tree stays and section settings disappear", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, store, errors} = await openDesk(browser, {sections:false});
    store.sections.push({key:"method", root_group_id:id(3), type_ids:[], version:1});
    await page.goto(origin + "/admin/pages/tree");
    await page.getByRole("list", {name:"Page structure", exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Page tree").count(), 1);
    assert.equal(await menuEntry(page, "Site sections").count(), 0);
    assert.equal(await page.getByRole("link", {name:"Site sections", exact:true}).count(), 0);
    assert.equal(await page.getByRole("link", {name:/^Make .* a site section$/}).count(), 0);
    assert.ok(await page.locator("[data-move]").count() > 0);
    await page.getByRole("button", {name:"Remove Methodology from the tree"}).click();
    await page.getByText(/A site administrator can re-enable Site sections/).waitFor();
    await page.getByRole("button", {name:"Remove Questions from the tree"}).click();
    await page.getByRole("button", {name:"Add Questions to the tree"}).waitFor();
    store.sectionsOn = true;
    await page.reload();
    await page.locator('[data-page-tree-node="' + id(3) + '"]').getByText("Site section · method").waitFor();
    assert.equal(await page.getByRole("button", {name:"Remove Methodology from the tree"}).count(), 0);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("the tree and section screens fit a phone without horizontal scrolling", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, {styles:true, viewport:{width:360, height:800}});
    const fits = async name => {
      const metrics = await page.evaluate(() => ({viewport:innerWidth, document:document.documentElement.scrollWidth}));
      assert.ok(metrics.document <= metrics.viewport + 1, `${name} overflows: ${JSON.stringify(metrics)}`);
    };
    await page.goto(origin + "/admin/pages/tree");
    await page.getByRole("list", {name:"Page structure", exact:true}).waitFor();
    await fits("Page tree");
    await page.goto(origin + "/admin/pages/sections/new?root=" + id(2));
    await page.getByRole("heading", {name:"New site section", exact:true}).waitFor();
    await page.getByLabel("Layout").selectOption("campaign");
    await fits("New site section");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
