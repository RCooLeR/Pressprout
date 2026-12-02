import assert from "node:assert/strict";
import test from "node:test";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";

const readLabel = "Read saved article and fields", saveLabel = "Save changes to this article";
const article = {content_id:id(1),title:"A saved field guide",locale:"en",version:7,draft_revision:11,trashed:false};
const pending = {pending_id:id(2),review_context:"reviewed-request",account:"operator",client_name:"Editorial assistant",client_id:"agent-client",
  redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",
  requested_scopes:["article:text","article:seo","article:media","article:full-read","article:save"],can_share_legacy:true,can_full_read:true,can_save:true};
async function fixture(request = pending, viewport) {
  const desk = await openDesk({session:{...operatorSession,remote_mcp:true},viewport});
  const writes = [];
  await desk.page.route(origin+"/api/v1/content**",route=>route.fulfill({json:{items:[article],total:1}}));
  await desk.page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:request}));
  await desk.page.route(origin+"/api/v1/remote-mcp/pending/*",route=>{
    writes.push({path:new URL(route.request().url()).pathname,body:route.request().postDataJSON()});
    return route.fulfill({status:412,json:{title:"The request changed. Connect again."}});
  });
  return {...desk,writes};
}
async function review(page) {
  await page.goto(origin+"/admin/remote-mcp/consent");
  await page.getByRole("heading",{name:"Review client request",exact:true}).waitFor();
  await page.getByLabel("Choose a saved article").selectOption(article.content_id);
}

test("MCP consent requires explicit full read and separate save approval",async()=>{
  const {browser,page,writes,errors}=await fixture();
  try {
    await review(page);
    assert.equal(await page.getByRole("checkbox").count(),5);
    for (const box of await page.getByRole("checkbox").all()) assert.equal(await box.isChecked(),false);
    assert.equal(await page.getByRole("button",{name:"Allow access"}).isDisabled(),true);
    assert.equal(await page.getByLabel(saveLabel,{exact:true}).isDisabled(),true);
    await page.getByLabel(readLabel,{exact:true}).check();
    assert.equal(await page.getByLabel(saveLabel,{exact:true}).isChecked(),false);
    await page.getByLabel(saveLabel,{exact:true}).check();
    await page.getByLabel(readLabel,{exact:true}).uncheck();
    assert.equal(await page.getByLabel(saveLabel,{exact:true}).isChecked(),false);
    await page.getByLabel(readLabel,{exact:true}).check();
    await page.getByLabel(saveLabel,{exact:true}).focus();
    await page.keyboard.press("Space");
    await page.getByRole("button",{name:"Allow access"}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{path:"/api/v1/remote-mcp/pending/approve",body:{pending_id:pending.pending_id,review_context:pending.review_context,
      content_id:article.content_id,version:7,revision:11,text:false,seo:false,media:false,full_read:true,save:true}}]);
    assert.equal(await page.getByRole("checkbox").count(),0);
    assert.equal(await page.getByRole("button",{name:"Allow access"}).count(),0);
    await review(page);
    for (const box of await page.getByRole("checkbox").all()) assert.equal(await box.isChecked(),false);
    assert.equal(writes.length,1);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("MCP consent respects current read-only eligibility and exact requested scopes",async()=>{
  const {browser,page,writes,errors}=await fixture({...pending,can_share_legacy:false,can_save:false});
  try {
    await review(page);
    for (const label of ["Article text","Search description","Eligible cover images",saveLabel]) assert.equal(await page.getByLabel(label,{exact:true}).isDisabled(),true);
    await page.getByText("Your current permissions do not allow this access.",{exact:true}).waitFor();
    await page.getByLabel(readLabel,{exact:true}).check();
    assert.equal(await page.getByLabel(saveLabel,{exact:true}).isDisabled(),true);
    await page.getByRole("button",{name:"Allow access"}).click();
    await page.getByRole("alert").waitFor();
    assert.equal(writes[0].body.full_read,true);
    assert.equal(writes[0].body.save,false);
    assert.equal(writes[0].body.text,false);
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:{...pending,requested_scopes:["article:seo"]}}));
    await review(page);
    assert.equal(await page.getByRole("checkbox").count(),1);
    assert.equal(await page.getByLabel(readLabel,{exact:true}).count(),0);
    await page.getByRole("button",{name:"Deny access"}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[1],{path:"/api/v1/remote-mcp/pending/deny",body:{pending_id:pending.pending_id,review_context:pending.review_context}});
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("MCP granted access remains visible and revocable on an Arabic mobile desk",async()=>{
  const {browser,page,errors}=await fixture(pending,{width:390,height:844});
  try {
    const scope={share_text:false,share_seo:true,share_media:false,share_full_read:true,share_save:true};
    await page.route(origin+"/api/v1/remote-mcp/connections?**",route=>route.fulfill({json:{items:[{id:id(3),content_id:article.content_id,client_id:pending.client_id,expires_at:pending.expires_at,scope,revoked:false}]}}));
    let revocations=0;
    await page.route(origin+"/api/v1/remote-mcp/connections/*/revoke",route=>{revocations++;return route.fulfill({json:{ok:true}})});
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.locator("#remote-mcp-article").selectOption(article.content_id);
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    assert.equal(await page.locator("main").getAttribute("lang"),"ar");
    assert.equal(await page.getByRole("checkbox").count(),5);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    if(process.env.PRESSPROUT_MCP_SCREENSHOT_DIR){
      await mkdir(process.env.PRESSPROUT_MCP_SCREENSHOT_DIR,{recursive:true});
      await page.screenshot({path:join(process.env.PRESSPROUT_MCP_SCREENSHOT_DIR,"mcp-consent-ar-mobile.png"),fullPage:true});
    }
    await page.goto(origin+"/admin/remote-mcp");
    await page.getByRole("heading",{name:"العملاء المتصلون",exact:true}).waitFor();
    const access=page.locator("main li ul li");
    await access.nth(2).waitFor();
    assert.equal(await access.count(),3);
    assert.equal(await page.getByText(readLabel,{exact:true}).count(),0);
    assert.equal(await page.getByText(saveLabel,{exact:true}).count(),0);
    const revoke=page.locator("main li button");
    await revoke.focus();await page.keyboard.press("Enter");
    await page.getByText("\u062a\u0645 \u0627\u0644\u0625\u0644\u063a\u0627\u0621",{exact:true}).waitFor();
    assert.equal(revocations,1);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
