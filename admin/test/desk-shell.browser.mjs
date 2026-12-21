import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// The desk shell: every screen has an address, the menu follows it, the leave guard protects
// unsaved settings, and Trash (the first list on the admin patterns) restores in bulk and pages
// through numbered pages.
test("desk addresses open screens, keep history and guard unsaved settings", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://shell.localhost";
  const id = number => `60000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const type = {type_id:id(1), key:"post", label:"Post"};
  const summary = (number, title) => ({content_id:id(number), type_id:type.type_id, type_key:"post", title, locale:"en", version:2, draft_revision:3});
  let trash = [summary(11, "Seed packets"), summary(12, "Cover crops"), summary(13, "Old notice")];
  const article = {...summary(20, "Composting in small spaces"), slug:"composting", schema_version:1,
    body:{format:"pressprout.blocks", version:1, blocks:[]}, values:[]};
  const reading = {version:1, default_locale:"en", posts_per_page:20, feed_items:20, feed_content:"links", locales:[{locale:"en"}]};
  const requests = [];
  let operations = {version:0, trace_every:0, trace_retention_minutes:15, maintenance_message:""};
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1280, height:900}});
    page.setDefaultTimeout(5_000);
    await page.addInitScript(() => localStorage.setItem("pressprout.desk.articles.per-page", "2"));
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const reply = (json, status = 200) => route.fulfill({status, json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
      requests.push(`${request.method()} ${path}${url.search}`);
      if (path === "/api/v1/session" && request.method() === "DELETE") return reply({title:"Expired"}, 401);
      if (path === "/api/v1/session") return reply({site_id:id(30), user_id:id(31), username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
        public_origin:"https://public.example"});
      if (path === "/api/v1/settings/operations") {
        if (request.method() === "PUT") operations = {...request.postDataJSON(), version:operations.version + 1};
        return reply({settings:operations});
      }
      if (path === "/api/v1/types") return reply({items:[type]});
      if (path.startsWith("/api/v1/types/")) return reply({version:1, definition:{...type, fields:[]}});
      if (path === "/api/v1/content" && url.searchParams.get("status") === "trash") {
        const number = Number(url.searchParams.get("page")), size = Number(url.searchParams.get("per_page"));
        return reply({items:trash.slice((number - 1) * size, number * size), total:trash.length});
      }
      if (path === "/api/v1/content") return reply({items:[article]});
      const restore = /^\/api\/v1\/content\/([^/]+)\/trash$/.exec(path);
      if (restore && request.method() === "DELETE") {
        assert.equal(request.headers()["if-match"], '"2"');
        trash = trash.filter(item => item.content_id !== restore[1]);
        return reply({...summary(Number(restore[1].slice(-2)), "restored"), content_id:restore[1]});
      }
      if (path === `/api/v1/content/${article.content_id}`) return reply(article);
      if (path.endsWith("/schedule")) return route.fulfill({status:404});
      if (path === "/api/v1/site/reading") return reply(reading);
      return reply({items:[]});
    });

    // A deep link opens its screen, and the menu shows where the reader is.
    await page.goto(origin + "/admin/trash");
    await page.getByRole("heading", {name:"Trash", exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Trash").getAttribute("aria-current"), "page");
    const table = page.getByRole("table", {name:"Trash", exact:true});
    await table.getByRole("row").filter({hasText:"Cover crops"}).waitFor();
    await page.evaluate(() => { window.deskLoaded = true; });

    // Numbered pages are links that keep the page in the address.
    await page.getByRole("link", {name:"Next page", exact:true}).first().click();
    await table.getByRole("row").filter({hasText:"Old notice"}).waitFor();
    assert.ok(requests.includes("GET /api/v1/content?page=2&per_page=2&status=trash"));
    assert.equal(new URL(page.url()).search, "?paged=2");
    await page.getByRole("link", {name:"Previous page", exact:true}).first().click();
    await table.getByRole("row").filter({hasText:"Cover crops"}).waitFor();

    // Bulk restore sends one conditional request per selected article.
    await table.getByRole("checkbox", {name:"Select Seed packets", exact:true}).check();
    await table.getByRole("checkbox", {name:"Select Cover crops", exact:true}).check();
    await page.getByRole("combobox", {name:"Bulk actions", exact:true}).selectOption("restore");
    await page.getByRole("button", {name:"Apply", exact:true}).click();
    await page.getByRole("status").filter({hasText:"2 articles restored as unpublished drafts."}).waitFor();
    assert.equal(requests.filter(line => line.startsWith("DELETE")).length, 2);
    await table.getByRole("row").filter({hasText:"Old notice"}).waitFor();
    assert.equal(await page.getByRole("link", {name:"Next page", exact:true}).count(), 0);

    // Menu links move without a page load; Back returns to the previous screen.
    await openMenuEntry(page, "Reading settings");
    await page.getByRole("heading", {name:"Reading settings", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/settings/reading");
    assert.equal(await page.evaluate(() => window.deskLoaded), true);
    assert.equal(await page.evaluate(() => document.activeElement?.id), "main");
    await page.goBack();
    await page.getByRole("heading", {name:"Trash", exact:true}).waitFor();
    await page.goForward();
    await page.getByLabel("Posts per page", {exact:true}).waitFor();

    // Unsaved settings ask before leaving, by menu and by Back.
    await page.getByLabel("Posts per page", {exact:true}).fill("12");
    page.once("dialog", dialog => void dialog.dismiss());
    await openMenuEntry(page, "Trash");
    assert.equal(new URL(page.url()).pathname, "/admin/settings/reading");
    assert.equal(await page.getByLabel("Posts per page", {exact:true}).inputValue(), "12");
    page.once("dialog", dialog => void dialog.dismiss());
    await page.goBack();
    await page.waitForFunction(() => location.pathname === "/admin/settings/reading");
    assert.equal(await page.getByLabel("Posts per page", {exact:true}).inputValue(), "12");
    page.once("dialog", dialog => void dialog.accept());
    await openMenuEntry(page, "Trash");
    await page.getByRole("heading", {name:"Trash", exact:true}).waitFor();

    // An article address opens the editor; the editor's list button returns to the library.
    await page.goto(origin + `/admin/articles/${article.content_id}`);
    await page.getByRole("textbox", {name:"Title", exact:true}).waitFor();
    assert.equal(await page.getByRole("textbox", {name:"Title", exact:true}).inputValue(), article.title);
    assert.equal(await menuEntry(page, "All articles").getAttribute("aria-current"), "page");
    await page.locator(".ps-editor-browse").click();
    await page.getByRole("region", {name:"Articles", exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname, "/admin/articles");

    // Old publication event links move to the diagnostics address; unknown addresses explain.
    await page.goto(origin + "/admin/?publication_event=e1");
    await page.waitForFunction(() => location.pathname === "/admin/tools/diagnostics");
    assert.equal(new URL(page.url()).searchParams.get("publication_event"), "e1");
    await page.goto(origin + "/admin/no-such-screen");
    await page.getByRole("heading", {name:"This screen is not available", exact:true}).waitFor();

    await page.goto(origin + "/admin/settings/operations");
    const message = page.getByRole("textbox", {name:"Maintenance message", exact:true});
    const save = page.getByRole("button", {name:"Save operational settings"});
    for (const letter of ["ї", "🌻"]) {
      await message.fill(letter.repeat(500));
      await save.click();
      await page.getByText("Operational settings saved and applied live.").waitFor();
      assert.equal(operations.maintenance_message, letter.repeat(500));
      assert.equal(await message.inputValue(), letter.repeat(500));
    }
    await message.fill("🌻".repeat(501));
    await save.click();
    await page.getByText("The maintenance message cannot exceed 500 characters.").waitFor();
    assert.equal(operations.version, 2);
    await message.fill(operations.maintenance_message);

    // A sign-out after expiry must not erase the user's local drafts.
    const recoveryCount = (seed = false) => page.evaluate(async ({seed,account}) => {
      const db = await new Promise((resolve,reject) => {
        const request = indexedDB.open("pressprout-draft-recovery", 1);
        request.onupgradeneeded = () => {
          const copies = request.result.createObjectStore("copies", {keyPath:"id"});
          copies.createIndex("scope", ["account","scope"]);
          request.result.createObjectStore("catalog", {keyPath:"id"});
          request.result.createObjectStore("epochs");
        };
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      try {
        const tx = db.transaction(["copies","catalog"],"readwrite");
        if (seed) for (const name of ["copies","catalog"]) tx.objectStore(name).put({id:"draft",account,scope:"other"});
        const count = tx.objectStore("copies").count();
        return await new Promise((resolve,reject) => {
          tx.oncomplete = () => resolve(count.result);
          tx.onabort = () => reject(tx.error);
        });
      } finally { db.close(); }
    }, {seed,account:id(30)+"/"+id(31)});
    assert.equal(await recoveryCount(true), 1);
    await page.getByRole("button", {name:"Sign out", exact:true}).click();
    await page.getByRole("button", {name:"Sign in", exact:true}).waitFor();
    assert.equal(await recoveryCount(), 1);

    // The Polish pack comes from each catalog.
    await page.goto(origin + "/admin/trash");
    await page.getByRole("combobox", {name:"Interface language", exact:true}).selectOption("pl");
    await page.getByRole("heading", {name:"Kosz", exact:true}).waitFor();
    await menuEntry(page, "Ustawienia czytania").waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
