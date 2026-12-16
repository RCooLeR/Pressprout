import assert from "node:assert/strict";
import {mkdir, readFile} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("package translation requires a reviewed native source selection", {timeout:90_000}, async () => {
  const admin=fileURLToPath(new URL("..",import.meta.url));
  const sourceID="10000000-0000-4000-8000-000000000001",destinationID="10000000-0000-4000-8000-000000000002";
  const goodID="10000000-0000-4000-8000-000000000003",otherID="10000000-0000-4000-8000-000000000004";
  const artifact={format:"pressprout.content",version:2,entries:[{content_id:sourceID,revision:7,type_key:"post",locale:"fr",document:{title:"Guide"}}]};
  const articles=[
    {content_id:goodID,type_id:"post-type",type_key:"post",locale:"en",title:"English anchor",draft_revision:4,version:12},
    {content_id:otherID,type_id:"post-type",type_key:"post",locale:"de",title:"German anchor",draft_revision:8,version:17},
    {content_id:"10000000-0000-4000-8000-000000000005",type_id:"other-type",type_key:"post",locale:"en",title:"Wrong type",draft_revision:2,version:3},
    {content_id:"10000000-0000-4000-8000-000000000006",type_id:"post-type",type_key:"post",locale:"fr",title:"Same locale",draft_revision:2,version:3},
  ];
  const {outputFiles}=await build({stdin:{contents:'import {createRoot} from "react-dom/client"; import {ContentPromotionDesk} from "./src/content-promotion"; import {DeskLanguageProvider} from "./src/desk-language"; createRoot(document.getElementById("root")).render(<DeskLanguageProvider><ContentPromotionDesk types={[{type_id:"post-type",key:"post",label:"Post"},{type_id:"other-type",key:"page",label:"Page"}]} onOpen={()=>{}}/></DeskLanguageProvider>);',resolveDir:admin,loader:"tsx"},bundle:true,format:"esm",platform:"browser",write:false,jsx:"automatic"});
  const styles=await build({absWorkingDir:admin,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,external:["/admin/*"],outfile:"dist/admin.css",write:false});
  const css=styles.outputFiles.find(file=>file.path.endsWith(".css")).text;
  const output=process.env.PRESSPROUT_PACKAGE_TRANSLATION_OUTPUT;if(output)await mkdir(output,{recursive:true});
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
  try {
    for(const width of [1280,360]) {
      const page=await browser.newPage({viewport:{width,height:1000},locale:"en-US"});page.setDefaultTimeout(5000);
      const errors=[],previews=[],applies=[],searches=[];
      page.on("pageerror",error=>errors.push(error.message));
      await page.route("http://packages.localhost/**",async route=>{
        const url=new URL(route.request().url());
        if(url.pathname==="/")return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script>'});
        if(url.pathname==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
        if(url.pathname==="/style.css")return route.fulfill({contentType:"text/css",body:css});
        if(url.pathname==="/api/v1/content") {searches.push(url.searchParams);return route.fulfill({json:{items:articles}})}
        if(url.pathname==="/api/v1/content-packages/preview") {previews.push(route.request().postDataJSON());return route.fulfill({json:{fingerprint:"reviewed-"+previews.length,entries:[{source_content_id:sourceID,content_id:destinationID,action:"create",changes:previews.at(-1).targets[0].content_id?[{path:"title",source_changed:true,resolution:"conflict"}]:[]}]}})}
        if(url.pathname==="/api/v1/content-packages/apply") {applies.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"Preview is stale"}})}
        return route.fulfill({json:{items:[]}});
      });
      await page.goto("http://packages.localhost/");
      await page.getByLabel("Open package",{exact:true}).setInputFiles({name:"content.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(artifact))});
      const preview=page.getByRole("button",{name:"Preview package",exact:true});
      const apply=page.getByRole("button",{name:"Apply drafts",exact:true});
      const link=page.getByLabel("Link to an existing language edition",{exact:true});
      await preview.click();await apply.waitFor();
      assert.equal(Object.hasOwn(previews.at(-1).targets[0],"translation_source"),false);
      assert.equal(applies.length,0);
      await link.check();assert.equal(await apply.count(),0);
      const pick=async title=>{
        const group=page.getByRole("group",{name:"Existing language edition"});
        const replace=group.getByRole("button",{name:"Replace article",exact:true});
        if(await replace.isVisible())await replace.click();
        await group.getByRole("button",{name:"Search",exact:true}).click();
        await group.getByRole("button",{name:new RegExp("^Select "+title)}).click();
      };
      await pick("Wrong type");await page.getByRole("alert").filter({hasText:"Choose a different language"}).waitFor();
      await pick("Same locale");await page.getByRole("alert").filter({hasText:"Choose a different language"}).waitFor();
      await pick("English anchor");await page.getByText("Source revision 4",{exact:true}).waitFor();
      assert.ok(searches.length>=3);for(const query of searches){assert.equal(query.get("type_key"),"post");assert.equal(query.has("locale"),false)}
      await preview.click();await apply.waitFor();
      assert.deepEqual(previews.at(-1).targets[0].translation_source,{content_id:goodID,revision:4,version:12});assert.equal(applies.length,0);
      await pick("German anchor");assert.equal(await apply.count(),0);await preview.click();await apply.waitFor();
      assert.deepEqual(previews.at(-1).targets[0].translation_source,{content_id:otherID,revision:8,version:17});
      await page.getByLabel("Destination locale",{exact:true}).fill("es");assert.equal(await apply.count(),0);assert.equal(await link.isChecked(),false);
      await link.check();await pick("English anchor");await preview.click();await apply.waitFor();
      await page.getByLabel("Existing article ID (optional)",{exact:true}).fill(destinationID);assert.equal(await apply.count(),0);assert.equal(await link.isChecked(),false);
      await link.check();await pick("English anchor");await preview.click();await apply.waitFor();
      await page.getByRole("combobox",{name:/Destination type/}).selectOption("other-type");assert.equal(await apply.count(),0);assert.equal(await link.isChecked(),false);
      await page.getByRole("combobox",{name:/Destination type/}).selectOption("post-type");await link.check();await pick("English anchor");await preview.click();await apply.waitFor();
      const reviewed=previews.length;await apply.click();await page.getByRole("alert").filter({hasText:"Preview is stale"}).waitFor();
      assert.equal(applies.length,1);assert.deepEqual(applies[0].targets[0].translation_source,{content_id:goodID,revision:4,version:12});assert.equal(applies[0].expected_plan,"reviewed-"+reviewed);assert.equal(previews.length,reviewed);assert.equal(await apply.isDisabled(),true);
      await preview.click();assert.equal(previews.length,reviewed+1);assert.equal(applies.length,1);
      await link.uncheck();await preview.click();await apply.waitFor();assert.equal(Object.hasOwn(previews.at(-1).targets[0],"translation_source"),false);assert.equal(applies.length,1);
      const existing=page.getByLabel("Existing article ID (optional)",{exact:true});
      const choice=page.getByLabel("Choice for title");
      for(const id of [otherID,""]) {
        await choice.selectOption("source");
        await existing.fill(id);
        await preview.click();await apply.waitFor();
        assert.equal(previews.at(-1).targets[0].choices,undefined);
        if(id)assert.equal(await choice.inputValue(),"");
        else assert.equal(await choice.count(),0);
      }
      const metrics=await page.evaluate(()=>({width:document.documentElement.scrollWidth,viewport:innerWidth}));assert.equal(metrics.width,metrics.viewport);
      assert.deepEqual(errors,[]);if(output)await page.screenshot({path:join(output,`package-translation-${width}.png`),fullPage:true});
      await page.close();
    }
    const ar=JSON.parse(await readFile(join(admin,"src/locales/ar.json"),"utf8"));
    const packageLabels=ar["content-promotion#screen"],translationLabels=ar["content-promotion-translation#screen"],pickerLabels=ar["image-picker-messages"];
    const page=await browser.newPage({viewport:{width:360,height:1000}});page.setDefaultTimeout(5000);
    const errors=[],previews=[];page.on("pageerror",error=>errors.push(error.message));
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.route("http://packages.localhost/**",async route=>{
      const url=new URL(route.request().url());
      if(url.pathname==="/")return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script>'});
      if(url.pathname==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
      if(url.pathname==="/style.css")return route.fulfill({contentType:"text/css",body:css});
      if(url.pathname==="/api/v1/content")return route.fulfill({json:{items:[articles[0]]}});
      if(url.pathname==="/api/v1/content-packages/preview") {previews.push(route.request().postDataJSON());return route.fulfill({json:{fingerprint:"rtl-plan",entries:[{source_content_id:sourceID,content_id:destinationID,action:"create",conflicts:["translation_values_must_be_translated"]}]}})}
      return route.fulfill({json:{items:[]}});
    });
    await page.goto("http://packages.localhost/");
    await page.getByLabel(packageLabels["Open package"],{exact:true}).setInputFiles({name:"content.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(artifact))});
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    const checkbox=page.getByLabel(translationLabels["Link to an existing language edition"],{exact:true});
    await checkbox.focus();await page.keyboard.press("Space");assert.equal(await checkbox.isChecked(),true);
    await page.getByText(translationLabels["Shared fields follow the selected edition; write the text independently."],{exact:true}).waitFor();
    const group=page.getByRole("group",{name:translationLabels["Existing language edition"]});
    const search=group.getByRole("button",{name:pickerLabels.Search,exact:true});await search.focus();await page.keyboard.press("Enter");
    const option=group.getByRole("button",{name:pickerLabels["Select {label}"].replace("{label}","English anchor (en)"),exact:true});
    await option.focus();await page.keyboard.press("Enter");
    await page.getByText(translationLabels["Source revision {revision}"].replace("{revision}","4"),{exact:true}).waitFor();
    const preview=page.getByRole("button",{name:packageLabels["Preview package"],exact:true});await preview.focus();await page.keyboard.press("Enter");
    const message=translationLabels["This package contains fields managed by the language group. Include only translated fields; shared and copy-once fields come from the selected edition."];
    await page.getByRole("alert").filter({hasText:message}).waitFor();
    assert.equal(await page.getByText("translation_values_must_be_translated",{exact:true}).count(),0);
    assert.deepEqual(previews[0].targets[0].translation_source,{content_id:goodID,revision:4,version:12});
    assert.equal(await page.getByRole("button",{name:packageLabels["Apply drafts"],exact:true}).isDisabled(),true);
    const metrics=await page.evaluate(()=>({width:document.documentElement.scrollWidth,viewport:innerWidth,controls:[...document.querySelectorAll("input,select,button")].filter(element=>{const b=element.getBoundingClientRect();return b.width>0&&(b.left < -1||b.right>innerWidth+1)}).length}));
    assert.equal(metrics.width,metrics.viewport);assert.equal(metrics.controls,0);assert.deepEqual(errors,[]);
    if(output)await page.screenshot({path:join(output,"package-translation-ar-360.png"),fullPage:true});
    await page.close();
  } finally {await browser.close()}
});
