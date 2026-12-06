import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// The article editor's field form: inputs at once instead of "Add" buttons, an inline clear, groups
// as panels, short repeaters as table lines named by their text, and the space above and below
// flexible modules and blocks from the theme's spacing scale, saved in the body's spacing map.
const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://layout.localhost";

let bundle;
async function desk() {
  if (!bundle) {
    const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
      bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"layout-test", external:["/admin/*"]});
    bundle = {javascript:outputFiles.find(file => file.path.endsWith("main.js")).text, css:outputFiles.find(file => file.path.endsWith("desk.css")).text};
  }
  return bundle;
}

const page_ = {type_id:id(1), key:"page", label:"Page", namespace:"core", settings:{supports:["editor"]}};
const fields = [
  {id:id(11), key:"intro", label:"Intro", kind:"text", public:true, group:"hero"},
  {id:id(12), key:"button_label", label:"Button label", kind:"text", public:true, group:"hero"},
  {id:id(13), key:"contact", label:"Contact", kind:"container", layout:"group", public:true, group:"hero", max_rows:1},
  {id:id(14), key:"phone", label:"Phone", kind:"text", public:true, parent_id:id(13)},
  {id:id(20), key:"sections", label:"Sections", kind:"container", layout:"repeater", public:true, group:"sections"},
  {id:id(21), key:"heading", label:"Heading", kind:"text", public:true, parent_id:id(20)},
  {id:id(22), key:"paragraphs", label:"Paragraphs", kind:"container", layout:"repeater", public:true, parent_id:id(20)},
  {id:id(23), key:"paragraph_text", label:"Paragraph text", kind:"text", text_editor:"textarea", public:true, parent_id:id(22)},
  {id:id(30), key:"modules", label:"Modules", kind:"container", layout:"flexible", one_layout:true, public:true, group:"modules"},
  {id:id(31), key:"banner", label:"Banner", kind:"container", layout:"banner", public:true, parent_id:id(30)},
  {id:id(32), key:"banner_heading", label:"Banner heading", kind:"text", public:true, parent_id:id(31)},
];
const groups = [{key:"hero", title:"Hero", position:"after_title"}, {key:"sections", title:"Sections"}, {key:"modules", title:"Modules"}];
const text = (number, field, parent, value, ordinal = 0) => ({value_id:id(number), field_id:id(field), parent_value_id:parent ? id(parent) : undefined,
  kind:"text", state:"scalar", ordinal, text_value:value});
const container = (number, field, row, layout, parent, ordinal = 0) => ({value_id:id(number), field_id:id(field), parent_value_id:parent ? id(parent) : undefined,
  kind:"container", state:"container", row_id:id(row), layout, ordinal});
const values = [
  text(401, 11, null, "Welcome"),
  container(410, 20, 510, "repeater", null, 1),
  text(411, 21, 410, "Look at the animals"),
  container(412, 22, 512, "repeater", 410, 1),
  text(413, 23, 412, "Remember the name you like."),
  container(420, 30, 520, "flexible", null, 2),
  container(421, 31, 521, "banner", 420),
  text(422, 32, 421, "Give a home"),
];

function serve(context, state, session) {
  return context.route(origin + "/**", async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
    const reply = (json, status = 200) => route.fulfill({json, status});
    const {javascript, css} = await desk();
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
    if (path === "/api/v1/session") return reply(session);
    if (path === "/api/v1/session/preferences/editor") return reply({version:1, preferences:{editors:[{content_id:state.article.content_id, editor:"block"}]}});
    if (path === "/api/v1/layouts") return reply({layouts:[], ...(state.spacing ? {spacing:state.spacing} : {})});
    if (path === "/api/v1/types") return reply({items:[page_]});
    if (path === `/api/v1/types/${page_.type_id}`) return reply(state.schema);
    if (path === `/api/v1/types/${page_.type_id}/settings`) return reply({type_id:page_.type_id, version:1, settings:page_.settings});
    if (path === "/api/v1/content") return reply({items:[state.article], total:1, page:1});
    if (path === `/api/v1/content/${state.article.content_id}`) {
      if (method === "PUT") {
        const changes = request.postDataJSON();
        state.writes.push(changes);
        state.article = {...state.article, ...changes, version:state.article.version + 1, draft_revision:state.article.draft_revision + 1};
      }
      return reply(state.article);
    }
    if (path.endsWith("/schedule")) return reply({title:"Not found"}, 404);
    return reply({items:[], layouts:[]});
  });
}

async function open(state, viewport = {width:1440, height:1000}) {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const context = await browser.newContext({locale:"en-US", viewport});
  await serve(context, state, {username:"iryna", role:"admin", site_id:id(9), user_id:id(8),
    capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
    public_origin:"https://petcare.example"});
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.goto(`${origin}/admin/articles/${state.article.content_id}`);
  await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
  return {browser, page, errors};
}

function fixture(spacing) {
  return {writes:[], spacing, schema:{version:1, definition:{...page_, site_id:id(9), fields, groups}},
    article:{content_id:id(2), type_id:page_.type_id, type_key:"page", locale:"en", title:"Adopt a cat or a dog", slug:"adopt",
      version:1, draft_revision:1, generation:1, visibility:"public", schema_version:1, term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, blocks:[{id:id(301), type:"core.paragraph", version:1, attrs:{text:"How a visit works."}}]},
      values}};
}

test("empty fields are inputs, clear inline, groups are panels and short repeaters are lines named by their text", {timeout:120_000}, async () => {
  const state = fixture();
  await desk();
  const {browser, page, errors} = await open(state);
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    // No "Add" step: the empty field is an input; its first keystroke gives it a value.
    assert.equal(await page.getByRole("button", {name:/^Add (Button label|Phone)/}).count(), 0);
    const label = page.getByLabel("Button label", {exact:true});
    await label.fill("Write to Iryna");
    assert.equal(await button("Clear Button label").count(), 1);
    // A group is a panel; typing in its empty field creates the group and the field together.
    const contact = page.getByRole("group", {name:"Contact", exact:true});
    assert.equal(await contact.evaluate(element => element.classList.contains("ps-cf-group")), true);
    await contact.getByLabel("Phone", {exact:true}).fill("+380 98 000 0000");
    // The rows: a section is named by its heading, its paragraphs are table lines.
    const sections = page.getByRole("group", {name:"Sections", exact:true});
    await sections.locator(".rc-collapse-title", {hasText:"Look at the animals"}).waitFor();
    assert.equal(await sections.locator(".ps-rows.is-lines").count(), 1);
    assert.equal(await sections.getByRole("textbox", {name:"Paragraph text", exact:true}).inputValue(), "Remember the name you like.");
    assert.equal(await page.getByText(/Row 1$/).count(), 0, "no generic row names when the row has text");
    // The intro clears with ×: the field is then without a value.
    await button("Clear Intro").click();
    assert.equal(await page.getByLabel("Intro", {exact:true}).inputValue(), "");
    // Without a theme scale there is no spacing control.
    assert.equal(await page.getByRole("button", {name:/^Spacing of /}).count(), 0);

    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await saved;
    const written = state.writes[0].values;
    assert.equal(written.some(value => value.field_id === id(11)), false, "a cleared optional field has no value");
    assert.equal(written.find(value => value.field_id === id(12)).text_value, "Write to Iryna");
    const group = written.find(value => value.field_id === id(13));
    assert.equal(group.state, "container");
    assert.equal(written.find(value => value.field_id === id(14)).parent_value_id, group.value_id);
    assert.equal("spacing" in state.writes[0].body, false);

    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("modules and blocks take space above and below from the theme's spacing scale", {timeout:120_000}, async () => {
  const state = fixture(["m", "l"]);
  await desk();
  const {browser, page, errors} = await open(state);
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    // A module's spacing button opens the two choices: theme default, none and the theme's steps.
    await button("Spacing of Modules · Row 1").click();
    const popover = page.getByRole("dialog", {name:"Spacing of Modules · Row 1"}).or(page.locator(".ps-spacing-popover"));
    const above = popover.getByLabel("Space above", {exact:true});
    assert.deepEqual(await above.locator("option").allTextContents(), ["Theme default", "None", "Medium", "Large"]);
    await above.selectOption("l");
    await popover.getByLabel("Space below", {exact:true}).selectOption("none");
    await page.keyboard.press("Escape");
    assert.equal((await button("Spacing of Modules · Row 1").textContent()).trim(), "↑L ↓0");
    // A block's settings offer the same choices.
    await page.getByRole("group", {name:"Block 1: Paragraph", exact:true}).click();
    const settings = page.locator(".ps-inspector-spacing");
    await settings.getByLabel("Space below", {exact:true}).selectOption("m");

    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await saved;
    assert.deepEqual(state.writes[0].body.spacing, {[id(520)]:{top:"l", bottom:"none"}, [id(301)]:{bottom:"m"}});

    // Removing the block drops its spacing from the next save.
    state.article = {...state.article, body:{...state.writes[0].body}};
    await page.locator('.ps-block[data-block-type="core.paragraph"]').focus();
    await button("Options", page.getByRole("toolbar", {name:"Block tools", exact:true})).click();
    await page.getByRole("menuitem", {name:"Remove block", exact:true}).click();
    const again = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await again;
    assert.deepEqual(state.writes[1].body.spacing, {[id(520)]:{top:"l", bottom:"none"}});
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
