import assert from "node:assert/strict";
import test from "node:test";
import {chromium} from "playwright";
import {openMenuEntry} from "./desk-menu.mjs";
import {article, calls, openDesk, origin, release, themeAPI} from "./themes-desk.mjs";

// Appearance → Themes on a mocked API under the admin CSP: the grid groups releases per theme,
// details describe child themes, every site-wide change is reviewed with its digest (including a
// stale generation), the history lists activations, and article previews still pick releases.
test("the themes grid, details, reviewed activation, rollback and history", {timeout: 90_000}, async () => {
  const archive10 = release("pressprout.archive", "1.10.0", "a");
  const archive2 = release("pressprout.archive", "1.2.0", "b");
  const layout = release("pressprout.layout", "2.0.0", "c");
  const archiveDetails = {name: "Archive Demo", author: "Pressprout", description: "Archive templates for category pages.\nIncludes a resource archive.",
    navigation: [{location: "primary", label: "Main menu", templates: ["archive.html"]}],
    templates: [{name: "archive.html", package: "pressprout.archive@1.10.0"}], locales: ["en", "uk"]};
  const api = themeAPI({
    releases: [archive10, archive2, layout],
    details: {
      "pressprout.archive@1.10.0": {...archiveDetails, screenshot: true},
      "pressprout.archive@1.2.0": archiveDetails,
      "pressprout.layout@2.0.0": {name: "Layout Demo", parents: [{...archive10, name: "Archive Demo"}],
        templates: [{name: "archive.html", package: "pressprout.archive@1.10.0"}, {name: "layout-field-dispatch.html", package: "pressprout.layout@2.0.0"}],
        partials: [{name: "credits.html", package: "pressprout.archive@1.10.0"}],
        navigation: [{location: "primary", label: "Main menu", templates: ["archive.html"]}, {location: "trail-menu", label: "Trail links", templates: ["single-resource.html"]}],
        layouts: [{key: "field-dispatch", label: "Field dispatch"}], locales: ["en", "uk"]},
    },
    selection: {generation: "9007199254740993", active: null, previous: null},
  });
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  let releaseWrite = () => {};
  try {
    const {page, errors} = await openDesk(browser, api, "administrator");
    const button = name => page.getByRole("button", {name, exact: true});
    const heading = name => page.getByRole("heading", {name, exact: true});
    await page.getByRole("navigation").getByRole("link", {name: "Themes", exact: true}).waitFor();
    assert.equal(calls(api, "administrator", "/api/v1/themes/releases", "GET").length, 0);
    await openMenuEntry(page, "Themes");
    await heading("Themes").waitFor();

    // One card per theme, the built-in theme active first; names and screenshots come from details.
    const cards = page.locator(".ps-theme-card h2");
    await page.locator('[data-theme-id="pressprout.layout"] h2').filter({hasText: "Layout Demo"}).waitFor();
    assert.deepEqual(await cards.allInnerTexts(), ["Active: Default theme", "Archive Demo", "Layout Demo"]);
    await page.locator('[data-theme-id="pressprout.archive"]').getByText("1.10.0 · 2 releases · by Pressprout", {exact: true}).waitFor();
    await page.locator('[data-theme-id="pressprout.layout"]').getByText("Child of Archive Demo 1.10.0", {exact: true}).waitFor();
    const screenshot = page.locator('[data-theme-id="pressprout.archive"] img');
    await screenshot.waitFor();
    assert.ok(await screenshot.evaluate(image => image.complete && image.naturalWidth > 0), "the same-origin screenshot loads under the CSP");
    assert.match(await screenshot.getAttribute("src"), /^\/api\/v1\/themes\/releases\/pressprout\.archive\/1\.10\.0\/screenshot\?digest=a{64}$/);
    assert.equal(calls(api, "administrator", "/api/v1/themes/releases/pressprout.archive/1.2.0", "GET").length, 0, "only the card's release is described");
    await page.getByRole("searchbox", {name: "Search installed themes"}).fill("layout");
    assert.deepEqual(await page.locator(".ps-theme-card").evaluateAll(items => items.map(item => item.dataset.themeId)), ["pressprout.layout"]);
    await page.getByRole("searchbox", {name: "Search installed themes"}).fill("");

    // Activation is reviewed with the exact digest and sent with the generation the reader saw.
    let allow;
    api.state.hold = new Promise(resolve => { allow = resolve; });
    releaseWrite = () => allow();
    await button("Activate Archive Demo").click();
    const review = page.getByRole("region", {name: "Review theme change", exact: true});
    await review.getByText(archive10.digest, {exact: true}).waitFor();
    const started = page.waitForRequest(request => request.method() === "PUT" && request.url().endsWith("/api/v1/themes/selection"));
    await review.getByRole("button", {name: "Activate this release", exact: true}).click();
    await started;
    await page.getByRole("combobox", {name: "Interface language", exact: true}).selectOption("uk");
    assert.equal(await button("Активувати цей випуск").isDisabled(), true);
    releaseWrite();
    await page.getByRole("status").filter({hasText: "Випуск теми активовано."}).waitFor();
    assert.deepEqual(calls(api, "administrator", "/api/v1/themes/selection", "PUT").map(({tag, body}) => ({tag, body})),
      [{tag: '"9007199254740993"', body: archive10}]);
    await page.getByRole("combobox", {name: "Мова інтерфейсу", exact: true}).selectOption("en");
    await page.locator('[data-theme-id="pressprout.archive"].is-active').waitFor();
    assert.equal(await page.locator(".ps-theme-card").first().getAttribute("data-theme-id"), "pressprout.archive");

    // Details: a child theme, its parent chain, template owners, location labels and a preview link.
    await page.locator('[data-theme-id="pressprout.layout"]').getByRole("link", {name: "Theme details: Layout Demo"}).first().click();
    const dialog = page.getByRole("dialog", {name: "Theme details", exact: true});
    await dialog.getByRole("heading", {name: "Layout Demo", exact: true}).waitFor();
    assert.match(page.url(), /\/admin\/themes\?theme=pressprout\.layout$/);
    await dialog.getByText("Child theme of", {exact: false}).waitFor();
    assert.equal(await dialog.getByRole("link", {name: "Archive Demo 1.10.0", exact: true}).getAttribute("href"), "/admin/themes?theme=pressprout.archive");
    const templateRows = await dialog.locator('section[aria-labelledby="ps-theme-templates"] tr').allInnerTexts();
    assert.deepEqual(templateRows.map(row => row.replace(/\s+/g, " ").trim()),
      ["archive.html Archive Demo 1.10.0", "layout-field-dispatch.html This theme", "partials/credits.html Archive Demo 1.10.0"]);
    const locationRows = await dialog.locator('section[aria-labelledby="ps-theme-locations"] table tr').allInnerTexts();
    assert.deepEqual(locationRows.map(row => row.replace(/\s+/g, " ").trim()),
      ["Main menu primary archive.html", "Trail links trail-menu single-resource.html"]);
    await dialog.getByText("en (default), uk", {exact: true}).waitFor();
    await page.clock.install();
    await dialog.getByText("Live preview with an article", {exact: true}).click();
    await dialog.getByRole("button", {name: `Create a preview link for “${article.title}”`}).click();
    assert.equal(await dialog.getByRole("link", {name: "Open preview ↗", exact: true}).getAttribute("target"), "_blank");
    await page.route("**/previews", route => route.fulfill({status:503}), {times:1});
    await dialog.getByRole("button", {name: `Create a preview link for “${article.title}”`}).click();
    await dialog.getByText("Could not create the preview link.", {exact:false}).waitFor();
    assert.equal(await dialog.getByRole("link", {name:"Open preview ↗"}).count(), 1);
    await page.clock.fastForward(90_000);
    await dialog.getByRole("link", {name: "Open preview ↗", exact: true}).waitFor({state: "detached"});
    await dialog.getByRole("button", {name: `Create a preview link for “${article.title}”`}).click();
    await dialog.getByRole("link", {name: "Open preview ↗", exact: true}).waitFor();
    assert.deepEqual(calls(api, "administrator", `/api/v1/content/${article.content_id}/previews`, "POST")[0].body,
      {revision: 2, theme: {id: layout.id, version: layout.version}});
    await dialog.getByRole("button", {name: "Activate Layout Demo 2.0.0", exact: true}).click();
    await dialog.getByRole("region", {name: "Review theme change"}).getByText(layout.digest, {exact: true}).waitFor();
    await dialog.getByRole("button", {name: "Cancel theme change", exact: true}).click();
    await dialog.getByRole("button", {name: "Next theme", exact: true}).click();
    await dialog.getByRole("heading", {name: "Archive Demo", exact: true}).waitFor();
    await dialog.getByText("Includes a resource archive.", {exact: true}).waitFor();
    assert.equal(await dialog.getByRole("img", {name: "Screenshot of Archive Demo"}).evaluate(image => image.naturalWidth > 0), true);
    await dialog.getByRole("button", {name: "Close details", exact: true}).click();
    await dialog.waitFor({state: "detached"});
    assert.match(page.url(), /\/admin\/themes$/);
    assert.equal(calls(api, "administrator", "/api/v1/themes/selection", "PUT").length, 1);

    // Rollback: a stale generation reloads the selection for a new review.
    api.state.rollbackConflict = true;
    await button("Review rollback").click();
    await button("Restore the default theme").click();
    await page.getByRole("alert").filter({hasText: "The theme selection changed."}).waitFor();
    await page.locator(".ps-theme-selection").getByText("Layout Demo 2.0.0", {exact: true}).waitFor();
    assert.equal(await button("Restore the default theme").count(), 0);
    await button("Review rollback").click();
    await page.getByRole("region", {name: "Review theme change"}).getByText("Restore Archive Demo 1.10.0, the previous release.", {exact: false}).waitFor();
    await button("Restore the previous release").click();
    await page.getByRole("status").filter({hasText: "The previous release was restored."}).waitFor();
    const rollbacks = calls(api, "administrator", "/api/v1/themes/selection/rollback", "POST");
    assert.deepEqual(rollbacks.map(({tag, body}) => ({tag, body})), [{tag: '"9007199254740994"', body: {}}, {tag: '"9007199254740995"', body: {}}]);

    // History: newest first, actor names, rollback on the previous row, activate again on older ones.
    await page.getByRole("link", {name: "Activation history", exact: true}).click();
    const table = page.getByRole("table", {name: "Theme activations, newest first"});
    await table.getByRole("cell", {name: "9007199254740996"}).waitFor();
    const historyRows = await table.locator("tbody tr").evaluateAll(rows => rows.map(row => row.querySelector("td:last-child")?.textContent));
    assert.deepEqual(historyRows, ["9007199254740996", "9007199254740995", "9007199254740994", "9007199254740993"]);
    await table.locator("tbody tr").first().getByText("Archive Demo", {exact: true}).waitFor();
    await table.locator("tbody tr").first().getByText("administrator", {exact: true}).waitFor();
    await table.locator("tbody tr").nth(1).getByRole("button", {name: "Review rollback"}).waitFor({state: "attached"});
    await table.locator("tbody tr").nth(2).getByRole("button", {name: "Activate Archive Demo again"}).dispatchEvent("click");
    await page.getByRole("region", {name: "Review theme change"}).getByText(archive10.digest, {exact: true}).waitFor();
    await button("Cancel theme change").click();

    await button("Review restore to default").click();
    assert.deepEqual(api.state.selection.active, archive10);
    await button("Restore the default theme").click();
    await page.getByRole("status").filter({hasText: "The default theme was restored."}).waitFor();
    assert.equal(api.state.selection.active, null);
    await page.locator(".ps-theme-selection").getByRole("button", {name: "Review rollback"}).click();
    await button("Restore the previous release").click();
    await table.getByRole("cell", {name: "9007199254740998"}).waitFor();
    assert.deepEqual(api.state.history.slice(0, 4).map(row => row.release), [archive10, null, archive10, layout]);

    // A theme address opens its details directly.
    await page.goto(origin + "/admin/themes?theme=pressprout.layout");
    await page.getByRole("dialog", {name: "Theme details"}).getByRole("heading", {name: "Layout Demo", exact: true}).waitFor();
    assert.deepEqual(errors.map(String), []);

    // Editors without theme management keep the article's release picker.
    const {page: editor} = await openDesk(browser, api, "editor");
    await editor.locator(".ps-article-library").getByText(article.title, {exact: true}).click();
    await editor.getByRole("heading", {name: "Edit Article", exact: true}).waitFor();
    await editor.locator(".ps-publish-options > summary").click();
    await editor.getByRole("checkbox", {name: "Preview an installed theme", exact: true}).check();
    assert.equal(await editor.getByRole("navigation").getByRole("link", {name: "Themes", exact: true}).count(), 0);
    await editor.getByRole("button", {name: "Choose pressprout.archive 1.10.0", exact: true}).click();
    await editor.getByRole("button", {name: "Create preview link", exact: true}).click();
    await editor.getByRole("link", {name: "Open preview ↗", exact: true}).waitFor();
    assert.deepEqual(calls(api, "editor", `/api/v1/content/${article.content_id}/previews`, "POST")[0].body,
      {revision: 2, theme: {id: archive10.id, version: archive10.version}});
    assert.equal(calls(api, "editor", "/api/v1/themes/selection", "GET").length, 0);
  } finally {
    releaseWrite();
    await browser.close();
  }
});

test("theme upgrade previews the chosen version and reports review outcomes inside details", async () => {
  const first = release("pressprout.layout", "1.0.0", "a");
  const next = release(first.id, "2.0.0", "b");
  const api = themeAPI({releases:[first, next], selection:{generation:"1", active:first, previous:null},
    details:{"pressprout.layout@1.0.0":{name:"Layout Demo", layouts:[{key:"landing", label:"Landing page"}]},
      "pressprout.layout@2.0.0":{name:"Layout Demo", layouts:[]}}});
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, api, "administrator");
    await page.goto(origin + "/admin/themes?theme=" + first.id);
    const dialog = page.getByRole("dialog", {name:"Theme details"});
    const button = name => dialog.getByRole("button", {name, exact:true});
    const preview = async () => {
      await dialog.getByText("Live preview with an article", {exact:true}).click();
      await button(`Create a preview link for “${article.title}”`).click();
      await dialog.getByRole("link", {name:"Open preview ↗"}).waitFor();
    };
    await dialog.getByText(/Landing page/).waitFor();
    await preview();
    await button("View release 2.0.0").press("Enter");
    await dialog.locator(".ps-theme-chips").getByText("Version 2.0.0").waitFor();
    assert.equal(await dialog.getByText(/Landing page/).count(), 0);
    assert.equal(await dialog.getByRole("link", {name:"Open preview ↗"}).count(), 0);
    await preview();
    assert.deepEqual(calls(api, "administrator", `/api/v1/content/${article.content_id}/previews`, "POST").map(call => call.body.theme.version), ["1.0.0","2.0.0"]);
    assert.equal(api.state.selection.active.version, first.version);
    const failures = [412,422];
    await page.route(origin + "/api/v1/themes/selection", route => {
      if (route.request().method() !== "PUT" || !failures.length) return route.fallback();
      return route.fulfill({status:failures.shift(), json:{detail:"Rejected"}});
    });
    for (const message of ["The theme selection changed.", "Could not update the theme selection.", "Theme release activated."]) {
      await button("Activate Layout Demo 2.0.0").press("Enter");
      await button("Activate this release").press("Enter");
      await dialog.getByText(message, {exact:false}).first().waitFor();
    }
    assert.equal(api.state.selection.active.version, next.version);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("theme history disables rollback until the exact release returns", async () => {
  const active = release("pressprout.layout", "2.0.0", "a");
  const previous = release(active.id, "1.0.0", "b");
  const api = themeAPI({releases:[active], details:{}, selection:{generation:"2", active, previous}});
  api.state.history.push({generation:"1", release:previous});
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, api, "administrator");
    await page.goto(origin + "/admin/themes/history");
    const rollback = page.getByRole("button", {name:"Review rollback"});
    await rollback.nth(1).waitFor({state:"attached"});
    assert.deepEqual(await rollback.evaluateAll(buttons => buttons.map(button => button.disabled)), [true,true]);
    await page.getByText(/Reinstall this exact release/).first().waitFor();
    api.state.releases.push(previous);
    await page.reload();
    await rollback.nth(1).waitFor({state:"attached"});
    assert.deepEqual(await rollback.evaluateAll(buttons => buttons.map(button => button.disabled)), [false,false]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("article previews fall back to a manual release when the catalog is unavailable", {timeout: 60_000}, async () => {
  const third = release("pressprout.layout", "2.0.0", "c");
  const api = themeAPI({releases: [third], details: {}, selection: {generation: "0", active: null, previous: null}});
  const original = api.handle;
  api.handle = (route, role, path, ...rest) => role === "catalog-unavailable" && path === "/api/v1/themes/releases"
    ? route.fulfill({status: 503, json: {detail: "Release library unavailable."}}) : original(route, role, path, ...rest);
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const beginPreview = async page => {
      await page.locator(".ps-article-library").getByText(article.title, {exact: true}).click();
      await page.getByRole("heading", {name: "Edit Article", exact: true}).waitFor();
      await page.locator(".ps-publish-options > summary").click();
      await page.getByRole("checkbox", {name: "Preview an installed theme", exact: true}).check();
    };
    const {page: unavailable} = await openDesk(browser, api, "catalog-unavailable");
    await beginPreview(unavailable);
    await unavailable.getByRole("alert").filter({hasText: "Could not load installed theme releases."}).waitFor();
    await unavailable.getByText("Enter theme ID and version manually", {exact: true}).click();
    await unavailable.getByLabel("Theme ID", {exact: true}).fill(third.id);
    await unavailable.getByLabel("Theme version", {exact: true}).fill(third.version);
    await unavailable.getByRole("button", {name: "Create preview link", exact: true}).click();
    await unavailable.getByRole("link", {name: "Open preview ↗", exact: true}).waitFor();
    assert.deepEqual(calls(api, "catalog-unavailable", `/api/v1/content/${article.content_id}/previews`, "POST")[0].body,
      {revision: 2, theme: {id: third.id, version: third.version}});

    const {page: legacy} = await openDesk(browser, api, "legacy");
    await beginPreview(legacy);
    await legacy.getByLabel("Theme ID", {exact: true}).waitFor();
    assert.equal(calls(api, "legacy", "/api/v1/themes/releases", "GET").length, 0);
  } finally {
    await browser.close();
  }
});
