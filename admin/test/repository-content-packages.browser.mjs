import assert from "node:assert/strict";
import {mkdir, readFile} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("repository packages retain typed provenance and require reviewed application", {timeout:90000}, async () => {
  const admin=fileURLToPath(new URL("..",import.meta.url));
  const sourceID="10000000-0000-4000-8000-000000000001",targetID="10000000-0000-4000-8000-000000000002",namespaceID="10000000-0000-4000-8000-000000000003",siteID="10000000-0000-4000-8000-000000000004";
  const entry={content_id:sourceID,revision:3,type_key:"post",locale:"en",document:{title:"Repository guide"}};
  const artifact={format:"pressprout.content",version:3,source:{kind:"repository",id:namespaceID},entries:[entry]};
  const legacy={format:"pressprout.content",version:2,source_site_id:siteID,entries:[entry]};
  const {outputFiles}=await build({stdin:{contents:'import {createRoot} from "react-dom/client";import {ContentPromotionDesk,ArticlePromotionLink} from "./src/content-promotion";import {DeskLanguageProvider} from "./src/desk-language";createRoot(document.getElementById("root")).render(<DeskLanguageProvider><ContentPromotionDesk types={[{type_id:"post-type",key:"post",label:"Post"}]} onOpen={()=>{}}/><ArticlePromotionLink article={{content_id:"10000000-0000-4000-8000-000000000002",version:9}} disabled={false}/></DeskLanguageProvider>);',resolveDir:admin,loader:"tsx"},bundle:true,format:"esm",platform:"browser",write:false,jsx:"automatic"});
  const styles=await build({absWorkingDir:admin,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,external:["/admin/*"],outfile:"dist/admin.css",write:false});
  const css=styles.outputFiles.find(file=>file.path.endsWith(".css")).text;
  const output=process.env.PRESSPROUT_REPOSITORY_PACKAGE_OUTPUT;if(output)await mkdir(output,{recursive:true});
  const catalog=JSON.parse(await readFile(join(admin,"src/locales/ar.json"),"utf8"));
  const ar=catalog["content-promotion#screen"],sourceAr=catalog["content-package-source#screen"];
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
  try {
    for(const {width,locale} of [{width:1280,locale:"en"},{width:360,locale:"en"},{width:360,locale:"ar"}]) {
      const page=await browser.newPage({viewport:{width,height:1000},locale:"en-US"});page.setDefaultTimeout(5000);
      const errors=[],previews=[],applies=[];let detached=false;
      page.on("pageerror",error=>errors.push(error.message));page.on("dialog",dialog=>dialog.accept());
      if(locale==="ar")await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
      await page.route("http://repository.localhost/**",async route=>{
        const url=new URL(route.request().url()),method=route.request().method();
        if(url.pathname==="/")return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script>'});
        if(url.pathname==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
        if(url.pathname==="/style.css")return route.fulfill({contentType:"text/css",body:css});
        if(url.pathname==="/api/v1/content-packages/preview") {previews.push(route.request().postDataJSON());return route.fulfill({json:{fingerprint:"plan-"+previews.length,entries:[{source_content_id:sourceID,content_id:targetID,action:"update"}]}})}
        if(url.pathname==="/api/v1/content-packages/apply") {applies.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"Stale review"}})}
        if(url.pathname===`/api/v1/content/${targetID}/promotion-link`) {
          if(method==="DELETE")detached=true;
          return route.fulfill({json:{source:{kind:"repository",id:namespaceID},source_content_id:sourceID,source_revision:3,content_id:targetID,content_version:9,detached,can_detach:!detached}});
        }
        return route.fulfill({json:{items:[]}});
      });
      await page.goto("http://repository.localhost/");
      const t=key=>locale==="ar"?(sourceAr[key]??ar[key]):key;
      const open=page.getByLabel(t("Open package"),{exact:true});
      const upload=async item=>open.setInputFiles({name:"source.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(item))});
      await upload(artifact);
      await page.getByText(t("Repository source"),{exact:false}).first().waitFor();
      await page.getByText(namespaceID,{exact:false}).first().waitFor();
      const preview=page.getByRole("button",{name:t("Preview package"),exact:true});
      const apply=page.getByRole("button",{name:t("Apply drafts"),exact:true});
      await preview.click();await apply.waitFor();assert.deepEqual(previews[0].package,artifact);assert.equal(applies.length,0);
      await apply.click();await page.getByRole("alert").filter({hasText:"Stale review"}).waitFor();assert.equal(applies.length,1);assert.deepEqual(applies[0].package,artifact);assert.equal(applies[0].expected_plan,"plan-1");assert.equal(await apply.isDisabled(),true);
      await preview.click();assert.equal(previews.length,2);assert.equal(applies.length,1);
      const invalid=[{...legacy,source:{kind:"repository",id:namespaceID}},{...artifact,source_site_id:siteID},{...artifact,source_site_id:null},{...artifact,source:{kind:"site",id:namespaceID}},{...artifact,source:{kind:"repository",id:"invalid"}},{...artifact,source:{kind:"repository",id:"00000000-0000-0000-0000-000000000000"}},{...artifact,source:{kind:"repository",id:namespaceID,extra:true}},{...artifact,source:undefined}];
      for(const value of invalid){await upload(artifact);await page.getByText(t("Repository source"),{exact:false}).first().waitFor();await upload(value);await page.getByRole("alert").filter({hasText:t("Choose a supported Pressprout content package.")}).waitFor();assert.equal(await preview.count(),0)}
      assert.equal(previews.length,2);assert.equal(applies.length,1);
      await upload(legacy);await page.getByText(t("Source site"),{exact:false}).first().waitFor();
      const link=page.locator("details");await link.locator("summary").click();await link.getByText(t("Repository source"),{exact:false}).waitFor();await link.getByText(namespaceID,{exact:false}).waitFor();
      await link.getByRole("button",{name:t("Detach edition"),exact:true}).click();await link.getByText(t("Detached"),{exact:false}).waitFor();await link.getByText(t("Repository source"),{exact:false}).waitFor();
      const metrics=await page.evaluate(()=>({width:document.documentElement.scrollWidth,viewport:innerWidth}));assert.equal(metrics.width,metrics.viewport);if(locale==="ar")assert.equal(await page.locator("html").getAttribute("dir"),"rtl");assert.deepEqual(errors,[]);
      if(output)await page.screenshot({path:join(output,`repository-package-${locale}-${width}.png`),fullPage:true});await page.close();
    }
  } finally {await browser.close()}
});
