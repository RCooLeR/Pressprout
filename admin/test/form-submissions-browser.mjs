import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";
import {openMenuEntry} from "./desk-menu.mjs";

test("contribution review paginates privately and hands draft creation to the article editor", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const endpoint = "/api/v1/form-submissions";
  const id = "00000000-0000-4000-8000-000000000001";
  const type = {type_id:"00000000-0000-4000-8000-000000000002", key:"article", label:"Article"};
  const article = {content_id:id, type_id:type.type_id, version:1, draft_revision:1, title:"Reader essay",
    locale:"uk", slug:"reader-essay", visibility:"draft", values:[], schema_version:1,
    body:{format:"pressprout.blocks", version:1, blocks:[]}};
  const first = {form_key:"essay", submission_id:"pinned", locale:"en", created_at:"2026-11-25T12:00:00Z"};
  const second = {...first, submission_id:"legacy", locale:""};
  const privateText = "<img src=x onerror=alert(1)>";
  const cursor = "essay / + next";
  const draftWrites = [];
  const listReads = [];
  let linked = false;
  let detailFailed = false;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US"});
    await context.route(origin + "/**", route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const account = request.headers()["x-fixture-account"];
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      if (path === "/api/v1/session") return route.fulfill({json:{username:"fixture", role:"fixture",
        capabilities:[...(account !== "unrelated" ? ["forms"] : []),...(account !== "reviewer" ? ["content"] : [])],  public_origin:"https://public.example"}});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
      if (path === "/api/v1/content/" + id) return route.fulfill({json:article});
      if (path === "/api/v1/forms") return route.fulfill({json:url.searchParams.has("after")
        ? {items:[{key:"visit", title:"Garden visit"}]} : {items:[{key:"essay", title:"Reader essays"}], next_cursor:"essay"}});
      if (path === endpoint) {
        listReads.push({account, after:url.searchParams.get("after"), query:url.search});
        if (url.searchParams.get("form_key") === "visit") return route.fulfill({json:{items:[]}});
        return route.fulfill({json:url.searchParams.has("after")
          ? {items:[second]} : {items:[first], next_cursor:cursor}});
      }
      if (path === endpoint + "/essay/pinned") {
        if (!detailFailed) {
          detailFailed = true;
          return route.fulfill({status:503, json:{detail:"Temporary failure."}});
        }
        return route.fulfill({json:{...first, fields:[{label:"Essay", value:privateText}]}});
      }
      if (path === endpoint + "/essay/legacy") {
        return route.fulfill({json:{...second, content_id:linked ? id : undefined, fields:[{label:"Answers", value:["one", false]}]}});
      }
      if (path === endpoint + "/essay/legacy/draft") {
        draftWrites.push({method:request.method(), body:request.postDataJSON()});
        if (!linked) {
          linked = true;
          return route.abort("connectionreset");
        }
        return route.fulfill({json:{content_id:id}});
      }
      return route.fulfill({json:{items:[], layouts:[]}});
    });
    const button = (page, name) => page.getByRole("button", {name, exact:true});
    const heading = (page, name) => page.getByRole("heading", {name, exact:true});
    const [editor, reviewer, unrelated] = await Promise.all([context.newPage(), context.newPage(), context.newPage()]);
    await reviewer.setExtraHTTPHeaders({"x-fixture-account":"reviewer"});
    await unrelated.setExtraHTTPHeaders({"x-fixture-account":"unrelated"});
    await Promise.all([editor.goto(origin + "/admin/"), reviewer.goto(origin + "/admin/"), unrelated.goto(origin + "/admin/")]);
    await heading(unrelated, "Articles").waitFor();
    assert.equal(await button(unrelated, "Contributions").count(), 0);
    // A reviewer with nothing but Forms opens the desk on this screen; the other accounts have not asked for it.
    assert.deepEqual(listReads.filter(read => read.account !== "reviewer"), []);

    await openMenuEntry(reviewer, "Contributions");
    await reviewer.getByRole("button", {name:/pinned/}).click();
    await reviewer.getByRole("alert").filter({hasText:"Temporary failure."}).waitFor();
    await button(reviewer, "Retry").click();
    await reviewer.getByText(privateText, {exact:true}).waitFor();
    assert.equal(await reviewer.locator("img").count(), 0);
    assert.equal(await button(reviewer, "Create draft").count(), 0);
    await reviewer.getByRole("definition").filter({hasText:"Reader essays"}).waitFor();

    // The export takes the same filters as the list. Through is the last day shown, so the server gets the day after it.
    const exportLink = reviewer.getByRole("link", {name:"Export CSV", exact:true});
    assert.equal(await exportLink.getAttribute("href"), endpoint + ".csv");
    await reviewer.getByRole("combobox", {name:/^Form/}).selectOption({label:"Garden visit"});
    await reviewer.getByText("No contributions match these filters.", {exact:true}).waitFor();
    assert.equal(await exportLink.count(), 0);
    await button(reviewer, "Clear filters").click();
    await reviewer.getByRole("button", {name:/pinned/}).waitFor();
    assert.equal(await button(reviewer, "Clear filters").count(), 0);
    await reviewer.getByRole("combobox", {name:/^Form/}).selectOption({label:"Reader essays"});
    await reviewer.getByLabel("From", {exact:true}).fill("2026-11-20");
    await reviewer.getByLabel("Through", {exact:true}).fill("2026-11-30");
    await exportLink.and(reviewer.locator("[href*=end]")).waitFor();
    const filters = "form_key=essay&start=2026-11-20&end=2026-12-01";
    assert.equal(await exportLink.getAttribute("href"), endpoint + ".csv?" + filters);
    assert.equal(listReads.at(-1).query, "?" + filters + "&limit=30");

    await openMenuEntry(editor, "Contributions");
    await button(editor, "Load more").click();
    await editor.getByRole("button", {name:/legacy/}).click();
    await heading(editor, "Contribution details").waitFor();
    assert.equal(await heading(editor, "Contribution details").evaluate(node => node === document.activeElement), true);
    await auditExpandedLayout(editor,"Contribution submitted fields and draft action");
    assert.equal(listReads.at(-1).after, cursor);
    await editor.getByLabel("Interface language").selectOption("uk");
    await heading(editor, "Надіслані поля").waitFor();
    assert.equal(await editor.locator("html").getAttribute("lang"), "uk");
    await editor.getByRole("textbox", {name:"Заголовок", exact:true}).fill(article.title);
    await editor.getByRole("textbox", {name:"Слаг", exact:true}).fill(article.slug);
    await editor.getByRole("textbox", {name:"Мова вмісту", exact:true}).fill(article.locale);
    await button(editor, "Створити чернетку").click();
    await editor.getByRole("alert").filter({hasText:"Не вдалося створити чернетку."}).waitFor();
    await button(editor, "Створити чернетку").click();
    await heading(editor, "Редагувати: Article").waitFor();
    assert.equal(await editor.getByRole("textbox", {name:"Назва", exact:true}).inputValue(), article.title);
    const body = {title:article.title, slug:article.slug, locale:article.locale};
    assert.deepEqual(draftWrites, [{method:"POST", body}, {method:"POST", body}]);
    await openMenuEntry(editor, "Внески читачів");
    await button(editor, "Завантажити ще").click();
    await editor.getByRole("button", {name:/legacy/}).click();
    await button(editor, "Відкрити статтю").click();
    await heading(editor, "Редагувати: Article").waitFor();
    assert.equal(await editor.getByRole("textbox", {name:"Назва", exact:true}).inputValue(), article.title);
    assert.equal(draftWrites.length, 2);
  } finally {
    await browser.close();
  }
});
