import assert from "node:assert/strict";
import test from "node:test";
import {id, isoDay, openDesk, origin, today} from "./downloads-fixture.mjs";
import {openMenuEntry} from "./desk-menu.mjs";

const day = 86_400_000;

test("Add new download picks files, checks limits and expiry, and opens the created download", {timeout: 90_000}, async () => {
  const {browser, page, errors, data} = await openDesk();
  try {
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Add new");
    await page.waitForURL(origin + "/admin/downloads/new");
    await page.getByRole("heading", {name: "Add new download"}).waitFor();
    const create = page.getByRole("button", {name: "Create download"});
    assert.equal(await create.isDisabled(), true, "a download needs a title and a file");

    await page.getByRole("button", {name: "Choose files from the media library"}).click();
    const picker = page.getByRole("dialog", {name: "Files for the download"});
    await picker.getByRole("button", {name: "field-guide-v3.pdf", exact: true}).click();
    await picker.getByRole("button", {name: "seed-list.csv", exact: true}).click();
    await picker.getByRole("button", {name: "Use these files"}).click();
    await picker.waitFor({state: "detached"});
    const title = page.getByRole("textbox", {name: "Title"});
    assert.equal(await title.inputValue(), "field-guide-v3.pdf", "the first file names a new download");
    await page.getByRole("button", {name: "Remove seed-list.csv"}).click();
    await page.getByRole("button", {name: "Add more files"}).waitFor();

    await title.fill("Field guide, third edition");
    await page.getByRole("textbox", {name: "Download terms (optional)"}).fill("Keep it to yourself.");
    const quota = page.getByRole("textbox", {name: "Grant quota"});
    await quota.fill("9223372036854775808");
    assert.equal(await create.isDisabled(), true);
    await page.getByText("Enter a whole number from 0 to 9223372036854775807.").first().waitFor();
    await quota.fill("9007199254740993");
    await page.getByRole("textbox", {name: "Download limit per grant"}).fill("3");
    await page.getByRole("textbox", {name: "Download limit per account"}).fill("0");
    const through = page.getByLabel("Available through (UTC)");
    await through.fill(isoDay(today().getTime() - day));
    await page.getByText("Choose today or a later day.").waitFor();
    assert.equal(await create.isDisabled(), true);
    const last = isoDay(today().getTime() + 10 * day);
    await through.fill(last);

    await create.click();
    await page.waitForURL(origin + `/admin/downloads/${id(50)}?created=1`);
    await page.getByRole("status").filter({hasText: "Download created."}).waitFor();
    assert.deepEqual({...data.created, quota: undefined}, {label: "Field guide, third edition", version_ids: [id(20)], terms: "Keep it to yourself.",
      quota: undefined, download_limit: 3, expires_at: new Date(today().getTime() + 11 * day).toISOString()});
    assert.match(data.createdBody, /"quota":9007199254740993[,}]/, "the quota stays exact");
    assert.ok(!("account_download_limit" in data.created), "a zero limit is left out");
    await page.getByRole("heading", {name: "Field guide, third edition", level: 2}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Add new download reports a refused create and keeps the form", {timeout: 60_000}, async () => {
  const {browser, page} = await openDesk({extra: async (route, url, request) => {
    if (url.pathname === "/api/v1/downloads/packages" && request.method() === "POST") {
      await route.fulfill({status: 404, json: {title: "Not found", detail: "The resource was not found."}});
      return true;
    }
    return false;
  }});
  try {
    await page.goto(origin + "/admin/downloads/new");
    await page.getByRole("button", {name: "Choose files from the media library"}).click();
    const picker = page.getByRole("dialog", {name: "Files for the download"});
    await picker.getByRole("button", {name: "seed-list.csv", exact: true}).click();
    await picker.getByRole("button", {name: "Use these files"}).click();
    await page.getByRole("button", {name: "Create download"}).click();
    await page.getByText("Could not create the download.").waitFor();
    assert.equal(await page.getByRole("textbox", {name: "Title"}).inputValue(), "seed-list.csv");
    assert.equal(page.url(), origin + "/admin/downloads/new");
  } finally {
    await browser.close();
  }
});
