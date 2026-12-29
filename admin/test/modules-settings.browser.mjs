import assert from "node:assert/strict";
import test from "node:test";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, operatorSession, editorSession} from "./analytics-fixture.mjs";

// Settings › Modules against a mocked API: each built-in module with its switch and status, a
// refused change, and the menu following the session after a change.
const module = (id, on, extra = {}) => ({id, title: id, description: "", dependencies: [], default: false, server_config: [], on, configured: true, ...extra});

function modulesModel() {
  return {
    modules: [
      module("forms", true, {capability: "forms"}),
      module("downloads", true, {capability: "downloads", configured: false, server_config: ["private-files-dir", "download-grant-key-file"]}),
      module("api-keys", true),
      module("agents", true, {dependencies: ["api-keys"], capability: "agents", server_config: ["remote-mcp-config-file"]}),
      module("sections", false),
    ],
    compiled: [{id: "core.content", kind: "host", enabled: true}, {id: "library.resource-tools", kind: "compiled", version: "1.0.0", enabled: true}],
  };
}

test("operators switch built-in modules and the menu follows", {timeout: 60_000}, async () => {
  const session = {...operatorSession, modules: ["forms", "downloads", "api-keys", "agents"]};
  const {browser, page, errors} = await openDesk({session});
  const state = modulesModel();
  const writes = [];
  try {
    await page.route(origin + "/api/v1/site/modules", route => route.fulfill({json: state}));
    await page.route(origin + "/api/v1/site/modules/*", async route => {
      const id = new URL(route.request().url()).pathname.split("/").pop();
      const body = route.request().postDataJSON();
      writes.push({id, body});
      if (id === "api-keys" && !body.on) {
        return route.fulfill({status: 409, contentType: "application/problem+json",
          body: JSON.stringify({type: "urn:pressprout:problem:module-required", status: 409, title: "The Agents module needs the Integration keys module."})});
      }
      state.modules = state.modules.map(item => item.id === id ? {...item, on: body.on} : item);
      session.modules = state.modules.filter(item => item.on).map(item => item.id);
      return route.fulfill({json: state});
    });
    await page.goto(origin + "/admin/settings/modules");
    await page.getByRole("heading", {name: "Modules", exact: true}).waitFor();
    const row = id => page.locator(`[data-module="${id}"]`);
    assert.equal(await row("downloads").locator("[data-status]").textContent(), "On, needs server configuration");
    assert.equal(await row("forms").locator("[data-status]").textContent(), "On");
    assert.equal(await row("sections").locator("[data-status]").textContent(), "Off");
    await page.getByText("Needs Integration keys.", {exact: false}).waitFor();
    await page.getByText("Server settings: --private-files-dir and --download-grant-key-file.", {exact: false}).waitFor();
    await page.getByText("library.resource-tools", {exact: true}).waitFor();
    // The Forms section holds the Contributions screen: it leaves the menu once the module is off.
    const forms = page.locator(".rc-admin-menu-section").filter({has: page.locator('.rc-admin-menu-sub a[href="/admin/contributions"]')});
    assert.equal(await forms.locator(".rc-admin-menu-top").textContent(), "Forms");
    await page.getByRole("switch", {name: "Turn Forms off"}).click();
    await page.getByText("Forms is off.", {exact: true}).waitFor();
    assert.deepEqual(writes, [{id: "forms", body: {on: false}}]);
    await forms.waitFor({state: "detached"});
    assert.equal(await page.locator('nav a[href="/admin/contributions"], nav a[href="/admin/tools/forms"]').count(), 0);
    assert.equal(await row("forms").locator("[data-status]").textContent(), "Off");
    // A refused change keeps the state and says why.
    await page.getByRole("switch", {name: "Turn Integration keys off"}).click();
    await page.getByText("Could not change the module.", {exact: false}).waitFor();
    assert.equal(await page.getByRole("switch", {name: "Turn Integration keys off"}).isChecked(), true);
    await page.getByRole("switch", {name: "Turn Site sections on"}).click();
    await page.getByText("Site sections is on.", {exact: true}).waitFor();
    assert.deepEqual(writes.map(write => write.id), ["forms", "api-keys", "sections"]);
    assert.deepEqual(errors, []);
    if (process.env.PRESSPROUT_TEST_ARTIFACT_DIR) {
      await mkdir(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, {recursive: true});
      await page.screenshot({path: join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, "modules-desktop.png"), fullPage: true});
      await page.setViewportSize({width: 390, height: 844});
      await page.screenshot({path: join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, "modules-mobile.png"), fullPage: true});
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    }
  } finally {
    await browser.close();
  }
});

test("editors cannot open Settings › Modules", {timeout: 60_000}, async () => {
  const {browser, page, requests} = await openDesk({session: editorSession});
  try {
    await page.goto(origin + "/admin/settings/modules");
    await page.locator("main").waitFor();
    assert.equal(await page.getByRole("heading", {name: "Modules", exact: true}).count(), 0);
    assert.equal(requests.some(value => value.includes("/api/v1/site/modules")), false);
  } finally {
    await browser.close();
  }
});
