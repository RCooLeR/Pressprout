import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {chromium} from "playwright";

const fixture = JSON.parse(readFileSync(0, "utf8"));
const origin = new URL(fixture.origin);
assert.equal(origin.hostname, "127.0.0.1");
assert.equal(origin.protocol, "http:");
const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
try {
  const page = await browser.newPage({locale: "en-US"});
  const button = (name) => page.getByRole("button", {name, exact: true});
  await page.goto(`${origin.origin}/admin/`);
  await page.getByLabel("Username", {exact: true}).fill("classic-admin");
  await page.getByLabel("Password", {exact: true}).fill(fixture.password);
  await button("Sign in").click();
  await page.getByRole("button", {name: /^Classic source fixture /}).click();
  await page.getByLabel("Title", {exact:true}).fill("Editorial local title");
  await page.getByText("Convert WordPress Classic text", {exact: true}).click();
  await button("Preview Classic conversion").click();
  const preview = page.getByRole("region", {name: "Proposed native blocks"});
  await preview.getByText("3 editable blocks. The original WordPress source stays in the draft.").waitFor();
  await button("Use converted blocks").click();
  await page.getByRole("status").filter({hasText: "Native blocks added to the working draft."}).waitFor();
  assert.equal(await page.getByLabel("Title", {exact:true}).inputValue(), "Editorial local title");
  const save = page.waitForResponse(response => response.request().method() === "PUT" &&
    /\/api\/v1\/content\/[^/]+$/.test(new URL(response.url()).pathname));
  await button("Save draft").click();
  assert.equal((await save).status(), 200);
  await page.getByText("Draft saved.", {exact: true}).waitFor();
  await page.getByRole("button", {name: /^Held source fixture /}).click();
  await page.getByText("Convert WordPress Classic text", {exact: true}).click();
  await button("Preview Classic conversion").click();
  await page.getByRole("status").filter({hasText: "Source held."}).waitFor();
  assert.equal(await button("Use converted blocks").count(), 0);
  assert.equal(await page.evaluate(() => globalThis.wordpressClassicUnsafe), undefined);
} finally {
  await browser.close();
}
