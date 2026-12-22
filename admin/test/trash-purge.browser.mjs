import assert from "node:assert/strict";
import test from "node:test";
import {chromium} from "playwright";
import {article, buildDesk, id, librarySession, libraryRoutes} from "./content-library-fixture.mjs";

// Deleting articles permanently from Trash: operators only, one at a time or in bulk, after a
// confirmation that names every article; a refused purge explains itself.
const trashed = (...args) => ({...article(...args), trashed:true, version:2});

test("site operators delete trashed articles permanently after naming them", {timeout:90_000}, async () => {
  const desk = await buildDesk();
  const origin = "http://purge.localhost";
  const state = {requests:[], session:librarySession({capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]}), articles:[
    {...trashed(30, "Old flyer", {day:3}), menuItems:1},
    trashed(31, "Стара примітка", {locale:"uk", day:4}),
    {...trashed(32, "Shared footer", {day:5}), blocked:true},
    trashed(33, "Draft idea", {day:6}),
    article(34, "Live article", {state:"published", day:7}),
  ]};
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1440, height:1000}});
    page.setDefaultTimeout(5000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", libraryRoutes(desk, state));
    const trash = page.getByRole("table", {name:"Trash", exact:true});
    const row = title => trash.getByRole("row").filter({hasText:title});
    const deletes = () => state.requests.filter(line => line.startsWith("DELETE "));
    const dialog = page.getByRole("dialog");
    await page.goto(origin + "/admin/trash");
    await row("Old flyer").waitFor();

    // Cancel and Escape delete nothing; the dialog names the article and its language.
    const purge = page.getByRole("button", {name:"Delete “Old flyer” permanently", exact:true});
    await purge.click();
    await dialog.getByRole("heading", {name:"Delete this article permanently?", exact:true}).waitFor();
    assert.deepEqual(await dialog.getByRole("list", {name:"Articles to delete"}).getByRole("listitem").allTextContents(), ["Old flyer en"]);
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), "Cancel", "the safe choice has the focus");
    await dialog.getByRole("button", {name:"Cancel", exact:true}).click();
    await dialog.waitFor({state:"detached"});
    await purge.click();
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"detached"});
    assert.deepEqual(deletes(), []);

    // Confirming deletes it with the version the list read.
    await purge.click();
    await dialog.getByRole("button", {name:"Delete permanently", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Article deleted permanently. Menu items removed: 1."}).waitFor();
    await row("Old flyer").waitFor({state:"detached"});
    assert.deepEqual(deletes(), [`DELETE /api/v1/content/${id(30)}`]);

    // Bulk: the dialog lists every chosen article; a refused one explains why and stays.
    await trash.getByRole("checkbox", {name:"Select Стара примітка", exact:true}).check();
    await trash.getByRole("checkbox", {name:"Select Shared footer", exact:true}).check();
    await page.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("purge");
    await page.locator(".ps-trash-list").getByRole("button", {name:"Apply", exact:true}).click();
    await dialog.getByRole("heading", {name:"Delete 2 articles permanently?", exact:true}).waitFor();
    const listed = dialog.getByRole("listitem");
    assert.deepEqual(await listed.allTextContents(), ["Shared footer en", "Стара примітка uk"]);
    assert.equal(await listed.last().locator(".ps-purge-title").getAttribute("lang"), "uk");
    await dialog.getByRole("button", {name:"Delete permanently", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Article deleted permanently."}).waitFor();
    await page.getByRole("alert").filter({hasText:"A retained revision still embeds this section, or a worker is delivering its events."}).waitFor();
    await row("Стара примітка").waitFor({state:"detached"});
    await row("Shared footer").waitFor();
    assert.deepEqual(deletes().slice(1), [`DELETE /api/v1/content/${id(32)}`, `DELETE /api/v1/content/${id(31)}`]);
    assert.ok(state.articles.some(item => item.content_id === id(34)), "articles outside Trash stay");
    assert.deepEqual(errors, []);

    // The dialog fits a phone.
    await page.setViewportSize({width:390, height:844});
    await page.mouse.move(1, 1);
    await page.getByRole("button", {name:"Delete “Draft idea” permanently", exact:true}).click({force:true});
    const box = await dialog.boundingBox();
    assert.ok(box && box.x >= 0 && box.x + box.width <= 390, "the dialog stays inside a phone screen");
    await dialog.getByRole("button", {name:"Cancel", exact:true}).click();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);

    // Publishers restore but never delete permanently.
    state.session = librarySession({capabilities:["content","publish"]});
    await page.setViewportSize({width:1440, height:1000});
    await page.goto(origin + "/admin/trash");
    await row("Draft idea").waitFor();
    await page.getByRole("button", {name:"Restore Draft idea as draft", exact:true}).waitFor({state:"attached"});
    assert.equal(await page.getByRole("button", {name:"Delete “Draft idea” permanently", exact:true}).count(), 0);
    assert.deepEqual(await page.getByRole("combobox", {name:"Bulk actions", exact:true}).locator("option").allInnerTexts(),
      ["Bulk actions", "Restore as drafts"]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
