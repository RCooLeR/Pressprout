import assert from "node:assert/strict";
import test from "node:test";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("article library sorts, combines server filters, paginates and retains readable mobile metadata", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const [script,styles]=await Promise.all([
    build({absWorkingDir:root,entryPoints:["src/main.tsx"],bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"}),
    build({absWorkingDir:root,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]}),
  ]);
  const origin="http://desk.localhost";
  const id=number=>`50000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const types=[{type_id:id(1),key:"post",label:"Post"},{type_id:id(2),key:"page",label:"Page"}];
  const article=(number,title,type,locale,visibility)=>({content_id:id(number),type_id:types[type].type_id,type_key:types[type].key,
    title,locale,version:1,draft_revision:1,...(visibility ? {visibility,published_revision:1,path:`/${locale}/entry-${number}`} : {}),
    slug:`entry-${number}`,schema_version:1,body:{format:"pressprout.blocks",version:1,blocks:[]},values:[]});
  const articles=[
    article(10,"Garden Zinnia",0,"en"),article(11,"Apple notes",1,"en","public"),
    article(12,"Garden Aster",0,"uk","public"),article(13,"Garden Cedar",0,"en","private"),
    article(14,"About studio",1,"uk","private"),
  ];
  articles[1].path="//outside.example/not-a-local-path";
  articles[3].path="/en/"+"long-published-destination-".repeat(12);
  const output=process.env.PRESSPROUT_ARTICLE_PLACEMENT_OUTPUT;
  if (output) await mkdir(output,{recursive:true});
  let failNextList=false;
  const queries=[],errors=[];
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage({locale:"en-US",viewport:{width:1440,height:1000}});
    page.setDefaultTimeout(5000);
    page.on("pageerror",error=>errors.push(error.message));
    await page.route(origin+"/**",async route=>{
      const request=route.request(),url=new URL(request.url()),path=url.pathname;
      const reply=json=>route.fulfill({json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",body:'<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/style.css"></head><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
      if (path==="/bundle.js") return route.fulfill({contentType:"application/javascript",body:script.outputFiles[0].text});
      if (path==="/style.css") return route.fulfill({contentType:"text/css",body:styles.outputFiles[0].text});
      if (path==="/api/v1/session") return reply({username:"author",role:"editor",can_edit:!page.url().includes("readonly"),can_publish:!page.url().includes("readonly"),can_operate:false,public_origin:"https://public.example"});
      if (path==="/api/v1/types") return reply({items:types});
      if (path.startsWith("/api/v1/types/")) return reply({version:1,definition:{...types.find(type=>path.endsWith(type.type_id)),fields:[]}});
      if (path==="/api/v1/content") {
        const query=Object.fromEntries(url.searchParams);queries.push(query);
        if (failNextList) {failNextList=false;return route.fulfill({status:503,json:{title:"Temporarily unavailable."}});}
        let rows=articles.filter(item=>(!query.type_key || item.type_key===query.type_key) && (!query.q || item.title.toLowerCase().includes(query.q.toLowerCase())));
        if (query.after) assert.equal(query.after,`${query.type_key}:${query.q}:second`);
        const paginated=!!query.type_key && !!query.q;
        const more=paginated && !query.after && rows.length>2;
        if (paginated) rows=query.after ? rows.slice(2) : rows.slice(0,2);
        return reply({items:rows,...(more ? {next:`${query.type_key}:${query.q}:second`} : {})});
      }
      if (path.startsWith("/api/v1/content/") && articles.some(item=>path.endsWith(item.content_id))) return reply(articles.find(item=>path.endsWith(item.content_id)));
      if (path.endsWith("/schedule")) return route.fulfill({status:404});
      return reply({items:[],layouts:[]});
    });
    const library=page.locator(".ps-article-library");
    const titles=()=>library.locator("tbody .ps-list-item strong").allTextContents();
    const button=name=>library.getByRole("button",{name,exact:true});
    async function waitList(expected) {
      await page.waitForFunction(titles=>JSON.stringify(Array.from(document.querySelectorAll('.ps-article-library tbody .ps-list-item strong'),item=>item.textContent))===JSON.stringify(titles),expected);
    }
    await page.goto(origin+"/admin/");
    await library.getByRole("button",{name:"Garden Aster",exact:true}).waitFor();
    const publishedRow=library.getByRole("row").filter({has:page.getByRole("button",{name:"Garden Aster",exact:true})});
    assert.equal(await publishedRow.getByRole("link",{name:/^View live/}).getAttribute("href"),"https://public.example/uk/entry-12");
    assert.equal(await publishedRow.locator(".ps-library-path").innerText(),"/uk/entry-12");
    assert.equal(await publishedRow.locator(".ps-library-path a").count(),0);
    assert.equal(await library.getByText(articles[1].path,{exact:true}).count(),0,"nonlocal paths are omitted");
    for (const name of ["Garden Zinnia","Garden Cedar","Apple notes"]) {
      const item=library.getByRole("row").filter({has:page.getByRole("button",{name,exact:true})});
      assert.equal(await item.getByRole("link",{name:/^View live/}).count(),0,"private, unpublished and nonlocal paths have no live View action");
    }
    await button("Title").click();
    assert.equal(await library.getByRole("columnheader",{name:"Title",exact:true}).getAttribute("aria-sort"),"ascending");
    assert.deepEqual(await titles(),["About studio","Apple notes","Garden Aster","Garden Cedar","Garden Zinnia"]);
    await button("Title").click();
    assert.deepEqual(await titles(),["Garden Zinnia","Garden Cedar","Garden Aster","Apple notes","About studio"]);
    await button("Status").click();
    assert.deepEqual(await library.locator("tbody .ps-article-status").allTextContents(),["Draft","Private","Private","Published","Published"]);
    await button("Status").click();
    assert.equal(await library.getByRole("columnheader",{name:"Status",exact:true}).getAttribute("aria-sort"),"descending");
    assert.deepEqual(await library.locator("tbody .ps-article-status").allTextContents(),["Published","Published","Private","Private","Draft"]);

    await library.getByRole("button",{name:"Garden Aster",exact:true}).click();
    await page.getByRole("textbox",{name:"Title",exact:true}).waitFor();
    assert.equal(await page.getByRole("textbox",{name:"Title",exact:true}).inputValue(),"Garden Aster");
    await page.getByRole("button",{name:/All articles$/}).click();
    await library.getByRole("combobox",{name:"Content type",exact:true}).selectOption("post");
    await waitList(["Garden Zinnia","Garden Aster","Garden Cedar"]);
    assert.deepEqual(queries.at(-1),{type_key:"post"});
    await library.getByRole("searchbox",{name:"Search articles",exact:true}).fill("Garden");
    await button("Search").click();
    await waitList(["Garden Zinnia","Garden Aster"]);
    assert.deepEqual(queries.at(-1),{q:"Garden",type_key:"post"});
    await button("Load more").click();
    await waitList(["Garden Zinnia","Garden Aster","Garden Cedar"]);
    assert.deepEqual(queries.at(-1),{q:"Garden",type_key:"post",after:"post:Garden:second"});
    const refreshCount=queries.length;
    await button("Refresh articles").click();
    await waitList(["Garden Zinnia","Garden Aster"]);
    assert.equal(queries.length,refreshCount+1);
    assert.deepEqual(queries.at(-1),{q:"Garden",type_key:"post"},"refresh preserves the server search and type filter");
    if (output) await page.screenshot({path:join(output,"en-filtered-1440.png"),fullPage:true});
    await button("Clear search").click();
    await page.waitForFunction(()=>document.querySelector('.ps-article-library input[type="search"]').value==="");
    await library.getByRole("status").filter({hasText:"3"}).waitFor();
    assert.deepEqual(queries.at(-1),{type_key:"post"});
    await library.getByRole("combobox",{name:"Content type",exact:true}).selectOption("");
    await waitList(articles.map(item=>item.title));
    assert.deepEqual(queries.at(-1),{});

    await library.getByRole("searchbox",{name:"Search articles",exact:true}).fill("no-matching-title");
    await button("Search").click();
    await library.getByRole("status").filter({hasText:"No matching articles."}).waitFor();
    await page.setViewportSize({width:360,height:844});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    if (output) await page.screenshot({path:join(output,"en-empty-search-360.png"),fullPage:true});
    await button("Clear search").click();await waitList(articles.map(item=>item.title));
    failNextList=true;
    await button("Refresh articles").click();
    await library.getByRole("alert").filter({hasText:"Temporarily unavailable."}).waitFor();
    await page.setViewportSize({width:1440,height:1000});
    // The pointer rests where the phone layout's button was, now over the menu; move it away so no
    // flyout covers the library.
    await page.mouse.move(1, 1);
    if (output) await page.screenshot({path:join(output,"en-load-error-1440.png"),fullPage:true});
    await button("Retry").click();await waitList(articles.map(item=>item.title));
    for (const width of [2400,1440,768,360]) {
      await page.setViewportSize({width,height:1000});
      const header=library.locator(".ps-page-heading");
      const heading=await header.getByRole("heading",{name:"Articles",exact:true}).boundingBox();
      const create=await button("New article").boundingBox();
      if (width>=768) assert.ok(create.x>=heading.x+heading.width && create.x-heading.x-heading.width<=24,"creation stays beside the screen title");
      if (width>=1440) {
        const search=await library.locator(".ps-library-search").boundingBox();
        const filter=await library.getByRole("combobox",{name:"Content type",exact:true}).boundingBox();
        const frame=await library.boundingBox();
        assert.ok(Math.abs(search.y+search.height-filter.y-filter.height)<3,"search and type controls align on the same toolbar baseline");
        assert.ok(search.x>filter.x+filter.width,"search belongs at the right, supported type filtering at the left");
        assert.ok(Math.abs(search.x+search.width-frame.x-frame.width)<2);
        if (width===2400) assert.ok(frame.width>2000,"the library uses the large screen workspace");
      }
      assert.ok((await library.locator(".ps-library-toolbar").boundingBox()).height<220,"the toolbar must not contain a large empty form column");
      const longPath=library.getByText(articles[3].path,{exact:true});
      assert.equal(await longPath.isVisible(),true,"published paths remain visible beside row actions");
      const pathBox=await longPath.boundingBox();
      assert.ok(pathBox.x>=0 && pathBox.x+pathBox.width<=width,"long local paths wrap within the workspace");
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
      if (output) await page.screenshot({path:join(output,`en-${width}.png`),fullPage:true});
    }
    await publishedRow.getByRole("button",{name:"Edit",exact:true}).click();
    assert.equal(await page.getByRole("textbox",{name:"Title",exact:true}).inputValue(),"Garden Aster");
    await page.getByRole("button",{name:"All articles",exact:true}).click();
    await page.setViewportSize({width:390,height:844});
    const row=library.getByRole("row").filter({has:page.getByRole("button",{name:"Garden Aster",exact:true})});
    await row.locator(".ps-mobile-meta").waitFor({state:"visible"});
    assert.equal(await row.locator(".ps-mobile-meta").innerText(),"Post · uk");
    assert.equal(await row.locator(".ps-article-status").innerText(),"Published");
    assert.equal(await row.locator(".ps-library-type").isVisible(),false);
    assert.equal(await row.locator(".ps-library-locale").isVisible(),false);
    for (const locator of [row.getByRole("button",{name:"Garden Aster",exact:true}),row.locator(".ps-mobile-meta"),row.locator(".ps-article-status")]) {
      const box=await locator.boundingBox();
      assert.ok(box && box.x>=0 && box.x+box.width<=390,"mobile title, metadata and status remain inside the viewport");
    }
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false,"mobile library must not force horizontal page scrolling");
    await page.setViewportSize({width:360,height:820});
    await page.locator(".ps-account .ps-desk-language select").selectOption("uk");
    await page.waitForFunction(() => document.documentElement.lang === "uk");
    const badge = page.getByRole("row").filter({has:page.getByRole("button",{name:"Garden Aster",exact:true})}).locator(".ps-article-status");
    assert.equal(await badge.innerText(),"Опубліковано");
    assert.ok(await badge.evaluate(element => {
      const box = element.getBoundingClientRect();
      const cell = element.closest("td").getBoundingClientRect();
      return box.right <= cell.right && box.width >= element.scrollWidth - 1;
    }),"the localized status fits inside its table cell");
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    for (const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1000});
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
      await library.getByRole("button",{name:"Оновити статті",exact:true}).waitFor();
      if (output) await page.screenshot({path:join(output,`uk-${width}.png`),fullPage:true});
    }
    await page.locator(".ps-account .ps-desk-language select").selectOption("en");
    await library.locator(".ps-library-views").getByRole("button",{name:"Trash",exact:true}).click();
    await page.getByRole("heading",{name:"Trash",exact:true}).waitFor();
    assert.equal(queries.at(-1).state,"trash");
    await page.goto(origin+"/admin/?readonly");
    await page.getByRole("region",{name:"Articles",exact:true}).getByRole("button",{name:"Garden Aster",exact:true}).waitFor();
    assert.equal(await button("New article").count(),0);
    assert.equal(await library.locator(".ps-library-views").getByRole("button",{name:"Trash",exact:true}).count(),0);
    await publishedRow.getByRole("button",{name:"View draft",exact:true}).click();
    assert.equal(await page.getByRole("textbox",{name:"Title",exact:true}).isDisabled(),true);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
