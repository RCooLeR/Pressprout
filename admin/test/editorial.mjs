import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import {execFile} from "node:child_process";
import {randomUUID} from "node:crypto";
import {readFile} from "node:fs/promises";
import {dirname, join} from "node:path";
import test from "node:test";
import {promisify} from "node:util";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry, reloadDesk} from "./desk-menu.mjs";

// A content type's fields open from Content types › Field groups, where each type's group is a link.
async function openTypeFields(page, label) {
  await openMenuEntry(page, "Field groups");
  await page.getByRole("table", {name:"Field groups list", exact:true}).getByRole("link", {name:label, exact:true}).click();
  await page.getByRole("heading", {name:`${label} fields`, exact:true}).waitFor();
}

// The media picker dialog of an image, file or gallery field: search by filename, pick tiles, confirm.
async function pickMedia(page, title, names, confirm, prefix) {
  const dialog = page.getByRole("dialog", {name:title});
  if (prefix !== undefined) {
    await dialog.getByLabel("Search media", {exact:true}).fill(prefix);
    await dialog.getByRole("button", {name:"Search", exact:true}).click();
  }
  for (const name of names) await dialog.getByRole("button", {name, exact:true}).click();
  await dialog.getByRole("button", {name:confirm, exact:true}).click();
  await dialog.waitFor({state:"detached"});
}

// Versions of one file share its name in the picker; its details panel shows the focused version's ID.
// Toggle the same-named tiles until the panel names each wanted version, then confirm.
async function pickVersions(page, title, versions, confirm) {
  const dialog = page.getByRole("dialog", {name:title});
  const focused = dialog.getByRole("complementary", {name:"Attachment details", exact:true}).locator("code");
  for (const version of versions) {
    const tiles = dialog.getByRole("button", {name:version.name, exact:true, disabled:false});
    await tiles.first().waitFor();
    let picked = false;
    for (let index = 0, count = await tiles.count(); !picked && index < count; index++) {
      const tile = tiles.nth(index);
      if (await tile.getAttribute("aria-pressed") === "true") continue;
      await tile.click();
      picked = await focused.textContent() === version.version_id;
      if (!picked) await tile.click();
    }
    assert.ok(picked, `The picker did not offer version ${version.version_id}.`);
  }
  await dialog.getByRole("button", {name:confirm, exact:true}).click();
  await dialog.waitFor({state:"detached"});
}

function origin(name, required = true) {
  const value = process.env[name];
  if (!value && !required) return;
  const parsed = new URL(value ?? "");
  assert.match(parsed.hostname, /^(?:[a-z0-9-]+\.)*localhost$|^127\.0\.0\.1$|^\[::1\]$/, `${name} must use loopback`);
  assert.ok(["http:", "https:"].includes(parsed.protocol) && parsed.href === `${parsed.origin}/`, `${name} must be an origin`);
  return parsed;
}

const button = (page, name) => page.getByRole("button", {name, exact: true});

async function articleLibrary(page) {
  const library = page.locator(".ps-article-library");
  if (!await library.isVisible()) {
    const back = page.getByRole("button", {name:"All articles", exact:true});
    if (await back.isVisible()) await back.click();
    else await openMenuEntry(page, "All articles");
  }
  await library.waitFor({state:"visible"});
  return library;
}

async function chooseArticle(page, title) {
  const library = await articleLibrary(page);
  const article = library.locator(".ps-row-title", {hasText:typeof title === "string" ? new RegExp(title) : title}).first();
  if (typeof title === "string" && !await article.isVisible()) {
    // The default cursor page need not contain a draft created later in the suite.
    await library.getByRole("searchbox").fill(title);
    await library.locator('form[role="search"] button[type="submit"]').click();
  }
  await article.click();
}

const field = (page, name) => page.getByLabel(name, {exact: true});
const paragraphText = page => page.getByRole("textbox", {name:"Paragraph text", exact:true});
const visible = (locator) => locator.waitFor({state: "visible"});
// The media library opens a file's versions, rights and usage in its attachment details dialog.
async function closeMediaDetails(page) {
  const dialog = page.getByRole("dialog", {name: "Attachment details", exact: true});
  if (!await dialog.count()) return;
  await page.keyboard.press("Escape");
  await dialog.waitFor({state: "detached"});
}
async function openMediaVersions(page, name) {
  await closeMediaDetails(page);
  await openMenuEntry(page, "Media");
  await page.getByRole("link", {name, exact: true}).first().click();
  const details = page.getByRole("dialog", {name: "Attachment details", exact: true});
  await details.getByRole("link", {name: /^Versions \(\d+\)$/}).click();
  await visible(details.getByRole("region", {name: "Version history", exact: true}));
  return details;
}

// Edit-screen boxes are postboxes (a title and a toggle button); other disclosures are details.
async function openPostBoxes(locator) {
  const boxes = locator.locator("xpath=ancestor-or-self::section[contains(concat(' ', normalize-space(@class), ' '), ' rc-postbox ')]");
  for (let index = 0; index < await boxes.count(); index++) {
    const toggle = boxes.nth(index).locator(":scope > .rc-postbox-header > .rc-postbox-toggle");
    if (await toggle.getAttribute("aria-expanded") === "false") await toggle.click();
  }
}

async function openDisclosure(page, label) {
  const name = new RegExp("^" + label.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "$");
  const summary = page.locator("summary").filter({hasText:name});
  const box = page.locator("section.rc-postbox").filter({has:page.locator(":scope > .rc-postbox-header > .rc-postbox-title").filter({hasText:name})});
  await summary.or(box).first().waitFor({state:"attached"});
  if (await box.count()) {
    await openPostBoxes(box.first());
    return;
  }
  await openPostBoxes(summary.first());
  const containers = summary.locator("xpath=ancestor::details");
  for (let index = 0; index < await containers.count(); index++) {
    const container = containers.nth(index);
    if (await container.getAttribute("open") === null) await container.locator(":scope > summary").click();
  }
}

async function structuredBody(page) {
  await page.locator(".ps-block-editor").waitFor({state:"attached"});
  const toggle = button(page.getByRole("group", {name:"Editor", exact:true}), "Block editor");
  if (await toggle.isVisible() && await toggle.getAttribute("aria-pressed") !== "true") await toggle.click();
}

// The block inserter names blocks; the former Insert menu's labels map onto them.
const inserterNames = {"Add paragraph":"Paragraph", "Add heading":"Heading", "Add rich text":"Rich text", "Add bulleted list":"Bulleted list",
  "Add numbered list":"Numbered list", "Add image":"Image", "Add resource summary":"Resource summary", "Add reusable section":"Reusable section"};

async function insertBodyBlock(page, label) {
  await structuredBody(page);
  // Like the former Insert menu, a block goes in at the end.
  await button(page, "Add block at the end").click();
  await button(page.getByRole("dialog", {name:"Add block", exact:true}), inserterNames[label] ?? label).click();
}

// Block commands live in the selected block's toolbar: focusing a block selects it.
async function removeBlock(block) {
  await block.focus();
  await button(block, "Options").click();
  await block.page().getByRole("menuitem", {name:"Remove block", exact:true}).click();
}

async function moveBlock(page, number, direction) {
  await page.locator(".ps-block-canvas > .ps-block").nth(number - 1).focus();
  await button(page, `Move block ${number} ${direction}`).click();
}

async function seoTab(page, tab = "General") {
  await openDisclosure(page, "SEO");
  await button(page.getByRole("navigation", {name:"Search and social metadata", exact:true}), tab).click();
}


async function activateRichText(within, label) {
  const textbox = within.getByRole("textbox", {name:label, exact:true});
  // A persistent editor replaces its busy preview as soon as the module loads.
  const trigger = button(within, label).and(within.locator(':not([aria-busy="true"])'));
  const interactive = textbox.or(trigger).first();
  await visible(interactive);
  if (await textbox.isVisible()) await textbox.focus();
  else await interactive.click();
  await visible(textbox);
  assert.equal(await textbox.evaluate(element => document.activeElement === element), true);
  return textbox;
}

const headingBlock = (page, index = 0) => page.locator('.ps-block[data-block-type="core.heading"]').nth(index);
const headingPreview = (page, index = 0) => button(headingBlock(page, index), "Heading text");
const blockText = block => block.attrs.text ??
  block.attrs.document.content[0].content.map(run => run.type === "hardBreak" ? "\n" : run.text).join("");

async function fillHeading(page, value, index = 0) {
  await structuredBody(page);
  const text = await activateRichText(headingBlock(page, index), "Heading text");
  await text.fill(value);
  await text.press("Escape");
}

async function fulfillAdminAsset(route, path) {
  if (!path.startsWith("/admin/")) return false;
  const name = path.slice("/admin/".length);
  // Desk addresses (media, articles/<id>) open the desk like the server's own fallback.
  if (!name || name === "admin.css" || /^[A-Za-z0-9_-]+(?:\/[A-Za-z0-9_-]+)*$/.test(name) && !name.startsWith("chunks/")) {
    const html = name !== "admin.css";
    const body = await readFile(new URL(html ? "../index.html" : "../dist/admin.css", import.meta.url));
    await route.fulfill({contentType:html ? "text/html" : "text/css", body});
  } else if (/^[a-zA-Z0-9_/-]+\.js$/.test(name)) {
    const body = await readFile(new URL(`../dist/${name}`, import.meta.url));
    await route.fulfill({contentType:"text/javascript", body});
  } else {
    await route.fulfill({status:404});
  }
  return true;
}

async function signIn(page, admin, username, password) {
  let result = "no session response";
  try {
    await page.goto(new URL("/admin/", admin).href);
    await field(page, "Username").fill(username);
    await field(page, "Password").fill(password);
    const [response] = await Promise.all([
      page.waitForResponse(response => response.request().method() === "POST" &&
        response.url() === new URL("/api/v1/session", admin).href),
      button(page, "Sign in").click(),
    ]);
    result = `HTTP ${response.status()}`;
    const retryAfter = response.headers()["retry-after"];
    if (/^[0-9]+$/.test(retryAfter ?? "")) result += `, Retry-After ${retryAfter}s`;
    assert.ok(response.ok());
    await visible(button(page, "Sign out"));
  } catch {
    throw new Error(`Sign-in did not open the workspace for the disposable ${username} account (${result}).`);
  }
}

// These scenarios exercise editorial workflows. Keep UI-issued cookies in
// memory so fresh sign-in and authorization scenarios retain their attempt budget.
const editorialSessions = new Map();
const editorialSessionKey = (admin, account) => `${admin.origin}/${account}`;

async function openEditorialSession(page, admin, account, password) {
  const key = editorialSessionKey(admin, account);
  const cookies = editorialSessions.get(key);
  if (cookies?.length) {
    await page.context().addCookies(cookies);
    await page.goto(new URL("/admin/", admin).href);
    await visible(button(page, "Sign out"));
    return;
  }
  await signIn(page, admin, account, password);
  editorialSessions.set(key, await page.context().cookies(admin.href));
}

async function authorNestedACF(page, slug) {
  const title = `ACF field report ${slug}`;
  const group = (within, name) => within.getByRole("group", {name, exact:true});
  const section = n => group(page, `sections · Row ${n}`);
  const feature = group(section(1), "feature");
  const notice = group(section(2), "notice");
  const details = n => group(group(feature, `entries · Row ${n}`), "details");
  const tab = (entry, name) => entry.getByRole("tab", {name, exact:true});
  const tags = entry => group(entry, "tags");
  // New modules come from the layout picker.
  const layouts = page.getByRole("group", {name:"Layouts of sections", exact:true});
  const addModule = async name => {
    await button(page, "Add sections module").click();
    await layouts.getByRole("button", {name:new RegExp(`^${name}`)}).click();
  };

  await button(page, "New article").click();
  await field(page, "Content type").selectOption({label:"ACF field report"});
  await field(page, "Title").fill(title);
  await field(page, "Slug").fill(`acf-${slug}`);
  await addModule("feature");
  // A layout at its maximum stays listed but cannot be chosen.
  await button(page, "Add sections module").click();
  assert.equal(await layouts.getByRole("button", {name:/^feature/}).isDisabled(), true);
  await page.keyboard.press("Escape");
  // One feature row activates the notice minimum. An untouched, optional
  // list was valid. Check native form validity before supplying that row.
  const minimum = page.getByRole("status").filter({hasText:"Add 1 more notice row to reach the minimum of 1."});
  await visible(minimum);
  assert.equal(await minimum.locator("input").evaluate(control => control.checkValidity()), false);
  assert.equal(await field(feature, "caption").inputValue(), "Default field caption");
  await field(feature, "caption").fill("Transect survey");
  for (const [index, score] of ["3", "8"].entries()) {
    await button(feature, "Add entries row").click();
    const entry = details(index+1);
    await field(entry, "score").fill(score);
    await tab(entry, "Measurement").focus();
    await page.keyboard.press("ArrowDown");
    assert.equal(await tab(entry, "Display").getAttribute("aria-selected"), "true");
    assert.equal(await tab(entry, "Field notes").count(), 0);
    await button(entry, "Use default for visible").click();
    assert.equal(await field(entry, "visible").isChecked(), true);
    await field(entry, "visible").setChecked(index === 0);
    await button(entry, "Use default for tags").click();
    assert.equal(await field(tags(entry), "Trail").isChecked(), true);
    assert.equal(await field(tags(entry), "Weather").isChecked(), false);
    if (index === 0) {
      await field(tags(entry), "Trail").uncheck();
      await field(tags(entry), "Weather").check();
      await tab(entry, "Field notes").click();
      await field(entry, "note").fill("Sheltered observation point");
    }
  }
  // Each repeater row owns its selection even though their tab IDs in the schema match.
  assert.equal(await tab(details(1), "Field notes").getAttribute("aria-selected"), "true");
  assert.equal(await tab(details(2), "Display").getAttribute("aria-selected"), "true");

  await addModule("notice");
  assert.equal(await minimum.count(), 0);
  const headline = notice.getByLabel(/^headline/);
  await headline.fill("North gate\nOpen at noon");
  const tone = notice.getByLabel(/^tone/);
  // A retired default falls back to the first available choice.
  assert.equal(await tone.locator("option:checked").textContent(), "Information");
  await tone.selectOption({label:"Warning"});
  await button(page, "Create draft").click();
  await visible(page.getByText("Draft created.", {exact:true}));

  // Save a nested edit, then reopen the article so every assertion reads SQL-backed state.
  await field(tags(details(2)), "Trail").uncheck();
  await tab(details(2), "Measurement").click();
  await field(details(2), "score").fill("13");
  await button(page, "Save draft").click();
  await visible(page.getByText("Draft saved.", {exact:true}));
  await page.reload();
  await chooseArticle(page, title);
  await visible(field(feature, "caption"));
  assert.equal(await field(feature, "caption").inputValue(), "Transect survey");
  assert.equal(await field(details(1), "score").inputValue(), "3");
  assert.equal(await field(details(2), "score").inputValue(), "13");
  await tab(details(1), "Display").click();
  await tab(details(2), "Display").click();
  assert.equal(await field(details(1), "visible").isChecked(), true);
  assert.equal(await field(details(2), "visible").isChecked(), false);
  assert.equal(await field(tags(details(1)), "Trail").isChecked(), false);
  assert.equal(await field(tags(details(1)), "Weather").isChecked(), true);
  assert.equal(await field(tags(details(2)), "Trail").isChecked(), false);
  await visible(button(details(2), "Use default for tags"));
  await tab(details(1), "Field notes").click();
  assert.equal(await field(details(1), "note").inputValue(), "Sheltered observation point");
  assert.equal(await tab(details(2), "Field notes").count(), 0);
  assert.equal(await headline.inputValue(), "North gate\nOpen at noon");
  assert.equal(await tone.locator("option:checked").textContent(), "Warning");
}

async function authorSchemaDefaults(page, workspace, admin, slug) {
  const group = (within, name) => within.getByRole("group", {name, exact: true});
  const editSchema = async within => {
    await openTypeFields(within, "ACF field report");
    // Rows start closed; open them all to reach the nested fields. The choice
    // is remembered, so a second page of the same session may already show them.
    await within.getByRole("button", {name: /^(Expand|Collapse) all fields$/}).waitFor();
    if (await button(within, "Expand all fields").count()) await button(within, "Expand all fields").click();
  };
  // Settings sit in tabs; the first tab list in a row is the row's own.
  const tab = (row, name) => row.getByRole("tab", {name, exact: true}).first().click();
  const saved = within => visible(within.getByText("Schema updated.", {exact: true}));
  const second = await workspace.newPage();
  try {
    await second.goto(new URL("/admin/", admin).href);
    await editSchema(page);
    await editSchema(second);
    const caption = group(page, "caption");
    // An existing field keeps its parent and its storage kind.
    assert.equal(await field(caption, "Parent").count(), 0);
    assert.deepEqual(await field(caption, "Kind").locator("option").allTextContents(), ["text"]);
    assert.equal(await field(group(page, "sections"), "Parent").count(), 0);
    await field(caption, "Use editor default").uncheck();
    assert.equal(await field(caption, "Default value").count(), 0);
    const visibility = group(page, "visible");
    await field(visibility, "Default value").selectOption("false");
    const tags = group(page, "tags");
    await button(tags, "Add default item").click();
    await button(tags, "Move default item 2 up").click();
    assert.equal(await field(tags, "Default item 1").locator("option:checked").textContent(), "Weather");
    assert.equal(await field(tags, "Default item 2").locator("option:checked").textContent(), "Trail");

    await button(page, "Add field").first().click();
    await field(group(page, "New field"), "Field name").fill("default_probe");
    const probe = group(page, "default_probe");
    const newParent = field(probe, "Parent");
    assert.equal(await newParent.isEnabled(), true);
    assert.ok((await newParent.locator("option").allTextContents()).includes("sections"));
    assert.ok((await field(probe, "Kind").locator("option").allTextContents()).includes("integer"));
    await tab(probe, "Validation");
    await field(probe, "Max length").fill("1");
    await tab(probe, "General");
    await field(probe, "Use editor default").check();
    await field(probe, "Default value").fill("too long");
    assert.equal(await field(probe, "Default value").evaluate(input => input.validity.valid), false);
    // The storage kind sits under Advanced.
    await probe.getByText("Stored as", {exact: true}).click();
    await field(probe, "Kind").selectOption("integer");
    assert.equal(await field(probe, "Use editor default").count(), 0);
    await field(probe, "Kind").selectOption("text");
    assert.equal(await field(probe, "Use editor default").isChecked(), false);
    await field(probe, "Use editor default").check();
    assert.equal(await field(probe, "Default value").inputValue(), "");

    await tab(group(second, "caption"), "Presentation");
    await field(group(second, "caption"), "Filterable").check();
    await field(group(second, "tone"), "Default value").selectOption({label: "Warning"});
    await button(second, "Save schema").click();
    await saved(second);
    const stale = page.waitForResponse(response =>
      response.request().method() === "PUT" && new URL(response.url()).pathname.startsWith("/api/v1/types/"));
    await button(page, "Save schema").click();
    assert.equal((await stale).status(), 412);
    await visible(page.getByRole("heading", {name: "A newer schema is available"}));
    await button(page, "Keep my edits").click();
    assert.equal(await field(caption, "Filterable").isChecked(), true);
    assert.equal(await field(caption, "Use editor default").isChecked(), false);
    assert.equal(await field(visibility, "Default value").inputValue(), "false");
    assert.equal(await field(group(page, "tone"), "Default value").locator("option:checked").textContent(), "Warning");
    assert.equal(await field(probe, "Default value").inputValue(), "");
    await button(page, "Save schema").click();
    await saved(page);
  } finally { await second.close(); }

  await openMenuEntry(page, "All articles");
  await chooseArticle(page, `ACF field report ${slug}`);
  const feature = group(group(page, "sections · Row 1"), "feature");
  const details = number => group(group(feature, `entries · Row ${number}`), "details");
  assert.equal(await field(feature, "caption").inputValue(), "Transect survey");
  for (const number of [1, 2]) await details(number).getByRole("tab", {name: "Display", exact: true}).click();
  assert.equal(await field(details(1), "visible").isChecked(), true);
  const existingTags = group(details(1), "tags");
  assert.equal(await field(existingTags, "Trail").isChecked(), false);
  assert.equal(await field(existingTags, "Weather").isChecked(), true);
  await button(details(2), "Use default for tags").click();
  const addedTags = group(details(2), "tags");
  assert.equal(await field(addedTags, "Trail").isChecked(), true);
  assert.equal(await field(addedTags, "Weather").isChecked(), true);
  await button(page, "Use default for default_probe").click();
  assert.equal(await field(page, "default_probe").inputValue(), "");
  await button(page, "Save draft").click();
  await visible(page.getByText("Draft saved.", {exact: true}));
}

async function authorRelatedArticles(page, browser, admin, password, slug) {
  const label = "Related reading";
  const rows = randomUUID();
  const related = randomUUID();
  const typeID = randomUUID();
  const enTitle = "Orchard notes";
  const ukTitle = "Orchard calendar";
  const sourceTitle = `Reading list ${slug}`;
  const setup = await page.evaluate(async ({typeID, rows, related, label, enTitle, ukTitle}) => {
    async function post(path, body) {
      const res = await fetch(`/api/v1/${path}`, {method: "POST",
        headers: {"Content-Type":"application/json"}, body: JSON.stringify(body)});
      if (res.status !== 201) throw Error(`Fixture creation failed at ${path} (${res.status}).`);
      return res.json();
    }
    await post("types", {type_id:typeID, namespace:"browser", key:"reading", label, fields:[
      {id:rows, key:"reading", label:"Reading", kind:"container", layout:"repeater"},
      {id:related, parent_id:rows, key:"article", label:"Related article", kind:"reference"},
    ]});
    const draft = (title, locale, slug) => post("content", {type_id:typeID, title, locale, slug,
      body:{format:"pressprout.blocks",version:1,blocks:[]}, values:[]});
    const [en, uk, duplicate] = await Promise.all([
      draft(enTitle, "en", "orchard-notes"), draft(ukTitle, "uk", "orchard-calendar"), draft(enTitle, "en", "orchard-notes-later"),
    ]);
    return {en:en.content_id, uk:uk.content_id, duplicate:duplicate.content_id};
  }, {typeID, rows, related, label, enTitle, ukTitle});

  // Enable the picker on a registered type using the operator's schema editor.
  await page.reload();
  await openTypeFields(page, label);
  // Rows start closed, and the reference editor sits under Advanced in the General tab.
  await page.getByRole("group", {name:"Reading",exact:true}).getByRole("button", {name:/^Reading/}).first().click();
  const relatedRow = page.getByRole("group", {name:"Related article",exact:true});
  await relatedRow.getByRole("button", {name:/^Related article/}).click();
  await relatedRow.getByText("Stored as", {exact:true}).click();
  const editor = field(relatedRow, "Reference editor");
  assert.equal(await editor.inputValue(), "");
  await editor.selectOption({label:"Article picker"});
  await button(page, "Save schema").click();
  await visible(page.getByText("Schema updated.", {exact:true}));
  await openMenuEntry(page, "All articles");
  await button(page, "New article").click();
  await field(page, "Content type").selectOption({label});
  await field(page, "Locale").fill("uk");
  await field(page, "Title").fill(sourceTitle);
  await field(page, "Slug").fill(`reading-${slug}`);
  const row = (within, number) => within.getByRole("group", {name:`Reading · Row ${number}`, exact:true});
  const picker = (within, number) => row(within, number).getByRole("group", {name:"Related article",exact:true});
  const search = async control => {
    await field(control, "Search articles").fill("Orchard");
    await button(control, "Search").click();
  };
  for (const n of [1, 2]) {
    await button(page, "Add Reading row").click();
    await button(row(page, n), "Add Related article").click();
    await search(picker(page, n));
    await visible(button(picker(page, n), `Select ${enTitle} (en) · ${setup.duplicate}`));
    await button(picker(page, n), `Select ${enTitle} (en) · ${setup.en}`).click();
  }
  const created = page.waitForResponse(res => res.request().method() === "POST" && new URL(res.url()).pathname === "/api/v1/content");
  await button(page, "Create draft").click();
  const source = await (await created).json();
  assert.deepEqual(source.values.filter(v => v.field_id === related).map(v => v.reference_value), [setup.en, setup.en]);
  await page.reload();
  const hydrated = page.waitForResponse(res => new URL(res.url()).pathname === "/api/v1/content/summaries");
  await chooseArticle(page, sourceTitle);
  const summaries = await hydrated;
  assert.deepEqual(new URL(summaries.url()).searchParams.get("ids").split(","), [setup.en]);
  assert.deepEqual((await summaries.json()).items.map(item => item.title), [enTitle]);
  await visible(picker(page, 2).getByText(`${enTitle} (en)`, {exact:true}));

  // An editor limited to Ukrainian can keep the inherited English selection
  // while editing the source. Their search can only replace it with a visible draft.
  const local = await browser.newContext({locale: "en-US"});
  local.setDefaultTimeout(9000);
  try {
    const scoped = await local.newPage();
    await signIn(scoped, admin, "browser-local-editor", password);
    await chooseArticle(scoped, sourceTitle);
    await visible(picker(scoped, 1).getByText(/Article unavailable/));
    assert.equal(await picker(scoped, 1).getByText(enTitle, {exact:false}).count(), 0);
    await field(scoped, "Title").fill(`${sourceTitle} edited`);
    await button(scoped, "Save draft").click();
    await visible(scoped.getByText("Draft saved.", {exact:true}));
    await button(picker(scoped, 1), "Replace article").click();
    await search(picker(scoped, 1));
    const choice = button(picker(scoped, 1), `Select ${ukTitle} (uk)`);
    await visible(choice);
    assert.equal(await picker(scoped, 1).getByRole("button", {name:new RegExp(enTitle)}).count(), 0);
    await choice.click();
    await button(picker(scoped, 2), "Clear article").click();
    const saved = scoped.waitForResponse(res => res.request().method() === "PUT" && new URL(res.url()).pathname === `/api/v1/content/${source.content_id}`);
    await button(scoped, "Save draft").click();
    const result = await saved;
    assert.equal(result.status(), 200);
    const byRow = values => values.filter(v => v.field_id === rows).sort((a,b) => (a.ordinal ?? 0) - (b.ordinal ?? 0))
      .map(parent => values.find(v => v.field_id === related && v.parent_value_id === parent.value_id));
    const latest = await result.json();
    const selections = byRow(latest.values);
    const original = byRow(source.values);
    assert.deepEqual(selections.map(v => [v.value_id, v.parent_value_id]), original.map(v => [v.value_id, v.parent_value_id]));
    assert.deepEqual(selections.map(v => [v.state, v.reference_value]), [["scalar",setup.uk],["null",undefined]]);
    // The raw draft endpoint applies the same scope to a new selection.
    // The first edit was allowed to retain this target, but it is now a replacement.
    const denied = await scoped.evaluate(async ({latest, occurrence, target}) => {
      const path = `/api/v1/content/${latest.content_id}`;
      const proposed = latest.values.map(v => v.value_id === occurrence ? {...v, reference_value:target} : v);
      const write = await fetch(path, {method:"PUT", headers:{"Content-Type":"application/json","If-Match":`"${latest.version}"`},
        body: JSON.stringify({title:latest.title, slug:latest.slug, body:latest.body, values:proposed})});
      const current = await (await fetch(path)).json();
      return {status:write.status, problem:(await write.json()).type, version:current.version,
        reference:current.values.find(v => v.value_id === occurrence).reference_value};
    }, {latest, occurrence:selections[0].value_id, target:setup.en});
    assert.deepEqual(denied, {status:422, problem:"urn:pressprout:problem:article-reference-unavailable",
      version:latest.version, reference:setup.uk});
  } finally {
    await local.close();
  }
}

async function authorMediaReferences(page, browser, admin, password, slug) {
  const typeID = randomUUID(), rows = randomUUID(), imageField = randomUUID(), fileField = randomUUID();
  const label = `Media references ${slug}`, title = `Media field draft ${slug}`;
  const imageName = `${slug}-image.png`, misleadingName = `${slug}-text.png`;
  const fixture = await page.evaluate(async ({typeID, rows, imageField, fileField, label, slug, imageName, misleadingName}) => {
    const png = Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR1sAAAAASUVORK5CYII="), c => c.charCodeAt(0));
    // Detection uses actual bytes. Give the replacement its own immutable
    // payload while retaining the original filename and logical file.
    const changed = new Uint8Array(png.length + 1);
    changed.set(png);
    changed[png.length] = 1;
    async function putFixture(path, type, body) {
      const response = await fetch(path, {method: "POST", headers: {"Content-Type":type}, body});
      if (response.status !== 201) throw Error(`Could not create media fixture (${response.status}).`);
      return response.json();
    }
    const upload = (name, body, file) => putFixture(
      `/api/v1/media/files${file ? `/${file}/versions` : ""}?name=${encodeURIComponent(name)}`, "application/octet-stream", body);
    const original = await upload(imageName, png);
    const replacement = await upload(imageName, changed, original.file_id);
    const misleading = await upload(misleadingName, new TextEncoder().encode("Plain text with a misleading PNG extension."));
    await putFixture("/api/v1/types", "application/json", JSON.stringify({
      type_id:typeID, namespace:"browser", key:slug.replaceAll("-", "_"), label, fields:[
        {id:rows,key:"observations",label:"Observations",kind:"container",layout:"repeater"},
        {id:imageField,parent_id:rows,key:"photo",label:"Photo version",kind:"reference"},
        {id:fileField,parent_id:rows,key:"file",label:"Evidence file",kind:"reference"},
      ],
    }));
    return {original,replacement,misleading};
  }, {typeID, rows, imageField, fileField, label, slug, imageName, misleadingName});
  const {original, replacement, misleading} = fixture;
  assert.equal(original.file_id, replacement.file_id);
  assert.notEqual(original.version_id, replacement.version_id);
  assert.equal(original.name, replacement.name);
  assert.equal(original.detected_type, "image/png");
  assert.equal(replacement.detected_type, "image/png");
  assert.match(misleading.detected_type, /^text\/plain/);

  await page.reload();
  await openTypeFields(page, label);
  // Rows start closed, and the reference editor sits under Advanced in the General tab.
  await page.getByRole("group", {name:"Observations",exact:true}).getByRole("button", {name:/^Observations/}).first().click();
  for (const [name, mode] of [["Photo version", "Image version picker"], ["Evidence file", "File version picker"]]) {
    const row = page.getByRole("group", {name,exact:true});
    await row.getByRole("button", {name:new RegExp(`^${name}`)}).click();
    await row.getByText("Stored as", {exact:true}).click();
    const select = field(row, "Reference editor");
    assert.equal(await select.inputValue(), "");
    await select.selectOption({label:mode});
  }
  await button(page, "Save schema").click();
  await visible(page.getByText("Schema updated.", {exact:true}));
  const versionRow = version => page.getByRole("dialog").getByRole("listitem").filter({has:page.getByText(version.version_id, {exact:true})});
  await openMediaVersions(page, misleading.name);
  await button(versionRow(misleading), "Share with editors").click();
  await visible(versionRow(misleading).getByText("Shared with editors", {exact:true}));
  await openMediaVersions(page, replacement.name);
  const history = page.getByRole("region", {name:"Version history",exact:true});
  await visible(history);
  for (const version of [original, replacement]) {
    await button(versionRow(version), "Share with editors").click();
    await visible(versionRow(version).getByText("Shared with editors", {exact:true}));
  }

  const editorContext = await browser.newContext({locale: "en-US"});
  editorContext.setDefaultTimeout(9000);
  try {
    const editor = await editorContext.newPage();
    // A writer has no media capability: the Media section offers only the rights screen, never the library.
    await signIn(editor, admin, "browser-writer", password);
    assert.equal(await menuEntry(editor, "Library").count(), 0);
    assert.equal(await menuEntry(editor, "Add new media file").count(), 0);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    const row = n => editor.getByRole("group", {name:`Observations · Row ${n}`,exact:true});
    const image = n => row(n).getByRole("group", {name:"Photo version",exact:true});
    const file = row(1).getByRole("group", {name:"Evidence file",exact:true});
    // Image and file fields pick in the media picker; editors see only versions shared with them.
    const tile = (title, version) => editor.getByRole("dialog", {name:title}).getByRole("button", {name:version.name, exact:true});
    const searchMedia = async (title, prefix) => {
      const dialog = editor.getByRole("dialog", {name:title});
      await dialog.getByLabel("Search media", {exact:true}).fill(prefix);
      await dialog.getByRole("button", {name:"Search", exact:true}).click();
    };
    for (const n of [1, 2]) {
      await button(editor, "Add Observations row").click();
      await button(row(n), "Add Photo version").click();
      await button(image(n), "Choose image").click();
      await searchMedia("Photo version", slug);
      // The original and its replacement share the file name: both versions are offered.
      await visible(tile("Photo version", replacement).first());
      assert.equal(await tile("Photo version", original).count(), 2);
      assert.equal(await tile("Photo version", misleading).count(), 0);
      await pickVersions(editor, "Photo version", [original], "Use this image");
    }
    await button(row(1), "Add Evidence file").click();
    await button(file, "Choose file").click();
    await pickMedia(editor, "Evidence file", [misleading.name], "Use this file", misleadingName);
    const created = editor.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/content");
    await button(editor, "Create draft").click();
    const initial = await created;
    assert.equal(initial.status(), 201);
    const draft = await initial.json();
    await visible(editor.getByText("Draft created.", {exact:true}));
    const contentPath = `/api/v1/content/${draft.content_id}`;
    const byRow = values => values.filter(v => v.field_id === rows).sort((a,b) => (a.ordinal ?? 0) - (b.ordinal ?? 0))
      .map(parent => values.find(v => v.field_id === imageField && v.parent_value_id === parent.value_id));
    const firstImages = byRow(draft.values);
    assert.deepEqual(firstImages.map(v => v.reference_value), [original.version_id, original.version_id]);
    assert.equal(draft.values.find(v => v.field_id === fileField).reference_value, misleading.version_id);

    await button(versionRow(original), "Retract from editors").click();
    await visible(versionRow(original).getByText("Operator only", {exact:true}));
    await editor.reload();
    const hydrating = editor.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/media/selections/summaries");
    await chooseArticle(editor, title);
    const summaries = await hydrating;
    assert.equal(summaries.status(), 200);
    assert.deepEqual(new URL(summaries.url()).searchParams.get("ids").split(",").sort(), [original.version_id, misleading.version_id].sort());
    assert.deepEqual((await summaries.json()).items.map(item => item.version_id), [misleading.version_id]);
    for (const n of [1, 2]) {
      await visible(image(n).getByText(`Unavailable version ${original.version_id}`, {exact:true}));
      assert.equal(await image(n).getByText(imageName, {exact:false}).count(), 0);
    }
    const save = async () => {
      const pending = editor.waitForResponse(response => response.request().method() === "PUT" && new URL(response.url()).pathname === contentPath);
      await button(editor, "Save draft").click();
      const response = await pending;
      assert.equal(response.status(), 200);
      await visible(editor.getByText("Draft saved.", {exact:true}));
      return response.json();
    };
    await field(editor, "Title").fill(`${title} revised`);
    const pinned = await save();
    assert.deepEqual(byRow(pinned.values).map(v => v.reference_value), [original.version_id, original.version_id]);
    await button(image(1), "Replace image").click();
    await searchMedia("Photo version", slug);
    // The retracted original is gone; the one tile left with the file name is the replacement.
    await visible(tile("Photo version", replacement));
    assert.equal(await tile("Photo version", original).count(), 1);
    await pickVersions(editor, "Photo version", [replacement], "Use this image");
    await button(image(2), "Remove image").click();
    await visible(image(2).getByText("No image selected", {exact:true}));
    const updated = await save();
    const revisions = await editor.evaluate(async ({contentPath,numbers}) => {
      return Promise.all(numbers.map(async revision => {
        const response = await fetch(`${contentPath}/revisions/${revision}`);
        if (!response.ok) throw Error(`Could not read media draft revision (${response.status}).`);
        return response.json();
      }));
    }, {contentPath,numbers:[draft.draft_revision,pinned.draft_revision,updated.draft_revision]});
    assert.deepEqual(revisions.map(revision => revision.revision), [1, 2, 3]);
    assert.deepEqual(revisions.map(revision => byRow(revision.values).map(v => [v.state, v.reference_value])), [
      [["scalar",original.version_id],["scalar",original.version_id]],
      [["scalar",original.version_id],["scalar",original.version_id]],
      [["scalar",replacement.version_id],["null",undefined]],
    ]);
    for (const revision of revisions) {
      assert.deepEqual(byRow(revision.values).map(v => [v.value_id, v.parent_value_id]),
        firstImages.map(v => [v.value_id, v.parent_value_id]));
      assert.equal(revision.values.find(v => v.field_id === fileField).reference_value, misleading.version_id);
    }
  } finally {
    await editorContext.close();
  }
}

async function authorPagedSchema(page, slug) {
  const label = "Paged schema";
  const fields = Array.from({length: 52}, (_, index) => ({
    id: randomUUID(), key: `field_${index + 1}`, label: `Field ${index + 1}`,
    ...(index === 0 ? {kind: "container", layout: "repeater"} : {kind: "text"}),
    ...(index === 49 ? {max_length: 1} : {}),
  }));
  const created = await page.evaluate(async definition => (await fetch("/api/v1/types", {
    method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(definition),
  })).status, {namespace: "browser", key: `paged_${slug.replaceAll("-", "_")}`, label, fields});
  assert.equal(created, 201);
  await page.reload();
  await openTypeFields(page, label);
  const pages = page.getByRole("navigation", {name: "Schema field pages"});
  const group = name => page.getByRole("group", {name, exact: true});
  // Rows start closed unless all were expanded earlier in this session.
  const open = async name => {
    const toggle = group(name).locator(".ps-fg-toggle").first();
    if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
  };
  const tab = (name, label) => group(name).getByRole("tab", {name: label, exact: true}).first().click();
  await visible(pages.getByText("Fields 1–50 of 52", {exact: true}));
  assert.equal(await group("Field 51").count(), 0);
  // Move sits under the label and offers the moves in a popover.
  await button(group("Field 50"), "Move").click();
  await button(page, "Move field_50 down").click();
  await visible(pages.getByText("Fields 51–52 of 52", {exact: true}));
  // Focus follows the moved field onto its new page.
  assert.equal(await group("Field 50").evaluate(row => row.contains(document.activeElement)), true);

  await open("Field 50");
  await tab("Field 50", "General");
  await field(group("Field 50"), "Use editor default").check();
  await field(group("Field 50"), "Default value").fill("too long");
  await button(pages, "First page").click();
  await open("Field 1");
  await field(group("Field 1"), "Field label").fill("Parent on the first page");
  await button(page, "Save schema").click();
  await visible(page.getByRole("alert").filter({hasText: /Field 50: Use at most/}));
  assert.equal(await group("Field 50").evaluate(row => row.contains(document.activeElement)), true);
  await field(group("Field 50"), "Default value").fill("x");

  const lookup = field(page, "Find fields by label or key");
  await lookup.fill("FIELD_50");
  // Search shows only the matches, without pages, and rows cannot move meanwhile.
  await visible(page.getByRole("status").filter({hasText: "Clear search to reorder fields."}));
  assert.equal(await group("Field 51").count(), 0);
  await field(group("Field 50"), "Field name").fill("moved_field");
  assert.equal(await field(group("Field 50"), "Default value").inputValue(), "x");
  await button(page, "Clear search").click();
  // Clearing the search keeps the current page.
  await button(pages, "First page").click();
  await visible(group("Parent on the first page"));
  await visible(group("Field 51"));
  await button(pages, "Last page").click();
  await button(page, "Add field").first().click();
  await field(group("New field"), "Field name").fill("paged_child");
  // The parent is chosen under Presentation.
  await tab("paged_child", "Presentation");
  await field(group("paged_child"), "Parent").selectOption({value: fields[0].id});
  const saving = page.waitForResponse(response => response.request().method() === "PUT" && response.url().includes("/api/v1/types/"));
  await button(page, "Save schema").click();
  const response = await saving;
  assert.equal(response.status(), 200);
  const stored = (await response.json()).definition.fields;
  assert.equal(stored[0].label, "Parent on the first page");
  assert.equal(stored[49].id, fields[50].id);
  assert.equal(stored[50].id, fields[49].id);
  assert.equal(stored[50].key, "moved_field");
  assert.equal(stored[50].editor_default, "x");
  assert.equal(stored[52].parent_id, fields[0].id);
  await openMenuEntry(page, "All articles");
}

async function authorArticleLayout(page, workspace, publicSite, previewSite, slug) {
  const title = `Dispatch ${slug}`;
  const route = `/en/dispatch-${slug}`;
  const layout = field(page, "Article layout");
  const marker = "article.field-dispatch";
  await button(page, "New article").click();
  await field(page, "Content type").selectOption({label: "Book"});
  const originalTitle = `${title} first draft`;
  await field(page, "Title").fill(originalTitle);
  await field(page, "Slug").fill(`dispatch-${slug}`);
  await button(page, "Create draft").click();
  await visible(page.getByText("Draft created.", {exact: true}));
  assert.equal(await layout.inputValue(), "");
  await field(page, "Title").fill(title);
  await layout.selectOption({label: "Field dispatch"});
  const category = await page.evaluate(async slug => {
    const created = await fetch("/api/v1/taxonomy/terms", {method:"POST", headers:{"Content-Type":"application/json"},
      body:JSON.stringify({kind:"category", locale:"en", label:slug, slug})});
    if (created.status !== 201) throw new Error("Could not create historical category");
    return (await created.json()).term_id;
  }, `dispatch-category-${slug}`);
  // Seed only revision 2 with a term. Both saves still go to the live fixture.
  const contentURL = /\/api\/v1\/content\/[^/?]+$/;
  const seedCategory = route => route.request().method() === "PUT"
    ? route.continue({postData:JSON.stringify({...route.request().postDataJSON(), term_ids:[category]})})
    : route.continue();
  await page.route(contentURL, seedCategory);
  await button(page, "Save draft").click();
  await visible(page.getByText("Draft saved.", {exact: true}));
  await page.unroute(contentURL, seedCategory);
  await page.reload();
  await chooseArticle(page, title);
  assert.equal(await layout.inputValue(), "field-dispatch");

  const reader = await workspace.newPage();
  try {
    assert.equal((await reader.goto(new URL(route, publicSite).href))?.status(), 404);
    if (previewSite) {
      await button(page, "Create preview link").click();
      const link = page.getByRole("link", {name: /Open preview/});
      await visible(link);
      const preview = await workspace.newPage();
      try {
        const address = new URL(await link.getAttribute("href"));
        assert.equal(address.origin, previewSite.origin);
        assert.equal((await preview.goto(address.href))?.status(), 200);
        await visible(preview.locator(marker).getByRole("heading", {name: title, exact: true}));
      } catch {
        // Keep the private preview token out of failure output.
        throw new Error("The preview did not render the selected layout on the dedicated preview origin.");
      } finally { await preview.close(); }
    }

    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact: true}));
    assert.equal((await reader.reload())?.status(), 200);
    await visible(reader.locator(marker));

    if (previewSite) {
      const previewOption = field(page, "Preview an installed theme");
      const createPreview = button(page, "Create preview link");
      const openPreview = page.getByRole("link", {name:/Open preview/});
      await visible(page.getByText(/Draft revision 2 · Expires/));
      await openDisclosure(page, "Preview options");
      await previewOption.check();
      assert.equal(await openPreview.count(), 0);
      assert.equal(await createPreview.isDisabled(), true);
      await page.getByText("Enter theme ID and version manually", {exact:true}).click();
      await field(page, "Theme ID").fill("pressprout.archive-demo");
      await field(page, "Theme version").fill("1.1.0");
      await field(page, "Title").fill(`${title} unsaved`);
      assert.equal(await createPreview.isDisabled(), true);
      await field(page, "Title").fill(title);
      const requested = () => page.waitForResponse(response => response.request().method() === "POST" &&
        /^\/api\/v1\/content\/[^/]+\/previews$/.test(new URL(response.url()).pathname));
      const candidate = requested();
      await createPreview.click();
      const response = await candidate;
      assert.equal(response.status(), 201);
      assert.deepEqual(response.request().postDataJSON(), {revision:2, theme:{id:"pressprout.archive-demo", version:"1.1.0"}});
      await visible(page.getByText(/Draft revision 2 · Expires/));
      const preview = await workspace.newPage();
      try {
        const url = new URL(await openPreview.getAttribute("href"));
        assert.equal(url.origin, previewSite.origin);
        assert.equal((await preview.goto(url.href))?.status(), 200);
        await visible(preview.getByRole("heading", {name:title, exact:true}));
        assert.equal(await preview.locator(marker).count(), 0);
        assert.equal((await reader.reload())?.status(), 200);
        await visible(reader.locator(marker).getByRole("heading", {name:title, exact:true}));
      } catch {
        throw new Error("The candidate did not render its own layout while the active public layout remained live.");
      } finally { await preview.close(); }
      await field(page, "Theme version").fill("99.99.99");
      assert.equal(await openPreview.count(), 0);
      const unavailable = requested();
      await createPreview.click();
      assert.equal((await unavailable).status(), 422);
      await visible(page.getByRole("region", {name:"Publish", exact:true}).getByRole("alert"));
      assert.equal(await openPreview.count(), 0);
      await previewOption.uncheck();
      assert.equal(await field(page, "Theme ID").count(), 0);
      assert.equal(await createPreview.isEnabled(), true);
    }

    await layout.selectOption({label: "Theme default"});
    const clearCategory = route => route.request().method() === "PUT"
      ? route.continue({postData:JSON.stringify({...route.request().postDataJSON(), term_ids:[]})})
      : route.continue();
    await page.route(contentURL, clearCategory);
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact: true}));
    await page.unroute(contentURL, clearCategory);
    assert.equal(await page.evaluate(async ({id, slug}) =>
      (await fetch(`/api/v1/taxonomy/terms/${id}?locale=en`, {method:"DELETE", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({expected_state:{label:slug, slug, description:"", parent_id:"00000000-0000-0000-0000-000000000000"}})})).ok,
      {id:category, slug:`dispatch-category-${slug}`}), true);
    assert.equal((await reader.reload())?.status(), 200);
    await visible(reader.locator(marker));

    // Removing the category advanced the live projection's version. Reload before publishing the draft.
    const stalePublication = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname.endsWith("/publication"));
    await button(page, "Publish draft revision 3").click();
    assert.equal((await stalePublication).status(), 412);
    await visible(page.getByText("This version has changed. Reload it before saving again.", {exact:true}));
    await page.reload();
    await chooseArticle(page, title);
    // Removing a live term copied both the public edition (4) and the current draft (5).
    await button(page, "Publish draft revision 5").click();
    await visible(page.getByText("Publication updated.", {exact: true}));
    assert.equal((await reader.reload())?.status(), 200);
    await visible(reader.getByRole("heading", {name: title, exact: true}));
    assert.equal(await reader.locator(marker).count(), 0);

    await button(page, "Browse").click();
    await field(page, "Compare with saved draft").selectOption("2");
    await visible(page.locator("dd").filter({hasText: /^Field dispatch$/}));
    await visible(page.locator("dd").filter({hasText: /^Theme default$/}));
    // Compare the two older revisions without changing live revision 5.
    await field(page, "Compare against").selectOption("1");
    await visible(page.getByText("Comparison title", {exact: true}));
    await visible(page.getByText(originalTitle, {exact: true}));
    await page.getByText("Article body · Matches comparison revision", {exact: true}).click();
    const leftBody = await field(page, "Article body, selected revision").inputValue();
    assert.deepEqual(JSON.parse(leftBody), JSON.parse(await field(page, "Article body, comparison revision").inputValue()));
    await page.getByText("Assigned term IDs · Changed", {exact:true}).click();
    assert.deepEqual(JSON.parse(await field(page, "Assigned term IDs, selected revision").inputValue()), [category]);
    await visible(button(page, "Restore revision 1 as new draft"));
    await button(page, "Restore revision 2 as new draft").click();
    await visible(page.getByText("Revision 2 restored as a new draft.", {exact: true}));
    await visible(page.getByRole("alert").filter({hasText:"The restored draft omits terms no longer available in this language."}).filter({hasText:category}));
    assert.equal(await layout.inputValue(), "field-dispatch");
    assert.equal((await reader.reload())?.status(), 200);
    assert.equal(await reader.locator(marker).count(), 0);
    const trash = button(page, "Move to Trash");
    await field(page, "Title").fill(`${title} in progress`);
    assert.equal(await trash.isDisabled(), true);
    await field(page, "Title").fill(title);
    page.once("dialog", dialog => void dialog.accept());
    await trash.click();
    await visible(page.getByText("Article moved to Trash.", {exact:true}));
    assert.equal((await reader.reload())?.status(), 404);
    // The list's status views (All · Published · … · Trash) are links.
    await (await articleLibrary(page)).locator(".rc-list-views").getByRole("link", {name:/^Trash\b/}).click();
    const retained = page.getByRole("row").filter({has: page.getByText(title, {exact:true})});
    await visible(retained);
    await retained.getByRole("button", {name:`Restore ${title} as draft`, exact:true}).click();
    await visible(page.getByText("Article restored as an unpublished draft.", {exact:true}));
    // The notice shows before the list reloads, so wait for the row to leave Trash.
    await retained.waitFor({state:"detached"});
    await button(page, "Open restored draft").click();
    await visible(field(page, "Title"));
    assert.equal(await field(page, "Title").inputValue(), title);
    assert.equal(await layout.inputValue(), "field-dispatch");
    assert.equal((await reader.reload())?.status(), 404);
  } finally { await reader.close(); }
}

// Appearance → Menus (desk v2). A menu opens by its address; a key without a saved menu opens
// empty and its first save creates it. Items are found by label and then kept by their row id,
// so a renamed item stays the same locator.
async function openMenu(page, locale, key) {
  await page.goto(new URL(`/admin/menus?locale=${locale}&menu=${key}`, page.url()).href);
  await visible(page.locator(".ps-menus-key code").filter({hasText: new RegExp(`^${key}$`)}));
}

async function menuItem(page, label) {
  const escaped = label.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const name = page.locator(".ps-menus-item-label").filter({hasText: new RegExp(`^${escaped}$`)}).first();
  await visible(name);
  const id = await name.evaluate(element => element.closest("[data-menu-item]").dataset.menuItem);
  return page.locator(`[data-menu-item="${id}"]`);
}

async function itemSettings(item) {
  const toggle = item.locator("[data-menu-toggle]");
  if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
  return item.locator("fieldset");
}

async function menuSource(page, section) {
  const sources = page.getByRole("region", {name: "Add menu items", exact: true});
  const toggle = sources.getByRole("button", {name: section, exact: true});
  if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
  return sources;
}

/** A custom link, or a group heading when url is undefined. */
async function addCustomMenuLink(page, label, url) {
  const sources = await menuSource(page, "Custom links");
  const group = field(sources, "A group heading without a link (it needs sub items)");
  if (url === undefined) await group.check();
  else {
    await group.uncheck();
    await field(sources, "URL").fill(url);
  }
  await field(sources, "Link text").fill(label);
  await button(sources, "Add to menu").click();
  return menuItem(page, label);
}

async function addMenuTerm(page, section, label) {
  const sources = await menuSource(page, section);
  await sources.getByRole("tab", {name: "View all", exact: true}).click();
  await sources.getByRole("checkbox", {name: label, exact: true}).check();
  await button(sources, "Add to menu").click();
  return menuItem(page, label);
}

async function moveMenuItem(item, name) {
  const settings = await itemSettings(item);
  await button(settings, name).click();
}

function putMenu(page, locale, key = "primary") {
  return page.waitForResponse(response =>
    response.request().method() === "PUT" && new URL(response.url()).pathname === `/api/v1/navigation/${locale}/${key}`);
}

// The footer's button: after an item moves, the header's one can sit under the sticky admin bar.
const saveMenuButton = page => button(page, "Save menu").last();
const menuSaved = page => visible(page.locator(".rc-notice-success").filter({hasText: /^Menu “.+” saved\.$/}).first());

async function authorNavigation(page, second, title) {
  await openMenuEntry(page, "Menus");
  const initial = await page.evaluate(async () => {
    const response = await fetch("/api/v1/navigation/en/primary");
    return {status: response.status, etag: response.headers.get("ETag"), body: await response.json()};
  });
  assert.equal(initial.status, 200);
  assert.equal(initial.etag, '"0"');
  assert.equal(initial.body.version, 0);
  assert.deepEqual(initial.body.entries, []);

  // The article's type names its section in the add-items column.
  const typeLabel = await page.evaluate(async query => {
    const found = await (await fetch(`/api/v1/content?locale=en&q=${encodeURIComponent(query)}`)).json();
    const types = await (await fetch("/api/v1/types")).json();
    return types.items.find(type => type.type_id === found.items[0].type_id).label;
  }, "FIELD JOURNAL");
  await openMenu(page, "en", "primary");
  const sources = await menuSource(page, typeLabel);
  await sources.getByRole("tab", {name: "Search", exact: true}).click();
  await field(sources, `Search ${typeLabel}`).fill("FIELD JOURNAL");
  const foundArticles = page.waitForResponse(response => {
    const address = new URL(response.url());
    return address.pathname === "/api/v1/content" && address.searchParams.get("locale") === "en" &&
      address.searchParams.get("q") === "FIELD JOURNAL" && address.searchParams.has("page");
  });
  await button(sources.getByRole("search"), "Search").click();
  assert.equal((await foundArticles).status(), 200);
  await sources.getByRole("checkbox", {name: title, exact: true}).check();
  await button(sources, "Add to menu").click();
  const article = await menuItem(page, title);
  await field(await itemSettings(article), "Navigation label").fill("Read the field notes");
  await visible(article.getByRole("link", {name: title, exact: true}));
  const reading = await addCustomMenuLink(page, "Further reading", "https://example.com/reading");
  await moveMenuItem(reading, "Under Read the field notes");
  const contact = await addCustomMenuLink(page, "Contact", "/contact");
  await moveMenuItem(contact, "To the top");
  assert.equal(await page.locator(".rc-sortable-tree-row").first().locator(".ps-menus-item-label").innerText(), "Contact");
  const firstSave = putMenu(page, "en");
  await saveMenuButton(page).click();
  const created = await firstSave;
  assert.equal(created.status(), 200);
  assert.equal(created.request().headers()["if-match"], '"0"');
  await menuSaved(page);
  const articleID = (await created.json()).entries[1].content_id;
  assert.match(articleID, /^[0-9a-f-]{36}$/);

  // An unsaved menu asks before the selector leaves it.
  await openMenu(page, "en", "footer");
  await addCustomMenuLink(page, "Unsaved footer", "/footer");
  await field(page, "Select a menu to edit:").selectOption("primary");
  page.once("dialog", dialog => void dialog.dismiss());
  await button(page, "Select").click();
  await visible(page.locator(".ps-menus-key code").filter({hasText: /^footer$/}));
  page.once("dialog", dialog => void dialog.accept());
  await button(page, "Select").click();
  await visible(page.locator(".ps-menus-key code").filter({hasText: /^primary$/}));
  const stored = await (await page.evaluate(async () => (await fetch("/api/v1/navigation/en/primary")).json())).entries;
  assert.deepEqual(stored, [
    {label: "Contact", url: "/contact"},
    {label: "Read the field notes", content_id: articleID, children: [{label: "Further reading", url: "https://example.com/reading"}]},
  ]);

  // Two operators: the second save meets the first and reviews it.
  await openMenu(second, "en", "primary");
  await field(await itemSettings(await menuItem(page, "Contact")), "Navigation label").fill("Contact the desk");
  await field(await itemSettings(await menuItem(second, "Contact")), "Navigation label").fill("Contact the team");
  await saveMenuButton(page).click();
  await menuSaved(page);
  const staleSave = putMenu(second, "en");
  await saveMenuButton(second).click();
  assert.equal((await staleSave).status(), 412);
  await visible(second.getByRole("heading", {name: "This menu changed since you opened it.", exact: true}));
  await second.getByText("Review the current menu", {exact: true}).click();
  await visible(second.locator(".ps-menus-conflict").getByText("Contact the desk", {exact: false}));
  await button(second, "Keep my edits").click();
  await saveMenuButton(second).click();
  await menuSaved(second);

  // Each language keeps its own menu under the same key.
  await openMenu(page, "uk", "primary");
  await addCustomMenuLink(page, "Огляд", "#overview");
  await saveMenuButton(page).click();
  await menuSaved(page);
  await openMenu(page, "en", "primary");
  await menuItem(page, "Contact the team");
  await openMenu(page, "uk", "primary");
  const overview = await itemSettings(await menuItem(page, "Огляд"));
  assert.equal(await field(overview, "URL").inputValue(), "#overview");

  // A menu written through the API keeps its group, link metadata and order in the editor.
  const endpoint = "/api/v1/navigation/en/imported-footer";
  const imported = await page.evaluate(async ({endpoint, articleID}) => {
    const response = await fetch(endpoint, {method: "PUT",
      headers: {"Content-Type": "application/json", "If-Match": '"0"'},
      body: JSON.stringify({entries: [{label: "Imported resources", group: true, children: [
        {label: "Imported trail", content_id: articleID, new_tab: true, rel: "external nofollow", title: "Original trail title"},
        {label: "Back to top", url: "#"},
      ]}]})});
    return response.status;
  }, {endpoint, articleID});
  assert.equal(imported, 200);
  await openMenu(page, "en", "primary");
  await field(page, "Select a menu to edit:").selectOption("imported-footer");
  await button(page, "Select").click();
  await visible(page.locator(".ps-menus-key code").filter({hasText: /^imported-footer$/}));
  const group = await itemSettings(await menuItem(page, "Imported resources"));
  assert.equal(await field(group, "Group label").inputValue(), "Imported resources");
  assert.equal(await field(group, "URL").count(), 0);
  assert.equal(await field(await itemSettings(await menuItem(page, "Back to top")), "URL").inputValue(), "#");
  const trail = await itemSettings(await menuItem(page, "Imported trail"));
  assert.equal(await field(trail, "Link relationship (XFN)").inputValue(), "external nofollow");
  assert.equal(await field(trail, "Open link in a new tab").isChecked(), true);
  assert.equal(await field(trail, "Title attribute").inputValue(), "Original trail title");
  await field(trail, "Title attribute").fill("Updated trail title");
  const help = await addCustomMenuLink(page, "Help", undefined);
  await saveMenuButton(page).click();
  await visible(page.getByText("Fix the marked fields before saving.", {exact: true}));
  await visible(help.getByText("Add a sub item to this group before saving.", {exact: true}));
  const support = await addCustomMenuLink(page, "Contact support", "/support");
  await moveMenuItem(support, "Under Help");
  await saveMenuButton(page).click();
  await menuSaved(page);
  const footerEntries = await page.evaluate(async endpoint => (await fetch(endpoint)).json(), endpoint);
  assert.deepEqual(footerEntries.entries, [
    {label: "Imported resources", group: true, children: [
      {label: "Imported trail", content_id: articleID, new_tab: true, rel: "external nofollow", title: "Updated trail title"},
      {label: "Back to top", url: "#"},
    ]},
    {label: "Help", group: true, children: [{label: "Contact support", url: "/support"}]},
  ]);
}

async function assertNavigationDenied(page) {
  assert.equal(await menuEntry(page, "Menus").count(), 0);
  const statuses = await page.evaluate(async () => {
    const endpoint = "/api/v1/navigation/en/primary";
    const read = await fetch(endpoint);
    const write = await fetch(endpoint, {method: "PUT",
      headers: {"Content-Type": "application/json", "If-Match": '"0"'}, body: JSON.stringify({entries: []})});
    const remove = await fetch(endpoint, {method: "DELETE", headers: {"If-Match": '"1"'}});
    const locations = await fetch("/api/v1/navigation-locations/en");
    return [read.status, write.status, remove.status, locations.status];
  });
  assert.deepEqual(statuses, [403, 403, 403, 403]);
}

async function inspectRepeatedSQL(page) {
  const endpoint = "**/api/v1/diagnostics**";
  const operations = Array.from({length:16}, (_, index) =>
    ({name:"fixture.article", fingerprint:`fixture-shape-${index + 1}`, duration_us:700}));
  const first = operations[0];
  const trace = {
    started_at:"2026-01-01T12:00:00Z", duration_us:25000, method:"GET",
    outcome:"rendered", cache:"miss",
  };
  // Intercept only the diagnostics response so this acceptance case can exercise
  // repeated shapes and server-side caps without adding SQL to public routes.
  // Two later calls repeat the first shape, then two fall outside the group limit.
  const records = [
    {...trace, id:"fixture-repeated", route_fingerprint:"fixture-repeated-route",
      module_projection_generation:11,
      sql_calls:20, ungrouped_sql_calls:2, operations,
      repeated_sql:[{...first, calls:3, duration_us:2100}],
      block_render_calls:6, ungrouped_block_render_calls:1,
      block_renders:[
        {module:"fixture.module", block:"fixture.frequent", version:1, calls:4, failures:0, duration_us:16, max_duration_us:4},
        {module:"fixture.module", block:"fixture.slow", version:1, calls:1, failures:1, duration_us:8, max_duration_us:8},
      ]},
    {...trace, id:"fixture-single", route_fingerprint:"fixture-single-route", sql_calls:1, operations:[first]},
    {...trace, id:"fixture-missing"},
    {...trace, id:"fixture-forbidden"},
  ];
  const requests = [];
  let delayedResponse;
  let releaseDelayedResponse;
  const diagnosticFixture = route => {
    const address = new URL(route.request().url());
    const id = address.pathname.split("/").at(-1);
    const requestedBefore = requests.includes(id);
    requests.push(id);
    if (id === "diagnostics") {
      assert.equal(address.searchParams.get("view"), "summary");
      return route.fulfill({json:{enabled:true, items:records.map(({id}) => ({id, ...trace}))}});
    }
    if (id === "fixture-repeated" && requestedBefore) {
      delayedResponse = new Promise(resolve => { releaseDelayedResponse = resolve; })
        .then(() => route.fulfill({json:records[0]}));
      return delayedResponse;
    }
    if (id === "fixture-single" && !requestedBefore) return route.fulfill({status:503, json:{detail:"Trace service busy."}});
    if (id === "fixture-missing") return route.fulfill({status:404});
    if (id === "fixture-forbidden") return route.fulfill({status:403, json:{detail:"Operator access required."}});
    return route.fulfill({json:records.find(record => record.id === id)});
  };
  await page.route(endpoint, diagnosticFixture);
  try {
    await openMenuEntry(page, "Diagnostics");
    await visible(page.getByRole("heading", {name:"Request diagnostics"}));
    const [repeated, single, missing, forbidden] = records.map(({id}) => page.locator(`[data-trace-id="${id}"]`));
    await visible(repeated.locator("summary"));
    assert.deepEqual(requests, ["diagnostics"]);
    await repeated.locator("summary").press("Enter");
    await visible(repeated.getByText("Module projection generation", {exact:true}));
    assert.equal(await repeated.locator('dt:text-is("Module projection generation") + dd').textContent(), "11");
    await visible(repeated.getByText("Instrumented SQL calls: 20. Timeline shows 16 of 20 calls. Calls outside the group limit: 2.", {exact:true}));
    const summary = repeated.getByRole("table", {name:"Repeated SQL shapes"});
    const row = summary.getByRole("row").filter({hasText:"fixture.article"});
    assert.deepEqual(await row.getByRole("cell").allTextContents(), ["fixture.article","fixture-shape-1","3","2.10 ms"]);
    assert.equal(await repeated.getByRole("table", {name:"Storage operations"}).getByRole("row").count(), 17);
    const moduleRenders = repeated.getByRole("table", {name:"Module block renders"});
    assert.deepEqual(await moduleRenders.locator("tbody tr").first().getByRole("cell").allTextContents(),
      ["fixture.module", "fixture.slow", "1", "1", "1", "8 µs", "8 µs"]);
    await visible(repeated.getByText("Module block render calls: 6. Calls outside the group limit: 1.", {exact:true}));
    await repeated.locator("summary").click();
    await repeated.locator("summary").click();
    await visible(row);
    await auditExpandedLayout(page, "Diagnostics expanded repeated SQL and module renders");
    assert.deepEqual(requests, ["diagnostics", "fixture-repeated"]);
    await single.locator("summary").click();
    await visible(single.getByRole("alert").filter({hasText:"Trace service busy."}));
    await button(single, "Retry trace").click();
    await visible(single.getByText("Instrumented SQL calls: 1.", {exact:true}));
    assert.equal(await single.getByText("Module projection generation", {exact:true}).count(), 0);
    assert.equal(await single.getByRole("table", {name:"Repeated SQL shapes"}).count(), 0);
    assert.equal(await single.getByText(/Timeline shows|outside the group limit/).count(), 0);
    await missing.locator("summary").click();
    await visible(missing.getByText(/This trace is no longer available/));
    assert.equal(await button(missing, "Retry trace").count(), 0);
    await forbidden.locator("summary").click();
    await visible(page.getByRole("alert").filter({hasText:"Operator access required."}));
    assert.equal(await page.locator(".ps-trace").count(), 0);
    await button(page, "Refresh").click();
    await visible(repeated.locator("summary"));
    assert.deepEqual(requests, ["diagnostics", "fixture-repeated", "fixture-single", "fixture-single",
      "fixture-missing", "fixture-forbidden", "diagnostics"]);
    assert.equal(await repeated.getByRole("table", {name:"Repeated SQL shapes", includeHidden:true}).count(), 0);
    await repeated.locator("summary").click();
    await visible(repeated.getByRole("status").filter({hasText:"Loading trace…"}));
    await button(page, "Refresh").click();
    await visible(repeated.locator("summary"));
    releaseDelayedResponse();
    await delayedResponse;
    // Refreshing, by hand or live, keeps an open trace: the details it was loading arrive, once.
    await visible(repeated.getByRole("table", {name:"Repeated SQL shapes"}));
    assert.deepEqual(requests.slice(-2), ["fixture-repeated", "diagnostics"]);
  } finally {
    releaseDelayedResponse?.();
    await page.unroute(endpoint, diagnosticFixture);
  }
  await openMenuEntry(page, "All articles");
}

test("diagnostics load selected traces and recover from unavailable details [mocked]", {timeout: 30000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome", args:["--no-proxy-server"]});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5000);
    const desk = "http://diagnostics.localhost";
    await page.route(`${desk}/**`, async route => {
      const {pathname} = new URL(route.request().url());
      if (await fulfillAdminAsset(route, pathname)) return;
      if (pathname === "/api/v1/session") return route.fulfill({json:{
        username:"diagnostics-operator", role:"admin", capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
      }});
      return route.fulfill({json:{items:[]}});
    });
    await page.goto(`${desk}/admin/`);
    await inspectRepeatedSQL(page);
  } finally { await browser.close(); }
});

async function openBrowserFixture() {
  assert.equal(process.env.PRESSPROUT_BROWSER_DISPOSABLE, "1", "Use only a disposable seeded instance");
  const admin = origin("PRESSPROUT_BROWSER_ADMIN_ORIGIN");
  const publicSite = origin("PRESSPROUT_BROWSER_PUBLIC_ORIGIN");
  const previewSite = origin("PRESSPROUT_BROWSER_PREVIEW_ORIGIN", false);
  assert.notEqual(admin.hostname, publicSite.hostname);
  if (previewSite) assert.notEqual(previewSite.hostname, admin.hostname);
  const password = (await readFile(process.env.PRESSPROUT_BROWSER_PASSWORD_FILE, "utf8")).trimEnd();
  const hostRules = [admin, publicSite, previewSite].filter(site => site?.hostname.endsWith(".localhost"))
    .map(site => `MAP ${site.hostname} 127.0.0.1`).join(",");
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome",
    args: ["--no-proxy-server", ...(hostRules ? [`--host-resolver-rules=${hostRules}`] : [])]});
  return {admin, publicSite, previewSite, password, browser};
}

test("desk pages fit phone, tablet and desktop viewports", {timeout:120_000}, async t => {
  const {admin, password, browser} = await openBrowserFixture();
  const widths = [1440, 2400, 768, 360];
  const failures = [];
  const visited = [];
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:widths[0], height:900}});
    page.setDefaultTimeout(8000);
    page.on("pageerror", error => failures.push(error.message));
    const inspect = async name => {
      await page.waitForLoadState("networkidle");
      visited.push(name);
      for (const width of widths) {
        await page.setViewportSize({width, height:900});
        const overflow = await page.evaluate(() => {
          if (document.documentElement.scrollWidth <= innerWidth + 1) return [];
          return [...document.querySelectorAll("body *")].filter(element => {
            const rect = element.getBoundingClientRect();
            return rect.width && (rect.right > innerWidth + 1 || rect.left < -1);
          }).slice(0, 8).map(element => element.tagName.toLowerCase() + "." + element.className);
        });
        if (overflow.length) failures.push(name + " at " + width + "px: " + overflow.join(", "));
        if (process.env.PRESSPROUT_BROWSER_CAPTURE_LAYOUT === "1") {
          const file = name.toLowerCase().replace(/[^a-z0-9]+/g, "-") + "-" + width + ".png";
          await page.screenshot({path:join(dirname(process.env.PRESSPROUT_BROWSER_PASSWORD_FILE), file)});
        }
      }
      await page.setViewportSize({width:widths[0], height:900});
    };
    await page.goto(new URL("/admin/", admin).href);
    await visible(button(page, "Sign in"));
    await inspect("Sign in");
    await signIn(page, admin, "browser-admin", password);
    const articleTitle = "A field guide to the winter garden";
    await articleLibrary(page);
    await button(page, "New article").click();
    await field(page, "Title").fill(articleTitle);
    await field(page, "Slug").fill("winter-garden");
    await page.getByRole("textbox", {name:"Article body", exact:true}).fill("Even in winter, the garden has a story to tell. Look for seed heads, evergreen leaves and the first signs of new growth.");
    await button(page, "Create draft").click();
    await visible(page.getByText("Draft created.", {exact:true}));
    const destinations = [...new Set(await page.locator("nav.rc-admin-menu a").evaluateAll(links => links.map(link => link.getAttribute("href"))))];
    assert.ok(destinations.length > 15);
    for (const href of destinations) {
      // Flyout entries sit off screen until hovered; a DOM click follows the link like a reader's.
      await page.locator(`nav.rc-admin-menu a[href="${href}"]`).first().evaluate(link => link.click());
      await page.locator("main#main").waitFor();
      await inspect(href.replace(/^\/admin\/?/, "") || "index");
    }
    await page.setViewportSize({width:360, height:900});
    await button(page, "Menu").click();
    await openMenuEntry(page, "All articles");
    const library = page.getByRole("region", {name:"Articles", exact:true});
    await field(library, "Search articles").fill(articleTitle);
    await button(library, "Search").click();
    await library.getByRole("link", {name:articleTitle, exact:true}).click();
    await visible(field(page, "Title"));
    await inspect("Edit article");
    await button(page, "New article").click();
    await visible(field(page, "Title"));
    await page.getByRole("textbox", {name:"Article body", exact:true}).waitFor();
    await inspect("New article");
    t.diagnostic("Visited " + visited.join(", ") + " at " + widths.join(", ") + "px.");
    assert.deepEqual(failures, []);
  } finally { await browser.close(); }
});

test("a fresh site publishes its first Post and Page and survives reinitialization", {
  timeout:90_000, skip:!process.env.PRESSPROUT_BROWSER_FIRST_SITE,
}, async () => {
  const phase = process.env.PRESSPROUT_BROWSER_FIRST_SITE;
  assert.ok(phase === "initial" || phase === "restarted");
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  const username = "first-operator";
  const entries = [
    {type:"Post", locale:"en", title:"First field note", slug:"first-field-note",
      body:"The first report from the Asterion community garden.", keyword:"community garden", hidden:"draftcanary",
      search:"Search articles", query:"Search terms", submit:"Search", empty:"No articles match your search."},
    {type:"Page", locale:"uk", title:"Про нашу майстерню", slug:"about-workshop",
      body:"У майстерні Asterion ми ділимося досвідом і зустрічаємо сусідів.", keyword:"ділимося досвідом", hidden:"privatecanary",
      search:"Пошук статей", query:"Пошуковий запит", submit:"Шукати", empty:"За вашим запитом статей не знайдено."},
  ].map(entry => ({...entry, path:`/${entry.locale}/${entry.slug}`}));
  try {
    const desk = await browser.newPage({locale:"en-US"});
    const reader = await browser.newPage({locale:"en-US"});
    if (phase === "restarted") {
      const other = (await readFile(process.env.PRESSPROUT_BROWSER_FIRST_SITE_OTHER_PASSWORD_FILE, "utf8")).trimEnd();
      await desk.goto(new URL("/admin/", admin).href);
      await field(desk, "Username").fill(username);
      await field(desk, "Password").fill(other);
      const attempted = desk.waitForResponse(response => response.request().method() === "POST" &&
        response.url() === new URL("/api/v1/session", admin).href);
      await button(desk, "Sign in").click();
      assert.equal((await attempted).status(), 401);
      await visible(button(desk, "Sign in"));
    }
    await signIn(desk, admin, username, password);
    const checkArchive = async (entry, expected) => {
      assert.equal((await reader.goto(new URL(`/_pressprout/${entry.locale}/archive`, publicSite).href)).status(), 200);
      const paths = await reader.locator("main ul a").evaluateAll(links => links.map(link => link.pathname));
      assert.deepEqual(paths, expected);
    };
    const response = (path, method) => desk.waitForResponse(receipt =>
      new URL(receipt.url()).pathname === path && receipt.request().method() === method);
    const author = async (entry, visibility) => {
      await button(desk, "New article").click();
      const types = field(desk, "Content type");
      assert.deepEqual((await types.locator("option:not([disabled])").allTextContents()).sort(), ["Page","Post"]);
      await types.selectOption({label:entry.type});
      const typeID = await types.inputValue();
      await field(desk, "Locale").fill(entry.locale);
      await field(desk, "Title").fill(entry.title);
      await field(desk, "Slug").fill(entry.slug);
      await insertBodyBlock(desk, "Add paragraph");
      await structuredBody(desk);
      await paragraphText(desk).fill(entry.body);
      const creating = response("/api/v1/content", "POST");
      await button(desk, "Create draft").click();
      const created = await creating;
      assert.equal(created.status(), 201);
      const draft = await created.json();
      assert.equal(draft.locale, entry.locale);
      assert.equal(draft.type_id, typeID);
      if (!visibility) return;
      await field(desk, "Path").fill(`/${entry.locale}/${entry.slug}`);
      await field(desk, "Visibility").selectOption(visibility);
      const publishing = response(`/api/v1/content/${draft.content_id}/publication`, "POST");
      await button(desk, "Publish").click();
      assert.equal((await publishing).status(), 200);
    };

    if (phase === "initial") {
      await visible(desk.getByRole("status").filter({hasText:"No articles yet."}));
      for (const entry of entries) await checkArchive(entry, []);
      for (const entry of entries) {
        await author({ ...entry, title:entry.hidden, slug:entry.hidden, body:entry.body }, entry.locale === "uk" ? "private" : undefined);
        await author(entry, "public");
      }
    }

    for (const entry of entries) {
      assert.equal((await reader.goto(new URL(entry.path, publicSite).href)).status(), 200);
      assert.equal(await reader.locator("html").getAttribute("lang"), entry.locale);
      await visible(reader.getByRole("heading", {name:entry.title, exact:true}));
      await visible(reader.getByText(entry.body, {exact:true}));
      assert.equal(await reader.locator('meta[name="description"]').getAttribute("content"), "Community workshop and garden news.");
      await checkArchive(entry, [entry.path]);
      await reader.getByRole("link", {name:entry.search, exact:true}).click();
      assert.equal(new URL(reader.url()).pathname, `/_pressprout/${entry.locale}/search`);
      assert.equal(await reader.locator("html").getAttribute("lang"), entry.locale);
      const search = reader.getByRole("search");
      assert.equal(await search.locator('[name="mode"]').count(), 0);
      const runSearch = async (keyword, expected) => {
        await field(search, entry.query).fill(keyword);
        await button(search, entry.submit).click();
        assert.equal(new URL(reader.url()).searchParams.get("q"), keyword);
        assert.deepEqual(await reader.locator("main ul a").evaluateAll(links => links.map(link => link.pathname)), expected);
      };
      await runSearch(entry.keyword, [entry.path]);
      await runSearch("Asterion", [entry.path]);
      await runSearch(entry.hidden, []);
      await visible(reader.getByText(entry.empty, {exact:true}));
      assert.equal((await reader.goto(new URL(`/${entry.locale}/${entry.hidden}`, publicSite).href)).status(), 404);
      assert.equal((await reader.goto(new URL(`/${entry.locale}/first-site-no-such-page`, publicSite).href)).status(), 404);
    }
  } finally { await browser.close(); }
});

test("Reading settings routes readers by language and falls back from an unavailable page", {
  timeout:90_000, skip:process.env.PRESSPROUT_BROWSER_READING !== "1",
}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const desk = await browser.newPage({locale:"en-US"});
    const reader = await browser.newPage({locale:"en-US"});
    const editor = await browser.newPage({locale:"en-US"});
    for (const page of [desk, reader, editor]) page.setDefaultTimeout(9000);
    await signIn(desk, admin, "first-operator", password);
    await signIn(editor, admin, "first-site-editor", password);
    const settingsPath = "/api/v1/site/reading";
    const diagnosticsURL = new URL("/api/v1/diagnostics",admin).href;
    assert.equal(await menuEntry(editor, "Reading settings").count(), 0);
    assert.equal((await editor.request.get(new URL(settingsPath,admin).href)).status(),403);
    assert.equal((await editor.request.get(diagnosticsURL)).status(),403);
    const headers = {Origin:admin.origin};
    const types = await (await desk.request.get(new URL("/api/v1/types",admin).href)).json();
    const type = types.items.find(row=>row.label === "Page");
    assert.ok(type);
    const create = async (locale, slug, title) => {
      const made = await desk.request.post(new URL("/api/v1/content",admin).href,{headers,
        data:{type_id:type.type_id,locale,slug,title,body:[{type:"paragraph",text:title}]}});
      assert.equal(made.status(),201);
      const draft = await made.json();
      const path = `/${locale}/${slug}`;
      const url = new URL(`/api/v1/content/${draft.content_id}/publication`,admin).href;
      const published = await desk.request.post(url,{headers:{...headers,"If-Match":`"${draft.version}"`},
        data:{revision:draft.draft_revision,path,visibility:"public"}});
      assert.equal(published.status(),200);
      return {title,path,url,tag:published.headers().etag};
    };
    const english = await create("en","english-reading","Community front page");
    const ukrainian = await create("uk","ukrainian-reading","Головна майстерні");
    const alternate = await create("uk","other-reading","Інша сторінка");
    const archive = locale=>`/_pressprout/${locale}/archive`;
    const redirect = async (language,destination,path="/",method="GET") => {
      const response = await reader.request.fetch(new URL(path,publicSite).href,{
        method,headers:{"Accept-Language":language},maxRedirects:0,
      });
      assert.equal(response.status(),302);
      assert.equal(new URL(response.headers().location,publicSite).pathname,destination);
    };
    // A home without a chosen page lists that language's latest articles at its own address.
    const latestAt = async (path,heading,title) => {
      const loaded = await reader.goto(new URL(path,publicSite).href);
      assert.equal(loaded.status(),200);
      await visible(reader.getByRole("heading",{name:heading,exact:true}));
      await visible(reader.getByRole("link",{name:title,exact:true}));
      assert.equal(await reader.locator('link[rel="canonical"]').getAttribute("href"),new URL(path,publicSite).href);
    };
    const diagnostics = async () => {
      const received = await desk.request.get(diagnosticsURL);
      assert.equal(received.status(),200);
      const raw = await received.text();
      const record = JSON.parse(raw);
      assert.equal(record.enabled,true);
      return {raw,items:record.items};
    };
    const tracked = async (shortcut,destination,heading,content,hasTarget) => {
      const before = new Set((await diagnostics()).items.map(trace=>trace.id));
      const source = new URL(shortcut, publicSite);
      const campaign = {utm_source:"community calendar",gclid:"fixture-click"};
      for (const [key,value] of Object.entries(campaign)) source.searchParams.set(key,value);
      const loaded = await reader.goto(source.href);
      assert.equal(loaded.status(),200);
      const previous = await loaded.request().redirectedFrom()?.response();
      assert.equal(previous?.status(),302);
      for (const response of [previous,loaded]) {
        assert.equal(Object.keys(response.headers()).some(name=>/^(?:server-timing|pressprout-trace-id|x-.*(?:trace|debug))/i.test(name)),false);
      }
      const location = new URL(previous.headers().location,publicSite);
      assert.equal(location.origin,publicSite.origin);
      assert.equal(location.pathname,destination);
      assert.deepEqual(Object.fromEntries(location.searchParams),campaign);
      assert.equal(reader.url(),location.href);
      await visible(reader.getByRole("heading",{name:heading,exact:true}));
      await visible(content);
      assert.equal(await reader.locator('link[rel="canonical"]').getAttribute("href"),new URL(destination,publicSite).href);
      const captured = await diagnostics();
      const traces = captured.items.filter(trace=>!before.has(trace.id) && trace.outcome === "homepage_redirect");
      assert.equal(traces.length,1);
      const trace = traces[0];
      assert.equal(trace.cache,"live_homepage");
      assert.equal(trace.method,"GET");
      const names = trace.operations.map(operation=>operation.name);
      assert.equal(names.includes("reading_settings"),true);
      assert.equal(names.includes("homepage_public_targets"),hasTarget);
      assert.ok(trace.sql_calls >= (hasTarget ? 2 : 1));
      for (const operation of trace.operations) {
        assert.deepEqual(Object.keys(operation).sort(),["duration_us","fingerprint","name"]);
        assert.match(operation.fingerprint,/^[0-9a-f]+$/);
      }
      for (const raw of [...Object.keys(campaign),...Object.values(campaign),"community+calendar",publicSite.host,destination,
        "SELECT version,default_locale", "WHERE site_id="]) assert.equal(captured.raw.includes(raw),false);
    };
    // A fresh host serves its English latest articles at /, whatever the browser prefers.
    await latestAt("/","Published articles",english.title);
    await openMenuEntry(desk, "Reading settings");
    await field(desk,"Language tag").fill("uk");
    await button(desk,"Add language").click();
    desk.once("dialog",dialog=>dialog.dismiss());
    await openMenuEntry(desk, "All articles");
    await visible(desk.getByRole("heading",{name:"Reading settings",exact:true}));
    const home = locale=>desk.getByRole("group",{name:`Homepage for ${locale}`,exact:true});
    const pick = async (locale,entry) => {
      const group = home(locale);
      await field(group,"Homepage content").selectOption("static");
      await group.getByText("Find a published article or page",{exact:true}).click();
      await field(group,"Search published titles").fill(entry.title);
      await button(group,"Search").click();
      await button(group,`Choose ${entry.title}`).click();
      await visible(group.getByText(`Selected homepage: ${entry.title}`,{exact:false}));
    };
    const save = async (label,status) => {
      const sent = desk.waitForResponse(response=>new URL(response.url()).pathname === settingsPath &&
        response.request().method() === "PUT");
      await button(desk,label).click();
      assert.equal((await sent).status(),200);
      await visible(desk.getByRole("status").filter({hasText:status}));
    };
    await pick("en",english);
    await pick("uk",ukrainian);
    await field(desk,"uk as default").check();
    await field(desk,"Interface language").selectOption("uk");
    assert.equal(await field(desk,"uk як типова мова").isChecked(),true);
    await save("Зберегти налаштування читання","Налаштування читання збережено.");
    // Ukrainian, now the default, is served at /; English at /en. The root does not negotiate.
    await redirect("en;q=0.4,uk-UA;q=0.9",ukrainian.path);
    await redirect("en-US",ukrainian.path);
    await redirect("fr",ukrainian.path);
    await redirect("",ukrainian.path,"/","HEAD");
    await redirect("uk",english.path,"/en/");
    assert.equal((await reader.request.fetch(new URL("/uk",publicSite).href,{maxRedirects:0})).status(),404);
    await tracked("/en",english.path,english.title,reader.locator("main p").filter({hasText:english.title}),true);

    const withdraw = await desk.request.delete(ukrainian.url,{headers:{...headers,"If-Match":ukrainian.tag}});
    assert.equal(withdraw.status(),200);
    await latestAt("/","Опубліковані статті",alternate.title);
    await redirect("",english.path,"/en");

    await field(desk,"Мова інтерфейсу").selectOption("en");
    await pick("uk",alternate);
    await save("Save reading settings","Reading settings saved.");
    await redirect("",alternate.path);
    await button(desk,"Reset to defaults").click();
    await save("Save reading settings","Reading settings saved.");
    await latestAt("/","Published articles",english.title);
    assert.equal((await reader.goto(new URL(archive("en"),publicSite).href)).status(),200);
  } finally {await browser.close();}
});

test("Posts pages render paged local Posts and restore normal Page content when cleared", {
  timeout:90_000, skip:process.env.PRESSPROUT_BROWSER_POSTS_PAGE !== "1",
}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const desk = await browser.newPage({locale:"en-US"});
    const reader = await browser.newPage({locale:"en-US"});
    for (const page of [desk,reader]) page.setDefaultTimeout(9000);
    await signIn(desk,admin,"first-operator",password);
    const headers = {Origin:admin.origin};
    const base = new URL("/api/v1/content",admin).href;
    const types = (await (await desk.request.get(new URL("/api/v1/types",admin).href)).json()).items;
    const create = async (type,locale,slug,title,bodyText,visibility="public") => {
      const typeID = types.find(row=>row.label===type)?.type_id;
      assert.ok(typeID,type);
      const created = await desk.request.post(base,{headers,
        data:{type_id:typeID,locale,slug,title,body:[{type:"paragraph",text:bodyText}]}});
      assert.equal(created.status(),201);
      const draft = await created.json();
      const path = `/${locale}/${slug}`;
      const api = `${base}/${draft.content_id}`;
      const item = {draft,path,api,title,slug,bodyText,version:draft.version};
      if (visibility === "draft") return item;
      const published = await desk.request.post(api+"/publication",{headers:{...headers,"If-Match":`"${draft.version}"`},
        data:{revision:draft.draft_revision,path,visibility}});
      assert.equal(published.status(),200);
      return {...item,version:(await published.json()).version};
    };
    const entries = [
      {locale:"en",page:"Community Journal",body:"Original English journal introduction.",old:"Older trail notes",recent:"New trail notes"},
      {locale:"uk",page:"Щоденник майстерні",body:"Початковий опис щоденника.",old:"Попередній допис",recent:"Новий допис"},
    ];
    for (const entry of entries) {
      entry.assigned = await create("Page",entry.locale,"journal",entry.page,entry.body);
      entry.static = await create("Page",entry.locale,"contact",`Contact ${entry.locale}`,"Ordinary static page.");
      entry.first = await create("Post",entry.locale,"old-post",entry.old,"Old published entry.");
      entry.second = await create("Post",entry.locale,"new-post",entry.recent,"New published entry.");
      await create("Post",entry.locale,"draft",`Draft-never-public-${entry.locale}`,"Draft body canary.","draft");
      await create("Post",entry.locale,"private",`Private-never-public-${entry.locale}`,"Private body canary.","private");
      const changed = await desk.request.put(entry.assigned.api,{headers:{...headers,"If-Match":`"${entry.assigned.version}"`},
        data:{title:`Draft-page-title-${entry.locale}`,slug:entry.assigned.slug,body:[{type:"paragraph",text:"Unpublished journal rewrite."}]}});
      assert.equal(changed.status(),200);
      entry.assigned.version = (await changed.json()).version;
    }

    await openMenuEntry(desk, "Reading settings");
    await field(desk,"Language tag").fill("uk");
    await button(desk,"Add language").click();
    await field(desk,"Posts per page").fill("1");
    const save = async (label,status) => {
      const pending = desk.waitForResponse(reply=>new URL(reply.url()).pathname === "/api/v1/site/reading" && reply.request().method() === "PUT");
      await button(desk,label).click();
      assert.equal((await pending).status(),200);
      await visible(desk.getByRole("status").filter({hasText:status}));
    };
    const group = locale=>desk.getByRole("group",{name:`Posts page for ${locale}`,exact:true});
    for (const entry of entries) {
      const picker = group(entry.locale);
      await picker.getByText("Find a published page",{exact:true}).click();
      await visible(button(picker,`Choose ${entry.page}`));
      assert.equal(await button(picker,`Choose ${entry.recent}`).count(),0);
      await field(picker,"Search published titles").fill(entry.page);
      await button(picker,"Search").click();
      await button(picker,`Choose ${entry.page}`).click();
    }
    await field(desk,"Interface language").selectOption("uk");
    assert.equal(await field(desk,"Дописів на сторінці").inputValue(),"1");
    await save("Зберегти налаштування читання","Налаштування читання збережено.");

    const results = () => reader.locator("main ul li > a").evaluateAll(links=>links.map(link=>link.pathname));
    const load = path=>reader.goto(new URL(path,publicSite).href);
    const canonical = () => reader.locator('link[rel="canonical"]').getAttribute("href");
    const next = reader.locator('main a[rel="next"]');
    for (const entry of entries) {
      assert.equal((await load(entry.assigned.path+"?utm_source=workshop")).status(),200);
      await visible(reader.getByRole("heading",{name:entry.page,exact:true}));
      assert.equal(await reader.locator("html").getAttribute("lang"),entry.locale);
      assert.equal(await canonical(),new URL(entry.assigned.path,publicSite).href);
      assert.deepEqual(await results(),[entry.second.path]);
      assert.equal(await reader.getByText(entry.body,{exact:true}).count(),0);
      const markup = await reader.content();
      for (const forbidden of ["Draft-never-public-","Private-never-public-","Draft-page-title-","Unpublished journal rewrite.","Draft body canary.","Private body canary."]) {
        assert.equal(markup.includes(forbidden),false,forbidden);
      }
      await next.click();
      const second = new URL(reader.url());
      assert.equal(second.pathname,entry.assigned.path);
      assert.ok(second.searchParams.has("after"));
      assert.equal(await canonical(),second.href);
      assert.deepEqual(await results(),[entry.first.path]);
      assert.equal(await next.count(),0);

      assert.equal((await load(`/_pressprout/${entry.locale}/archive`)).status(),200);
      assert.equal((await results()).length,1);
      await visible(next);
      assert.equal((await load(`/_pressprout/${entry.locale}/archive/core/post`)).status(),200);
      assert.deepEqual(await results(),[entry.second.path]);
    }

    await field(desk,"Мова інтерфейсу").selectOption("en");
    await button(group("en"),"Clear Posts page").click();
    await save("Save reading settings","Reading settings saved.");
    assert.equal((await load(entries[0].assigned.path)).status(),200);
    await visible(reader.getByText(entries[0].body,{exact:true}));
    assert.equal(await reader.getByRole("link",{name:entries[0].recent,exact:true}).count(),0);

    const target = entries[1].assigned;
    const withdrawn = await desk.request.delete(target.api+"/publication",{headers:{...headers,"If-Match":`"${target.version}"`}});
    assert.equal(withdrawn.status(),200);
    assert.equal((await load(target.path)).status(),404);
    await desk.reload();
    await openMenuEntry(desk, "Reading settings");
    await visible(group("uk").getByRole("status").filter({hasText:"The saved Posts page is no longer available."}));
    await field(desk,"Posts per page").fill("2");
    await save("Save reading settings","Reading settings saved.");
    await visible(group("uk").getByRole("status").filter({hasText:"The saved Posts page is no longer available."}));
  } finally {await browser.close();}
});

test("Reading feed settings change RSS and Atom independently of article archives", {
  timeout:90_000, skip:process.env.PRESSPROUT_BROWSER_SYNDICATION !== "1",
}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const desk = await browser.newPage({locale:"en-US"});
    const reader = await browser.newPage({locale:"en-US"});
    desk.setDefaultTimeout(9000);
    await signIn(desk,admin,"first-operator",password);
    const headers = {Origin:admin.origin};
    const endpoint = path=>new URL(`/api/v1/${path}`,admin).href;
    const ids = number=>`10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
    const listID = ids(4);
    const modes = {
      en:{title:"Newest English post",start:'Trail <marker> & "map"',tail:"The last English trail note.",rich:"Styled report.",list:"English list entry."},
      uk:{title:"Найновіший український допис",start:'Стежка <позначка> & "мапа"',tail:"Останній український запис.",rich:"Виділений звіт.",list:"Український пункт списку."},
    };
    function body(text) {
      return {format:"pressprout.blocks",version:1,list_blocks:[listID],blocks:[
        {id:ids(1),type:"core.paragraph",version:1,attrs:{text:[text.start,...Array(58).fill("details"),text.tail].join(" ")}},
        {id:ids(2),type:"core.rich-text",version:1,attrs:{document:{type:"doc",content:[{type:"paragraph",content:[
          {type:"text",text:text.rich,marks:[{type:"bold"}]},
        ]}]}}},
        {id:listID,type:"core.list",version:1,attrs:{ordered:false,items:[
          {id:ids(5),content:[{type:"text",text:text.list}]},
        ]}},
      ]};
    }
    const types = (await (await desk.request.get(endpoint("types"))).json()).items;
    const post = types.find(row=>row.label==="Post");
    assert.ok(post);
    async function publish(article, path, visibility="public") {
      const receipt = await desk.request.post(endpoint(`content/${article.content_id}/publication`),
        {headers:{...headers,"If-Match":`"${article.version}"`},data:{path,revision:article.draft_revision,visibility}});
      assert.equal(receipt.status(),200);
      return receipt.json();
    }
    async function create(locale, slug, title, document, visibility) {
      const made = await desk.request.post(endpoint("content"),{headers,
        data:{type_id:post.type_id,locale,title,slug,body:document}});
      assert.equal(made.status(),201);
      const article = await made.json();
      return visibility ? publish(article,`/${locale}/${slug}`,visibility) : article;
    }
    const editions = [];
    for (const [locale,text] of Object.entries(modes)) {
      const earlier = await create(locale,"earlier",`Earlier ${locale}`,[{type:"paragraph",text:"Older edition."}],"public");
      const latest = await create(locale,"latest",text.title,body(text),"public");
      const fixture = process.env.PRESSPROUT_BROWSER_FIXTURE_CONTAINER ?? "";
      const site = process.env.PRESSPROUT_BROWSER_FIXTURE_SITE ?? "";
      assert.match(fixture,/^[0-9a-f]{64}$/);
      for (const id of [site,earlier.content_id,latest.content_id]) assert.match(id,/^[0-9a-f-]{36}$/);
      // Distinct persisted times isolate feed ordering from VM clock jumps and
      // timestamp ties, as in the retained-release feed fixture. The API still
      // owns publication; only these two disposable fixture rows are adjusted.
      const ordering = `UPDATE published_items SET published_at=CASE WHEN content_id='${earlier.content_id}' THEN CURRENT_TIMESTAMP-INTERVAL '2 days' ELSE CURRENT_TIMESTAMP-INTERVAL '1 day' END, updated_at=CURRENT_TIMESTAMP WHERE site_id='${site}' AND content_id IN ('${earlier.content_id}','${latest.content_id}')`;
      const seeded = await promisify(execFile)("docker",["exec",fixture,"psql","-X","-U","postgres","-d","pressprout_browser","-v","ON_ERROR_STOP=1","-c",ordering],{timeout:20000});
      assert.match(seeded.stdout,/UPDATE 2/);
      await create(locale,"private",`Never syndicated private ${locale}`,[{type:"paragraph",text:"private feed canary"}],"private");
      await create(locale,"draft",`Never syndicated draft ${locale}`,[{type:"paragraph",text:"draft feed canary"}]);
      editions.push({locale,text,latest});
    }
    await openMenuEntry(desk, "Reading settings");
    assert.equal(await field(desk,"Feed items").inputValue(),"20");
    assert.equal(await field(desk,"Feed content").inputValue(),"links");
    await field(desk,"Posts per page").fill("1");
    await field(desk,"Feed items").fill("1");
    const save = async (label,status) => {
      const pending = desk.waitForResponse(reply=>new URL(reply.url()).pathname === "/api/v1/site/reading" && reply.request().method() === "PUT");
      await button(desk,label).click();
      assert.equal((await pending).status(),200);
      await visible(desk.getByRole("status").filter({hasText:status}));
    };
    await save("Save reading settings","Reading settings saved.");

    async function feed(locale,format) {
      const response = await reader.request.get(new URL(`/_pressprout/${locale}/feed.${format}`,publicSite).href);
      assert.equal(response.status(),200);
      const xml = await response.text();
      for (const value of ["Never syndicated","private feed canary","draft feed canary","Private rewrite marker"]) {
        assert.equal(xml.includes(value),false,value);
      }
      return reader.evaluate(({xml,format})=>{
        const parsed = new DOMParser().parseFromString(xml,"application/xml");
        if (parsed.querySelector("parsererror")) throw new Error("Invalid feed XML");
        const rss = format === "rss";
        const contentNamespace = "http://purl.org/rss/1.0/modules/content/";
        const result = Array.from(parsed.querySelectorAll(rss ? "item" : "entry"), entry=>{
          const content = rss ? entry.getElementsByTagNameNS(contentNamespace,"encoded")[0] : entry.querySelector("content");
          const text = content?.textContent ?? "";
          const html = rss && content ? new DOMParser().parseFromString(text,"text/html") : undefined;
          const summaryNode = entry.querySelector(rss ? "description" : "summary");
          const summary = summaryNode?.textContent ?? "";
          const description = rss ? new DOMParser().parseFromString(summary,"text/html") : undefined;
          if (description?.body.querySelector("*")) throw new Error("RSS description contains HTML markup");
          return {
            title:entry.querySelector("title")?.textContent,
            link:rss ? entry.querySelector("link")?.textContent : entry.querySelector("link")?.getAttribute("href"),
            summary:description?.body.textContent ?? summary,
            summaryType:summaryNode?.getAttribute("type"),
            content:content ? text : null, contentType:content?.getAttribute("type"),
            htmlText:html?.body.textContent, htmlTags:html ? Array.from(html.body.querySelectorAll("*"),node=>node.tagName) : [],
          };
        });
        return result;
      },{xml,format});
    }
    async function verify(mode,count) {
      const results = {};
      for (const {locale,text} of editions) {
        for (const format of ["rss","atom"]) {
          const items = await feed(locale,format);
          assert.deepEqual(items.map(row=>new URL(row.link).pathname),
            count===1 ? [`/${locale}/latest`] : [`/${locale}/latest`,`/${locale}/earlier`]);
          const current = items[0];
          assert.equal(current.title,text.title);
          if (mode === "links") {
            assert.equal(current.summary,"");
            assert.equal(current.content,null);
          } else {
            assert.ok(current.summary.startsWith(text.start));
            assert.ok(current.summary.endsWith("…"));
            assert.equal(current.summary.includes(text.tail),false);
          }
          if (mode === "excerpt") assert.equal(current.content,null);
          if (mode === "full" && format === "rss") {
            assert.ok(current.content.includes("&lt;") && current.content.includes("&amp;"));
            assert.ok(current.htmlTags.length >= 2 && current.htmlTags.every(tag=>tag==="P"));
            for (const value of [text.start,text.tail,text.rich,text.list]) assert.ok(current.htmlText.includes(value),value);
          }
          if (mode === "full" && format === "atom") {
            assert.equal(current.summaryType,"text");
            assert.equal(current.contentType,"text");
            for (const value of [text.start,text.tail,text.rich,text.list]) assert.ok(current.content.includes(value),value);
            assert.equal(current.content.includes("<strong>"),false);
          }
          results[`${locale}-${format}`] = items;
        }
      }
      return results;
    }
    await verify("links",1);
    await field(desk,"Feed items").fill("2");
    await field(desk,"Feed content").selectOption("excerpt");
    await field(desk,"Interface language").selectOption("uk");
    await save("Зберегти налаштування читання","Налаштування читання збережено.");
    const excerpts = await verify("excerpt",2);
    await field(desk,"Вміст стрічки").selectOption("full");
    await save("Зберегти налаштування читання","Налаштування читання збережено.");
    const live = await verify("full",2);
    for (const {locale} of editions) {
      const key = `${locale}-atom`;
      assert.deepEqual(live[key].map(item=>item.summary),excerpts[key].map(item=>item.summary));
    }

    const english = editions[0];
    const revised = {...english.text,title:"Updated public trail report",tail:"Published rewrite marker."};
    const draft = await desk.request.put(endpoint(`content/${english.latest.content_id}`),{
      headers:{...headers,"If-Match":`"${english.latest.version}"`},data:{title:revised.title,slug:"latest",
        body:body({...revised,tail:"Private rewrite marker."})},
    });
    assert.equal(draft.status(),200);
    assert.deepEqual(await verify("full",2),live);
    const draftArticle = await draft.json();
    const saved = await desk.request.put(endpoint(`content/${draftArticle.content_id}`),{
      headers:{...headers,"If-Match":`"${draftArticle.version}"`},data:{title:revised.title,slug:"latest",body:body(revised)},
    });
    assert.equal(saved.status(),200);
    await publish(await saved.json(),"/en/latest");
    english.text = revised;
    await verify("full",2);
    for (const {locale} of editions) {
      assert.equal((await reader.goto(new URL(`/_pressprout/${locale}/archive`,publicSite).href)).status(),200);
      assert.equal(await reader.locator("main > ul > li").count(),1);
      await visible(reader.locator('main a[rel="next"]'));
    }
  } finally {await browser.close();}
});

function waitForRecoveryCopies(editor, count, scope, account) {
  return editor.waitForFunction(async ({count, scope, account}) => {
    const db = await new Promise((resolve, reject) => {
      const opening = indexedDB.open("pressprout-draft-recovery", 1);
      opening.onsuccess = () => resolve(opening.result);
      opening.onerror = () => reject(opening.error);
    });
    if (!db.objectStoreNames.contains("copies")) { db.close(); return false; }
    return new Promise((resolve, reject) => {
      const read = db.transaction("copies").objectStore("copies").getAll();
      read.onsuccess = () => {
        db.close();
        const matching = read.result.filter(row => row.scope === scope && (!account || row.account === account));
        resolve(matching.length === count);
      };
      read.onerror = () => { db.close(); reject(read.error); };
    });
  }, {count, scope, account});
}

test("account export downloads the signed-in profile without interrupting an unsaved draft", {timeout:60000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const editor = await browser.newPage({locale: "en-US", acceptDownloads:true});
    const otherSession = await browser.newPage({locale: "en-US"});
    const username = "browser-local-editor";
    await signIn(editor, admin, username, password);
    await signIn(otherSession, admin, username, password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Book"});
    assert.equal(await field(editor, "Locale").inputValue(), "uk");
    const suffix = randomUUID().slice(0, 8);
    const title = field(editor, "Title");
    const slug = field(editor, "Slug");
    const unsavedTitle = `Account export draft ${suffix}`;
    await title.fill(unsavedTitle);
    await slug.fill(`account-export-${suffix}`);

    const beforeURL = editor.url();
    await editor.locator(".ps-account-menu > summary").click();
    const exportLink = editor.getByRole("link", {name:"Export my account", exact:true});
    assert.equal(await exportLink.getAttribute("href"), "/api/v1/session/export");
    await exportLink.focus();
    const [download] = await Promise.all([editor.waitForEvent("download"), editor.keyboard.press("Enter")]);
    assert.equal(download.url(), new URL("/api/v1/session/export", admin).href);
    assert.equal(download.suggestedFilename(), "pressprout-account.json");
    const data = JSON.parse(await readFile(await download.path(), "utf8"));
    assert.deepEqual(Object.keys(data).sort(), [
      "active_sessions", "capabilities", "exported_at", "format_version", "locale", "role", "site_id", "user_id", "username",
    ]);
    assert.equal(data.format_version, 1);
    assert.equal(data.username, username);
    assert.equal(data.role, "editor");
    assert.equal(data.locale, "uk");
    assert.ok(Array.isArray(data.capabilities));
    assert.deepEqual(Object.keys(data.active_sessions).sort(), ["count", "first_expires_at", "last_expires_at"]);
    assert.equal(data.active_sessions.count, 2);
    assert.ok(Date.parse(data.exported_at) <= Date.parse(data.active_sessions.first_expires_at));
    assert.ok(Date.parse(data.active_sessions.first_expires_at) <= Date.parse(data.active_sessions.last_expires_at));

    assert.equal(editor.url(), beforeURL);
    assert.equal(await title.inputValue(), unsavedTitle);
    assert.equal(await slug.inputValue(), `account-export-${suffix}`);
    const finalTitle = `${unsavedTitle} saved`;
    await title.fill(finalTitle);
    const [saved] = await Promise.all([
      editor.waitForResponse(response => response.request().method() === "POST" && response.url() === new URL("/api/v1/content", admin).href),
      button(editor, "Create draft").click(),
    ]);
    assert.equal(saved.status(), 201);
    assert.equal((await saved.json()).title, finalTitle);
    await button(otherSession, "Sign out").click();
    await button(editor, "Sign out").click();
  } finally { await browser.close(); }
});

test("a reused login cannot recover the erased account's local drafts", {timeout:60000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const fixture = process.env.PRESSPROUT_BROWSER_FIXTURE_CONTAINER;
    const site = process.env.PRESSPROUT_BROWSER_FIXTURE_SITE;
    assert.match(fixture, /^[0-9a-f]{64}$/);
    assert.match(site, /^[0-9a-f-]{36}$/);
    const user = async (action, ...args) => (await promisify(execFile)("docker", ["exec", fixture,
      "/tmp/pressprout-browser", "--engine", "postgres", "--dsn-file", "/tmp/pressprout-browser.dsn",
      "user", action, "--site-id", site, ...args], {timeout:20000})).stdout;
    const username = `recycled-${randomUUID().slice(0, 8)}`;
    const createEditor = () => user("create", "--username", username, "--role", "editor", "--password-file", "/tmp/browser.password");
    const workspace = await browser.newContext({locale: "en-US"});
    const desk = new URL("/admin/", admin).href;
    const exportURL = new URL("/api/v1/session/export", admin).href;
    const recovery = page => page.getByRole("region", {name:"Recover unsaved edits"});
    const openNew = async () => {
      const page = await workspace.newPage();
      await page.goto(desk);
      await button(page, "New article").click();
      return page;
    };

    await createEditor();
    const first = await workspace.newPage();
    await signIn(first, admin, username, password);
    const previous = await (await first.request.get(exportURL)).json();
    await button(first, "New article").click();
    await field(first, "Title").fill("Unsubmitted notes from the former editor");
    await waitForRecoveryCopies(first, 1, "new", site + "/" + previous.user_id);
    const witness = await openNew();
    await visible(recovery(witness));
    await first.close();
    await witness.close();

    // Keep cookies and IndexedDB intact to model another person using the same browser.
    const receipt = JSON.parse(await user("erase", "--user-id", previous.user_id, "--confirm-erasure"));
    assert.equal(receipt.user_id, previous.user_id);
    assert.equal((await workspace.request.get(exportURL)).status(), 401);
    await createEditor();
    const replacement = await workspace.newPage();
    await signIn(replacement, admin, username, password);
    const current = await (await replacement.request.get(exportURL)).json();
    assert.equal(current.username, previous.username);
    assert.notEqual(current.user_id, previous.user_id);
    await button(replacement, "New article").click();
    await field(replacement, "Title").fill("Notes from the replacement editor");
    await waitForRecoveryCopies(replacement, 1, "new", site + "/" + current.user_id);
    const resumed = await openNew();
    await visible(recovery(resumed));
    assert.equal(await button(recovery(resumed), "Recover edits").count(), 1);
    await button(recovery(resumed), "Recover edits").click();
    await visible(resumed.getByText("Edits recovered. Review them before saving.", {exact:true}));
    assert.equal(await field(resumed, "Title").inputValue(), "Notes from the replacement editor");
  } finally { await browser.close(); }
});

test("built-in breadcrumbs follow localized live archives and match structured data", {
  timeout:60000, skip:process.env.PRESSPROUT_BROWSER_BUILTIN_THEME !== "1",
}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const operator = await browser.newPage({locale: "en-US"});
    await openEditorialSession(operator, admin, "browser-admin", password);
    const apiURL = path => new URL(`/api/v1/${path}`, admin).href;
    const types = await (await operator.request.get(apiURL("types"))).json();
    const resource = types.items.find(item => item.label === "Resource");
    assert.ok(resource);
    const headers = {Origin:admin.origin};
    const slug = `breadcrumb-${randomUUID()}`;
    const page = await browser.newPage({locale: "en-US"});
    for (const {locale, title, archiveName, navigationName} of [
      {locale:"en", title:"Trail guide", archiveName:"Published articles", navigationName:"Breadcrumbs"},
      {locale:"uk", title:"Путівник стежками", archiveName:"Опубліковані статті", navigationName:"Навігаційний шлях"},
    ]) {
      const path = `/${locale}/guides/${slug}`;
      const created = await operator.request.post(apiURL("content"), {
        headers, data:{type_id:resource.type_id, title, slug, locale, body:[]},
      });
      assert.equal(created.status(), 201);
      const article = await created.json();
      const published = await operator.request.post(apiURL(`content/${article.content_id}/publication`), {
        headers:{...headers, "If-Match":`"${article.version}"`},
        data:{revision:article.draft_revision, path, visibility:"public"},
      });
      assert.equal(published.status(), 200);
      const articleURL = new URL(path, publicSite);
      assert.equal((await page.goto(articleURL.href)).status(), 200);
      const trail = page.getByRole("navigation", {name:navigationName, exact:true});
      await visible(trail);
      const archive = trail.getByRole("link", {name:archiveName, exact:true});
      const typeArchive = trail.getByRole("link", {name:"Resource", exact:true});
      const current = trail.locator('[aria-current="page"]');
      assert.deepEqual(await trail.getByRole("listitem").allTextContents(), [archiveName, "Resource", title]);
      assert.equal(await current.textContent(), title);
      assert.equal(await current.evaluate(element => element.tabIndex), -1);
      assert.equal(await trail.getByRole("link").count(), 2);
      const archiveURL = new URL(`/_pressprout/${locale}/archive`, publicSite);
      const typeURL = new URL(`${archiveURL.pathname}/library/resource`, publicSite);
      assert.equal(await archive.getAttribute("href"), archiveURL.href);
      assert.equal(await typeArchive.getAttribute("href"), typeURL.href);
      const structured = JSON.parse(await page.locator('script[type="application/ld+json"]').textContent())["@graph"];
      const list = structured.find(node => node["@type"] === "BreadcrumbList");
      assert.ok(list);
      assert.deepEqual(list.itemListElement.map(({position, name, item}) => [position, name, item]), [
        [1, archiveName, archiveURL.href], [2, "Resource", typeURL.href], [3, title, articleURL.href],
      ]);

      await archive.focus();
      await page.keyboard.press("Tab");
      assert.equal(await typeArchive.evaluate(element => document.activeElement === element), true);
      const openWithKeyboard = async url => {
        const [response] = await Promise.all([
          page.waitForNavigation({url:url.href}), page.keyboard.press("Enter"),
        ]);
        assert.equal(response.status(), 200);
        await visible(page.getByRole("link", {name:title, exact:true}));
      };
      await openWithKeyboard(typeURL);
      await page.goBack();
      await archive.focus();
      await openWithKeyboard(archiveURL);
    }
  } finally { await browser.close(); }
});

test("content quality finds, assigns, and resolves findings for the saved revision", {timeout: 60000}, async () => {
  const {admin,password,browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    const suffix = randomUUID().replaceAll("-","").slice(0,12);
    const title = `Quality article ${suffix}`;
    const typeID = randomUUID();
    const originHeaders = {Origin:admin.origin};
    const type = await page.request.post(new URL("/api/v1/types",admin).href, {headers:originHeaders,data:{
      type_id:typeID, namespace:"browser",key:`quality_${suffix}`,label:title,fields:[],
    }});
    assert.equal(type.status(),201);
    const upload = await page.request.post(new URL(`/api/v1/media/files?name=quality-${suffix}.png`,admin).href,{
      headers:{...originHeaders,"Content-Type":"application/octet-stream"},
      data:Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jWvQAAAAASUVORK5CYII=","base64"),
    });
    assert.equal(upload.status(),201);
    const media = await upload.json();
    const path = `/en/unavailable-quality-${suffix}`;
    const blocks = [
      {id:randomUUID(),type:"core.image",version:1,attrs:{version_id:media.version_id,alt:"",caption:""}},
      {id:randomUUID(),type:"core.rich-text",version:1,attrs:{document:{type:"doc",content:[
        {type:"paragraph",content:[{type:"text",text:"See the trial resource",marks:[{type:"link",attrs:{href:path}}]}]},
      ]}}},
    ];
    const body = {format:"pressprout.blocks",version:1,blocks};
    const created = await page.request.post(new URL("/api/v1/content",admin).href,{headers:originHeaders,data:{
      title, slug:`quality-${suffix}`, locale:"en", type_id:typeID, body, values:[],
    }});
    assert.equal(created.status(),201);
    const article = await created.json();
    const base = new URL(`/api/v1/content/${article.content_id}`,admin).href;

    async function openArticle() {
      await page.reload();
      await chooseArticle(page, title);
      if (!await button(page,"Check saved draft").isVisible()) await page.locator('details[aria-label="Quality findings for this draft"] > summary').click();
      await visible(button(page,"Check saved draft"));
    }
    await openArticle();
    await visible(page.getByRole("status").filter({hasText:"Revision 1 · Queued for automatic check"}));
    await button(page,"Check saved draft").click();
    await visible(page.getByRole("status").filter({hasText:"2 new"}));
    const link = page.getByRole("listitem").filter({has:page.getByText(path,{exact:true})});
    await visible(link);
    await visible(page.getByRole("listitem").filter({has:page.getByText("Missing image alternative text",{exact:true})}));
    await link.getByText("Change assignment",{exact:true}).click();
    await link.getByRole("combobox").selectOption({label:"browser-editor"});
    await button(link,"Save assignment").click();
    await visible(link.getByText(/browser-editor/));

    await openMenuEntry(page, "Quality");
    const queue = page.getByRole("region",{name:"Quality findings"});
    const queued = queue.getByRole("listitem").filter({has:page.getByText(path,{exact:true})});
    await visible(queued);
    await button(queued,"Open article").click();
    await visible(button(page,"Check saved draft"));

    blocks[0].attrs.alt="A synthetic landscape";
    blocks[1].attrs.document.content[0].content[0].marks=[];
    const updated=await page.request.put(base,{headers:{...originHeaders,"If-Match":'"1"'},data:{title,slug:`quality-${suffix}`,body}});
    assert.equal(updated.status(),200);
    await openArticle();
    await visible(page.getByRole("status").filter({hasText:"Revision 2 · Queued for automatic check"}));
    await visible(page.getByText(/Needs recheck for revision 2/).first());
    await button(page,"Check saved draft").click();
    await visible(page.getByRole("status").filter({hasText:"2 resolved"}));
    await visible(page.getByText("No quality findings match.",{exact:true}));
  } finally {await browser.close();}
});

test("media rights history and territorial expiration stay separate from file versions", {timeout: 60000}, async () => {
  const {admin,password,browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    const name = `Rights photo ${randomUUID()}.png`;
    const upload = await page.evaluate(async filename => {
      const png = Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jWvQAAAAASUVORK5CYII="), c => c.charCodeAt(0));
      const response = await fetch(`/api/v1/media/files?name=${encodeURIComponent(filename)}`,
        {method:"POST", headers:{"Content-Type":"application/octet-stream"}, body:png});
      return {status:response.status, result:await response.json()};
    }, name);
    assert.equal(upload.status, 201);
    const details = await openMediaVersions(page, name);
    await button(details.getByRole("listitem").filter({has:page.getByText(name,{exact:true})}), "Media rights").click();
    const editor = page.getByRole("region",{name:"Media rights editor"});
    await visible(editor.getByText("New rights terms", {exact:false}));
    await field(editor, "Rights territory").fill("UA");
    await button(editor, "Load territory").click();
    await field(editor, "Creator").fill("Synthetic photographer");
    await field(editor, "Credit").fill("Initial credit");
    await field(editor, "License").fill("Editorial trial");
    await field(editor, "Source").fill("https://fixture.invalid/license");
    await field(editor, "Permitted uses").fill("Article photography");
    await field(editor, "Valid from (UTC)").fill("2031-08-01T12:00");
    await field(editor, "Expires at (UTC)").fill("2031-08-02T12:00");
    await button(editor, "Save rights").click();
    await visible(editor.getByText("Rights terms saved.",{exact:true}));

    const endpoint = new URL(`/api/v1/media/versions/${upload.result.version_id}/rights?territory=UA`, admin);
    const current = await (await page.request.get(endpoint.href)).json();
    const concurrent = await page.request.put(endpoint.href, {headers:{"If-Match":'"1"',Origin:admin.origin},data:{
      creator:current.creator, credit:"Concurrent credit", license:current.license, source:current.source,
      use_scope:current.use_scope, valid_from:current.valid_from, expires_at:current.expires_at,
    }});
    assert.equal(concurrent.status(),200);
    await field(editor, "Credit").fill("Stale credit");
    await button(editor, "Save rights").click();
    await visible(button(editor, "Reload saved rights"));
    assert.equal(await field(editor, "Credit").inputValue(),"Stale credit");
    await button(editor, "Reload saved rights").click();
    await editor.getByText("Rights revision 2",{exact:false}).waitFor();
    assert.equal(await field(editor, "Credit").inputValue(),"Concurrent credit");
    await editor.getByText("Rights history",{exact:true}).click();
    await visible(editor.getByText(/Initial credit/));

    await closeMediaDetails(page);
    await openMenuEntry(page, "Media rights");
    const report = page.getByRole("region",{name:"Media rights expiration"});
    await field(report, "From (UTC, inclusive)").fill("2031-08-02T12:00");
    await field(report, "Until (UTC, exclusive)").fill("2031-08-03T12:00");
    await field(report, "Filter by territory").fill("UA");
    const [reportResponse] = await Promise.all([
      page.waitForResponse(response=>new URL(response.url()).pathname==="/api/v1/media/rights/expiring"),
      button(report, "Find expiring rights").click(),
    ]);
    assert.equal(reportResponse.status(),200);
    assert.ok((await reportResponse.json()).items.some(item=>item.version_id===upload.result.version_id && item.territory==="UA"));
    const expiration = report.getByRole("listitem").filter({has:page.getByText(name,{exact:true})});
    await visible(expiration);
    assert.match(await expiration.textContent(),/UA.*2031-08-02 12:00:00 UTC/);
    await field(report, "From (UTC, inclusive)").fill("2031-08-02T11:00");
    await field(report, "Until (UTC, exclusive)").fill("2031-08-02T12:00");
    await button(report, "Find expiring rights").click();
    await visible(report.getByText("No rights expire in this interval.",{exact:true}));
    const versions = await openMediaVersions(page, name);
    assert.equal(await versions.getByRole("listitem").count(),1);
    assert.equal(await versions.getByText(upload.result.version_id,{exact:true}).count(),1);
  } finally {await browser.close();}
});

test("Installed Desk publishes and withdraws a public download", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    const name = `handout-${randomUUID()}.txt`;
    const text = "A public handout from the installed Desk.";
    const upload = await page.request.post(new URL(`/api/v1/media/files?name=${name}`, admin).href, {
      headers: {Origin: admin.origin, "Content-Type": "application/octet-stream"}, data: Buffer.from(text),
    });
    assert.equal(upload.status(), 201);
    await page.goto(new URL("/admin/downloads/new", admin).href);
    await page.getByRole("button", {name: "Choose files from the media library"}).click();
    await pickMedia(page, "Files for the download", [name], "Use these files", name);
    await page.getByRole("button", {name: "Create download"}).click();
    await page.waitForURL(/\/admin\/downloads\/[a-f0-9-]{36}\?created=1$/);
    const id = new URL(page.url()).pathname.split("/").at(-1);
    const box = page.getByRole("region", {name: "Public URL"});
    await box.getByRole("button", {name: "Publish", exact: true}).click();
    const address = await box.getByRole("textbox", {name: "Public URL"}).inputValue();
    assert.equal(address, new URL(`/download/public/${id}`, publicSite).href);
    const reader = await browser.newContext();
    const response = await reader.request.get(address);
    assert.equal(response.status(), 200);
    assert.equal(await response.text(), text);
    await box.getByRole("button", {name: "Unpublish"}).click();
    await box.getByText("Off", {exact: true}).waitFor();
    assert.equal((await reader.request.get(address)).status(), 404);
  } finally {
    await browser.close();
  }
});

test("Downloads desk reports package transfers only to site operators", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const operator = await browser.newPage({locale: "en-US"});
    const reader = await browser.newPage({locale: "en-US"});
    await openEditorialSession(operator, admin, "browser-admin", password);
    const fixture = process.env.PRESSPROUT_BROWSER_FIXTURE_CONTAINER ?? "";
    const site = process.env.PRESSPROUT_BROWSER_FIXTURE_SITE ?? "";
    assert.match(fixture, /^[0-9a-f]{64}$/);
    assert.match(site, /^[0-9a-f-]{36}$/);
    const container = async (...args) => {
      try { return (await promisify(execFile)("docker", ["exec", fixture, ...args], {timeout:20000})).stdout.trim(); }
      catch { throw new Error("Could not prepare the disposable Downloads fixture."); }
    };
    const cli = async (action, ...args) => JSON.parse(await container("/tmp/pressprout-browser", "--engine", "postgres",
      "--dsn-file", "/tmp/pressprout-browser.dsn", "download", action, "--site-id", site, ...args));
    const suffix = randomUUID().slice(0, 8);
    const basename = `/tmp/browser-downloads-${suffix}`;
    const text = "A synthetic download for the desk fixture.";
    const name = `Field handout ${suffix}`;
    const unlimitedName = `Open allocation ${suffix}`;
    const quota = "9007199254740993";
    await container("sh", "-ec", 'umask 077; printf "%s" "$2" > "$1.txt"; dd if=/dev/urandom of="$1.key" bs=32 count=1 status=none', "sh", basename, text);
    const version = await cli("import", "--file", basename + ".txt", "--private-files-dir", "/tmp/browser-media");
    const {package_id: id} = await cli("package", "--label", name, "--version-id", version.version_id, "--quota", quota);
    await cli("package", "--label", unlimitedName, "--version-id", version.version_id, "--quota", "0");
    const grant = await cli("grant", "--package-id", id, "--version-id", version.version_id, "--idempotency-key", suffix,
      "--grant-key-file", basename + ".key", "--token-file", basename + ".token");
    const bearer = await container("cat", basename + ".token");
    const address = new URL(`/download/${grant.grant_id}`, publicSite).href;
    const headers = {Authorization:`Bearer ${bearer}`};
    let firstDay, lastDay;
    try {
      const full = await reader.request.get(address, {headers});
      assert.equal(full.status(), 200);
      assert.equal(await full.text(), text);
      firstDay = new Date(full.headers().date).toISOString().slice(0, 10);
      const head = await reader.request.head(address, {headers});
      assert.equal(head.status(), 200);
      const range = await reader.request.get(address, {headers:{...headers, Range:"bytes=0-3"}});
      assert.equal(range.status(), 206);
      assert.equal((await range.body()).length, 4);
      lastDay = new Date(range.headers().date).toISOString().slice(0, 10);
    } catch {
      throw new Error("The synthetic download did not complete its full, HEAD, and range requests.");
    }

    const endpoint = "/api/v1/downloads/packages";
    const apiURL = new URL(endpoint, admin).href;
    const statisticsURL = `${apiURL}/${id}/statistics`;
    for (const account of ["browser-editor", "browser-local-editor"]) {
      const restricted = await browser.newPage({locale: "en-US"});
      await openEditorialSession(restricted, admin, account, password);
      assert.equal(await menuEntry(restricted, "Downloads").count(), 0);
      for (const url of [apiURL, statisticsURL]) {
        const response = await restricted.request.get(url);
        assert.equal(response.status(), 403);
        assert.equal((await response.text()).includes(name), false);
      }
      await restricted.close();
    }

    // Exercise both list pages with real server cursors and a one-row cap; the list is newest first.
    await operator.route(url => url.pathname === endpoint, async route => {
      const url = new URL(route.request().url());
      url.searchParams.set("limit", "1");
      await route.fulfill({response:await route.fetch({url:url.href})});
    });
    await openMenuEntry(operator, "All downloads");
    const catalog = operator.getByRole("table", {name:"Downloads"});
    await visible(catalog);
    const listed = label => catalog.getByRole("row").filter({has:operator.getByRole("link", {name:label, exact:true})});
    await visible(listed(unlimitedName));
    assert.equal(await listed(unlimitedName).getByText(/ grants$/).count(), 0, "an unlimited quota shows no quota chip");
    await button(operator, "Next page").first().click();
    const row = listed(name);
    await visible(row);
    await visible(row.getByText(`1 of ${BigInt(quota).toLocaleString("en-US")} grants`, {exact:true}));
    await row.getByRole("link", {name, exact:true}).click();
    const stats = operator.getByRole("region", {name:"Statistics"});
    const metric = label => stats.getByText(label, {exact:true}).locator("xpath=following-sibling::dd");
    await visible(metric("Range requests"));

    await field(stats, "From (UTC)").fill(firstDay);
    await field(stats, "Through (UTC)").fill(lastDay);
    const showing = operator.waitForResponse(response => response.url().startsWith(statisticsURL + "?"));
    await button(stats, "Show date range").click();
    const response = await showing;
    assert.equal(response.status(), 200);
    const bounds = new URL(response.url()).searchParams;
    assert.equal(bounds.get("from"), firstDay + "T00:00:00.000Z");
    assert.equal(Date.parse(bounds.get("until")), Date.parse(lastDay + "T00:00:00Z") + 86_400_000);
    await visible(metric("Exact bytes written"));
    await visible(stats.getByText(/whole UTC days\.$/));
    for (const [label, count] of [["Grants issued", 1], ["GET requests", 2], ["HEAD requests", 1], ["Range requests", 1], ["Exact bytes written", Buffer.byteLength(text) + 4]]) {
      assert.equal(await metric(label).textContent(), String(count));
    }
    await operator.route(url => url.pathname === new URL(statisticsURL).pathname, route =>
      route.fulfill({status:503, json:{detail:"Transfer statistics are temporarily unavailable."}}), {times:1});
    await button(stats, "Refresh statistics").click();
    await visible(stats.getByRole("alert").filter({hasText:"Transfer statistics are temporarily unavailable."}));
    assert.equal(await metric("Exact bytes written").count(), 0);
    await button(stats, "Refresh statistics").click();
    await visible(metric("Exact bytes written"));
    assert.equal(await metric("Exact bytes written").textContent(), String(Buffer.byteLength(text) + 4));
  } finally {
    await browser.close();
  }
});

test("nested custom fields preserve authored values, tabs, and order when the desk language changes", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale:"en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"ACF field report"});
    const suffix = randomUUID().slice(0, 8);
    await field(page, "Title").fill(`Localized custom fields ${suffix}`);
    await field(page, "Slug").fill(`localized-fields-${suffix}`);
    // New modules come from the layout picker.
    await button(page, "Add sections module").click();
    await page.getByRole("group", {name:"Layouts of sections", exact:true}).getByRole("button", {name:/^feature/}).click();
    await visible(page.getByText("Add 1 more notice row to reach the minimum of 1.", {exact:true}));
    const feature = page.getByRole("group", {name:"feature", exact:true});
    const nested = i => feature.getByRole("group", {name:`entries · Row ${i}`, exact:true})
      .getByRole("group", {name:"details", exact:true});
    for (const [index, score] of ["3", "8"].entries()) {
      await button(feature, "Add entries row").click();
      await field(nested(index + 1), "score").fill(score);
    }
    await nested(2).getByRole("tab", {name:"Display", exact:true}).click();
    await field(nested(1), "score").fill("-");
    // The raw values box starts hidden. Enable it to compare stored occurrences after reordering.
    const options = page.locator(".ps-editor-screen-options");
    await button(options, "Screen options").click();
    await options.getByRole("checkbox", {name:"Custom field values JSON", exact:true}).check();
    await button(options, "Screen options").click();
    const valuesBefore = JSON.parse(await page.locator('textarea[aria-label="Custom field values JSON"]').inputValue());
    const scoreRow = value => valuesBefore.find(row => row.decimal_value === value);
    const entryFor = row => valuesBefore.find(entry => entry.value_id ===
      valuesBefore.find(detail => detail.value_id === row.parent_value_id).parent_value_id);
    const first = entryFor(scoreRow("-"));
    const second = entryFor(scoreRow("8"));
    assert.ok(first.ordinal < second.ordinal);
    assert.equal(await page.getByRole("status").filter({hasText:"Add 1 more notice row"}).locator("input")
      .evaluate(input => input.validationMessage), "Add 1 more notice row to reach the minimum of 1.");
    await field(page, "Interface language").selectOption("uk");

    // The field group box and the fields inside it share the name; use the box.
    const custom = page.getByRole("region", {name:"Користувацькі поля", exact:true}).first();
    await visible(custom.getByText("Додайте ще 1 рядок для макета «notice», щоб досягти мінімуму (1).", {exact:true}));
    const entry = i => feature.getByRole("group", {name:`entries · Рядок ${i}`, exact:true});
    const detail = i => entry(i).getByRole("group", {name:"details", exact:true});
    await visible(detail(1).getByRole("tablist", {name:"Вкладки полів", exact:true}));
    assert.equal(await detail(2).getByRole("tab", {name:"Display", exact:true}).getAttribute("aria-selected"), "true");
    assert.equal(await field(detail(1), "score").inputValue(), "-");
    assert.equal(await custom.getByRole("status").filter({hasText:"Додайте ще 1 рядок"}).locator("input")
      .evaluate(input => input.validationMessage), "Додайте ще 1 рядок для макета «notice», щоб досягти мінімуму (1).");
    await field(detail(1), "score").fill("13");
    // Rows sort with their handle and Alt+Arrow keys.
    await button(feature, "Перемістити entries · Рядок 2").focus();
    await page.keyboard.press("Alt+ArrowUp");
    assert.equal(await detail(1).getByRole("tab", {name:"Display", exact:true}).getAttribute("aria-selected"), "true");
    await detail(1).getByRole("tab", {name:"Measurement", exact:true}).click();
    assert.equal(await field(detail(1), "score").inputValue(), "8");
    assert.equal(await field(detail(2), "score").inputValue(), "13");

    await button(custom, "Додати модуль у «sections»").click();
    await page.getByRole("group", {name:"Макети «sections»", exact:true}).getByRole("button", {name:/^notice/}).click();
    const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/content" &&
      response.request().method() === "POST");
    await button(page, "Створити чернетку").click();
    const response = await created;
    assert.equal(response.status(), 201);
    const {values, locale} = await response.json();
    assert.equal(locale, "en");
    const saved = new Map(values.map(value => [value.value_id, value]));
    for (const row of valuesBefore) {
      const restored = saved.get(row.value_id);
      assert.ok(restored, "existing field occurrence retained its ID");
      assert.equal(restored.row_id, row.row_id);
      assert.equal(restored.parent_value_id, row.parent_value_id);
    }
    // The API omits a zero ordinal.
    assert.equal(saved.get(second.value_id).ordinal ?? 0, first.ordinal);
    assert.equal(saved.get(first.value_id).ordinal ?? 0, second.ordinal);
    assert.equal(saved.get(scoreRow("-").value_id).decimal_value, "13");
  } finally {
    await browser.close();
  }
});

test("publication event lookup works with sampling disabled and supersedes stale requests [mocked]", {timeout: 30000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome", args:["--no-proxy-server"]});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5000);
    const desk = "http://publication-events.localhost";
    const eventID = "019ac000-0000-7000-8000-000000000001";
    const missingID = "019ac000-0000-7000-8000-000000000002";
    const forbiddenID = "019ac000-0000-7000-8000-000000000003";
    const occurredAt = "2026-01-01T12:00:00Z";
    const event = {event_id:eventID, content_id:"019ac000-0000-7000-8000-000000000004",
      event_name:"content.published", revision:2, publication_generation:3, occurred_at:occurredAt};
    const deliveries = Array.from({length:32}, (_, index) => ({
      consumer:`worker-${String(index + 1).padStart(2, "0")}`,
      state:index === 1 ? "leased" : "ready", attempts:index === 1 ? 1 : 0, available_at:occurredAt,
    }));
    let release;
    let stale;
    let firstPageRequests = 0;
    await page.route(`${desk}/**`, async route => {
      const {pathname, searchParams} = new URL(route.request().url());
      if (await fulfillAdminAsset(route, pathname)) return;
      if (pathname === "/api/v1/session") return route.fulfill({json:{
        username:"diagnostics-operator", role:"admin", capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
      }});
      if (pathname === "/api/v1/diagnostics") return route.fulfill({json:{enabled:false, items:[]}});
      if (pathname.endsWith(missingID)) {
        stale = new Promise(resolve => { release = resolve; }).then(() => route.fulfill({status:404}));
        return stale;
      }
      if (pathname.endsWith(forbiddenID)) return route.fulfill({status:403, json:{detail:"Operator access required."}});
      if (pathname.endsWith(eventID)) {
        if (searchParams.has("after")) {
          assert.equal(searchParams.get("after"), "worker-32");
          return route.fulfill({json:{...event, deliveries:[{
            consumer:"worker-33", state:"failed", attempts:5, available_at:occurredAt, failure_reason:"handler_error",
          }]}});
        }
        firstPageRequests++;
        return route.fulfill({json:{...event, deliveries, next_after:"worker-32"}});
      }
      return route.fulfill({json:{items:[]}});
    });
    await page.goto(`${desk}/admin/?source=desk#main`);
    const historyLength = await page.evaluate(() => {
      history.replaceState({source:"desk"}, "");
      return history.length;
    });
    await openMenuEntry(page, "Diagnostics");
    await visible(page.getByText("Sampling is off.", {exact:true}));
    const eventsTab = button(page.getByRole("navigation", {name:"Request diagnostics"}), "Publication events");
    await eventsTab.click();
    const section = page.getByRole("region", {name:"Publication events"});
    const input = field(section, "Publication event ID");
    const lookup = button(section, "Look up event");
    await input.fill(eventID);
    await lookup.click();
    const table = section.getByRole("table", {name:"Worker deliveries"});
    await visible(table);
    // Opening Diagnostics from the menu added one entry; looking up an event only rewrites it.
    const selectedURL = `${desk}/admin/tools/diagnostics?publication_event=${eventID}#diag-events`;
    assert.equal(page.url(), selectedURL);
    assert.deepEqual(await page.evaluate(() => [history.length, history.state]), [historyLength + 1, {source:"desk"}]);
    assert.equal(firstPageRequests, 1);
    assert.equal(await table.locator("tbody tr").count(), 32);
    await visible(table.getByRole("row").filter({hasText:"worker-01"}).getByText(/Next eligible attempt/));
    await visible(table.getByRole("row").filter({hasText:"worker-02"}).getByText(/Lease expires/));
    await button(section, "Load more deliveries").click();
    const failed = table.getByRole("row").filter({hasText:"worker-33"});
    await visible(failed.getByText("Failed", {exact:true}));
    await auditExpandedLayout(page, "Diagnostics publication event and paged deliveries");
    assert.equal(await table.locator("tbody tr").count(), 33);
    assert.equal(await failed.locator("time").getAttribute("datetime"), occurredAt);
    await visible(failed.getByText(/Failure recorded/));
    await visible(failed.getByText("handler_error", {exact:true}));
    await button(section, "Refresh event").click();
    await visible(button(section, "Load more deliveries"));
    assert.equal(await table.locator("tbody tr").count(), 32);
    assert.equal(firstPageRequests, 2);

    const missingRequest = page.waitForRequest(request => request.url().endsWith(missingID));
    await input.fill(missingID);
    await lookup.click();
    await missingRequest;
    await visible(section.getByRole("status"));
    await input.fill(forbiddenID);
    await lookup.click();
    await visible(section.getByRole("alert").filter({hasText:"Operator access required."}));
    release();
    await stale;
    assert.equal(await section.getByRole("alert").textContent(), "Operator access required.");
    assert.equal(await table.count(), 0);
    assert.equal(page.url(), selectedURL);
    await page.reload();
    await visible(table);
    assert.equal(await input.inputValue(), eventID);
    assert.equal(firstPageRequests, 3);
    await openMenuEntry(page, "All articles");
    await page.waitForURL(`${desk}/admin/articles`);
    assert.deepEqual(await page.evaluate(() => [history.length, history.state]), [historyLength + 2, {source:"desk"}]);
    await page.reload();
    await visible(page.getByRole("heading", {name:"Articles", exact:true}));
    await openMenuEntry(page, "Diagnostics");
    await eventsTab.click();
    assert.equal(await input.inputValue(), "");
    assert.equal(firstPageRequests, 3);
  } finally { await browser.close(); }
});

test("translation quality policy retains deadlines and the inspected source revision", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    const api = path => new URL("/api/v1" + path, admin).href;
    const headers = {Origin: admin.origin};
    const types = await (await page.request.get(api("/types?limit=100"))).json();
    const type = types.items.find(item => item.key === "resource");
    assert.ok(type);
    const suffix = randomUUID().slice(0,8);
    const input = {type_id:type.type_id, locale:"en", slug:"quality-" + suffix, title:"Source " + suffix, body:[], values:[]};
    const created = await page.request.post(api("/content"), {headers, data:input});
    assert.equal(created.status(), 201);
    const source = await created.json();
    const childTitle = "Translation " + suffix;
    const translated = await page.request.post(api(`/content/${source.content_id}/translations`), {
      headers:{...headers, "If-Match":`"${source.version}"`}, data:{locale:"uk", title:childTitle, slug:"translation-" + suffix,
        source_revision:source.draft_revision, body:[], values:[]},
    });
    assert.equal(translated.status(), 201);
    const changed = await page.request.put(api(`/content/${source.content_id}`), {headers:{...headers,"If-Match":`"${source.version}"`},
      data:{title:"Updated source " + suffix, slug:input.slug, body:[], values:[]}});
    assert.equal(changed.status(), 200);
    await openMenuEntry(page, "All articles");
    await chooseArticle(page, childTitle);
    await page.locator("summary").filter({hasText:/^Review date and translation source$/}).click();
    await visible(page.getByText("The source edition has changed since this translation was reviewed.", {exact:true}));
    await field(page, "Next review due (UTC)").fill("2027-04-10T12:30");
    await button(page, "Save review date").click();
    await visible(page.getByText("Review date saved.", {exact:true}));
    await button(page, "Inspect source revision 2").click();
    await visible(page.getByRole("heading", {name:"Updated source " + suffix, exact:true}));
    await button(page, "Acknowledge this source revision").click();
    await visible(page.getByText("Source revision acknowledged.", {exact:true}));
    assert.equal(await field(page, "Next review due (UTC)").inputValue(), "2027-04-10T12:30");
    assert.equal(await page.getByText("The source edition has changed since this translation was reviewed.", {exact:true}).count(), 0);
    const child = await translated.json();
    const policy = await (await page.request.get(api(`/content/${child.content_id}/quality/policy`))).json();
    assert.equal(policy.source_revision, 2);
    assert.equal(new Date(policy.review_due_at).toISOString(), "2027-04-10T12:30:00.000Z");
  } finally {await browser.close();}
});

test("editorial review pins discussions and publication approval to the submitted revision", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const editor = await browser.newPage({locale: "en-US"});
    const reviewer = await browser.newPage({locale: "en-US"});
    const visitor = await browser.newPage({locale: "en-US"});
    editor.setDefaultTimeout(9000);
    reviewer.setDefaultTimeout(9000);
    reviewer.on("dialog", dialog => dialog.accept());
    await openEditorialSession(editor, admin, "browser-editor", password);
    await openEditorialSession(reviewer, admin, "browser-publisher", password);
    const slug = "review-" + randomUUID();
    const title = "Review fixture " + slug;
    const path = "/en/" + slug;
    const publicURL = new URL(path, publicSite).href;
    const region = (page, revision) => page.getByRole("region", {name:`Review of revision ${revision}`, exact:true});
    const openDetails = async (within, label) => {
      const toggle = within.locator("summary").filter({hasText:new RegExp("^" + label + "$")});
      if (!await toggle.evaluate(node => node.parentElement.open)) await toggle.click();
    };
    const requestReview = async note => {
      await openDetails(editor, "Editorial review");
      const panel = editor.locator("details").filter({has:editor.locator("summary").getByText("Editorial review", {exact:true})});
      try {await field(editor, "Reviewer").selectOption({label:"browser-publisher"});}
      catch (error) {throw new Error("Could not choose the seeded reviewer. " + await panel.first().innerText().catch(() => ""), {cause:error});}
      await field(editor, "Review note").fill(note);
      await button(editor, "Request review").click();
      await visible(editor.getByText(note, {exact:true}));
    };
    const edit = async newTitle => {
      await field(editor, "Title").fill(newTitle);
      await button(editor, "Save draft").click();
      await visible(editor.getByText("Draft saved.", {exact:true}));
    };
    const openQueue = async (articleTitle, revision) => {
      await openMenuEntry(reviewer, "Reviews");
      await field(reviewer, "Assigned to me").check();
      await button(reviewer, articleTitle).click();
      await visible(region(reviewer, revision));
    };
    const publish = async status => {
      await field(reviewer, "Path").fill(path);
      const [receipt] = await Promise.all([
        reviewer.waitForResponse(r => r.request().method() === "POST" && new URL(r.url()).pathname.endsWith("/publication")),
        button(reviewer, "Publish").click(),
      ]);
      assert.equal(receipt.status(), status);
      if (status === 409) assert.equal((await receipt.json()).type, "urn:pressprout:problem:review_required");
    };
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Resource"});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    await button(editor, "Create draft").click();
    await visible(editor.getByText("Draft created.", {exact:true}));
    await requestReview("Check the original edition.");
    await openQueue(title, 1);
    await publish(409);
    assert.equal((await visitor.goto(publicURL)).status(), 404);
    const first = region(reviewer, 1);
    await openDetails(first, "Review comments");
    await field(first, "Comment on this revision").fill("Which edition should this mention?");
    await field(first, "Decision note").fill("Use the corrected edition.");
    const reviewToggle = reviewer.locator("summary").getByText("Editorial review", {exact:true});
    await reviewToggle.click();
    await reviewToggle.click();
    await Promise.all([
      reviewer.waitForResponse(response => new URL(response.url()).pathname.endsWith("/reviews") && response.request().method() === "GET"),
      button(reviewer, "Refresh review history").click(),
    ]);
    await openDetails(first, "Review comments");
    assert.equal(await first.getByRole("textbox", {name:"Comment on this revision", exact:true}).inputValue(), "Which edition should this mention?");
    assert.equal(await first.getByRole("textbox", {name:"Decision note", exact:true}).inputValue(), "Use the corrected edition.");
    await button(first, "Add comment").click();
    await visible(first.getByText("Which edition should this mention?", {exact:true}));
    await openDetails(region(editor, 1), "Review comments");
    await visible(region(editor, 1).getByText("Which edition should this mention?", {exact:true}));

    await button(first, "Request changes").click();
    await visible(first.getByText("Changes requested", {exact:true}));
    await button(editor, "Refresh review history").click();
    await visible(region(editor, 1).getByText("Use the corrected edition.", {exact:true}));
    const secondTitle = title + " corrected";
    await edit(secondTitle);
    await button(reviewer, "Refresh review history").click();
    await visible(first.getByText(/Current draft 2/));
    await openDetails(first, "Inspect revision 1");
    await visible(first.getByRole("heading", {name:title, exact:true}));
    await requestReview("Review the corrected draft.");
    await button(reviewer, "Refresh review history").click();
    await visible(region(reviewer, 2));
    if (await button(reviewer, "Reload draft").count()) {
      assert.equal(await button(region(reviewer, 2), "Approve revision 2").count(), 0);
    }
    await openQueue(secondTitle, 2);
    await button(region(reviewer, 2), "Approve revision 2").click();
    await visible(region(reviewer, 2).getByText("Approved", {exact:true}));

    const finalTitle = title + " final";
    await edit(finalTitle);
    // Reopen the article at its latest version to distinguish a review hold
    // from a stale editor failing the ordinary article version precondition.
    await openMenuEntry(reviewer, "Reviews");
    await field(reviewer, "Pending only").uncheck();
    await reviewer.getByRole("button", {name:new RegExp(title)}).first().click();
    await visible(region(reviewer, 2));
    await publish(409);
    assert.equal((await visitor.reload()).status(), 404);
    await requestReview("Final revision ready.");
    await openQueue(finalTitle, 3);
    await button(region(reviewer, 3), "Approve revision 3").click();
    await visible(region(reviewer, 3).getByText("Approved", {exact:true}));
    await publish(200);
    assert.equal((await visitor.reload()).status(), 200);
    await visible(visitor.getByRole("heading", {name:finalTitle, exact:true}).first());
  } finally {await browser.close();}
});

test("article recovery preserves offline edits and independent tabs without replacing newer drafts", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    const page = await workspace.newPage();
    await signIn(page, admin, "browser-admin", password);
    const adminCookies = await workspace.cookies(admin.href);
    const title = `Recovery fixture ${randomUUID()}`;
    const slug = `recovery-${randomUUID()}`;
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Resource"});
    await field(page, "Title").fill(title);
    await field(page, "Slug").fill(slug);
    await insertBodyBlock(page, "Add paragraph");
    await structuredBody(page);
    await paragraphText(page).fill("Published desk baseline");
    await insertBodyBlock(page, "Add heading");
    await fillHeading(page, "Original heading");
    await insertBodyBlock(page, "Add heading");
    await fillHeading(page, "Original closing heading", 1);
    const [created] = await Promise.all([
      page.waitForResponse(response => response.request().method() === "POST" &&
        new URL(response.url()).pathname === "/api/v1/content"),
      button(page, "Create draft").click(),
    ]);
    assert.equal(created.status(), 201);
    const article = await created.json();
    await visible(page.getByText("Draft created.", {exact:true}));

    const openArticle = async editor => {
      editor.setDefaultTimeout(8000);
      await chooseArticle(editor, title);
      await visible(field(editor, "Title"));
    };
    const waitForCopies = (editor, count, scope = `article:${article.content_id}`) => waitForRecoveryCopies(editor, count, scope);
    await workspace.setOffline(true);
    await field(page, "Title").fill(title + " offline");
    await structuredBody(page);
    await paragraphText(page).fill("Recovered paragraph");
    await fillHeading(page, "Recovered heading");
    await button(page, "Save draft").click();
    await visible(page.getByText("Failed to fetch", {exact:true}));
    await waitForCopies(page, 1);
    await workspace.setOffline(false);

    const second = await workspace.newPage();
    await second.goto(new URL("/admin/", admin).href);
    await openArticle(second);
    await field(second, "Title").fill(title + " second tab");
    await waitForCopies(second, 2);
    await second.close();

    await workspace.clearCookies();
    const other = await workspace.newPage();
    await signIn(other, admin, "browser-editor", password);
    await openArticle(other);
    assert.equal(await other.getByRole("heading", {name:"Recover unsaved edits"}).count(), 0);
    await field(other, "Slug").fill(slug + "-newer");
    await field(other, "Title").fill(title + " by collaborator");
    await fillHeading(other, "Saved heading");
    await fillHeading(other, "Saved closing heading", 1);
    await button(other, "Save draft").click();
    await visible(other.getByText("Draft saved.", {exact:true}));
    assert.equal(await other.getByRole("heading", {name:"Recover unsaved edits"}).count(), 0);
    await other.close();
    await workspace.clearCookies();
    await workspace.addCookies(adminCookies);

    page.once("dialog", dialog => void dialog.accept());
    await page.reload();
    await openArticle(page);
    const recovery = page.getByRole("region", {name:"Recover unsaved edits"});
    await visible(recovery);
    assert.equal(await recovery.getByText("The server version has changed since this copy was made.").count(), 2);
    assert.equal(await field(page, "Title").inputValue(), title + " by collaborator");
    assert.equal(await field(page, "Slug").inputValue(), slug + "-newer");
    await button(recovery, "Recover edits").last().click();
    const comparison = page.getByRole("region", {name:"Compare overlapping edits"});
    await visible(comparison);
    assert.equal(await button(comparison, "Apply recovery choices").isDisabled(), true);
    const conflictingTitle = comparison.getByRole("group", {name:"Title", exact:true});
    await visible(conflictingTitle.getByText(title + " offline", {exact:true}));
    await conflictingTitle.getByRole("radio", {name:"Use saved value"}).check();
    const headingChoice = comparison.getByRole("group", {name:"Block 2 (core.heading)", exact:true});
    await headingChoice.getByRole("radio", {name:"Use recovered value"}).check();
    await button(comparison, "Apply recovery choices").click();
    await visible(page.getByText("Edits recovered. The server version changed. Review your edits before saving.", {exact:true}));
    assert.equal(await field(page, "Title").inputValue(), title + " by collaborator");
    await structuredBody(page);
    assert.equal(await paragraphText(page).textContent(), "Recovered paragraph");
    assert.equal(await headingPreview(page).textContent(), "Recovered heading");
    assert.equal(await headingPreview(page, 1).textContent(), "Saved closing heading");
    assert.equal(await field(page, "Slug").inputValue(), slug + "-newer");
    const endpoint = new URL(`/api/v1/content/${article.content_id}`, admin);
    const saved = await (await page.request.get(endpoint.href)).json();
    assert.equal(saved.title, title + " by collaborator");
    assert.equal(saved.draft_revision, article.draft_revision + 1);
    assert.equal(saved.body.blocks[0].attrs.text, "Published desk baseline");
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    const merged = await (await page.request.get(endpoint.href)).json();
    assert.deepEqual(merged.body.blocks.map(blockText), ["Recovered paragraph", "Recovered heading", "Saved closing heading"]);
    await waitForCopies(page, 1);
    assert.equal(await button(recovery, "Recover edits").count(), 1);
    await button(page, "New article").click();
    await field(page, "Title").fill("Unsubmitted article in recovery");
    await waitForCopies(page, 1, "new");
    page.once("dialog", dialog => void dialog.accept());
    // The new draft has its own address, so a reload reopens the empty article form.
    await page.reload();
    await visible(page.getByRole("heading", {name:"New article", exact:true}));
    await visible(recovery);
    assert.equal(await button(recovery, "Recover edits").count(), 1);
    await button(recovery, "Recover edits").click();
    await visible(page.getByText("Edits recovered. Review them before saving.", {exact:true}));
    assert.equal(await field(page, "Title").inputValue(), "Unsubmitted article in recovery");
    page.once("dialog", dialog => void dialog.accept());
    await button(page, "Sign out").click();
    await visible(button(page, "Sign in"));
    await waitForCopies(page, 0);
    await waitForCopies(page, 0, "new");
  } finally { await browser.close(); }
});

test("concurrent editors see each other, take over held places, merge saved revisions live and choose overlapping edits", {timeout: 120000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  let exclusiveVersion = 0, local;
  try {
    local = await browser.newPage({locale: "en-US"});
    const colleague = await browser.newPage({locale: "en-US"});
    await openEditorialSession(local, admin, "browser-admin", password);
    const title = "Concurrent blocks " + randomUUID();
    const typeLabel = "Concurrent repeater", rows = randomUUID(), note = randomUUID();
    const registered = await local.request.post(new URL("/api/v1/types", admin).href, {headers:{Origin:admin.origin}, data:{
      type_id:randomUUID(), namespace:"browser", key:`merge-${randomUUID().slice(0,8)}`, label:typeLabel, fields:[
        {id:rows, key:"entries", label:"Entries", kind:"container", layout:"repeater"},
        {id:note, parent_id:rows, key:"row_note", label:"Row note", kind:"text"},
      ],
    }});
    assert.equal(registered.status(), 201);
    await local.reload();
    await button(local, "New article").click();
    await field(local, "Content type").selectOption({label:typeLabel});
    await field(local, "Title").fill(title);
    await field(local, "Slug").fill("merge-" + randomUUID());
    await insertBodyBlock(local, "Add paragraph");
    await structuredBody(local);
    await paragraphText(local).fill("Opening");
    await insertBodyBlock(local, "Add heading");
    await fillHeading(local, "Middle");
    await insertBodyBlock(local, "Add heading");
    await fillHeading(local, "Closing", 1);
    const row = (page, index) => page.getByRole("group", {name:`Entries · Row ${index}`, exact:true});
    const rowNote = (page, index) => field(row(page, index), "Row note");
    for (const [index, text] of ["First row", "Middle row", "Last row"].entries()) {
      await button(local, "Add Entries row").click();
      await rowNote(local, index + 1).fill(text);
    }
    const [created] = await Promise.all([
      local.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === "/api/v1/content"),
      button(local, "Create draft").click(),
    ]);
    assert.equal(created.status(), 201);
    const article = await created.json();
    const endpoint = new URL("/api/v1/content/" + article.content_id, admin).href;
    await openEditorialSession(colleague, admin, "browser-editor", password);
    const list = await articleLibrary(colleague);
    await field(list, "Search articles").fill(title);
    await button(list, "Search").click();
    await list.getByRole("link", {name:title, exact:true}).click();

    // Each editor sees the other in the header.
    await visible(local.getByRole("button", {name:"People editing this article: browser-editor", exact:true}));
    await visible(colleague.getByRole("button", {name:"People editing this article: browser-admin", exact:true}));

    await structuredBody(local);
    await paragraphText(local).fill("Local opening");
    await fillHeading(local, "Local middle");
    await rowNote(local, 1).fill("First local");
    await rowNote(local, 2).fill("Middle local");
    // The place the local editor types in is held: read-only for the colleague until a take-over.
    const held = row(colleague, 2).getByRole("note").filter({hasText:"browser-admin is editing here. Take over to change it."});
    await visible(held);
    assert.equal(await rowNote(colleague, 2).evaluate(input => input.closest("[inert]") !== null), true);
    await visible(local.locator(".ps-presence-chip").filter({hasText:"browser-editor is editing here"}).or(local.locator(".ps-presence-avatars")));
    await fillHeading(colleague, "Saved middle");
    await fillHeading(colleague, "Saved closing", 1);
    await button(held, "Take over").click();
    await visible(local.getByText(/^browser-editor took over a custom field\. Your edits there are still in your draft\.$/));
    assert.equal(await rowNote(local, 2).evaluate(input => input.closest("[inert]") !== null), true);
    await rowNote(colleague, 2).fill("Middle saved");
    await rowNote(colleague, 3).fill("Last saved");
    await button(colleague, "Save draft").click();
    await visible(colleague.getByText("Draft saved.", {exact:true}));
    // The saved revision reaches the open editor: overlapping places open the chooser without a save.
    await visible(local.getByRole("heading", {name:/^browser-editor saved revision 2 while you were editing$/}));
    const compare = local.getByRole("region", {name:"Compare overlapping edits"});
    await visible(compare);
    const choices = await compare.locator("fieldset > legend").allTextContents();
    assert.equal(choices.length, 2);
    assert.equal(choices[0], "Block 2 (core.heading)");
    assert.match(choices[1], /^Custom field occurrence /);
    assert.equal(await button(compare, "Apply choices").isDisabled(), true);
    await compare.getByRole("group", {name:choices[0]}).getByRole("radio", {name:"Use my value"}).check();
    await compare.getByRole("group", {name:choices[1]}).getByRole("radio", {name:"Use saved value"}).check();
    await button(compare, "Apply choices").click();
    assert.equal(await headingPreview(local, 1).textContent(), "Saved closing");
    assert.equal(await rowNote(local, 1).inputValue(), "First local");
    assert.equal(await rowNote(local, 2).inputValue(), "Middle saved");
    assert.equal(await rowNote(local, 3).inputValue(), "Last saved");
    const before = await (await local.request.get(endpoint)).json();
    assert.deepEqual(before.body.blocks.map(blockText), ["Opening", "Saved middle", "Saved closing"]);
    // The colleague edits another place before the next save: it merges without a choice.
    const colleagueSlug = "merge-colleague-" + randomUUID();
    await field(colleague, "Slug").fill(colleagueSlug);
    // One transient read error must not lose the save on a healthy stream.
    let missed = false;
    await colleague.route(endpoint, route => {
      missed = true;
      return route.fulfill({status:503, json:{title:"Temporarily unavailable"}});
    }, {times:1});
    await button(local, "Save draft").click();
    await visible(local.getByText("Draft saved.", {exact:true}));
    const after = await (await local.request.get(endpoint)).json();
    assert.equal(after.draft_revision, before.draft_revision + 1);
    assert.deepEqual(after.body.blocks.map(block => block.id), article.body.blocks.map(block => block.id));
    assert.deepEqual(after.body.blocks.map(blockText), ["Local opening", "Local middle", "Saved closing"]);
    assert.deepEqual(after.values.map(value => value.value_id), article.values.map(value => value.value_id));
    assert.deepEqual(after.values.filter(value => value.kind === "text").map(value => value.text_value), ["First local", "Middle saved", "Last saved"]);

    await visible(colleague.getByText(/^browser-admin saved revision 3\. Their changes are merged into your draft\.$/));
    assert.equal(missed, true);
    assert.equal(await headingPreview(colleague, 0).textContent(), "Local middle");
    assert.equal(await field(colleague, "Slug").inputValue(), colleagueSlug);

    // Exclusive editing: the editor who has the article holds it; others pause and may take over.
    const settingsURL = new URL("/api/v1/site/editing", admin).href;
    const current = await (await local.request.get(settingsURL)).json();
    const on = await local.request.put(settingsURL, {headers:{Origin:admin.origin, "If-Match":`"${current.version}"`}, data:{exclusive_editing:true}});
    assert.equal(on.status(), 200);
    exclusiveVersion = (await on.json()).version;
    const holding = "You are editing this article. Others can read it until you leave.";
    let holder, waiting, holderName;
    for (const deadline = Date.now() + 15000; !holder && Date.now() < deadline;) {
      if (await local.getByText(holding, {exact:true}).count()) [holder, waiting, holderName] = [local, colleague, "browser-admin"];
      else if (await colleague.getByText(holding, {exact:true}).count()) [holder, waiting, holderName] = [colleague, local, "browser-editor"];
      else await local.waitForTimeout(250);
    }
    assert.ok(holder, "no editor holds the article after exclusive editing was switched on");
    const paused = waiting.getByText(`${holderName} is editing this article. Editing is paused until they leave or you take over.`, {exact:true});
    await visible(paused);
    assert.equal(await field(waiting, "Title").isDisabled(), true);
    const refused = await waiting.request.put(endpoint, {headers:{Origin:admin.origin, "If-Match":`"${(await (await waiting.request.get(endpoint)).json()).version}"`},
      data:{title:"Refused while held", slug:after.slug, body:after.body}});
    assert.equal(refused.status(), 423);
    await button(waiting.locator(".ps-presence-exclusive"), "Take over").click();
    await visible(waiting.getByText(holding, {exact:true}));
    assert.equal(await field(waiting, "Title").isEnabled(), true);
    await visible(holder.locator(".ps-presence-exclusive"));
    assert.equal(await field(holder, "Title").isDisabled(), true);
  } finally {
    // Switch exclusive editing off again for the following cases, without hiding a failure above.
    if (exclusiveVersion) {
      await local.request.put(new URL("/api/v1/site/editing", admin).href, {headers:{Origin:admin.origin, "If-Match":`"${exclusiveVersion}"`},
        data:{exclusive_editing:false}}).catch(() => undefined);
    }
    await browser.close();
  }
});

test("reference usage shows article and media occurrences without disclosing restricted drafts", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    await openEditorialSession(page, admin, "browser-admin", password);
    const base = new URL("/api/v1/", admin);
    const headers = {Origin:admin.origin};
    const types = await (await page.request.get(new URL("types", base).href)).json();
    const type = types.items.find(item => item.label === "Resource");
    assert.ok(type);
    const suffix = randomUUID();
    const create = async (title, locale, blocks = []) => {
      const slug = `usage-${locale}-${randomUUID()}`;
      const response = await page.request.post(new URL("content", base).href, {headers,
        data:{title, slug, locale, type_id:type.type_id, body:{format:"pressprout.blocks",version:1,blocks}}});
      assert.equal(response.status(), 201);
      return response.json();
    };
    const imageName = `usage-${suffix}.png`;
    const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+j1uoAAAAASUVORK5CYII=", "base64");
    const upload = await page.request.post(new URL(`media/files?name=${imageName}`, base).href,
      {headers:{...headers,"Content-Type":"application/octet-stream"},data:png});
    assert.equal(upload.status(), 201);
    const media = await upload.json();
    const editorial = new URL(`media/versions/${media.version_id}/editorial`, base).href;
    assert.equal((await page.request.put(editorial, {headers,data:{editorial:true}})).status(), 200);
    const targetTitle = `Usage target ${suffix}`;
    const target = await create(targetTitle, "uk");
    const british = `Usage English draft ${suffix}`;
    const ukrainian = `Usage Ukrainian draft ${suffix}`;
    const blocks = () => [
      {id:randomUUID(), type:"library.resource-summary", version:1, attrs:{content_id:target.content_id}},
      {id:randomUUID(), type:"core.image", version:1, attrs:{version_id:media.version_id,alt:"Synthetic image",caption:""}},
    ];
    const englishDraft = await create(british, "en", blocks());
    const ukrainianDraft = await create(ukrainian, "uk", blocks());
    const articleURL = new URL(`content/${target.content_id}/usage`, base).href;
    const imageURL = new URL(`media/versions/${media.version_id}/usage`, base).href;

    await openMenuEntry(page, "All articles");
    await chooseArticle(page, targetTitle);
    await openDisclosure(page, "Where used");
    const articleUsage = page.getByRole("region", {name:"Reference usage"});
    await visible(button(articleUsage, british));
    await visible(button(articleUsage, ukrainian));
    assert.equal(await articleUsage.getByText(/^blocks\//).count(), 2);
    await field(articleUsage, "Revision selection").selectOption("public");
    await visible(articleUsage.getByText("No references in this revision selection.", {exact:true}));

    const mediaDetails = await openMediaVersions(page, imageName);
    await button(mediaDetails.getByRole("listitem").filter({hasText:imageName}).first(), "View usage").click();
    const usage = page.getByRole("region", {name:"Media reference usage"});
    await visible(button(usage, british));
    await visible(button(usage, ukrainian));
    await button(usage, ukrainian).click();
    await visible(field(page, "Title"));
    assert.equal(await field(page, "Title").inputValue(), ukrainian);

    const scoped = await browser.newPage({locale: "en-US"});
    await openEditorialSession(scoped, admin, "browser-local-editor", password);
    for (const endpoint of [articleURL, imageURL]) {
      const result = await scoped.request.get(endpoint);
      assert.equal(result.status(), 200);
      const {items} = await result.json();
      assert.deepEqual(items.map(item => item.content_id), [ukrainianDraft.content_id]);
      assert.equal(JSON.stringify(items).includes(british), false);
    }
    assert.equal((await scoped.request.get(new URL(`content/${englishDraft.content_id}/usage`, base).href)).status(), 404);
    assert.equal((await page.request.put(editorial, {headers,data:{editorial:false}})).status(), 200);
    assert.equal((await scoped.request.get(imageURL)).status(), 404);
  } finally { await browser.close(); }
});

test("selective reference changes preserve unselected pins and immutable media history", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    const base = new URL("/api/v1/", admin);
    const url = path => new URL(path, base).href;
    // An integration can discover how to propose a change before authenticating to apply one.
    const discovery = await page.request.get(url("openapi.json"));
    assert.equal(discovery.status(), 200);
    const {paths} = await discovery.json();
    assert.equal(paths["/content/{id}/reference-change/{action}"]?.post?.requestBody?.required, true,
      "the served OpenAPI document must describe the required reference-change request");
    await openEditorialSession(page, admin, "browser-admin", password);
    const write = async (method, path, status, data, version) => {
      const headers = {Origin:admin.origin, ...(version === undefined ? {} : {"If-Match":`"${version}"`})};
      const response = await page.request.fetch(url(path), {method, headers, data});
      assert.equal(response.status(), status, `${method} ${path}`);
      return response.json();
    };
    const suffix = randomUUID().slice(0, 8);
    const types = await (await page.request.get(url("types"))).json();
    const type = types.items.find(item => item.label === "Resource");
    assert.ok(type);
    const sectionType = await write("POST", "sections/enable", 200);
    const block = (type, attrs) => ({id:randomUUID(), type, version:1, attrs});
    const body = blocks => ({format:"pressprout.blocks",version:1,blocks});
    const create = (typeID, slug, title, blocks) => write("POST", "content", 201,
      {type_id:typeID, locale:"en", slug, title, body:body(blocks)});
    const read = async id => (await page.request.get(url(`content/${id}`))).json();
    const approve = article => write("PUT", `content/${article.content_id}/section-approval`, 200, undefined, article.version);
    const publish = (article, path) => write("POST", `content/${article.content_id}/publication`, 200,
      {revision:article.draft_revision,path,visibility:"public"}, article.version);
    const open = title => chooseArticle(page, title);
    const originalText = `Original section copy ${suffix}`, revisedText = `Revised section copy ${suffix}`;
    const section = await create(sectionType.type_id, `section-${suffix}`, `Shared section ${suffix}`,
      [block("core.paragraph", {text:originalText})]);
    await approve(section);
    const selectedPath = `/en/selected-${suffix}`, frozenPath = `/en/frozen-${suffix}`;
    const selected = await create(type.type_id, `selected-${suffix}`, `Selected edition ${suffix}`, []);
    const frozen = await create(type.type_id, `frozen-${suffix}`, `Frozen edition ${suffix}`,
      [block("core.section", {section_id:section.content_id,revision:1})]);
    await publish(frozen, frozenPath);
    await page.reload();
    await open(selected.title);
    await insertBodyBlock(page, "Add reusable section");
    await button(page, "Choose reusable section").click();
    await field(page, "Saved section").selectOption(`${section.content_id}:${section.draft_revision}`);
    await button(page, "Link to saved revision").click();
    const linked = page.waitForResponse(response => response.url() === url(`content/${selected.content_id}`) &&
      response.request().method() === "PUT");
    await button(page, "Save draft").click();
    assert.equal((await linked).status(), 200);
    await publish(await read(selected.content_id), selectedPath);

    const revised = await write("PUT", `content/${section.content_id}`, 200, {title:section.title,slug:section.slug,
      body:body([block("core.paragraph", {text:revisedText})])}, section.version);
    await approve(revised);
    await open(section.title);
    await openDisclosure(page, "Where used");
    const whereUsed = page.getByRole("region", {name:"Reference usage"});
    const chosen = whereUsed.getByRole("listitem").filter({hasText:selected.title});
    await button(chosen, "Advance this pin to revision 2").click();
    const proposed = page.getByRole("region", {name:"Proposed reference change"});
    await button(proposed, "Preview change").click();
    await visible(proposed.getByText("Pin advances from revision 1 to 2."));
    await button(proposed, "Save changed draft").click();
    await visible(button(whereUsed, "Open draft for review"));
    await publish(await read(selected.content_id), selectedPath);
    const visitor = await browser.newPage({locale: "en-US"});
    await visitor.goto(new URL(selectedPath, publicSite).href);
    await visible(visitor.getByText(revisedText, {exact:true}));
    await visitor.goto(new URL(frozenPath, publicSite).href);
    await visible(visitor.getByText(originalText, {exact:true}));

    const upload = async (name, file = "") => {
      const response = await page.request.post(url(`media/files${file ? `/${file}/versions` : ""}?name=${name}`),
        {headers:{Origin:admin.origin,"Content-Type":"application/octet-stream"},data:Buffer.from(
          "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+j1uoAAAAASUVORK5CYII=", "base64")});
      assert.equal(response.status(), 201);
      const version = await response.json();
      await write("PUT", `media/versions/${version.version_id}/editorial`, 200, {editorial:true});
      return version;
    };
    const original = await upload(`source-${suffix}.png`);
    const replacement = await upload(`replacement-${suffix}.png`, original.file_id);
    const mediaDraft = await create(type.type_id, `media-${suffix}`, `Media edition ${suffix}`,
      [block("core.image", {version_id:original.version_id,alt:"Picture description",caption:"Picture caption"})]);
    const replaced = await openMediaVersions(page, replacement.name);
    await button(replaced.getByRole("listitem").filter({hasText:original.name}), "View usage").click();
    await button(page.getByRole("region", {name:"Media reference usage"}), "Replace this occurrence").click();
    await field(proposed, "Search image versions").fill(replacement.name);
    await button(proposed, "Search").click();
    await proposed.getByRole("button", {name:new RegExp(`Select image version ${replacement.name}`)}).click();
    await button(proposed, "Preview change").click();
    await visible(proposed.getByText("Alt text retained · Picture description"));
    await visible(proposed.getByText("Caption retained · Picture caption"));
    await button(proposed, "Save changed draft").click();
    await visible(button(page, "Open draft for review"));
    const current = await read(mediaDraft.content_id);
    assert.deepEqual(current.body.blocks[0].attrs, {...mediaDraft.body.blocks[0].attrs,version_id:replacement.version_id});
    const previous = await (await page.request.get(url(`content/${mediaDraft.content_id}/revisions/1`))).json();
    assert.deepEqual(previous.body, mediaDraft.body);

    const imageSection = await create(sectionType.type_id, `image-section-${suffix}`, `Image section ${suffix}`,
      [block("core.image", {version_id:original.version_id,alt:"Section image description",caption:"Section image caption"})]);
    await approve(imageSection);
    const pinnedImage = await create(type.type_id, `pinned-image-${suffix}`, `Pinned image edition ${suffix}`,
      [block("core.section", {section_id:imageSection.content_id,revision:1})]);
    await closeMediaDetails(page);
    await openMenuEntry(page, "All articles");
    const again = await openMediaVersions(page, replacement.name);
    await button(again.getByRole("listitem").filter({hasText:original.name}), "View usage").click();
    const inherited = page.getByRole("region", {name:"Media reference usage"}).getByRole("listitem").filter({hasText:pinnedImage.title});
    await visible(button(inherited, "Open originating section"));
    await button(inherited, "Replace this occurrence").click();
    await field(proposed, "Search image versions").fill(replacement.name);
    await button(proposed, "Search").click();
    await proposed.getByRole("button", {name:new RegExp(`Select image version ${replacement.name}`)}).click();
    await button(proposed, "Preview change").click();
    await visible(proposed.getByText("Alt text retained · Section image description"));
    await button(proposed, "Save changed draft").click();
    await button(page, "Open draft for review").click();
    await visible(field(page, "Title"));
    assert.equal(await field(page, "Title").inputValue(), imageSection.title);
    const replacedSection = await read(imageSection.content_id);
    assert.equal(replacedSection.body.blocks[0].attrs.version_id, replacement.version_id);
    assert.deepEqual((await read(pinnedImage.content_id)).body, pinnedImage.body);
  } finally { await browser.close(); }
});

test("editorial campaign proposals become schedules only after publisher authorization", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const proposer = await browser.newPage({locale: "en-US", timezoneId:"America/New_York"});
    const publisher = await browser.newPage({locale: "en-US", timezoneId:"UTC"});
    const local = await browser.newPage({locale: "en-US", timezoneId:"UTC"});
    await openEditorialSession(publisher, admin, "browser-admin", password);
    await openEditorialSession(proposer, admin, "browser-editor", password);
    await signIn(local, admin, "browser-local-editor", password);
    const base = new URL("/api/v1/", admin);
    const url = path => new URL(path, base).href;
    const suffix = randomUUID().slice(0, 8);
    const name = `Campaign ${suffix}`;
    const types = await (await publisher.request.get(url("types"))).json();
    const resource = types.items.find(item => item.label === "Resource");
    assert.ok(resource);
    const write = async (page, method, path, expected, data, version) => {
      const headers = {Origin:admin.origin, ...(version === undefined ? {} : {"If-Match":`"${version}"`})};
      const response = await page.request.fetch(url(path), {method, headers, data});
      assert.equal(response.status(), expected, `${method} ${path}`);
      return response.json();
    };
    const create = (locale, title) => write(proposer, "POST", "content", 201,
      {type_id:resource.type_id, title, slug:`campaign-${suffix}`, locale, body:[]});
    const english = await create("en-US", `English campaign ${suffix}`);
    const ukrainian = await create("uk", `Ukrainian campaign ${suffix}`);
    const englishPath = `/${english.locale}/campaign-${suffix}`;
    const live = await write(publisher, "POST", `content/${english.content_id}/publication`, 200,
      {revision:english.draft_revision, path:englishPath, visibility:"public"}, english.version);
    const year = new Date().getUTCFullYear() + 2;
    const sunday = 1 + (7 - new Date(Date.UTC(year, 10, 1)).getUTCDay()) % 7;
    const date = `${year}-11-${String(sunday).padStart(2, "0")}`;
    await write(publisher, "PUT", `content/${english.content_id}/schedule`, 200, {
      action:"withdraw", expected_public_revision:live.published_revision, expected_publication_generation:live.generation,
      expected_generation:0, due_at:`${date}T08:00:00Z`, timezone:"UTC",
    }, live.version);
    const openDesk = async page => {
      await openMenuEntry(page, "Calendar");
      await page.getByText("Publication campaigns", {exact:true}).click();
      return page.getByRole("region", {name:"Publication campaign desk"});
    };
    const editing = await openDesk(proposer);
    await button(editing, "Plan campaign").click();
    await field(editing, "Campaign name").fill(name);
    for (const article of [english, ukrainian]) {
      await button(editing, "Add campaign article").click();
      await field(editing, "Search articles").fill(article.title);
      await button(editing, "Search").click();
      await editing.getByRole("button", {name:new RegExp(`Select ${article.title}`)}).click();
      await visible(editing.getByRole("group", {name:new RegExp(article.title)}));
    }
    const englishFields = editing.getByRole("group", {name:new RegExp(english.title)});
    const ukrainianFields = editing.getByRole("group", {name:new RegExp(ukrainian.title)});
    await field(englishFields, "Campaign action").selectOption("withdraw");
    await field(englishFields, "Due at (America/New_York)").fill(`${date}T03:00`);
    await field(ukrainianFields, "Due at (America/New_York)").fill(`${date}T01:45`);
    await field(ukrainianFields, "End at (optional)").fill(`${date}T01:15`);
    await ukrainianFields.getByRole("combobox", {name:"Due time occurrence", exact:true}).selectOption(`${date}T05:45:00.000Z`);
    await ukrainianFields.getByRole("combobox", {name:"End time occurrence", exact:true}).selectOption(`${date}T05:15:00.000Z`);
    const ukrainianPath = `/uk/campaign-${suffix}`;
    await field(ukrainianFields, "Publication path").fill(ukrainianPath);
    await button(editing, "Propose campaign").click();
    await visible(editing.getByText(/Choose a valid end time after publication/));
    await ukrainianFields.getByRole("combobox", {name:"End time occurrence", exact:true}).selectOption(`${date}T06:15:00.000Z`);
    const proposed = proposer.waitForResponse(response => response.url() === url("editorial-campaigns") &&
      response.request().method() === "POST");
    await button(editing, "Propose campaign").click();
    const saved = await proposed;
    assert.equal(saved.status(), 201);
    const group = await saved.json();
    await visible(editing.getByRole("heading", {name, exact:true}));
    assert.equal(await button(editing, "Authorize and schedule campaign").count(), 0);
    const window = group.members.find(member => member.content_id === ukrainian.content_id);
    assert.equal(window.due_at, `${date}T05:45:00Z`);
    assert.equal(window.end_at, `${date}T06:15:00Z`);
    assert.equal((await (await publisher.request.get(url(`content/${english.content_id}/schedule`))).json()).action, "withdraw");
    const localList = await (await local.request.get(url("editorial-campaigns"))).json();
    assert.equal(localList.items.some(item => item.campaign_id === group.campaign_id), false);
    assert.equal((await local.request.get(url(`editorial-campaigns/${group.campaign_id}`))).status(), 404);
    const reviewing = await openDesk(publisher);
    await button(reviewing, name).click();
    const details = reviewing.getByRole("region", {name:"Campaign proposal"});
    await visible(details.getByText(/en-US · Revision 1 · Withdraw/));
    await visible(details.getByText(/uk · Revision 1 · Publish/));
    await visible(details.getByText(/Pending action to replace · Withdraw/));
    assert.equal(await button(details, "Authorize and schedule campaign").isDisabled(), true);
    await field(details, "Replace the pending actions shown above").check();
    await button(details, "Authorize and schedule campaign").click();
    await visible(details.getByRole("status").filter({hasText:"Campaign authorized"}));
    const retry = await write(publisher, "POST", `editorial-campaigns/${group.campaign_id}/authorize`, 200);
    assert.equal(retry.receipt.length, 2);
    assert.deepEqual(retry.receipt.map(item => item.generation).sort(), [1, 2]);
    assert.equal((await publisher.request.get(new URL(englishPath, publicSite).href)).status(), 200);
    assert.equal((await publisher.request.get(new URL(ukrainianPath, publicSite).href)).status(), 404);
  } finally { await browser.close(); }
});

test("editorial calendar groups scheduled revisions by civil date and respects owner and locale", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US", timezoneId:"America/New_York"});
    const page = await workspace.newPage();
    page.setDefaultTimeout(8000);
    await openEditorialSession(page, admin, "browser-admin", password);
    const other = await browser.newPage({locale: "en-US"});
    await openEditorialSession(other, admin, "browser-editor", password);
    const base = new URL("/api/v1/", admin);
    const headers = {Origin:admin.origin};
    const types = await (await page.request.get(new URL("types", base).href)).json();
    const type = types.items.find(item => item.label === "Resource");
    assert.ok(type);
    const year = new Date().getUTCFullYear() + 1;
    const sunday = 1 + (7 - new Date(Date.UTC(year, 10, 1)).getUTCDay()) % 7;
    const date = `${year}-11-${String(sunday).padStart(2, "0")}`;
    const createSchedule = async (editor, locale, time) => {
      const slug = `calendar-${randomUUID()}`;
      const title = `Calendar ${locale} ${slug}`;
      const create = await editor.request.post(new URL("content", base).href, {headers,
        data:{type_id:type.type_id, title, slug, body:[], locale}});
      assert.equal(create.status(), 201);
      const draft = await create.json();
      const endpoint = new URL(`content/${draft.content_id}/schedule`, base).href;
      const schedule = await page.request.put(endpoint, {headers:{...headers, "If-Match":`"${draft.version}"`},
        data:{revision:draft.draft_revision, path:`/${locale}/${slug}`, visibility:"public",
          due_at:`${date}T${time}:00Z`, timezone:"America/New_York", expected_generation:0}});
      assert.equal(schedule.status(), 200);
      return {title, contentID:draft.content_id};
    };
    const first = await createSchedule(page, "en", "05:30");
    const second = await createSchedule(other, "uk", "06:30");
    const endpoint = new URL("editorial-calendar", base);
    endpoint.search = new URLSearchParams({from:date, through:date, timezone:"America/New_York", limit:"1"}).toString();
    const apiPage = await page.request.get(endpoint.href);
    assert.equal(apiPage.status(), 200);
    const firstPage = await apiPage.json();
    assert.equal(firstPage.items[0].content_id, first.contentID);
    assert.ok(firstPage.next);
    endpoint.searchParams.set("after", firstPage.next);
    const secondPage = await (await page.request.get(endpoint.href)).json();
    assert.equal(secondPage.items[0].content_id, second.contentID);
    assert.equal(secondPage.next, undefined);

    const renderDates = async editor => {
      await openMenuEntry(editor, "Calendar");
      await visible(editor.getByRole("heading", {name:"Editorial calendar"}));
      await editor.getByRole("combobox", {name:"Time zone", exact:true}).selectOption("America/New_York");
      await field(editor, "From").fill(date);
      await field(editor, "Through").fill(date);
      await button(editor, "Show dates").click();
      const day = editor.locator(`.ps-calendar-day:has(h2 time[datetime="${date}"])`);
      await visible(day);
      return day;
    };
    const day = await renderDates(page);
    const next = new Date(Date.parse(date) + 86400000).toISOString().slice(0, 10);
    const paging = async route => {
      const after = new URL(route.request().url()).searchParams.has("after");
      await route.fulfill({json:after ? {items:[{...secondPage.items[0], due_at:`${next}T12:00:00Z`}]} : firstPage});
    };
    await page.route("**/editorial-calendar?*", paging);
    await field(page, "Through").fill(next);
    await button(page, "Show dates").click();
    const tomorrow = page.locator(`.ps-calendar-day:has(h2 time[datetime="${next}"])`);
    await visible(tomorrow.getByText(/Load more schedules to see/));
    await visible(day.getByText(/Load more schedules to see/));
    assert.equal(await tomorrow.getByText("Nothing scheduled").count(), 0);
    await button(page, "Load more schedules").click();
    await visible(button(tomorrow, second.title));
    await page.unroute("**/editorial-calendar?*", paging);
    await field(page, "Through").fill(date);
    await button(page, "Show dates").click();
    await visible(day.getByText(/GMT[-−]4/));
    await visible(day.getByText(/GMT[-−]5/));
    await visible(button(day, first.title));
    await visible(button(day, second.title));
    await field(page, "Only articles I own").check();
    await button(page, "Show dates").click();
    await button(day, second.title).waitFor({state:"hidden"});
    await visible(button(day, first.title));
    assert.equal(await button(day, second.title).count(), 0);
    await field(page, "Only articles I own").uncheck();
    await page.getByRole("combobox", {name:"Locale", exact:true}).selectOption("en");
    await button(page, "Show dates").click();
    await visible(button(day, first.title));
    await button(day, second.title).waitFor({state:"hidden"});

    const restricted = await browser.newPage({locale: "en-US"});
    await openEditorialSession(restricted, admin, "browser-local-editor", password);
    const restrictedDay = await renderDates(restricted);
    assert.equal(await button(restrictedDay, first.title).count(), 0);
    await visible(button(restrictedDay, second.title));
    await field(restricted, "Locale").fill("en");
    await button(restricted, "Show dates").click();
    await visible(restricted.getByRole("alert").filter({hasText:"This account cannot read drafts in that locale."}));

    await button(day, first.title).click();
    await visible(page.getByRole("heading", {name:"Edit Resource", exact:true}));
    assert.equal(await field(page, "Title").inputValue(), first.title);
    await page.getByText("Schedule publication", {exact:true}).click();
    await visible(button(page, "Replace schedule"));
  } finally { await browser.close(); }
});

test("publication scheduling distinguishes daylight-saving overlaps and gaps", {timeout: 60000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US", timezoneId:"America/New_York"});
    const page = await workspace.newPage();
    page.setDefaultTimeout(8000);
    const year = new Date().getUTCFullYear() + 1;
    const sunday = month => 1 + (7 - new Date(Date.UTC(year, month - 1, 1)).getUTCDay()) % 7;
    const spring = `${year}-03-${String(sunday(3) + 7).padStart(2, "0")}`;
    const fall = `${year}-11-${String(sunday(11)).padStart(2, "0")}`;
    const normal = `${year}-07-15`;
    await page.clock.setFixedTime(new Date(Date.UTC(year, 0, 1, 12)));
    await openEditorialSession(page, admin, "browser-admin", password);

    const slug = `schedule-dst-${randomUUID()}`;
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Resource"});
    await field(page, "Title").fill(slug);
    await field(page, "Slug").fill(slug);
    const [created] = await Promise.all([
      page.waitForResponse(response => response.request().method() === "POST" &&
        new URL(response.url()).pathname === "/api/v1/content"),
      button(page, "Create draft").click(),
    ]);
    assert.equal(created.status(), 201);
    await visible(page.getByText("Draft created.", {exact:true}));
    const article = await created.json();
    const endpoint = new URL(`/api/v1/content/${article.content_id}/schedule`, admin).href;
    const mutations = [];
    page.on("request", request => {
      if (request.url() === endpoint && ["PUT", "DELETE"].includes(request.method())) mutations.push(request.method());
    });
    const path = `/en/${slug}`;
    await field(page, "Path").fill(path);
    await page.getByText("Schedule publication", {exact:true}).click();
    const form = page.locator(".ps-schedule");
    await form.getByText("Loading schedule…", {exact:true}).waitFor({state:"hidden"});
    const due = field(form, "Publish at");
    const occurrence = form.getByRole("combobox");
    const first = {label:"First occurrence (UTC-04:00)"};
    const second = {label:"Second occurrence (UTC-05:00)"};

    await due.fill(`${spring}T02:30`);
    await button(form, "Schedule").click();
    await visible(form.getByText("Choose a valid future time in your local time zone.", {exact:true}));
    assert.equal(await occurrence.count(), 0);
    assert.equal((await page.request.get(endpoint)).status(), 404);
    assert.deepEqual(mutations, []);

    await due.fill(`${fall}T01:30`);
    await visible(occurrence);
    await occurrence.selectOption(first);
    await due.fill(`${normal}T09:15`);
    assert.equal(await occurrence.count(), 0);
    await due.fill(`${fall}T01:30`);
    assert.equal(await occurrence.inputValue(), "");
    await button(form, "Schedule").click();
    await visible(form.getByText("Choose which occurrence of this local time to schedule.", {exact:true}));
    assert.equal((await page.request.get(endpoint)).status(), 404);
    assert.deepEqual(mutations, []);

    async function savedSchedule(state, dueAt) {
      const response = await page.request.get(endpoint);
      assert.equal(response.status(), 200);
      const saved = await response.json();
      assert.equal(saved.state, state);
      assert.equal(new Date(saved.due_at).toISOString(), dueAt);
      assert.equal(saved.timezone, "America/New_York");
      assert.equal(saved.path, path);
      assert.equal(saved.revision, article.draft_revision);
      return saved;
    }

    await occurrence.selectOption(first);
    await button(form, "Schedule").click();
    await visible(form.getByText("Publication scheduled.", {exact:true}));
    const firstDue = `${fall}T05:30:00.000Z`;
    const original = await savedSchedule("pending", firstDue);
    assert.equal(await due.inputValue(), "");
    page.once("dialog", dialog => void dialog.dismiss());
    await button(form, "Cancel schedule").click();
    assert.deepEqual(await savedSchedule("pending", firstDue), original);
    assert.deepEqual(mutations, ["PUT"]);

    await due.fill(`${fall}T01:30`);
    assert.equal(await occurrence.inputValue(), "");
    await occurrence.selectOption(second);
    await button(form, "Replace schedule").click();
    await visible(form.getByText("Publication scheduled.", {exact:true}));
    const replacement = await savedSchedule("pending", `${fall}T06:30:00.000Z`);
    assert.equal(replacement.generation, original.generation + 1);

    await due.fill(`${normal}T09:15`);
    assert.equal(await occurrence.count(), 0);
    await button(form, "Replace schedule").click();
    await visible(form.getByText("Publication scheduled.", {exact:true}));
    const normalDue = `${normal}T13:15:00.000Z`;
    assert.equal((await savedSchedule("pending", normalDue)).generation, replacement.generation + 1);
    page.once("dialog", dialog => void dialog.accept());
    await button(form, "Cancel schedule").click();
    await visible(form.getByText("Scheduled publication canceled.", {exact:true}));
    await savedSchedule("canceled", normalDue);
    assert.deepEqual(mutations, ["PUT", "PUT", "PUT", "DELETE"]);

    await due.fill(`${normal}T09:15`);
    const end = field(form, "End at (optional)");
    await end.fill(`${normal}T09:00`);
    await button(form, "Schedule").click();
    await visible(form.getByText("Choose a valid end time after publication. If the local time repeats, choose its occurrence.", {exact:true}));
    assert.deepEqual(mutations, ["PUT", "PUT", "PUT", "DELETE"]);
    await end.fill(`${normal}T10:15`);
    await button(form, "Schedule").click();
    await visible(form.getByText("Publication scheduled.", {exact:true}));
    const bounded = await savedSchedule("pending", normalDue);
    assert.equal(bounded.action, "publish");
    assert.equal(new Date(bounded.end_at).toISOString(), `${normal}T14:15:00.000Z`);
    await field(page, "Path").fill(path + "-later");
    await due.fill(`${normal}T09:45`);
    const [moved] = await Promise.all([
      page.waitForResponse(response => response.url() === endpoint && response.request().method() === "PUT"),
      button(form, "Change time").click(),
    ]);
    assert.equal(moved.status(), 200);
    const delayed = await savedSchedule("pending", `${normal}T13:45:00.000Z`);
    assert.equal(delayed.end_at, bounded.end_at);
    assert.equal(delayed.visibility, bounded.visibility);
    assert.equal(delayed.generation, bounded.generation + 1);
    for (const choice of ["keep", "cancel"]) {
      await field(page, "Path").fill(path);
      await button(page, "Publish").click();
      await visible(page.getByText("Publication updated.", {exact:true}));
      await button(page, "Withdraw").click();
      const dialog = page.getByRole("dialog");
      await visible(dialog.getByText(/Revision 1 is scheduled for publication at/));
      await button(dialog, `Withdraw and ${choice} scheduled publication`).click();
      await visible(page.getByText("Publication withdrawn.", {exact:true}));
      const current = await (await page.request.get(endpoint)).json();
      assert.equal(current.state, choice === "keep" ? "pending" : "canceled");
    }
  } finally { await browser.close(); }
});

test("publication outcomes and sampled traces link to durable worker deliveries", {timeout: 60000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    const editor = await workspace.newPage();
    const diagnostics = await workspace.newPage();
    const reader = await browser.newPage({locale: "en-US"});
    for (const page of [editor, diagnostics, reader]) page.setDefaultTimeout(8000);
    await openEditorialSession(editor, admin, "browser-admin", password);
    const slug = `publication-events-${randomUUID()}`;
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Resource"});
    await field(editor, "Title").fill(slug);
    await field(editor, "Slug").fill(slug);
    await insertBodyBlock(editor, "Add paragraph");
    await structuredBody(editor);
    await paragraphText(editor).fill("Publication event browser fixture.");
    await button(editor, "Create draft").click();
    await visible(editor.getByText("Draft created.", {exact:true}));
    const path = `/en/${slug}`;
    await field(editor, "Path").fill(path);
    await button(editor, "Publish").click();
    await visible(editor.getByText("Publication updated.", {exact:true}));
    const outcome = editor.getByRole("link", {name:"View publication event", exact:true});
    const publishedURL = new URL(await outcome.getAttribute("href"), admin);
    const publishedID = publishedURL.searchParams.get("publication_event");
    assert.ok(publishedID);
    await diagnostics.goto(publishedURL.href);
    await visible(diagnostics.getByText(publishedID, {exact:true}));
    const event = await diagnostics.request.get(new URL(`/api/v1/diagnostics/events/${publishedID}`, admin).href);
    assert.equal(event.status(), 200);
    const published = await event.json();
    assert.equal(published.event_id, publishedID);
    await visible(diagnostics.getByText("No worker deliveries recorded.", {exact:true}));

    const fixture = process.env.PRESSPROUT_BROWSER_FIXTURE_CONTAINER ?? "";
    const siteID = process.env.PRESSPROUT_BROWSER_FIXTURE_SITE ?? "";
    assert.match(fixture, /^[0-9a-f]{64}$/);
    assert.match(siteID, /^[0-9a-f-]{36}$/);
    const runWorker = () => promisify(execFile)("docker", ["exec", fixture, "/tmp/pressprout-browser", "--engine", "postgres",
      "--dsn-file", "/tmp/pressprout-browser.dsn", "worker", "--site-id", siteID, "--once"], {timeout:20000});
    await runWorker();
    await button(diagnostics, "Refresh event").click();
    const deliveries = diagnostics.getByRole("table", {name:"Worker deliveries"});
    const projection = deliveries.getByRole("row").filter({hasText:"library.resource-tools.project"});
    await visible(projection.getByText("Completed", {exact:true}));
    await visible(projection.getByText(/Completion recorded/));

    assert.equal((await reader.goto(new URL(path, publicSite).href))?.status(), 200);
    const traceResponse = await diagnostics.request.get(new URL("/api/v1/diagnostics", admin).href);
    const trace = (await traceResponse.json()).items.find(sample => sample.method === "POST" && sample.publication_event_id === publishedID);
    assert.ok(trace);
    await button(diagnostics, "Refresh").click();
    const tracePanel = diagnostics.locator(`[data-trace-id="${trace.id}"]`);
    await tracePanel.locator("summary").click();
    const traceEvent = tracePanel.getByRole("link", {name:"View publication event", exact:true});
    assert.equal(new URL(await traceEvent.getAttribute("href"), admin).href, publishedURL.href);

    editor.once("dialog", dialog => void dialog.accept());
    await button(editor, "Withdraw").click();
    await visible(editor.getByText("Publication withdrawn.", {exact:true}));
    const withdrawnURL = new URL(await outcome.getAttribute("href"), admin);
    assert.notEqual(withdrawnURL.href, publishedURL.href);

    const articleURL = new URL(`/api/v1/content/${published.content_id}`, admin).href;
    const articleResponse = await editor.request.get(articleURL);
    const receivedAt = performance.now();
    const article = await articleResponse.json();
    // The Docker VM clock can differ from the browser host's clock.
    const leadTime = 3000;
    const dueAt = Date.parse(articleResponse.headers().date) + leadTime;
    const schedule = await editor.request.put(`${articleURL}/schedule`, {
      headers:{Origin:admin.origin, "If-Match":`"${article.version}"`},
      data:{revision:article.draft_revision, path:`${path}-scheduled`, visibility:"public", due_at:new Date(dueAt).toISOString(),
        timezone:"UTC", expected_generation:0},
    });
    assert.equal(schedule.status(), 200);
    const scheduled = await schedule.json();
    await new Promise(resolve => setTimeout(resolve, Math.max(0, leadTime - (performance.now() - receivedAt))));
    const deadline = performance.now() + 15000;
    let completed;
    do {
      await runWorker();
      const current = await editor.request.get(`${articleURL}/schedule`);
      assert.equal(current.status(), 200);
      completed = await current.json();
      assert.equal(completed.schedule_id, scheduled.schedule_id);
      assert.equal(completed.generation, scheduled.generation);
      if (completed.state !== "pending") break;
      await new Promise(resolve => setTimeout(resolve, 250));
    } while (performance.now() < deadline);
    assert.equal(completed.state, "completed", completed.failure_reason);
    await editor.reload();
    await chooseArticle(editor, slug);
    await editor.getByText("Schedule publication", {exact:true}).click();
    const completedSchedule = editor.locator(".ps-schedule");
    await visible(completedSchedule.getByText("completed", {exact:true}));
    const scheduledURL = new URL(await completedSchedule.getByRole("link", {name:"View publication event"}).getAttribute("href"), admin);
    assert.notEqual(scheduledURL.href, publishedURL.href);
    assert.equal(scheduledURL.searchParams.get("publication_event"), completed.publication_event_id);

    editor.once("dialog", dialog => void dialog.accept());
    await button(editor, "Move to Trash").click();
    await visible(editor.getByText("Article moved to Trash.", {exact:true}));
    const trashedURL = new URL(await outcome.getAttribute("href"), admin);
    assert.notEqual(trashedURL.href, withdrawnURL.href);
    assert.notEqual(trashedURL.href, scheduledURL.href);
    await outcome.click();
    await visible(editor.getByText(trashedURL.searchParams.get("publication_event"), {exact:true}));

    const publisher = await browser.newPage({locale: "en-US"});
    await openEditorialSession(publisher, admin, "browser-publisher", password);
    await publisher.goto(publishedURL.href);
    // Diagnostics is an operator screen: its address tells a publisher it is not available.
    await visible(publisher.getByRole("heading", {name:"This screen is not available", exact:true}));
    assert.equal(await menuEntry(publisher, "Diagnostics").count(), 0);
    assert.equal((await publisher.request.get(event.url())).status(), 403);
  } finally { await browser.close(); }
});

test("rich text and native lists retain IDs and publish semantic HTML", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    const slug = `native-list-${randomUUID().slice(0, 8)}`;
    const title = `Native lists ${slug}`;
    const route = `/en/${slug}`;
    const group = (within, name) => within.getByRole("group", {name, exact:true});
    const list = group(page, "List");
    const item = (within, position) => within.locator(":scope > .ps-list-items > li").nth(position - 1);
    const itemText = within => within.locator(":scope > .ps-list-item-row > .rich-editor");
    // A selected list shows its settings in the block inspector.
    const controls = () => page.locator(".ps-block-inspector .ps-list-settings");
    const actions = within => within.locator(":scope > .ps-actions");
    const itemCommand = async (within, position, command) => {
      await button(item(within, position).locator(":scope > .ps-list-item-row"), `Item ${position} options`).click();
      await page.getByRole("menuitem", {name:command, exact:true}).click();
    };
    const editText = async (within, text) => {
      const editor = await activateRichText(itemText(within), "Item text");
      await editor.press("ControlOrMeta+a");
      await editor.pressSequentially(text);
      return editor;
    };
    const readBody = async () => {
      await button(page, "Edit JSON").click();
      const body = JSON.parse(await field(page, "Article body JSON").inputValue());
      await button(page, "Visual editor").click();
      await structuredBody(page);
      return body;
    };

    await openEditorialSession(page, admin, "browser-admin", password);
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Book"});
    await field(page, "Title").fill(title);
    await field(page, "Slug").fill(slug);
    await insertBodyBlock(page, "Add numbered list");
    await field(controls(list), "First number").fill("4");
    // The label wraps the select, so its name ends with the chosen style.
    await controls(list).getByLabel(/^Numbering style/).selectOption("I");
    await field(controls(list), "Count down").check();
    const first = item(list, 1);
    const kitEditor = await editText(first, "Field kit");
    await kitEditor.press("ControlOrMeta+a");
    await button(first, "Bold").click();
    await button(first, "Link").click();
    await field(first, "Link URL").fill("/en/field-kit");
    await button(first, "Apply link").click();
    await kitEditor.press("End");
    await kitEditor.press("Shift+Enter");
    await kitEditor.pressSequentially("Check before leaving");
    await itemCommand(list, 1, "Add nested list");
    const nested = within => group(within, "Nested list");
    await editText(item(nested(first), 1), "Bandages");
    await button(actions(nested(first)), "Add item").click();
    await editText(item(nested(first), 2), "Water");
    await button(actions(list), "Add item").click();
    await editText(item(list, 2), "Route");
    await button(actions(list), "Add item").click();
    await itemCommand(list, 3, "Remove item");
    await insertBodyBlock(page, "Add bulleted list");
    await removeBlock(page.locator(".ps-block").last());
    const opaque = {id: randomUUID(), type: "core.list", version: 1, attrs: {ordered: false, items: [
      {id: randomUUID(), content: [{type: "text", text: "Opaque list text"}]},
    ]}};
    const rich = {id: randomUUID(), type: "core.rich-text", version: 1, attrs: {document: {type:"doc", content:[
      {type:"paragraph", content:[
        {type:"text", text:"Trail ", marks:[{type:"bold"}]},
        {type:"text", text:"guide", marks:[{type:"italic"}, {type:"bold"}, {type:"link", attrs:{href:"/en/guide"}}]},
        {type:"hardBreak"},
        {type:"text", text:"Second line"},
      ]},
      {type:"paragraph", content:[{type:"text", text:"Original notes"}]},
    ]}}};
    const richBlock = page.locator('.ps-block[data-block-type="core.rich-text"]');
    const authored = await readBody();
    assert.deepEqual(authored.list_blocks, [authored.blocks[0].id]);
    await button(page, "Edit JSON").click();
    await field(page, "Article body JSON").fill(JSON.stringify({...authored, blocks: [...authored.blocks, opaque, rich]}));
    await button(page, "Visual editor").click();
      await structuredBody(page);
    assert.equal(await list.count(), 1);
    await visible(page.locator(".ps-block").nth(1).getByText("Extension data is preserved. Use Edit JSON to inspect it."));
    const created = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/content");
    await button(page, "Create draft").click();
    await visible(page.getByText("Draft created.", {exact:true}));
    const {content_id, draft_revision} = await (await created).json();
    const before = await readBody();
    const [original] = before.blocks;
    const [kit, path] = original.attrs.items;
    const [bandages, water] = kit.list.items;
    assert.deepEqual(before.list_blocks, [original.id]);
    assert.deepEqual(before.blocks[2], rich);
    for (const id of [kit.id, path.id, bandages.id, water.id]) {
      assert.match(id, /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
    }
    assert.equal(new Set([kit.id, path.id, bandages.id, water.id]).size, 4);

    await page.reload();
    await chooseArticle(page, title);
    assert.equal(await button(itemText(item(list, 2)), "Item text").textContent(), "Route");
    assert.equal(await button(itemText(item(nested(first), 2)), "Item text").textContent(), "Water");
    const originalEditor = await activateRichText(richBlock, "Rich text");
    assert.equal(await originalEditor.locator("p").count(), 2);
    assert.equal(await originalEditor.locator("br").count(), 1);
    assert.equal(await originalEditor.getByRole("link", {name:"guide"}).getAttribute("href"), "/en/guide");
    await originalEditor.press("ArrowRight");
    await field(page, "Title").focus();
    assert.deepEqual(await readBody(), before);
    assert.equal(await button(page, "Save draft").isDisabled(), true);

    const richEditor = await activateRichText(richBlock, "Rich text");
    await richEditor.press("ControlOrMeta+End");
    await richEditor.press("Shift+Home");
    await button(richBlock, "Italic").click();
    assert.equal(await richEditor.locator("em").last().textContent(), "Original notes");
    await button(richBlock, "Undo").click();
    assert.equal(await richEditor.locator("em").count(), 1);
    await richEditor.press("ControlOrMeta+End");
    await richEditor.press("Shift+Home");
    await richEditor.pressSequentially("Revised notes");
    await richEditor.press("End");
    await richEditor.press("Space");
    await richEditor.evaluate(element => {
      const clipboardData = new DataTransfer();
      clipboardData.setData("text/html", "<b>appended</b>");
      element.dispatchEvent(new ClipboardEvent("paste", {bubbles:true, cancelable:true, clipboardData}));
    });
    assert.equal(await richEditor.locator("p").last().locator("strong").textContent(), "appended");
    await itemCommand(list, 1, "Move item down");
    await itemCommand(nested(item(list, 2)), 1, "Move item down");
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    const after = await readBody();
    assert.deepEqual(after.list_blocks, [original.id]);
    assert.equal(after.blocks[0].id, original.id);
    assert.deepEqual(after.blocks[1], opaque);
    assert.equal(after.blocks[2].id, rich.id);
    const reordered = after.blocks[0].attrs.items;
    assert.deepEqual(reordered.map(row => row.id), [path.id, kit.id]);
    assert.deepEqual(reordered[1].list.items.map(row => row.id), [water.id, bandages.id]);
    const originalRevision = await page.request.get(new URL(`/api/v1/content/${content_id}/revisions/${draft_revision}`, admin).href);
    assert.equal(originalRevision.status(), 200);
    assert.deepEqual((await originalRevision.json()).body, before);

    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));
    const reader = await browser.newPage({locale: "en-US"});
    assert.equal((await reader.goto(new URL(route, publicSite).href)).status(), 200);
    const numbered = reader.locator("article ol");
    assert.equal(await numbered.getAttribute("start"), "4");
    assert.equal(await numbered.getAttribute("type"), "I");
    assert.notEqual(await numbered.getAttribute("reversed"), null);
    const publicItems = numbered.locator(":scope > li");
    assert.equal(await publicItems.count(), 2);
    assert.equal(await publicItems.first().textContent(), "Route");
    assert.equal(await publicItems.last().locator("strong").textContent(), "Field kit");
    assert.equal(await publicItems.last().getByRole("link", {name:"Field kit"}).getAttribute("href"), "/en/field-kit");
    assert.equal(await publicItems.last().locator("br").count(), 1);
    assert.deepEqual(await publicItems.last().locator(":scope > ul > li").allTextContents(), ["Water", "Bandages"]);
    assert.equal(await reader.getByText("Opaque list text").count(), 0);
    const linkedGuide = reader.getByRole("link", {name:"guide", exact:true});
    assert.equal(await linkedGuide.getAttribute("href"), "/en/guide");
    const guideParagraph = reader.locator("article p").filter({has:linkedGuide});
    assert.equal((await guideParagraph.locator("strong").allTextContents()).join(""), "Trail guide");
    assert.equal(await guideParagraph.locator("em").textContent(), "guide");
    assert.equal(await guideParagraph.locator("br").count(), 1);
    assert.equal(await reader.locator("article p").filter({hasText:"Revised notes appended"}).locator("strong").textContent(), "appended");

    const publisher = await browser.newPage({locale: "en-US"});
    publisher.setDefaultTimeout(9000);
    await openEditorialSession(publisher, admin, "browser-publisher", password);
    await chooseArticle(publisher, title);
    const readOnlyRich = publisher.locator('.ps-block[data-block-type="core.rich-text"]');
    await visible(readOnlyRich.getByText("guide", {exact:true}));
    assert.equal(await readOnlyRich.getByRole("textbox", {name:"Rich text", exact:true}).count(), 0);
    assert.equal(await button(readOnlyRich, "Bold").count(), 0);
    assert.equal(await button(publisher, "Save draft").count(), 0);
  } finally { await browser.close(); }
});

test("large list previews defer the rich editor and mount one editable surface [mocked]", {timeout: 90000}, async t => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome", args:["--no-proxy-server"]});
  try {
    const desk = new URL("http://large-list.localhost");
    // The classic editor, the default for a type, opens as one live surface; block previews are the block editor's.
    const type = {site_id:randomUUID(), type_id:randomUUID(), namespace:"library", key:"book", label:"Book", settings:{editor:"block"}};
    const listID = randomUUID();
    const items = Array.from({length:1000}, (_, index) => ({id:randomUUID(), content:[{type:"text", text:`Trail stop ${index + 1}`}]}));
    const body = {format:"pressprout.blocks", version:1, list_blocks:[listID], blocks:[
      {id:listID, type:"core.list", version:1, attrs:{ordered:false, items}},
    ]};
    const article = {content_id:randomUUID(), type_id:type.type_id, locale:"en", title:"Trail itinerary", slug:"trail-itinerary",
      version:1, draft_revision:1, schema_version:1, values:[], body};
    const articlePath = `/api/v1/content/${article.content_id}`;

    const openDesk = async (canEdit, editorAvailable = true) => {
      const page = await browser.newPage({locale: "en-US"});
      page.on("pageerror", error => t.diagnostic(error.stack ?? error.message));
      page.setDefaultTimeout(12000);
      const editorRequests = [];
      let signedIn = false;
      await page.route(`${desk.origin}/**`, async route => {
        const request = route.request();
        const path = new URL(request.url()).pathname;
        if (/\/rich-editor-surface[^/]*\.js$/.test(path)) {
          editorRequests.push(path);
          if (!editorAvailable) return route.fulfill({status:404, body:""});
        }
        if (await fulfillAdminAsset(route, path)) return;
        if (path === "/api/v1/session") {
          if (request.method() === "POST") signedIn = true;
          if (!signedIn) return route.fulfill({status:401, json:{}});
          return route.fulfill({json:{username:"fixture", role:canEdit ? "editor" : "publisher",
            public_origin:"http://public.localhost", capabilities:canEdit ? ["content"] : ["seo"]}});
        }
        const endpoints = {"/api/v1/types":{items:[type]}, "/api/v1/layouts":{layouts:[]},
          [`/api/v1/types/${type.type_id}`]:{version:1, definition:{...type, fields:[]}},
          "/api/v1/content":{items:[article]}, [articlePath]:article};
        return route.fulfill({json:endpoints[path] ?? {items:[]}});
      });
      await page.goto(new URL("/admin/", desk).href);
      await visible(button(page, "Sign in"));
      assert.deepEqual(editorRequests, []);
      await field(page, "Username").fill("fixture");
      await field(page, "Password").fill("fixture");
      await button(page, "Sign in").click();
      const articleResult = page.getByRole("link", {name:"Trail itinerary", exact:true});
      await visible(articleResult);
      assert.deepEqual(editorRequests, []);
      await articleResult.click();
      await structuredBody(page);
      const last = page.getByRole("group", {name:"Item 1000", exact:true});
      await visible(last.getByText("Trail stop 1000", {exact:true}));
      assert.equal(await page.locator('[contenteditable="true"]').count(), 0);
      assert.deepEqual(editorRequests, []);
      return {page, last, editorRequests};
    };

    const readOnly = await openDesk(false);
    assert.equal(await button(readOnly.last, "Item text").count(), 0);
    assert.equal(await button(readOnly.page, "Save draft").count(), 0);
    await readOnly.page.close();

    // An already-open desk can outlive the build that supplied its hashed URLs.
    const stale = await openDesk(true, false);
    await button(stale.last, "Item text").click();
    await visible(stale.last.getByRole("alert").filter({hasText:"Use Edit JSON"}));
    assert.equal(await button(stale.page, "Save draft").isDisabled(), true);
    await button(stale.page, "Edit JSON").click();
    assert.deepEqual(JSON.parse(await field(stale.page, "Article body JSON").inputValue()), body);
    await stale.page.close();

    const {page, last, editorRequests} = await openDesk(true);
    const allEditors = page.locator('[contenteditable="true"]');
    const preview = page.getByRole("button", {name:"Item text", exact:true});
    assert.equal(await preview.count(), 1000);
    const lastText = await activateRichText(last, "Item text");
    assert.equal(editorRequests.length, 1);
    assert.equal(await allEditors.count(), 1);
    await lastText.press("End");

    const previous = page.getByRole("group", {name:"Item 999", exact:true});
    const previousText = await activateRichText(previous, "Item text");
    assert.equal(await lastText.count(), 0);
    assert.equal(await allEditors.count(), 1);
    assert.equal(editorRequests.length, 1);
    assert.equal(await button(page, "Save draft").isDisabled(), true);
    await previousText.press("End");
    await previousText.pressSequentially(" via the ridge");
    assert.equal(await previousText.textContent(), "Trail stop 999 via the ridge");
    await button(previous, "Undo").click();
    assert.equal(await previousText.textContent(), "Trail stop 999");
    await button(page, "Edit JSON").click();
    assert.deepEqual(JSON.parse(await field(page, "Article body JSON").inputValue()), body);
    assert.equal(await allEditors.count(), 0);
  } finally { await browser.close(); }
});

test("ACF WYSIWYG occurrences preserve source and author supported HTML", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    const suffix = randomUUID().slice(0, 8);
    const slug = `acf-wysiwyg-${suffix}`;
    const title = `ACF WYSIWYG ${suffix}`;
    const route = `/en/${slug}`;
    const typeID = randomUUID(), sections = randomUUID(), copy = randomUUID();
    const supported = [
      "<h2>Field plan</h2>",
      "<blockquote><p>Leave the trail marked.</p></blockquote>",
      '<p>Walk &amp; <strong><em>talk</em></strong> with the <a rel="NOFOLLOW sponsored nofollow" target="_BLANK" href="/guide">guide</a>.<br>\nWeather permitting.</p>',
      '<ol start="9"><li>Check lantern<ul><li>Pack batteries</li></ul></li><li>Check supplies</li><li>Pack map</li></ol>',
      "<p>Keep&nbsp;going.</p>",
    ].join("\n");
    const rawImagePath = `/acf-source-image-${suffix}.png`;
    const unsupported = `<p data-acf-copy="${suffix}">Original source</p>`;
    const shortcode = "<p>[gallery ids=\"7,8\"]</p>";
    const image = `<p>Private source <img src="${rawImagePath}" alt="Source image"></p>`;
    const values = [supported, unsupported, shortcode, image].flatMap((text_value, ordinal) => {
      const parent = randomUUID();
      return [
        {field_id:sections, value_id:parent, row_id:randomUUID(), ordinal, kind:"container", state:"container", layout:"repeater"},
        {field_id:copy, value_id:randomUUID(), parent_value_id:parent, kind:"text", state:"scalar", text_value},
      ];
    });
    const body = {format:"pressprout.blocks", version:1, blocks:[
      {id:randomUUID(), type:"core.paragraph", version:1, attrs:{text:"Public article body"}},
    ]};
    const rawRequests = [];
    const browserErrors = [];
    page.on("pageerror", error => browserErrors.push(error.message));
    page.on("console", message => {
      if (["error", "warning"].includes(message.type()) && !message.text().startsWith("Failed to load resource")) {
        browserErrors.push(message.text());
      }
    });
    const watchRaw = (within) => within.on("request", request => {
      if (new URL(request.url()).pathname === rawImagePath) rawRequests.push(request.url());
    });
    watchRaw(page);
    await openEditorialSession(page, admin, "browser-admin", password);
    const post = (path, data) => page.evaluate(async ({path, data}) => {
      const response = await fetch(`/api/v1/${path}`, {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(data)});
      if (response.status !== 201) throw new Error(`Fixture creation failed at ${path} (${response.status}).`);
      return response.json();
    }, {path, data});
    await post("types", {type_id:typeID, namespace:"browser", key:slug, label:title, fields:[
      {id:sections, key:"section", label:"Section", kind:"container", layout:"repeater"},
      {id:copy, parent_id:sections, key:"copy", label:"Section copy", kind:"text"},
    ]});
    await page.reload();
    await openTypeFields(page, title);
    const schemaField = page.getByRole("group", {name:"Section copy", exact:true});
    // Rows start closed, and the text editor choice sits under Advanced in the General tab.
    await page.getByRole("group", {name:"Section", exact:true}).getByRole("button", {name:/^Section/}).first().click();
    await schemaField.getByRole("button", {name:/^Section copy/}).click();
    await schemaField.getByText("Stored as", {exact:true}).click();
    const editorHint = field(schemaField, "Text editor");
    assert.equal(await editorHint.inputValue(), "");
    await editorHint.selectOption({label:"Rich text (WYSIWYG)"});
    await button(page, "Save schema").click();
    await visible(page.getByText("Schema updated.", {exact:true}));
    const schemaResponse = await page.request.get(new URL(`/api/v1/types/${typeID}`, admin).href);
    assert.equal(schemaResponse.status(), 200);
    const persisted = (await schemaResponse.json()).definition.fields.find(field => field.id === copy);
    assert.equal(persisted.kind, "text");
    assert.equal(persisted.text_editor, "html_source");
    const created = await post("content", {type_id:typeID, title, slug, locale:"en", body, values});

    const draft = within => ({click:() => chooseArticle(within, title)});
    const row = (within, number) => within.getByRole("group", {name:`Section · Row ${number}`, exact:true});
    const source = within => field(within, "Section copy · HTML source");
    const first = row(page, 1), second = row(page, 2), third = row(page, 3), fourth = row(page, 4);
    await page.reload();
    await draft(page).click();
    // Repeater rows start closed; Expand all opens them and is remembered.
    await button(page, "Expand all").first().click();
    await button(first, "HTML source").click();
    assert.equal(await source(first).inputValue(), supported);
    await button(first, "Visual").click();
    let editor = await activateRichText(first, "Section copy");
    const paragraphs = editor.locator(":scope > p");
    const list = editor.locator(":scope > ol");
    const items = list.locator(":scope > li");
    assert.equal(await paragraphs.count(), 2);
    assert.equal(await paragraphs.first().locator("br").count(), 1);
    assert.equal(await editor.getByRole("heading", {level:2, name:"Field plan", exact:true}).count(), 1);
    assert.equal(await editor.locator(":scope > blockquote > p").textContent(), "Leave the trail marked.");
    assert.equal(await list.getAttribute("start"), "9");
    assert.equal(await items.count(), 3);
    assert.equal(await items.first().locator(":scope > ul > li").textContent(), "Pack batteries");
    assert.equal(await editor.locator("strong em, em strong").textContent(), "talk");
    assert.equal(await editor.getByRole("link").count(), 1);
    const guide = editor.getByRole("link", {name:"guide", exact:true});
    assert.equal(await guide.getAttribute("href"), "/guide");
    assert.equal(await guide.getAttribute("target"), "_blank");
    assert.equal(await guide.getAttribute("rel"), "nofollow sponsored noopener");
    await editor.press("ArrowRight");
    await button(first, "HTML source").click();
    assert.equal(await source(first).inputValue(), supported);
    assert.equal(await button(page, "Save draft").isDisabled(), true);

    assert.equal(await source(second).inputValue(), unsupported);
    assert.equal(await source(third).inputValue(), shortcode);
    assert.equal(await source(fourth).inputValue(), image);
    assert.equal(await button(second, "Visual").isDisabled(), true);
    assert.equal(await button(third, "Visual").isDisabled(), true);
    assert.equal(await button(fourth, "Visual").isDisabled(), true);
    assert.equal(await page.getByRole("img", {name:"Source image", exact:true}).count(), 0);

    await button(first, "Visual").click();
    editor = await activateRichText(first, "Section copy");
    await editor.press("ControlOrMeta+End");
    await editor.pressSequentially(" safely");
    assert.equal(await paragraphs.last().textContent(), "Keep\u00a0going. safely");
    await button(first, "Undo").click();
    assert.equal(await paragraphs.last().textContent(), "Keep\u00a0going.");
    await button(first, "HTML source").click();
    assert.equal(await source(first).inputValue(), supported);

    await button(first, "Visual").click();
    editor = await activateRichText(first, "Section copy");
    await editor.getByRole("heading", {name:"Field plan", exact:true}).click();
    await field(first, "Text style").selectOption({label:"Heading 3"});
    const newHeading = editor.getByRole("heading", {level:3, name:"Field plan", exact:true});
    await newHeading.click();
    await editor.press("End");
    await editor.pressSequentially(" update");
    assert.equal(await editor.getByRole("heading", {level:3, name:"Field plan update", exact:true}).count(), 1);
    await items.last().locator(":scope > p").click();
    await button(first, "Indent list item").click();
    assert.equal(await items.count(), 2);
    assert.equal(await items.last().locator(":scope > ol > li").textContent(), "Pack map");
    await button(first, "Outdent list item").click();
    assert.equal(await items.count(), 3);
    await items.last().locator(":scope > p").click();
    await editor.press("Tab");
    assert.equal(await items.count(), 2);
    assert.equal(await items.last().locator(":scope > ol > li").textContent(), "Pack map");
    await items.first().locator(":scope > p").click();
    for (const start of ["0", "-3"]) {
      await field(first, "List start").fill(start);
      await button(first, "Apply list start").click();
      assert.equal(await list.getAttribute("start"), start);
    }
    assert.equal(await editor.getByRole("link").count(), 1);
    await button(first, "HTML source").click();
    const structuredSource = await source(first).inputValue();
    assert.match(structuredSource, /<h3>Field plan update<\/h3>/);
    assert.match(structuredSource, /<ol start="-3">/);
    assert.match(structuredSource, /<a href="\/guide" target="_blank" rel="nofollow sponsored">guide<\/a>/);

    const recovered = "<p>Recovered &amp; <em>editable</em>.</p>";
    await source(second).fill(recovered);
    await button(second, "Visual").click();
    const recoveredEditor = await activateRichText(second, "Section copy");
    await recoveredEditor.press("ControlOrMeta+End");
    await recoveredEditor.pressSequentially(" Confirmed.");
    await button(second, "HTML source").click();
    const updatedSource = await source(second).inputValue();
    assert.equal(updatedSource, "<p>Recovered &amp; <em>editable</em>. Confirmed.</p>");
    assert.equal(await source(third).inputValue(), shortcode);
    const contentPath = `/api/v1/content/${created.content_id}`;
    const savedResponse = page.waitForResponse(response => response.request().method() === "PUT" &&
      new URL(response.url()).pathname === contentPath);
    await button(page, "Save draft").click();
    const saved = await savedResponse;
    assert.equal(saved.status(), 200);
    const updated = await saved.json();
    await visible(page.getByText("Draft saved.", {exact:true}));
    const byID = (document, id) => document.values.find(value => value.value_id === id);
    const changedValues = new Map([[values[1].value_id, structuredSource], [values[3].value_id, updatedSource]]);
    for (const value of created.values) {
      assert.deepEqual(byID(updated, value.value_id), changedValues.has(value.value_id)
        ? {...value, text_value:changedValues.get(value.value_id)} : value);
    }
    assert.deepEqual(updated.body, created.body);
    const original = await page.request.get(new URL(`${contentPath}/revisions/${created.draft_revision}`, admin).href);
    assert.equal(original.status(), 200);
    assert.deepEqual((await original.json()).values, created.values);

    await page.reload();
    await draft(page).click();
    // Repeater rows start closed; Expand all opens them and is remembered.
    await button(page, "Expand all").first().click();
    await button(first, "HTML source").click();
    assert.equal(await source(first).inputValue(), structuredSource);
    await button(first, "Visual").click();
    editor = await activateRichText(first, "Section copy");
    assert.equal(await list.getAttribute("start"), "-3");
    assert.equal(await items.last().locator(":scope > ol > li").textContent(), "Pack map");
    assert.equal(await editor.getByRole("link").count(), 1);
    await button(second, "HTML source").click();
    assert.equal(await source(second).inputValue(), updatedSource);
    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));
    const reader = await browser.newPage({locale: "en-US"});
    watchRaw(reader);
    assert.equal((await reader.goto(new URL(route, publicSite).href)).status(), 200);
    await visible(reader.getByText("Public article body", {exact:true}));
    assert.equal(await reader.getByRole("link", {name:"guide", exact:true}).count(), 0);
    assert.equal(await reader.getByRole("img", {name:"Source image", exact:true}).count(), 0);

    const publisher = await browser.newPage({locale: "en-US"});
    publisher.setDefaultTimeout(9000);
    watchRaw(publisher);
    await openEditorialSession(publisher, admin, "browser-publisher", password);
    await draft(publisher).click();
    await button(publisher, "Expand all").first().click();
    for (const [index, expected] of [structuredSource, updatedSource, shortcode, image].entries()) {
      const occurrence = row(publisher, index + 1);
      assert.equal(await source(occurrence).inputValue(), expected);
      assert.equal(await source(occurrence).isDisabled(), true);
      assert.equal(await button(occurrence, "Visual").count(), 0);
    }
    assert.equal(await publisher.locator('[contenteditable="true"]').count(), 0);
    assert.equal(await button(publisher, "Save draft").count(), 0);
    assert.deepEqual(rawRequests, []);
    assert.deepEqual(browserErrors, []);
  } finally { await browser.close(); }
});

test("bilingual schema editing preserves local defaults and reconciles a concurrent field", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale:"en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    await openEditorialSession(page, admin, "browser-admin", password);
    await openMenuEntry(page, "Add new type");
    const label = "Польова картка $&";
    await field(page, "Type label").fill(label);
    await field(page, "Type key").fill("sample_" + randomUUID().slice(0, 8));
    const responseFor = (path, method) => page.waitForResponse(response =>
      new URL(response.url()).pathname === path && response.request().method() === method);
    const registering = responseFor("/api/v1/types", "POST");
    await button(page, "Create type").click();
    const created = await registering;
    assert.equal(created.status(), 201);
    const schema = await created.json();
    const path = "/api/v1/types/" + schema.definition.type_id;
    await visible(page.getByRole("heading", {name:label + " fields", exact:true}));
    await button(page, "Add field").first().click();
    const group = name => page.getByRole("group", {name, exact:true});
    await field(group("New field"), "Field name").fill("result");
    const authoredLabel = "Result {unit} $&";
    await field(group("result"), "Field label").fill(authoredLabel);
    const row = group(authoredLabel);
    const rowID = await row.getAttribute("id");
    await row.getByRole("tab", {name:"Validation", exact:true}).click();
    await field(row, "Max length").fill("3");
    await row.getByRole("tab", {name:"General", exact:true}).click();
    await field(row, "Use editor default").check();
    await field(row, "Default value").fill("four");
    const schemaRequests = [];
    page.on("request", request => {
      if (new URL(request.url()).pathname === path) schemaRequests.push(request.method());
    });
    await field(page, "Interface language").selectOption("uk");
    await visible(button(page, "Зберегти схему"));
    const defaultInput = field(row, "Типове значення");
    assert.equal(await defaultInput.inputValue(), "four");
    assert.equal(await defaultInput.evaluate(input => input.validationMessage), "Максимальна кількість символів — 3.");
    assert.equal(await row.getAttribute("id"), rowID);
    assert.deepEqual(schemaRequests, []);
    await defaultInput.fill("так");

    // A second request changes the real stored schema while the desk still
    // holds its original version. The operator must reconcile before saving.
    const concurrentID = randomUUID();
    const status = await page.evaluate(async ({path, schema, concurrentID}) => {
      const result = await fetch(path, {method:"PUT", headers:{"Content-Type":"application/json", "If-Match":'"' + schema.version + '"'},
        body:JSON.stringify({...schema.definition, fields:[{id:concurrentID, key:"reviewed", label:"Review status", kind:"boolean"}]})});
      return result.status;
    }, {path, schema, concurrentID});
    assert.equal(status, 200);
    const stale = responseFor(path, "PUT");
    await button(page, "Зберегти схему").click();
    assert.equal((await stale).status(), 412);
    await visible(page.locator("#schema-conflict"));
    assert.match(await page.locator("#schema-conflict").innerText(), /схем/iu);
    await field(page, "Мова інтерфейсу").selectOption("en");
    await button(page, "Keep my edits").click();
    assert.equal(await field(row, "Default value").inputValue(), "так");
    await visible(group("Review status"));
    const settled = responseFor(path, "PUT");
    await button(page, "Save schema").click();
    const saved = await settled;
    assert.equal(saved.status(), 200);
    const definition = (await saved.json()).definition;
    assert.equal(definition.label, label);
    const local = definition.fields.find(item => item.key === "result");
    assert.equal("schema-field-" + local.id, rowID);
    assert.equal(local.editor_default, "так");
    assert.equal(local.label, authoredLabel);
    assert.equal(local.max_length, 3);
    assert.ok(definition.fields.some(item => item.id === concurrentID));
    await visible(page.getByText("Schema updated.", {exact:true}));
    await field(page, "Interface language").selectOption("uk");
    assert.equal(await field(row, "Типове значення").inputValue(), "так");
  } finally { await browser.close(); }
});

test("article picker preserves rows and applies editorial scope", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    await openEditorialSession(page, admin, "browser-admin", password);
    await authorRelatedArticles(page, browser, admin, password, `picker-${randomUUID().slice(0, 8)}`);
  } finally { await browser.close(); }
});

test("ordered article reference lists preserve parent scope and occurrence IDs", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  const slug = `ordered-${randomUUID().slice(0, 8)}`;
  const targetType = randomUUID();
  const typeID = randomUUID(), rows = randomUUID(), related = randomUUID(), note = randomUUID(), optional = randomUUID();
  const label = `Reading sections ${slug}`, sourceTitle = `Ordered reading ${slug}`;
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    await openEditorialSession(page, admin, "browser-admin", password);
    const targets = await page.evaluate(async ({slug, targetType, typeID, rows, related, note, optional, label}) => {
      async function post(path, body) {
        const response = await fetch(`/api/v1/${path}`, {method:"POST",
          headers:{"Content-Type":"application/json"}, body:JSON.stringify(body)});
        if (response.status !== 201) throw Error(`Fixture creation failed at ${path} (${response.status}).`);
        return response.json();
      }
      // Seed targets on a type without a required list.
      await post("types", {type_id:targetType, namespace:"browser", key:`targets-${slug}`, label:`Targets ${slug}`});
      const target = async (title, locale, suffix) => {
        const article = await post("content", {type_id:targetType, title, locale, slug:`${slug}-${suffix}`,
          body:{format:"pressprout.blocks",version:1,blocks:[]}, values:[]});
        return article.content_id;
      };
      const [english, ukrainian, other] = await Promise.all([
        target(`Archive A ${slug}`, "en", "a"), target(`Archive B ${slug}`, "uk", "b"), target(`Archive C ${slug}`, "uk", "c"),
      ]);
      await post("types", {type_id:typeID, namespace:"browser", key:slug, label, fields:[
        {id:rows, key:"section", label:"Reading section", kind:"container", layout:"repeater"},
        {id:note, parent_id:rows, key:"note", label:"Section note", kind:"text"},
        {id:related, parent_id:rows, key:"related", label:"Recommended reading", kind:"reference",
          reference_editor:"article", reference_list:true, min_rows:1, max_rows:2, required:true},
        {id:optional, key:"optional", label:"Optional reading", kind:"reference", reference_editor:"article", reference_list:true},
      ]});
      return {english, ukrainian, other};
    }, {slug, targetType, typeID, rows, related, note, optional, label});
    await page.reload();
    await openTypeFields(page, label);
    await button(page, "Add field").first().click();
    await field(page.getByRole("group", {name:"New field", exact:true}), "Field name").fill("also_read");
    const added = page.getByRole("group", {name:"also_read", exact:true});
    // The storage kind and reference editor sit under Advanced in the General tab.
    await added.getByText("Stored as", {exact:true}).click();
    await field(added, "Kind").selectOption("reference");
    await field(added, "Reference editor").selectOption({label:"Ordered article list"});
    await added.getByRole("tab", {name:"Validation", exact:true}).click();
    assert.equal(await field(added, "Minimum articles").count(), 0);
    // Rows start closed: open the repeater and its sub-field to read the saved minimum.
    const readingSection = page.getByRole("group", {name:"Reading section", exact:true});
    await readingSection.getByRole("button", {name:/^Reading section/}).click();
    const recommended = page.getByRole("group", {name:"Recommended reading", exact:true});
    await recommended.getByRole("button", {name:/^Recommended reading/}).click();
    await recommended.getByRole("tab", {name:"Validation", exact:true}).click();
    assert.equal(await field(recommended, "Minimum articles").inputValue(), "1");
    await field(added, "Maximum articles").fill("3");
    await added.getByRole("tab", {name:"Presentation", exact:true}).click();
    await field(added, "Public in themes").check();
    await button(page, "Save schema").click();
    await visible(page.getByText("Schema updated.", {exact:true}));
    const configured = await page.evaluate(async type => {
      const response = await fetch(`/api/v1/types/${type}`);
      return (await response.json()).definition.fields.find(f => f.key === "also_read");
    }, typeID);
    assert.equal(configured.reference_editor, "article");
    assert.equal(configured.reference_list, true);
    assert.equal(configured.public, true);
    assert.equal(configured.max_rows, 3);
    await openMenuEntry(page, "All articles");
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label});
    await field(page, "Locale").fill("uk");
    await field(page, "Title").fill(sourceTitle);
    await field(page, "Slug").fill(slug);
    const section = (within, number) => within.getByRole("group", {name:`Reading section · Row ${number}`, exact:true});
    const list = (within, number) => section(within, number).getByRole("group", {name:"Recommended reading", exact:true});
    const picker = within => within.getByRole("group", {name:"Add article to Recommended reading", exact:true});
    const search = async control => {
      await field(control, "Search articles").fill(slug);
      await button(control, "Search").click();
    };
    const option = (control, letter, locale) => button(control, `Select Archive ${letter} ${slug} (${locale})`);
    for (const number of [1, 2]) {
      await button(page, "Add Reading section row").click();
      await button(section(page, number), "Add Section note").click();
      await field(section(page, number), "Section note").fill(`Note ${number}`);
      const control = picker(list(page, number));
      await search(control);
      await option(control, "A", "en").click();
    }
    const first = list(page, 1);
    await button(first, "Add article to Recommended reading").click();
    await search(picker(first));
    assert.equal(await option(picker(first), "A", "en").isDisabled(), true);
    await option(picker(first), "B", "uk").click();
    assert.equal(await button(first, "Add article to Recommended reading").count(), 0);
    await button(page, "Clear Optional reading").click();
    const responseFor = (within, method, path) => within.waitForResponse(response =>
      response.request().method() === method && new URL(response.url()).pathname === path);
    const create = responseFor(page, "POST", "/api/v1/content");
    await button(page, "Create draft").click();
    const created = await create;
    assert.equal(created.status(), 201);
    const original = await created.json();
    const ordered = values => values.filter(value => value.field_id === rows).sort((a,b) => (a.ordinal ?? 0) - (b.ordinal ?? 0))
      .map(parent => values.filter(value => value.field_id === related && value.parent_value_id === parent.value_id)
        .sort((a,b) => (a.ordinal ?? 0) - (b.ordinal ?? 0)));
    const before = ordered(original.values);
    assert.deepEqual(before.map(values => values.map(value => value.reference_value)), [[targets.english, targets.ukrainian], [targets.english]]);
    assert.equal(original.values.find(value => value.field_id === optional).state, "null");

    const local = await browser.newContext({locale: "en-US"});
    local.setDefaultTimeout(9000);
    const scoped = await local.newPage();
    await signIn(scoped, admin, "browser-local-editor", password);
    const summaryResponse = scoped.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/content/summaries");
    await chooseArticle(scoped, sourceTitle);
    const summaries = await summaryResponse;
    assert.deepEqual(new Set(new URL(summaries.url()).searchParams.get("ids").split(",")), new Set([targets.english, targets.ukrainian]));
    const scopedFirst = list(scoped, 1);
    await visible(scopedFirst.getByText(/Article unavailable/));
    await button(scopedFirst, "Move Recommended reading article 1 down").click();
    assert.equal(await button(list(scoped, 2), "Remove Recommended reading article 1").isDisabled(), true);
    await button(scoped, "Remove Optional reading clear").click();
    const save = responseFor(scoped, "PUT", `/api/v1/content/${original.content_id}`);
    await button(scoped, "Save draft").click();
    const saved = await save;
    assert.equal(saved.status(), 200);
    const reordered = await saved.json();
    const after = ordered(reordered.values);
    const identity = value => [value.value_id, value.parent_value_id, value.reference_value];
    assert.deepEqual(after.map(values => values.map(identity)), [[...before[0]].reverse().map(identity), before[1].map(identity)]);
    assert.deepEqual(reordered.values.filter(value => value.field_id === note), original.values.filter(value => value.field_id === note));
    assert.equal(reordered.values.some(value => value.field_id === optional), false);

    await button(scopedFirst, "Remove Recommended reading article 1").click();
    await button(scopedFirst, "Add article to Recommended reading").click();
    await search(picker(scopedFirst));
    await option(picker(scopedFirst), "C", "uk").click();
    const saveReplacement = responseFor(scoped, "PUT", `/api/v1/content/${original.content_id}`);
    await button(scoped, "Save draft").click();
    const replacement = await saveReplacement;
    assert.equal(replacement.status(), 200);
    const updated = ordered((await replacement.json()).values);
    assert.deepEqual(updated[0].map(value => value.reference_value), [targets.english, targets.other]);
    assert.equal(updated[0][0].value_id, before[0][0].value_id);
    assert.notEqual(updated[0][1].value_id, before[0][1].value_id);
    assert.deepEqual(updated[1].map(identity), before[1].map(identity));
  } finally { await browser.close(); }
});

test("ordered image galleries preserve draft versions and require public opt-in", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  const slug = `gallery-${randomUUID().slice(0, 8)}`;
  const title = `Gallery draft ${slug}`, label = `Gallery report ${slug}`;
  const typeID = randomUUID(), rows = randomUUID(), gallery = randomUUID();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    await signIn(page, admin, "browser-gallery-admin", password);
    const versions = await page.evaluate(async ({typeID, rows, gallery, slug, label}) => {
      function png(color) {
        const canvas = document.createElement("canvas");
        canvas.width = 4;
        canvas.height = 3;
        const context = canvas.getContext("2d");
        context.fillStyle = color;
        context.fillRect(0, 0, canvas.width, canvas.height);
        return new Promise((resolve, reject) => canvas.toBlob(blob => {
          if (blob) resolve(blob);
          else reject(new Error("Could not encode the gallery fixture image."));
        }, "image/png"));
      }
      async function request(path, method, type, body, expected) {
        const response = await fetch(`/api/v1/${path}`, {method, headers: {"Content-Type":type}, body});
        if (response.status !== expected) throw Error(`Gallery fixture failed at ${path} (${response.status}).`);
        return response.json();
      }
      const upload = (name, data, file) => request(
        `media/files${file ? `/${file}/versions` : ""}?name=${encodeURIComponent(`${slug}-${name}.png`)}`,
        "POST", "application/octet-stream", data, 201);
      const original = await upload("primary", await png("red"));
      const replacement = await upload("primary", await png("blue"), original.file_id);
      const extra = await upload("extra", await png("green"));
      const privateOnly = await upload("hidden", await png("purple"));
      const misleading = await upload("text", new TextEncoder().encode("A text file with a PNG extension."));
      for (const version of [original, replacement, extra, misleading]) {
        await request(`media/versions/${version.version_id}/editorial`, "PUT", "application/json", '{"editorial":true}', 200);
      }
      for (const version of [original, extra]) {
        await request(`media/versions/${version.version_id}/inline-rendition`, "PUT", "application/json", '{"enabled":true}', 200);
      }
      // An initial schema can impose a minimum. The builder adds optional
      // fields compatibly when editing an existing content type.
      await request("types", "POST", "application/json", JSON.stringify({
        type_id:typeID, namespace:"browser", key:slug, label, fields:[
          {id:rows, key:"section", label:"Photo section", kind:"container", layout:"repeater", public:true},
          {id:gallery, parent_id:rows, key:"photos", label:"Section photos", kind:"reference",
            reference_editor:"image", reference_list:true, min_rows:1, max_rows:2},
        ],
      }), 201);
      return {original, replacement, extra, privateOnly, misleading};
    }, {typeID, rows, gallery, slug, label});
    const {original, replacement, extra, privateOnly, misleading} = versions;
    assert.equal(original.file_id, replacement.file_id);
    assert.notEqual(original.version_id, replacement.version_id);

    await page.reload();
    const schema = async () => {
      await openTypeFields(page, label);
    };
    const group = (within, name) => within.getByRole("group", {name, exact:true});
    const photos = group(page, "Section photos");
    const tab = (row, name) => row.getByRole("tab", {name, exact:true}).click();
    // Rows start closed: open the repeater, then its gallery sub-field.
    const openPhotos = async () => {
      await schema();
      await group(page, "Photo section").getByRole("button", {name:/^Photo section/}).click();
      await photos.getByRole("button", {name:/^Section photos/}).click();
    };
    await openPhotos();
    await tab(photos, "Validation");
    assert.equal(await field(photos, "Minimum images").inputValue(), "1");
    assert.equal(await field(photos, "Maximum images").inputValue(), "2");
    await tab(photos, "Presentation");
    assert.equal(await field(photos, "Public in themes").isChecked(), false);
    await field(photos, "Public in themes").check();
    await button(page, "Add field").first().click();
    await field(group(page, "New field"), "Field name").fill("private_photos");
    const privateGallery = group(page, "private_photos");
    // The storage kind and reference editor sit under Advanced in the General tab.
    await privateGallery.getByText("Stored as", {exact:true}).click();
    await field(privateGallery, "Kind").selectOption("reference");
    await field(privateGallery, "Reference editor").selectOption({label:"Ordered image gallery"});
    await tab(privateGallery, "Validation");
    await field(privateGallery, "Maximum images").fill("1");
    await tab(privateGallery, "Presentation");
    assert.equal(await field(privateGallery, "Public in themes").isChecked(), false);
    const responseFor = (within, method, path) => within.waitForResponse(response =>
      response.request().method() === method && new URL(response.url()).pathname === path);
    const savingSchema = responseFor(page, "PUT", `/api/v1/types/${typeID}`);
    await button(page, "Save schema").click();
    const configured = await savingSchema;
    assert.equal(configured.status(), 200);
    const fields = (await configured.json()).definition.fields;
    const privateField = fields.find(item => item.key === "private_photos");
    assert.equal(fields.find(item => item.id === gallery).public, true);
    assert.equal(privateField.reference_editor, "image");
    assert.equal(privateField.reference_list, true);
    assert.equal(privateField.max_rows, 1);
    assert.ok(!privateField.public);

    const editorContext = await browser.newContext({locale: "en-US"});
    editorContext.setDefaultTimeout(9000);
    const editor = await editorContext.newPage();
    await signIn(editor, admin, "browser-gallery-editor", password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    const list = number => group(group(editor, `Photo section · Row ${number}`), "Section photos");
    const add = name => `Add image to ${name}`;
    // Gallery fields add images in the media picker, titled by the add action.
    const dialog = title => editor.getByRole("dialog", {name:title});
    const search = async title => {
      await dialog(title).getByLabel("Search media", {exact:true}).fill(slug);
      await dialog(title).getByRole("button", {name:"Search", exact:true}).click();
    };
    const option = (title, version) => dialog(title).getByRole("button", {name:version.name, exact:true});
    for (const number of [1, 2]) {
      await button(editor, "Add Photo section row").click();
      await visible(list(number).getByText("Section photos needs at least 1 image.", {exact:true}));
      await button(list(number), add("Section photos")).click();
      await search(add("Section photos"));
      // The original and its replacement share the file name: both versions are offered.
      await visible(option(add("Section photos"), original).first());
      assert.equal(await option(add("Section photos"), original).count(), 2);
      assert.equal(await option(add("Section photos"), misleading).count(), 0);
      assert.equal(await option(add("Section photos"), privateOnly).count(), 0);
      await pickVersions(editor, add("Section photos"), [number === 1 ? original : replacement], "Add to gallery");
      assert.equal(await button(list(number), "Remove Section photos image 1").isDisabled(), true);
    }
    await button(list(1), add("Section photos")).click();
    await search(add("Section photos"));
    // The gallery already holds the original, so exactly one same-named tile is unavailable.
    await visible(option(add("Section photos"), original).first());
    assert.equal(await dialog(add("Section photos")).getByRole("button", {name:original.name, exact:true, disabled:true}).count(), 1);
    await pickVersions(editor, add("Section photos"), [replacement], "Add to gallery");
    assert.equal(await button(list(1), add("Section photos")).count(), 0);
    await button(editor, add("private_photos")).click();
    await search(add("private_photos"));
    await pickMedia(editor, add("private_photos"), [extra.name], "Add to gallery");

    const create = responseFor(editor, "POST", "/api/v1/content");
    await button(editor, "Create draft").click();
    const created = await create;
    assert.equal(created.status(), 201);
    const draft = await created.json();
    const contentPath = `/api/v1/content/${draft.content_id}`;
    const ordered = values => values.filter(value => value.field_id === rows).sort((a, b) => (a.ordinal ?? 0) - (b.ordinal ?? 0))
      .map(parent => values.filter(value => value.field_id === gallery && value.parent_value_id === parent.value_id)
        .sort((a, b) => (a.ordinal ?? 0) - (b.ordinal ?? 0)));
    const ids = items => items.map(value => [value.value_id, value.parent_value_id, value.reference_value]);
    const before = ordered(draft.values);
    assert.deepEqual(before.map(items => items.map(value => value.reference_value)),
      [[original.version_id, replacement.version_id], [replacement.version_id]]);
    assert.equal(draft.values.find(value => value.field_id === privateField.id).reference_value, extra.version_id);

    const path = version => `/_media/gallery/${draft.content_id}/${version.version_id}.jpg`;
    const reader = await workspace.newPage();
    await reader.goto(publicSite.href);
    const readImage = version => reader.evaluate(async path => {
      const response = await fetch(path, {cache:"no-store"});
      return {status:response.status, type:response.headers.get("content-type")};
    }, path(version));
    assert.equal((await readImage(original)).status, 404);
    await openMenuEntry(page, "All articles");
    const openDraft = within => chooseArticle(within, title);
    await openDraft(page);
    await field(page, "Path").fill(`/en/${slug}`);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));
    assert.deepEqual(await readImage(original), {status:200, type:"image/jpeg"});
    assert.equal((await readImage(replacement)).status, 404);
    assert.equal((await readImage(extra)).status, 404);

    const retract = await page.evaluate(async id => (await fetch(`/api/v1/media/versions/${id}/editorial`, {
      method:"PUT", headers:{"Content-Type":"application/json"}, body:'{"editorial":false}',
    })).status, original.version_id);
    assert.equal(retract, 200);
    await editor.reload();
    await openDraft(editor);
    await visible(list(1).getByText(/^Unavailable version /));
    const saveDraft = async () => {
      const pending = responseFor(editor, "PUT", contentPath);
      await button(editor, "Save draft").click();
      const saved = await pending;
      assert.equal(saved.status(), 200);
      await visible(editor.getByText("Draft saved.", {exact:true}));
      return saved.json();
    };
    await button(list(1), "Move Section photos image 1 down").click();
    const reordered = ordered((await saveDraft()).values);
    assert.deepEqual(reordered.map(ids), [ids(before[0]).reverse(), ids(before[1])]);
    const replace = group(list(1), "Section photos image 1");
    await button(replace, "Replace image").click();
    await search("Section photos image 1");
    // The retracted original is gone; the one tile left with the file name is the replacement.
    await visible(option("Section photos image 1", replacement));
    assert.equal(await option("Section photos image 1", original).count(), 1);
    await pickMedia(editor, "Section photos image 1", [extra.name], "Use this image");
    const updated = ordered((await saveDraft()).values);
    assert.deepEqual(ids(updated[0]), [[reordered[0][0].value_id, reordered[0][0].parent_value_id, extra.version_id], ids(before[0])[0]]);
    assert.deepEqual(ids(updated[1]), ids(before[1]));
    await button(list(1), "Remove Section photos image 2").click();
    const removed = ordered((await saveDraft()).values);
    assert.deepEqual(removed.map(ids), [[ids(updated[0])[0]], ids(before[1])]);
    assert.equal((await readImage(original)).status, 200);
    assert.equal((await readImage(extra)).status, 404);
    await openPhotos();
    await tab(photos, "Presentation");
    await field(photos, "Public in themes").uncheck();
    await button(page, "Save schema").click();
    await visible(page.getByText("Schema updated.", {exact:true}));
    assert.equal((await readImage(original)).status, 404);
  } finally { await browser.close(); }
});

test("media version pickers preserve immutable selections and editorial access", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    await signIn(page, admin, "browser-admin", password);
    await authorMediaReferences(page, browser, admin, password, `media-${randomUUID().slice(0, 8)}`);
  } finally { await browser.close(); }
});

test("featured images follow revision and public rendition approval", {timeout: 90000}, async () => {
  const {admin, publicSite, previewSite, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    const editors = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    editors.setDefaultTimeout(9000);
    const page = await workspace.newPage(), editor = await editors.newPage(), reader = await workspace.newPage();
    const slug = `cover-${randomUUID().slice(0, 8)}`, title = `Featured image ${slug}`, route = `/en/${slug}`;
    const filename = `${slug}.png`;
    await openEditorialSession(page, admin, "browser-admin", password);
    await openMenuEntry(page, "Media");
    const png = await page.evaluate(() => {
      const canvas = document.createElement("canvas");
      canvas.width = 16;
      canvas.height = 12;
      const context = canvas.getContext("2d");
      context.fillStyle = "#2863a9";
      context.fillRect(0, 0, canvas.width, canvas.height);
      return canvas.toDataURL("image/png").split(",")[1];
    });
    await button(page, "Add new media file").click();
    const uploaded = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/media/files");
    await field(page, "New file").setInputFiles({name: filename, mimeType: "image/png", buffer: Buffer.from(png, "base64")});
    const receipt = await uploaded;
    assert.equal(receipt.status(), 201);
    const version = await receipt.json();
    await openMediaVersions(page, filename);
    const mediaRow = page.getByRole("dialog").getByRole("listitem").filter({has:page.getByText(version.version_id, {exact:true})});
    await button(mediaRow, "Prepare public featured image").click();
    await visible(button(mediaRow, "Revoke public featured image"));
    await visible(mediaRow.getByText("Operator only", {exact:true}));
    await button(mediaRow, "Share with editors").click();
    await visible(mediaRow.getByText("Shared with editors", {exact:true}));

    const picker = editor.getByRole("group", {name:"Featured image", exact:true});
    // The Featured image box picks through the media picker dialog.
    const choose = async () => {
      await button(picker, "Set featured image").click();
      const dialog = editor.getByRole("dialog", {name:"Featured image", exact:true});
      await dialog.getByLabel("Search media", {exact:true}).fill(filename);
      await button(dialog, "Search").click();
      await button(dialog, filename).click();
      await button(dialog, "Set featured image").click();
      await dialog.waitFor({state:"detached"});
    };
    // A writer has no media capability, so retracting the image from editors makes it unavailable.
    await openEditorialSession(editor, admin, "browser-writer", password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label: "Book"});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    await choose();
    const created = editor.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/content");
    await button(editor, "Create draft").click();
    const response = await created;
    assert.equal(response.status(), 201);
    const draft = await response.json();
    assert.equal(draft.featured_image_version_id, version.version_id);
    await visible(editor.getByText("Draft created.", {exact:true}));
    const contentPath = `/api/v1/content/${draft.content_id}`;
    const publicImage = `/_media/featured/${draft.content_id}/${version.version_id}.jpg`;
    const imageURL = new URL(publicImage, publicSite);
    const liveURL = new URL(route, publicSite);
    const fetchRendition = async expected => {
      const response = await reader.goto(imageURL.href);
      assert.equal(response.status(), expected);
      if (expected === 200) assert.match(response.headers()["content-type"], /^image\/jpeg\b/);
    };
    await fetchRendition(404);
    const preview = previewSite && await editors.newPage();
    let privateImageURL;
    if (preview) {
      await button(editor, "Create preview link").click();
      const previewLink = editor.getByRole("link", {name: /Open preview/});
      await visible(previewLink);
      try {
        const address = new URL(await previewLink.getAttribute("href"));
        assert.equal(address.origin, previewSite.origin);
        const response = await preview.goto(address.href);
        assert.equal(response.status(), 200);
        const featured = preview.locator(`img[src$="/featured/${version.version_id}.jpg"]`);
        await visible(featured);
        const source = await featured.getAttribute("src");
        assert.ok(source.startsWith("/preview/"));
        privateImageURL = new URL(source, address);
        assert.equal(privateImageURL.origin, previewSite.origin);
        await featured.evaluate(image => image.decode());
        assert.equal((await preview.goto(new URL(privateImageURL.pathname, publicSite).href)).status(), 404);
      } catch {
        throw new Error("The pinned cover did not render on the private preview origin before publication.");
      }
    }

    await editor.getByText("Translations", {exact:true}).click();
    await button(editor, "Create translation").click();
    await field(editor, "Locale").fill("uk");
    await field(editor, "Title").fill(`Translation ${slug}`);
    await field(editor, "Slug").fill(slug);
    await choose();
    const translated = editor.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === contentPath + "/translations");
    await button(editor, "Create draft").click();
    const translation = await translated;
    assert.equal(translation.status(), 201);
    assert.equal((await translation.json()).featured_image_version_id, version.version_id);
    await visible(editor.getByText("Translation draft created.", {exact:true}));

    await button(mediaRow, "Retract from editors").click();
    await visible(mediaRow.getByText("Operator only", {exact:true}));
    await editor.reload();
    await chooseArticle(editor, title);
    await visible(picker.getByText(/Image unavailable/));
    await visible(picker.getByText(version.version_id, {exact:true}));
    const saveEditor = async () => {
      const saved = editor.waitForResponse(response => response.request().method() === "PUT" &&
        new URL(response.url()).pathname === contentPath);
      await button(editor, "Save draft").click();
      const response = await saved;
      assert.equal(response.status(), 200);
      await visible(editor.getByText("Draft saved.", {exact:true}));
      return {sent:response.request().postDataJSON(), saved:await response.json()};
    };
    const revisedTitle = `${title} revised`;
    await field(editor, "Title").fill(revisedTitle);
    const preserved = await saveEditor();
    assert.equal(Object.hasOwn(preserved.sent, "featured_image_version_id"), false);
    assert.equal(preserved.saved.featured_image_version_id, version.version_id);

    const openPublishedArticle = async () => {
      // Other sessions can create revisions while this workspace is on Media, where the
      // attachment details dialog is modal.
      await closeMediaDetails(page);
      await openMenuEntry(page, "All articles");
      await chooseArticle(page, revisedTitle);
    };
    await openPublishedArticle();
    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));
    await fetchRendition(200);
    assert.equal((await reader.goto(liveURL.href)).status(), 200);
    const cover = reader.locator(`img[src="${publicImage}"], img[src="${imageURL.href}"]`);
    await visible(cover);
    await cover.evaluate(image => image.decode());

    await openMediaVersions(page, filename);
    await button(mediaRow, "Revoke public featured image").click();
    await visible(button(mediaRow, "Prepare public featured image"));
    await fetchRendition(404);
    if (preview) {
      try {
        assert.equal((await preview.goto(privateImageURL.href)).status(), 404);
      } catch {
        throw new Error("The revoked rendition stayed available on the private preview origin.");
      }
    }
    assert.equal((await reader.goto(liveURL.href)).status(), 200);
    assert.equal(await cover.count(), 0);
    await button(mediaRow, "Prepare public featured image").click();
    await visible(button(mediaRow, "Revoke public featured image"));
    await fetchRendition(200);

    await editor.reload();
    await chooseArticle(editor, revisedTitle);
    await button(picker, "Remove featured image").click();
    const cleared = await saveEditor();
    assert.equal(cleared.sent.featured_image_version_id, null);
    assert.equal(cleared.saved.featured_image_version_id ?? null, null);
    await fetchRendition(200);
    await field(editor, "Compare with saved draft").selectOption(String(draft.draft_revision));
    await visible(editor.getByText("Selected featured image", {exact:true}));
    await visible(editor.locator("dd").filter({hasText:/Image unavailable/}).filter({hasText:version.version_id}));

    await openPublishedArticle();
    page.once("dialog", dialog => void dialog.accept());
    await button(page, "Withdraw").click();
    await visible(page.getByText("Publication withdrawn.", {exact:true}));
    await fetchRendition(404);
    assert.equal((await reader.goto(liveURL.href)).status(), 404);
  } finally { await browser.close(); }
});

test("inline images use scoped preview and independent public approval", {timeout: 90000}, async () => {
  const {admin, publicSite, previewSite, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    const editors = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    editors.setDefaultTimeout(9000);
    const operator = await workspace.newPage(), editor = await editors.newPage(), reader = await workspace.newPage();
    const slug = `inline-${randomUUID().slice(0, 8)}`, title = `Inline image ${slug}`, route = `/en/${slug}`;
    await signIn(operator, admin, "browser-admin", password);
    await openMenuEntry(operator, "Media");
    const upload = async (suffix, color) => {
      const png = await operator.evaluate(color => {
        const canvas = document.createElement("canvas");
        canvas.width = 16;
        canvas.height = 12;
        const context = canvas.getContext("2d");
        context.fillStyle = color;
        context.fillRect(0, 0, canvas.width, canvas.height);
        return canvas.toDataURL("image/png").split(",")[1];
      }, color);
      if (!await field(operator, "New file").count()) await button(operator, "Add new media file").click();
      const uploaded = operator.waitForResponse(response => response.request().method() === "POST" &&
        new URL(response.url()).pathname === "/api/v1/media/files");
      await field(operator, "New file").setInputFiles({
        name: `${slug}-${suffix}.png`, mimeType: "image/png", buffer: Buffer.from(png, "base64"),
      });
      const response = await uploaded;
      assert.equal(response.status(), 201);
      const version = await response.json();
      await openMediaVersions(operator, version.name);
      await button(mediaRow(version), "Share with editors").click();
      await visible(mediaRow(version).getByText("Shared with editors", {exact:true}));
      await closeMediaDetails(operator);
      return version;
    };
    const mediaRow = version => operator.getByRole("dialog").getByRole("listitem").filter({has:operator.getByText(version.version_id, {exact:true})});
    const original = await upload("original", "#2863a9"), approved = await upload("replacement", "#15803d");
    await openMediaVersions(operator, approved.name);
    const row = mediaRow(approved);
    await button(row, "Prepare public featured image").click();
    await visible(button(row, "Revoke public featured image"));
    await visible(button(row, "Prepare public inline image"));
    await button(row, "Prepare public inline image").click();
    await visible(button(row, "Revoke public inline image"));
    await visible(button(row, "Revoke public featured image"));
    await closeMediaDetails(operator);

    await signIn(editor, admin, "browser-editor", password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Book"});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    await insertBodyBlock(editor, "Add paragraph");
    await structuredBody(editor);
    await paragraphText(editor).fill("Field report");
    await insertBodyBlock(editor, "Add image");
    const imageSettings = editor.getByRole("group", {name:"Image settings", exact:true});
    // "Add image" opens the media picker, which inserts an image block with the library texts.
    const pickMedia = async version => {
      const dialog = editor.getByRole("dialog", {name:"Add media", exact:true});
      await dialog.getByLabel("Search media", {exact:true}).fill(version.name);
      await button(dialog, "Search").click();
      await button(dialog, version.name).click();
      await button(dialog, "Insert into article").click();
      await dialog.waitFor({state:"detached"});
    };
    const replaceImage = async version => {
      await button(imageSettings, "Replace image").click();
      const dialog = editor.getByRole("dialog", {name:"Replace image", exact:true});
      await dialog.getByLabel("Search media", {exact:true}).fill(version.name);
      await button(dialog, "Search").click();
      await button(dialog, version.name).click();
      await button(dialog, "Use this image").click();
      await dialog.waitFor({state:"detached"});
    };
    await pickMedia(original);
    const needsInlineApproval = editor.getByText("An administrator can prepare this version in Media to show it in previews and published articles.", {exact:true});
    await visible(needsInlineApproval);
    const alt = "Alt <text> & image", caption = "Caption <script> plain text";
    await field(editor, "Alt text").fill(alt);
    await field(editor, "Caption").fill(caption);
    await replaceImage(approved);
    await needsInlineApproval.waitFor({state:"hidden"});
    await moveBlock(editor, 2, "up");
    await insertBodyBlock(editor, "Add image");
    await pickMedia(original);
    await removeBlock(editor.locator(".ps-block").last());
    assert.equal(await editor.locator('.ps-block[data-block-type="core.image"]').count(), 1);

    const created = editor.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/content");
    await button(editor, "Create draft").click();
    const createdResponse = await created;
    assert.equal(createdResponse.status(), 201);
    const draft = await createdResponse.json();
    assert.deepEqual(draft.body.blocks.map(block => block.type), ["core.image", "core.paragraph"]);
    assert.deepEqual(draft.body.blocks[0].attrs, {version_id: approved.version_id, alt, caption});
    await visible(editor.getByText("Draft created.", {exact:true}));
    const inlinePath = `/_media/inline/${draft.content_id}/${approved.version_id}.jpg`;
    const featuredPath = `/_media/featured/${draft.content_id}/${approved.version_id}.jpg`;
    const imageURL = new URL(inlinePath, publicSite), liveURL = new URL(route, publicSite);
    assert.equal((await reader.goto(imageURL.href)).status(), 404);

    let privateImageURL;
    const preview = previewSite && await editors.newPage();
    if (preview) {
      await button(editor, "Create preview link").click();
      const link = editor.getByRole("link", {name:/Open preview/});
      await visible(link);
      try {
        const address = new URL(await link.getAttribute("href"));
        assert.equal(address.origin, previewSite.origin);
        assert.equal((await preview.goto(address.href)).status(), 200);
        const image = preview.getByRole("img", {name:alt, exact:true});
        await visible(image);
        const source = await image.getAttribute("src");
        assert.ok(source.startsWith("/preview/") && source.endsWith(`/inline/${approved.version_id}.jpg`));
        privateImageURL = new URL(source, address);
        await image.evaluate(image => image.decode());
        await visible(preview.locator("figcaption").filter({hasText:caption}));
        assert.equal((await preview.goto(new URL(privateImageURL.pathname, publicSite).href)).status(), 404);
      } catch {
        throw new Error("The pinned inline image did not render on the private preview origin.");
      }
    }

    await openMenuEntry(operator, "All articles");
    await chooseArticle(operator, title);
    await field(operator, "Path").fill(route);
    await button(operator, "Publish").click();
    await visible(operator.getByText("Publication updated.", {exact:true}));
    assert.equal((await reader.goto(new URL(featuredPath, publicSite).href)).status(), 404);
    const jpg = await reader.goto(imageURL.href);
    assert.equal(jpg.status(), 200);
    assert.match(jpg.headers()["content-type"], /^image\/jpeg\b/);
    assert.equal((await reader.goto(liveURL.href)).status(), 200);
    const liveImage = reader.getByRole("img", {name:alt, exact:true});
    await visible(liveImage);
    await liveImage.evaluate(image => image.decode());
    await visible(reader.locator("figcaption").filter({hasText:caption}));
    await openMediaVersions(operator, approved.name);
    await button(row, "Revoke public inline image").click();
    await visible(button(row, "Prepare public inline image"));
    await visible(button(row, "Revoke public featured image"));
    assert.equal((await reader.goto(imageURL.href)).status(), 404);
    assert.equal((await reader.goto(liveURL.href)).status(), 200);
    assert.equal(await liveImage.count(), 0);
    if (preview) {
      try {
        assert.equal((await preview.goto(privateImageURL.href)).status(), 404);
      } catch {
        throw new Error("The revoked inline rendition stayed available on the private preview origin.");
      }
    }
  } finally { await browser.close(); }
});

test("visual edits preserve an image block with extension data until it is removed", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const editor = await workspace.newPage();
    const articleID = "019ac000-0000-7000-8000-000000000081";
    const blockID = "019ac000-0000-7000-8000-000000000083";
    const path = `/api/v1/content/${articleID}`;
    const title = "Field guide illustrations";
    const revised = `${title} updated`;
    await openEditorialSession(editor, admin, "browser-editor", password);
    await chooseArticle(editor, title);
    const blocks = editor.locator(".ps-block");
    const opaque = blocks.filter({has:editor.getByText("core.image", {exact:true})});
    await visible(opaque.getByText("Extension data is preserved. Use Edit JSON to inspect it.", {exact:true}));
    assert.equal(await editor.getByRole("group", {name:"Inline image", exact:true}).count(), 0);
    assert.equal(await field(editor, "Alt text").count(), 0);
    await structuredBody(editor);
    assert.equal(await paragraphText(editor).textContent(), "Original paragraph");
    await field(editor, "Title").fill(revised);
    await structuredBody(editor);
    await paragraphText(editor).fill("Updated in the visual editor");
    await moveBlock(editor, 1, "down");
    // The moved block stays selected, so its toolbar repeats the type name: check the block itself.
    assert.equal(await blocks.count(), 2);
    assert.equal(await blocks.last().getAttribute("data-block-type"), "core.image");

    const save = async () => {
      const saved = editor.waitForResponse(response => response.request().method() === "PUT" && new URL(response.url()).pathname === path);
      await button(editor, "Save draft").click();
      const response = await saved;
      assert.equal(response.status(), 200);
      await visible(editor.getByText("Draft saved.", {exact:true}));
      return response;
    };
    const retained = await save();
    for (const data of [retained.request().postData(), await retained.text()]) {
      assert.match(data, /"sequence"\s*:\s*9007199254740993\b/);
      assert.match(data, /"decimal"\s*:\s*1e-350\b/);
    }
    const saved = await retained.json();
    assert.equal(saved.title, revised);
    assert.deepEqual(saved.body.blocks.map(block => block.type), ["core.paragraph", "core.image"]);
    assert.equal(saved.body.blocks[0].attrs.text, "Updated in the visual editor");
    assert.equal(saved.body.blocks[1].id, blockID);
    assert.equal(saved.body.blocks[1].extension_mode, "opaque");

    await editor.reload();
    await visible(button(editor, "Sign out"));
    await chooseArticle(editor, revised);
    await visible(opaque);
    await structuredBody(editor);
    assert.equal(await paragraphText(editor).textContent(), "Updated in the visual editor");
    assert.equal(await editor.getByRole("group", {name:"Inline image", exact:true}).count(), 0);
    await removeBlock(opaque);
    await opaque.waitFor({state:"hidden"});
    const removed = await (await save()).json();
    assert.deepEqual(removed.body.blocks, saved.body.blocks.slice(0, 1));
  } finally { await browser.close(); }
});

test("resource summary publishes and follows the live resource title", {timeout: 90000}, async () => {
  const {admin, publicSite, previewSite, password, browser} = await openBrowserFixture();
  try {
    assert.ok(previewSite, "The fixture must provide a dedicated preview origin.");
    const workspace = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    const page = await workspace.newPage();
    const reader = await workspace.newPage();
    const preview = await workspace.newPage();
    const tag = randomUUID().slice(0, 8);
    const target = {title:`Survey guide ${tag}`, slug:`summary-guide-${tag}`, type:"Resource"};
    const source = {title:`Survey collection ${tag}`, slug:`summary-collection-${tag}`, type:"Book"};
    const publicURL = article => new URL(`/en/${article.slug}`, publicSite).href;
    const link = (view, title) => view.getByRole("link", {name:title, exact:true});

    async function draft(article) {
      await button(page, "New article").click();
      await field(page, "Content type").selectOption({label:article.type});
      await field(page, "Title").fill(article.title);
      await field(page, "Slug").fill(article.slug);
      await button(page, "Create draft").click();
      await visible(page.getByText("Draft created.", {exact:true}));
    }
    async function publish(article) {
      await field(page, "Path").fill(new URL(publicURL(article)).pathname);
      await button(page, "Publish").click();
      await visible(page.getByText("Publication updated.", {exact:true}));
    }

    await openEditorialSession(page, admin, "browser-admin", password);
    await draft(target);
    await publish(target);
    await draft(source);
    await insertBodyBlock(page, "Add resource summary");
    const picker = page.getByRole("group", {name:"Resource", exact:true});
    await field(picker, "Search articles").fill(`guide ${tag}`);
    const matches = page.waitForResponse(response => {
      const url = new URL(response.url());
      return url.pathname === "/api/v1/content" && url.searchParams.get("q") === `guide ${tag}`;
    });
    await button(picker, "Search").click();
    const response = await matches;
    assert.equal(response.status(), 200);
    const filters = new URL(response.url()).searchParams;
    assert.equal(filters.get("type_key"), "resource");
    assert.equal(filters.get("locale"), "en");
    await button(picker, `Select ${target.title} (en)`).click();
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));

    await button(page, "Create preview link").click();
    const previewLink = page.getByRole("link", {name:/Open preview/});
    await visible(previewLink);
    try {
      const address = new URL(await previewLink.getAttribute("href"));
      assert.equal(address.origin, previewSite.origin);
      assert.equal((await preview.goto(address.href))?.status(), 200);
      const summaryLink = link(preview, target.title);
      assert.equal(await summaryLink.getAttribute("href"), publicURL(target));
      await summaryLink.click();
      assert.equal(preview.url(), publicURL(target));
      await visible(preview.getByRole("heading", {name:target.title, exact:true}));
    } catch {
      throw new Error("The source preview did not link to the live resource on the public origin.");
    }

    await publish(source);
    assert.equal((await reader.goto(publicURL(source)))?.status(), 200);
    await link(reader, target.title).click();
    assert.equal(reader.url(), publicURL(target));
    await visible(reader.getByRole("heading", {name:target.title, exact:true}));
    assert.equal((await reader.goto(publicURL(source)))?.status(), 200);

    await chooseArticle(page, target.title);
    const revised = `Revised survey guide ${tag}`;
    await field(page, "Title").fill(revised);
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    assert.equal((await reader.reload())?.status(), 200);
    await visible(link(reader, target.title));

    await publish(target);
    assert.equal((await reader.reload())?.status(), 200);
    await visible(link(reader, revised));
    assert.equal(await link(reader, target.title).count(), 0);
    await link(reader, revised).click();
    assert.equal(reader.url(), publicURL(target));
    await visible(reader.getByRole("heading", {name:revised, exact:true}));
  } finally { await browser.close(); }
});

test("resource summary authoring retains opaque blocks and stable IDs [mocked]", {timeout: 30000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome", args:["--no-proxy-server"]});
  try {
    const page = await browser.newPage({locale: "en-US"});
    const desk = "http://resource-summary.localhost";
    page.setDefaultTimeout(5000);
    const type = {site_id:randomUUID(), type_id:randomUUID(), namespace:"library", key:"resource", label:"Resource"};
    const article = {content_id:randomUUID(), type_id:type.type_id, locale:"en", title:"Summary host",
      slug:"summary-host", version:1, draft_revision:1, schema_version:1, values:[]};
    const resource = {content_id:randomUUID(), type_id:type.type_id, locale:"en", title:"Survey guide"};
    const summaryType = "library.resource-summary";
    const malformed = {id:randomUUID(), type:summaryType, version:1, attrs:{content_id:resource.content_id, sequence:"exact-integer"}};
    const future = {id:randomUUID(), type:summaryType, version:2, attrs:{content_id:resource.content_id}, children:[]};
    const paragraph = {id:randomUUID(), type:"core.paragraph", version:1, attrs:{text:"Original paragraph"}};
    const body = {format:"pressprout.blocks", version:1, blocks:[paragraph, malformed, future]};
    const articlePath = `/api/v1/content/${article.content_id}`;
    const address = `${desk}/admin/`;
    let stored = JSON.stringify({...article, body}).replace('"exact-integer"', "9007199254740993");
    const writes = [];
    const browseCursor = randomUUID();
    let summaryAvailable = true;
    await page.route(`${desk}/**`, async route => {
      const url = new URL(route.request().url());
      if (await fulfillAdminAsset(route, url.pathname)) return;
      if (url.pathname === articlePath) {
        if (route.request().method() === "PUT") {
          const raw = route.request().postData();
          writes.push(raw);
          const {content_id, type_id, locale, schema_version} = article;
          const metadata = {content_id, type_id, locale, schema_version, version:writes.length+1, draft_revision:writes.length+1};
          stored = JSON.stringify(metadata).slice(0,-1) + "," + raw.slice(1);
        }
        return route.fulfill({contentType:"application/json", body:stored});
      }
      const endpoints = {
        "/api/v1/session":{username:"resource-editor", role:"editor", public_origin:"http://public.localhost", capabilities:["content"]},
        "/api/v1/types":{items:[type]},
        [`/api/v1/types/${type.type_id}`]:{version:1, definition:{...type, fields:[]}},
        [`/api/v1/types/${type.type_id}/schema`]:{definition:{...type, fields:[]}, version:1},
        "/api/v1/layouts":{layouts:[]},
        "/api/v1/content/summaries":{items:summaryAvailable ? [resource] : []},
        "/api/v1/content":url.searchParams.get("type_key") === "resource" && url.searchParams.get("locale") === "en"
          ? url.searchParams.has("q") || url.searchParams.has("after") ? {items:[resource]} : {items:[], next:browseCursor}
          : {items:[article]},
      };
      return route.fulfill({json:endpoints[url.pathname] ?? {items:[]}});
    });
    await page.goto(address);
    const openArticle = () => page.getByRole("link", {name:"Summary host", exact:true}).click();
    await openArticle();
    const blocks = page.locator(".ps-block");
    await visible(blocks.nth(2).getByText("Extension data is preserved. Use Edit JSON to inspect it.", {exact:true}));
    assert.equal(await page.getByRole("group", {name:"Resource", exact:true}).count(), 0);
    await structuredBody(page);
    await paragraphText(page).fill("Edited paragraph");
    await insertBodyBlock(page, "Add resource summary");
    const picker = page.getByRole("group", {name:"Resource", exact:true});
    const search = field(picker, "Search articles");
    await button(page, "Save draft").click();
    assert.equal(await search.evaluate(input => input.validationMessage), "Choose a resource or remove this summary block.");
    assert.equal(writes.length, 0);
    const pickerQuery = async (trigger, expected) => {
      const request = page.waitForRequest(value => new URL(value.url()).pathname === "/api/v1/content");
      await trigger.click();
      assert.deepEqual(Object.fromEntries(new URL((await request).url()).searchParams),
        {limit:"20", type_key:"resource", locale:"en", ...expected});
    };
    await pickerQuery(button(picker, "Search"), {});
    await pickerQuery(button(picker, "More articles"), {after:browseCursor});
    await visible(button(picker, "Select Survey guide (en)"));
    await search.fill("survey");
    await pickerQuery(button(picker, "Search"), {q:"survey"});
    await button(picker, "Select Survey guide (en)").click();
    const label = field(page, "Custom link text (optional)");
    await label.fill("é".repeat(2049));
    await button(page, "Save draft").click();
    await visible(page.getByText("Resource summary link text must be at most 4096 UTF-8 bytes.", {exact:true}));
    assert.equal(writes.length, 0);
    await label.fill(" Survey <guide> ");
    await button(page, "Move block 4 up").click();
    await visible(blocks.nth(2).getByText("Resource summary", {exact:true}));
    const save = async () => {
      const response = page.waitForResponse(value => new URL(value.url()).pathname === articlePath && value.request().method() === "PUT");
      await button(page, "Save draft").click();
      assert.equal((await response).status(), 200);
      await visible(page.getByText("Draft saved.", {exact:true}));
      const raw = writes.at(-1);
      assert.match(raw, /"sequence":9007199254740993\b/);
      return JSON.parse(raw).body.blocks;
    };
    const saved = await save();
    assert.equal(saved[0].attrs.text, "Edited paragraph");
    assert.equal(saved[1].id, malformed.id);
    assert.deepEqual(saved[3], future);
    const authored = saved[2];
    assert.match(authored.id, /^[0-9a-f-]{36}$/);
    assert.deepEqual(authored, {id:authored.id, type:summaryType, version:1,
      attrs:{content_id:resource.content_id, label:" Survey <guide> "}});
    await reloadDesk(page);
    await openArticle();
    await visible(picker.getByText("Survey guide (en)", {exact:true}));
    summaryAvailable = false;
    await reloadDesk(page);
    await openArticle();
    await visible(picker.getByText(/Article unavailable/));
    await blocks.nth(2).focus();
    await label.fill("");
    const withoutLabel = await save();
    assert.deepEqual(withoutLabel[2], {...authored, attrs:{content_id:resource.content_id}});
    await removeBlock(blocks.nth(2));
    assert.equal((await save()).some(block => block.id === authored.id), false);
  } finally { await browser.close(); }
});

test("module block render timings reach the request diagnostics desk", {timeout: 60000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    const reader = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    await openEditorialSession(page, admin, "browser-admin", password);
    const api = path => new URL(`/api/v1${path}`, admin).href;
    const types = await page.request.get(api("/types?limit=100"));
    assert.equal(types.status(), 200);
    const resourceType = (await types.json()).items.find(type => type.key === "resource");
    assert.ok(resourceType);

    const suffix = randomUUID().slice(0, 8);
    const headers = {Origin:admin.origin};
    const block = (type, version, attrs) => ({id:randomUUID(), type, version, attrs});
    async function publish(slug, title, blocks) {
      const created = await page.request.post(api("/content"), {headers, data:{
        type_id:resourceType.type_id, locale:"en", slug, title,
        body:{format:"pressprout.blocks", version:1, blocks},
      }});
      assert.equal(created.status(), 201);
      const draft = await created.json();
      const path = `/en/${slug}`;
      const published = await page.request.post(api(`/content/${draft.content_id}/publication`), {
        headers:{...headers, "If-Match":`"${draft.version}"`},
        data:{path, revision:draft.draft_revision, visibility:"public"},
      });
      assert.equal(published.status(), 200);
      return {draft, url:new URL(path, publicSite).href};
    }

    const target = await publish(`timed-target-${suffix}`, `Timed resource ${suffix}`,
      [block("core.paragraph", 1, {text:"A resource for the renderer."})]);
    const blockType = "library.resource-summary";
    const targetReference = {content_id:target.draft.content_id};
    const source = await publish(`timed-source-${suffix}`, `Render timing ${suffix}`, [
      block(blockType, 1, {...targetReference, label:"Resource summary one"}),
      block(blockType, 1, {...targetReference, label:"Resource summary two"}),
      block(blockType, 1, {...targetReference, label:""}),
      block(blockType, 2, targetReference),
    ]);
    assert.equal((await reader.goto(source.url))?.status(), 200);
    await visible(reader.getByRole("link", {name:"Resource summary one", exact:true}));
    await visible(reader.getByRole("link", {name:"Resource summary two", exact:true}));

    // A core-only page can hit the cache. The source resolves its module
    // dependency on each render, so check the two decisions separately.
    assert.equal((await reader.request.get(target.url)).status(), 200);
    assert.equal((await reader.request.get(target.url)).status(), 200);
    const endpoint = await page.request.get(api("/diagnostics"));
    assert.equal(endpoint.status(), 200);
    const {items} = await endpoint.json();
    const hit = items.find(trace => trace.cache === "hit");
    assert.ok(hit);
    assert.equal(hit.block_render_calls, 0);
    assert.equal(hit.block_renders, undefined);
    const rendered = items.find(trace => trace.block_render_calls === 3);
    assert.ok(rendered);
    assert.equal(rendered.omitted_module_blocks, 2);
    assert.equal(rendered.ungrouped_block_render_calls, undefined);
    const [timing] = rendered.block_renders;
    assert.deepEqual(rendered.block_renders, [{
      module:"library.resource-tools", block:blockType, version:1,
      calls:3, failures:1, duration_us:timing.duration_us, max_duration_us:timing.max_duration_us,
    }]);
    assert.ok(timing.max_duration_us >= 0 && timing.duration_us >= timing.max_duration_us);

    const deskRequests = [];
    page.on("request", request => {
      const address = new URL(request.url());
      if (address.pathname.startsWith("/api/v1/diagnostics")) deskRequests.push(address.pathname + address.search);
    });
    const deskResponse = page.waitForResponse(response =>
      new URL(response.url()).pathname === "/api/v1/diagnostics" && new URL(response.url()).search === "?view=summary");
    await openMenuEntry(page, "Diagnostics");
    const deskSamples = await (await deskResponse).json();
    assert.equal(deskSamples.enabled, true);
    assert.deepEqual(Object.keys(deskSamples.items[0]).sort(), ["cache", "duration_us", "id", "method", "outcome", "started_at"]);
    const traces = page.locator(".ps-trace");
    const renderedTrace = traces.and(page.locator(`[data-trace-id="${rendered.id}"]`));
    await visible(renderedTrace.locator("summary"));
    assert.deepEqual(deskRequests, ["/api/v1/diagnostics?view=summary"]);
    await renderedTrace.locator("summary").click();
    await visible(renderedTrace.getByText("Module block render calls: 3.", {exact:true}));
    const table = renderedTrace.getByRole("table", {name:"Module block renders"});
    assert.deepEqual(await table.getByRole("cell").allTextContents(),
      ["library.resource-tools", blockType, "1", "3", "1", `${timing.duration_us} µs`, `${timing.max_duration_us} µs`]);
    const traceLink = renderedTrace.getByRole("link", {name:"Open trace JSON"});
    const tracePath = await traceLink.getAttribute("href");
    assert.equal(tracePath, `/api/v1/diagnostics/${rendered.id}`);
    const selected = await page.request.get(new URL(tracePath, admin).href);
    assert.equal(selected.status(), 200);
    assert.deepEqual(await selected.json(), rendered);
    const cachedTrace = traces.and(page.locator(`[data-trace-id="${hit.id}"]`));
    await cachedTrace.locator("summary").click();
    await visible(cachedTrace.getByRole("link", {name:"Open trace JSON"}));
    assert.equal(await cachedTrace.getByRole("table", {name:"Module block renders"}).count(), 0);
    assert.deepEqual(deskRequests, ["/api/v1/diagnostics?view=summary", tracePath, `/api/v1/diagnostics/${hit.id}`]);
    await openMenuEntry(page, "All articles");
    await chooseArticle(page, `Timed resource ${suffix}`);
    const traceRoute = `/api/v1/content/${target.draft.content_id}/diagnostics`;
    const explicitResponse = page.waitForResponse(response => new URL(response.url()).pathname === traceRoute);
    await openDisclosure(page, "Article tools");
    await button(page, "Trace live page").click();
    const explicit = await explicitResponse;
    assert.equal(explicit.status(), 200);
    const direct = await explicit.json();
    assert.equal(direct.method, "HEAD");
    assert.equal(direct.cache, "bypass_debug");
    assert.ok(direct.template_source);
    assert.ok(direct.template_lookup.candidates.length);
    assert.ok(direct.sql_calls > 0);
    await visible(page.getByRole("status").filter({hasText:"Live page trace captured."}));
    await visible(page.getByText("Template candidates in lookup order"));
    assert.equal(await page.getByRole("link", {name:"Open trace JSON"}).getAttribute("href"), `/api/v1/diagnostics/${direct.id}`);
  } finally { await browser.close(); }
});

test("module projection overrides author only changed, available fields [mocked]", {timeout: 30000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome", args:["--no-proxy-server"]});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5000);
    const desk = "http://module-overrides.localhost";
    const site = randomUUID();
    const resource = {site_id:site, type_id:randomUUID(), namespace:"library", key:"resource", label:"Resource"};
    const book = {site_id:site, type_id:randomUUID(), namespace:"library", key:"book", label:"Book"};
    const id = "sample.duration";
    const retired = "sample.retired";
    const label = "Estimated duration";
    let article = {content_id:randomUUID(), type_id:resource.type_id, locale:"en", title:"Survey guide", slug:"survey-guide",
      version:1, draft_revision:1, schema_version:1, values:[], body:{format:"pressprout.blocks", version:1, blocks:[]},
      module_overrides:{[id]:5, [retired]:7}};
    const articlePath = `/api/v1/content/${article.content_id}`;
    const writes = [];
    await page.route(`${desk}/**`, async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (await fulfillAdminAsset(route, path)) return;
      if (path === articlePath) {
        if (request.method() === "PUT") {
          const {module_overrides, ...changes} = request.postDataJSON();
          writes.push(module_overrides);
          const overrides = {...article.module_overrides};
          for (const [fieldID, value] of Object.entries(module_overrides ?? {})) {
            if (value === null) delete overrides[fieldID];
            else overrides[fieldID] = value;
          }
          article = {...article, ...changes, version:article.version + 1, draft_revision:article.draft_revision + 1, module_overrides:overrides};
        }
        return route.fulfill({json:article});
      }
      const endpoints = {
        "/api/v1/session":{username:"resource-editor", role:"editor", public_origin:"http://public.localhost", capabilities:["content"]},
        "/api/v1/types":{items:[resource, book]},
        [`/api/v1/types/${resource.type_id}`]:{version:1, definition:{...resource, fields:[]}},
        [`/api/v1/types/${book.type_id}`]:{version:1, definition:{...book, fields:[]}},
        "/api/v1/layouts":{layouts:[]},
        "/api/v1/content":{items:[article]},
        [`/api/v1/types/${resource.type_id}/module-fields`]:{items:[{id, label}]},
      };
      return route.fulfill({json:endpoints[path] ?? {items:[]}});
    });
    await page.goto(`${desk}/admin/`);
    await button(page, "New article").click();
    const duration = field(page, label);
    const type = field(page, "Content type");
    await type.selectOption({label:"Resource"});
    assert.equal(await duration.inputValue(), "");
    await duration.fill("11");
    await field(page, "Title").fill("Uncreated draft");
    await type.selectOption({label:"Book"});
    await duration.waitFor({state:"hidden"});
    await type.selectOption({label:"Resource"});
    assert.equal(await duration.inputValue(), "");
    page.on("dialog", dialog => dialog.accept());
    await chooseArticle(page, "Survey guide");
    assert.equal(await duration.inputValue(), "5");
    await field(page, "Title").fill("Revised survey guide");
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    assert.deepEqual(writes, [undefined]);
    await duration.fill("1000001");
    assert.equal(await duration.evaluate(input => input.validity.rangeOverflow), true);
    await duration.fill("9");
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    await duration.fill("");
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact:true}));
    assert.deepEqual(writes, [undefined, {[id]:9}, {[id]:null}]);
    assert.deepEqual(article.module_overrides, {[retired]:7});
  } finally { await browser.close(); }
});

test("module projection overrides follow localized public and preview revisions", {timeout: 90000}, async () => {
  const {admin, publicSite, previewSite, password, browser} = await openBrowserFixture();
  try {
    assert.ok(previewSite);
    const editorial = await browser.newContext({locale: "en-US"});
    const anonymous = await browser.newContext({locale: "en-US"});
    const page = await editorial.newPage();
    const reader = await anonymous.newPage();
    const preview = await anonymous.newPage();
    const title = "Довідник польових спостережень";
    const slug = `reading-time-${randomUUID().slice(0, 8)}`;
    const path = `/uk/${slug}`;
    const label = field(page, "Reading time (minutes)");
    const reading = view => view.locator(".reading-time");
    const notice = text => visible(page.getByText(text, {exact:true}));
    async function publish() {
      await field(page, "Path").fill(path);
      await button(page, "Publish").click();
      await notice("Publication updated.");
    }
    async function openPreview() {
      await button(page, "Create preview link").click();
      const link = page.getByRole("link", {name:/Open preview/});
      const address = new URL(await link.getAttribute("href"));
      assert.equal(address.origin, previewSite.origin);
      // Keep the credential-bearing URL out of assertion failures.
      try {
        assert.equal((await preview.goto(address.href))?.status(), 200);
      } catch {
        throw new Error("The grant did not open its revision on the preview origin.");
      }
    }
    async function readingIs(view, text) {
      await visible(reading(view).filter({hasText:text}));
      assert.equal(await reading(view).textContent(), text);
    }

    await signIn(page, admin, "browser-projection-publisher", password);
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Resource"});
    await field(page, "Locale").fill("uk");
    await field(page, "Title").fill(title);
    await field(page, "Slug").fill(slug);
    await insertBodyBlock(page, "Add paragraph");
    await structuredBody(page);
    await paragraphText(page).fill("Читайте довідник перед виходом на маршрут.");
    assert.equal(await label.inputValue(), "");
    await label.fill("21");
    const created = page.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/content" &&
      response.request().method() === "POST");
    await button(page, "Create draft").click();
    await notice("Draft created.");
    const initialRevision = await (await created).json();
    assert.deepEqual(initialRevision.module_overrides, {"library.reading-time":21});
    await publish();
    // The custom publisher can set the displayed estimate. Only the site
    // operator can run the module against the published text and get an audit ID.
    assert.equal(await page.getByText("Module actions", {exact:true}).count(), 0);
    const operator = await browser.newPage({locale:"en-US"});
    await openEditorialSession(operator, admin, "browser-admin", password);
    await chooseArticle(operator, title);
    await openDisclosure(operator, "Module actions");
    const actionURL = new URL("/api/v1/modules/actions/library.resource-tools.reading-time", admin).href;
    const [invocation] = await Promise.all([
      operator.waitForResponse(response => response.url() === actionURL && response.request().method() === "POST"),
      button(operator, "Reading time").click(),
    ]);
    assert.equal(invocation.status(), 200);
    const receipt = await invocation.json();
    assert.equal(receipt.content_id, initialRevision.content_id);
    assert.equal(receipt.revision, initialRevision.draft_revision);
    assert.deepEqual(receipt.data, {words:6, minutes:1});
    const result = operator.getByRole("region", {name:"Result"});
    await visible(result.getByText(receipt.audit_id, {exact:true}));
    assert.deepEqual(JSON.parse(await result.locator("pre").textContent()), receipt.data);
    await operator.close();
    assert.equal((await reader.goto(new URL(path, publicSite).href))?.status(), 200);
    await readingIs(reader, "21 хвилина читання");

    await label.fill("24");
    await button(page, "Save draft").click();
    await notice("Draft saved.");
    assert.equal((await reader.reload())?.status(), 200);
    await readingIs(reader, "21 хвилина читання");
    await openPreview();
    await readingIs(preview, "24 хвилини читання");
    await publish();
    assert.equal((await reader.reload())?.status(), 200);
    await readingIs(reader, "24 хвилини читання");

    const revisionResponse = await page.request.get(new URL(
      `/api/v1/content/${initialRevision.content_id}/revisions/${initialRevision.draft_revision}`, admin).href);
    assert.equal(revisionResponse.status(), 200);
    assert.deepEqual((await revisionResponse.json()).module_overrides, {"library.reading-time":21});
    await label.fill("");
    await button(page, "Save draft").click();
    await notice("Draft saved.");
    await publish();
    // The automatic result comes from processing the publication event.
    const fixture = process.env.PRESSPROUT_BROWSER_FIXTURE_CONTAINER ?? "";
    const siteID = process.env.PRESSPROUT_BROWSER_FIXTURE_SITE ?? "";
    assert.match(fixture, /^[0-9a-f]{64}$/, "The projection test requires the disposable Docker fixture.");
    assert.match(siteID, /^[0-9a-f-]{36}$/, "The disposable fixture must provide its site ID.");
    await promisify(execFile)("docker", ["exec", fixture, "/tmp/pressprout-browser", "--engine", "postgres",
      "--dsn-file", "/tmp/pressprout-browser.dsn", "worker", "--site-id", siteID, "--once"], {timeout:20000});
    assert.equal((await reader.reload())?.status(), 200);
    await readingIs(reader, "1 хвилина читання");
    try {
      assert.equal((await preview.reload())?.status(), 200);
    } catch {
      throw new Error("The original grant no longer opened its revision.");
    }
    await readingIs(preview, "24 хвилини читання");
  } finally { await browser.close(); }
});

test("private SEO focus follows a Ukrainian draft through publication", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const editor = await browser.newPage({locale:"en-US"});
    const publisher = await browser.newPage({locale:"en-US"});
    const reader = await browser.newPage({locale:"uk-UA"});
    for (const page of [editor, publisher, reader]) page.setDefaultTimeout(9_000);
    const slug = "library-" + randomUUID().slice(0, 8);
    const title = "Афіша " + slug;
    const route = "/uk/" + slug;
    const publicURL = new URL(route, publicSite).href;
    const phrase = "відкрита бібліотека", variant = "відкритої бібліотеки";
    const marker = "editorialneedle" + slug.slice(-8);
    const summary = "Запрошуємо до відкритої бібліотеки.";
    const responseFor = (page, path, method) => page.waitForResponse(response =>
      new URL(response.url()).pathname === path && response.request().method() === method);
    const selectArticle = (page, label) => chooseArticle(page, label);
    await openEditorialSession(editor, admin, "browser-editor", password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Resource"});
    await field(editor, "Locale").fill("uk");
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    await insertBodyBlock(editor, "Add paragraph");
    await structuredBody(editor);
    await paragraphText(editor).fill("Перша програма.");
    const creating = responseFor(editor, "/api/v1/content", "POST");
    await button(editor, "Create draft").click();
    const created = await creating;
    assert.equal(created.status(), 201);
    const original = await created.json();
    const articlePath = "/api/v1/content/" + original.content_id;
    await openEditorialSession(publisher, admin, "browser-publisher", password);
    const publish = async label => {
      await publisher.reload();
      await selectArticle(publisher, label);
      await field(publisher, "Path").fill(route);
      const sending = responseFor(publisher, articlePath + "/publication", "POST");
      await button(publisher, "Publish").click();
      assert.equal((await sending).status(), 200);
    };
    await publish(title);
    assert.equal((await reader.goto(publicURL)).status(), 200);
    const publicBefore = await reader.title();
    await editor.reload();
    await selectArticle(editor, title);
    await editor.getByText("SEO focus phrases", {exact:true}).click();
    const primary = editor.getByRole("group", {name:"Primary phrase", exact:true});
    const primaryInput = name => primary.getByRole("textbox", {name, exact:true});
    await primaryInput("Primary phrase").fill(phrase);
    await button(primary, "Add variant").click();
    await primaryInput("Variant 1").fill(variant);
    await button(primary, "Add variant").click();
    await primaryInput("Variant 2").fill(marker);
    const updatedTitle = "Відкрита бібліотека · " + slug;
    await field(editor, "Title").fill(updatedTitle);
    await structuredBody(editor);
    await paragraphText(editor).fill("ВІДКРИТА БІБЛІОТЕКА. Графік відкритої бібліотеки.");
    await insertBodyBlock(editor, "Add heading");
    await fillHeading(editor, "Послуги відкритої бібліотеки");
    await seoTab(editor);
    await field(editor, "Search description").fill(summary);
    await field(editor, "Interface language").selectOption("uk");
    const matches = editor.getByRole("region", {name:"Збіги ключових фраз"});
    for (const [area, count] of [["Назва статті","1"], ["Заголовок для пошуку (із назви статті)","1"],
      ["Власний опис для пошуку","1"], ["Заголовки розділів","1"], ["Текст статті","2"]]) {
      assert.equal(await matches.getByText(area, {exact:true}).locator("..").locator("dd").textContent(), count, area);
    }
    const saving = responseFor(editor, articlePath + "/seo-focus", "PUT");
    await button(editor, "Зберегти ключові фрази").click();
    assert.deepEqual(await (await saving).json(), {version:1, phrases:[phrase, variant, marker]});
    const stored = await editor.evaluate(async path => (await fetch(path)).json(), articlePath);
    assert.equal(stored.draft_revision, original.draft_revision);
    assert.equal(stored.title, title);
    assert.equal((await reader.reload()).status(), 200);
    assert.equal(await reader.title(), publicBefore);
    assert.ok(!(await reader.content()).includes(marker));
    const savingDraft = responseFor(editor, articlePath, "PUT");
    await field(editor, "Мова інтерфейсу").selectOption("en");
    await button(editor, "Save draft").click();
    assert.equal((await savingDraft).status(), 200);
    await reader.reload();
    assert.equal(await reader.title(), publicBefore);
    await publish(updatedTitle);
    assert.equal((await reader.reload()).status(), 200);
    assert.equal(await reader.locator("html").getAttribute("lang"), "uk");
    assert.equal(await reader.locator('meta[name="description"]').getAttribute("content"), summary);
    assert.ok(!(await reader.content()).includes(marker));
    const results = new URL("/_pressprout/uk/search", publicSite);
    results.searchParams.set("q", marker);
    assert.equal((await reader.goto(results.href)).status(), 200);
    assert.equal(await reader.locator("a").evaluateAll((links, path) => links.some(link => link.pathname === path), route), false);
  } finally { await browser.close(); }
});

test("article Twitter metadata and robots directives follow the published revision", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const authors = await browser.newContext({locale: "en-US"}), operators = await browser.newContext({locale: "en-US"});
    authors.setDefaultTimeout(9000);
    operators.setDefaultTimeout(9000);
    const editor = await authors.newPage(), operator = await operators.newPage(), reader = await operators.newPage();
    const slug = `article-seo-${randomUUID().slice(0, 8)}`, title = `Article metadata ${slug}`;
    const route = `/en/${slug}`, publicURL = new URL(route, publicSite).href;
    const searchTitle = "Technical search title";
    const socialTitle = "Open Graph title", socialDescription = "Open Graph description";
    const twitterTitle = "Independent Twitter title", twitterDescription = "Independent Twitter description";
    const directiveChecks = [
      ["Prevent crawlers from following links", "nofollow"],
      ["Hide cached copies", "noarchive"],
      ["Hide search snippets", "nosnippet"],
      ["Exclude images from search indexes", "noimageindex"],
      ["Disable translation offers", "notranslate"],
    ];

    const snippet = field(editor, "Maximum snippet length"), video = field(editor, "Maximum video preview (seconds)");
    const image = editor.getByRole("combobox", {name:"Maximum image preview", exact:true});
    const noindex = field(editor, "Exclude this translation from search indexes and the sitemap");
    const directiveSet = value => (value ?? "").split(",").map(entry => entry.trim()).filter(Boolean).sort();
    const apiPath = response => new URL(response.url()).pathname;

    await openEditorialSession(editor, admin, "browser-editor", password);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Book"});
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    await seoTab(editor);
    await field(editor, "Search title").fill(searchTitle);
    await seoTab(editor, "Social");
    await field(editor, "Social title").fill(socialTitle);
    await field(editor, "Social description").fill(socialDescription);
    const twitterTitleInput = field(editor, "Twitter title");
    await twitterTitleInput.fill("é".repeat(129));
    assert.equal(await twitterTitleInput.evaluate(input => input.checkValidity()), false);
    await twitterTitleInput.fill(twitterTitle);
    await field(editor, "Twitter description").fill(twitterDescription);
    assert.equal(await snippet.isVisible(), false);
    await seoTab(editor, "Advanced");
    for (const [label] of directiveChecks) await field(editor, label).check();
    await snippet.fill("0");
    for (const rejected of ["1.5", "-2", "2147483648"]) {
      await video.fill(rejected);
      assert.equal(await video.evaluate(input => input.checkValidity()), false);
    }
    // A normal invalid submit should reopen the advanced controls and send no draft write.
    let submitted = 0;
    editor.on("request", request => {
      if (request.method() === "POST" && new URL(request.url()).pathname === "/api/v1/content") submitted++;
    });
    await seoTab(editor, "General");
    await button(editor, "Create draft").click();
    await visible(video);
    assert.equal(submitted, 0);
    await video.fill("-1");
    await image.selectOption("large");
    const created = editor.waitForResponse(response => response.request().method() === "POST" && apiPath(response) === "/api/v1/content");
    await button(editor, "Create draft").click();
    const creation = await created;
    assert.equal(creation.status(), 201);
    const draft = await creation.json();
    const articlePath = `/api/v1/content/${draft.content_id}`;
    const seo = {title:searchTitle, social_title:socialTitle, social_description:socialDescription,
      twitter_title:twitterTitle, twitter_description:twitterDescription,
      ...Object.fromEntries(directiveChecks.map(([, key]) => [key, true])),
      max_snippet:0, max_video_preview:-1, max_image_preview:"large"};
    assert.deepEqual(draft.body.seo, seo);
    await visible(editor.getByText("Draft created.", {exact:true}));

    await openEditorialSession(operator, admin, "browser-admin", password);
    const selectArticle = async page => {
      await chooseArticle(page, title);
      await visible(field(page, "Title"));
    };
    const publish = async () => {
      const done = operator.waitForResponse(response => response.request().method() === "POST" && apiPath(response) === articlePath+"/publication");
      await field(operator, "Path").fill(route);
      await button(operator, "Publish").click();
      assert.equal((await done).status(), 200);
      await visible(operator.getByText("Publication updated.", {exact:true}));
    };
    await selectArticle(operator);
    await publish();

    const first = await reader.goto(publicURL);
    assert.equal(first.status(), 200);
    const firstTag = first.headers().etag;
    assert.ok(firstTag);
    const findMeta = async (attribute, name) => reader.locator(`meta[${attribute}="${name}"]`).getAttribute("content");
    assert.equal(await reader.title(), searchTitle);
    assert.equal(await findMeta("property", "og:title"), socialTitle);
    assert.equal(await findMeta("property", "og:description"), socialDescription);
    assert.equal(await findMeta("name", "twitter:title"), twitterTitle);
    assert.equal(await findMeta("name", "twitter:description"), twitterDescription);
    const firstDirectives = [...directiveChecks.map(([, key]) => key), "max-snippet:0", "max-video-preview:-1", "max-image-preview:large"];
    assert.deepEqual(directiveSet(first.headers()["x-robots-tag"]), [...firstDirectives].sort());
    assert.deepEqual(directiveSet(await findMeta("name", "robots")), [...firstDirectives].sort());
    const inSitemap = async () => {
      const index = await reader.request.get(new URL("/sitemap.xml", publicSite).href);
      assert.equal(index.status(), 200);
      const links = [...(await index.text()).matchAll(/<loc>([^<]+)<\/loc>/g)].map(([, link]) => link);
      for (const link of links) {
        const shard = await reader.request.get(link);
        assert.equal(shard.status(), 200);
        if ((await shard.text()).includes(`<loc>${publicURL}</loc>`)) return true;
      }
      return false;
    };
    assert.equal(await inSitemap(), true);

    await editor.reload();
    await visible(button(editor, "Sign out"));
    await selectArticle(editor);
    await seoTab(editor);
    await seoTab(editor, "Advanced");
    assert.equal(await field(editor, "Twitter title").inputValue(), twitterTitle);
    assert.equal(await field(editor, "Twitter description").inputValue(), twitterDescription);
    for (const [label] of directiveChecks) assert.equal(await field(editor, label).isChecked(), true);
    assert.equal(await snippet.inputValue(), "0");
    assert.equal(await video.inputValue(), "-1");
    assert.equal(await image.inputValue(), "large");
    assert.equal(await noindex.isChecked(), false);
    await seoTab(editor, "Social");
    await field(editor, "Twitter title").fill("Revised Twitter title");
    await seoTab(editor, "Advanced");
    await snippet.clear();
    await image.selectOption("");
    await field(editor, "Hide cached copies").uncheck();
    await noindex.check();
    const saved = editor.waitForResponse(response => response.request().method() === "PUT" && apiPath(response) === articlePath);
    await button(editor, "Save draft").click();
    const save = await saved;
    assert.equal(save.status(), 200);
    await visible(editor.getByText("Draft saved.", {exact:true}));
    const {noarchive, max_snippet, max_image_preview, ...remaining} = seo;
    assert.deepEqual((await save.json()).body.seo, {...remaining, twitter_title:"Revised Twitter title", noindex:true});
    const conditional = async tag => reader.request.get(publicURL, {headers:{"If-None-Match":tag}});
    const unchanged = await conditional(firstTag);
    assert.equal(unchanged.status(), 304);
    assert.deepEqual(directiveSet(unchanged.headers()["x-robots-tag"]), [...firstDirectives].sort());
    assert.equal(await inSitemap(), true);

    await operator.reload();
    await visible(button(operator, "Sign out"));
    await selectArticle(operator);
    await publish();
    const refreshed = await conditional(firstTag);
    assert.equal(refreshed.status(), 200);
    const nextTag = refreshed.headers().etag;
    assert.ok(nextTag && nextTag !== firstTag);
    const nextDirectives = ["noindex", "nofollow", "nosnippet", "noimageindex", "notranslate", "max-video-preview:-1"].sort();
    assert.deepEqual(directiveSet(refreshed.headers()["x-robots-tag"]), nextDirectives);
    await reader.goto(publicURL);
    assert.equal(await findMeta("name", "twitter:title"), "Revised Twitter title");
    assert.equal(await findMeta("property", "og:title"), socialTitle);
    assert.deepEqual(directiveSet(await findMeta("name", "robots")), nextDirectives);
    const cacheHit = await conditional(nextTag);
    assert.equal(cacheHit.status(), 304);
    assert.deepEqual(directiveSet(cacheHit.headers()["x-robots-tag"]), nextDirectives);
    assert.equal(await inSitemap(), false);
  } finally { await browser.close(); }
});

test("article redirects use the current canonical path and preserve draft edits", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"}), restricted = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    restricted.setDefaultTimeout(9000);
    const operator = await workspace.newPage(), second = await workspace.newPage(), author = await restricted.newPage();
    const slug = `redirect-${randomUUID().slice(0, 8)}`, title = `Redirect desk ${slug}`;
    const canonical = `/en/${slug}`, renamed = `${canonical}-renamed`, alias = `/legacy-${slug}`;
    const select = (page, name) => chooseArticle(page, name);
    const statusMessage = (page, message) => visible(page.getByText(message, {exact:true}));
    // The article's own redirects; the admin menu also links to Tools › Redirects.
    const redirects = page => page.locator("main#main").getByText("Redirects", {exact:true});
    const row = (page, path) => button(page, `Edit redirect ${path}`);
    const publish = async (path) => {
      await field(operator, "Path").fill(path);
      await button(operator, "Publish").click();
      await visible(operator.getByText("Publication updated.", {exact:true}));
    };
    const requestPublic = path => operator.request.get(new URL(path, publicSite).href, {maxRedirects:0});
    const assertRedirect = async (path, code, target) => {
      const response = await requestPublic(path);
      assert.equal(response.status(), code);
      assert.equal(new URL(response.headers().location, publicSite).href, new URL(target, publicSite).href);
    };

    await openEditorialSession(operator, admin, "browser-admin", password);
    await button(operator, "New article").click();
    await field(operator, "Content type").selectOption({label:"Book"});
    await field(operator, "Title").fill(title);
    await field(operator, "Slug").fill(slug);
    const created = operator.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/content");
    await button(operator, "Create draft").click();
    const draft = await (await created).json();
    const endpoint = `/api/v1/content/${draft.content_id}/redirects`;
    const mutation = (page, method) => page.waitForResponse(response =>
      response.request().method() === method && new URL(response.url()).pathname === endpoint);
    assert.equal(await redirects(operator).count(), 0);
    await publish(canonical);
    await openDisclosure(operator, "Redirects");
    await visible(operator.getByText("No redirects.", {exact:true}));

    const editedTitle = `${title} revised`;
    await field(operator, "Title").fill(editedTitle);
    await field(operator, "Path").fill(renamed);
    await field(operator, "Redirect path").fill(alias);
    let entered, release;
    const inFlight = new Promise(resolve => { entered = resolve; });
    const held = new Promise(resolve => { release = resolve; });
    const intercept = async route => {
      if (route.request().method() === "PUT") {
        entered();
        await held;
      }
      await route.continue();
    };
    const redirectURL = new URL(endpoint, admin).href;
    await operator.route(redirectURL, intercept);
    const added = mutation(operator, "PUT");
    try {
      await button(operator, "Add redirect").click();
      await inFlight;
      assert.equal(await field(operator, "Title").isDisabled(), true);
      assert.equal(await field(operator, "Path").isDisabled(), true);
      assert.equal(await button(operator, "Save draft").isDisabled(), true);
      assert.equal(await operator.evaluate(() => !window.dispatchEvent(new Event("beforeunload", {cancelable:true}))), true);
    } finally { release(); }
    assert.equal((await added).status(), 200);
    await operator.unroute(redirectURL, intercept);
    await statusMessage(operator, "Redirect added.");
    assert.equal(await field(operator, "Title").isEnabled(), true);
    assert.equal(await field(operator, "Title").inputValue(), editedTitle);
    assert.equal(await field(operator, "Path").inputValue(), renamed);
    await assertRedirect(alias, 301, canonical);

    await second.goto(new URL("/admin/", admin).href);
    await visible(button(second, "Sign out"));
    await select(second, title);
    await openDisclosure(second, "Redirects");
    await visible(row(second, alias));
    await field(second, "Title").fill("Unsaved text in another tab");
    await row(second, alias).click();
    await field(second, "Redirect status").selectOption("302");

    await row(operator, alias).click();
    assert.equal(await field(operator, "Redirect path").evaluate(input => input.readOnly), true);
    for (const code of ["301", "302", "307", "308"]) {
      assert.equal(await field(operator, "Redirect status").locator(`option[value="${code}"]`).count(), 1);
    }
    await field(operator, "Redirect status").selectOption("307");
    const updated = mutation(operator, "PUT");
    await button(operator, "Save redirect").click();
    assert.equal((await updated).status(), 200);
    await statusMessage(operator, "Redirect updated.");
    await assertRedirect(alias, 307, canonical);

    const stale = mutation(second, "PUT");
    await button(second, "Save redirect").click();
    assert.equal((await stale).status(), 412);
    await button(second, "Keep my edits").click();
    assert.equal(await field(second, "Title").inputValue(), "Unsaved text in another tab");
    assert.equal(await field(second, "Redirect path").inputValue(), alias);
    assert.equal(await field(second, "Redirect status").inputValue(), "302");
    await assertRedirect(alias, 307, canonical);

    await button(operator, "Save draft").click();
    await visible(operator.getByText("Draft saved.", {exact:true}));
    assert.equal(await field(operator, "Path").inputValue(), renamed);
    await publish(renamed);
    await assertRedirect(alias, 307, renamed);
    await assertRedirect(canonical, 308, renamed);

    const remove = button(operator, `Remove redirect ${alias}`);
    operator.once("dialog", dialog => dialog.dismiss());
    await remove.click();
    await assertRedirect(alias, 307, renamed);
    const removed = mutation(operator, "DELETE");
    operator.once("dialog", dialog => dialog.accept());
    await remove.click();
    const removal = await removed;
    assert.equal(removal.status(), 200);
    await statusMessage(operator, "Redirect removed.");
    assert.equal((await requestPublic(alias)).status(), 404);

    // Populate a second page through the same scoped endpoint without eleven
    // identical form interactions.
    let {version} = await removal.json();
    const seedPath = i => `/en/zz-${slug}-${String(i).padStart(2,"0")}`;
    for (let i = 0; i < 11; i++) {
      const seeded = await operator.request.put(redirectURL, {headers:{Origin:admin.origin},
        data:{path:seedPath(i),status:302,expected_version:version}});
      assert.equal(seeded.status(), 200);
      ({version} = await seeded.json());
    }
    await operator.reload();
    await visible(button(operator, "Sign out"));
    await select(operator, editedTitle);
    await openDisclosure(operator, "Redirects");
    await visible(row(operator, seedPath(0)));
    assert.equal(await row(operator, seedPath(10)).count(), 0);
    await button(operator, "More redirects").click();
    await visible(row(operator, seedPath(10)));
    assert.equal(await row(operator, seedPath(0)).count(), 0);
    await button(operator, "Previous redirects").click();
    await visible(row(operator, seedPath(0)));

    // Article redirects come with SEO, which a publisher does not hold.
    await openEditorialSession(author, admin, "browser-publisher", password);
    await select(author, editedTitle);
    await visible(field(author, "Title"));
    assert.equal(await redirects(author).count(), 0);
    assert.equal((await author.request.get(redirectURL)).status(), 403);
  } finally { await browser.close(); }
});

test("404 report turns a frequently missed path into an article redirect", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const workspace = await browser.newContext({locale: "en-US"}), restricted = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    restricted.setDefaultTimeout(9000);
    const operator = await workspace.newPage(), publisher = await restricted.newPage();
    const suffix = randomUUID().slice(0, 8), title = `Missing path destination ${suffix}`;
    const canonical = `/en/destination-${suffix}`, missing = `/legacy-${suffix}`, lessFrequent = `/old-${suffix}`;
    const endpoint = new URL("/api/v1/reports/not-found", admin).href;
    const requestPublic = path => operator.request.get(new URL(path, publicSite).href, {maxRedirects:0});

    assert.equal((await operator.request.get(endpoint)).status(), 401);
    await openEditorialSession(publisher, admin, "browser-publisher", password);
    assert.equal(await menuEntry(publisher, "404 report").count(), 0);
    assert.equal((await publisher.request.get(endpoint)).status(), 403);
    await openEditorialSession(operator, admin, "browser-admin", password);
    await button(operator, "New article").click();
    await field(operator, "Content type").selectOption({label:"Book"});
    await field(operator, "Title").fill(title);
    await field(operator, "Slug").fill(`destination-${suffix}`);
    await button(operator, "Create draft").click();
    await visible(operator.getByText("Draft created.", {exact:true}));
    await field(operator, "Path").fill(canonical);
    await button(operator, "Publish").click();
    await visible(operator.getByText("Publication updated.", {exact:true}));

    for (const path of [`${missing}?source=first`, lessFrequent, `${missing}?source=second`]) {
      assert.equal((await requestPublic(path)).status(), 404);
    }
    const report = await (async () => {
      const deadline = Date.now() + 25000;
      do {
        const response = await operator.request.get(endpoint);
        assert.equal(response.status(), 200);
        assert.equal(response.headers()["cache-control"], "private, no-store");
        const result = await response.json();
        assert.equal(result.enabled, true);
        if (result.items.some(row => row.path === missing && row.hits === 2) &&
            result.items.some(row => row.path === lessFrequent && row.hits === 1)) return result;
        await new Promise(resolve => setTimeout(resolve, 250));
      } while (Date.now() < deadline);
      assert.fail("The collected misses did not reach the report.");
    })();
    const uniquePaths = report.items.filter(row => row.path.includes(suffix));
    assert.deepEqual(uniquePaths.map(row => row.path), [missing, lessFrequent]);
    assert.ok(Number.isFinite(Date.parse(uniquePaths[0].last_seen)));

    await field(operator, "Title").fill(`${title} unsaved`);
    operator.once("dialog", dialog => dialog.dismiss());
    await openMenuEntry(operator, "404 report");
    assert.equal(await field(operator, "Title").inputValue(), `${title} unsaved`);
    operator.once("dialog", dialog => dialog.accept());
    await operator.route(endpoint, route => route.fulfill({status:503, json:{title:"Report temporarily unavailable."}}), {times:1});
    await openMenuEntry(operator, "404 report");
    await visible(operator.getByRole("alert").getByText("Report temporarily unavailable."));
    await button(operator, "Refresh report").click();
    await visible(operator.getByRole("table", {name:"Missing paths"}).getByText(missing, {exact:true}));
    const downloading = operator.waitForEvent("download");
    await operator.getByRole("link", {name:"Download CSV"}).click();
    const download = await downloading;
    assert.equal(download.suggestedFilename(), "pressprout-404-report.csv");
    const csv = await readFile(await download.path(), "utf8");
    assert.match(csv, /^path,hits,last_seen\r?\n/);
    assert.ok(csv.split(/\r?\n/).some(line => line.startsWith(`${missing},2,`)));
    await button(operator, `Create redirect for ${missing}`).click();
    const picker = operator.getByRole("group", {name:"Redirect destination"});
    await visible(picker);
    await auditExpandedLayout(operator, "404 populated report and redirect picker");
    await field(picker, "Search articles").fill(suffix);
    await button(picker, "Search").click();
    await button(picker, `Select ${title} (en)`).click();
    await visible(field(operator, "Redirect path"));
    assert.equal(await field(operator, "Redirect path").inputValue(), missing);
    operator.once("dialog", dialog => dialog.dismiss());
    await openMenuEntry(operator, "404 report");
    assert.equal(await field(operator, "Redirect path").inputValue(), missing);
    await button(operator, "Add redirect").click();
    await visible(operator.getByText("Redirect added.", {exact:true}));
    const redirected = await requestPublic(missing);
    assert.equal(redirected.status(), 301);
    assert.equal(new URL(redirected.headers().location, publicSite).pathname, canonical);
    await openMenuEntry(operator, "404 report");
    await visible(operator.getByRole("heading", {name:"404 report"}));
  } finally { await browser.close(); }
});

test("operator mail desk reviews unknown delivery and reconciles the reviewed attempt", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  const mailID = "019ac000-0000-7000-8000-000000000086";
  const endpoint = new URL("/api/v1/mail", admin).href;
  const message = `${endpoint}/${mailID}`;
  const action = `${message}/reconcile`;
  const reconcile = {outcome:"resend", expected_attempt:1, accept_duplicate:true};
  try {
    const workspace = await browser.newContext({locale: "en-US"}), restricted = await browser.newContext({locale: "en-US"});
    workspace.setDefaultTimeout(9000);
    restricted.setDefaultTimeout(9000);
    const operator = await workspace.newPage(), editor = await restricted.newPage();
    assert.equal((await operator.request.get(endpoint)).status(), 401);
    await signIn(editor, admin, "browser-mail-editor", password);
    assert.equal(await menuEntry(editor, "Mail").count(), 0);
    assert.equal((await editor.request.get(endpoint)).status(), 403);
    assert.equal((await editor.request.get(message)).status(), 403);
    assert.equal((await editor.request.post(action, {headers:{Origin:admin.origin}, data:reconcile})).status(), 403);

    await signIn(operator, admin, "browser-mail-admin", password);
    assert.equal((await operator.request.post(action, {data:reconcile})).status(), 403);
    assert.equal((await operator.request.post(action, {headers:{Origin:admin.origin}, data:{...reconcile, accept_duplicate:false}})).status(), 422);
    const details = await operator.request.get(message);
    assert.equal(details.status(), 200);
    assert.equal(details.headers()["cache-control"], "private, no-store");
    const body = await details.text();
    assert.doesNotMatch(body, /sender-fixture|recipient-fixture|Disposable mail subject|Disposable private mail body/);
    const second = await workspace.newPage();
    await second.goto(new URL("/admin/", admin).href);
    const openUnknown = async page => {
      await openMenuEntry(page, "Mail");
      await page.getByRole("list", {name:"Filter by delivery state", exact:true}).getByRole("link", {name:/^Unknown/}).click();
      await page.getByRole("table", {name:"Mail messages", exact:true}).getByRole("row").filter({hasText: mailID}).getByRole("link").first().click();
      const attempts = page.getByRole("table", {name:"Delivery attempts", exact:true});
      await visible(attempts.getByText("Attempt 1", {exact:true}));
      await visible(attempts.getByText("primary", {exact:true}));
      assert.equal(await button(page, "Queue resend").isDisabled(), true);
    };
    await openUnknown(operator);
    await auditExpandedLayout(operator, "Mail unknown delivery and attempt history");
    await openUnknown(second);

    await field(operator, "I accept that resending may deliver a duplicate.").check();
    const actions = page => page.waitForResponse(response => response.url() === action && response.request().method() === "POST");
    const result = actions(operator);
    await button(operator, "Queue resend").click();
    assert.equal((await result).status(), 200);
    // The details reload after the decision: wait for the recorded decision, not only the notice.
    await visible(operator.getByRole("table", {name:"Operator decisions", exact:true}).getByText("Queued for resend", {exact:true}));
    await visible(operator.getByText("Queued for resend.", {exact:true}));
    await auditExpandedLayout(operator, "Mail recorded operator decision");

    const stale = actions(second);
    await button(second, "Mark failed").click();
    assert.equal((await stale).status(), 409);
    await visible(second.getByRole("table", {name:"Operator decisions", exact:true}).getByText("Queued for resend", {exact:true}));
    await visible(second.getByRole("alert").getByText("Mail status changed. Review the latest status before taking another action."));
    assert.equal(await button(second, "Mark failed").count(), 0);
  } finally { await browser.close(); }
});

// This journey spans the visitor form, role changes, and publication. Separate scale checks measure timings.
test("publishing desk through a real browser", {timeout: 300000}, async () => {
  const {admin, publicSite, previewSite, password, browser} = await openBrowserFixture();
  try {
    const anonymous = await browser.newContext({locale: "en-US", javaScriptEnabled:false});
    const form = await anonymous.newPage();
    assert.equal((await form.goto(new URL("/_pressprout/forms/field-survey", publicSite).href))?.status(), 200);
    await form.getByLabel(/publication.year/i).fill("9007199254740993");
    const submission = form.waitForResponse(response => response.request().method()==="POST");
    await button(form,"Submit response").click();
    assert.equal((await submission).status(),200,"native form submission should return a receipt");
    await visible(form.getByText("Your response was received.",{exact:true}));
    assert.equal(await form.getByText("9007199254740993", {exact:true}).count(),0);
    const anonymousSearch = await form.goto(new URL("/api/v1/content?q=field", admin).href);
    assert.equal(anonymousSearch?.status(), 401);
    const workspace = await browser.newContext({locale: "en-US"});
    const page = await workspace.newPage();
    page.setDefaultTimeout(9000);
    const slug = `browser-${randomUUID().slice(0, 8)}`;
    const title = `Field notes ${slug}`;
    const route = `/en/${slug}`;

    await signIn(page, admin, "browser-admin", password);
    await visible(menuEntry(page, "Content types"));
    await authorNestedACF(page, slug);
    await authorSchemaDefaults(page, workspace, admin, slug);
    await authorPagedSchema(page, slug);
    await authorArticleLayout(page, workspace, publicSite, previewSite, slug);
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label: "Book"});
    await visible(page.getByRole("heading", {name:"New Book", exact:true}));
    await field(page, "Title").fill(title);
    await field(page, "Slug").fill(slug);
    await seoTab(page);
    await field(page, "Search description").fill("A bilingual trail survey.");
    await insertBodyBlock(page, "Add heading");
    await field(page, "Heading level").selectOption("3");
    await fillHeading(page, "Field journal");
    const headingText = await activateRichText(headingBlock(page), "Heading text");
    await headingText.press("ControlOrMeta+a");
    await button(headingBlock(page), "Italic").click();
    await headingText.press("Escape");
    await insertBodyBlock(page, "Add paragraph");
    await structuredBody(page);
    await paragraphText(page).fill("A literal <em>tag</em> stays text.");
    await insertBodyBlock(page, "Add rich text");
    const rich = await activateRichText(page, "Rich text");
    await rich.pressSequentially("Formatted note");
    await rich.press("ControlOrMeta+a");
    await button(page.getByRole("group", {name:"Rich text formatting", exact:true}), "Bold").click();
    await button(page, "Create draft").click();
    await visible(page.getByText("Draft created.", {exact: true}));

    const articles = await articleLibrary(page);
    const searchDrafts = field(articles, "Search articles");
    const draftResult = articles.getByRole("link", {name:title, exact:true});
    await searchDrafts.fill("FIELD JOURNAL");
    const matched = page.waitForResponse(response => {
      const address = new URL(response.url());
      return address.pathname === "/api/v1/content" && address.searchParams.get("q") === "FIELD JOURNAL";
    });
    await button(articles, "Search").click();
    assert.equal((await matched).status(), 200);
    await visible(draftResult);
    assert.equal(await articles.locator("tbody tr").count(), 1);
    await draftResult.click();
    await visible(button(page, "Save draft"));
    await field(page, "Title").fill(`${title} unsaved`);
    await articleLibrary(page);
    await searchDrafts.fill("notasearchmatchtoken");
    await button(articles, "Search").click();
    // The empty table row and the result summary both say so.
    await visible(articles.getByText("No articles found.", {exact:true}).first());
    await button(articles, "Return to editor").click();
    assert.equal(await field(page, "Title").inputValue(), `${title} unsaved`);
    await articleLibrary(page);
    const cleared = page.waitForResponse(response => {
      const address = new URL(response.url());
      return address.pathname === "/api/v1/content" && !address.searchParams.has("q");
    });
    await articles.getByRole("link", {name:"Clear search", exact:true}).click();
    assert.equal((await cleared).status(), 200);
    assert.equal(await searchDrafts.inputValue(), "");
    await button(articles, "Return to editor").click();
    assert.equal(await field(page, "Title").inputValue(), `${title} unsaved`);
    await field(page, "Title").fill(title);
    const trashSearch = await page.evaluate(async () => (await fetch("/api/v1/content?state=trash&q=field")).status);
    assert.equal(trashSearch, 422);

    const publicURL = new URL(route, publicSite).href;
    const reader = await workspace.newPage();
    assert.equal((await reader.goto(publicURL))?.status(), 404);
    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact: true}));
    assert.equal(await page.getByRole("link",{name:"View live page ↗"}).getAttribute("href"),publicURL);
    assert.equal((await reader.goto(publicURL))?.status(), 200);
    assert.equal(await reader.locator("meta[name=description]").getAttribute("content"), "A bilingual trail survey.");
    await visible(reader.getByRole("heading", {name: "Field journal", level: 3}).locator("em"));
    assert.equal(await reader.locator("article strong").textContent(), "Formatted note");
    assert.equal(await reader.locator("article p em").count(), 0);
    await visible(reader.getByText("A literal <em>tag</em> stays text.", {exact: true}));

    const second = await workspace.newPage();
    // Both editors open the same version before either sends its next save.
    await second.goto(new URL("/admin/", admin).href);
    await chooseArticle(second, title);
    await field(page, "Title").fill(`${title} revised`);
    await field(second, "Slug").fill(`${slug}-concurrent`);
    await button(second, "Save draft").click();
    await visible(second.getByText("Draft saved.", {exact: true}));
    // The other tab's revision merges into this draft live: separate places need no choice.
    await visible(page.getByText(/^browser-admin saved revision \d+\. Their changes are merged into your draft\.$/));
    assert.equal(await field(page, "Title").inputValue(), `${title} revised`);
    assert.equal(await field(page, "Slug").inputValue(), `${slug}-concurrent`);
    await button(page, "Save draft").click();
    await visible(page.getByText("Draft saved.", {exact: true}));
    assert.equal((await reader.reload())?.status(), 200);
    await visible(reader.getByRole("heading", {name: title, exact: true}));
    await button(page, "Publish draft revision 3").click();
    await visible(page.getByText("Publication updated.", {exact: true}));
    await reader.reload();
    await visible(reader.getByRole("heading", {name: `${title} revised`, exact: true}));

    const searchReader = await anonymous.newPage();
    const archiveURL = new URL("/_pressprout/en/archive", publicSite);
    assert.equal((await searchReader.goto(archiveURL.href))?.status(), 200);
    await searchReader.getByRole("link", {name:"Search articles", exact:true}).click();
    await visible(searchReader.getByRole("heading", {name:"Search articles", exact:true}));
    await field(searchReader, "Search terms").fill("FIELD JOURNAL");
    await button(searchReader, "Search").click();
    const publicSearchResult = searchReader.getByRole("main").getByRole("link", {name:`${title} revised`, exact:true});
    await visible(publicSearchResult);
    assert.equal(new URL(await publicSearchResult.getAttribute("href"), searchReader.url()).href, publicURL);

    await page.getByText("Schedule publication", {exact: true}).click();
    await page.getByText("Loading schedule…", {exact: true}).waitFor({state: "hidden"});
    const tomorrow = await page.evaluate(() => {
      const due = new Date(Date.now() + 24 * 60 * 60 * 1000);
      return new Date(due.getTime() - due.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
    });
    await field(page, "Publish at").fill(tomorrow);
    await button(page, "Schedule").click();
    await visible(page.getByText("Publication scheduled.", {exact: true}));
    page.once("dialog", dialog => void dialog.accept());
    await button(page, "Cancel schedule").click();
    await visible(page.getByText("Scheduled publication canceled.", {exact: true}));

    page.once("dialog", dialog => void dialog.accept());
    await button(page, "Withdraw").click();
    await visible(page.getByText("Publication withdrawn.", {exact: true}));
    assert.equal((await reader.reload())?.status(), 404);
    assert.equal((await searchReader.reload())?.status(), 200);
    await visible(searchReader.getByText("No articles match your search.", {exact:true}));
    assert.equal(await publicSearchResult.count(), 0);
    await anonymous.close();

    // The active child inherits the general archive from its parent. Check
    // that an operator can identify the supplying release in the real desk.
    await visible(reader.getByRole("heading", {name: "Page not found"}));
    await reader.getByRole("link", {name: "Browse published articles"}).click();
    assert.equal(reader.url(), new URL("/_pressprout/en/archive", publicSite).href);
    const source = "pressprout.archive-demo@1.1.0/templates/archive.html";
    const diagnostics = await page.request.get(new URL("/api/v1/diagnostics", admin).href);
    assert.equal(diagnostics.status(), 200);
    const sample = (await diagnostics.json()).items.find(trace => trace.template_source === source &&
      trace.operations?.some(operation => operation.name === "public_archive_listing"));
    assert.ok(sample);
    assert.deepEqual(sample.template_lookup.candidates, ["archive.html"]);
    assert.deepEqual(sample.template_lookup.packages, [
      "pressprout.layout-demo@1.1.0", "pressprout.archive-demo-child@1.1.0", "pressprout.archive-demo@1.1.0",
    ]);
    await openMenuEntry(page, "Diagnostics");
    const trace = page.locator(`[data-trace-id="${sample.id}"]`);
    await trace.locator("summary").click();
    await visible(trace.getByText(source, {exact: true}));
    await visible(trace.getByText("Template candidates in lookup order", {exact: true}));
    await visible(trace.getByText("pressprout.layout-demo@1.1.0", {exact: true}));
    await visible(trace.getByText("public_archive_listing", {exact: true}));

    await authorNavigation(page, second, `${title} revised`);
    for (const username of ["browser-publisher", "browser-local-editor"]) {
      const context = await browser.newContext({locale: "en-US"});
      try {
        const restricted = await context.newPage();
        await signIn(restricted, admin, username, password);
        await assertNavigationDenied(restricted);
        if (username === "browser-local-editor") {
          const english = await restricted.evaluate(async () =>
            (await fetch("/api/v1/content?locale=en")).json());
          assert.deepEqual(english, {items: []});
          await articleLibrary(restricted);
          const search = field(restricted, "Search articles");
          await search.fill("FIELD JOURNAL");
          await button(restricted, "Search").click();
          await visible(restricted.getByText("No articles found.", {exact:true}).first());
        }
      } finally { await context.close(); }
    }

    await openTypeFields(page, "Book");
    await button(page, "Add field").first().click();
    const added = page.getByRole("group", {name: "New field"});
    await field(added, "Field name").fill("browser_notes");
    const notes = page.getByRole("group", {name: "browser_notes"});
    await notes.getByRole("tab", {name: "Presentation", exact: true}).click();
    await field(notes, "Public in themes").check();
    // Move sits under the label and offers the moves in a popover.
    await button(notes, "Move").click();
    await button(page, "Move browser_notes up").click();
    await button(page, "Save schema").click();
    await visible(page.getByText("Schema updated.", {exact: true}));
    assert.equal(await page.locator(".ps-fg-key").first().textContent(), "browser_notes");

    await openMenuEntry(page, "Import and export");
    await field(page, "Content type").selectOption({label: "Book"});
    const downloading = page.waitForEvent("download");
    await page.getByRole("link", {name: "Export active schema"}).click();
    const exported = JSON.parse(await readFile(await (await downloading).path(), "utf8"));
    assert.equal(exported.format, "pressprout.schema");
    assert.equal(exported.definition.fields[0].key, "browser_notes");
    assert.equal(exported.definition.fields[0].public, true);

    await page.getByText("Import a schema", {exact: true}).click();
    const upload = async schema => {
      await field(page, "Schema export file").setInputFiles({name: "schema.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(schema))});
      await button(page, "Review import").click();
    };
    const incompatible = structuredClone(exported);
    incompatible.definition.fields[0].kind = "integer";
    await upload(incompatible);
    await visible(page.getByText("An existing field changes its value contract.", {exact: false}));
    assert.equal(await button(page, "Apply reviewed schema").count(), 0);
    await upload(exported);
    await visible(page.getByText("Matches the active schema.", {exact: true}));
    await button(page, "Apply reviewed schema").click();
    await visible(page.getByText("The active schema already matches this export.", {exact: true}));
    const preconditions = await page.evaluate(async schema => {
      const statuses = [];
      for (const condition of [undefined, '"1"']) {
        const headers = {"Content-Type": "application/json"};
        if (condition) headers["If-Match"] = condition;
        const response = await fetch("/api/v1/types/import", {method: "POST", headers, body: JSON.stringify(schema)});
        statuses.push(response.status);
      }
      return statuses;
    }, exported);
    assert.deepEqual(preconditions, [428, 412]);

    await openMenuEntry(page, "Add new type");
    await field(page, "Type label").fill("Browser guide");
    await field(page, "Type key").fill(`guide_${slug.replaceAll("-", "_")}`);
    await button(page, "Create type").click();
    await visible(page.getByText("Content type created.", {exact: true}));
    await visible(page.getByRole("heading", {name: "Browser guide fields"}));

    // Copy the export to a new local identity, retaining its stable field IDs.
    const copied = structuredClone(exported);
    copied.definition.key = `copied_${slug.replaceAll("-", "_")}`;
    copied.definition.label = "Copied book";
    await openMenuEntry(page, "Import and export");
    await page.getByText("Import a schema", {exact: true}).click();
    await field(page, "Schema export file").setInputFiles({name: "copy.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(copied))});
    await button(page, "Use a new ID").click();
    await button(page, "Review import").click();
    await visible(page.getByText("Ready to register a new type.", {exact: true}));
    await button(page, "Apply reviewed schema").click();
    await visible(page.getByText("Schema imported.", {exact: true}));
    await openTypeFields(page, "Copied book");

    await openTypeFields(page, "Book");
    await button(page, "Add field").first().click();
    await field(page.getByRole("group", {name: "New field"}), "Field name").fill("observations");
    const container = page.getByRole("group", {name: "observations", exact: true});
    // The storage kind and container layout sit under Advanced; the parent under Presentation.
    await container.getByText("Stored as", {exact: true}).click();
    await field(container, "Kind").selectOption("container");
    await field(container, "Layout").fill("repeater");
    await button(page, "Add field").first().click();
    await field(page.getByRole("group", {name: "New field"}), "Field name").fill("entry");
    const entry = page.getByRole("group", {name: "entry", exact: true});
    await entry.getByRole("tab", {name: "Presentation", exact: true}).click();
    await field(entry, "Parent").selectOption({label: "observations"});
    await button(page, "Save schema").click();
    await visible(page.getByText("Schema updated.", {exact: true}));

    const limited = await browser.newContext({locale: "en-US"});
    const editor = await limited.newPage();
    await signIn(editor, admin, "browser-editor", password);
    await assertNavigationDenied(editor);
    assert.equal(await menuEntry(editor, "Content types").count(), 0);
    const exportDenied = await editor.evaluate(async typeID => (await fetch(`/api/v1/types/${typeID}/export`)).status, exported.definition.type_id);
    assert.equal(exportDenied, 403);
    await chooseArticle(editor, `${title} revised`);
    await visible(button(editor, "Save draft"));
    assert.equal(await button(editor, "Publish").count(), 0);
    assert.equal(await menuEntry(editor, "Diagnostics").count(), 0);
    // One more than JavaScript's safe-integer range must survive two JSON round trips.
    await field(editor, "publication_year").fill("9007199254740993");
    const row = n => editor.getByRole("group", {name: `observations · Row ${n}`, exact: true});
    for (const [i, value] of ["North trail", "South trail"].entries()) {
      await button(editor, "Add observations row").click();
      await field(row(i+1), "entry").fill(value);
    }
    // Rows sort with their handle and Alt+Arrow keys.
    await button(editor, "Move observations · Row 2").focus();
    await editor.keyboard.press("Alt+ArrowUp");
    await button(editor, "Save draft").click();
    await visible(editor.getByText("Draft saved.", {exact: true}));
    await editor.reload();
    await chooseArticle(editor, `${title} revised`);
    // Saved rows may start closed; an empty repeater's Expand all stays disabled.
    const expand = editor.getByRole("button", {name: "Expand all", exact: true, disabled: false});
    if (await expand.count()) await expand.first().click();
    await visible(field(row(1), "entry"));
    assert.equal(await field(row(1), "entry").inputValue(), "South trail");
    assert.equal(await field(row(2), "entry").inputValue(), "North trail");
    assert.equal(await field(editor, "publication_year").inputValue(), "9007199254740993");
    await editor.getByText("Translations", {exact:true}).click();
    await button(editor,"Create translation").click();
    await visible(editor.getByRole("heading",{name:"New translation"}));
    await field(editor,"Locale").fill("uk");
    await field(editor,"Title").fill("Польові нотатки");
    await field(editor,"Slug").fill("polovi-notatky");
    await button(editor,"Create draft").click();
    await visible(editor.getByText("Translation draft created.", {exact:true}));
    await editor.getByText("Translations", {exact:true}).click();
    await visible(button(editor,`${title} revised · en`));
    await button(editor, "Sign out").click();
    await visible(button(editor, "Sign in"));
  } finally { await browser.close(); }
});

test("navigation term targets retain identity across slug changes", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    await openEditorialSession(page, admin, "browser-taxonomy-admin", password);
    const slug = `menu-terms-${randomUUID().slice(0, 8)}`;
    const register = async term => {
      const response = await page.evaluate(async data => {
        const result = await fetch("/api/v1/taxonomy/terms", {
          method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(data),
        });
        return {status:result.status, body:await result.json()};
      }, term);
      assert.equal(response.status, term.term_id ? 200 : 201);
      return response.body.term_id;
    };
    const category = {kind:"category", locale:"en", label:"Trail category", slug:`${slug}-category`};
    const tag = {kind:"tag", locale:"en", label:"Trail tag", slug:`${slug}-tag`};
    const categoryID = await register(category);
    const tagID = await register(tag);
    const otherLocaleID = await register({kind:"tag", locale:"uk", label:"Ukrainian term", slug:`${slug}-uk`});

    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Book"});
    await field(page, "Title").fill("Navigation fixture");
    await field(page, "Slug").fill(slug);
    await button(page, "Create draft").click();
    await visible(page.getByText("Draft created.", {exact:true}));
    await field(page, "Path").fill(`/en/${slug}`);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));

    await openMenuEntry(page, "Menus");
    await openMenu(page, "en", "primary");
    let termsRequests = 0;
    page.on("request", request => {
      const url = new URL(request.url());
      if (request.method() === "GET" && url.pathname === "/api/v1/taxonomy/terms") {
        assert.equal(url.searchParams.get("locale"), "en");
        termsRequests++;
      }
    });
    await addCustomMenuLink(page, "Trail indexes", undefined);
    const categoryItem = await addMenuTerm(page, "Categories", category.label);
    assert.equal(await (await menuSource(page, "Categories")).getByRole("checkbox", {name:"Ukrainian term", exact:true}).count(), 0);
    await field(await itemSettings(categoryItem), "Navigation label").fill("Browse the category");
    await moveMenuItem(categoryItem, "Under Trail indexes");
    const tagItem = await addMenuTerm(page, "Tags", tag.label);
    await field(await itemSettings(tagItem), "Navigation label").fill("Browse the tag");
    await moveMenuItem(tagItem, "Under Trail indexes");
    assert.ok(termsRequests >= 2);
    const termSave = putMenu(page, "en");
    await saveMenuButton(page).click();
    assert.equal((await termSave).status(), 200);
    await menuSaved(page);
    const lastEntry = await page.evaluate(async () => {
      const response = await fetch("/api/v1/navigation/en/primary");
      return (await response.json()).entries.at(-1);
    });
    assert.deepEqual(lastEntry, {label:"Trail indexes", group:true, children:[
      {label:"Browse the category", term_id:categoryID}, {label:"Browse the tag", term_id:tagID},
    ]});

    await page.reload();
    await visible((await menuItem(page, "Browse the category")).locator(".ps-menus-item-type").filter({hasText:/^Category$/}));
    await visible((await menuItem(page, "Browse the tag")).locator(".ps-menus-item-type").filter({hasText:/^Tag$/}));
    const reader = await browser.newPage({locale: "en-US"});
    const articleURL = new URL(`/en/${slug}`, publicSite).href;
    assert.equal((await reader.goto(articleURL))?.status(), 200);
    const categoryLink = reader.getByRole("link", {name:"Browse the category", exact:true});
    const tagLink = reader.getByRole("link", {name:"Browse the tag", exact:true});
    const categoryPath = `/_pressprout/terms/en/category/${category.slug}`;
    const tagPath = `/_pressprout/terms/en/tag/${tag.slug}`;
    assert.equal(new URL(await categoryLink.getAttribute("href"), publicSite).pathname, categoryPath);
    assert.equal(new URL(await tagLink.getAttribute("href"), publicSite).pathname, tagPath);
    const renamed = {...category, term_id:categoryID, label:"Renamed trail category", slug:`${category.slug}-renamed`};
    assert.equal(await register(renamed), categoryID);
    assert.equal((await reader.reload())?.status(), 200);
    const updatedPath = `/_pressprout/terms/en/category/${renamed.slug}`;
    assert.equal(new URL(await categoryLink.getAttribute("href"), publicSite).pathname, updatedPath);
    const archiveResponse = reader.waitForResponse(response => new URL(response.url()).pathname === updatedPath);
    await categoryLink.click();
    assert.equal((await archiveResponse).status(), 200);
    assert.equal(new URL(reader.url()).pathname, updatedPath);
    await visible(reader.getByRole("heading", {name:renamed.label, exact:true}));
  } finally { await browser.close(); }
});

test("taxonomy aliases follow renames and can be released for reuse", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    await openEditorialSession(page, admin, "browser-taxonomy-admin", password);
    await openMenuEntry(page, "Categories");
    await visible(page.getByRole("heading", {name:"Categories", exact:true}));
    const add = page.getByRole("region", {name:"Add new category", exact:true});
    const editor = page.getByRole("region", {name:"Edit category", exact:true});
    const base = `trail-${randomUUID().slice(0, 8)}`;
    const first = `${base}-café`;
    const second = `${base}-notes`;
    const third = `${base}-guide`;
    const other = `${base}-reused`;
    const label = "Bilingual trail notes";
    const changed = "Revised trail notes";
    const archive = slug => `/_pressprout/terms/uk/category/${encodeURIComponent(slug)}`;
    const ukList = () => page.goto(new URL("/admin/taxonomies/category?locale=uk", page.url()).href);
    const create = async () => {
      await button(add, "Add new category").click();
      await visible(page.getByText("Category added.", {exact:true}));
    };
    const save = async () => {
      // The notice of an earlier update can still be on screen: wait for this update's response.
      const updated = page.waitForResponse(response => response.request().method() === "POST" &&
        new URL(response.url()).pathname === "/api/v1/taxonomy/terms");
      await button(editor, "Update").click();
      assert.equal((await updated).status(), 200);
      await visible(page.getByText("Category updated.", {exact:true}));
    };
    const setSlug = slug => field(editor, "Slug").fill(slug);
    const reader = await browser.newPage({locale: "en-US"});
    async function direct(slug) {
      return reader.request.get(new URL(archive(slug), publicSite).href, {maxRedirects:0});
    }
    async function redirects(from, to) {
      const response = await direct(from);
      assert.equal(response.status(), 308);
      assert.equal(new URL(response.headers().location, publicSite).pathname, archive(to));
    }

    // The term language comes from the address; a language outside the reading settings still opens.
    await ukList();
    await visible(page.getByRole("table", {name:/^Categories in /}));
    await field(add, "Name").fill(label);
    await field(add, "Slug").fill(first);
    await create();
    const original = await page.evaluate(async slug => {
      const response = await fetch("/api/v1/taxonomy/terms?locale=uk");
      return (await response.json()).items.find(term => term.slug === slug);
    }, first);
    assert.equal(original.label, label);
    assert.equal((await direct(first)).status(), 200);
    await page.getByRole("link", {name:`Edit ${label}`, exact:true}).click();
    await visible(editor);
    await setSlug(second);
    await save();
    await redirects(first, second);
    await field(editor, "Name").fill(changed);
    await setSlug(third);
    await save();
    await redirects(first, third);
    await redirects(second, third);
    const addresses = page.getByRole("region", {name:"Archive addresses", exact:true});
    const former = addresses.getByRole("link", {name:archive(first), exact:true});
    const current = addresses.getByRole("link", {name:archive(third), exact:true});
    await visible(former);
    await visible(current);
    assert.equal(await button(addresses, `Release ${archive(third)}`).count(), 0);
    const currentRelease = await page.evaluate(async ({id, slug}) => {
      const query = new URLSearchParams({locale:"uk", slug});
      return (await fetch(`/api/v1/taxonomy/terms/${id}/aliases?${query}`, {method:"DELETE"})).status;
    }, {id:original.term_id, slug:third});
    assert.equal(currentRelease, 409);
    const followed = await reader.goto(await former.getAttribute("href"));
    assert.equal(followed?.status(), 200);
    assert.equal(new URL(reader.url()).pathname, archive(third));
    await visible(reader.getByRole("heading", {name:changed, exact:true}));

    // A retained address blocks another term until it is released.
    await ukList();
    await field(add, "Name").fill("Other trail");
    await field(add, "Slug").fill(first);
    const collision = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === "/api/v1/taxonomy/terms");
    await button(add, "Add new category").click();
    assert.equal((await collision).status(), 409);
    await visible(add.getByRole("alert"));
    await field(add, "Slug").fill(other);
    await create();
    await page.getByRole("link", {name:`Edit ${changed}`, exact:true}).click();
    const release = button(addresses, `Release ${archive(first)}`);
    await visible(release);
    page.once("dialog", dialog => {
      assert.ok(dialog.message().includes(archive(first)));
      assert.match(dialog.message(), /stop redirecting/);
      return dialog.dismiss();
    });
    await release.click();
    await redirects(first, third);
    page.once("dialog", dialog => dialog.accept());
    await release.click();
    await visible(addresses.getByText("Archive address released.", {exact:true}));
    assert.equal((await direct(first)).status(), 404);
    await redirects(second, third);
    await ukList();
    await page.getByRole("link", {name:"Edit Other trail", exact:true}).click();
    await visible(editor);
    await setSlug(first);
    await save();
    const reused = await reader.goto(new URL(archive(first), publicSite).href);
    assert.equal(reused?.status(), 200);
    assert.equal(new URL(reader.url()).pathname, archive(first));
    await visible(reader.getByRole("heading", {name:"Other trail", exact:true}));

    const editorPage = await browser.newPage({locale: "en-US"});
    // Editors manage categories; a publisher has no taxonomy capability.
    await signIn(editorPage, admin, "browser-publisher", password);
    assert.equal(await menuEntry(editorPage, "Categories").count(), 0);
    const denied = await editorPage.evaluate(async id => (await fetch(`/api/v1/taxonomy/terms/${id}/aliases?locale=uk`)).status, original.term_id);
    assert.equal(denied, 403);
  } finally { await browser.close(); }
});

test("taxonomy localization review preserves competing edits", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const first = await browser.newPage({locale: "en-US"});
    const second = await browser.newPage({locale: "en-US"});
    for (const page of [first, second]) {
      page.setDefaultTimeout(9000);
      await signIn(page, admin, "browser-taxonomy-admin", password);
    }
    const slug = `term-review-${randomUUID().slice(0, 8)}`;
    const region = page => page.getByRole("region", {name:"Edit category", exact:true});
    const save = page => button(region(page), "Update").click();
    async function openTerm(page, label) {
      await page.getByRole("link", {name:`Edit ${label}`, exact:true}).click();
      await visible(region(page));
    }
    await openMenuEntry(first, "Categories");
    const newTerm = first.getByRole("region", {name:"Add new category", exact:true});
    await field(newTerm, "Name").fill("Original label");
    await field(newTerm, "Slug").fill(slug);
    await button(newTerm, "Add new category").click();
    await visible(first.getByText("Category added.", {exact:true}));
    await openTerm(first, "Original label");
    await openMenuEntry(second, "Categories");
    await openTerm(second, "Original label");

    await field(region(first), "Name").fill("First operator label");
    await save(first);
    await visible(first.getByText("Category updated.", {exact:true}));
    await field(region(second), "Slug").fill(slug + "-new");
    const stale = second.waitForResponse(response => response.status() === 409 && response.request().method() === "POST");
    await save(second);
    const conflict = await (await stale).json();
    assert.equal(conflict.type, "urn:pressprout:problem:taxonomy-localization-changed");
    assert.deepEqual(conflict.current, {label:"First operator label", slug});
    const review = second.getByRole("region", {name:"Review the current term", exact:true});
    await visible(review.getByText("First operator label", {exact:true}));
    assert.equal(await field(region(second), "Slug").inputValue(), slug + "-new");
    await button(review, "Keep my edits").click();
    assert.equal(await field(region(second), "Name").inputValue(), "First operator label");
    await save(second);
    await visible(second.getByText("Category updated.", {exact:true}));

    await field(region(first), "Name").fill("Reviewed label");
    await save(first);
    const firstReview = first.getByRole("region", {name:"Review the current term", exact:true});
    await visible(firstReview.getByText(slug + "-new", {exact:true}));
    await button(firstReview, "Keep my edits").click();
    assert.equal(await field(region(first), "Slug").inputValue(), slug + "-new");
    assert.equal(await field(region(first), "Name").inputValue(), "Reviewed label");
    await save(first);
    await visible(first.getByText("Category updated.", {exact:true}));
    const aliases = first.getByRole("region", {name:"Archive addresses", exact:true});
    await visible(aliases.getByRole("link", {name:`/_pressprout/terms/en/category/${slug}-new`, exact:true}));
  } finally { await browser.close(); }
});

test("taxonomy translations retain identity in localized menus", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(9000);
    await openEditorialSession(page, admin, "browser-taxonomy-admin", password);
    const base = `translations-${randomUUID().slice(0, 8)}`;
    const original = `${base}-en`;
    const translated = `${base}-uk`;
    const reserved = `${base}-reserved`;
    const newEnglish = `${original}-updated`;
    const newUkrainian = `${translated}-updated`;
    const english = "English trail label";
    const ukrainian = "Українська стежка";
    const archive = (locale, slug) => `/_pressprout/terms/${locale}/category/${slug}`;
    const editor = page.getByRole("region", {name:"Edit category", exact:true});
    const languages = page.getByRole("region", {name:"Languages", exact:true});
    async function waitForPost(path, status, action) {
      const response = page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === path);
      await action();
      const result = await response;
      assert.equal(result.status(), status);
      return result.json();
    }
    const blocker = await page.evaluate(async slug => {
      const response = await fetch("/api/v1/taxonomy/terms", {method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({locale:"uk", label:"Unrelated term", kind:"category", slug})});
      return {status:response.status, term:await response.json()};
    }, reserved);
    assert.equal(blocker.status, 201);

    await openMenuEntry(page, "Categories");
    await page.goto(new URL("/admin/taxonomies/category?locale=en", page.url()).href);
    const create = page.getByRole("region", {name:"Add new category", exact:true});
    await field(create, "Name").fill(english);
    await field(create, "Slug").fill(original);
    const term = await waitForPost("/api/v1/taxonomy/terms", 201, () => button(create, "Add new category").click());
    const endpoint = `/api/v1/taxonomy/terms/${term.term_id}/translations`;
    // An existing localization in any spelling of its locale is kept.
    const duplicate = await page.evaluate(async ({endpoint, label, slug}) => {
      const response = await fetch(endpoint, {method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({locale:"EN", label, slug})});
      return (await response.json()).type;
    }, {endpoint, label:ukrainian, slug:reserved});
    assert.equal(duplicate, "urn:pressprout:problem:taxonomy-translation-exists");

    // The Ukrainian tab of a term without that language adds the translation.
    await page.goto(new URL(`/admin/taxonomies/category/${term.term_id}?locale=uk`, page.url()).href);
    await visible(page.getByText(`“${english}” has no Українська translation yet.`, {exact:true}));
    await field(editor, "Name").fill(ukrainian);
    await field(editor, "Slug").fill(reserved);
    const post = status => waitForPost(endpoint, status, () => button(editor, "Add translation").click());
    assert.equal((await post(409)).type, "urn:pressprout:problem:conflict");
    await visible(page.getByText(/slug is already used in this language/i));
    assert.equal(await field(editor, "Slug").inputValue(), reserved);
    await field(editor, "Slug").fill(translated);
    const created = await post(201);
    assert.deepEqual(created, {term_id:term.term_id, kind:"category", locale:"uk", label:ukrainian, slug:translated});
    await visible(page.getByText("Translation added.", {exact:true}));
    assert.equal(await field(editor, "Name").inputValue(), ukrainian);
    await visible(languages.getByRole("link", {name:archive("en",original), exact:true}));
    const reader = await browser.newPage({locale: "en-US"});
    const ukrainianLink = languages.getByRole("link", {name:archive("uk",translated), exact:true});
    assert.equal((await reader.goto(await ukrainianLink.getAttribute("href")))?.status(), 200);
    await visible(reader.getByRole("heading", {name:ukrainian, exact:true}));

    // Unsaved edits keep the reader on the language until they choose to leave.
    const editEnglish = languages.getByRole("link", {name:`Edit the English translation: ${english}`, exact:true});
    await field(editor, "Name").fill(`${ukrainian} draft`);
    page.once("dialog", dialog => dialog.dismiss());
    await editEnglish.click();
    assert.equal(await field(editor, "Name").inputValue(), `${ukrainian} draft`);
    await field(editor, "Name").fill(ukrainian);
    await editEnglish.click();
    await page.waitForURL(/locale=en$/);
    assert.equal(await field(editor, "Name").inputValue(), english);
    const rename = async slug => {
      await field(editor, "Slug").fill(slug);
      await button(editor, "Update").click();
      await visible(page.getByText("Category updated.", {exact:true}));
    };
    await rename(newEnglish);
    const aliases = page.getByRole("region", {name:"Archive addresses", exact:true});
    await visible(aliases.getByRole("link", {name:archive("en",original), exact:true}));
    await languages.getByRole("link", {name:`Edit the Українська translation: ${ukrainian}`, exact:true}).click();
    await page.waitForURL(/locale=uk$/);
    await visible(aliases.getByText("No previous addresses.", {exact:true}));
    await rename(newUkrainian);
    await visible(aliases.getByRole("link", {name:archive("uk",translated), exact:true}));
    assert.equal(await aliases.getByRole("link", {name:archive("en",original), exact:true}).count(), 0);
    await visible(languages.getByRole("link", {name:archive("en",newEnglish), exact:true}));

    await openMenuEntry(page, "All articles");
    await button(page, "New article").click();
    await field(page, "Content type").selectOption({label:"Book"});
    await field(page, "Locale").fill("uk");
    await field(page, "Title").fill("Translated menu fixture");
    await field(page, "Slug").fill(base);
    await button(page, "Create draft").click();
    await visible(page.getByText("Draft created.", {exact:true}));
    const route = `/uk/${base}`;
    await field(page, "Path").fill(route);
    await button(page, "Publish").click();
    await visible(page.getByText("Publication updated.", {exact:true}));
    await openMenuEntry(page, "Menus");
    await openMenu(page, "uk", "primary");
    const menuLabel = "Маршрут українською";
    const menuCategories = await menuSource(page, "Categories");
    await menuCategories.getByRole("tab", {name:"View all", exact:true}).click();
    await visible(menuCategories.getByRole("checkbox", {name:ukrainian, exact:true}));
    assert.equal(await menuCategories.getByRole("checkbox", {name:new RegExp(english)}).count(), 0);
    const ukrainianItem = await addMenuTerm(page, "Categories", ukrainian);
    await field(await itemSettings(ukrainianItem), "Navigation label").fill(menuLabel);
    const localizedSave = putMenu(page, "uk");
    await saveMenuButton(page).click();
    const localized = await localizedSave;
    assert.equal(localized.status(), 200);
    assert.equal((await localized.json()).entries.at(-1).term_id, term.term_id);
    await menuSaved(page);
    assert.equal((await reader.goto(new URL(route,publicSite).href))?.status(), 200);
    const publicLink = reader.getByRole("link", {name:menuLabel, exact:true});
    assert.equal(new URL(await publicLink.getAttribute("href"),publicSite).pathname, archive("uk",newUkrainian));
    await publicLink.click();
    await visible(reader.getByRole("heading", {name:ukrainian, exact:true}));
    assert.equal(new URL(reader.url()).pathname, archive("uk",newUkrainian));
  } finally { await browser.close(); }
});

test("WordPress attribution is visible and read-only across revisions", {timeout: 90000}, async () => {
  const {admin, password, browser} = await openBrowserFixture();
  try {
    const fixture = JSON.parse(process.env.PRESSPROUT_BROWSER_ATTRIBUTION);
    assert.notEqual(fixture.original.author_id, fixture.corrected.author_id);
    const editor = await browser.newPage({locale: "en-US"});
    const publisher = await browser.newPage({locale: "en-US"});
    for (const [page, account] of [[editor, "browser-editor"], [publisher, "browser-publisher"]]) {
      page.setDefaultTimeout(9000);
      await openEditorialSession(page, admin, account, password);
      const list = await articleLibrary(page);
      await field(list, "Search articles").fill(fixture.title);
      await button(list, "Search").click();
      await list.getByRole("link", {name:fixture.title, exact:true}).click();
      const panel = page.getByRole("region", {name:"WordPress attribution", exact:true});
      await openDisclosure(page, "WordPress attribution");
      await visible(panel.getByText(fixture.corrected.author_id, {exact:true}));
      const date = panel.locator("time");
      await visible(date);
      assert.equal(await date.getAttribute("datetime"), fixture.corrected.published_at);
      assert.equal(await date.textContent(), fixture.corrected.published_at);
      assert.equal(await panel.locator("input, select, textarea").count(), 0);
    }
    assert.equal(await button(publisher, "Save draft").count(), 0);

    const history = editor.locator(".ps-revisions-box");
    await field(history, "Compare with saved draft").selectOption("1");
    await field(history, "Compare against").selectOption("2");
    const comparisonValue = label => history.locator("dt").filter({hasText:new RegExp(`^${label}$`)}).locator("xpath=following-sibling::dd");
    for (const [label, expected] of [
      ["Selected mapped author ID", fixture.original.author_id],
      ["Comparison mapped author ID", fixture.corrected.author_id],
      ["Selected WordPress publication date", fixture.original.published_at],
      ["Comparison WordPress publication date", fixture.corrected.published_at],
    ]) {
      const value = comparisonValue(label);
      await visible(value);
      assert.equal(await value.textContent(), expected);
    }

    async function tryOverwrite(page) {
      return page.evaluate(async ({title, original}) => {
        const list = await fetch("/api/v1/content?q=" + encodeURIComponent(title)).then(response => response.json());
        const id = list.items.find(item => item.title === title).content_id;
        const endpoint = `/api/v1/content/${id}`;
        const latest = await fetch(endpoint);
        const etag = latest.headers.get("ETag");
        const {slug, body, values, term_ids, wordpress_attribution} = await latest.json();
        const write = await fetch(endpoint, {method:"PUT", headers:{"Content-Type":"application/json", "If-Match":etag},
          body:JSON.stringify({title, slug, body, values, term_ids, wordpress_attribution:original})});
        const reread = await fetch(endpoint);
        return {status:write.status, etag, afterETag:reread.headers.get("ETag"),
          before:wordpress_attribution, after:(await reread.json()).wordpress_attribution};
      }, fixture);
    }
    for (const [page, status] of [[publisher, 403], [editor, 400]]) {
      const outcome = await tryOverwrite(page);
      assert.equal(outcome.status, status);
      assert.equal(outcome.afterETag, outcome.etag);
      assert.deepEqual(outcome.before, fixture.corrected);
      assert.deepEqual(outcome.after, fixture.corrected);
    }
    await field(editor, "Title").fill(fixture.title + " locally edited");
    const saved = editor.waitForResponse(response => response.request().method() === "PUT" &&
      /^\/api\/v1\/content\/[^/]+$/.test(new URL(response.url()).pathname));
    await button(editor, "Save draft").click();
    const result = await saved;
    assert.equal(result.status(), 200);
    assert.deepEqual((await result.json()).wordpress_attribution, fixture.corrected);
    await visible(editor.getByText("Draft saved.", {exact:true}));

    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Book"});
    await field(editor, "Title").fill("Native attribution control");
    await field(editor, "Slug").fill(`native-attribution-${randomUUID().slice(0, 8)}`);
    await button(editor, "Create draft").click();
    await visible(editor.getByText("Draft created.", {exact:true}));
    assert.equal(await editor.getByText("WordPress attribution", {exact:true}).count(), 0);
  } finally { await browser.close(); }
});

test("WordPress discussion moderation preserves text, scope, and versions", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  const title = "Imported discussion browser fixture";
  const author = "Discussion reply";
  const parentAuthor = "Discussion parent";
  const parentBody = "Opening hours question.";
  const body = '<strong data-discussion-fixture="text">Imported markup</strong>';
  const articlePath = "/en/discussion-fixture";
  const articleURL = new URL(articlePath, publicSite).href;
  const panel = page => page.locator(".ps-discussion-box");
  const reply = desk => desk.getByRole("listitem").filter({hasText:author});
  const open = async page => {
    const articles = await articleLibrary(page);
    await field(articles, "Search articles").fill(title);
    await button(articles, "Search").click();
    await articles.getByRole("link", {name:title, exact:true}).click();
    await visible(field(page, "Title"));
  };
  try {
    const editor = await browser.newPage({locale: "en-US"});
    const moderator = await browser.newPage({locale: "en-US"});
    const publisher = await browser.newPage({locale: "en-US"});
    const localEditor = await browser.newPage({locale: "en-US"});
    for (const [page, account] of [[editor, "browser-editor"], [moderator, "browser-discussion-moderator"],
      [publisher, "browser-publisher"], [localEditor, "browser-local-editor"]]) {
      page.setDefaultTimeout(9000);
      await openEditorialSession(page, admin, account, password);
    }
    // The Discussion box loads its comments as the editor opens.
    const initial = editor.waitForResponse(response => response.request().method() === "GET" &&
      /\/api\/v1\/content\/[^/]+\/discussion$/.test(new URL(response.url()).pathname));
    await open(editor);
    await open(moderator);
    await open(publisher);
    assert.equal(await panel(publisher).count(), 0);
    assert.equal(await button(moderator, "Save draft").count(), 0);

    const desk = panel(editor);
    const response = await initial;
    assert.equal(response.status(), 200);
    const path = new URL(response.url()).pathname;
    const {items, next} = await response.json();
    const entry = items.find(item => item.author_name === author);
    const parent = items.find(item => item.author_name === parentAuthor);
    assert.equal(entry.parent_id, parent.id);
    assert.equal(entry.kind, "pingback");
    assert.equal(entry.body, body);
    assert.equal(items.length, 20);
    assert.ok(next);
    await visible(reply(desk).getByText(body, {exact:true}));
    await visible(reply(desk).getByText(/Reply to Discussion parent/));
    await visible(reply(desk).getByText(/Pingback · Pending/));
    assert.equal(await desk.locator("[data-discussion-fixture]").count(), 0);

    await button(desk, "Next discussion page").click();
    await visible(desk.getByText(/^Discussion backlog/).first());
    assert.equal(await desk.getByRole("listitem").count(), 2);
    assert.equal(await reply(desk).count(), 0);
    await button(desk, "Previous discussion page").click();
    await visible(reply(desk).getByText(body, {exact:true}));

    const status = (page, endpoint) => page.evaluate(async endpoint => (await fetch(endpoint)).status, endpoint);
    assert.equal(await status(publisher, path), 403);
    assert.equal(await status(localEditor, path), 404);
    const signedOut = await browser.newPage({locale: "en-US"});
    signedOut.setDefaultTimeout(9000);
    assert.equal((await signedOut.goto(new URL(path, admin).href))?.status(), 401);
    assert.equal(await status(editor, path + "?status=bogus"), 422);

    await field(publisher, "Path").fill(articlePath);
    await button(publisher, "Publish").click();
    await visible(publisher.getByText("Publication updated.", {exact:true}));
    assert.equal((await signedOut.goto(articleURL))?.status(), 200);
    await visible(signedOut.getByRole("heading", {name:title, exact:true}));
    // The article template declares optional services, so the consent banner asks first.
    await signedOut.getByRole("button", {name:"Reject optional", exact:true}).click();
    await signedOut.getByRole("link", {name:"Discussion", exact:true}).click();
    await visible(signedOut.getByRole("heading", {name:"Discussion", exact:true}));
    const discussionURL = new URL(`/_pressprout/discussion/${path.split("/")[4]}`, publicSite).href;
    assert.equal(signedOut.url(), discussionURL);
    await visible(signedOut.getByText(parentBody, {exact:true}));
    assert.equal(await signedOut.getByText(author, {exact:true}).count(), 0);
    assert.equal(await signedOut.getByText(/^Older pending comment/).count(), 0);

    const moderatorDesk = panel(moderator);
    await field(reply(moderatorDesk), `Moderation status for ${author}`).selectOption("spam");
    const saved = moderator.waitForResponse(response => response.request().method() === "PUT" &&
      new URL(response.url()).pathname === `${path}/${entry.id}`);
    await button(reply(moderatorDesk), "Update discussion status").click();
    const update = await saved;
    assert.equal(update.status(), 200);
    assert.equal(update.headers().etag, `"${entry.version + 1}"`);
    assert.equal((await update.json()).status, "spam");
    await visible(moderatorDesk.getByText("Discussion status updated.", {exact:true}));
    await visible(reply(moderatorDesk).getByText(/Pingback · Spam/));
    assert.equal((await signedOut.reload())?.status(), 200);
    assert.equal(await signedOut.getByText(author, {exact:true}).count(), 0);

    await field(reply(desk), `Moderation status for ${author}`).selectOption("approved");
    const stale = editor.waitForResponse(response => response.request().method() === "PUT" && new URL(response.url()).pathname === `${path}/${entry.id}`);
    await button(reply(desk), "Update discussion status").click();
    assert.equal((await stale).status(), 412);
    await visible(desk.getByText(/This comment changed while you were reviewing it/));
    await visible(reply(desk).getByText(/Pingback · Spam/));
    await field(desk, "Discussion status filter").selectOption("spam");
    await visible(reply(desk).getByText(body, {exact:true}));
    await visible(reply(desk).getByText(/Reply to Discussion parent/));
    assert.equal(await desk.getByRole("listitem").count(), 1);

    const noVersion = await editor.evaluate(async endpoint => (await fetch(endpoint, {method:"PUT", headers:{"Content-Type":"application/json"},
      body:JSON.stringify({status:"approved"})})).status, `${path}/${entry.id}`);
    assert.equal(noVersion, 428);
    await field(reply(desk), `Moderation status for ${author}`).selectOption("approved");
    await button(reply(desk), "Update discussion status").click();
    await visible(desk.getByText("Discussion status updated.", {exact:true}));
    assert.equal(await reply(desk).count(), 0);
    await field(desk, "Discussion status filter").selectOption("approved");
    await visible(reply(desk).getByText(/Pingback · Approved/));
    const approved = await signedOut.reload();
    assert.equal(approved?.status(), 200);
    assert.equal(approved?.headers()["cache-control"], "no-store");
    await visible(signedOut.getByText(body, {exact:true}));
    await visible(signedOut.getByText(`Reply to ${parentAuthor}`, {exact:true}));
    assert.equal(await signedOut.locator("[data-discussion-fixture]").count(), 0);

    const parentRow = desk.getByRole("listitem").filter({hasText:parentBody});
    await field(parentRow, `Moderation status for ${parentAuthor}`).selectOption("trash");
    await button(parentRow, "Update discussion status").click();
    await parentRow.waitFor({state:"detached"});
    assert.equal((await signedOut.reload())?.status(), 200);
    await visible(signedOut.getByText(body, {exact:true}));
    assert.equal(await signedOut.getByText(parentBody, {exact:true}).count(), 0);
    assert.equal(await signedOut.getByText(parentAuthor, {exact:false}).count(), 0);
    assert.ok(!(await signedOut.content()).includes(parent.id));
    const backlink = signedOut.getByRole("link", {name:"Back to article", exact:true});
    assert.equal(await backlink.getAttribute("href"), articleURL);
    await backlink.click();
    await visible(signedOut.getByRole("heading", {name:title, exact:true}));
    assert.equal(signedOut.url(), articleURL);
  } finally { await browser.close(); }
});

test("Native visitor discussion uses the no-JavaScript form and scoped moderation", {timeout: 90000}, async () => {
  const {admin, publicSite, password, browser} = await openBrowserFixture();
  try {
    const editor = await browser.newPage({locale: "en-US"});
    const moderator = await browser.newPage({locale: "en-US"});
    const publisher = await browser.newPage({locale: "en-US"});
    const otherLocale = await browser.newPage({locale: "en-US"});
    const reader = await browser.newPage({locale: "en-US", javaScriptEnabled:false});
    for (const [page, account] of [[editor, "browser-discussion-editor"], [moderator, "browser-discussion-moderator"],
      [publisher, "browser-publisher"], [otherLocale, "browser-local-editor"]]) {
      page.setDefaultTimeout(9000);
      await openEditorialSession(page, admin, account, password);
    }
    reader.setDefaultTimeout(9000);
    const slug = `native-discussion-${randomUUID().slice(0, 8)}`;
    const title = `Native visitor discussion ${slug}`;
    const articlePath = `/en/${slug}`;
    const articleURL = new URL(articlePath, publicSite).href;
    const waitFor = (page, method, path) => page.waitForResponse(response =>
      response.request().method() === method && new URL(response.url()).pathname === path);
    await button(editor, "New article").click();
    await field(editor, "Content type").selectOption({label:"Book"});
    assert.equal(await field(editor, "Locale").inputValue(), "en");
    await field(editor, "Title").fill(title);
    await field(editor, "Slug").fill(slug);
    const created = waitFor(editor, "POST", "/api/v1/content");
    await button(editor, "Create draft").click();
    const draft = await (await created).json();
    const discussion = `/api/v1/content/${draft.content_id}/discussion`;
    const policyPath = discussion + "/policy";
    const policyURL = new URL(policyPath, admin).href;
    const publicPath = `/_pressprout/discussion/${draft.content_id}`;
    const publicURL = new URL(publicPath, publicSite).href;
    const feedURL = publicURL + "/feed.rss";
    const policy = (page, method = "GET", version, open = true) => page.request.fetch(policyURL, {
      method, headers: method === "PUT" ? {Origin:admin.origin, ...(version === undefined ? {} : {"If-Match":`"${version}"`})} : {},
      data: method === "PUT" ? {comments_open:open} : undefined,
    });
    for (const method of ["GET", "PUT"]) {
      for (const [page, expected] of [[reader, 401], [publisher, 403], [otherLocale, 404]]) {
        assert.equal((await policy(page, method, 0)).status(), expected);
      }
    }
    assert.equal((await policy(editor, "PUT")).status(), 428);
    const initial = await policy(moderator);
    assert.equal(initial.status(), 200);
    assert.equal(initial.headers().etag, '"0"');
    assert.deepEqual(await initial.json(), {comments_open:false, version:0});

    const openArticle = async page => {
      const articles = await articleLibrary(page);
      await field(articles, "Search articles").fill(title);
      await button(articles, "Search").click();
      await articles.getByRole("link", {name:title, exact:true}).click();
      await visible(field(page, "Title"));
    };
    await openArticle(publisher);
    await field(publisher, "Path").fill(articlePath);
    await button(publisher, "Publish").click();
    await visible(publisher.getByText("Publication updated.", {exact:true}));
    assert.equal((await reader.goto(articleURL))?.status(), 200);
    assert.equal(await reader.getByRole("link", {name:"Discussion", exact:true}).count(), 0);
    assert.equal((await reader.goto(publicURL))?.status(), 404);
    assert.equal((await reader.request.get(feedURL)).status(), 404);

    const openDesk = async page => {
      await page.locator("summary").filter({hasText:/^Discussion$/}).click();
      await visible(field(page, "Visitor comments"));
    };
    await openArticle(moderator);
    assert.equal(await button(moderator, "Save draft").count(), 0);
    await openDesk(editor);
    await openDesk(moderator);
    assert.equal(await field(editor, "Visitor comments").inputValue(), "closed");
    const opened = waitFor(moderator, "PUT", policyPath);
    await field(moderator, "Visitor comments").selectOption("open");
    await button(moderator, "Save discussion policy").click();
    const openedResponse = await opened;
    assert.equal(openedResponse.status(), 200);
    assert.equal(openedResponse.request().headers()["if-match"], '"0"');
    assert.equal(openedResponse.headers().etag, '"1"');
    await visible(moderator.getByText("Discussion policy saved.", {exact:true}));
    const stale = waitFor(editor, "PUT", policyPath);
    await button(editor, "Save discussion policy").click();
    const staleResponse = await stale;
    assert.equal(staleResponse.status(), 412);
    assert.equal(staleResponse.headers().etag, '"1"');
    await visible(editor.getByText(/Discussion policy changed/));
    await visible(field(editor, "Visitor comments"));
    assert.equal(await field(editor, "Visitor comments").inputValue(), "open");

    await reader.goto(articleURL);
    await reader.getByRole("link", {name:"Discussion", exact:true}).click();
    assert.equal(reader.url(), publicURL);
    assert.equal(await reader.locator('head link[rel="alternate"][type="application/rss+xml"]').getAttribute("href"), feedURL);
    assert.equal(await reader.getByRole("link", {name:"Discussion RSS feed", exact:true}).getAttribute("href"), feedURL);
    const readFeed = async () => {
      const response = await reader.request.get(feedURL);
      assert.equal(response.status(), 200);
      assert.match(response.headers()["content-type"], /^application\/rss\+xml\b/);
      assert.equal(response.headers()["cache-control"], "no-store");
      return response.text();
    };
    const topForm = reader.getByRole("region", {name:"Leave a comment", exact:true});
    const author = "Native visitor";
    const body = '<b data-native-visitor>Native comment as text</b>';
    const replyAuthor = "Native visitor reply";
    const replyBody = "A reply from the visitor.";
    const submit = async (form, name, message) => {
      await field(form, "Display name").fill(name);
      await field(form, "Comment").fill(message);
      const response = waitFor(reader, "POST", publicPath);
      await button(form, "Submit for moderation").click();
      const posted = await response;
      assert.equal(posted.status(), 303);
      assert.equal(posted.headers().location, publicPath + "?submitted=1");
      await visible(reader.getByRole("status").filter({hasText:"Thank you. Your comment is awaiting moderation."}));
      assert.equal(await reader.getByText(message, {exact:true}).count(), 0);
    };
    const approve = async (name, message) => {
      const row = moderator.getByRole("listitem").filter({hasText:message});
      await field(moderator, "Discussion status filter").selectOption("pending");
      await visible(row.getByText(message, {exact:true}));
      const pending = await moderator.request.get(new URL(discussion + "?status=pending", admin).href);
      const entry = (await pending.json()).items.find(item => item.author_name === name);
      assert.ok(entry);
      const pendingURL = publicURL + "/comments/" + entry.id;
      assert.equal((await reader.request.get(pendingURL)).status(), 404);
      assert.ok(!(await readFeed()).includes(`<link>${pendingURL}</link>`));
      await field(row, `Moderation status for ${name}`).selectOption("approved");
      await button(row, "Update discussion status").click();
      await row.waitFor({state:"detached"});
      await field(moderator, "Discussion status filter").selectOption("");
      await reader.goto(publicURL);
      await visible(reader.getByText(message, {exact:true}));
    };
    await submit(topForm, author, body);
    await approve(author, body);
    assert.equal(await reader.locator("[data-native-visitor]").count(), 0);
    const parent = reader.getByRole("listitem").filter({hasText:body});
    const permalink = parent.getByRole("link", {name:"Comment permalink", exact:true});
    const parentURL = new URL(await permalink.getAttribute("href"), publicSite).href;
    assert.ok((await readFeed()).includes(`<link>${parentURL}</link>`));
    await permalink.click();
    assert.equal(reader.url(), parentURL);
    assert.equal(await reader.locator('head link[rel="canonical"]').getAttribute("href"), parentURL);
    assert.equal(await reader.getByRole("link", {name:"All comments", exact:true}).getAttribute("href"), publicURL);
    await parent.locator("summary").click();
    const replyForm = parent.locator("form");
    assert.equal(await replyForm.locator('[name="parent_id"]').inputValue(), (await parent.getAttribute("id")).slice("comment-".length));
    await submit(replyForm, replyAuthor, replyBody);
    await approve(replyAuthor, replyBody);
    await visible(reader.getByRole("listitem").filter({hasText:replyBody}).getByText(`Reply to ${author}`, {exact:true}));
    assert.ok((await readFeed()).includes(replyBody));

    const archiveURL = new URL("/_pressprout/en/archive", publicSite).href;
    const allCommentsFeedURL = new URL("/_pressprout/discussion/feed.rss", publicSite).href;
    const englishCommentsFeedURL = new URL("/_pressprout/discussion/feeds/en.rss", publicSite).href;
    const recentCommentsURL = new URL("/_pressprout/discussion/recent", publicSite).href;
    const discoverFeed = url =>
      reader.locator(`head link[rel="alternate"][type="application/rss+xml"][href="${url}"]`);
    assert.equal((await reader.goto(archiveURL))?.status(), 200);
    await visible(reader.locator("main.archive"));
    for (const [url, label] of [[englishCommentsFeedURL, "Recent comments (en)"],
      [allCommentsFeedURL, "Recent comments (all languages)"]]) {
      assert.equal(await discoverFeed(url).count(), 1);
      const subscription = reader.getByRole("link", {name:label, exact:true});
      await visible(subscription);
      assert.equal(await subscription.getAttribute("href"), url);
      const response = await reader.request.get(url);
      assert.equal(response.status(), 200);
      assert.match(response.headers()["content-type"], /^application\/rss\+xml\b/);
      assert.ok((await response.text()).includes(`<link>${parentURL}</link>`));
    }
    const recentPage = await reader.goto(recentCommentsURL);
    assert.equal(recentPage?.status(), 200);
    assert.equal(recentPage?.headers()["cache-control"], "no-store");
    await visible(reader.locator("main.archive").getByRole("heading", {name:"Recent comments", exact:true}));
    assert.equal(await discoverFeed(allCommentsFeedURL).count(), 1);
    const recentSubscription = reader.getByRole("link", {name:"Recent comments (all languages) RSS", exact:true});
    await visible(recentSubscription);
    assert.equal(await recentSubscription.getAttribute("href"), allCommentsFeedURL);
    const recentComment = reader.locator("main.archive li").filter({hasText:body});
    await visible(recentComment.getByText(body, {exact:true}));
    assert.equal(await recentComment.getByRole("link", {name:`${author} — ${title}`, exact:true}).getAttribute("href"), parentURL);
    assert.equal(await reader.locator("[data-native-visitor]").count(), 0);
    const publishedDate = recentComment.locator("time");
    await visible(publishedDate);
    const dateTime = await publishedDate.getAttribute("datetime");
    assert.match(dateTime, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    assert.equal(await publishedDate.textContent(), dateTime.slice(0, 10));
    await reader.goto(publicURL);

    await field(topForm, "Display name").fill("Stale visitor");
    await field(topForm, "Comment").fill("This stale form should never publish.");
    const closed = waitFor(editor, "PUT", policyPath);
    await field(editor, "Visitor comments").selectOption("closed");
    await button(editor, "Save discussion policy").click();
    const closedResponse = await closed;
    assert.equal(closedResponse.status(), 200);
    assert.equal(closedResponse.headers().etag, '"2"');
    const stalePost = waitFor(reader, "POST", publicPath);
    await button(topForm, "Submit for moderation").click();
    assert.equal((await stalePost).status(), 404);
    assert.equal((await reader.goto(publicURL))?.status(), 200);
    await visible(reader.getByText(replyBody, {exact:true}));
    await visible(reader.getByText("Discussion is closed.", {exact:true}));
    assert.equal(await reader.locator('form[method="post"]').count(), 0);
    assert.equal((await reader.goto(parentURL))?.status(), 200);
    await visible(reader.getByText(body, {exact:true}));
    assert.equal(await reader.getByText(replyBody, {exact:true}).count(), 0);
    assert.equal(await reader.locator('form[method="post"]').count(), 0);
    assert.ok((await readFeed()).includes(`<link>${parentURL}</link>`));
    const pending = await moderator.request.get(new URL(discussion + "?status=pending", admin).href);
    assert.deepEqual((await pending.json()).items, []);
  } finally { await browser.close(); }
});
