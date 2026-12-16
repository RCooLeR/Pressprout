import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://blocks.localhost";

// One mocked desk: a Post type (classic by default) and a Book type whose settings open the block
// editor and switch Tags and Featured image off.
async function desk({live = false} = {}) {
  const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"blocks-test", external:["/admin/*"]});
  const javascript = outputFiles.find(file => file.path.endsWith("main.js")).text;
  const css = outputFiles.find(file => file.path.endsWith("desk.css")).text;
  const post = {type_id:id(1), key:"post", label:"Post", namespace:"core"};
  const book = {type_id:id(2), key:"book", label:"Book", namespace:"library", settings:{plural_label:"Books", editor:"block", supports:["editor", "categories"]}};
  const contentID = id(10);
  const run = text => [{type:"text", text}];
  const state = {
    writes:[], settingsWrites:[], errors:[],
    // The account's editor preferences on the server (versioned, like the real API).
    preferences:{version:0, preferences:{}},
    article:{content_id:contentID, type_id:book.type_id, type_key:"book", locale:"en", title:"How to read a seed packet",
      slug:"how-to-read-a-seed-packet", version:3, draft_revision:3, generation:1, visibility:"public", schema_version:1,
      values:[], term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, list_blocks:[id(304)], blocks:[
        {id:id(301), type:"core.paragraph", version:1, attrs:{text:"A seed packet tells you when to sow."}},
        {id:id(302), type:"core.heading", version:1, attrs:{level:2, text:"Spacing"}},
        {id:id(303), type:"core.paragraph", version:1, attrs:{text:"Thin seedlings early."}},
        {id:id(304), type:"core.list", version:1, attrs:{ordered:false, items:[{id:id(305), content:run("Water daily")}, {id:id(306), content:run("Feed weekly")}]}},
      ]}},
  };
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
    if (path === `/api/v1/content/${contentID}/presence`) return reply({presence_id:id(910), heartbeat_seconds:60});
    if (path === "/api/v1/session") return reply({live_editing:live, username:"marta", role:"admin", site_id:id(9), user_id:id(8), capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
       public_origin:"https://garden.example"});
    if (path === "/api/v1/session/preferences/editor") {
      if (method === "PUT") {
        if (request.headers()["if-match"] !== `"${state.preferences.version}"`) return reply({title:"stale"}, 412);
        state.preferences = {version:state.preferences.version + 1, preferences:request.postDataJSON()};
      }
      return reply(state.preferences);
    }
    if (path === "/api/v1/types") return reply({items:[post, book]});
    for (const type of [post, book]) {
      if (path === `/api/v1/types/${type.type_id}`) return reply({version:1, definition:{...type, fields:[]}});
      if (path === `/api/v1/types/${type.type_id}/settings`) {
        if (method === "PUT") {
          state.settingsWrites.push(request.postDataJSON());
          type.settings = request.postDataJSON();
          return reply({type_id:type.type_id, version:2, settings:type.settings});
        }
        return reply({type_id:type.type_id, version:type.settings ? 1 : 0, settings:type.settings ?? {}});
      }
    }
    if (path === "/api/v1/content") return reply({items:[state.article], total:1, page:1});
    if (path === `/api/v1/content/${contentID}`) {
      if (method === "PUT") {
        const changes = request.postDataJSON();
        state.writes.push(changes);
        state.article = {...state.article, ...changes, featured_image_version_id:state.article.featured_image_version_id,
          version:state.article.version + 1, draft_revision:state.article.draft_revision + 1};
      }
      return reply(state.article);
    }
    if (path === "/api/v1/media/selections" || path === "/api/v1/media/selections/summaries") return reply({items:library.filter(item => item.name.startsWith(url.searchParams.get("prefix") ?? ""))});
    const texts = /^\/api\/v1\/media\/versions\/([^/]+)\/texts$/.exec(path);
    if (texts) return reply({version_id:texts[1], locale:url.searchParams.get("locale"),
      alt:texts[1] === id(601) ? "Seed packet front" : "Seedlings in a tray", caption:texts[1] === id(601) ? "Spring sowing" : "Two true leaves", revision:1});
    if (path.endsWith("/preview") || path.endsWith("/schedule")) return reply({title:"Not found"}, 404);
    return reply({items:[], layouts:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", error => state.errors.push(error.message));
  return {browser, context, page, state, post, book, contentID, library};
}

test("article media confirmation retries metadata and cancels a pending replacement", {timeout:60_000}, async () => {
  const {browser, page, state, contentID, library} = await desk();
  const button = (name, within = page) => within.getByRole("button", {name, exact:true});
  let resume;
  const held = new Promise(resolve => {resume = resolve;});
  try {
    await page.goto(`${origin}/admin/articles/${contentID}`);
    await button("Add media", page.getByRole("toolbar", {name:"Document tools"})).click();
    const picker = page.getByRole("dialog", {name:"Add media"});
    await button(library[0].name, picker).click();
    await picker.getByText("Spring sowing", {exact:true}).waitFor();
    const endpoint = item => origin + "/api/v1/media/versions/" + item.version_id + "/texts**";
    await page.route(endpoint(library[0]), route => route.fulfill({status:503, json:{title:"Unavailable"}}), {times:1});
    await button("Insert into article", picker).click();
    await button("Continue without unavailable defaults", picker).waitFor();
    await button("Insert into article", picker).click();
    await picker.waitFor({state:"detached"});
    const replace = page.getByRole("dialog", {name:"Replace image", exact:true});
    const open = button(`Replace image: ${library[0].name}`);
    await open.click();
    await button(library[1].name, replace).click();
    await replace.getByText("Two true leaves", {exact:true}).waitFor();
    await page.route(endpoint(library[1]), async route => {
      await held;
      await route.fulfill({json:{locale:"en", alt:"New", caption:"Changed"}});
    }, {times:1});
    const pending = page.waitForRequest(endpoint(library[1]));
    await button("Use this image", replace).click();
    await pending;
    await page.keyboard.press("Escape");
    await replace.waitFor({state:"detached"});
    await open.click();
    await replace.waitFor();
    resume();
    await replace.getByText("Spring sowing", {exact:true}).waitFor();
    await button("Cancel", replace).click();
    await button("Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    assert.deepEqual(state.writes[0].body.blocks.filter(block => block.type === "core.image").map(block => block.attrs), [
      {version_id:library[0].version_id, alt:"Seed packet front", caption:"Spring sowing"},
    ]);
  } finally { resume(); await browser.close(); }
});

test("article media insertion keeps captioned picks across disjoint searches", {timeout:60_000}, async () => {
  const {browser, page, state, contentID, library} = await desk();
  try {
    await page.goto(`${origin}/admin/articles/${contentID}`);
    await page.getByRole("toolbar", {name:"Document tools"}).getByRole("button", {name:"Add media"}).click();
    const picker = page.getByRole("dialog", {name:"Add media"});
    for (const item of [...library].reverse()) {
      await picker.getByLabel("Search media").fill(item.name);
      await picker.getByRole("button", {name:"Search", exact:true}).click();
      await picker.locator(".ps-tile").nth(1).waitFor({state:"detached"});
      await picker.getByRole("button", {name:item.name, exact:true}).click();
    }
    await picker.getByRole("button", {name:"Insert into article"}).click();
    await picker.waitFor({state:"detached"});
    await page.getByRole("region", {name:"Publish", exact:true}).getByRole("button", {name:"Save draft", exact:true}).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    assert.deepEqual(state.writes[0].body.blocks.filter(block => block.type === "core.image").map(block => block.attrs), [
      {version_id:library[1].version_id, alt:"Seedlings in a tray", caption:"Two true leaves"},
      {version_id:library[0].version_id, alt:"Seed packet front", caption:"Spring sowing"},
    ]);
  } finally {
    await browser.close();
  }
});

test("the block canvas inserts, transforms, moves, duplicates and removes blocks with toolbar, keyboard, list view and inspector", {timeout:180_000}, async () => {
  const {browser, page, state, contentID, library} = await desk();
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    const block = number => page.locator(".ps-block-canvas > .ps-block").nth(number - 1);
    const blockTypes = () => page.locator(".ps-block-canvas > .ps-block").evaluateAll(blocks => blocks.map(block => block.dataset.blockType));
    const focused = () => page.evaluate(() => document.activeElement?.getAttribute("aria-label") ?? document.activeElement?.className ?? "");
    await page.goto(`${origin}/admin/articles/${contentID}`);
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();

    // The Book type opens the block editor; its settings switch Tags and Featured image off.
    const modes = page.getByRole("group", {name:"Editor", exact:true});
    assert.equal(await button("Block editor", modes).getAttribute("aria-pressed"), "true");
    assert.deepEqual(await blockTypes(), ["core.paragraph", "core.heading", "core.paragraph", "core.list"]);
    assert.equal(await page.getByRole("region", {name:"Publish", exact:true}).count(), 1);
    assert.equal(await page.getByRole("tab", {name:"Article", exact:true}).getAttribute("aria-selected"), "true");
    assert.equal(await page.getByRole("region", {name:"Categories", exact:true}).count(), 1);
    assert.equal(await page.getByRole("region", {name:"Tags", exact:true}).count(), 0);
    assert.equal(await page.getByRole("region", {name:"Featured image", exact:true}).count(), 0);

    // Clicking a block selects it: its toolbar appears and the sidebar shows its settings.
    await page.getByRole("textbox", {name:"Paragraph text", exact:true}).first().click();
    await page.getByRole("tab", {name:"Block", exact:true, selected:true}).waitFor();
    const tools = page.getByRole("toolbar", {name:"Block tools", exact:true});
    assert.equal(await button("Move block 1 up", tools).isDisabled(), true);
    await page.locator(".ps-block-inspector").getByText("Paragraph", {exact:true}).waitFor();

    // Transform the paragraph into a heading, then set its level from the toolbar.
    await button("Paragraph: change block type", tools).click();
    const transform = page.getByRole("menu", {name:"Transform to", exact:true});
    assert.deepEqual(await transform.getByRole("menuitem").allTextContents(), ["Heading", "Quotation", "Bulleted list", "Numbered list"]);
    await transform.getByRole("menuitem", {name:"Heading", exact:true}).click();
    await page.getByRole("group", {name:"Block 1: Heading", exact:true}).waitFor();
    await button("Change heading level", tools).click();
    await page.getByRole("menuitemradio", {name:"Heading 3", exact:true}).click();
    assert.equal(await page.getByRole("combobox", {name:"Heading level", exact:true}).inputValue(), "3");

    // Keyboard: Escape selects the block itself, arrows move between blocks, Alt+Shift+Up moves one.
    await page.keyboard.press("Escape");
    assert.equal(await focused(), "Block 1: Heading");
    await page.keyboard.press("ArrowDown");
    assert.equal(await focused(), "Block 2: Heading");
    await page.keyboard.press("Alt+Shift+ArrowUp");
    assert.equal(await focused(), "Block 1: Heading");
    assert.equal(await block(1).locator("textarea").inputValue(), "Spacing");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    assert.equal(await focused(), "Block 3: Paragraph");
    await page.keyboard.press("Delete");
    assert.equal(await focused(), "Block 2: Heading", "removing a block selects the one before it");
    assert.deepEqual(await blockTypes(), ["core.heading", "core.heading", "core.list"]);

    // Options: duplicate (new IDs), then Alt+F10 reaches the copy's toolbar.
    await button("Options", tools).click();
    await page.getByRole("menuitem", {name:"Duplicate", exact:true}).click();
    assert.equal(await focused(), "Block 3: Heading");
    await page.keyboard.press("Alt+F10");
    assert.equal(await focused(), "Heading: change block type");
    await page.keyboard.press("ArrowRight");
    assert.equal(await focused(), "Move block 3 up");
    await page.keyboard.press("Escape");
    assert.equal(await focused(), "Block 3: Heading");

    // The inserter searches; Enter inserts the first match after the selected block.
    const documentTools = page.getByRole("toolbar", {name:"Document tools", exact:true});
    await button("Add block", documentTools).click();
    const inserter = page.getByRole("dialog", {name:"Add block", exact:true});
    const search = inserter.getByRole("searchbox", {name:"Search blocks and patterns", exact:true});
    await search.fill("zzz");
    await inserter.getByText("No results found.", {exact:true}).waitFor();
    await search.fill("list");
    assert.deepEqual(await inserter.locator(".ps-inserter-block").allTextContents(), ["Bulleted list", "Numbered list"]);
    await search.press("Enter");
    await inserter.waitFor({state:"detached"});
    assert.deepEqual(await blockTypes(), ["core.heading", "core.heading", "core.heading", "core.list", "core.list"]);
    await page.getByRole("group", {name:"Block 4: Bulleted list", exact:true}).waitFor();

    // Patterns insert a run of native blocks; Escape closes the inserter and returns focus.
    await button("Add block", documentTools).click();
    await inserter.getByRole("tab", {name:"Patterns", exact:true}).click();
    await inserter.getByRole("button", {name:/^Heading and paragraph/}).click();
    assert.deepEqual(await blockTypes(), ["core.heading", "core.heading", "core.heading", "core.list", "core.heading", "core.paragraph", "core.list"]);
    await page.getByRole("combobox", {name:"Heading level", exact:true}).selectOption("5");
    await button("Add block", documentTools).click();
    await inserter.getByRole("searchbox").press("Escape");
    assert.equal(await focused(), "ps-tool-button ps-add-block");

    // Document overview: the list view selects blocks; the outline flags the skipped level.
    await button("Document overview", documentTools).click();
    const blocks = page.getByRole("listbox", {name:"Blocks", exact:true});
    assert.equal(await blocks.getByRole("option").count(), 7);
    await blocks.getByRole("option").first().focus();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    assert.equal(await blocks.getByRole("option").nth(2).getAttribute("aria-selected"), "true");
    await page.getByRole("tab", {name:"Outline", exact:true}).click();
    const outline = page.locator(".ps-overview-outline");
    assert.deepEqual(await outline.locator(".ps-outline-level").allTextContents(), ["H2", "H3", "H3", "H5"]);
    await outline.getByText("Skips a heading level", {exact:true}).waitFor();
    await page.getByText("(Empty heading)", {exact:true}).waitFor();
    await button("Close document overview").click();

    // Images come from the media picker with the library texts; Replace keeps the block's own texts.
    await button("Add media", documentTools).click();
    const picker = page.getByRole("dialog", {name:"Add media", exact:true});
    await picker.getByLabel("Search media", {exact:true}).fill("seed");
    await picker.getByLabel("Search media", {exact:true}).press("Enter");
    await button(library[0].name, picker).click();
    assert.equal(state.writes.length, 0, "searching inside the draft form saves nothing");
    await button("Insert into article", picker).click();
    await picker.waitFor({state:"detached"});
    const image = page.getByRole("group", {name:"Image settings", exact:true});
    await image.waitFor();
    assert.equal(await image.getByLabel("Alt text", {exact:true}).inputValue(), "Seed packet front");
    assert.equal(await image.getByRole("textbox", {name:"Caption", exact:true}).inputValue(), "Spring sowing");
    assert.equal(await button("Classic editor", modes).isDisabled(), false, "the classic editor shows an image block with a chosen version too");
    await button("Replace", tools).click();
    const replace = page.getByRole("dialog", {name:"Replace image", exact:true});
    await button(library[1].name, replace).click();
    await button("Use this image", replace).click();
    await replace.waitFor({state:"detached"});
    await page.getByRole("button", {name:`Replace image: ${library[1].name}`, exact:true}).waitFor();
    assert.equal(await image.getByLabel("Alt text", {exact:true}).inputValue(), "Seed packet front");

    // One save carries the whole canvas.
    await button("Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    const body = state.writes[0].body;
    // The image went in after the block chosen in the list view (block 3).
    assert.deepEqual(body.blocks.map(entry => entry.type), ["core.heading", "core.heading", "core.heading", "core.image", "core.list", "core.heading", "core.paragraph", "core.list"]);
    assert.equal(body.blocks[0].attrs.text, "Spacing");
    assert.deepEqual(body.blocks[1], {id:id(301), type:"core.heading", version:2, attrs:{level:3,
      document:{type:"doc", content:[{type:"paragraph", content:[{type:"text", text:"A seed packet tells you when to sow."}]}]}}});
    assert.notEqual(body.blocks[2].id, id(301));
    assert.deepEqual(body.blocks[2].attrs, body.blocks[1].attrs);
    assert.equal(body.blocks[5].attrs.level, 5);
    assert.deepEqual(body.blocks[3].attrs, {version_id:library[1].version_id, alt:"Seed packet front", caption:"Spring sowing"});
    assert.deepEqual([...body.list_blocks].sort(), [body.blocks[4].id, id(304)].sort());
    assert.equal(body.blocks.some(entry => entry.id === id(303)), false);

    // Without the image the article may switch to the classic editor, and the account remembers it.
    await page.locator('.ps-block[data-block-type="core.image"]').focus();
    await button("Options", tools).click();
    await page.getByRole("menuitem", {name:"Remove block", exact:true}).click();
    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${contentID}`) && response.request().method() === "PUT");
    await button("Save draft", page.getByRole("region", {name:"Publish", exact:true})).click();
    await saved;
    await page.waitForFunction(() => document.querySelectorAll(".ps-block-canvas > .ps-block").length === 7 && !document.querySelector('[data-block-type="core.image"]'));
    assert.equal(state.writes.length, 2);
    assert.equal(state.writes[1].body.blocks.some(entry => entry.type === "core.image"), false);
    await button("Classic editor", modes).click();
    await page.getByRole("textbox", {name:"Article body", exact:true}).waitFor();
    assert.equal(await page.getByRole("tab", {name:"Block", exact:true}).count(), 0, "the classic editor keeps the classic sidebar");
    for (let attempt = 0; attempt < 50 && !state.preferences.preferences.editors?.length; attempt++) await page.waitForTimeout(100);
    assert.deepEqual(state.preferences.preferences.editors, [{content_id:contentID, editor:"classic"}]);
    await page.reload();
    await page.getByRole("textbox", {name:"Article body", exact:true}).waitFor();
    assert.equal(await button("Classic editor", page.getByRole("group", {name:"Editor", exact:true})).getAttribute("aria-pressed"), "true");

    await page.setViewportSize({width:390, height:844});
    await button("Block editor", page.getByRole("group", {name:"Editor", exact:true})).click();
    await block(2).locator("textarea").or(block(2).getByRole("button", {name:"Heading text", exact:true})).first().click();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.equal(await tools.evaluate(element => getComputedStyle(element).position), "static", "a phone keeps the toolbar in the block's flow");
    assert.deepEqual(state.errors, []);
  } finally {await browser.close();}
});

test("a type sets the default editor, new drafts take the type from the address, and type settings save the editor", {timeout:120_000}, async () => {
  const {browser, page, state, post, book} = await desk();
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    const follow = href => page.evaluate(target => {
      const link = Object.assign(document.createElement("a"), {href:target});
      document.body.append(link);
      link.click();
      link.remove();
    }, href);
    await page.goto(`${origin}/admin/articles/new?type=book`);
    const type = page.getByRole("combobox", {name:"Content type", exact:true});
    // The types load after the editor opens: wait for the preselected one.
    await page.waitForFunction(id => document.querySelector('select[aria-label="Content type"]')?.value === id, book.type_id);
    assert.equal(await button("Block editor", page.getByRole("group", {name:"Editor", exact:true})).getAttribute("aria-pressed"), "true");
    assert.equal(await page.getByRole("region", {name:"Tags", exact:true}).count(), 0);

    // An address without a type keeps the open new draft; another type starts a new one.
    await follow("/admin/articles/new");
    assert.equal(await type.inputValue(), book.type_id);
    await follow("/admin/articles/new?type=post");
    await page.waitForFunction(id => document.querySelector('select[aria-label="Content type"]')?.value === id, post.type_id);
    assert.equal(await button("Classic editor", page.getByRole("group", {name:"Editor", exact:true})).getAttribute("aria-pressed"), "true");
    assert.equal(await page.getByRole("region", {name:"Tags", exact:true}).count(), 1);
    assert.equal(new URL(page.url()).search, "?type=post");

    // The type settings screen saves the editor beside the boxes.
    await page.goto(`${origin}/admin/types/${post.type_id}`);
    const editor = page.getByRole("combobox", {name:"Editor", exact:true});
    await editor.waitFor();
    assert.equal(await editor.inputValue(), "classic");
    await editor.selectOption("block");
    await button("Save type").click();
    await page.waitForFunction(() => location.pathname === "/admin/types");
    assert.deepEqual(state.settingsWrites, [{editor:"block"}]);
    assert.deepEqual(state.errors, []);
  } finally {await browser.close();}
});

test("a delayed live save preserves typing and cannot replace a newer revision", {timeout:90_000}, async () => {
  const {browser, page, state, contentID} = await desk({live:true});
  try {
    await page.addInitScript(() => {
      window.EventSource = class extends EventTarget {
        constructor() { super(); window.events = this; }
        close() {}
      };
    });
    await page.goto(`${origin}/admin/articles/${contentID}`);
    const title = page.getByRole("textbox", {name:"Title", exact:true});
    await title.waitFor();
    await page.waitForFunction(() => !!window.events);
    const saved = version => page.evaluate(version => window.events.dispatchEvent(new MessageEvent("changed", {
      data:JSON.stringify({version}),
    })), version);
    const waiting = [];
    await page.route(`${origin}/api/v1/content/${contentID}`, route => waiting.shift()(route));
    const next = async version => {
      const get = new Promise(resolve => waiting.push(resolve));
      await saved(version);
      const request = await get;
      const body = structuredClone(state.article.body);
      body.blocks[0].attrs.text = "Remote revision " + version;
      return () => request.fulfill({json:{...state.article, version, draft_revision:version, body}});
    };
    const fourth = await next(4);
    await title.fill("A local edit during loading");
    await fourth();
    await page.getByText("Remote revision 4", {exact:true}).first().waitFor();
    assert.equal(await title.inputValue(), "A local edit during loading");

    const fifth = await next(5);
    const sixth = await next(6);
    await sixth();
    const current = page.getByText("Remote revision 6", {exact:true}).first();
    await current.waitFor();
    await fifth();
    const obsolete = await next(4);
    await obsolete();
    await page.waitForLoadState("networkidle");
    assert.ok(await current.isVisible());
    assert.equal(await title.inputValue(), "A local edit during loading");
    assert.deepEqual(state.errors, []);
  } finally {
    await browser.close();
  }
});

async function openLiveEditor(page, contentID) {
  await page.addInitScript(() => {
    window.EventSource = class extends EventTarget {
      constructor() { super(); window.events = this; }
      close() {}
    };
  });
  await page.goto(`${origin}/admin/articles/${contentID}`);
  await page.waitForFunction(() => !!window.events);
  return path => page.evaluate(({editor, path}) => window.events.dispatchEvent(new MessageEvent("presence", {
    data:JSON.stringify({editors:[editor], exclusive:path === "article",
      locks:path ? [{path, presence_id:editor.presence_id, actor_id:editor.actor_id}] : []}),
  })), {editor:{name:"Alex", kind:"desk", actor_id:id(90), presence_id:id(91)}, path});
}

test("live presence catches up on join and reconnect with clean and edited drafts", {timeout:90_000}, async () => {
  const {browser, page, state, contentID} = await desk({live:true});
  try {
    const snapshot = await openLiveEditor(page, contentID);
    const title = page.getByRole("textbox", {name:"Title", exact:true});
    for (const version of [4, 5, 6]) {
      if (version === 6) await title.fill("Local title");
      if (version > 4) {
        await page.evaluate(() => window.events.onerror());
        await page.locator(".ps-presence-offline").waitFor();
      }
      state.article.version = state.article.draft_revision = version;
      state.article.body.blocks[0].attrs.text = "Missed revision " + version;
      await snapshot();
      await page.getByText("Missed revision " + version, {exact:true}).first().waitFor();
    }
    assert.equal(await title.inputValue(), "Local title");
    assert.deepEqual(state.errors, []);
  } finally {await browser.close();}
});

test("live presence drops offline holds and leaves exclusive save checks to the server", {timeout:90_000}, async () => {
  const {browser, page, state, contentID} = await desk({live:true});
  try {
    const snapshot = await openLiveEditor(page, contentID);
    await snapshot("article");
    await page.locator(".ps-presence-exclusive").waitFor();
    const title = page.getByRole("textbox", {name:"Title", exact:true});
    assert.ok(await title.isDisabled());
    await page.evaluate(() => window.events.onerror());
    await page.locator(".ps-presence-offline").waitFor();
    await title.fill("Offline edit");
    const save = page.getByRole("region", {name:"Publish", exact:true}).getByRole("button", {name:"Save draft", exact:true});
    await page.route(`${origin}/api/v1/content/${contentID}`, route => route.request().method() === "PUT"
      ? route.fulfill({status:423, json:{title:"Still held by Alex"}}) : route.fallback());
    await save.click();
    await page.getByText("Still held by Alex", {exact:false}).first().waitFor();
    await page.unroute(`${origin}/api/v1/content/${contentID}`);
    await save.click();
    await page.waitForLoadState("networkidle");
    assert.equal(state.article.title, "Offline edit");
    assert.deepEqual(state.errors, []);
  } finally {await browser.close();}
});

test("live presence explains expired and forbidden article and field takeovers and allows retry", {timeout:90_000}, async () => {
  const {browser, page, state, contentID} = await desk({live:true});
  try {
    const base = `${origin}/api/v1/content/${contentID}/presence`;
    let joins = 0;
    await page.route(base, route => route.fulfill({json:{presence_id:id(900 + ++joins), heartbeat_seconds:60}}));
    const snapshot = await openLiveEditor(page, contentID);
    for (const path of ["article", "title"]) {
      const statuses = [404, 403, 200], requests = [], previous = joins;
      await page.route(base + "/*/locks/" + path, route => {
        requests.push(route.request().url());
        return route.fulfill({status:statuses.shift(), json:{}});
      });
      await snapshot(path);
      const button = page.getByRole("button", {name:"Take over", exact:true});
      await button.click();
      await page.getByText("Your editing session expired. Try taking over again.").waitFor();
      assert.equal(joins, previous + 1);
      await button.click();
      await page.getByText("This account cannot edit this article.").waitFor();
      await button.click();
      await button.waitFor({state:"hidden"});
      assert.deepEqual(requests, [previous, joins, joins].map(number => base + "/" + id(900 + number) + "/locks/" + path));
    }
    assert.deepEqual(state.errors, []);
  } finally {await browser.close();}
});
