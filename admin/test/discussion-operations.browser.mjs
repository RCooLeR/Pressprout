import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {openDesk,origin,id,operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const operations=["listDiscussion","getDiscussionPolicy","setDiscussionPolicy","moderateDiscussion","getDiscussionSettings","setDiscussionSettings"];
const effect="Approving a comment can make it public. This permission also allows moving comments to pending, spam or trash.";
const limits={max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};

test("a comment key keeps language restrictions and cannot add site settings",async()=>{
  const {browser,page,errors}=await openDesk();
  const writes=[];
  try {
    await page.route(origin+"/api/v1/types",r=>r.fulfill({json:{items:[]}}));
    await page.route(origin+"/api/v1/session/integration-keys**",r=>{
      if(r.request().url().endsWith("/operations")) return r.fulfill({json:operationCatalog(["article","history","save",...operations])});
      if(r.request().method()==="GET") return r.fulfill({json:{available:true,can_create_read:true,can_create_history:true,can_create_save:true,items:[],limits}});
      writes.push(r.request().postDataJSON());
      return r.fulfill({status:422,json:{title:"Fixture refusal"}});
    });
    await page.goto(origin+"/admin/integration-keys");
    await page.getByRole("button",{name:"Create key",exact:true}).click();
    const form=page.locator("main form");
    await form.getByLabel("Read drafts",{exact:true}).uncheck();
    await form.getByLabel("Language",{exact:true}).fill("uk");
    await form.getByLabel("Read comments",{exact:true}).check();
    await form.getByLabel("Moderate comments",{exact:true}).check();
    await form.getByText(effect,{exact:true}).waitFor();
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),false);
    assert.equal(await form.getByLabel("Read discussion settings",{exact:true}).isDisabled(),true);
    assert.equal(await form.getByLabel("Change discussion settings",{exact:true}).isDisabled(),true);
    await form.getByLabel("Key name",{exact:true}).fill("Ukrainian comment queue");
    const expiry=await page.evaluate(()=>{const d=new Date(Date.now()+86400000);return new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16);});
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry);
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[0].operations,["listDiscussion","moderateDiscussion"]);
    assert.deepEqual(writes[0].scope,{locale:"uk"});
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("MCP content operations need explicit consent and disclose public moderation effects",async()=>{
  const {browser,page,requests,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const requested=operations.map(id=>({id,semantic_version:1}));
  const pending={kind:"site_operations",pending_id:id(10),review_context:"discussion-fixture",account:"moderator",client_name:"Comment assistant",client_id:"comments",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested.slice(0,4)};
  const writes=[];
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending",r=>r.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",r=>r.fulfill({json:operationCatalog(operations)}));
    await page.route(origin+"/api/v1/remote-mcp/pending/approve",r=>{writes.push(r.request().postDataJSON());return r.fulfill({status:409,json:{title:"Fixture request changed"}});});
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByText(effect,{exact:true}).waitFor();
    for(const checkbox of await page.getByRole("checkbox").all()) assert.equal(await checkbox.isChecked(),false);
    assert.equal(await page.getByRole("button",{name:"Allow access",exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Read discussion settings",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Choose a saved article").count(),0);
    assert.equal(requests.some(request=>request.includes("/api/v1/content")),false);
    await page.getByLabel("Moderate comments",{exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["moderateDiscussion"]}]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("Arabic discussion consent keeps the public effect and operation choices readable on mobile",async()=>{
  const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const messages=JSON.parse(await readFile(new URL("../src/locales/ar.json",import.meta.url),"utf8"))["features/admin-operations/messages"];
  const requested=["listDiscussion","moderateDiscussion"].map(id=>({id,semantic_version:1}));
  try {
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.route(origin+"/api/v1/remote-mcp/pending",r=>r.fulfill({json:{kind:"site_operations",pending_id:id(10),review_context:"arabic-discussion-fixture",account:"moderator",client_name:"Comment assistant",client_id:"comments",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested}}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",r=>r.fulfill({json:operationCatalog(requested.map(operation=>operation.id))}));
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByText(messages[effect],{exact:true}).waitFor();
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    assert.equal(await page.getByRole("checkbox").count(),2);
    for(const checkbox of await page.getByRole("checkbox").all()) assert.equal(await checkbox.isChecked(),false);
    await page.getByLabel(messages["Moderate comments"],{exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.getByLabel(messages["Moderate comments"],{exact:true}).isChecked(),true);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
