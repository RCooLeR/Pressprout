// The desk asks before an article goes live with pictures that visitors cannot see yet.
import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";

const type = {type_id: id(301), namespace: "core", key: "post", label: "Post", fields: []};
const cover = {version_id: id(71), placement: "cover", can_prepare: true, name: "harbour.jpg"};
const inText = {version_id: id(72), placement: "content", can_prepare: true, name: "crane.png"};

async function fixture({pictures, session = operatorSession, refuse}) {
  const desk = await openDesk({session: {...session, site_languages: {default: "en", locales: ["en"]}}, viewport: {width: 1440, height: 900}});
  const article = {content_id: id(400), type_id: type.type_id, locale: "en", title: "Harbour", slug: "harbour", body: [], values: [], version: 3,
    draft_revision: 2, schema_version: 1, published_revision: 0, visibility: "public"};
  const missing = [...pictures], writes = [];
  await desk.page.route(origin + "/api/v1/types**", route => route.fulfill({json: route.request().url().endsWith(type.type_id) ? {version: 1, definition: type} : {items: [type]}}));
  await desk.page.route(origin + "/api/v1/media/versions/*/*-rendition", route => {
    const [version, kind] = new URL(route.request().url()).pathname.split("/").slice(-2);
    writes.push(`${kind} ${version}`);
    if (refuse === version) return route.fulfill({status: 422, json: {title: "Unsupported", detail: "The image cannot be decoded."}});
    missing.splice(missing.findIndex(picture => picture.version_id === version), 1);
    return route.fulfill({json: {}});
  });
  await desk.page.route(origin + "/api/v1/content**", route => {
    const request = route.request(), path = new URL(request.url()).pathname;
    if (path.endsWith("/revisions/2/unprepared-pictures")) return route.fulfill({json: {items: missing}});
    if (path.endsWith("/publication")) {
      writes.push(`publish ${request.postDataJSON().revision}`);
      Object.assign(article, {version: 4, published_revision: 2, path: "/harbour/"});
      return route.fulfill({json: article});
    }
    if (path.endsWith("/schedule")) {
      if (request.method() !== "PUT") return route.fulfill({status: 204});
      writes.push(`schedule ${request.postDataJSON().revision}`);
      return route.fulfill({json: {...request.postDataJSON(), state: "pending", generation: 1, warnings: missing.length ? ["cover-not-prepared", "content-pictures-not-prepared"] : undefined}});
    }
    if (path === `/api/v1/content/${article.content_id}`) return route.fulfill({json: article});
    return route.fulfill({json: {items: []}});
  });
  await desk.page.goto(origin + `/admin/articles/${article.content_id}`);
  await desk.page.getByLabel("Path", {exact: true}).fill("/harbour/");
  const publish = () => desk.page.getByRole("button", {name: "Publish", exact: true}).click();
  return {...desk, article, writes, publish, dialog: desk.page.getByRole("dialog", {name: "Some pictures are not ready for visitors"})};
}

test("publishing prepares the pictures that visitors would miss", async () => {
  const {browser, page, writes, publish, dialog, errors} = await fixture({pictures: [cover, inText]});
  try {
    await publish();
    await dialog.waitFor();
    assert.deepEqual(await dialog.getByRole("listitem").allInnerTexts(), ["harbour.jpg — Featured image", "crane.png — Picture in the article"]);
    assert.deepEqual(writes, []);
    await dialog.getByRole("button", {name: "Prepare and continue"}).click();
    await page.getByText("Publication updated.").waitFor();
    assert.deepEqual(writes, [`featured-rendition ${cover.version_id}`, `inline-rendition ${inText.version_id}`, "publish 2"]);
    assert.equal(await dialog.count(), 0);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("canceling publishes nothing, and an article can go live without its pictures", async () => {
  const {browser, page, writes, publish, dialog, errors} = await fixture({pictures: [cover]});
  const alerts = () => page.locator(".ps-article-editor [role=alert]").allInnerTexts();
  try {
    const before = await alerts();
    await publish();
    await dialog.getByRole("button", {name: "Cancel"}).click();
    await dialog.waitFor({state: "detached"});
    assert.deepEqual(writes, []);
    assert.deepEqual(await alerts(), before);
    await publish();
    await dialog.getByRole("button", {name: "Continue without them"}).click();
    await page.getByText("Publication updated.").waitFor();
    assert.deepEqual(writes, ["publish 2"]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("a picture that cannot be prepared keeps the question open", async () => {
  const {browser, page, writes, publish, dialog, errors} = await fixture({pictures: [cover, inText], refuse: inText.version_id});
  try {
    await publish();
    await dialog.getByRole("button", {name: "Prepare and continue"}).click();
    await dialog.getByRole("alert").waitFor();
    assert.match(await dialog.getByRole("alert").innerText(), /Could not prepare “crane\.png”\./);
    assert.deepEqual(await dialog.getByRole("listitem").allInnerTexts(), ["crane.png — Picture in the article"]);
    assert.equal(writes.includes("publish 2"), false);
    await dialog.getByRole("button", {name: "Continue without them"}).click();
    await page.getByText("Publication updated.").waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("somebody without media rights sees whom to ask and can still publish", async () => {
  const {browser, page, writes, publish, dialog, errors} = await fixture({pictures: [{...cover, can_prepare: false}, {...inText, can_prepare: false, name: undefined}]});
  try {
    await publish();
    await dialog.getByText("Ask somebody with media rights.", {exact: false}).waitFor();
    assert.deepEqual(await dialog.getByRole("listitem").allInnerTexts(), ["harbour.jpg — Featured image", "Picture without a visible name — Picture in the article"]);
    assert.equal(await dialog.getByRole("button", {name: "Prepare and continue"}).count(), 0);
    await dialog.getByRole("button", {name: "Continue without them"}).click();
    await page.getByText("Publication updated.").waitFor();
    assert.deepEqual(writes, ["publish 2"]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("a schedule asks too and names what stays missing", async () => {
  const {browser, page, writes, dialog, errors} = await fixture({pictures: [cover, inText]});
  try {
    await page.locator(".ps-schedule summary").click();
    await page.locator('.ps-schedule input[type="datetime-local"]').first().fill("2099-06-01T09:00");
    const plan = page.locator(".ps-schedule").getByRole("button", {name: /^Schedule/});
    await plan.click();
    await dialog.getByRole("button", {name: "Cancel"}).click();
    assert.deepEqual(writes, []);
    await plan.click();
    await dialog.getByRole("button", {name: "Continue without them"}).click();
    await page.getByText("The featured image is not prepared for the public site", {exact: false}).waitFor();
    await page.getByText("Some pictures in the article are not prepared for the public site", {exact: false}).waitFor();
    assert.deepEqual(writes, ["schedule 2"]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("approving an agent's publication asks about its pictures", async () => {
  const {browser, page, errors} = await openDesk({session: {...operatorSession, remote_mcp: true, capabilities: [...operatorSession.capabilities, "agents"]}});
  const request = {id: id(40), account: "olena", client_name: "Claude", operation: "publish", content_id: id(400), locale: "en", title: "Harbour",
    arguments: {revision: 2, path: "/harbour/", visibility: "public"}, status: "pending", created_at: "2026-01-01T00:00:00Z", expires_at: "2099-01-01T00:00:00Z", can_decide: true};
  const writes = [];
  try {
    await page.route(origin + "/api/v1/agents/requests?**", route => route.fulfill({json: {items: [request]}}));
    await page.route(origin + "/api/v1/agents/requests/*/*", route => { writes.push(new URL(route.request().url()).pathname.split("/").at(-1)); return route.fulfill({json: {status: "approved"}}); });
    await page.route(origin + "/api/v1/content/*/revisions/2/unprepared-pictures", route => route.fulfill({json: {items: [cover]}}));
    await page.goto(origin + "/admin/agents/requests");
    const dialog = page.getByRole("dialog", {name: "Some pictures are not ready for visitors"});
    await page.getByRole("button", {name: "Approve", exact: true}).click();
    await dialog.getByRole("button", {name: "Cancel"}).click();
    assert.deepEqual(writes, []);
    await page.getByRole("button", {name: "Approve", exact: true}).click();
    const decided = decision => page.waitForResponse(response => response.url().endsWith(decision));
    await Promise.all([decided("/approve"), dialog.getByRole("button", {name: "Continue without them"}).click()]);
    await Promise.all([decided("/reject"), page.getByRole("button", {name: "Reject", exact: true}).click()]);
    assert.deepEqual(writes, ["approve", "reject"]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
