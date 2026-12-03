import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";
const operations=["listArticleEditorialReviews","listEligibleEditorialReviewers","requestEditorialReview","decideEditorialReview","publish"];
const limits={max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};
const typeID=id(61), articleID=id(62);
test("review key keeps language, type and article selectors with only explicitly selected permission",async()=>{
  const {browser,page,errors}=await openDesk(); const writes=[];
  try {
    await page.route(origin+"/api/v1/types",route=>route.fulfill({json:{items:[{type_id:typeID,key:"post",label:"Posts"}]}}));
    await page.route(origin+"/api/v1/content**",route=>route.fulfill({json:{items:[{content_id:articleID,type_id:typeID,locale:"uk",title:"Field guide"}]}}));
    await page.route(origin+"/api/v1/session/integration-keys**",route=>{
      if(route.request().url().endsWith("/operations")) return route.fulfill({json:operationCatalog(["article",...operations])});
      if(route.request().method()==="GET") return route.fulfill({json:{available:true,can_create_read:true,items:[],limits}});
      writes.push(route.request().postDataJSON()); return route.fulfill({status:422,json:{title:"Fixture refusal"}});
    });
    await page.goto(origin+"/admin/integration-keys"); await page.getByRole("button",{name:"Create key",exact:true}).click();
    const form=page.locator("main form");
    await form.getByLabel("Read drafts",{exact:true}).uncheck();
    await form.getByLabel("Language",{exact:true}).fill("uk"); await form.getByLabel("Content type",{exact:true}).selectOption(typeID);
    const picker=form.getByRole("group",{name:"Selected article",exact:true});
    await picker.getByRole("button",{name:"Choose article",exact:true}).click(); await picker.getByRole("button",{name:"Search",exact:true}).click(); await picker.getByRole("button",{name:/Field guide/}).click();
    assert.equal(await form.getByLabel("Request article reviews",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Approve reviews or request changes",{exact:true}).isChecked(),false);
    for (const label of ["Read article reviews", "Find eligible reviewers", "Publish articles"]) assert.equal(await form.getByLabel(label,{exact:true}).isChecked(),false);
    await form.getByLabel("Request article reviews",{exact:true}).check();
    await form.getByLabel("Key name",{exact:true}).fill("Review requester");
    const expiry=await page.evaluate(()=>{const d=new Date(Date.now()+86400000);return new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16)});
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry); await form.getByRole("button",{name:"Create key",exact:true}).click(); await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[0].operations,["requestEditorialReview"]); assert.deepEqual(writes[0].scope,{locale:"uk",type_id:typeID,content_id:articleID}); assert.deepEqual(errors,[]);
  } finally {await browser.close()}
});
test("review MCP consent starts empty and approves only the selected eligible operation",async()=>{
  const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const requested=operations.map(id=>({id,semantic_version:1})); const writes=[];
  const pending={kind:"site_operations",pending_id:id(10),review_context:"review-request",account:"operator",client_name:"Assistant",client_id:"client",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested.slice(0,3)};
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",route=>route.fulfill({json:operationCatalog(operations)}));
    await page.route(origin+"/api/v1/remote-mcp/pending/approve",route=>{writes.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"Fixture request changed"}})});
    await page.goto(origin+"/admin/remote-mcp/consent"); await page.getByLabel("Request article reviews",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Request article reviews",{exact:true}).isChecked(),false); assert.equal(await page.getByLabel("Approve reviews or request changes",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByRole("button",{name:"Allow access",exact:true}).isDisabled(),true);
    for (const label of ["Read article reviews", "Find eligible reviewers"]) assert.equal(await page.getByLabel(label,{exact:true}).isChecked(),false);
    assert.equal(await page.getByLabel("Publish articles",{exact:true}).isDisabled(),true);
    await page.getByLabel("Request article reviews",{exact:true}).check(); assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access",exact:true}).click(); await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["requestEditorialReview"]}]); assert.deepEqual(errors,[]);
  } finally {await browser.close()}
});
