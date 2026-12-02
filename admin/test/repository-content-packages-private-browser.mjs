import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import {randomUUID} from "node:crypto";
import {setTimeout as delay} from "node:timers/promises";
import {chromium} from "/node_modules/playwright/index.mjs";
const origin="http://127.0.0.1:18080",password=await readFile("/fixture/password","utf8"),installed=JSON.parse(await readFile("/fixture/installed.json","utf8"));
let browser;
try {
  const until=Date.now()+30000;for(;;){try{if((await fetch(origin+"/admin/")).ok)break}catch{}if(Date.now()>until)throw new Error("Desk readiness failed");await delay(100)}
  browser=await chromium.launch({headless:true,args:["--no-sandbox"]});
  const page=await browser.newPage({viewport:{width:1280,height:1000},locale:"en-US"});page.setDefaultTimeout(10000);
  await page.goto(origin+"/admin/");await page.getByRole("textbox",{name:"Username",exact:true}).fill("repository-owner");await page.getByLabel("Password",{exact:true}).fill(password);await page.getByRole("button",{name:"Sign in",exact:true}).click();await page.waitForResponse(response=>response.url().endsWith("/api/v1/session")&&response.ok());
  const source=await page.evaluate(async type=>{const r=await fetch("/api/v1/content",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({type_id:type,locale:"en",title:"Repository first",slug:"repo-original",body:{format:"pressprout.blocks",version:1,blocks:[]},values:[]})});return {status:r.status,body:await r.json()}},installed.post_type_id);
  assert.equal(source.status,201);
  const exported=await page.evaluate(async id=>{const r=await fetch("/api/v1/content-packages/export",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({selections:[{content_id:id,revision:1}]})});return {status:r.status,body:await r.json()}},source.body.content_id);assert.equal(exported.status,200);assert.equal(exported.body.version,2);
  const namespace=randomUUID(),artifact={format:"pressprout.content",version:3,source:{kind:"repository",id:namespace},entries:exported.body.entries};
  await page.goto(origin+"/admin/packages");await page.getByRole("heading",{name:"Content packages",exact:true}).waitFor();
  const importPackage=async (packageValue,file)=>{
    await page.getByLabel("Open package",{exact:true}).setInputFiles({name:file,mimeType:"application/json",buffer:Buffer.from(JSON.stringify(packageValue))});
    await page.getByText("Repository source",{exact:false}).first().waitFor();
    const planned=page.waitForResponse(response=>response.url().endsWith("/api/v1/content-packages/preview")&&response.request().method()==="POST");await page.getByRole("button",{name:"Preview package",exact:true}).click();const plan=await planned;assert.equal(plan.status(),200);const review=await plan.json();assert.deepEqual(review.entries[0].conflicts??[],[]);
    const requested=page.waitForResponse(response=>response.url().endsWith("/api/v1/content-packages/apply")&&response.request().method()==="POST");await page.getByRole("button",{name:"Apply drafts",exact:true}).click();const response=await requested;assert.equal(response.status(),200);const receipt=await response.json();await page.getByText("Package applied to drafts.",{exact:true}).waitFor();return receipt.entries[0];
  };
  const first=await importPackage(artifact,"first.json");assert.notEqual(first.content_id,source.body.content_id);
  const read=async url=>page.evaluate(async url=>{const r=await fetch(url);return {status:r.status,body:await r.json()}},url);
  const link=await read(`/api/v1/content/${first.content_id}/promotion-link`);assert.equal(link.status,200);assert.deepEqual(link.body.source,{kind:"repository",id:namespace});assert.equal(Object.hasOwn(link.body,"source_site_id"),false);assert.equal(link.body.source_revision,1);
  const corrected=structuredClone(artifact);corrected.entries[0].revision=2;corrected.entries[0].document.title="Repository corrected";
  const second=await importPackage(corrected,"correction.json");assert.equal(second.content_id,first.content_id);
  const after=await read(`/api/v1/content/${second.content_id}`),updatedLink=await read(`/api/v1/content/${second.content_id}/promotion-link`),original=await read(`/api/v1/content/${source.body.content_id}`);
  assert.equal(after.status,200);assert.equal(after.body.title,"Repository corrected");assert.equal(updatedLink.body.source_revision,2);assert.deepEqual(updatedLink.body.source,{kind:"repository",id:namespace});assert.equal(original.body.title,"Repository first");assert.equal(original.body.version,source.body.version);
  console.log("PASS native Desk repository-source import, correction and provenance");
} catch(error) {console.error("FAIL native repository package:",error.name);console.error(String(error.stack||"").split("\n").slice(1,5).join("\n"));process.exitCode=1}
finally {await browser?.close()}
