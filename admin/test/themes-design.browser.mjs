import assert from "node:assert/strict";
import test from "node:test";
import {chromium} from "playwright";
import {openMenuEntry} from "./desk-menu.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";
import {calls, openDesk, origin, release, themeAPI, visualID} from "./themes-desk.mjs";

// Appearance → Site design on a mocked API under the admin CSP: the live preview follows every
// setting (styles set through the DOM, which style-src 'self' allows), block order and shared
// parts, saving creates a release, a saved version reopens by address and activation is reviewed.
test("site design edits with a live preview, saves a release and reviews its activation", {timeout: 90_000}, async () => {
  const starter = release("pressprout.starter", "1.0.0", "a");
  const api = themeAPI({releases: [starter], details: {}, selection: {generation: "1", active: starter, previous: null}});
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, api, "administrator");
    const button = name => page.getByRole("button", {name, exact: true});
    const field = name => page.getByLabel(name, {exact: true});
    await openMenuEntry(page, "Site design");
    await page.getByRole("heading", {name: "Site design", exact: true}).waitFor();
    const preview = page.getByRole("region", {name: "Live preview", exact: true});
    await preview.getByText("Notes from the garden", {exact: true}).waitFor();
    const save = button("Save a version for preview");
    assert.equal(await save.isDisabled(), false, "defaults can be saved as a first version");

    await field("Accent color").fill("#7d432a");
    await field("Surface color").fill("#f3eefa");
    await field("Text color").fill("#211c30");
    await page.getByRole("group", {name: "Content width"}).getByRole("button", {name: "Wide", exact: true}).click();
    await page.getByRole("group", {name: "Typeface"}).getByRole("button", {name: "Serif", exact: true}).click();
    await page.getByText("Text on surface: contrast 14.5:1", {exact: true}).waitFor();
    await page.getByText("Unsaved changes", {exact: true}).waitFor();
    const order = selector => preview.locator(selector + " > [data-example-block]").evaluateAll(items => items.map(item => item.dataset.exampleBlock));
    for (const name of ["Article template", "Archive template", "Shared header part"]) await page.locator("summary").filter({hasText: name}).click();
    await button("Move Breadcrumbs down").click();
    assert.deepEqual(await order('[data-example-template="article"]'), ["title", "breadcrumbs", "reading-time", "featured-image", "body", "discussion"]);
    await page.getByRole("status").filter({hasText: "Breadcrumbs moved to position 2."}).waitFor();
    await button("Move Results up").click();
    assert.deepEqual(await order('[data-example-template="archive"]'), ["title", "translations", "results", "search", "pagination"]);
    await button("Move Results down").click();
    await page.getByRole("group", {name: "Example template"}).getByRole("button", {name: "Article", exact: true}).click();
    await button("Move Navigation up").click();
    assert.deepEqual(await order("header"), ["navigation", "identity"]);
    await field("Site header").selectOption("hidden");
    assert.equal(await preview.getByText("Field Journal", {exact: true}).count(), 0);
    await page.locator("summary").filter({hasText: "Shared site parts"}).click();
    await field("Header message").fill("🌿".repeat(201));
    assert.equal(await save.isDisabled(), true);
    await field("Header message").fill("News & <Events>");
    await field("Footer note").fill("Published by the journal");
    await field("Managed menu").selectOption("journal-links");
    await field("Menu placement").selectOption("footer");
    assert.deepEqual(await order("header"), ["identity"]);
    assert.deepEqual(await order("footer"), ["navigation"]);
    await field("Part language").selectOption("uk");
    await field("Header message").fill("Новини редакції");
    await field("Footer note").fill("Сторінки журналу");
    assert.equal(await preview.locator("header").getByText("Новини редакції", {exact: true}).getAttribute("lang"), "uk");
    const sample = preview.locator(".ps-site-design-sample");
    assert.deepEqual(await sample.evaluate(element => {
      const style = getComputedStyle(element);
      return [style.backgroundColor, style.color, style.fontFamily, element.dataset.width];
    }), ["rgb(243, 238, 250)", "rgb(33, 28, 48)", "Georgia, serif", "wide"]);
    await page.getByRole("group", {name: "Preview width"}).getByRole("button", {name: "Phone", exact: true}).click();
    assert.equal(await preview.locator(".ps-site-design-viewport").evaluate(element => element.style.maxWidth), "24.375rem");
    await auditExpandedLayout(page, "Site design");

    // Leaving with unsaved changes asks first.
    page.once("dialog", dialog => dialog.dismiss());
    await page.getByRole("link", {name: "All themes", exact: true}).click();
    await page.getByRole("heading", {name: "Site design", exact: true}).waitFor();

    await save.click();
    await page.getByRole("heading", {name: "Saved design version", exact: true}).waitFor();
    await page.getByText("Based on saved version 412.88.3901", {exact: true}).waitFor();
    assert.equal(await page.getByText("Unsaved changes", {exact: true}).count(), 0);
    assert.deepEqual(calls(api, "administrator", "/api/v1/themes/design", "POST")[0].body.design, {
      accent: "#7d432a", surface: "#f3eefa", text: "#211c30", width: "wide", font: "serif", header: "hidden",
      templates: {article: ["title", "breadcrumbs", "reading-time", "featured-image", "body", "discussion"], header: ["navigation", "identity"]},
      parts: {header_copy: {en: "News & <Events>", uk: "Новини редакції"}, footer_copy: {en: "Published by the journal", uk: "Сторінки журналу"},
        menu: {key: "journal-links", placement: "footer"}},
    });
    assert.equal(await save.isDisabled(), true, "an unchanged saved design is not saved again");

    // A saved version reopens by its address; activation is reviewed with its digest.
    let saved = api.state.releases.find(item => item.id === visualID);
    await page.goto(`${origin}/admin/themes/design?version=${saved.version}&digest=${saved.digest}`);
    await page.getByRole("heading", {name: "Saved design version", exact: true}).waitFor();
    assert.equal(await field("Surface color").inputValue(), "#f3eefa");
    await button("Review activation of saved design").click();
    const review = page.getByRole("region", {name: "Review theme change"});
    await review.getByText(saved.digest, {exact: true}).waitFor();
    const changed = field("Surface color");
    await changed.fill("#fefefe");
    await page.getByText("Save or discard changes before activating a release.").waitFor();
    assert.equal(await button("Review activation of saved design").isDisabled(), true);
    assert.equal(await button("Activate this release").isDisabled(), true);
    assert.equal(await changed.inputValue(), "#fefefe");
    assert.equal(calls(api, "administrator", "/api/v1/themes/selection", "PUT").length, 0);
    await save.click();
    await review.waitFor({state: "detached"});
    await page.getByText("Unsaved changes", {exact: true}).waitFor({state: "detached"});
    assert.notEqual(api.state.releases.at(-1).digest, saved.digest);
    saved = api.state.releases.at(-1);
    await button("Review activation of saved design").click();
    await review.getByText(saved.digest, {exact: true}).waitFor();
    await review.getByRole("button", {name: "Activate this release", exact: true}).click();
    await page.getByRole("status").filter({hasText: "Theme release activated."}).waitFor();
    await page.locator(".ps-site-design-saved").getByText("Active", {exact: true}).waitFor();
    assert.deepEqual(calls(api, "administrator", "/api/v1/themes/selection", "PUT").map(({tag, body}) => ({tag, body})), [{tag: '"1"', body: saved}]);

    // The generated design appears in the grid as "Site design" with an Edit design link.
    await page.goto(`${origin}/admin/themes`);
    const card = page.locator(`[data-theme-id="${visualID}"]`);
    await card.getByText("Site design", {exact: false}).first().waitFor();
    assert.equal(await card.getByRole("link", {name: "Edit design", exact: true}).getAttribute("href"),
      `/admin/themes/design?version=${saved.version}&digest=${saved.digest}`);
    assert.deepEqual(errors.map(String), []);
  } finally {
    await browser.close();
  }
});
