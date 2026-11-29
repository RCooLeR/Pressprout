import assert from "node:assert/strict";
import test from "node:test";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";
import {calls, customID, openDesk, origin, release, themeAPI} from "./themes-desk.mjs";

// Appearance → Customize on a mocked API under the admin CSP: the active theme's design tokens as
// typed fields, a live sample set through the DOM style object, saving only the changed values as
// a generated child release, and activation reviewed by a theme manager. A designer
// (site.design_themes) customizes without activating.
const tokens = [
  {key: "accent", type: "color", label: "Accent", value: "#556744"},
  {key: "body-font", type: "font", label: "Body font", value: "Georgia, serif"},
  {key: "measure", type: "length", label: "Reading width", value: "42rem"},
  {key: "surface", type: "color", label: "Background", value: "#fbfaf4"},
  {key: "text", type: "color", label: "Text", value: "#283027"},
  {key: "title-align", type: "choice", label: "Title alignment", value: "start", options: ["start", "center"]},
];

function tokenAPI() {
  const base = release("studio.tokens", "1.2.0", "b");
  const plain = release("studio.plain", "1.0.0", "c");
  return {base, plain, api: themeAPI({releases: [base, plain], selection: {generation: "4", active: base, previous: null},
    details: {"studio.tokens@1.2.0": {name: "Field Notes", tokens}, "studio.plain@1.0.0": {name: "Plain"}}})};
}

test("customize edits the active theme's tokens, saves the changed values and reviews activation", {timeout: 90_000}, async () => {
  const {base, api} = tokenAPI();
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, api, "administrator");
    const button = name => page.getByRole("button", {name, exact: true});
    await openMenuEntry(page, "Customize");
    await page.getByRole("heading", {name: "Customize", exact: true}).waitFor();
    await page.getByText("Theme: Field Notes 1.2.0", {exact: true}).waitFor();
    const save = button("Save customization");
    assert.equal(await save.isDisabled(), true, "nothing changed yet");
    await page.getByText("Every value matches the theme. Change one to save a customization.", {exact: true}).waitFor();
    for (const group of ["Colours", "Sizes", "Fonts", "Options"]) await page.locator("summary").filter({hasText: group}).waitFor();

    await page.getByLabel("Accent", {exact: true}).fill("#AA3300");
    await page.getByLabel("Background", {exact: true}).fill("#f3eefa");
    await page.getByLabel("Body font", {exact: true}).fill("Inter,  sans-serif");
    await page.getByRole("group", {name: "Title alignment"}).getByRole("button", {name: "center", exact: true}).click();
    await page.getByText("Unsaved changes", {exact: true}).waitFor();
    const sample = page.locator(".ps-customize-sample");
    assert.deepEqual(await sample.evaluate(element => [element.style.getPropertyValue("--theme-accent"), getComputedStyle(element).backgroundColor,
      getComputedStyle(element).fontFamily, element.style.getPropertyValue("--theme-title-align")]),
    ["#aa3300", "rgb(243, 238, 250)", "Inter, sans-serif", "center"]);
    await page.getByText("Text on background: contrast", {exact: false}).waitFor();

    // An invalid value blocks saving and names the format; Reset returns to the theme's value.
    await page.getByLabel("Reading width", {exact: true}).fill("wide");
    await page.getByText("Enter a number with px, rem, em, ch, ex, vw, vh or %.", {exact: true}).waitFor();
    assert.equal(await save.isDisabled(), true);
    await button("Reset Reading width to the theme's value").click();
    assert.equal(await page.getByLabel("Reading width", {exact: true}).inputValue(), "42rem");

    await save.click();
    await page.getByRole("heading", {name: "Saved customization", exact: true}).waitFor();
    assert.equal(await page.getByText("Unsaved changes", {exact: true}).count(), 0);
    assert.deepEqual(calls(api, "administrator", "/api/v1/themes/customizations", "POST").map(call => call.body), [{
      base: {id: base.id, version: base.version, digest: base.digest},
      values: {accent: "#aa3300", "body-font": "Inter, sans-serif", surface: "#f3eefa", "title-align": "center"},
    }]);
    const saved = api.state.releases.find(item => item.id === customID);
    await button("Review activation of the customization").click();
    const review = page.getByRole("region", {name: "Review theme change"});
    await review.getByText(saved.digest, {exact: true}).waitFor();
    await review.getByRole("button", {name: "Activate this release", exact: true}).click();
    await page.getByRole("status").filter({hasText: "Theme release activated."}).waitFor();
    assert.deepEqual(calls(api, "administrator", "/api/v1/themes/selection", "PUT").map(({tag, body}) => ({tag, body})), [{tag: '"4"', body: saved}]);

    // The active customization reopens over its base theme; the theme's values come back with one click.
    await page.goto(`${origin}/admin/themes/customize`);
    await page.getByText("Theme: Field Notes 1.2.0", {exact: true}).waitFor();
    assert.equal(await page.getByLabel("Accent", {exact: true}).inputValue(), "#aa3300");
    await button("Use the theme's values").click();
    assert.equal(await page.getByLabel("Accent", {exact: true}).inputValue(), "#556744");
    page.once("dialog", dialog => dialog.accept());

    // The grid names the generated release and links back to Customize.
    await page.goto(`${origin}/admin/themes`);
    const card = page.locator(`[data-theme-id="${customID}"]`);
    await card.getByText("Customized theme", {exact: false}).first().waitFor();
    assert.equal(await card.getByRole("link", {name: "Edit customization", exact: true}).getAttribute("href"),
      `/admin/themes/customize?id=${encodeURIComponent(customID)}&version=${saved.version}&digest=${saved.digest}`);
    assert.deepEqual(errors.map(String), []);
  } finally {
    await browser.close();
  }
});

test("a designer customizes and previews without activating; themes without tokens explain why", {timeout: 60_000}, async () => {
  const {plain, api} = tokenAPI();
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, errors} = await openDesk(browser, api, "designer", {can_design_themes: true, can_manage_themes: false});
    await menuEntry(page, "Customize").first().waitFor({state: "attached"});
    assert.equal(await menuEntry(page, "Themes").count(), 0, "a designer does not see the activation screen");
    assert.equal(await menuEntry(page, "Site design").count(), 1);
    await openMenuEntry(page, "Customize");
    await page.getByLabel("Text", {exact: true}).fill("#101010");
    await page.getByRole("button", {name: "Save customization", exact: true}).click();
    await page.getByRole("heading", {name: "Saved customization", exact: true}).waitFor();
    await page.getByText("A theme manager activates saved customizations. Send them this version to review.", {exact: true}).waitFor();
    assert.equal(await page.getByRole("button", {name: "Review activation of the customization", exact: true}).count(), 0);
    await page.getByText("Live preview with an article", {exact: true}).waitFor();
    assert.equal(calls(api, "designer", "/api/v1/themes/selection", "PUT").length, 0);

    await page.goto(`${origin}/admin/themes/customize?id=${plain.id}&version=${plain.version}&digest=${plain.digest}`);
    await page.getByText("Plain declares no design tokens, so it has nothing to customize. Its author can add tokens to theme.json.", {exact: true}).waitFor();
    assert.deepEqual(errors.map(String), []);
  } finally {
    await browser.close();
  }
});
