import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("the overview summarizes existing desk queues and keeps the theme choice", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url), "utf8");
  const origin = "http://desk.localhost";
  const timezoneId = "America/New_York";
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const type = {type_id:id(9), key:"post", label:"Post"};
  const article = (number, title, visibility, draft, published) => ({
    content_id:id(number), type_id:type.type_id, version:1, draft_revision:draft, published_revision:published,
    title, locale:"en", slug:"item-" + number, visibility, values:[], schema_version:1,
    body:{format:"pressprout.blocks", version:1, blocks:[{id:id(100 + number), type:"core.paragraph", version:1, attrs:{text:"Body."}}]},
  });
  const articles = [article(1, "Live with edits", "public", 3, 2), article(2, "Fresh draft", "draft", 1, 0)];
  const requests = [];
  const pageErrors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US", timezoneId, viewport:{width:1280, height:900}});
    let operate = true;
    await context.route(origin + "/**", async route => {
      const request = route.request();
      const {pathname:path, searchParams:query} = new URL(request.url());
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><html lang="en"><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
      if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      requests.push({path, query:Object.fromEntries(query), operate});
      if (path === "/api/v1/session") return route.fulfill({json:{
        username:operate ? "operator" : "editor", role:operate ? "admin" : "editor", site_id:id(6), user_id:id(operate ? 7 : 8),
        public_origin:"https://public.example", can_edit:true, can_publish:operate, can_operate:operate,
      }});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === `/api/v1/types/${type.type_id}`) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:articles}});
      const candidate = articles.find(item => path === `/api/v1/content/${item.content_id}`);
      if (candidate) return route.fulfill({json:candidate});
      if (path.endsWith("/schedule")) return route.fulfill({status:404, json:{title:"No schedule"}});
      if (path === "/api/v1/reviews") return route.fulfill({json:{items:[{id:"r1"}, {id:"r2"}], next:"page 2"}});
      if (path === "/api/v1/editorial-calendar") return route.fulfill({json:{items:[{
        schedule_id:id(20), content_id:articles[1].content_id, title:"Fresh draft", locale:"en", revision:1,
        due_at:"2026-10-02T13:00:00Z", timezone:timezoneId, state:"pending", visibility:"public", action:"publish",
      }]}});
      if (path === "/api/v1/mail") return route.fulfill({json:{items:[{mail_id:"m1", state:"unknown"}]}});
      return route.fulfill({json:{items:[], layouts:[]}});
    });
    const page = await context.newPage();
    page.on("pageerror", error => pageErrors.push(error));
    page.setDefaultTimeout(5_000);
    await page.clock.setFixedTime(new Date("2026-10-01T12:00:00Z"));
    await page.goto(origin + "/admin/");
    const button = name => page.getByRole("button", {name, exact:true});
    const nav = page.getByRole("navigation", {name:"Workspace", exact:true});

    await nav.getByRole("link", {name:"Overview", exact:true}).click();
    await page.getByRole("heading", {name:"Overview", exact:true}).waitFor();
    await page.locator(".ps-overview-card strong").filter({hasText:"2+"}).waitFor();
    assert.deepEqual(await page.locator(".ps-overview-card strong").allTextContents(), ["2+", "1", "1"]);
    const calendar = requests.find(item => item.path === "/api/v1/editorial-calendar");
    assert.deepEqual(calendar.query, {from:"2026-10-01", through:"2026-10-07", timezone:timezoneId, state:"pending"});
    assert.equal(requests.find(item => item.path === "/api/v1/mail").query.state, "unknown");
    assert.equal(requests.find(item => item.path === "/api/v1/reviews").query.pending, "true");

    await auditExpandedLayout(page,"Overview populated attention and recent work");
    assert.equal(await page.locator(".ps-page-heading").getByRole("button",{name:"New article",exact:true}).isVisible(),true);
    const rows = page.locator(".ps-overview-list li");
    assert.deepEqual(await rows.nth(0).locator(".ps-state").allTextContents(), ["Published", "Unpublished changes"]);
    assert.deepEqual(await rows.nth(1).locator(".ps-state").allTextContents(), ["Draft"]);
    assert.match(await page.locator(".ps-overview-upcoming time").textContent(), /9:00/);

    await page.locator(".ps-overview-card").filter({hasText:"Mail with unknown outcome"}).click();
    assert.equal(await nav.getByRole("link", {name:"Mail", exact:true}).getAttribute("aria-current"), "page");
    await nav.getByRole("link", {name:"Overview", exact:true}).click();
    await rows.nth(0).getByRole("button").click();
    await page.getByRole("heading", {name:"Edit article", exact:true}).waitFor();
    assert.equal(await page.getByLabel("Title", {exact:true}).inputValue(), "Live with edits");
    assert.equal(await nav.getByRole("link", {name:"All articles", exact:true}).getAttribute("aria-current"), "page");

    await button("Switch to dark theme").click();
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), "dark");
    await page.reload();
    await button("Switch to light theme").waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), "dark");
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).colorScheme), "dark");

    operate = false;
    requests.length = 0;
    await page.reload();
    await nav.getByRole("link", {name:"Overview", exact:true}).click();
    await page.locator(".ps-overview-card strong").filter({hasText:"2+"}).waitFor();
    assert.equal(await page.locator(".ps-overview-card").count(), 2);
    assert.equal(requests.some(item => item.path === "/api/v1/mail"), false);
    assert.deepEqual(pageErrors, []);
  } finally {
    await browser.close();
  }
});
