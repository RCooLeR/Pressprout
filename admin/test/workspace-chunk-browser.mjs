import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import {createServer} from "node:http";
import test from "node:test";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("the built desk defers the workspace until authentication", {timeout:30_000}, async t => {
  const workspacePath = /^\/admin\/chunks\/workspace-[A-Z0-9]{8}\.js$/;
  const assistantPath = /^\/admin\/chunks\/editorial-assistant-[A-Z0-9]{8}\.js$/;
  const editorPath = /^\/admin\/chunks\/rich-editor-surface-[A-Z0-9]{8}\.js$/;
  const resourceType = {type_id:"00000000-0000-4000-8000-000000000001", key:"article", label:"Article"};
  const staticFiles = {
    "/admin/": ["../index.html", "text/html"],
    "/admin/admin.css": ["../dist/admin.css", "text/css"],
    "/admin/admin.js": ["../dist/admin.js", "text/javascript"],
  };
  let signedIn = false;
  let failWorkspace = false;
  let aiEnabled = false;
  let failAssistant = false;
  let manualDraft;
  let releaseWorkspace;
  const workspaceReady = new Promise(resolve => { releaseWorkspace = resolve; });
  const jsRequests = [];
  const server = createServer(async (request, response) => {
    const {pathname} = new URL(request.url, "http://localhost");
    const module = /^\/admin\/(chunks\/[\w-]+\.js)$/.exec(pathname);
    const deskAddress = /^\/admin\/[A-Za-z0-9_-]+(?:\/[A-Za-z0-9_-]+)*$/.test(pathname) && !pathname.startsWith("/admin/chunks/");
    const file = staticFiles[pathname] ?? (module && [`../dist/${module[1]}`, "text/javascript"]) ??
      (deskAddress ? staticFiles["/admin/"] : undefined);
    if (file) {
      if (file[1] === "text/javascript") jsRequests.push(pathname);
      if ((failWorkspace && workspacePath.test(pathname)) || (failAssistant && assistantPath.test(pathname))) {
        response.writeHead(503, {"Cache-Control":"no-store"}).end();
        return;
      }
      if (workspacePath.test(pathname)) await workspaceReady;
      try {
        const bytes = await readFile(new URL(file[0], import.meta.url));
        response.writeHead(200, {"Content-Type":file[1], "Content-Length":bytes.length,
          "Cache-Control":module ? "public, max-age=31536000, immutable" : "no-cache"}).end(bytes);
      } catch {
        response.writeHead(404).end();
      }
      return;
    }
    if (pathname.startsWith("/api/v1/")) {
      response.setHeader("Content-Type", "application/json");
      if (pathname === "/api/v1/session") {
        if (request.method === "POST") { signedIn = true; request.resume(); }
        response.statusCode = signedIn ? 200 : 401;
        response.end(JSON.stringify(signedIn ? {username:"editor", role:"editor", capabilities:["content",...(aiEnabled ? ["settings"] : [])],
          ai_composition:aiEnabled} : {}));
      } else if (pathname === "/api/v1/types") response.end(JSON.stringify({items:[resourceType]}));
      else if (pathname === "/api/v1/types/" + resourceType.type_id) response.end(JSON.stringify({version:1, definition:{...resourceType, fields:[]}}));
      else if (pathname === "/api/v1/content" && request.method === "POST") {
        let body = "";
        for await (const chunk of request) body += chunk;
        manualDraft = {...JSON.parse(body), content_id:"00000000-0000-4000-8000-000000000002",
          version:1, schema_version:1, draft_revision:1, published_revision:0};
        response.writeHead(201).end(JSON.stringify(manualDraft));
      } else if (manualDraft && pathname === "/api/v1/content/" + manualDraft.content_id) response.end(JSON.stringify(manualDraft));
      else response.end(JSON.stringify({items:[], enabled:true}));
      return;
    }
    response.writeHead(404).end();
  });
  await new Promise((resolve, reject) => server.once("error", reject).listen(0, "127.0.0.1", resolve));
  const desk = `http://127.0.0.1:${server.address().port}/admin/`;
  let browser;
  try {
    browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const readModules = page => page.evaluate(() => performance.getEntriesByType("resource")
      .filter(entry => new URL(entry.name).pathname.endsWith(".js"))
      .map(entry => ({path:new URL(entry.name).pathname, bytes:entry.encodedBodySize, transfer:entry.transferSize}))
      .sort((left, right) => left.path.localeCompare(right.path)));
    const report = async (page, label) => {
      const modules = await readModules(page);
      const total = modules.reduce((sum, entry) => sum + entry.bytes, 0);
      t.diagnostic(`${label} cold load: ${total} JS body bytes across ${modules.length} modules; ${JSON.stringify(modules)}`);
    };
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    await page.goto(desk);
    await page.getByRole("button", {name:"Sign in", exact:true}).waitFor();
    await report(page, "Sign-in");
    const localized = await browser.newPage({locale:"ja-JP"});
    await localized.goto(desk);
    await localized.getByRole("button", {name:"ログイン", exact:true}).waitFor();
    const localeModules = async () => (await readModules(localized)).flatMap(({path}) => {
      const match = /^\/admin\/chunks\/([a-z]{2})-[A-Z0-9]{8}\.js$/.exec(path);
      return match ? [match[1]] : [];
    });
    assert.deepEqual(await localeModules(), ["ja"]);
    await localized.getByRole("combobox", {name:"表示言語"}).selectOption("ar");
    await localized.getByRole("button", {name:"تسجيل الدخول", exact:true}).waitFor();
    assert.equal(await localized.locator("html").getAttribute("dir"), "rtl");
    assert.deepEqual(await localeModules(), ["ar", "ja"]);
    await localized.close();
    const reset = await browser.newPage({locale:"en-US"});
    await reset.goto(desk + "#reset-password=" + "A".repeat(43));
    await reset.getByRole("textbox", {name:"Username", exact:true}).waitFor({state:"hidden"});
    await reset.getByLabel("New password", {exact:true}).waitFor();
    await report(reset, "Password reset");
    await reset.close();
    const workspaceRequests = () => jsRequests.filter(path => workspacePath.test(path));
    assert.deepEqual(workspaceRequests(), []);
    await page.getByLabel("Username", {exact:true}).fill("editor");
    await page.getByLabel("Password", {exact:true}).fill("password");
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Opening publishing desk…"}).waitFor();
    releaseWorkspace();
    await page.getByRole("button", {name:"Sign out", exact:true}).waitFor();
    assert.equal(workspaceRequests().length, 1);
    const loaded = await readModules(page);
    assert.equal(loaded.filter(entry => workspacePath.test(entry.path)).length, 1);
    assert.equal(loaded.some(entry => editorPath.test(entry.path)), false);
    await page.getByRole("combobox", {name:"Interface language", exact:true}).selectOption("uk");
    await page.getByRole("button", {name:"Вийти", exact:true}).waitFor();
    // Switching languages loads only that language's catalog chunk.
    const catalogPath = /^\/admin\/chunks\/uk-[A-Z0-9]{8}\.js$/;
    const translated = await readModules(page);
    assert.deepEqual(translated.filter(entry => !catalogPath.test(entry.path)), loaded);
    assert.equal(translated.filter(entry => catalogPath.test(entry.path)).length, 1);
    assert.equal(workspaceRequests().length, 1);
    const assistantRequests = () => jsRequests.filter(path => assistantPath.test(path));
    // An empty library repeats the header's button in its list.
    await page.getByRole("button", {name:"Нова стаття", exact:true}).first().click();
    await page.getByLabel("Назва", {exact:true}).waitFor();
    await page.locator(".rich-editor-input[contenteditable=true]").waitFor();
    const writingModules = await readModules(page);
    assert.equal(writingModules.filter(entry => editorPath.test(entry.path)).length, 1);
    assert.deepEqual(writingModules.filter(entry => !editorPath.test(entry.path)), translated);
    assert.deepEqual(assistantRequests(), []);
    await page.evaluate(fragment => { location.hash = fragment; }, "reset-password=" + "A".repeat(43));
    await page.getByRole("button", {name:"Повернутися до редакційної панелі", exact:true}).click();
    await page.getByRole("button", {name:"Вийти", exact:true}).waitFor();
    assert.deepEqual(await readModules(page), writingModules);
    assert.equal(workspaceRequests().length, 1);

    // A failed native module import can be cached in its document. Reload the
    // page to pick up a fresh entry and retry only after session confirmation.
    failWorkspace = true;
    const failure = await browser.newPage({locale:"uk-UA"});
    failure.setDefaultTimeout(5_000);
    await failure.goto(desk);
    await failure.getByRole("alert").filter({hasText:"Не вдалося завантажити робочий простір."}).waitFor();
    failWorkspace = false;
    await failure.getByRole("button", {name:"Оновити сторінку", exact:true}).click();
    await failure.getByRole("button", {name:"Вийти", exact:true}).waitFor();
    assert.equal(workspaceRequests().length, 3);

    // A missing optional module must leave the ordinary article form editable.
    aiEnabled = true;
    failAssistant = true;
    const author = await browser.newPage({locale:"uk-UA"});
    await author.goto(desk);
    await author.getByRole("button", {name:"Нова стаття", exact:true}).first().click();
    await author.getByRole("alert").filter({hasText:"Не вдалося завантажити редакційні інструменти."}).waitFor();
    const title = author.getByLabel("Назва", {exact:true});
    await title.fill("Матеріал без підказок");
    await author.getByLabel("Мова інтерфейсу").selectOption("en");
    await author.getByRole("alert").filter({hasText:"The editorial tools could not load."}).waitFor();
    assert.equal(await author.getByLabel("Title", {exact:true}).inputValue(), "Матеріал без підказок");
    await author.getByLabel("Locale", {exact:true}).fill("uk");
    await author.getByRole("button", {name:"Create draft", exact:true}).click();
    await author.getByRole("heading", {name:"Edit Article", exact:true}).waitFor();
    assert.equal(await author.getByLabel("Title", {exact:true}).inputValue(), "Матеріал без підказок");
    assert.equal(manualDraft.title, "Матеріал без підказок");
    assert.equal(manualDraft.locale, "uk");
    assert.equal(manualDraft.published_revision, 0);
    assert.equal(assistantRequests().length, 1);

    failAssistant = false;
    const next = await browser.newPage({locale:"uk-UA"});
    await next.goto(desk);
    await next.getByRole("button", {name:"Нова стаття", exact:true}).first().click();
    await next.getByText("Створити текст за допомогою ШІ", {exact:true}).click();
    await next.getByLabel("Мова інтерфейсу").selectOption("en");
    await next.getByLabel("Composition brief", {exact:true}).waitFor();
    await openMenuEntry(next, "Writing guides");
    await next.getByRole("heading", {name:"Writing guides", exact:true}).waitFor();
    assert.equal(assistantRequests().length, 2);
    const module = (await readModules(next)).find(entry => assistantPath.test(entry.path));
    assert.ok(module?.bytes > 0);
    t.diagnostic(`Optional editorial assistant: ${module.bytes} JS body bytes`);
  } finally {
    releaseWorkspace();
    await browser?.close();
    await new Promise(resolve => server.close(resolve));
  }
});
