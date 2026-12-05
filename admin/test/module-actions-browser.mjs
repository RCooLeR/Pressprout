import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("article module actions run against the published revision and recover from stale availability", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const type = {type_id:"21000000-0000-4000-8000-000000000002",key:"resource",label:"Resource"};
  const contentID = "21000000-0000-4000-8000-000000000003";
  const article = {content_id:contentID,type_id:type.type_id,type_key:type.key,title:"Sample resource",
    slug:"sample-resource",locale:"en",path:"/en/sample-resource",version:5,draft_revision:4,
    published_revision:2,visibility:"public",schema_version:1,body:[{type:"paragraph",text:"Saved draft"}],values:[]};
  const reading = {id:"library.resource-tools.reading-time",module_id:"library.resource-tools"};
  const external = {id:"example.tools.inspect",module_id:"example.tools",label:"Inspect"};
  const catalogLoads = [], runs = [], unexpectedWrites = [];
  let canOperate = true, catalogStatus = 200, actions = [reading,external], runStatus = 200;
  let pendingRun;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(locale) {
    const page = await browser.newPage({locale});
    page.setDefaultTimeout(6000);
    await page.route(origin+"/**",async route => {
      const request = route.request();
      const url = new URL(request.url());
      const json = payload => route.fulfill({json:payload});
      if (/^\/admin\/[^.]*$/.test(url.pathname)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname==="/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (url.pathname==="/api/v1/session") return json({username:"operator",role:"admin",
        capabilities:["content",...(canOperate ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])],public_origin:origin});
      if (url.pathname==="/api/v1/types") return json({items:[type]});
      if (url.pathname===`/api/v1/types/${type.type_id}`) return json({version:1,definition:{...type,fields:[]}});
      if (url.pathname===`/api/v1/content/${contentID}/module-actions`) {
        catalogLoads.push(url.searchParams.get("revision"));
        return route.fulfill({status:catalogStatus,json:{revision:2,actions}});
      }
      if (url.pathname.startsWith("/api/v1/modules/actions/") && request.method()==="POST") {
        const action = url.pathname.split("/").at(-1);
        runs.push({action,body:request.postDataJSON()});
        if (pendingRun) await pendingRun;
        return route.fulfill({status:runStatus,json:{audit_id:"audit-001",action,content_id:contentID,revision:2,
          data:{text:"<img src=x onerror=alert(1)>",nested:{flag:true}}}});
      }
      if (request.method()!=="GET") unexpectedWrites.push(request.url());
      if (url.pathname==="/api/v1/content") return json({items:[article]});
      if (url.pathname===`/api/v1/content/${contentID}`) return json(article);
      return json({items:[],layouts:[]});
    });
    await page.goto(origin+"/admin/");
    await page.locator(".ps-article-library").getByText(article.title,{exact:true}).click();
    await page.getByRole("textbox",{name:/^Title$|^Назва$/}).waitFor();
    return page;
  }
  // Article tools is a postbox that starts collapsed; its toggle opens it.
  const openTools = async page => {
    const toggle = page.locator(".ps-article-tools .rc-postbox-toggle");
    if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
  };
  try {
    const page = await open("en-US");
    await openTools(page);
    const summary = page.locator("summary").getByText("Module actions",{exact:true});
    await summary.waitFor();
    assert.deepEqual(catalogLoads,[]);
    const title = page.getByRole("textbox",{name:"Title",exact:true});
    await title.fill("Unsaved title");
    await summary.click();
    const panel = summary.locator("..");
    const readingButton = panel.getByRole("button",{name:"Reading time"});
    await readingButton.waitFor();
    assert.deepEqual(catalogLoads,["2"]);
    let release;
    pendingRun = new Promise(resolve => { release = resolve; });
    await readingButton.evaluate(button => { button.click(); button.click(); });
    await panel.getByText("Running Reading time…",{exact:true}).waitFor();
    await panel.getByRole("button",{name:"Inspect",exact:true}).dispatchEvent("click");
    release();
    pendingRun = undefined;
    const result = panel.getByRole("region",{name:"Result"});
    await result.getByText("audit-001",{exact:true}).waitFor();
    assert.deepEqual(runs,[{action:reading.id,body:{content_id:contentID,revision:2}}]);
    assert.match(await result.locator("pre").textContent(),/<img src=x onerror=alert\(1\)>/);
    assert.equal(await result.locator("img").count(),0);
    assert.equal(await title.inputValue(),"Unsaved title");

    catalogStatus = 404;
    await panel.getByRole("button",{name:"Refresh actions"}).click();
    await panel.getByText("This published revision is no longer available for module actions.",{exact:true}).waitFor();
    assert.equal(await result.count(),0);
    assert.equal(await panel.getByText("Module action completed.",{exact:true}).count(),0);
    assert.equal(runs.length,1);

    catalogStatus = 200;
    await panel.getByRole("button",{name:"Refresh actions"}).click();
    runStatus = 404;
    await readingButton.waitFor();
    actions = [external];
    await readingButton.click();
    await panel.getByText("This action is no longer available for the requested revision.",{exact:true}).waitFor();
    const inspect = panel.getByRole("button",{name:"Inspect",exact:true});
    await inspect.waitFor();
    assert.equal(await readingButton.count(),0);
    assert.equal(await panel.getByRole("button",{name:"Refresh actions"}).evaluate(button => document.activeElement===button),true);
    assert.deepEqual(catalogLoads,["2","2","2","2"]);
    assert.equal(runs.length,2);

    catalogStatus = 404;
    runStatus = 409;
    await inspect.click();
    await panel.getByText("This published revision is no longer available for module actions.",{exact:true}).waitFor();
    assert.equal(await inspect.count(),0);
    assert.equal(await title.inputValue(),"Unsaved title");
    assert.deepEqual(catalogLoads,["2","2","2","2","2"]);
    assert.equal(runs.length,3);
    assert.deepEqual(unexpectedWrites,[]);

    catalogStatus = 200;
    actions = [];
    const uk = await open("uk-UA");
    await openTools(uk);
    await uk.getByText("Дії модулів",{exact:true}).click();
    await uk.getByText("Для цієї опублікованої редакції немає доступних дій модулів.",{exact:true}).waitFor();

    canOperate = false;
    const nonOperator = await open("en-US");
    assert.equal(await nonOperator.getByText("Module actions",{exact:true}).count(),0);
    assert.deepEqual(catalogLoads,["2","2","2","2","2","2"]);
  } finally {
    await browser.close();
  }
});
