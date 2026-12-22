import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry} from "./desk-menu.mjs";

// The media library in the desk: filters kept in the address, uploads by button and by drop
// with per-file progress, attachment details with library alt text and caption, bulk delete
// that keeps files in use, list mode and the operator's media rights report.
test("media library filters, uploads, edits attachment details and deletes in bulk", {timeout:90_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url), "utf8");
  const origin = "http://media.localhost";
  const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const file = (number, name, type, extra = {}) => ({version_id:id(number), file_id:id(number + 100), name, detected_type:type, bytes:2048 * number,
    editorial:false, featured_rendition:false, inline_rendition:false, created_at:`2026-11-${String(10 + number).padStart(2, "0")}T09:00:00Z`,
    attached:false, version_count:1, ...extra});
  let library = [file(9, "reading-room.png", "image/png"), file(8, "plot-map.pdf", "application/pdf", {attached:true}),
    file(7, "seedlings.jpg", "image/jpeg"), file(6, "notes.txt", "text/plain; charset=utf-8")];
  const texts = new Map();
  const requests = [];
  const errors = [];
  let uploaded = 20;
  let capabilities = ["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"];
  let modules;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1280, height:900}});
    page.setDefaultTimeout(6_000);
    page.on("pageerror", error => errors.push(error.message));
    let discard = true;
    page.on("dialog", dialog => void (discard ? dialog.accept() : dialog.dismiss()));
    const jpeg = Buffer.from("/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAACf/EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AKp//2Q==", "base64");
    await page.route(origin + "/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const reply = (json, status = 200) => route.fulfill({status, json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
      if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css});
      requests.push(`${request.method()} ${path}${url.search}`);
      if (path === "/api/v1/session") return reply({username:"operator", role:"admin", capabilities, modules,
        public_origin:"https://public.example"});
      if (path === "/api/v1/site/reading") return reply({version:1, default_locale:"en", locales:[{locale:"en"}, {locale:"uk"}], posts_per_page:20});
      if (path === "/api/v1/media/files/months") return reply({items:[{month:"2026-11", files:library.length}, {month:"2026-10", files:2}]});
      if (path === "/api/v1/media/files" && request.method() === "GET") {
        let items = library;
        if (url.searchParams.get("type") === "image") items = items.filter(item => item.detected_type.startsWith("image/"));
        if (url.searchParams.get("unattached") === "1") items = items.filter(item => !item.attached);
        const limit = Number(url.searchParams.get("limit") ?? 50);
        const before = url.searchParams.get("before");
        if (before) items = items.filter(item => item.version_id < before);
        return reply(items.length > limit ? {items:items.slice(0, limit), next:items[limit - 1].version_id} : {items});
      }
      if (path === "/api/v1/media/files" && request.method() === "POST") {
        const name = url.searchParams.get("name");
        if (name === "broken.txt") return reply({title:"Storage failed", detail:"The private file store is full."}, 507);
        const version = file(uploaded++, name, name.endsWith(".png") ? "image/png" : "text/plain; charset=utf-8");
        library = [version, ...library];
        return reply(version, 201);
      }
      const versions = /^\/api\/v1\/media\/files\/([^/]+)\/versions$/.exec(path);
      if (versions?.[1] === id(108) && request.method() === "POST") {
        const replacement = file(31, "new.pdf", "application/pdf", {file_id:id(108), created_at:"2026-12-04T10:00:00Z"});
        library.unshift(replacement);
        return reply({version_id:id(31), file_id:id(108), name:"new.pdf", bytes:4096, detected_type:"application/pdf"}, 201);
      }
      if (versions?.[1] === id(108)) return reply(url.searchParams.get("before") === id(8)
        ? {items:[file(5, "older.pdf", "application/pdf", {file_id:id(108), attached:true, used_by_package:true})]}
        : {items:library.filter(item => item.file_id === id(108)).map(item => ({...item, attached:false, editorial:item.version_id === id(8)})), next:id(8)});
      if (versions) return reply({items:library.filter(item => item.file_id === versions[1])});
      const remove = /^\/api\/v1\/media\/files\/([^/]+)$/.exec(path);
      if (remove && request.method() === "DELETE") {
        const target = library.find(item => item.file_id === remove[1]);
        if (target?.attached) return reply({title:"Media in use"}, 409);
        library = library.filter(item => item.file_id !== remove[1]);
        return route.fulfill({status:204});
      }
      if (/\/preview$/.test(path)) return route.fulfill({status:200, contentType:"image/jpeg", body:jpeg});
      const textMatch = /^\/api\/v1\/media\/versions\/([^/]+)\/texts$/.exec(path);
      if (textMatch) {
        const key = `${textMatch[1]}:${url.searchParams.get("locale")}`;
        const saved = texts.get(key) ?? {alt:"", caption:"", revision:0};
        if (request.method() === "PUT") {
          if (request.headers()["if-match"] !== `"${saved.revision}"`) return reply({title:"Stale"}, 412);
          const body = request.postDataJSON();
          texts.set(key, {alt:body.alt, caption:body.caption, revision:saved.revision + 1});
        }
        return reply({version_id:textMatch[1], locale:url.searchParams.get("locale"), ...texts.get(key) ?? saved});
      }
      if (/\/description$/.test(path)) return reply({description:"", revision:0});
      if (/\/rights$/.test(path)) return reply({version_id:id(9), file_id:id(109), name:"reading-room.png", territory:url.searchParams.get("territory"),
        creator:"", credit:"", license:"", source:"", use_scope:"", rights_revision:0});
      if (path === "/api/v1/media/rights/expiring") return reply({items:[{version_id:id(9), file_id:id(109), name:"reading-room.png", territory:"UA",
        expires_at:"2026-12-01T00:00:00Z"}]});
      return reply({items:[]});
    });

    // A deep link keeps its filter; the menu offers the library, uploads and rights.
    await page.goto(origin + "/admin/media?type=image");
    const tile = name => page.getByRole("link", {name, exact:true});
    await tile("reading-room.png").waitFor();
    assert.equal(await tile("plot-map.pdf").count(), 0);
    assert.ok(requests.some(entry => entry.startsWith("GET /api/v1/media/files?view=files&type=image&limit=40")), requests.join("\n"));
    for (const name of ["Library", "Add new media file", "Media rights"]) await menuEntry(page, name).waitFor({state:"attached"});
    assert.equal(await page.getByRole("combobox", {name:"Filter by type"}).inputValue(), "image");
    await page.getByRole("combobox", {name:"Filter by type"}).selectOption("");
    await tile("plot-map.pdf").waitFor();
    assert.equal(new URL(page.url()).search, "");
    const monthRequest = page.waitForRequest(request => request.url().includes("/api/v1/media/files?") && request.url().includes("month=2026-10"));
    await page.getByRole("combobox", {name:"Filter by date"}).selectOption("2026-10");
    await page.waitForURL(/month=2026-10/);
    await monthRequest;
    await page.getByRole("checkbox", {name:"Unattached only"}).check();
    await page.waitForURL(/unattached=1/);
    await page.goto(origin + "/admin/media");
    await tile("plot-map.pdf").waitFor();
    await page.waitForFunction(() => document.querySelectorAll(".ps-tile img").length === 2);

    // Uploads show each file's progress; a failed file can be retried or dismissed.
    await page.getByRole("button", {name:"Add new media file", exact:true}).click();
    await page.getByLabel("New file", {exact:true}).setInputFiles([
      {name:"cover.png", mimeType:"image/png", buffer:Buffer.from("png")},
      {name:"broken.txt", mimeType:"text/plain", buffer:Buffer.from("broken")},
    ]);
    const uploads = page.getByRole("list", {name:"Uploads"});
    await uploads.getByRole("status").filter({hasText:"Uploaded"}).waitFor();
    await uploads.getByRole("alert").filter({hasText:"The private file store is full."}).waitFor();
    await tile("cover.png").waitFor();
    await uploads.getByRole("button", {name:"Dismiss broken.txt", exact:true}).click();
    assert.equal(await uploads.getByRole("listitem").count(), 1);
    await page.evaluate(() => {
      const data = new DataTransfer();
      data.items.add(new File(["dropped"], "dropped.txt", {type:"text/plain"}));
      window.dropData = data;
      document.querySelector("main.ps-media-library").dispatchEvent(new DragEvent("dragenter", {bubbles:true, cancelable:true, dataTransfer:data}));
    });
    await page.locator(".ps-media-drop-overlay").getByText("Drop files to upload", {exact:true}).waitFor();
    await page.evaluate(() => document.querySelector("main.ps-media-library").dispatchEvent(
      new DragEvent("drop", {bubbles:true, cancelable:true, dataTransfer:window.dropData})));
    await tile("dropped.txt").waitFor();
    assert.equal(await page.locator(".ps-media-drop-overlay").count(), 0);
    assert.ok(requests.includes("POST /api/v1/media/files?name=dropped.txt"));

    // Attachment details open from a tile, keep their address and save library texts per language.
    await tile("reading-room.png").click();
    const dialog = page.getByRole("dialog", {name:"Attachment details"});
    await dialog.waitFor();
    await page.waitForURL(new RegExp(`item=${id(109)}`));
    await dialog.getByRole("img", {name:"Preview of reading-room.png"}).waitFor();
    await dialog.getByText("image/png", {exact:true}).waitFor();
    await dialog.getByLabel("Alternative text", {exact:true}).fill("The reading room on the ground floor");
    await dialog.getByLabel("Caption", {exact:true}).fill("The east wing.");
    await dialog.getByLabel("Version description").fill("Unsaved description");
    discard = false;
    await dialog.getByRole("combobox", {name:"Language"}).selectOption("uk");
    assert.equal(await dialog.getByRole("combobox", {name:"Language"}).inputValue(), "en");
    await dialog.getByRole("link", {name:"Rights"}).click();
    assert.equal(await dialog.getByLabel("Caption", {exact:true}).inputValue(), "The east wing.");
    discard = true;
    await dialog.getByRole("button", {name:"Save alt text and caption", exact:true}).click();
    await dialog.getByRole("status").filter({hasText:"Saved for English (en)."}).waitFor();
    discard = false;
    await dialog.getByRole("link", {name:"Rights"}).click();
    assert.equal(await dialog.getByLabel("Version description").inputValue(), "Unsaved description");
    await dialog.getByLabel("Version description").fill("");
    discard = true;
    assert.deepEqual(texts.get(`${id(9)}:en`), {alt:"The reading room on the ground floor", caption:"The east wing.", revision:1});
    await dialog.getByRole("combobox", {name:"Language"}).selectOption("uk");
    await page.waitForFunction(() => document.querySelector(".ps-media-texts textarea")?.value === "");
    texts.set(`${id(9)}:uk`, {alt:"Читальна зала", caption:"", revision:4});
    await dialog.getByLabel("Alternative text", {exact:true}).fill("Читальна зала на першому поверсі");
    await dialog.getByRole("button", {name:"Save alt text and caption", exact:true}).click();
    await dialog.getByRole("alert").filter({hasText:"Someone else changed"}).waitFor();
    await dialog.getByRole("button", {name:"Reload alt text and caption", exact:true}).click();
    await page.waitForFunction(() => document.querySelector(".ps-media-texts textarea")?.value === "Читальна зала");
    await dialog.getByRole("link", {name:"Rights"}).click();
    await page.waitForURL(/tab=rights/);
    await dialog.getByRole("heading", {name:"Rights for reading-room.png"}).waitFor();
    await dialog.getByRole("button", {name:"Next media item"}).click();
    await page.waitForURL(new RegExp(`item=${id(108)}`));
    await dialog.getByRole("heading", {name:"Rights for plot-map.pdf"}).waitFor();
    await page.reload();
    await page.getByRole("dialog", {name:"Attachment details"}).getByRole("heading", {name:"Rights for plot-map.pdf"}).waitFor();
    await page.keyboard.press("Escape");
    await page.waitForURL(url => !url.search.includes("item="));
    await page.getByRole("dialog").waitFor({state:"detached"});

    // Bulk delete removes unused files and keeps the ones an article or package uses.
    await page.getByRole("button", {name:"Bulk select", exact:true}).click();
    await page.locator("label.ps-tile", {has:page.getByRole("checkbox", {name:"plot-map.pdf", exact:true})}).click();
    await page.getByRole("checkbox", {name:"notes.txt", exact:true}).press("Space");
    await page.getByRole("group", {name:"Bulk actions"}).getByRole("status").filter({hasText:"2 selected"}).waitFor();
    await page.getByRole("group", {name:"Bulk actions"}).getByRole("button", {name:"Delete permanently", exact:true}).click();
    await page.getByText("notes.txt was permanently deleted.", {exact:true}).waitFor();
    await page.getByText("An article, a download package or a video uses these files, so they were kept: plot-map.pdf.", {exact:true}).waitFor();
    assert.ok(requests.includes(`DELETE /api/v1/media/files/${id(106)}`));
    assert.equal(await page.getByRole("checkbox", {name:"notes.txt", exact:true}).count(), 0);

    // List mode: a table with row actions and the same filters.
    await page.getByRole("link", {name:"List view", exact:true}).click();
    await page.waitForURL(/mode=list/);
    const table = page.getByRole("table", {name:"Media items"});
    await table.waitFor();
    await table.getByRole("row").filter({hasText:"seedlings.jpg"}).waitFor();
    await table.getByRole("row").filter({hasText:"plot-map.pdf"}).getByText("Used", {exact:true}).waitFor();
    assert.ok(requests.some(entry => entry.includes("view=files&limit=20")));
    await table.getByRole("link", {name:"Versions of seedlings.jpg"}).click({force:true});
    await page.getByRole("dialog", {name:"Attachment details"}).getByRole("region", {name:"Version history"}).waitFor();
    await page.getByRole("button", {name:"Close dialog"}).click();

    // Operators find expiring rights on their own screen and open them in the library.
    await page.goto(origin + `/admin/media?item=${id(108)}&version=${id(5)}&tab=rights`);
    await dialog.getByRole("heading", {name:"Rights for older.pdf"}).waitFor();
    await page.goto(origin + `/admin/media?item=${id(108)}&version=${id(999)}&tab=rights`);
    await dialog.getByText("This version is unavailable.").waitFor();
    assert.equal(await dialog.getByRole("heading", {name:"Rights for plot-map.pdf"}).count(), 0);

    await page.goto(origin + "/admin/media/rights");
    await page.getByRole("heading", {name:"Media rights", level:1}).waitFor();
    await page.getByRole("button", {name:"Find expiring rights", exact:true}).click();
    await page.getByRole("button", {name:"Open rights", exact:true}).click();
    await page.waitForURL(new RegExp(`/admin/media\\?item=${id(109)}&version=${id(9)}&tab=rights`));
    await page.getByRole("dialog", {name:"Attachment details"}).getByRole("heading", {name:"Rights for reading-room.png"}).waitFor();
    assert.equal(new URL(page.url()).searchParams.get("territory"), "UA");
    await page.reload();
    await dialog.getByText("New rights terms · UA").waitFor();
    const credit = dialog.getByLabel("Credit", {exact:true});
    await credit.fill("Regional credit");
    discard = false;
    await dialog.getByLabel("Rights territory").fill("US");
    await dialog.getByRole("button", {name:"Load territory"}).click();
    assert.equal(await credit.inputValue(), "Regional credit");
    discard = true;
    await dialog.getByRole("button", {name:"Save rights"}).click();
    await dialog.getByText("Rights terms saved.").waitFor();
    assert.deepEqual(requests.filter(entry => entry.startsWith("PUT ") && entry.includes("/rights?")), [`PUT /api/v1/media/versions/${id(9)}/rights?territory=UA`]);

    await page.goto(origin + `/admin/media?type=image&item=${id(108)}`);
    await dialog.getByText("Used by an article, a download package or a video").waitFor();
    await dialog.getByRole("link", {name:"Usage"}).click();
    await dialog.locator("p").filter({hasText:"older.pdf"}).filter({hasText:"Download package"}).waitFor();
    await page.goto(origin + `/admin/media?item=${id(108)}&version=${id(5)}&tab=versions`);
    await dialog.getByText(/newest version .*plot-map.pdf/).waitFor();
    await dialog.getByLabel("Replacement file", {exact:true}).setInputFiles({name:"new.pdf", mimeType:"application/pdf", buffer:Buffer.from("file")});
    await dialog.getByText("new.pdf", {exact:true}).first().waitFor();
    await dialog.getByText("Operator only", {exact:true}).waitFor();
    await dialog.getByText(/December 4, 2026/).waitFor();
    await dialog.getByRole("link", {name:/Versions/}).click();
    await dialog.locator("li").filter({hasText:"new.pdf"}).filter({hasText:"Newest"}).waitFor();
    await page.getByRole("button", {name:"Close dialog"}).click();
    await tile("new.pdf").waitFor();

    // A download package needs the Downloads capability and module, also when an old address asks for it.
    const packageTab = dialog.getByRole("link", {name:"Download package", exact:true});
    const packageAddress = origin + `/admin/media?item=${id(109)}&version=${id(9)}&tab=package`;
    await page.goto(packageAddress);
    await packageTab.waitFor();
    await dialog.getByRole("button", {name:"Create package", exact:true}).waitFor();
    for (const change of [() => { modules = ["forms"]; }, () => { modules = undefined; capabilities = ["content", "media"]; }]) {
      change();
      await page.goto(packageAddress);
      await dialog.getByLabel("Alternative text", {exact:false}).first().waitFor();
      assert.equal(await packageTab.count(), 0);
      assert.equal(await dialog.getByRole("button", {name:"Create package", exact:true}).count(), 0);
    }
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
