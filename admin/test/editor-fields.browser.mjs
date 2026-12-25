import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// Wave 5 C: field groups as metaboxes (positions, seamless, collapsed, labels beside controls),
// field instructions, a body-less type, the account's layout on the server (and the move of this
// browser's old values), approved thumbnails for editors, and the builder's group settings.
const root = fileURLToPath(new URL("../", import.meta.url));
const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const origin = "http://fields.localhost";
// A 1x1 JPEG, served as the approved rendition.
const jpeg = Buffer.from("/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA=", "base64");

let bundle;
async function desk() {
  if (!bundle) {
    const {outputFiles} = await build({absWorkingDir:root, plugins:[deskSassPlugin()], entryPoints:["src/main.tsx", "styles/desk.scss"],
      bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic", outdir:"fields-test", external:["/admin/*"]});
    bundle = {javascript:outputFiles.find(file => file.path.endsWith("main.js")).text, css:outputFiles.find(file => file.path.endsWith("desk.css")).text};
  }
  return bundle;
}

const book = {type_id:id(1), key:"book", label:"Book", namespace:"library", settings:{supports:["categories", "featured_image"]}};
const fields = [
  {id:id(11), key:"isbn", label:"ISBN", kind:"text", group:"details", instructions:"Thirteen digits, without hyphens."},
  {id:id(12), key:"subtitle", label:"Subtitle", kind:"text", group:"details"},
  {id:id(13), key:"review_note", label:"Review note", kind:"text", group:"notes"},
  {id:id(14), key:"published_on", label:"Published on", kind:"date", group:"extra"},
  {id:id(15), key:"cover_note", label:"Cover note", kind:"text", group:"cover"},
];
const groups = [
  {key:"details", title:"Book details", position:"after_title", label_placement:"left"},
  {key:"notes", title:"Editorial notes", position:"side"},
  {key:"extra", title:"Extras", collapsed:true},
  {key:"cover", title:"Cover", style:"seamless", order:5},
];
const value = (number, fieldNumber, extra) => ({value_id:id(number), field_id:id(fieldNumber), state:"scalar", kind:"text", ...extra});

function serve(context, state, session) {
  return context.route(origin + "/**", async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname, method = request.method();
    const reply = (json, status = 200) => route.fulfill({json, status});
    const {javascript, css} = await desk();
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>' + css + '</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:javascript});
    if (path === "/api/v1/session") return reply(session);
    if (path === "/api/v1/session/preferences/editor") {
      if (method === "PUT") {
        state.preferenceWrites.push({tag:request.headers()["if-match"], body:request.postDataJSON()});
        if (request.headers()["if-match"] !== `"${state.preferences.version}"`) return reply({title:"stale"}, 412);
        state.preferences = {version:state.preferences.version + 1, preferences:request.postDataJSON()};
      }
      return reply(state.preferences);
    }
    if (path === "/api/v1/types") return reply({items:[book]});
    if (path === `/api/v1/types/${book.type_id}`) {
      if (method === "PUT") {
        const definition = request.postDataJSON();
        state.schemaWrites.push(definition);
        state.schema = {version:state.schema.version + 1, definition};
      }
      return reply(state.schema);
    }
    if (path === `/api/v1/types/${book.type_id}/settings`) return reply({type_id:book.type_id, version:1, settings:book.settings});
    if (path === "/api/v1/content") return reply({items:state.article ? [state.article] : [], total:1, page:1});
    if (state.article && path === `/api/v1/content/${state.article.content_id}`) {
      if (method === "PUT") {
        const changes = request.postDataJSON();
        state.writes.push(changes);
        state.article = {...state.article, ...changes, version:state.article.version + 1, draft_revision:state.article.draft_revision + 1};
        if (state.onSave) state.article = state.onSave(state.article, changes);
      }
      return reply(state.article);
    }
    if (state.article && path === `/api/v1/content/${state.article.content_id}/publication` && method === "POST") {
      const pub = request.postDataJSON();
      state.publications = [...(state.publications ?? []), pub];
      state.article = {...state.article, version:state.article.version + 1, published_revision:pub.revision, path:pub.path, visibility:pub.visibility};
      return reply(state.article);
    }
    if (path === "/api/v1/media/selections" || path === "/api/v1/media/selections/summaries") return reply({items:state.media});
    if (/^\/api\/v1\/media\/versions\/[^/]+\/thumbnail$/.test(path)) {
      state.thumbnails.push(path.split("/")[5]);
      return route.fulfill({status:200, contentType:"image/jpeg", body:jpeg});
    }
    if (path.endsWith("/schedule")) return reply({title:"Not found"}, 404);
    if (path.endsWith("/preview")) {
      state.previews.push(path);
      return reply({title:"Not found"}, 404);
    }
    if (path.endsWith("/texts")) return reply({version_id:path.split("/")[5], locale:"en", alt:"", caption:"", revision:0});
    return reply({items:[], layouts:[]});
  });
}

async function waitUntil(page, check) {
  for (let attempt = 0; attempt < 60 && !check(); attempt++) await page.waitForTimeout(100);
  assert.ok(check(), "condition not reached");
}

test("field groups render as boxes by position, with instructions, a body-less save and the account's layout", {timeout:120_000}, async () => {
  const contentID = id(2);
  const state = {
    writes:[], schemaWrites:[], preferenceWrites:[], thumbnails:[], previews:[], media:[],
    preferences:{version:0, preferences:{}},
    schema:{version:3, definition:{...book, site_id:id(9), fields:fields.map(f => f.key === "subtitle" ? {...f, presentation:{hidden:true}} : f), groups}},
    article:{content_id:contentID, type_id:book.type_id, type_key:"book", locale:"en", title:"The Seed Atlas", slug:"the-seed-atlas",
      version:5, draft_revision:5, generation:1, visibility:"public", schema_version:3, term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, blocks:[{id:id(301), type:"core.paragraph", version:1, attrs:{text:"Old body text."}}]},
      values:[value(405, 12, {text_value:"Retained"}), value(401, 11, {text_value:"9780000000001"}), value(402, 13, {text_value:"Check the cover"}),
        value(403, 14, {kind:"date", date_value:""}), value(404, 15, {text_value:"Matte"})]},
  };
  await desk(); // Build before the first navigation, which would otherwise wait for it.
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await serve(context, state, {username:"marta", role:"admin", site_id:id(9), user_id:id(8), capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
       public_origin:"https://books.example"});
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    const box = name => page.getByRole("region", {name, exact:true});

    // This browser's old layout and editor choice move to the account on the first load.
    await page.goto(`${origin}/admin/media`);
    await page.evaluate(([article]) => {
      localStorage.setItem("pressprout.desk.editor.boxes", JSON.stringify({order:["featured", "categories"], collapsed:["categories"], hidden:[]}));
      localStorage.setItem("pressprout.desk.editor.mode", JSON.stringify([[article, "block"]]));
    }, [contentID]);
    await page.goto(`${origin}/admin/articles/${contentID}`);
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    await waitUntil(page, () => state.preferenceWrites.length > 0);
    assert.deepEqual(state.preferenceWrites[0], {tag:'"0"', body:{boxes:{default:{order:["featured", "categories"], collapsed:["categories"],
      opened:["tools", "field-data"]}}, editors:[{content_id:contentID, editor:"block"}]}});
    await page.waitForFunction(() => localStorage.getItem("pressprout.desk.editor.boxes") === null && localStorage.getItem("pressprout.desk.editor.mode") === null);
    const sidebarOrder = () => page.locator(".ps-document-sidebar .rc-postbox-title").allTextContents();
    assert.deepEqual(await sidebarOrder(), ["Publish", "Featured image", "Categories", "Editorial notes", "Document settings", "Language"]);
    assert.equal(await box("Categories").locator(".rc-postbox-body").isHidden(), true);

    // Groups: high (after the title) with labels beside controls, under the editor, in the sidebar, seamless and collapsed.
    const details = box("Book details");
    assert.equal(await details.evaluate(element => !!element.closest(".ps-writing-column") && !!element.closest("#article-draft-form")), true);
    assert.equal(await page.locator(".ps-writing-column .ps-field-groups-after-title + .ps-bodyless-note").count(), 1);
    assert.equal(await details.locator(".ps-cf-flow > .ps-cf-field").first().evaluate(field => getComputedStyle(field).display), "grid");
    const isbn = details.getByRole("group", {name:"ISBN", exact:true});
    assert.equal(await isbn.locator(".ps-field-instructions").innerText(), "Thirteen digits, without hyphens.");
    assert.equal(await isbn.getAttribute("aria-describedby"), await isbn.locator(".ps-field-instructions").getAttribute("id"));
    const notes = box("Editorial notes");
    assert.equal(await notes.evaluate(element => !!element.closest(".ps-document-sidebar")), true);
    const extras = box("Extras");
    assert.equal(await extras.locator(".rc-postbox-body").isHidden(), true, "a collapsed group starts closed");
    const cover = page.getByRole("region", {name:"Cover", exact:true});
    assert.equal(await cover.evaluate(element => element.classList.contains("ps-seamless-box") && !element.querySelector(".rc-postbox-header")), true);
    assert.equal(await button("Toggle panel: Cover").count(), 0);
    const mainOrder = await page.locator(".ps-editor-main .ps-field-group-boxes > section").evaluateAll(sections => sections.map(section => section.getAttribute("aria-label")));
    assert.deepEqual(mainOrder, ["Book details", "Extras", "Cover"]);

    // A body-less type has no body editor and says what saving does to an older body.
    assert.equal(await page.getByRole("group", {name:"Editor", exact:true}).count(), 0);
    await page.getByText("This article still has body text from before. Saving it removes the body; earlier revisions keep it.", {exact:true}).waitFor();

    // A required date inside the collapsed group opens its box instead of failing silently.
    await notes.getByLabel("Review note", {exact:true}).fill("Cover approved");
    const publishBox = box("Publish");
    await button("Save draft", publishBox).click();
    await extras.locator(".rc-postbox-body").waitFor({state:"visible"});
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("type")), "date");
    assert.equal(state.writes.length, 0);
    await extras.getByLabel("Published on", {exact:true}).fill("2026-11-28");
    const saved = page.waitForResponse(response => response.url().endsWith(`/api/v1/content/${contentID}`) && response.request().method() === "PUT");
    await button("Save draft", publishBox).click();
    await saved;
    assert.equal(state.writes.length, 1);
    assert.deepEqual(state.writes[0].body, {format:"pressprout.blocks", version:1, blocks:[]});
    const written = Object.fromEntries(state.writes[0].values.map(entry => [entry.field_id, entry.text_value ?? entry.date_value]));
    assert.equal(await details.getByLabel("Subtitle", {exact:true}).count(), 0);
    assert.equal(written[id(12)], "Retained");
    assert.equal(written[id(13)], "Cover approved");
    assert.equal(written[id(14)], "2026-11-28");
    await page.getByText("Draft saved.", {exact:true}).waitFor();
    await page.locator(".ps-bodyless-note .ps-notice").waitFor({state:"detached"});

    // Layout changes are saved for this type; a reload restores them.
    await button("Toggle panel: Editorial notes").click();
    await button("Move Categories box up").click();
    await waitUntil(page, () => !!state.preferences.preferences.boxes?.[book.type_id]?.collapsed?.includes("fields:notes"));
    assert.deepEqual(state.preferences.preferences.boxes[book.type_id].order, ["categories", "featured", "fields:notes", "document", "language"]);
    assert.ok(state.preferences.preferences.boxes[book.type_id].opened.includes("fields:extra"));
    delete state.schema.definition.fields.find(f => f.key === "subtitle").presentation;
    await page.reload();
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    assert.equal(await details.getByLabel("Subtitle", {exact:true}).inputValue(), "Retained");
    assert.deepEqual((await sidebarOrder()).slice(1, 4), ["Categories", "Featured image", "Editorial notes"]);
    assert.equal(await box("Editorial notes").locator(".rc-postbox-body").isHidden(), true);
    assert.equal(await box("Extras").locator(".rc-postbox-body").isHidden(), false, "the opened group stays open");

    await page.setViewportSize({width:390, height:844});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    assert.deepEqual(errors, []);
  } finally {await browser.close();}
});

test("editors see approved thumbnails in the picker and the featured image box", {timeout:60_000}, async () => {
  const contentID = id(3);
  const shared = {file_id:id(51), version_id:id(61), name:"atlas-cover.jpg", bytes:2048, detected_type:"image/jpeg", editorial:true,
    featured_rendition:true, inline_rendition:false};
  const plain = {file_id:id(52), version_id:id(62), name:"atlas-map.png", bytes:4096, detected_type:"image/png", editorial:true,
    featured_rendition:false, inline_rendition:false};
  const state = {
    writes:[], schemaWrites:[], preferenceWrites:[], thumbnails:[], previews:[], media:[shared, plain],
    preferences:{version:0, preferences:{}},
    schema:{version:1, definition:{...book, site_id:id(9), fields:[]}},
    article:{content_id:contentID, type_id:book.type_id, type_key:"book", locale:"en", title:"Atlas", slug:"atlas", version:1, draft_revision:1,
      generation:1, visibility:"public", schema_version:1, term_ids:[], featured_image_version_id:null, values:[],
      body:{format:"pressprout.blocks", version:1, blocks:[]}},
  };
  await desk(); // Build before the first navigation, which would otherwise wait for it.
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await serve(context, state, {username:"ola", role:"editor", site_id:id(9), user_id:id(7), capabilities:["content"], 
       public_origin:"https://books.example"});
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    await page.goto(`${origin}/admin/articles/${contentID}`);
    const featured = page.getByRole("group", {name:"Featured image", exact:true});
    await button("Set featured image", featured).click();
    const dialog = page.getByRole("dialog", {name:"Featured image", exact:true});
    const coverTile = button("atlas-cover.jpg", dialog);
    await coverTile.locator("img").waitFor();
    assert.match(await coverTile.locator("img").getAttribute("src"), /^data:image\/jpeg;base64,/);
    assert.equal(await button("atlas-map.png", dialog).locator("img").count(), 0, "no approved rendition: the type icon stays");
    await coverTile.click();
    await button("Set featured image", dialog).click();
    await dialog.waitFor({state:"detached"});
    await featured.locator("img").waitFor();
    assert.deepEqual([...new Set(state.thumbnails)], [shared.version_id]);
    assert.deepEqual(state.previews, [], "editors never ask for the private preview");
  } finally {await browser.close();}
});

test("the builder edits a content type's field groups and field instructions", {timeout:60_000}, async () => {
  const state = {
    writes:[], schemaWrites:[], preferenceWrites:[], thumbnails:[], previews:[], media:[],
    preferences:{version:0, preferences:{}},
    schema:{version:2, definition:{...book, site_id:id(9), fields:[
      {id:id(21), key:"isbn", label:"ISBN", kind:"text"}, {id:id(22), key:"review_note", label:"Review note", kind:"text"}]}},
  };
  await desk(); // Build before the first navigation, which would otherwise wait for it.
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await serve(context, state, {username:"marta", role:"admin", site_id:id(9), user_id:id(8), capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
       public_origin:"https://books.example"});
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    const button = (name, within = page) => within.getByRole("button", {name, exact:true});
    await page.goto(`${origin}/admin/types/fields/type/${book.type_id}`);
    const groupsBox = page.getByRole("region", {name:"Field groups", exact:true});
    await groupsBox.getByText("All fields show in one Custom fields box.", {exact:true}).waitFor();
    await button("Add field group", groupsBox).click();
    const second = groupsBox.locator("#schema-group-group-2");
    await second.getByLabel("Group title", {exact:true}).fill("Sidebar notes");
    await second.getByLabel("Position", {exact:true}).selectOption("side");
    await second.getByLabel("Start collapsed", {exact:true}).check();

    // Fields show in their group's section; the second field moves to the new group.
    await page.getByRole("region", {name:"Fields in Custom fields", exact:true}).waitFor();
    await button("Expand all fields").click();
    const isbn = page.locator(`#schema-field-${id(21)}`);
    await isbn.getByLabel("Instructions", {exact:true}).fill("Thirteen digits.");
    // The field's group is chosen under Presentation, beside its parent.
    const reviewNote = page.locator(`#schema-field-${id(22)}`);
    await reviewNote.getByRole("tab", {name:"Presentation", exact:true}).click();
    await reviewNote.getByLabel("Field group", {exact:true}).selectOption("group-2");
    const sidebarSection = page.getByRole("region", {name:"Fields in Sidebar notes", exact:true});
    await sidebarSection.getByText("Review note", {exact:true}).first().waitFor();
    await button("Save schema").click();
    await page.getByText("Schema updated.", {exact:true}).waitFor();
    const written = state.schemaWrites[0];
    assert.deepEqual(written.groups, [{key:"fields"}, {key:"group-2", title:"Sidebar notes", position:"side", collapsed:true}]);
    assert.equal(written.fields[0].instructions, "Thirteen digits.");
    assert.equal(written.fields[0].group, undefined);
    assert.equal(written.fields[1].group, "group-2");
    // A saved group keeps its key; moving the field back to the first group drops its group name.
    assert.equal(await second.getByLabel("Group key", {exact:true}).isDisabled(), true);
    await reviewNote.getByRole("tab", {name:"Presentation", exact:true}).click();
    await reviewNote.getByLabel("Field group", {exact:true}).selectOption("fields");
    await button("Save schema").click();
    await waitUntil(page, () => state.schemaWrites.length === 2);
    assert.equal(Object.hasOwn(state.schemaWrites[1].fields[1], "group"), false);
  } finally {await browser.close();}
});

test("hidden public rich text notice appears at the field and Publish box, allows publishing, and clears after fixing", {timeout:60_000}, async () => {
  const contentID = id(4);
  const introFieldID = id(41);
  const introValID = id(401);
  const notice = "Visitors will not see this text. It contains formatting that is not supported.";
  const state = {
    writes:[], schemaWrites:[], preferenceWrites:[], thumbnails:[], previews:[], media:[], publications:[],
    preferences:{version:0, preferences:{}},
    schema:{version:1, definition:{...book, site_id:id(9), fields:[
      {id:introFieldID, key:"intro", label:"Introduction", kind:"text", text_editor:"html_source", public:true},
    ]}},
    article:{content_id:contentID, type_id:book.type_id, type_key:"book", locale:"en", title:"Atlas notes", slug:"atlas-notes",
      version:1, draft_revision:1, generation:1, schema_version:1, term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, blocks:[]},
      values:[{value_id:introValID, field_id:introFieldID, state:"scalar", kind:"text", text_value:'<p class="hidden">Secret</p>'}],
      hidden_rich_text_fields:[{value_id:introValID, field_id:introFieldID, field_key:"intro", label:"Introduction"}]},
    onSave(article) {
      const val = article.values.find(v => v.value_id === introValID);
      const hidden = typeof val?.text_value === "string" && val.text_value.includes('class=');
      return {...article, hidden_rich_text_fields: hidden ? [{value_id:introValID, field_id:introFieldID, field_key:"intro", label:"Introduction"}] : undefined};
    },
  };
  await desk();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await serve(context, state, {username:"marta", role:"admin", site_id:id(9), user_id:id(8),
      capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
      public_origin:"https://books.example"});
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    await page.goto(`${origin}/admin/articles/${contentID}`);
    // Notice appears in both the Custom fields box and the Publish box.
    const alerts = page.getByText(notice, {exact:true});
    await alerts.first().waitFor();
    assert.equal(await alerts.count(), 2, "notice should show at both the field and the Publish box");

    // Publishing remains possible while the notice is shown.
    const publishBox = page.locator("#publication-box");
    await publishBox.getByLabel("Path", {exact:true}).fill("/en/atlas-notes");
    await publishBox.getByRole("button", {name:"Publish", exact:true}).click();
    await waitUntil(page, () => state.publications.length === 1);

    // Fix the HTML source and save: both notices disappear.
    await page.getByLabel("Introduction · HTML source", {exact:true}).fill('<h3 id="details">Details</h3><p>Visible</p>');
    await publishBox.getByRole("button", {name:"Save draft", exact:true}).click();
    await waitUntil(page, () => state.writes.length === 1);
    await waitUntil(page, async () => await alerts.count() === 0);
    assert.equal(await alerts.count(), 0);
  } finally {await browser.close();}
});

test("unused optional groups with required fields do not block saving and prune when emptied", {timeout:90_000}, async () => {
  const contentID = id(5);
  const srcGroup = {id:id(51), key:"source", label:"Source", kind:"container", layout:"group", max_rows:1, group:"main_grp"};
  const srcAddr = {id:id(52), parent_id:srcGroup.id, key:"address", label:"Address", kind:"text", required:true};
  const srcNote = {id:id(53), parent_id:srcGroup.id, key:"note", label:"Note", kind:"text"};
  const closedGroup = {id:id(54), key:"closed_src", label:"Closed source", kind:"container", layout:"group", max_rows:1, group:"closed_box"};
  const closedReq = {id:id(55), parent_id:closedGroup.id, key:"code", label:"Code", kind:"text", required:true};
  const sideGroup = {id:id(56), key:"side_src", label:"Sidebar source", kind:"container", layout:"group", max_rows:1, group:"side_box"};
  const sideInner = {id:id(57), parent_id:sideGroup.id, key:"nested", label:"Nested info", kind:"container", layout:"group", max_rows:1};
  const sideReq = {id:id(58), parent_id:sideInner.id, key:"ref", label:"Ref", kind:"text", required:true};
  const picGroup = {id:id(59), key:"pic_src", label:"Picture group", kind:"container", layout:"group", max_rows:1, group:"main_grp"};
  const picReq = {id:id(60), parent_id:picGroup.id, key:"photo", label:"Photo", kind:"reference", reference_editor:"image", reference_list:true, required:true, max_rows:1};
  const reqGroup = {id:id(61), key:"req_grp", label:"Required group", kind:"container", layout:"group", required:true, max_rows:1, group:"req_box"};
  const reqField = {id:id(62), parent_id:reqGroup.id, key:"owner", label:"Owner", kind:"text", required:true};
  const cover = {file_id:id(71), version_id:id(81), name:"source-photo.jpg", bytes:1024, detected_type:"image/jpeg", editorial:true, featured_rendition:true, inline_rendition:false};

  const baseGroups = [
    {key:"main_grp", title:"Sources"},
    {key:"closed_box", title:"Collapsed sources", collapsed:true},
    {key:"side_box", title:"Sidebar sources", position:"side"},
  ];
  const state = {
    writes:[], schemaWrites:[], preferenceWrites:[], thumbnails:[], previews:[], media:[cover], publications:[],
    preferences:{version:0, preferences:{}},
    schema:{version:1, definition:{...book, site_id:id(9),
      fields:[srcGroup, srcAddr, srcNote, closedGroup, closedReq, sideGroup, sideInner, sideReq, picGroup, picReq],
      groups:baseGroups}},
    article:{content_id:contentID, type_id:book.type_id, type_key:"book", locale:"en", title:"Optional groups", slug:"optional-groups",
      version:1, draft_revision:1, generation:1, schema_version:1, term_ids:[], featured_image_version_id:null,
      body:{format:"pressprout.blocks", version:1, blocks:[]}, values:[]},
  };
  await desk();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440, height:1000}});
    await serve(context, state, {username:"marta", role:"admin", site_id:id(9), user_id:id(8),
      capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
      public_origin:"https://books.example"});
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    const saveDraft = () => page.locator("#publication-box").getByRole("button", {name:"Save draft", exact:true}).click();
    await page.goto(`${origin}/admin/articles/${contentID}`);

    const sourceBox = page.getByRole("group", {name:"Source", exact:true});
    const addrInput = sourceBox.getByLabel("Address", {exact:true});
    const noteInput = sourceBox.getByLabel("Note", {exact:true});

    // 1. Optional group untouched: no required star, saves cleanly with zero values for it.
    assert.equal(await sourceBox.locator(".ps-cf-required").count(), 0);
    await page.locator(".ps-article-title textarea").fill("Optional groups v2");
    await saveDraft();
    await waitUntil(page, () => state.writes.length === 1);
    assert.deepEqual(state.writes[0].values, []);

    // 2. Address typed and deleted again: group disappears and saves cleanly.
    await addrInput.fill("https://example.test");
    assert.equal(await sourceBox.locator(".ps-cf-required").count(), 1, "star appears once optional group is used");
    await addrInput.fill("");
    assert.equal(await sourceBox.locator(".ps-cf-required").count(), 0, "star disappears once group is pruned");
    await page.locator(".ps-article-title textarea").fill("Optional groups v3");
    await saveDraft();
    await waitUntil(page, () => state.writes.length === 2);
    assert.deepEqual(state.writes[1].values, []);

    // 3. Only optional Note filled: blocks saving and focuses Address.
    await noteInput.fill("Just a note");
    assert.equal(await sourceBox.locator(".ps-cf-required").count(), 1);
    await saveDraft();
    await page.waitForTimeout(150);
    assert.equal(state.writes.length, 2, "must not save with required Address missing in used group");
    assert.equal(await addrInput.evaluate(el => document.activeElement === el), true, "Address should be focused");

    // 4. Fill Address -> saves with the group and both fields.
    await addrInput.fill("https://example.test/doc");
    await saveDraft();
    await waitUntil(page, () => state.writes.length === 3);
    assert.ok(state.writes[2].values.some(v => v.field_id === srcGroup.id && v.state === "container"));
    assert.ok(state.writes[2].values.some(v => v.field_id === srcAddr.id && v.text_value === "https://example.test/doc"));

    // 5. Required picture inside unused optional group: chosen -> saves with group; removed -> group gone & saves.
    const picBox = page.getByRole("group", {name:"Picture group", exact:true});
    await picBox.getByRole("button", {name:"Choose image", exact:true}).click();
    const dlg = page.getByRole("dialog", {name:"Photo"});
    await dlg.getByRole("button", {name:"source-photo.jpg", exact:true}).click();
    await dlg.getByRole("button", {name:"Use this image", exact:true}).click();
    await dlg.waitFor({state:"detached"});
    await saveDraft();
    await waitUntil(page, () => state.writes.length === 4);
    assert.ok(state.writes[3].values.some(v => v.field_id === picGroup.id && v.state === "container"));
    assert.ok(state.writes[3].values.some(v => v.field_id === picReq.id && v.reference_value === cover.version_id));
    await picBox.getByRole("button", {name:"Remove image", exact:true}).click();
    await saveDraft();
    await waitUntil(page, () => state.writes.length === 5);
    assert.equal(state.writes[4].values.some(v => v.field_id === picGroup.id), false, "emptied picture group must be pruned");

    // 6. Required group untouched still blocks saving as before.
    state.schema = {version:2, definition:{...book, site_id:id(9), fields:[reqGroup, reqField], groups:[{key:"req_box", title:"Required"}]}};
    state.article = {...state.article, schema_version:2, values:[]};
    await page.reload();
    await page.locator(".ps-article-title textarea").fill("Must block");
    await saveDraft();
    await page.waitForTimeout(150);
    assert.equal(state.writes.length, 5, "required group untouched must still refuse saving");
  } finally {await browser.close();}
});
