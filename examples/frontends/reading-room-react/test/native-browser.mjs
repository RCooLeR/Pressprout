import assert from "node:assert/strict";
import { createRequire } from "node:module";
const require = createRequire(
  `${process.env.READER_NODE_MODULES}/package.json`,
);
const { chromium } = require("playwright");
const frontend = process.env.READER_FRONTEND,
  api = process.env.READER_API,
  output = process.env.READER_SCREENSHOTS;
const browser = await chromium.launch({
  headless: true,
  args: ["--no-sandbox"],
});
try {
  const context = await browser.newContext({
    viewport: { width: 1360, height: 900 },
  });
  await context.addCookies([{
    name: "reader_test_cookie",
    value: "should-not-be-sent",
    url: api,
  }]);
  const page = await context.newPage();
  page.setDefaultTimeout(20000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const requests = [];
  page.on("request", (r) => {
    if (r.url().startsWith(api + "/_pressprout/api/v1/")) requests.push(r);
  });
  await page.goto(frontend);
  await page.getByRole("heading", { name: "Latest stories" }).waitFor();
  await page.keyboard.press("Tab");
  assert.equal(
    await page.evaluate(() => document.activeElement?.className),
    "skip",
  );
  await page.keyboard.press("Enter");
  assert.equal(
    await page.locator("main").evaluate((e) => e === document.activeElement),
    true,
  );
  await page.getByRole("button", { name: "A quieter kind of attention" })
    .waitFor();

  await page.getByLabel("Search stories").fill("attention");
  await page.getByLabel("Story type").selectOption("reader/story");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page.waitForFunction(() => document.querySelectorAll(".card").length === 1);
  await page.getByRole("button", { name: "A quieter kind of attention" }).click();
  await page.getByRole("heading", { name: "A quieter kind of attention" }).waitFor();
  await page.getByRole("button", { name: /Back to search results/ }).click();
  await page.getByRole("button", { name: "A quieter kind of attention" }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("q"), "attention");
  assert.equal(new URL(page.url()).searchParams.get("type"), "reader/story");
  assert.equal(await page.getByLabel("Search stories").inputValue(), "attention");
  assert.equal(await page.getByLabel("Story type").inputValue(), "reader/story");

  await page.getByLabel("Search stories").fill("no-such-reading-room-result-93457");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page.getByText("No stories match your search.").waitFor();
  await page.getByRole("button", { name: "Clear search" }).click();
  await page.getByRole("button", { name: "A quieter kind of attention" }).waitFor();
  assert.equal(new URL(page.url()).searchParams.has("q"), false);
  assert.equal(new URL(page.url()).searchParams.has("type"), false);

  await page.getByRole("link", { name: "Featured story" }).waitFor();
  await page.evaluate(() => document.activeElement?.blur());
  await page.screenshot({
    path: `${output}/reader-desktop.png`,
    fullPage: true,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: `${output}/reader-mobile.png`,
    fullPage: true,
  });
  await page.setViewportSize({ width: 1360, height: 900 });
  await page.getByRole("button", { name: /More stories/ }).click();
  await page.getByRole("button", { name: "Archive story 00" }).waitFor();
  await page.getByRole("button", { name: "A quieter kind of attention" })
    .click();
  await page.getByRole("heading", { name: "A quieter kind of attention" })
    .waitFor();
  await page.getByText("A real public story from the native host.").waitFor();
  assert.equal(
    await page.locator("strong").filter({ hasText: "Careful reading" }).count(),
    1,
  );
  await page.getByRole("listitem").filter({ hasText: "A public list item" })
    .waitFor();
  await page.getByRole("button", { name: "AR", exact: true }).click();
  await page.getByRole("heading", { name: "انتباه أكثر هدوءاً" }).waitFor();
  assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: `${output}/reader-ar-mobile.png`,
    fullPage: true,
  });
  assert.equal(
    await page.evaluate(() =>
      document.documentElement.scrollWidth <= innerWidth
    ),
    true,
  );
  await page.getByLabel("اللغة").selectOption("uk");
  await page.getByRole("heading", { name: "Тиха увага" }).waitFor();
  assert.equal(await page.locator("html").getAttribute("dir"), "ltr");
  let markDelayed;
  const delayed = new Promise((resolve) => {
    markDelayed = resolve;
  });
  await page.route("**/_pressprout/api/v1/content?*", async (route) => {
    if (new URL(route.request().url()).searchParams.get("locale") === "ar") {
      markDelayed();
      await new Promise((resolve) => setTimeout(resolve, 700));
    }
    try {
      await route.continue();
    } catch {}
  });
  await page.locator("#language").selectOption("ar");
  await Promise.race([
    delayed,
    new Promise((_, reject) =>
      setTimeout(() => reject(new Error("delayed request not observed")), 10000)
    ),
  ]);
  await page.locator("#language").selectOption("fr");
  await page.getByText("No stories here yet.").waitFor();
  assert.equal(await page.locator("html").getAttribute("lang"), "fr");
  await page.waitForTimeout(900);
  assert.equal(await page.getByText("No stories here yet.").count(), 1);
  await page.unrouteAll({ behavior: "wait" });
  await page.locator("#language").selectOption("en");
  await page.getByRole("button", { name: "A quieter kind of attention" })
    .click();
  await page.getByRole("heading", { name: "A quieter kind of attention" })
    .waitFor();
  const withdrawal = await page.request.post(frontend + "/__fixture/withdraw");
  assert.equal(withdrawal.status(), 204);
  await page.reload();
  await page.getByRole("alert").getByText("We couldn’t load this page.")
    .waitFor();
  await page.getByRole("button", { name: "Latest stories", exact: true })
    .click();
  await page.getByRole("heading", { name: "Latest stories" }).waitFor();
  assert.equal(
    await page.getByRole("button", { name: "A quieter kind of attention" })
      .count(),
    0,
  );
  for (const req of requests) {
    const headers = await req.allHeaders();
    assert.equal(headers.cookie, undefined);
    assert.equal(headers.authorization, undefined);
  }
  assert.ok(requests.some((r) => {
    const url = new URL(r.url());
    return url.pathname.endsWith("/search") &&
      url.searchParams.get("q") === "attention" &&
      url.searchParams.get("type") === "reader/story";
  }));
  assert.ok(requests.some((r) => r.url().includes("/navigation?")));
  assert.ok(requests.some((r) => r.url().includes("/content/resolve?")));
  assert.deepEqual(errors, []);
  console.log(
    "PASS real cross-origin reader, translations, RTL, withdrawal and anonymous requests",
  );
  await context.close();
} finally {
  await browser.close();
}
