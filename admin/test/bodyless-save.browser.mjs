import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// A type without the block editor has no body text, but its items still keep an excerpt, SEO fields
// and the design of their field rows in the body document. Every save of the editor keeps those and
// removes only the blocks: a draft, a publication, a new item, a translation and merged edits.
const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://bodyless.localhost";

let bundle;
async function desk() {
  if (!bundle) {
    const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
      bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"bodyless-test", external:["/admin/*"]});
    bundle = {javascript:outputFiles.find(file => file.path.endsWith("main.js")).text, css:outputFiles.find(file => file.path.endsWith("desk.css")).text};
  }
  return bundle;
}

const type = supports => ({type_id:id(1), key:"garden_page", label:"Garden page", namespace:"library", settings:{supports}});
const withoutEditor = type(["seo", "featured_image"]);
const withEditor = type(["editor", "seo", "featured_image"]);
const fields = [
  {id:id(20), key:"sections", label:"Sections", kind:"container", layout:"repeater", public:true},
  {id:id(21), key:"heading", label:"Heading", kind:"text", public:true, parent_id:id(20)},
];
const design = {palette:[{key:"forest", label:"Forest", value:"#1f4d38"}], spacing:["m", "l"], repeaters:{sections:{supports:["background", "anchor"]}},
  blocks:{supports:["padding"]}};
const seo = {title:"Shade plants", description:"Which plants grow in the shade.", social_title:"Plants for the shade",
  social_description:"Pictures of the shade garden.", noindex:true, canonical_content_id:id(77)};
const paragraph = {id:id(301), type:"core.paragraph", version:1, attrs:{text:"Text from before."}};
const list = {id:id(302), type:"core.list", version:1, attrs:{ordered:false, items:[{id:id(303), content:[{type:"text", text:"Fern"}]}]}};
const rowDesign = {[id(510)]:{background:{color:"forest"}, anchor:"plants"}};
const body = {format:"pressprout.blocks", version:1, blocks:[paragraph, list], list_blocks:[list.id], excerpt:"A short text for lists.", seo,
  design:{...rowDesign, [paragraph.id]:{padding:{top:"m"}}}};
const kept = {format:"pressprout.blocks", version:1, blocks:[], excerpt:body.excerpt, seo, design:rowDesign};

const editorCapabilities = ["content","publish","seo","media","taxonomy","settings"];

function serve(context, state) {
  return context.route(origin + "/**", async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
    const reply = (json, status = 200) => route.fulfill({json, status});
    const {javascript, css} = await desk();
    const article = state.article, item = `/api/v1/content/${article.content_id}`;
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
    if (path === "/api/v1/session") return reply({username:"olena", role:"editor", site_id:id(9), user_id:id(8), capabilities:state.capabilities,
      public_origin:"https://garden.example"});
    if (path === "/api/v1/session/preferences/editor") return reply({version:1, preferences:{editors:[{content_id:article.content_id, editor:"block"}]}});
    if (path === "/api/v1/layouts") return reply({layouts:[], design});
    if (path === "/api/v1/site/reading") return reply({default_locale:"en", locales:[{locale:"en"}, {locale:"fr"}]});
    if (path === "/api/v1/types") return reply({items:[state.type]});
    if (path === `/api/v1/types/${state.type.type_id}`) return reply({version:1, definition:{...state.type, site_id:id(9), fields}});
    if (path === `/api/v1/types/${state.type.type_id}/settings`) return reply({type_id:state.type.type_id, version:1, settings:state.type.settings});
    if (path === "/api/v1/content" || path === item + "/translations") {
      if (method === "POST") {
        const changes = request.postDataJSON();
        state.created.push({path, changes});
        state.saved = {...article, ...changes, content_id:id(3), path:undefined, published_revision:0, version:1, draft_revision:1};
        return reply(state.saved, 201);
      }
      return reply({items:[article], total:1, page:1});
    }
    if (path === item) {
      if (method === "PUT") {
        if (request.headers()["if-match"] !== `"${article.version}"`) return reply({title:"stale"}, 412);
        const changes = request.postDataJSON();
        // The server's rule: only the seo capability changes the SEO fields.
        if (!state.capabilities.includes("seo") && JSON.stringify(changes.body.seo) !== JSON.stringify(article.body.seo)) {
          return reply({title:"Changing SEO fields needs the SEO capability."}, 403);
        }
        state.writes.push(changes);
        state.article = {...article, ...changes, version:article.version + 1, draft_revision:article.draft_revision + 1};
      }
      return reply(state.article);
    }
    if (path === item + "/publication" && method === "POST") {
      const publication = request.postDataJSON();
      state.publications.push(publication);
      state.article = {...article, version:article.version + 1, published_revision:publication.revision, path:publication.path, visibility:publication.visibility};
      return reply(state.article);
    }
    if (path === `/api/v1/content/${id(3)}`) return reply(state.saved);
    if (path.endsWith("/schedule")) return reply({title:"Not found"}, 404);
    return reply({items:[], layouts:[]});
  });
}

async function open(contentType, {capabilities = editorCapabilities, address} = {}) {
  await desk(); // Build before the first navigation, which would otherwise wait for it.
  const state = {type:contentType, capabilities, writes:[], created:[], publications:[],
    article:{content_id:id(2), type_id:contentType.type_id, type_key:contentType.key, locale:"en", title:"Plants for the shade", slug:"shade",
      path:"/shade", version:4, draft_revision:4, published_revision:4, generation:1, visibility:"public", schema_version:1, term_ids:[],
      featured_image_version_id:null, body:structuredClone(body), values:[
        {value_id:id(410), field_id:id(20), kind:"container", state:"container", row_id:id(510), layout:"repeater", ordinal:0},
        {value_id:id(411), field_id:id(21), parent_value_id:id(410), kind:"text", state:"scalar", ordinal:0, text_value:"Ferns"}]}};
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
  await serve(context, state);
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.goto(origin + (address ?? `/admin/articles/${state.article.content_id}`));
  await page.locator(".ps-article-title textarea").waitFor();
  const button = name => page.getByRole("button", {name, exact:true});
  return {browser, page, state, errors, button,
    title:page.locator(".ps-article-title textarea"), description:page.getByRole("textbox", {name:"Search description", exact:true}),
    saved:() => page.getByText("Draft saved.", {exact:true}).waitFor()};
}

test("a type without the editor keeps excerpt, SEO and row design when only the title changes", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, title, description, saved} = await open(withoutEditor);
  try {
    await title.fill("Plants for a shady place");
    await button("Save draft").click();
    await saved();
    assert.equal(state.writes.length, 1);
    assert.equal(state.writes[0].title, "Plants for a shady place");
    assert.deepEqual(state.writes[0].body, kept);
    // A description typed in the SEO box is stored, and its neighbors stay.
    await description.fill("Ferns and hostas for the north side.");
    await button("Save draft").click();
    await page.waitForFunction(() => !document.querySelector(".ps-publish-footer .ps-primary")?.textContent?.includes("→"));
    assert.equal(state.writes.length, 2);
    assert.deepEqual(state.writes[1].body, {...kept, seo:{...seo, description:"Ferns and hostas for the north side."}});
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a type without the editor keeps them when the draft is saved and published in one step", {timeout:120_000}, async () => {
  const {browser, page, state, errors, button, title} = await open(withoutEditor);
  try {
    await title.fill("Plants for a shady place");
    await button("Save draft → Publish").click();
    await page.getByText("Publication updated.", {exact:true}).waitFor();
    assert.deepEqual(state.writes.map(write => write.body), [kept]);
    assert.deepEqual(state.publications.map(publication => publication.revision), [5]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a type without the editor keeps what somebody else saved in the meantime", {timeout:120_000}, async () => {
  const {browser, state, errors, button, title, saved} = await open(withoutEditor);
  try {
    await title.fill("Plants for a shady place");
    const theirs = {...seo, social_title:"Shade, in pictures"};
    state.article = {...state.article, version:5, draft_revision:5, body:{...state.article.body, seo:theirs}};
    await button("Save draft").click();
    await button("Keep my edits").click();
    await button("Save draft").click();
    await saved();
    assert.deepEqual(state.writes.map(write => [write.title, write.body]), [["Plants for a shady place", {...kept, seo:theirs}]]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("an author without the SEO capability can save an item of a type without the editor", {timeout:120_000}, async () => {
  const {browser, state, errors, button, title, saved} = await open(withoutEditor, {capabilities:["content"]});
  try {
    await title.fill("Plants for a shady place");
    await button("Save draft").click();
    await saved();
    assert.deepEqual(state.writes.map(write => write.body), [kept]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a new item and a translation of a type without the editor store their SEO fields", {timeout:120_000}, async () => {
  const fresh = await open(withoutEditor, {address:"/admin/articles/new"});
  try {
    await fresh.title.fill("Moss");
    await fresh.description.fill("Moss between the stones.");
    await fresh.button("Create draft").click();
    await fresh.page.getByText("Draft created.", {exact:true}).waitFor();
    assert.deepEqual(fresh.state.created.map(({path, changes}) => [path, changes.body]),
      [["/api/v1/content", {format:"pressprout.blocks", version:1, blocks:[], seo:{description:"Moss between the stones."}}]]);
    assert.deepEqual(fresh.errors, []);
  } finally {await fresh.browser.close();}

  const {browser, page, state, errors, button, title, description} = await open(withoutEditor);
  try {
    await page.getByRole("combobox", {name:"Article languages", exact:true}).selectOption("new:fr");
    await page.getByRole("heading", {name:"New translation", exact:true}).waitFor();
    await title.fill("Plantes pour l’ombre");
    await description.fill("Quelles plantes aiment l’ombre.");
    await button("Create draft").click();
    await page.getByText("Translation draft created.", {exact:true}).waitFor();
    assert.deepEqual(state.created.map(({path, changes}) => [path, changes.locale, changes.body]),
      [[`/api/v1/content/${id(2)}/translations`, "fr",
        {format:"pressprout.blocks", version:1, blocks:[], seo:{description:"Quelles plantes aiment l’ombre."}}]]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("a type with the editor saves its blocks and everything beside them unchanged", {timeout:120_000}, async () => {
  const {browser, state, errors, button, title, saved} = await open(withEditor);
  try {
    await title.fill("Plants for a shady place");
    await button("Save draft").click();
    await saved();
    assert.deepEqual(state.writes.map(write => write.body), [body]);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});
