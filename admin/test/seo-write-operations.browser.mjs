import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";
const operations=["saveEditorialSEO","setArticleSEOFocus","setSiteSEOSettings","getArticleSEOFocus","publish"];
const limits={max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};
const typeID=id(61), articleID=id(62);
test("SEO write consent starts empty and grants only the chosen draft change",async()=>{
  const {browser,page,errors}=await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const requested=operations.map(id=>({id,semantic_version:1})); const writes=[];
  const pending={kind:"site_operations",pending_id:id(10),review_context:"seo-write-request",account:"operator",client_name:"Assistant",client_id:"client",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested.slice(0,1)};
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending",route=>route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations",route=>route.fulfill({json:operationCatalog(operations)}));
    await page.route(origin+"/api/v1/remote-mcp/pending/approve",route=>{writes.push(route.request().postDataJSON());return route.fulfill({status:412,json:{title:"Fixture request changed"}})});
    await page.goto(origin+"/admin/remote-mcp/consent"); await page.getByLabel("Save draft SEO",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Save draft SEO",{exact:true}).isChecked(),false); assert.equal(await page.getByLabel("Change article focus phrases",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByRole("button",{name:"Allow access",exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Publish articles",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Read article focus phrases",{exact:true}).isChecked(),false);
    assert.equal(await page.getByLabel("Change site SEO settings",{exact:true}).isDisabled(),true);
    await page.getByLabel("Save draft SEO",{exact:true}).focus(); await page.keyboard.press("Space"); assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access",exact:true}).click(); await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["saveEditorialSEO"]}]); assert.deepEqual(errors,[]);
  } finally {await browser.close()}
});
