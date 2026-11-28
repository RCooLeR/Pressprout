import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {openMenuEntry} from "./desk-menu.mjs";

test("the theme desk confirms site-wide changes and article previews use installed or manual releases", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const release = (id, version, digit) => ({id, version, digest:digit.repeat(64)});
  const first = release("pressprout.archive", "1.10.0", "a");
  const second = release("pressprout.archive", "1.2.0", "b");
  const third = release("pressprout.layout", "2.0.0", "c");
  const visual = release("pressprout-visual.s1000000000004000.s8000000000000010", "1.0.0", "d");
  const siteID = "10000000-0000-4000-8000-000000000010";
  const designPath = "/api/v1/themes/design";
  const defaults = {accent:"#a34831",surface:"#faf6ea",text:"#262321",width:"reading",font:"sans",header:"title-tagline"};
  let savedDesign;
  const type = {type_id:"10000000-0000-4000-8000-000000000002", key:"article", label:"Article"};
  const article = {
    content_id:"10000000-0000-4000-8000-000000000001", type_id:type.type_id, title:"Draft for preview", locale:"en",
    slug:"draft-for-preview", version:3, draft_revision:2, schema_version:1, values:[],
    body:{format:"pressprout.blocks", version:1, blocks:[]},
  };
  const actor = "10000000-0000-4000-8000-000000000009";
  const selectionPath = "/api/v1/themes/selection";
  const releasesPath = "/api/v1/themes/releases";
  const previewsPath = `/api/v1/content/${article.content_id}/previews`;
  const large = "9007199254740993";
  let selection = {generation:"0", active:null, previous:null};
  const requests = [];
  let releaseWrite;
  const allowWrite = new Promise(resolve => { releaseWrite = resolve; });
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const open = async role => {
      const context = await browser.newContext({locale:"en-US"});
      await context.route(origin + "/**", async route => {
        const request = route.request();
        const {pathname:path, searchParams} = new URL(request.url());
        const method = request.method();
        if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
          body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
        if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
        const body = request.postDataJSON();
        const tag = request.headers()["if-match"];
        requests.push({role, path, method, tag, body, query:searchParams.toString()});
        if (path === "/api/v1/session") return route.fulfill({json:{
          username:role, role, can_edit:true, public_origin:"https://public.example", site_id:siteID,
          can_list_theme_releases:role !== "legacy", can_manage_themes:role === "administrator",
        }});
        const selectionResponse = () => route.fulfill({contentType:"application/json",
          body:JSON.stringify(selection).replace(JSON.stringify(selection.generation), selection.generation)});
        if (path === selectionPath && method === "GET") return selectionResponse();
        if (path === selectionPath && method === "PUT") {
          await allowWrite;
          selection = {generation:large, active:body, previous:null, actor_id:actor};
          return selectionResponse();
        }
        if (path === selectionPath + "/rollback") {
          if (selection.generation === large) {
            selection = {generation:"9007199254740994", active:third, previous:second, actor_id:actor};
            return route.fulfill({status:412, json:{detail:"Theme generation changed."}});
          }
          selection = {generation:"9007199254740995", active:second, previous:third, actor_id:actor};
          return selectionResponse();
        }
        if (path === designPath+"/menus/en" || path === designPath+"/menus/uk") {
          assert.equal(role, "administrator");
          assert.equal(searchParams.get("limit"),"25");
          return route.fulfill({json:{items:[{key:"journal-links",version:1}]}});
        }
        if (path === designPath) {
          assert.equal(role, "administrator");
          if (method === "POST") {
            savedDesign = body.design;
            return route.fulfill({status:201,json:{design:savedDesign,release:visual}});
          }
          if (searchParams.has("id")) {
            assert.deepEqual(Object.fromEntries(searchParams), visual);
            return route.fulfill({json:{design:savedDesign,release:visual}});
          }
          return route.fulfill({json:{design:defaults}});
        }
        if (path === releasesPath) {
          if (role === "catalog-unavailable") return route.fulfill({status:503, json:{detail:"Release library unavailable."}});
          return route.fulfill({json:searchParams.get("after") ? {items:[third]} : {items:[first, second, ...(savedDesign ? [visual] : [])], next:"page 2"}});
        }
        if (path === previewsPath) return route.fulfill({json:{url:"https://public.example/admin-preview", expires_at:"2026-12-01T12:00:00Z"}});
        if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
        if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
        if (path === "/api/v1/content") return route.fulfill({json:{items:[article]}});
        if (path === "/api/v1/content/" + article.content_id) return route.fulfill({json:article});
        return route.fulfill({json:{items:[], layouts:[]}});
      });
      const page = await context.newPage();
      page.setDefaultTimeout(5_000);
      await page.goto(origin + "/admin/");
      return page;
    };
    const button = (page, name) => page.getByRole("button", {name, exact:true});
    const nav = page => page.getByRole("navigation");
    const heading = (page, name) => page.getByRole("heading", {name, exact:true});
    const language = (page, name) => page.getByRole("combobox", {name, exact:true});
    const calls = (role, path, method) => requests.filter(item => item.role === role && item.path === path && item.method === method);
    const beginPreview = async page => {
      await page.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
      await heading(page, "Edit article").waitFor();
      await page.locator(".ps-publish-options > summary").click();
      await page.getByRole("checkbox", {name:"Preview an installed theme", exact:true}).check();
    };

    const administrator = await open("administrator");
    await nav(administrator).getByRole("link", {name:"Themes", exact:true}).waitFor();
    assert.equal(calls("administrator", releasesPath, "GET").length, 0);
    assert.equal(calls("administrator", selectionPath, "GET").length, 0);
    await openMenuEntry(administrator, "Themes");
    await heading(administrator, "Theme selection").waitFor();
    await button(administrator, "Review activation of pressprout.archive 1.10.0").waitFor();
    assert.deepEqual(await administrator.locator(".ps-theme-releases li button").allTextContents(),
      ["Review activation of pressprout.archive 1.10.0", "Review activation of pressprout.archive 1.2.0"]);
    await button(administrator, "Load more theme releases").click();
    await button(administrator, "Review activation of pressprout.layout 2.0.0").waitFor();
    assert.equal(new URLSearchParams(calls("administrator", releasesPath, "GET")[1].query).get("after"), "page 2");
    await button(administrator, "Review activation of pressprout.archive 1.2.0").click();
    const approval = administrator.getByRole("region", {name:"Review theme change", exact:true});
    assert.equal(await approval.getByText(second.digest, {exact:true}).count(), 1);
    assert.equal(calls("administrator", selectionPath, "PUT").length, 0);
    const started = administrator.waitForRequest(request => request.method() === "PUT" && request.url().endsWith(selectionPath));
    await button(administrator, "Activate this release").click();
    await started;
    await language(administrator, "Interface language").selectOption("uk");
    assert.equal(await button(administrator, "Активувати цей випуск").isDisabled(), true);
    assert.equal(calls("administrator", selectionPath, "PUT").length, 1);
    assert.deepEqual(calls("administrator", selectionPath, "PUT").map(({tag, body}) => ({tag, body})), [{tag:'"0"', body:second}]);
    releaseWrite();
    await administrator.getByRole("status").filter({hasText:"Випуск теми активовано."}).waitFor();
    assert.equal(await administrator.getByText(large, {exact:true}).count(), 1);
    assert.equal(await administrator.getByText(actor, {exact:true}).count(), 1);
    assert.equal(calls("administrator", releasesPath, "GET").length, 2);

    await button(administrator, "Перевірити відновлення").click();
    await button(administrator, "Відновити тему за замовчуванням").click();
    await administrator.getByRole("status").filter({hasText:"Налаштування теми змінилися."}).waitFor();
    await administrator.getByText("9007199254740994", {exact:true}).waitFor();
    assert.equal(await button(administrator, "Відновити попередній випуск").count(), 0);
    assert.equal(await button(administrator, "Відновити тему за замовчуванням").count(), 0);
    assert.equal(calls("administrator", selectionPath + "/rollback", "POST").length, 1);
    assert.equal(calls("administrator", selectionPath, "GET").length, 2);
    await button(administrator, "Перевірити відновлення").click();
    await button(administrator, "Відновити попередній випуск").click();
    await administrator.getByRole("status").filter({hasText:"Попередній випуск відновлено."}).waitFor();
    assert.deepEqual(calls("administrator", selectionPath + "/rollback", "POST").map(({tag, body}) => ({tag, body})),
      [{tag:`"${large}"`, body:{}}, {tag:'"9007199254740994"', body:{}}]);

    const ukrainianTemplate = administrator.locator("summary").filter({hasText:"Шаблон статті"});
    await ukrainianTemplate.click();
    await button(administrator,"Перемістити нижче: Навігаційний шлях").waitFor();
    await ukrainianTemplate.click();
    await language(administrator, "Мова інтерфейсу").selectOption("en");
    const example = administrator.getByRole("region",{name:"Example page",exact:true});
    await example.getByText("Notes from the garden",{exact:true}).waitFor();
    const designField = name => administrator.getByLabel(name,{exact:true});
    await designField("Accent color").fill("#7d432a");
    await designField("Surface color").fill("#f3eefa");
    await designField("Text color").fill("#211c30");
    await designField("Content width").selectOption("wide");
    await designField("Typeface").selectOption("serif");
    const blockOrder = selector => example.locator(selector+" > [data-example-block]")
      .evaluateAll(items=>items.map(item=>item.dataset.exampleBlock));
    for (const name of ["Article template","Archive template","Shared header part"]) {
      await administrator.locator("summary").filter({hasText:name}).click();
    }
    await button(administrator,"Move Breadcrumbs down").click();
    assert.deepEqual(await blockOrder('[data-example-template="article"]'),
      ["title","breadcrumbs","reading-time","featured-image","body","discussion"]);
    await button(administrator,"Move Results up").click();
    assert.deepEqual(await blockOrder('[data-example-template="archive"]'),["title","translations","results","search","pagination"]);
    await button(administrator,"Move Results down").click();
    assert.deepEqual(await blockOrder('[data-example-template="archive"]'),["title","translations","search","results","pagination"]);
    await designField("Example template").selectOption("article");
    await button(administrator,"Move Navigation up").click();
    assert.deepEqual(await blockOrder("header"),["navigation","identity"]);
    await designField("Site header").selectOption("hidden");
    assert.equal(await example.getByText("Field Journal",{exact:true}).count(),0);
    assert.deepEqual(await blockOrder("header"),["navigation"]);
    await administrator.locator("summary").filter({hasText:"Shared site parts"}).click();
    const saveVersion = button(administrator,"Save a version for preview");
    await designField("Header message").fill("🌿".repeat(201));
    assert.equal(await saveVersion.isDisabled(),true);
    await designField("Header message").fill("News & <Events>");
    await designField("Footer note").fill("Published by the journal");
    await designField("Managed menu").selectOption("journal-links");
    await designField("Menu placement").selectOption("footer");
    assert.deepEqual(await blockOrder("header"),["identity"]);
    assert.deepEqual(await blockOrder("footer"),["navigation"]);
    await example.locator("header").getByText("News & <Events>",{exact:true}).waitFor();
    await example.locator("footer").getByText("Published by the journal",{exact:true}).waitFor();
    await designField("Part language").selectOption("uk");
    assert.equal(await designField("Managed menu").inputValue(),"journal-links");
    await designField("Header message").fill("Новини редакції");
    await designField("Footer note").fill("Сторінки журналу");
    assert.equal(await example.locator("header").getByText("Новини редакції",{exact:true}).getAttribute("lang"),"uk");
    assert.deepEqual(await example.locator(".ps-theme-example").evaluate(element=>{
      const style = getComputedStyle(element);
      return [style.backgroundColor,style.color,style.fontFamily,element.dataset.width];
    }),["rgb(243, 238, 250)","rgb(33, 28, 48)","Georgia, serif","wide"]);
    await auditExpandedLayout(administrator, "Theme visual parts order and translations");
    await saveVersion.click();
    await heading(administrator,"Saved design version").waitFor();
    assert.deepEqual(calls("administrator",designPath,"POST")[0].body.design,{
      accent:"#7d432a",surface:"#f3eefa",text:"#211c30",width:"wide",font:"serif",header:"hidden",
      templates:{article:["title","breadcrumbs","reading-time","featured-image","body","discussion"],header:["navigation","identity"]},
      parts:{header_copy:{en:"News & <Events>",uk:"Новини редакції"},footer_copy:{en:"Published by the journal",uk:"Сторінки журналу"},
        menu:{key:"journal-links",placement:"footer"}},
    });
    assert.equal(calls("administrator",selectionPath,"PUT").length,1);
    await button(administrator,"Edit design from 1.0.0").click();
    assert.equal(await designField("Surface color").inputValue(),"#f3eefa");
    assert.deepEqual(await blockOrder('[data-example-template="article"]'),
      ["title","breadcrumbs","reading-time","featured-image","body","discussion"]);
    await example.locator("footer").getByText("Сторінки журналу",{exact:true}).waitFor();
    await button(administrator,"Review activation of saved design").click();
    assert.equal(await approval.getByText(visual.digest,{exact:true}).count(),1);
    assert.equal(calls("administrator",selectionPath,"PUT").length,1);
    await button(administrator,"Cancel theme change").click();

    const editor = await open("editor");
    await beginPreview(editor);
    assert.equal(await nav(editor).getByRole("link", {name:"Themes", exact:true}).count(), 0);
    await button(editor, "Choose pressprout.archive 1.10.0").click();
    await button(editor, "Create preview link").click();
    await editor.getByRole("link", {name:"Open preview ↗", exact:true}).waitFor();
    assert.deepEqual(calls("editor", previewsPath, "POST")[0].body, {revision:2, theme:{id:first.id, version:first.version}});
    assert.equal(calls("editor", selectionPath, "GET").length, 0);
    assert.equal(calls("editor", designPath, "GET").length, 0);
    await button(editor, "Choose "+visual.id+" "+visual.version).click();
    await button(editor, "Create preview link").click();
    await editor.getByRole("link", {name:"Open preview ↗", exact:true}).waitFor();
    assert.deepEqual(calls("editor", previewsPath, "POST")[1].body, {revision:2, theme:{id:visual.id, version:visual.version}});

    const unavailable = await open("catalog-unavailable");
    await beginPreview(unavailable);
    await unavailable.getByRole("alert").filter({hasText:"Could not load installed theme releases."}).waitFor();
    await unavailable.getByText("Enter theme ID and version manually", {exact:true}).click();
    await unavailable.getByLabel("Theme ID", {exact:true}).fill(third.id);
    await unavailable.getByLabel("Theme version", {exact:true}).fill(third.version);
    await button(unavailable, "Create preview link").click();
    await unavailable.getByRole("link", {name:"Open preview ↗", exact:true}).waitFor();
    assert.deepEqual(calls("catalog-unavailable", previewsPath, "POST")[0].body, {revision:2, theme:{id:third.id, version:third.version}});

    const legacy = await open("legacy");
    await beginPreview(legacy);
    await legacy.getByLabel("Theme ID", {exact:true}).waitFor();
    assert.equal(calls("legacy", releasesPath, "GET").length, 0);
  } finally {
    releaseWrite();
    await browser.close();
  }
});
