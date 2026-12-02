import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import {randomUUID} from "node:crypto";
import {setTimeout as delay} from "node:timers/promises";
import {chromium} from "/node_modules/playwright/index.mjs";

const origin="http://127.0.0.1:18080";
const password=await readFile("/fixture/password","utf8");
const installed=JSON.parse(await readFile("/fixture/installed.json","utf8"));
let browser;
try {
  const until=Date.now()+30_000;
  for(;;){try{if((await fetch(origin+"/admin/")).ok)break}catch{}if(Date.now()>until)throw new Error("Desk readiness failed");await delay(100)}
  browser=await chromium.launch({headless:true,args:["--no-sandbox"]});
  const page=await browser.newPage({viewport:{width:1280,height:1000},locale:"en-US"});page.setDefaultTimeout(10_000);
  await page.goto(origin+"/admin/");
  await page.getByRole("textbox",{name:"Username",exact:true}).fill("translation-owner");
  await page.getByLabel("Password",{exact:true}).fill(password);
  await page.getByRole("button",{name:"Sign in",exact:true}).click();
  await page.waitForResponse(response=>response.url().endsWith("/api/v1/session")&&response.ok());
  const bodies={en:{format:"pressprout.blocks",version:1,blocks:[{id:randomUUID(),type:"core.paragraph",version:1,attrs:{text:"English source text"}}]},uk:{format:"pressprout.blocks",version:1,blocks:[{id:randomUUID(),type:"core.paragraph",version:1,attrs:{text:"Самостійно написаний український текст"}}]}};
  const create=async(locale,title,slug,body)=>page.evaluate(async ({type,locale,title,slug,body})=>{
    const response=await fetch("/api/v1/content",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({type_id:type,locale,title,slug,body,values:[]})});
    return {status:response.status,body:await response.json()};
  },{type:installed.post_type_id,locale,title,slug,body});
  const en=await create("en","English anchor","english-anchor",bodies.en),uk=await create("uk","Українська стаття","uk-source",bodies.uk);
  assert.equal(en.status,201);assert.equal(uk.status,201);assert.notEqual(en.body.content_id,uk.body.content_id);
  const groupBefore=await page.evaluate(async id=>{const r=await fetch(`/api/v1/content/${id}/translations`);return {status:r.status,body:await r.json()}},en.body.content_id);
  assert.equal(groupBefore.status,200);assert.equal(groupBefore.body.items.some(item=>item.content_id===uk.body.content_id),false);
  const exported=await page.evaluate(async id=>{const r=await fetch("/api/v1/content-packages/export",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({selections:[{content_id:id,revision:1}]})});return {status:r.status,body:await r.json()}},uk.body.content_id);
  assert.equal(exported.status,200);assert.equal(exported.body.version,2);
  await page.goto(origin+"/admin/packages");
  await page.getByRole("heading",{name:"Content packages",exact:true}).waitFor();
  await page.getByLabel("Open package",{exact:true}).setInputFiles({name:"uk.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(exported.body))});
  assert.equal(await page.getByLabel("Destination locale",{exact:true}).inputValue(),"uk");
  const checkbox=page.getByLabel("Link to an existing language edition",{exact:true});assert.equal(await checkbox.isChecked(),false);await checkbox.check();
  const picker=page.getByRole("group",{name:"Existing language edition"});
  await picker.getByRole("button",{name:"Search",exact:true}).click();
  await picker.getByRole("button",{name:"Select English anchor (en)",exact:true}).click();
  await page.getByText("Source revision 1",{exact:true}).waitFor();
  const before=await page.evaluate(async()=>{const r=await fetch("/api/v1/content?limit=20");return (await r.json()).items.length});
  const previewResponse=page.waitForResponse(response=>response.url().endsWith("/api/v1/content-packages/preview")&&response.request().method()==="POST");
  await page.getByRole("button",{name:"Preview package",exact:true}).click();
  const plan=await previewResponse;assert.equal(plan.status(),200);const preview=await plan.json();
  assert.equal(preview.entries.length,1);assert.deepEqual(preview.entries[0].conflicts??[],[]);
  const afterPreview=await page.evaluate(async()=>{const r=await fetch("/api/v1/content?limit=20");return (await r.json()).items.length});
  assert.equal(afterPreview,before);
  const applyResponse=page.waitForResponse(response=>response.url().endsWith("/api/v1/content-packages/apply")&&response.request().method()==="POST");
  await page.getByRole("button",{name:"Apply drafts",exact:true}).click();
  const applied=await applyResponse;assert.equal(applied.status(),200);const receipt=await applied.json();assert.equal(receipt.entries.length,1);
  const targetID=receipt.entries[0].content_id;assert.notEqual(targetID,uk.body.content_id);assert.notEqual(targetID,en.body.content_id);
  await page.getByText("Package applied to drafts.",{exact:true}).waitFor();
  const observed=await page.evaluate(async ({anchor,source,target})=>{
    const get=async path=>{const r=await fetch(path);return {status:r.status,body:await r.json()}};
    return {group:await get(`/api/v1/content/${anchor}/translations`),article:await get(`/api/v1/content/${target}`),policy:await get(`/api/v1/content/${target}/quality/policy`),original:await get(`/api/v1/content/${source}`)};
  },{anchor:en.body.content_id,source:uk.body.content_id,target:targetID});
  for(const part of Object.values(observed))assert.equal(part.status,200);
  assert.equal(observed.group.body.items.some(item=>item.content_id===targetID&&item.locale==="uk"),true);
  assert.equal(observed.group.body.items.some(item=>item.content_id===uk.body.content_id),false);
  assert.equal(observed.article.body.locale,"uk");assert.deepEqual(observed.article.body.body,uk.body.body);assert.equal(observed.article.body.body.blocks[0].attrs.text,"Самостійно написаний український текст");
  assert.equal(observed.policy.body.source_content_id,en.body.content_id);assert.equal(observed.policy.body.source_revision,en.body.draft_revision);
  assert.deepEqual(observed.original.body.body,uk.body.body);assert.equal(observed.original.body.version,uk.body.version);assert.equal(observed.original.body.draft_revision,uk.body.draft_revision);
  console.log("PASS native Desk package import, translation group, policy and source preservation");
} catch(error) {console.error("FAIL native package translation:",error.name);console.error(String(error.stack||"").split("\n").slice(1,5).join("\n"));process.exitCode=1}
finally {await browser?.close()}
