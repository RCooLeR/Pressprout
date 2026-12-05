import assert from "node:assert/strict";
import test from "node:test";
import {readFile, mkdir} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const history = "Read revision history";
const read = "Read saved article and fields";
const save = "Save changes to this article";
const limits = {max_active_per_owner:25, max_active_per_site:1000, max_expiry_days:90, max_retained_per_owner:250, max_retained_per_site:10000};
const instant = days => new Date(Date.now() + days * 86400000).toISOString();
const article = {content_id:id(1),title:"Saved field guide",locale:"en",version:7,draft_revision:11,trashed:false};
const pending = {pending_id:id(2),review_context:"reviewed-request",account:"operator",client_name:"Assistant",client_id:"client",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:instant(1),requested_scopes:["article:full-read","article:save","article:history"],can_share_legacy:false,can_full_read:true,can_save:true,can_history:true};

async function fillExpiry(page) {
 const local = await page.evaluate(() => {const d = new Date(Date.now()+7*86400000); d.setSeconds(0,0); const p=n=>String(n).padStart(2,"0"); return `${d.getFullYear()}-${p(d.getMonth()+1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;});
 await page.getByLabel("Expiry (your time zone)",{exact:true}).fill(local);
}

test("MCP history requires requested scope, current permission and explicit full read", {timeout:90000}, async()=>{
 const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:1440,height:900}});
 let request={...pending}; const writes=[];
 try {
  await page.route(origin+"/api/v1/content**",route=>route.fulfill({json:{items:[article],total:1}}));
  await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:request}));
  await page.route(origin+"/api/v1/remote-mcp/pending/*",route=>{writes.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"The request changed. Connect again."}})});
  await page.route(origin+"/api/v1/remote-mcp/connections?**",route=>route.fulfill({json:{items:[{id:id(3),content_id:article.content_id,client_id:"client",expires_at:instant(1),scope:{share_full_read:true,share_history:true},revoked:false}]}}));
  const review=async()=>{await page.goto(origin+"/admin/remote-mcp/consent");await page.getByLabel("Choose a saved article").selectOption(article.content_id);};
  await review(); const h=page.getByLabel(history,{exact:true}),r=page.getByLabel(read,{exact:true}),s=page.getByLabel(save,{exact:true});
  assert.equal(await h.isChecked(),false); assert.equal(await h.isDisabled(),true);
  await r.check(); await h.check(); await s.check(); await r.uncheck();
  assert.equal(await h.isChecked(),false);assert.equal(await s.isChecked(),false);assert.equal(await h.isDisabled(),true);
  await r.check();await h.check();await page.getByRole("button",{name:"Allow access"}).click();await page.getByRole("alert").waitFor();
  assert.equal(writes.length,1);assert.equal(writes[0].history,true);assert.equal(writes[0].full_read,true);assert.equal(await page.getByLabel(history,{exact:true}).count(),0);
  request={...pending,can_history:false};await review();await page.getByLabel(read,{exact:true}).check();assert.equal(await page.getByLabel(history,{exact:true}).isDisabled(),true);
  request={...pending,requested_scopes:["article:full-read"]};await review();assert.equal(await page.getByLabel(history,{exact:true}).count(),0);
  await page.goto(origin+"/admin/remote-mcp");await page.locator("main li ul").getByText(history,{exact:true}).waitFor();
  assert.deepEqual(errors,[]);
 } finally {await browser.close();}
});

test("Arabic mobile history controls remain keyboard accessible", {timeout:90000}, async()=>{
 const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:360,height:800}});
 const catalog=JSON.parse(await readFile(new URL("../src/locales/ar.json",import.meta.url),"utf8"))["features/article-history/messages"];
 try {
  await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
  await page.route(origin+"/api/v1/content**",route=>route.fulfill({json:{items:[article],total:1}}));
  await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:pending}));
  await page.goto(origin+"/admin/remote-mcp/consent");await page.locator("#remote-mcp-article").selectOption(article.content_id);
  assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
  const boxes=page.getByRole("checkbox");await boxes.nth(0).focus();await page.keyboard.press("Space");
  const historyBox=page.getByLabel(catalog[history],{exact:true});assert.equal(await historyBox.isDisabled(),false);await historyBox.focus();await page.keyboard.press("Space");assert.equal(await historyBox.isChecked(),true);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  if(process.env.PRESSPROUT_HISTORY_SCREENSHOT_DIR){await mkdir(process.env.PRESSPROUT_HISTORY_SCREENSHOT_DIR,{recursive:true});await page.screenshot({path:join(process.env.PRESSPROUT_HISTORY_SCREENSHOT_DIR,"history-consent-ar-mobile.png"),fullPage:true});}
  assert.deepEqual(errors,[]);
 } finally {await browser.close();}
});
