import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// Wave 7 block editor additions on a mocked desk: inline images in the classic editor, document
// undo and redo, dragging blocks on the canvas and in the list view, the "/" menu, and saved patterns.

const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://blocks-plus.localhost";
const run = text => [{type:"text", text}];

let bundle;
async function deskBundle() {
  bundle ??= build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"blocks-plus-test", external:["/admin/*"]}).then(({outputFiles}) => ({
    javascript:outputFiles.find(file => file.path.endsWith("main.js")).text,
    css:outputFiles.find(file => file.path.endsWith("desk.css")).text,
  }));
  return bundle;
}

async function desk(sectionCopy) {
  const {javascript, css} = await deskBundle();
  const post = {type_id:id(1), key:"post", label:"Post", namespace:"core"};
  const book = {type_id:id(2), key:"book", label:"Book", namespace:"library", settings:{plural_label:"Books", editor:"block", supports:["editor", "categories"]}};
  const classicID = id(10), blockID = id(20);
  const articles = {
    [classicID]:{content_id:classicID, type_id:post.type_id, type_key:"post", locale:"en", title:"Sowing notes", slug:"sowing-notes", version:3,
      draft_revision:3, generation:1, visibility:"public", schema_version:1, values:[], term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, blocks:[
        {id:id(101), type:"core.paragraph", version:1, attrs:{text:"First paragraph."}},
        {id:id(102), type:"core.paragraph", version:1, attrs:{text:"Second paragraph."}},
      ]}},
    [blockID]:{content_id:blockID, type_id:book.type_id, type_key:"book", locale:"en", title:"How to read a seed packet", slug:"seed-packet", version:3,
      draft_revision:3, generation:1, visibility:"public", schema_version:1, values:[], term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, list_blocks:[id(304)], blocks:[
        {id:id(301), type:"core.paragraph", version:1, attrs:{text:"A seed packet tells you when to sow."}},
        {id:id(302), type:"core.heading", version:1, attrs:{level:2, text:"Spacing"}},
        {id:id(303), type:"core.paragraph", version:1, attrs:{text:"Thin seedlings early."}},
        {id:id(304), type:"core.list", version:1, attrs:{ordered:false, items:[{id:id(305), content:run("Water daily")}, {id:id(306), content:run("Feed weekly")}]}},
      ]}},
  };
  if (sectionCopy) {
    const body = articles[blockID].body;
    body.blocks.push({id:id(307), type:"core.section", version:1, attrs:{section_id:id(805), revision:1}});
    body.design = {[id(302)]:{anchor:"spacing", padding:{top:"l"}, text:{size:"xl"}}, [id(307)]:{anchor:"nested"}};
  }
  const state = {writes:[], errors:[], patterns:[], patternRequests:[], preferences:{version:0, preferences:{}}};
  const media = (number, name) => ({file_id:id(500 + number), version_id:id(600 + number), name, bytes:48211, detected_type:"image/jpeg", editorial:true,
    featured_rendition:true, inline_rendition:true});
  const library = [media(1, "seed-packet.jpg"), media(2, "seedlings.jpg")];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
  await context.route(origin + "/**", route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
    const reply = (json, status = 200) => route.fulfill({json, status});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
    if (path === "/api/v1/session") return reply({username:"marta", role:"admin", site_id:id(9), user_id:id(8), capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
        public_origin:"https://garden.example"});
    if (path === "/api/v1/session/preferences/editor") {
      if (method === "PUT") state.preferences = {version:state.preferences.version + 1, preferences:request.postDataJSON()};
      return reply(state.preferences);
    }
    if (path === "/api/v1/types") return reply({items:[post, book, {type_id:id(3), key:"reusable-section", label:"Section", namespace:"core"}]});
    if (path === `/api/v1/content/${id(805)}/revisions/1`) return reply({title:"Approved copy"});
    if (path === `/api/v1/content/${id(805)}/revisions/2`) return reply({title:"Unfinished"});
    if (path === "/api/v1/sections") return reply({items:[{content_id:id(805), title:"Unfinished", revision:2, approved:false,
      latest_approved:{title:"Approved copy", revision:1}}]});
    if (path.startsWith("/api/v1/sections/")) {
      const locale = url.searchParams.get("locale");
      if (locale === "en" && path === `/api/v1/sections/${id(805)}/revisions/1/copy`) return reply({body:sectionCopy ?? {blocks:[]}});
      if (locale === "fr" && path === `/api/v1/sections/${id(801)}/revisions/1/copy`) return reply({body:{blocks:[]}});
      return reply({title:"Unavailable"}, 404);
    }
    for (const type of [post, book]) {
      if (path === `/api/v1/types/${type.type_id}`) return reply({version:1, definition:{...type, fields:[]}});
      if (path === `/api/v1/types/${type.type_id}/settings`) return reply({type_id:type.type_id, version:type.settings ? 1 : 0, settings:type.settings ?? {}});
    }
    if (sectionCopy && path === "/api/v1/layouts") return reply({layouts:[], design:{font_sizes:["m","xl"], spacing:["m","l"],
      blocks:{supports:["padding","text","anchor"]}}});
    if (path === "/api/v1/content") return reply({items:Object.values(articles), total:2, page:1});
    const article = /^\/api\/v1\/content\/([^/]+)$/.exec(path);
    if (article && articles[article[1]]) {
      if (method === "PUT") {
        const changes = request.postDataJSON();
        state.writes.push(changes);
        articles[article[1]] = {...articles[article[1]], ...changes, version:articles[article[1]].version + 1, draft_revision:articles[article[1]].draft_revision + 1};
      }
      return reply(articles[article[1]]);
    }
    // Saved patterns, versioned like the real API.
    if (path === "/api/v1/block-patterns") {
      if (method === "POST") {
        const {title, document} = request.postDataJSON();
        state.patternRequests.push({method, title, document});
        const pattern = {id:id(700 + state.patterns.length + 1), title, block_types:document.blocks.map(block => block.type), can_manage:true,
          created_at:"2026-11-29T10:00:00Z", updated_at:"2026-11-29T10:00:00Z", version:1, document};
        state.patterns.push(pattern);
        return reply(pattern, 201);
      }
      return reply({items:state.patterns.map(({document: _document, ...summary}) => summary)});
    }
    const saved = /^\/api\/v1\/block-patterns\/([^/]+)$/.exec(path);
    if (saved) {
      const pattern = state.patterns.find(entry => entry.id === saved[1]);
      if (!pattern) return reply({title:"Not found"}, 404);
      const tag = request.headers()["if-match"];
      if (method !== "GET") state.patternRequests.push({method, tag, body:request.postDataJSON?.() ?? null});
      if (method !== "GET" && tag !== `"${pattern.version}"`) return reply({title:"stale"}, 412);
      if (method === "PATCH") Object.assign(pattern, {title:request.postDataJSON().title, version:pattern.version + 1});
      if (method === "DELETE") {
        state.patterns.splice(state.patterns.indexOf(pattern), 1);
        return route.fulfill({status:204});
      }
      return reply(pattern);
    }
    if (path === "/api/v1/media/selections" || path === "/api/v1/media/selections/summaries") return reply({items:library});
    const texts = /^\/api\/v1\/media\/versions\/([^/]+)\/texts$/.exec(path);
    if (texts) return reply({version_id:texts[1], locale:url.searchParams.get("locale"),
      alt:texts[1] === id(601) ? "Seed packet front" : "Seedlings in a tray", caption:texts[1] === id(601) ? "Spring sowing" : "Two true leaves", revision:1});
    if (path.endsWith("/preview") || path.endsWith("/schedule") || path.endsWith("/thumbnail")) return reply({title:"Not found"}, 404);
    return reply({items:[], layouts:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", error => state.errors.push(error.message));
  return {browser, page, state, classicID, blockID};
}

const button = (page, name, within = page) => within.getByRole("button", {name, exact:true});

for (const action of ["Detach reusable block", "Copy block content"]) test(`${action} preserves block design and duplicating keeps only unique anchors`, async () => {
  // The server expands nested sections and remaps their IDs before responding.
  const section = {blocks:[
    {id:id(401), type:"core.heading", version:1, attrs:{level:2, text:"Nested heading"}},
    {id:id(402), type:"core.list", version:1, attrs:{ordered:false, items:[{id:id(403), content:run("Sow indoors")}]}}
  ], list_blocks:[id(402)], design:{[id(401)]:{anchor:"nested", text:{size:"xl"}}, [id(402)]:{anchor:"spacing", padding:{top:"m"}}}};
  const {browser, page, state, blockID} = await desk(section);
  try {
    const save = async () => {
      const saved = page.waitForResponse(response => response.request().method() === "PUT" && response.url().endsWith(blockID));
      await button(page, "Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
      await saved;
      return state.writes.at(-1).body;
    };
    await page.goto(`${origin}/admin/articles/${blockID}`);
    if (action === "Copy block content") {
      await button(page, "Choose reusable block").click();
      await page.getByLabel("Saved reusable block", {exact:true}).selectOption({label:"Approved copy · Revision 1 · Approved"});
    }
    await button(page, action).click();
    const local = page.locator(`[data-block-id="${id(401)}"]`).first();
    await local.waitFor();
    const tools = page.getByRole("toolbar", {name:"Document tools", exact:true});
    await button(page, "Undo", tools).click();
    await local.waitFor({state:"detached"});
    await button(page, "Redo", tools).click();
    await local.waitFor();
    await page.getByRole("group", {name:"Block 2: Heading", exact:true}).locator("textarea").click();
    await button(page, "Options", page.getByRole("toolbar", {name:"Block tools", exact:true})).click();
    await page.getByRole("menuitem", {name:"Duplicate", exact:true}).click();
    const body = await save(), copyID = body.blocks[2].id;
    assert.deepEqual(body.list_blocks, [id(304), id(402)]);
    assert.deepEqual(body.design, {
      [id(302)]:{anchor:"spacing", padding:{top:"l"}, text:{size:"xl"}},
      [copyID]:{padding:{top:"l"}, text:{size:"xl"}},
      [id(401)]:section.design[id(401)], [id(402)]:{padding:{top:"m"}}
    });
    await page.reload();
    await page.getByRole("group", {name:"Block 3: Heading", exact:true}).locator("textarea").click();
    const inspector = page.locator(".ps-block-inspector");
    await inspector.getByRole("tab", {name:"Design", exact:true}).click();
    const padding = inspector.getByLabel("Padding top", {exact:true});
    assert.equal(await padding.inputValue(), "l");
    await padding.selectOption("m");
    const edited = await save();
    assert.deepEqual(edited.design, {...body.design, [copyID]:{padding:{top:"m"}, text:{size:"xl"}}});
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});

test("the classic editor inserts images at the caret and edits, replaces and removes them without leaving the classic editor", {timeout:180_000}, async () => {
  const {browser, page, state, classicID} = await desk();
  try {
    await page.goto(`${origin}/admin/articles/${classicID}`);
    const editor = page.getByRole("textbox", {name:"Article body", exact:true});
    await editor.getByText("First paragraph.", {exact:true}).click();
    await page.keyboard.press("End");

    // Add media inserts the picked image after the paragraph that holds the caret.
    await button(page, "Add media").click();
    const picker = page.getByRole("dialog", {name:"Add media", exact:true});
    await button(page, "seed-packet.jpg", picker).click();
    await button(page, "Insert into article", picker).click();
    await picker.waitFor({state:"detached"});
    const image = page.getByRole("group", {name:"Image: seed-packet.jpg", exact:true});
    await image.waitFor();
    await image.getByText("Spring sowing", {exact:true}).waitFor();
    assert.equal(await button(page, "Classic editor", page.getByRole("group", {name:"Editor", exact:true})).getAttribute("aria-pressed"), "true",
      "an image keeps the article in the classic editor");
    assert.deepEqual(await editor.evaluate(element => Array.from(element.children, child => child.classList[0] || child.tagName)),
      ["P", "ps-classic-image", "P"]);

    // Image details: alt text and caption, in a dialog outside the editable text.
    await button(page, "Edit image details", image).click();
    const details = page.getByRole("dialog", {name:"Image details", exact:true});
    assert.equal(await details.getByLabel("Alt text", {exact:true}).inputValue(), "Seed packet front");
    await details.getByLabel("Alt text", {exact:true}).fill("Packet front");
    await details.getByLabel("Caption", {exact:true}).fill("Sow in spring");
    await button(page, "Update", details).click();
    await details.waitFor({state:"detached"});
    await image.getByText("Sow in spring", {exact:true}).waitFor();

    // Replace keeps the article's own texts.
    await button(page, "Replace image", image).click();
    const replace = page.getByRole("dialog", {name:"Replace image", exact:true});
    await button(page, "seedlings.jpg", replace).click();
    await button(page, "Use this image", replace).click();
    await replace.waitFor({state:"detached"});
    const replaced = page.getByRole("group", {name:"Image: seedlings.jpg", exact:true});
    await replaced.waitFor();

    await button(page, "Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    const saved = state.writes.at(-1).body.blocks;
    assert.deepEqual(saved.map(block => block.type), ["core.paragraph", "core.image", "core.paragraph"]);
    assert.deepEqual(saved[0], {id:id(101), type:"core.paragraph", version:1, attrs:{text:"First paragraph."}});
    assert.deepEqual(saved[1].attrs, {version_id:id(602), alt:"Packet front", caption:"Sow in spring"});

    // The code view shows the image in its source form.
    await page.locator(".ps-classic-tabs").getByRole("button", {name:"Code", exact:true}).click();
    const source = await page.getByRole("textbox", {name:"Body HTML", exact:true}).inputValue();
    assert.ok(source.includes(`<figure><img data-version-id="${id(602)}" alt="Packet front"><figcaption>Sow in spring</figcaption></figure>`), source);
    await page.locator(".ps-classic-tabs").getByRole("button", {name:"Visual", exact:true}).click();

    // Remove image takes it out; the paragraphs stay.
    await button(page, "Remove image", page.getByRole("group", {name:"Image: seedlings.jpg", exact:true})).click();
    await page.locator(".ps-classic-image").waitFor({state:"detached"});
    const writes = state.writes.length;
    await button(page, "Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    for (let wait = 0; wait < 60 && state.writes.length === writes; wait++) await page.waitForTimeout(100);
    assert.deepEqual(state.writes.at(-1).body.blocks.map(block => block.id), [id(101), id(102)]);
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});

test("document undo and redo, dragging on the canvas and in the list view, and the slash menu", {timeout:180_000}, async () => {
  const {browser, page, state, blockID} = await desk();
  try {
    const blockTypes = () => page.locator(".ps-block-canvas > .ps-block").evaluateAll(blocks => blocks.map(block => block.dataset.blockId.slice(-3)));
    const tools = page.getByRole("toolbar", {name:"Document tools", exact:true});
    await page.goto(`${origin}/admin/articles/${blockID}`);
    await page.getByRole("textbox", {name:"Paragraph text", exact:true}).first().waitFor();
    assert.equal(await button(page, "Undo", tools).isDisabled(), true);

    // A keyboard move, undone with the button and redone with Ctrl+Shift+Z.
    await page.getByRole("textbox", {name:"Paragraph text", exact:true}).first().click();
    await page.keyboard.press("Escape");
    await page.keyboard.press("Alt+Shift+ArrowDown");
    assert.deepEqual(await blockTypes(), ["302", "301", "303", "304"]);
    await button(page, "Undo", tools).click();
    assert.deepEqual(await blockTypes(), ["301", "302", "303", "304"]);
    await page.getByText("Undone: Move block", {exact:true}).waitFor();
    await page.locator('.ps-block[data-block-id$="301"]').focus();
    await page.keyboard.press("Control+Shift+Z");
    assert.deepEqual(await blockTypes(), ["302", "301", "303", "304"]);
    await page.keyboard.press("Control+Z");
    assert.deepEqual(await blockTypes(), ["301", "302", "303", "304"]);

    // Text editors keep their own undo: Ctrl+Z while typing does not undo a structural edit.
    await page.locator('.ps-block[data-block-id$="304"]').click({position:{x:4, y:4}});
    await page.keyboard.press("Escape");
    await page.keyboard.press("Delete");
    assert.deepEqual(await blockTypes(), ["301", "302", "303"]);
    const paragraph = page.getByRole("textbox", {name:"Paragraph text", exact:true}).first();
    await paragraph.click();
    await page.keyboard.press("End");
    await page.keyboard.type(" Now.");
    await page.keyboard.press("Control+Z");
    assert.deepEqual(await blockTypes(), ["301", "302", "303"], "a text editor's undo stays in the text");
    await button(page, "Undo", tools).click();
    assert.deepEqual(await blockTypes(), ["301", "302", "303", "304"]);
    assert.equal(await page.locator('.ps-block[data-block-id$="304"] .ps-block-list-item').count(), 2, "the removed list comes back with its items");

    // Dragging the selected block's handle above the first block.
    await page.locator('.ps-block[data-block-id$="303"]').click({position:{x:4, y:4}});
    const handle = page.locator('.ps-block[data-block-id$="303"] .ps-drag-handle');
    await handle.dragTo(page.locator('.ps-block[data-block-id$="301"]'), {targetPosition:{x:40, y:4}});
    assert.deepEqual(await blockTypes(), ["303", "301", "302", "304"]);
    await page.getByText("Block moved to position 1.", {exact:true}).waitFor();
    await button(page, "Undo", tools).click();
    assert.deepEqual(await blockTypes(), ["301", "302", "303", "304"]);

    // Dragging a list view row below the third row.
    await button(page, "Document overview", tools).click();
    const rows = page.getByRole("listbox", {name:"Blocks", exact:true}).getByRole("option");
    const third = await rows.nth(2).boundingBox();
    await rows.nth(0).dragTo(rows.nth(2), {targetPosition:{x:20, y:third.height - 3}});
    assert.deepEqual(await blockTypes(), ["302", "303", "301", "304"]);
    await button(page, "Undo", tools).click();
    await button(page, "Document overview", tools).click();

    // "/" in a new paragraph opens the block menu; typing filters it, Enter replaces the paragraph.
    const lastText = () => page.locator(".ps-block-canvas > .ps-block").last().locator('[contenteditable="true"]');
    await button(page, "Add block at the end").click();
    await page.getByRole("dialog", {name:"Add block", exact:true}).getByRole("button", {name:"Paragraph", exact:true}).click();
    await lastText().click();
    await page.keyboard.type("/");
    const menu = page.getByRole("listbox", {name:"Insert a block", exact:true});
    await menu.waitFor().catch(async error => {
      console.log(await page.locator(".ps-block-canvas > .ps-block").last().evaluate(element => element.outerHTML));
      throw error;
    });
    assert.ok((await menu.getByRole("option").count()) >= 5);
    await page.keyboard.type("head");
    assert.deepEqual(await menu.getByRole("option").allTextContents(), ["Heading"]);
    assert.equal(await page.locator('[contenteditable="true"][aria-controls]').count(), 1, "the text editor points at the menu");
    await page.keyboard.press("Enter");
    await menu.waitFor({state:"detached"});
    assert.deepEqual((await blockTypes()).length, 5);
    assert.equal(await page.locator(".ps-block-canvas > .ps-block").last().getAttribute("data-block-type"), "core.heading");
    await page.keyboard.type("Harvest");

    // Escape keeps the typed "/" as text.
    await button(page, "Add block at the end").click();
    await page.getByRole("dialog", {name:"Add block", exact:true}).getByRole("button", {name:"Paragraph", exact:true}).click();
    await lastText().click();
    await page.keyboard.type("/");
    await menu.waitFor();
    await page.keyboard.press("Escape");
    await menu.waitFor({state:"detached"});
    assert.equal(await page.locator(".ps-block-canvas > .ps-block").last().getAttribute("data-block-type"), "core.paragraph");

    await button(page, "Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    const body = state.writes.at(-1).body;
    assert.deepEqual(body.blocks.slice(0, 4).map(block => block.id), [id(301), id(302), id(303), id(304)]);
    assert.deepEqual(body.list_blocks, [id(304)]);
    assert.equal(body.blocks[4].type, "core.heading");
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});

test("linked sections show the pinned title after opening and changing revisions", async () => {
  const {browser, page, blockID} = await desk({blocks:[]});
  try {
    await page.goto(`${origin}/admin/articles/${blockID}`);
    await page.locator(".ps-section-pin").filter({hasText:"Approved copy"}).first().waitFor();
    await button(page, "Choose reusable block").click();
    await page.getByLabel("Saved reusable block", {exact:true}).selectOption(id(805)+":2");
    await button(page, "Link to saved revision").click();
    await page.locator(".ps-section-pin").filter({hasText:"Unfinished"}).first().waitFor();
  } finally { await browser.close(); }
});

test("saved patterns: failed search retries in place and stale renames require explicit overwrite", async () => {
  const {browser, page, state, blockID} = await desk();
  const pattern = {id:id(701), title:"Winter hours", block_types:["core.paragraph"], can_manage:true, version:1};
  state.patterns.push(pattern);
  let resume;
  const held = new Promise(resolve => {resume = resolve;});
  try {
    await page.goto(`${origin}/admin/articles/${blockID}`);
    await page.route(origin + "/api/v1/block-patterns**", async route => {
      await held;
      await route.fulfill({status:503, json:{title:"Unavailable"}});
    }, {times:1});
    await button(page, "Add block at the end").click();
    const inserter = page.getByRole("dialog", {name:"Add block", exact:true});
    const search = inserter.getByRole("searchbox");
    await search.fill("Winter hours");
    await inserter.getByText("Loading your patterns…").waitFor();
    assert.equal(await inserter.getByText("No results found.").count(), 0);
    resume();
    await inserter.getByText(/Could not load your patterns/).waitFor();
    assert.equal(await inserter.getByText("No results found.").count(), 0);
    await button(page, "Try again", inserter).click();
    await button(page, "Winter hours", inserter).waitFor();
    assert.equal(await search.inputValue(), "Winter hours");
    await search.fill("");
    await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    await button(page, "Pattern options: Winter hours", inserter).click();
    await page.getByRole("menuitem", {name:"Rename", exact:true}).click();
    const name = inserter.getByLabel("Pattern name", {exact:true});
    await name.fill("Holiday hours");
    Object.assign(pattern, {title:"Summer hours", version:2});
    await button(page, "Save", inserter).click();
    await inserter.getByText("Current name: Summer hours").waitFor();
    await name.press("Enter");
    assert.equal(pattern.title, "Summer hours");
    await button(page, "Overwrite current name", inserter).click();
    await button(page, "Holiday hours", inserter).waitFor();
    assert.deepEqual(state.patternRequests.map(request => request.tag), ['"1"','"2"']);
    assert.deepEqual(state.errors, []);
  } finally { resume(); await browser.close(); }
});

test("saved patterns: refresh across tabs and replace unavailable pins before insertion", {timeout:180_000}, async () => {
  const {browser, page, state, blockID} = await desk();
  try {
    await page.goto(`${origin}/admin/articles/${blockID}`);
    const other = await page.context().newPage();
    await other.goto(`${origin}/admin/articles/${id(10)}`);
    const inserter = page.getByRole("dialog", {name:"Add block", exact:true});
    const open = async () => {
      await button(page, "Add block at the end").click();
      await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    };
    await open();
    await inserter.getByText(/^No saved patterns yet/).waitFor();
    await button(page, "Close the inserter").click();
    for (const [title, section] of [["French",801], ["Retired",802], ["Available",805]]) {
      const document = {format:"pressprout.blocks", version:1, blocks:[
        {id:id(810), type:"core.paragraph", version:1, attrs:{text:"Before pin"}},
        {id:id(811), type:"core.section", version:1, attrs:{section_id:id(section), revision:1}},
      ]};
      await other.evaluate(body => fetch("/api/v1/block-patterns", {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body)}).then(r => r.json()), {title, document});
    }
    await open();
    const blocks = page.locator(".ps-block-canvas > .ps-block");
    for (const title of ["French", "Retired"]) {
      await button(page, title, inserter).click();
      await inserter.getByText(new RegExp(`Block 2 in “${title}”`)).waitFor();
      assert.equal(await blocks.count(), 4);
      assert.equal(state.writes.length, 0);
      if (title === "French") await button(page, "Cancel", inserter).click();
    }
    await button(page, "Choose reusable block", inserter).click();
    const choices = inserter.getByLabel("Saved reusable block", {exact:true});
    await choices.selectOption({label:"Approved copy · Revision 1 · Approved"});
    assert.match(await choices.innerText(), /Unfinished · Revision 2/);
    await button(page, "Link to saved revision", inserter).click();
    await inserter.waitFor({state:"detached"});
    await open();
    await other.evaluate(path => fetch(path, {method:"DELETE", headers:{"If-Match":'"1"'}}).then(r => r.status), `/api/v1/block-patterns/${id(701)}`);
    await button(page, "Refresh patterns", inserter).click();
    await button(page, "French", inserter).waitFor({state:"detached"});
    await other.evaluate(path => fetch(path, {method:"DELETE", headers:{"If-Match":'"1"'}}).then(r => r.status), `/api/v1/block-patterns/${id(702)}`);
    await button(page, "Retired", inserter).click();
    await button(page, "Retired", inserter).waitFor({state:"detached"});
    await button(page, "Available", inserter).click();
    await inserter.waitFor({state:"detached"});
    assert.equal(await blocks.count(), 8);
    const saved = page.waitForResponse(response => response.request().method() === "PUT" && response.url().endsWith(blockID));
    await button(page, "Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await saved;
    for (const index of [5,7]) assert.deepEqual(state.writes.at(-1).body.blocks[index].attrs, {section_id:id(805), revision:1});
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});

test("saved patterns: create from blocks, insert as copies, rename and delete", {timeout:180_000}, async () => {
  const {browser, page, state, blockID} = await desk();
  try {
    const blocks = () => page.locator(".ps-block-canvas > .ps-block").evaluateAll(list => list.map(block => block.dataset.blockId));
    await page.goto(`${origin}/admin/articles/${blockID}`);
    await page.getByRole("textbox", {name:"Paragraph text", exact:true}).first().waitFor();

    // Create pattern from the heading's options, adding the paragraph after it.
    await page.locator('.ps-block[data-block-id$="302"]').click({position:{x:4, y:4}});
    await button(page, "Options", page.getByRole("toolbar", {name:"Block tools", exact:true})).click();
    await page.getByRole("menuitem", {name:"Create pattern…", exact:true}).click();
    const dialog = page.getByRole("dialog", {name:"Create pattern", exact:true});
    assert.equal(await dialog.getByRole("checkbox", {name:/^Block 2: Heading/}).isChecked(), true);
    assert.equal(await button(page, "Create pattern", dialog).isDisabled(), true);
    await dialog.getByRole("checkbox", {name:/^Block 3: Paragraph/}).check();
    await dialog.getByLabel("Pattern name", {exact:true}).fill("Spacing tips");
    await button(page, "Create pattern", dialog).click();
    await dialog.waitFor({state:"detached"});
    await page.getByText("Pattern “Spacing tips” created.", {exact:true}).waitFor();
    assert.equal(state.patternRequests[0].title, "Spacing tips");
    assert.deepEqual(state.patternRequests[0].document.blocks.map(block => block.id), [id(302), id(303)]);
    assert.equal(state.patternRequests[0].document.list_blocks, undefined);

    // The inserter lists it under My patterns; inserting copies its blocks with new IDs.
    await button(page, "Add block at the end").click();
    const inserter = page.getByRole("dialog", {name:"Add block", exact:true});
    await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    await inserter.getByRole("heading", {name:"My patterns", exact:true}).waitFor();
    await button(page, "Spacing tips", inserter).click();
    await page.waitForFunction(() => document.querySelectorAll(".ps-block-canvas > .ps-block").length === 6);
    const after = await blocks();
    assert.deepEqual(after.slice(0, 4), [id(301), id(302), id(303), id(304)]);
    assert.ok(!after.slice(4).includes(id(302)) && !after.slice(4).includes(id(303)));
    assert.equal(await page.locator(".ps-block-canvas > .ps-block").nth(4).locator("textarea").inputValue(), "Spacing");

    // Undo takes the inserted pattern out again.
    await page.locator(".ps-block-canvas > .ps-block").nth(4).focus();
    await page.keyboard.press("Control+Z");
    assert.equal((await blocks()).length, 4);

    // Rename and delete from the pattern's options in the inserter.
    await button(page, "Add block at the end").click();
    await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    await button(page, "Pattern options: Spacing tips", inserter).click();
    await page.getByRole("menuitem", {name:"Rename", exact:true}).click();
    await inserter.getByLabel("Pattern name", {exact:true}).fill("Spacing basics");
    await button(page, "Save", inserter).click();
    await button(page, "Spacing basics", inserter).waitFor();
    assert.deepEqual(state.patternRequests[1], {method:"PATCH", tag:'"1"', body:{title:"Spacing basics"}});
    await inserter.getByRole("searchbox").fill("basics");
    await button(page, "Spacing basics", inserter).waitFor();
    await inserter.getByRole("searchbox").fill("");
    await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    await button(page, "Pattern options: Spacing basics", inserter).click();
    await page.getByRole("menuitem", {name:"Delete", exact:true}).click();
    await inserter.getByText("Delete “Spacing basics”? Articles that used it keep their blocks.", {exact:true}).waitFor();
    await button(page, "Delete", inserter).click();
    await inserter.getByText(/^No saved patterns yet\./).waitFor();
    assert.deepEqual(state.patternRequests[2], {method:"DELETE", tag:'"2"', body:null});
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});
