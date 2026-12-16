import assert from "node:assert/strict";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("content packages keep revision groups readable and preview before applying drafts", {timeout:60000}, async () => {
  const admin = fileURLToPath(new URL("..",import.meta.url));
  const sourceID = "10000000-0000-4000-8000-000000000001";
  const targetID = "10000000-0000-4000-8000-000000000002";
  const artifact = {format:"pressprout.content",version:2,entries:[{content_id:sourceID,revision:7,type_key:"post",locale:"en",document:{title:"Field guide publication"}}]};
  const {outputFiles} = await build({stdin:{contents:'import {createRoot} from "react-dom/client"; import {ContentPromotionDesk} from "./src/content-promotion"; createRoot(document.getElementById("root")).render(<ContentPromotionDesk types={[{type_id:"post-type",key:"post",label:"Post"}]} onOpen={id => {window.openedDraft = id;}}/>);',resolveDir:admin,loader:"tsx"},bundle:true,format:"esm",platform:"browser",write:false,jsx:"automatic"});
  const styles = await build({absWorkingDir:admin,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,external:["/admin/*"],outfile:"dist/admin.css",write:false});
  const css = styles.outputFiles.find(file => file.path.endsWith(".css")).text;
  const output = process.env.PRESSPROUT_PACKAGE_LAYOUT_OUTPUT;
  if (output) await mkdir(output,{recursive:true});
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    for (const width of [2400,360]) {
      const page = await browser.newPage({viewport:{width,height:1100}});
      page.setDefaultTimeout(5000);
      const errors = [], exports = [], previews = [], applies = [];
      page.on("pageerror",error => errors.push(error.message));
      await page.route("http://packages.localhost/**",async route => {
        const path = new URL(route.request().url()).pathname;
        if (path === "/") return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script>'});
        if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
        if (path === "/style.css") return route.fulfill({contentType:"text/css",body:css});
        if (path === "/api/v1/content-packages/export") {exports.push(route.request().postDataJSON());return route.fulfill({json:artifact});}
        if (path === "/api/v1/content-packages/preview") {
          previews.push(route.request().postDataJSON());
          return route.fulfill({json:{fingerprint:"reviewed-plan",entries:[{source_content_id:sourceID,content_id:targetID,action:"update",current_revision:3,changes:[{path:"document.title",source_changed:true,local_changed:true,resolution:"conflict",local_excerpt:"Local title",incoming_excerpt:"Source title"}]}]}});
        }
        if (path === "/api/v1/content-packages/apply") {applies.push(route.request().postDataJSON());return route.fulfill({json:{entries:[{source_content_id:sourceID,content_id:targetID,revision:4}]}});}
        return route.fulfill({json:{items:[]}});
      });
      await page.goto("http://packages.localhost/");
      await page.getByRole("heading",{name:"Content packages",exact:true}).waitFor();
      await page.getByLabel("Source article ID",{exact:true}).fill(sourceID);
      await page.getByLabel("Source revision",{exact:true}).fill("7");
      await page.getByLabel("Base revision (optional)",{exact:true}).fill("2");
      const downloaded = page.waitForEvent("download");
      await page.getByRole("button",{name:"Download package",exact:true}).click();
      assert.equal((await downloaded).suggestedFilename(),"pressprout-content.json");
      assert.deepEqual(exports,[{selections:[{content_id:sourceID,revision:7,base_revision:2}]}]);
      await page.getByLabel("Open package",{exact:true}).setInputFiles({name:"content.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(artifact))});
      await page.getByLabel("Existing article ID (optional)",{exact:true}).fill(targetID);
      await page.getByLabel("Proposed public path (optional)",{exact:true}).fill("/en/field-guide");
      const preview = page.getByRole("button",{name:"Preview package",exact:true});
      await preview.click();
      const choice = page.getByRole("combobox",{name:/^Choice for document\.title/});
      await page.locator("dd").filter({hasText:"Local title"}).waitFor();
      await page.locator("dd").filter({hasText:"Source title"}).waitFor();
      await choice.selectOption("local");
      await preview.click();
      await page.getByRole("button",{name:"Apply drafts",exact:true}).click();
      await page.getByText("Package applied to drafts.",{exact:true}).waitFor();
      assert.equal(previews.length,2);
      assert.equal(previews[1].targets[0].choices["document.title"],"local");
      assert.equal(applies[0].expected_plan,"reviewed-plan");
      assert.match(applies[0].request_id,/^[0-9a-f-]{36}$/);
      await page.getByRole("button",{name:"Open draft revision 4",exact:true}).click();
      assert.equal(await page.evaluate(() => window.openedDraft),targetID);
      const metrics = await page.evaluate(() => ({viewport:innerWidth,width:document.documentElement.scrollWidth,controls:[...document.querySelectorAll("input,select,button")].filter(element => {const bounds=element.getBoundingClientRect();return bounds.width > 0 && (bounds.left < 0 || bounds.right > innerWidth + 1);}).length,layout:getComputedStyle(document.querySelector(".ps-package-workspace")).display}));
      assert.equal(metrics.width,metrics.viewport);
      assert.equal(metrics.controls,0);
      assert.equal(metrics.layout,"flex");
      if (output) await page.screenshot({path:join(output,`content-packages-${width}.png`),fullPage:true});
      assert.deepEqual(errors,[]);
      await page.close();
    }
  } finally {await browser.close();}
});
