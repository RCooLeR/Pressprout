import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";
import {reloadDesk} from "./desk-menu.mjs";

const id = number => `30000000-0000-4000-8000-${String(number).padStart(12,"0")}`;

test("the Post pin follows the ordinary draft workflow and keeps other body data in both desk languages", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const types = [
    {type_id:id(11),key:"post",namespace:"core",label:"Post"},
    {type_id:id(12),key:"post",namespace:"third-party",label:"External Post"},
    {type_id:id(13),key:"page",namespace:"core",label:"Page"},
  ];
  const source = {id:id(20),type:"wordpress.source",version:1,attrs:{source_html:"<p>Archived WordPress source.</p>",
    meta:[{key:"source_marker",value:"retained"}]}};
  const paragraph = {id:id(21),type:"core.paragraph",version:1,attrs:{text:"Published wording"}};
  const native = {format:"pressprout.blocks",version:1,blocks:[paragraph,source],excerpt:"Existing excerpt",seo:{title:"Existing title override"}};
  const legacy = [{type:"heading",text:"Старий заголовок"},{type:"paragraph",text:"Збережений абзац"}];
  const opaque = [{type:"paragraph",text:"Visible",extension:{private:"retained"}}];
  const record = (number,type,title,body,locale="en") => ({content_id:id(number),type_id:type.type_id,type_key:type.key,
    version:2,draft_revision:1,published_revision:1,locale,title,slug:`fixture-${number}`,visibility:"public",
    path:`/${locale}/fixture-${number}`,schema_version:1,body,values:[]});
  const articles = new Map([
    record(1,types[0],"Imported Post",native),
    record(2,types[0],"Legacy Post",legacy,"uk"),
    record(3,types[1],"Third-party Post",native),
    record(4,types[2],"Ordinary Page",native),
    record(5,types[0],"Opaque legacy",opaque,"uk"),
  ].map(article=>[article.content_id,article]));
  const writes = [], releases = [];
  const chrome = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(canEdit,canPublish) {
    const page = await chrome.newPage({locale:"en-US"});
    page.setDefaultTimeout(6000);
    await page.route(origin+"/**",async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const json = payload => route.fulfill({json:payload});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path==="/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path==="/api/v1/session") return json({username:"operator",role:canEdit?"editor":"publisher",
        capabilities:[...(canEdit ? ["content"] : []),...(canPublish ? ["publish"] : [])],public_origin:"https://public.example"});
      if (path==="/api/v1/types") return json({items:types});
      if (path.startsWith("/api/v1/types/")) return json({version:1,
        definition:{...types.find(type=>path.endsWith(type.type_id)),fields:[]}});
      if (path==="/api/v1/content") return json({items:[...articles.values()]});
      if (path.endsWith("/schedule")) return route.fulfill({status:404,json:{title:"No schedule"}});
      const pattern = /^\/api\/v1\/content\/([^/]+)(\/publication)?$/;
      const match = pattern.exec(path);
      const article = match && articles.get(match[1]);
      if (article) {
        if (request.method()==="GET") return json(article);
        const payload = request.postDataJSON();
        const tag = request.headers()["if-match"];
        let updated;
        if (match[2] && request.method()==="POST") {
          releases.push({id:article.content_id,tag,payload});
          updated = {...article,published_revision:payload.revision,version:article.version+1};
        } else {
          writes.push({id:article.content_id,tag,payload});
          updated = {...article,...payload,version:article.version+1,draft_revision:article.draft_revision+1};
        }
        articles.set(article.content_id,updated);
        return json(updated);
      }
      return json({items:[],layouts:[]});
    });
    await page.goto(origin+"/admin/");
    return page;
  }
  const select = async (page,title) => {
    const back = page.locator(".ps-editor-browse");
    if (await back.isVisible()) await back.click();
    await page.locator(".ps-article-library").getByText(title,{exact:true}).click();
    await page.getByRole("textbox",{name:/^Title$|^Назва$/}).waitFor();
  };
  const pin = (page,name="Pin this post") => page.getByRole("checkbox",{name,exact:true});
  const button = (page,name) => page.getByRole("button",{name,exact:true});
  try {
    const writer = await open(true,false);
    await select(writer,"Imported Post");
    const checkbox = pin(writer);
    await checkbox.waitFor();
    assert.match(await checkbox.ariaSnapshot(),/Pin this post/);
    assert.equal(await checkbox.isChecked(),false);
    await checkbox.check();
    await writer.getByLabel("Paragraph text",{exact:true}).fill("Edited draft wording");
    await button(writer,"Save draft").click();
    await writer.getByText("Draft saved.",{exact:true}).waitFor();
    assert.equal(releases.length,0);
    assert.deepEqual(writes[0].payload.body,{...native,sticky:true,
      blocks:[{...paragraph,attrs:{text:"Edited draft wording"}},source]});
    assert.equal(writes[0].tag,'"2"');
    assert.equal(articles.get(id(1)).published_revision,1);
    await reloadDesk(writer);
    await select(writer,"Imported Post");
    assert.equal(await pin(writer).isChecked(),true);

    const publisher = await open(false,true);
    await select(publisher,"Imported Post");
    await pin(publisher).waitFor();
    assert.equal(await pin(publisher).isDisabled(),true);
    await Promise.all([
      publisher.waitForResponse(response => response.request().method()==="POST" && new URL(response.url()).pathname.endsWith("/publication")),
      button(publisher,"Publish draft revision 2").click(),
    ]);
    assert.deepEqual(releases[0],{id:id(1),tag:'"3"',payload:{revision:2,path:"/en/fixture-1",visibility:"public"}});
    assert.equal(articles.get(id(1)).body.sticky,true);

    for (const title of ["Third-party Post","Ordinary Page","Opaque legacy"]) {
      await select(writer,title);
      assert.equal(await pin(writer).count(),0);
      assert.equal(await button(writer,"Convert text to blocks").count(),0);
    }
    assert.deepEqual(JSON.parse(await writer.getByLabel("Article body JSON",{exact:true}).inputValue()),opaque);
    await select(writer,"Legacy Post");
    await pin(writer).waitFor();
    assert.equal(await pin(writer).count(),1);
    assert.equal(await button(writer,"Convert text to blocks").count(),0);
    await writer.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    const localized = pin(writer,"Закріпити цей допис");
    await localized.check();
    const descriptionID = await localized.getAttribute("aria-describedby");
    assert.equal(await writer.locator(`[id="${descriptionID}"]`).textContent(),
      "Після публікації цей допис з’явиться вгорі основного архіву статей і сторінки блогу.");
    await button(writer,"Зберегти чернетку").click();
    await writer.getByText("Чернетку збережено.",{exact:true}).waitFor();
    const migrated = writes.at(-1).payload.body;
    assert.equal(migrated.sticky,true);
    assert.deepEqual(migrated.blocks.map(({type,attrs})=>({type,attrs})),[
      {type:"core.heading",attrs:{level:2,document:{type:"doc",content:[{type:"paragraph",content:[{type:"text",text:legacy[0].text}]}]}}},
      {type:"core.paragraph",attrs:{text:legacy[1].text}},
    ]);
    await reloadDesk(writer);
    await select(writer,"Legacy Post");
    assert.equal(await localized.isChecked(),true);
    await localized.uncheck();
    await button(writer,"Зберегти чернетку").click();
    await writer.getByText("Чернетку збережено.",{exact:true}).waitFor();
    assert.equal(Object.hasOwn(writes.at(-1).payload.body,"sticky"),false);
    assert.deepEqual(writes.at(-1).payload.body.blocks,migrated.blocks);
  } finally {await chrome.close();}
});
