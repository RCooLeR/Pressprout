import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import test from "node:test";
import {chromium} from "playwright";
import {article, buildDesk, id, libraryRoutes, librarySession, types} from "./content-library-fixture.mjs";

test("pending comments span articles without opening their discussion boxes", async () => {
  const desk = await buildDesk();
  const origin = "http://discussion.localhost";
  const state = {requests:[], session:librarySession({capabilities:["discussion"], locale:"en"}),
    articles:[article(4, "First"), article(5, "First edition", {type:1})]};
  const writes = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    await page.route(origin + "/**", libraryRoutes(desk, state));
    await page.route(origin + "/api/v1/types", route => route.fulfill({json:{items:[
      types[0], {...types[1], settings:{supports:["editor"]}},
    ]}}));
    await page.route(origin + "/api/v1/discussion/pending*", route => {
      const n = route.request().url().endsWith("?after=second") ? 1 : 0;
      const item = state.articles[n];
      return route.fulfill({json:{items:[{id:id(10+n), content_id:item.content_id, title:item.title,
        version:3+n, created_at:item.modified_at, author_name:"Reader", body:"Hello", kind:"comment", status:"pending"}],
        next:n ? undefined : "second"}});
    });
    await page.route(origin + "/api/v1/content/" + state.articles[1].content_id + "/discussion?status=spam", route =>
      route.fulfill({json:{items:[{id:id(11), version:7, created_at:state.articles[1].modified_at, author_name:"Reader",
        body:"Hello", kind:"comment", status:"spam"}]}}));
    await page.route(origin + "/api/v1/content/*/discussion/*", route => {
      const req = route.request();
      writes.push([req.method(), new URL(req.url()).pathname, req.headers()["if-match"], req.postDataJSON()]);
      return route.fulfill({json:{id:id(9+Math.min(writes.length, 2)), status:req.postDataJSON().status}});
    });
    await page.goto(origin + "/admin/pending-comments");
    for (const [n, item] of state.articles.entries()) {
      if (n) await page.getByRole("button", {name:"Next discussion page"}).click();
      await page.locator(".ps-discussion").getByText(item.title).waitFor();
      await page.getByLabel("Moderation status for Reader").selectOption(n ? "spam" : "approved");
      await page.getByRole("button", {name:"Update discussion status"}).click();
      await page.getByText("No discussion on this page.").waitFor();
      assert.deepEqual(writes[n], ["PUT", "/api/v1/content/"+item.content_id+"/discussion/"+id(10+n), '"'+(3+n)+'"', {status:n ? "spam" : "approved"}]);
    }
    await page.getByRole("link",{name:"Open discussion for First edition"}).press("Enter");
    await page.getByLabel("Moderation status for Reader").selectOption("approved");
    await page.getByRole("button",{name:"Update discussion status"}).click();
    await page.getByText("No discussion on this page.").waitFor();
    assert.deepEqual(writes[2], ["PUT", "/api/v1/content/"+state.articles[1].content_id+"/discussion/"+id(11), '"7"', {status:"approved"}]);
  } finally {
    await browser.close();
  }
});

test("discussion form preserves over-budget UTF-8 text and counts CRLF", async () => {
  const template = await readFile(new URL("../../internal/rendering/default-discussion.html", import.meta.url), "utf8");
  const form = template.match(/<form .*?<\/form>/s)[0].replaceAll("{{.BodyLimit}}", "8000")
    .replaceAll("{{.AuthorNameLimit}}", "160").replaceAll(/{{.*?}}/g, "sample");
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage();
    await page.setContent(form + template.match(/<script>.*?<\/script>/s)[0]);
    await page.evaluate(() => document.addEventListener("submit", event => {
      if (!event.defaultPrevented) document.title = "sent";
      event.preventDefault();
    }));
    const body = page.locator("textarea");
    for (const text of ["Ж".repeat(4001), "Ж".repeat(5000), "Ж".repeat(3999)+"\nx"]) {
      await body.fill(text);
      await page.locator("button").click();
      assert.equal(await page.title(), "");
      assert.equal(await body.inputValue(), text);
      assert.equal(await page.getByRole("alert").count(), 1);
    }
    await body.fill("Ж".repeat(4000));
    await page.locator("button").click();
    assert.equal(await page.title(), "sent");
  } finally {
    await browser.close();
  }
});
