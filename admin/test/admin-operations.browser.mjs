import assert from "node:assert/strict";
import test from "node:test";
import {mkdir, readFile} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const limits = {max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};
const requested = ["getAnalyticsSummary","getAnalyticsSettings","setAnalyticsSettings"].map(id => ({id,semantic_version:1}));
const pending = {kind:"site_operations",pending_id:id(10),review_context:"frozen-request",account:"operator",client_name:"Reporting assistant",client_id:"reports",
  redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",
  requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested.slice(0,2)};

test("site key choices never silently discard content restrictions or add settings access", async () => {
  const {browser,page,errors}=await openDesk();
  const writes=[];
  try {
    await page.route(origin+"/api/v1/types",route=>route.fulfill({json:{items:[]}}));
    await page.route(origin+"/api/v1/session/integration-keys**",route=>{
      const request=route.request();
      if(request.url().endsWith("/operations")) return route.fulfill({json:operationCatalog(["article","history","save",...requested.map(operation=>operation.id)])});
      if(request.method()==="GET") return route.fulfill({json:{available:true,can_create_read:true,can_create_history:true,can_create_save:true,items:[],limits}});
      writes.push(request.postDataJSON());
      return route.fulfill({status:422,json:{title:"Test refusal"}});
    });
    await page.goto(origin+"/admin/integration-keys");
    await page.getByRole("button",{name:"Create key",exact:true}).click();
    const form=page.locator("main form");
    await form.getByLabel("Read drafts",{exact:true}).uncheck();
    await form.getByLabel("Language",{exact:true}).fill("uk");
    assert.equal(await form.getByLabel("Read analytics summary",{exact:true}).isDisabled(),true);
    assert.equal(await form.getByLabel("Language",{exact:true}).inputValue(),"uk");
    await form.getByLabel("Language",{exact:true}).fill("");
    await form.getByLabel("Read analytics summary",{exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),true);
    assert.equal(await form.getByLabel("Change analytics settings",{exact:true}).isChecked(),false);
    await form.getByLabel("Key name",{exact:true}).fill("Reporting service");
    const expiry=await page.evaluate(()=>{const d=new Date(Date.now()+86400000);return new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16);});
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry);
    if(process.env.PRESSPROUT_OPERATION_SCREENSHOTS) {
      await mkdir(process.env.PRESSPROUT_OPERATION_SCREENSHOTS,{recursive:true});
      await page.screenshot({path:join(process.env.PRESSPROUT_OPERATION_SCREENSHOTS,"site-key-en-desktop.png"),fullPage:true});
    }
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByText("The request was refused. Review the permissions, expiry and available key limits.",{exact:true}).waitFor();
    assert.deepEqual(writes[0].operations,["getAnalyticsSummary"]);
    assert.deepEqual(writes[0].scope,{});
    assert.equal(Object.hasOwn(writes[0],"operation_versions"),false);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("site MCP consent grants only a frozen eligible subset without reading article choices", async () => {
  const {browser,page,requests,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const writes=[];
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",route=>route.fulfill({json:operationCatalog([...requested.map(operation=>operation.id),"exportAnalytics"])}));
    await page.route(origin+"/api/v1/remote-mcp/pending/*",route=>{writes.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"Request changed"}});});
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByLabel("Read analytics summary",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Choose a saved article").count(),0);
    assert.equal(requests.some(request=>request.includes("/api/v1/content")),false);
    for(const checkbox of await page.getByRole("checkbox").all()) assert.equal(await checkbox.isChecked(),false);
    assert.equal(await page.getByRole("button",{name:"Allow access"}).isDisabled(),true);
    assert.equal(await page.getByLabel("Change analytics settings",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Export analytics",{exact:true}).count(),0);
    await page.getByLabel("Read analytics summary",{exact:true}).check();
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access"}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["getAnalyticsSummary"]}]);
    assert.equal(await page.getByRole("checkbox").count(),0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("unavailable or changed site permissions cannot be approved, but the request can be denied", async () => {
  const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true}});
  let failCatalog=true;
  const writes=[];
  const changed={...pending,requested_operations:[{id:"getAnalyticsSummary",semantic_version:2}],eligible_operations:[{id:"getAnalyticsSummary",semantic_version:2}]};
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:changed}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",route=>route.fulfill({status:failCatalog?503:200,json:failCatalog?{title:"Unavailable"}:operationCatalog(["getAnalyticsSummary"])}));
    await page.route(origin+"/api/v1/remote-mcp/pending/*",route=>{writes.push({path:new URL(route.request().url()).pathname,body:route.request().postDataJSON()});return route.fulfill({status:412,json:{title:"Request changed"}});});
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByText("Could not load available permissions. Reload before creating a key or approving site access.",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Allow access"}).isDisabled(),true);
    failCatalog=false;
    await page.reload();
    await page.getByText("This Desk cannot approve this operation. Reload to check for an updated version.",{exact:true}).waitFor();
    assert.equal(await page.getByRole("checkbox").isDisabled(),true);
    assert.equal(await page.getByRole("button",{name:"Allow access"}).isDisabled(),true);
    await page.getByRole("button",{name:"Deny access"}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{path:"/api/v1/remote-mcp/pending/deny",body:{pending_id:pending.pending_id,review_context:pending.review_context}}]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("Arabic mobile site consent and connection records stay explicit and revocable", async () => {
  const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const locale=JSON.parse(await readFile(new URL("../src/locales/ar.json",import.meta.url),"utf8"));
  const messages=locale["features/admin-operations/messages"];
  let revoked=0;
  try {
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",route=>route.fulfill({json:operationCatalog(requested.map(operation=>operation.id))}));
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByLabel(messages["Read analytics summary"],{exact:true}).waitFor();
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    assert.equal(await page.getByRole("checkbox").count(),3);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    if(process.env.PRESSPROUT_OPERATION_SCREENSHOTS) {
      await mkdir(process.env.PRESSPROUT_OPERATION_SCREENSHOTS,{recursive:true});
      await page.screenshot({path:join(process.env.PRESSPROUT_OPERATION_SCREENSHOTS,"site-consent-ar-mobile.png"),fullPage:true});
    }
    await page.route(origin+"/api/v1/remote-mcp/connections?**",route=>route.fulfill({json:{items:[{id:id(11),kind:"site_operations",client_id:"Reporting assistant",expires_at:pending.expires_at,revoked:false,operations:[requested[0]]}]}}));
    await page.route(origin+"/api/v1/remote-mcp/connections/*/revoke",route=>{revoked++;return route.fulfill({json:{ok:true}})});
    await page.goto(origin+"/admin/remote-mcp");
    await page.getByText(messages["Read analytics summary"],{exact:true}).waitFor();
    const button=page.getByRole("button",{name:locale["features/remote-mcp/messages"].Revoke,exact:true});
    await button.focus(); await page.keyboard.press("Enter");
    await page.getByText(locale["features/remote-mcp/messages"].Revoked,{exact:true}).waitFor();
    assert.equal(revoked,1);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
