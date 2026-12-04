import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { mkdir } from "node:fs/promises";
import { isAbsolute } from "node:path";

const require = createRequire(`${process.env.READER_NODE_MODULES}/package.json`);
const { chromium } = require("playwright");
const frontend = process.env.READER_FRONTEND, api = process.env.READER_API, output = process.env.READER_SCREENSHOTS;
assert(frontend && api && output && isAbsolute(output));
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ headless: true, args: ["--no-sandbox"] });
try {
  const context = await browser.newContext({ viewport: { width: 1360, height: 900 } });
  await context.addCookies([{ name: "visitor_fixture_cookie", value: "must-not-travel-with-fetch", url: api }]);
  await context.route("**/*", (route) => {
    const url = new URL(route.request().url());
    return [frontend, api].includes(url.origin) ? route.continue() : route.abort();
  });
  const page = await context.newPage(); page.setDefaultTimeout(20000);
  const errors = [], posts = [], statuses = [];
  page.on("response", (response) => { if (response.request().method() === "POST" && response.url().startsWith(api + "/_pressprout/")) statuses.push({ kind: response.url().includes("/forms/") ? "form" : "comment", status: response.status() }) });
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => { if (request.url().startsWith(api + "/_pressprout/") && request.method() === "POST") posts.push(request) });
  const control = async (name) => { const response = await page.request.post(frontend + "/__fixture/" + name); assert(response.status() === 204, "private fixture control failed") };
  const state = async () => { const response = await page.request.get(frontend + "/__fixture/state"); assert.equal(response.status(), 200); return response.json() };
  const formPosts = () => posts.filter((request) => request.url().includes("/_pressprout/forms/"));
  const commentPosts = () => posts.filter((request) => request.url().includes("/_pressprout/discussion/"));
  await page.goto(frontend);
  await page.getByRole("button", { name: "Letters from the reading room", exact: true }).click();
  await page.getByRole("heading", { name: "Letters from the reading room", exact: true }).waitFor();
  await page.getByText("What stayed with you after reading?", { exact: true }).waitFor({ state: "hidden" });
  const discussion = page.getByRole("region", { name: "Discussion", exact: true });
  await discussion.getByRole("button", { name: "More approved comments", exact: true }).waitFor();
  let form = page.getByRole("form", { name: "Share a reading note", exact: true });
  await form.waitFor();
  await page.screenshot({ path: `${output}/visitor-native-desktop.png`, fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("region", { name: "Share a reading note", exact: true }).screenshot({ path: `${output}/visitor-native-mobile.png` });
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await page.setViewportSize({ width: 1360, height: 900 });

  // Replacing a page while continuation is pending must release its busy state.
  await control("delay-more");
  const continuation = page.waitForRequest((request) => request.url().startsWith(api + "/_pressprout/api/v1/discussion?") && new URL(request.url()).searchParams.has("after"));
  await discussion.getByRole("button", { name: "More approved comments", exact: true }).click(); await continuation;
  await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.getByRole("button", { name: "More approved comments", exact: true }).waitFor();
  assert.equal(await discussion.getByRole("button", { name: "More approved comments", exact: true }).isEnabled(), true);

  await form.getByLabel("Reference number (required)", { exact: true }).fill("9223372036854775807");
  await form.getByLabel("Name (required)", { exact: true }).fill("😀".repeat(9));
  await form.getByLabel("Precise amount", { exact: true }).fill("12345678901234567890123456.123456789012");
  await form.getByLabel("Follow-up", { exact: true }).selectOption("false");
  await form.getByLabel("Contact preference", { exact: true }).selectOption({ label: "By mail" });
  await form.getByLabel("Topics", { exact: true }).selectOption([{ label: "No topic" }, { label: "Field notes" }]);
  await form.getByLabel("Short note", { exact: true }).fill("😀");
  await form.getByRole("button", { name: "Submit response", exact: true }).click();
  await page.getByText("Check the length of Name.", { exact: true }).waitFor();
  assert.equal(formPosts().length, 0, "invalid Unicode length reached the server");
  assert.equal(await form.getByLabel("Name (required)", { exact: true }).getAttribute("maxlength"), null);
  await form.getByLabel("Name (required)", { exact: true }).fill("😀".repeat(8));
  const validation = page.waitForResponse((response) => response.url().startsWith(api + "/_pressprout/forms/") && response.status() === 422);
  await form.getByRole("button", { name: "Submit response", exact: true }).click(); await validation;
  await page.getByText(/^Check the values and complete the required fields/).waitFor();
  assert.equal((await state()).form_receipts, 0);
  // Unanswered, a real empty token, and optional clearing remain distinct.
  const preference = form.getByLabel("Contact preference", { exact: true });
  await preference.selectOption({ label: "No contact" }); assert.equal(await preference.inputValue(), "0");
  await preference.selectOption({ label: "Select an answer" }); assert.equal(await preference.inputValue(), "");
  await preference.selectOption({ label: "No contact" });
  await control("drop-form");
  await form.getByRole("button", { name: "Submit response", exact: true }).click();
  try { await page.getByText(/^Delivery could not be confirmed/).waitFor() }
  catch (error) {
    process.stderr.write("Visitor failure metadata: " + JSON.stringify({ statuses, state: await state(), messages: await page.locator(".visitor-status").allTextContents(), invalid: await form.evaluate((element) => [...element.elements].filter((input) => input.validity && !input.validity.valid).map((input) => ({ id: input.id, missing: input.validity.valueMissing, type: input.validity.typeMismatch }))) }) + "\n");
    throw error;
  }
  assert.equal(await form.getByLabel("Name (required)", { exact: true }).isEditable(), false);
  const beforeRetry = formPosts().length;
  await page.waitForTimeout(400); assert.equal(formPosts().length, beforeRetry, "uncertain result retried itself");
  await control("allow-form");
  await form.getByRole("button", { name: "Retry original response", exact: true }).click();
  await page.getByText("Your response was received.", { exact: true }).waitFor();
  const formRequests = formPosts();
  assert(formRequests.at(-1).postData() === formRequests.at(-2).postData(), "form retry changed the encoded payload");
  const data = await state();
  assert.equal(data.form_receipts, 1); assert.equal(data.mail_intents, 1);
  for (const check of ["exact_integer", "unicode_characters", "exact_decimal", "explicit_false", "choice_tokens", "single_codepoint", "empty_choice"]) assert.equal(data.value_checks[check], true, "native form value check failed");

  await page.getByRole("button", { name: "Submit another response", exact: true }).click();
  form = page.getByRole("form", { name: "Share a reading note", exact: true }); await form.waitFor();
  await form.getByLabel("Reference number (required)", { exact: true }).fill("7");
  await form.getByLabel("Name (required)", { exact: true }).fill("Alex");
  await control("change-form");
  await form.getByRole("button", { name: "Submit response", exact: true }).click();
  await page.getByText(/^The form or response changed/).waitFor();
  assert.equal((await state()).form_receipts, 1);
  await page.getByRole("button", { name: "Load current form and start again", exact: true }).click();
  await page.getByRole("form", { name: "Share a reading note, updated", exact: true }).waitFor();

  // A reply label may come only from the current approved page.
  await discussion.getByRole("button", { name: "Reply to Reader 5", exact: true }).click();
  await control("hide-reader-five");
  await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.getByText("a selected comment not shown on this page", { exact: false }).waitFor();
  assert.equal(await discussion.locator(".visitor-reply").textContent().then((value) => value.includes("Reader 5")), false);
  await discussion.getByRole("button", { name: "Cancel reply", exact: true }).click();
  await discussion.getByRole("button", { name: "Reply to Reader 4", exact: true }).click();
  let comment = discussion.getByRole("form", { name: "Comment on this story", exact: true });
  await comment.getByLabel("Display name (required)", { exact: true }).fill("A reader");
  await comment.getByLabel("Comment (required)", { exact: true }).fill("A careful reply from the visitor fixture.");
  await comment.getByRole("button", { name: "Submit comment", exact: true }).click();
  await discussion.getByText("Your comment was accepted.", { exact: true }).waitFor();
  assert.equal(await discussion.locator(".visitor-comments").getByText("A careful reply from the visitor fixture.", { exact: true }).count(), 0);
  assert.equal((await state()).pending_comments, 1);
  await control("approve-next");
  await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.locator(".visitor-comments").getByText("A careful reply from the visitor fixture.", { exact: true }).waitFor();
  await discussion.getByRole("button", { name: "Write another comment", exact: true }).click();
  await discussion.getByRole("button", { name: "Reply to Reader 4", exact: true }).waitFor();
  await discussion.getByRole("button", { name: "Reply to Reader 4", exact: true }).click();
  comment = discussion.getByRole("form", { name: "Comment on this story", exact: true });
  await comment.getByLabel("Display name (required)", { exact: true }).fill("A reader");
  await comment.getByLabel("Comment (required)", { exact: true }).fill("A comment whose response will be lost.");
  await control("drop-comment");
  await comment.getByRole("button", { name: "Submit comment", exact: true }).click();
  await discussion.getByText(/^Delivery could not be confirmed/).waitFor();
  await control("hide-reader-four");
  await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.getByText("a selected comment not shown on this page", { exact: false }).waitFor();
  assert.equal(await discussion.locator(".visitor-reply").textContent().then((value) => value.includes("Reader 4")), false);
  await page.getByRole("button", { name: /All stories/ }).click();
  await page.getByRole("button", { name: "Letters from the reading room", exact: true }).click();
  await discussion.getByRole("button", { name: "Retry original comment", exact: true }).waitFor();
  assert.equal(await discussion.getByLabel("Comment (required)", { exact: true }).inputValue(), "A comment whose response will be lost.");
  await control("allow-comment");
  await discussion.getByRole("button", { name: "Retry original comment", exact: true }).click();
  await discussion.getByText("Your comment was accepted.", { exact: true }).waitFor();
  const commentRequests = commentPosts();
  assert(commentRequests.at(-1).postData() === commentRequests.at(-2).postData(), "comment retry changed immutable identity/payload");
  assert.equal((await state()).pending_comments, 1);
  await discussion.getByRole("button", { name: "Write another comment", exact: true }).click();
  comment = discussion.getByRole("form", { name: "Comment on this story", exact: true }); await comment.waitFor();
  await comment.getByLabel("Display name (required)", { exact: true }).fill("A reader");
  await comment.getByLabel("Comment (required)", { exact: true }).fill("A throttled response stays editable.");
  await control("throttle");
  await comment.getByRole("button", { name: "Submit comment", exact: true }).click();
  await discussion.getByText(/^Too many responses/).waitFor();
  assert.equal(await comment.getByRole("button", { name: "Submit comment", exact: true }).isDisabled(), true);
  assert.equal(await comment.getByLabel("Comment (required)", { exact: true }).inputValue(), "A throttled response stays editable.");
  await control("close-thread"); await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.getByText(/^This discussion is closed/).waitFor();
  assert.equal(await discussion.getByRole("form", { name: "Comment on this story", exact: true }).count(), 0);
  await control("withdraw"); await discussion.getByRole("button", { name: "Refresh discussion", exact: true }).click();
  await discussion.getByText("There is no public discussion available for this story.", { exact: true }).waitFor();
  assert.equal(await discussion.locator(".visitor-comments").count(), 0);
  await page.reload(); await page.getByRole("alert").filter({ hasText: /couldn’t load this page/ }).waitFor();
  assert.equal(await page.getByText("A story from the local native CMS.", { exact: true }).count(), 0);
  assert.equal((await state()).credentials_refused, 0);
  for (const request of posts) {
    const headers = await request.allHeaders();
    assert.equal(headers.cookie, undefined); assert.equal(headers.authorization, undefined);
    assert.equal(headers.origin, frontend);
    assert.equal(new URL(request.url()).search, "");
  }
  assert.deepEqual(errors, []);
  process.stdout.write("PASS native visitor controls, Unicode/exact values, conditional validation, immutable lost-response retry, moderation, current parent labels, pagination replacement, rate/policy/withdrawal and credential-free CORS; desktop/mobile captured.\n");
} finally { await browser.close() }
