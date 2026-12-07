import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// The article editor's field form: inputs at once instead of "Add" buttons, an inline clear, groups
// as panels, short repeaters as table lines named by their text, and the Design tab of flexible modules
// and blocks from the theme's design catalog, saved in the body's design map: presets, gradients,
// background images, copy and paste, the Design popover of table lines and the layout previews.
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
    if (path === "/api/v1/layouts") return reply({layouts:[], ...(state.design ? {design:state.design} : {})});
    if (/^\/api\/v1\/layouts\/[^/]+\/preview$/.test(path)) {
      state.previews.push(path + url.search);
      return route.fulfill({contentType:"image/svg+xml", body:'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><rect width="100" height="60" fill="#1f4d38"/></svg>'});
    }
    if (path === "/api/v1/media/selections" || path === "/api/v1/media/selections/summaries") return reply({items:state.media});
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

function fixture(design) {
  return {writes:[], previews:[], media:[], design, schema:{version:1, definition:{...page_, site_id:id(9), fields, groups}},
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
    // Without a theme scale there is no Design tab.
    assert.equal(await page.getByRole("tab", {name:"Design", exact:true}).count(), 0);

    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await saved;
    const written = state.writes[0].values;
    assert.equal(written.some(value => value.field_id === id(11)), false, "a cleared optional field has no value");
    assert.equal(written.find(value => value.field_id === id(12)).text_value, "Write to Iryna");
    const group = written.find(value => value.field_id === id(13));
    assert.equal(group.state, "container");
    assert.equal(written.find(value => value.field_id === id(14)).parent_value_id, group.value_id);
    assert.equal("design" in state.writes[0].body, false);

    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

const designCatalog = {
  palette:[{key:"forest", label:"Forest", value:"#1f4d38"}, {key:"mint", label:"Mint", value:"#9be3b5"}],
  font_sizes:["m", "xl"], font_weights:[400, 700], spacing:["m", "l"], widths:["content", "full"], responsive:true,
  blocks:{supports:["background", "text", "padding", "margin", "align", "anchor"]},
  layouts:{banner:{supports:["background", "elements", "padding", "width", "align", "anchor"], elements:[{key:"title", label:"Banner title"}]}},
  repeaters:{sections:{supports:["background", "elements", "padding", "margin", "anchor"], elements:[{key:"heading", label:"Section heading"}]}, "*":{supports:["padding"]}},
};

test("modules and blocks get a Design tab from the theme's design catalog", {timeout:120_000}, async () => {
  const state = fixture(designCatalog);
  await desk();
  const {browser, page, errors} = await open(state);
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    // The module's Design tab: background swatch, element style, padding, width and anchor.
    const module = page.getByRole("group", {name:"Modules · Row 1", exact:true}).locator("xpath=ancestor::div[contains(@class,'rc-collapse')][1]");
    await module.getByRole("tab", {name:"Design", exact:true}).click();
    const panel = module.locator(".ps-design");
    await panel.getByRole("radiogroup", {name:"Colour", exact:true}).getByTitle("Forest", {exact:true}).click();
    await panel.getByRole("radiogroup", {name:"Colour of Banner title", exact:true}).getByTitle("Mint", {exact:true}).click();
    await panel.getByRole("radio", {name:"Size XL", exact:true}).check({force:true});
    const top = panel.getByLabel("Padding top", {exact:true});
    assert.deepEqual(await top.locator("option").allTextContents(), ["—", "0", "M", "L"]);
    assert.deepEqual(await top.locator("option").evaluateAll(options => options.map(option => option.title)), ["Theme default", "None", "Medium", "Large"]);
    await top.selectOption("l");
    await panel.getByRole("radio", {name:"Full width", exact:true}).check({force:true});
    await panel.getByLabel("Anchor", {exact:true}).fill("adopt");
    // On a phone only spacing, sizes and alignment change; a phone value follows the desktop until set.
    await panel.locator(".ps-design-tools").getByText("Phone", {exact:true}).click();
    assert.equal(await panel.getByRole("radiogroup", {name:"Colour", exact:true}).count(), 0);
    assert.equal(await top.locator("option").first().textContent(), "↳ L");
    assert.equal(await top.locator("option").first().getAttribute("title"), "As on desktop (L)");
    await top.selectOption("m");
    await page.getByText("Forest · ↑L · #adopt", {exact:true}).waitFor();
    // A repeater's row has a Design tab too; its table-line rows (paragraphs) have none.
    const section = page.locator(".rc-collapse", {has: page.locator(".rc-collapse-title", {hasText:"Look at the animals"})}).first();
    await section.getByRole("tab", {name:"Design", exact:true}).click();
    const sectionDesign = section.locator(".ps-design").first();
    await sectionDesign.getByLabel("Margin bottom", {exact:true}).selectOption("l");
    await sectionDesign.getByRole("radiogroup", {name:"Colour of Section heading", exact:true}).getByTitle("Mint", {exact:true}).click();
    assert.equal(await section.locator(".ps-rows.is-lines").getByRole("tab", {name:"Design", exact:true}).count(), 0);
    // A block's settings have the same Design tab.
    await page.getByRole("group", {name:"Block 1: Paragraph", exact:true}).click();
    const inspector = page.locator(".ps-block-inspector");
    await inspector.getByRole("tab", {name:"Design", exact:true}).click();
    await inspector.getByLabel("Padding bottom", {exact:true}).selectOption("m");
    await inspector.getByRole("radio", {name:"Centre", exact:true}).check({force:true});

    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await saved;
    assert.deepEqual(state.writes[0].body.design, {
      [id(520)]:{background:{color:"forest"}, elements:{title:{color:"mint", size:"xl"}}, padding:{top:"l"}, width:"full", anchor:"adopt",
        mobile:{padding:{top:"m"}}},
      [id(301)]:{padding:{bottom:"m"}, align:{text:"center"}},
      [id(510)]:{elements:{heading:{color:"mint"}}, margin:{bottom:"l"}},
    });

    // Removing the block drops its design from the next save.
    state.article = {...state.article, body:{...state.writes[0].body}};
    await page.locator('.ps-block[data-block-type="core.paragraph"]').focus();
    await button("Options", page.getByRole("toolbar", {name:"Block tools", exact:true})).click();
    await page.getByRole("menuitem", {name:"Remove block", exact:true}).click();
    const again = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await again;
    assert.deepEqual(Object.keys(state.writes[1].body.design).sort(), [id(510), id(520)].sort());
    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("presets, gradients, background images, copy and paste, card designs and layout previews", {timeout:120_000}, async () => {
  const preview = "/api/v1/layouts/banner/preview?v=0123456789abcdef";
  const state = fixture({...designCatalog,
    gradients:[{key:"sunrise", label:"Sunrise", value:"linear-gradient(135deg, #1f4d38, #9be3b5 80%)"}],
    presets:{dark:{label:"Dark band", description:"Light text on forest.", design:{background:{color:"forest"}, padding:{top:"l", bottom:"l"}}}},
    layouts:{banner:{supports:["background", "image", "elements", "padding", "anchor"], elements:[{key:"title", label:"Banner title"}],
      presets:["dark"], description:"A wide band with a title.", preview}},
  });
  state.media = [{file_id:id(51), version_id:id(61), name:"hall.jpg", bytes:2048, detected_type:"image/jpeg", editorial:true,
    featured_rendition:false, inline_rendition:true}];
  await desk();
  const {browser, page, errors} = await open(state);
  try {
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    const module = page.getByRole("group", {name:"Modules · Row 1", exact:true}).locator("xpath=ancestor::div[contains(@class,'rc-collapse')][1]");
    await module.getByRole("tab", {name:"Design", exact:true}).click();
    const panel = module.locator(".ps-design");
    // A preset card applies the theme's set; its values show as "↳" where the editor has none.
    await panel.getByRole("radiogroup", {name:"Style", exact:true}).getByText("Dark band", {exact:true}).click();
    const top = panel.getByLabel("Padding top", {exact:true});
    assert.equal(await top.locator("option").first().textContent(), "↳ L");
    assert.equal(await top.locator("option").first().getAttribute("title"), "From the style (L)");
    assert.equal(await panel.getByRole("radiogroup", {name:"Colour", exact:true}).locator(".ps-swatch.is-inherited").getAttribute("title"), "From the style (Forest)");
    await panel.getByRole("radiogroup", {name:"Gradient", exact:true}).getByTitle("Sunrise", {exact:true}).click();
    // The background image comes from the media library, then fits, takes a focus point and an overlay.
    await button("Choose image", panel.getByRole("group", {name:"Background image", exact:true})).click();
    const dialog = page.getByRole("dialog", {name:"Background image", exact:true});
    await button("hall.jpg", dialog).click();
    await button("Use this image", dialog).click();
    await dialog.waitFor({state:"detached"});
    await panel.locator("bdi", {hasText:"hall.jpg"}).waitFor();
    await panel.getByRole("radio", {name:"Show the whole image", exact:true}).check({force:true});
    await panel.getByRole("radiogroup", {name:"Focus", exact:true}).getByTitle("Top", {exact:true}).click();
    await panel.getByRole("radiogroup", {name:"Overlay", exact:true}).getByTitle("Forest", {exact:true}).click();
    const strength = panel.getByLabel("Overlay strength", {exact:true});
    await strength.focus();
    await page.keyboard.press("ArrowRight");
    await panel.getByText("60%", {exact:true}).waitFor();
    await page.getByText("Dark band · Sunrise · ▣", {exact:true}).waitFor();
    // Copy and paste carry the design to a repeater row.
    await button("Copy design", panel).click();
    const section = page.locator(".rc-collapse", {has: page.locator(".rc-collapse-title", {hasText:"Look at the animals"})}).first();
    await section.getByRole("tab", {name:"Design", exact:true}).click();
    await button("Paste design", section.locator(".ps-design").first()).click();
    // A table line (a paragraph card) opens its design in a popover at the end of the line.
    await section.getByRole("tab", {name:"Content", exact:true}).click();
    await button("Design of Remember the name you like.").click();
    const popover = page.locator(".ps-design-popover");
    await popover.getByLabel("Padding top", {exact:true}).selectOption("m");
    await page.keyboard.press("Escape");
    await popover.waitFor({state:"detached"});
    assert.equal(await page.locator(".ps-row-design.is-set").count(), 1);
    // The module picker shows the theme's preview image and description for its layouts.
    await button("Add Modules module").click();
    const picker = page.locator(".ps-module-picker");
    await picker.getByText("A wide band with a title.", {exact:true}).waitFor();
    assert.equal(await picker.locator("img.ps-layout-preview").getAttribute("src"), preview);
    await picker.locator("img.ps-layout-preview").evaluate(image => image.decode());
    await page.keyboard.press("Escape");

    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${state.article.content_id}`) && response.request().method() === "PUT");
    await button("Save draft").click();
    await saved;
    const moduleDesign = {preset:"dark", background:{gradient:"sunrise", image:{version_id:id(61), size:"contain", position:"top", overlay:"forest", opacity:60}}};
    assert.deepEqual(state.writes[0].body.design, {[id(520)]:moduleDesign, [id(510)]:moduleDesign, [id(512)]:{padding:{top:"m"}}});
    assert.deepEqual(state.previews, [preview]);
    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
