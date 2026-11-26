import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {chromium} from "playwright";

const fixture = JSON.parse(readFileSync(0, "utf8"));
for (const origin of [fixture.source, fixture.destination]) {
  const endpoint = new URL(origin);
  assert.equal(endpoint.hostname, "127.0.0.1");
  assert.ok(["http:", "https:"].includes(endpoint.protocol));
}
assert.notEqual(fixture.source, fixture.destination);

const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
const exact = (name) => ({name, exact: true});
const button = (page, name) => page.getByRole("button", exact(name));
const signIn = async (page, origin, password) => {
  await page.goto(`${origin}/admin/`);
  await page.getByLabel("Username", {exact: true}).fill("syndication-admin");
  await page.getByLabel("Password", {exact: true}).fill(password);
  await button(page, "Sign in").click();
  await page.getByRole("navigation", exact("Workspace")).waitFor();
};

try {
  const source = await browser.newPage({locale: "en-US"});
  await signIn(source, fixture.source, fixture.sourcePassword);
  await source.getByRole("button", {name: new RegExp(fixture.sourceTitle)}).click();
  assert.equal(await source.getByLabel("Slug", {exact: true}).inputValue(), fixture.newSlug);
  const destination = await browser.newPage({locale: "en-US"});
  await signIn(destination, fixture.destination, fixture.destinationPassword);
  await destination.getByRole("button", {name: new RegExp(fixture.previousTitle)}).click();
  const title = destination.getByLabel("Title", {exact: true});
  const slug = destination.getByLabel("Slug", {exact: true});
  assert.equal(await slug.inputValue(), fixture.previousSlug);
  await title.fill(fixture.localTitle);
  const save = destination.waitForResponse(response =>
    response.request().method() === "PUT" && /\/api\/v1\/content\/[^/]+$/.test(new URL(response.url()).pathname));
  await button(destination, "Save draft").click();
  assert.equal((await save).status(), 200);
  await destination.getByText("Signed syndication", {exact: true}).click();
  await button(destination, "Preview proposal").click();
  const mapping = destination.getByRole("group", exact("Map source references"));
  await button(mapping, "Choose article").click();
  await button(mapping, "Search").click();
  await mapping.getByRole("button", {name: /^Select Original title \(uk\)/}).click();
  await button(mapping, "Choose image version").click();
  await button(mapping, "Search").click();
  await mapping.getByRole("button", {name: new RegExp(fixture.mediaID)}).click();
  assert.ok(await button(destination, "Accept into draft").isDisabled());
  const previewResponse = destination.waitForResponse(result =>
    result.request().method() === "POST" && new URL(result.url()).pathname.endsWith("/syndication") &&
    result.request().postDataJSON().operation === "preview");
  await button(destination, "Preview proposal").click();
  const preview = await previewResponse;
  const review = (await preview.json()).plan?.entries[0];
  assert.ok(review?.changes?.some(change => change.path === "title" && change.local_changed), JSON.stringify(review));
  await destination.getByLabel("Choice for title").selectOption("local");
  await button(destination, "Preview proposal").click();
  const response = destination.waitForResponse(result =>
    result.request().method() === "POST" &&
    new URL(result.url()).pathname.endsWith("/syndication") && result.request().postDataJSON().operation === "accept");
  await button(destination, "Accept into draft").click();
  const receipt = await response;
  assert.equal(receipt.status(), 200);
  await destination.getByText(/Draft revision .* is ready for local review/).waitFor();
  assert.equal(await title.inputValue(), fixture.localTitle);
  assert.equal(await slug.inputValue(), fixture.newSlug);
  const decision = receipt.request().postDataJSON();
  assert.equal(Object.values(decision.mappings.articles)[0], fixture.articleID);
  assert.equal(Object.values(decision.mappings.media)[0], fixture.mediaID);
  process.stdout.write(JSON.stringify(decision));
} finally {
  await browser.close();
}
