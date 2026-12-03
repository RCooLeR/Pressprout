import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const operations = ["getSearchSettings", "setSearchSettings"];
const limits = {max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};

test("a search-settings key grants only the selected operation and cannot retain content selectors", async () => {
  const {browser,page,errors} = await openDesk();
  const writes = [];
  try {
    await page.route(origin+"/api/v1/types", route => route.fulfill({json:{items:[]}}));
    await page.route(origin+"/api/v1/session/integration-keys**", route => {
      if (route.request().url().endsWith("/operations")) return route.fulfill({json:operationCatalog(["article",...operations])});
      if (route.request().method() === "GET") return route.fulfill({json:{available:true,can_create_read:true,items:[],limits}});
      writes.push(route.request().postDataJSON());
      return route.fulfill({status:422,json:{title:"Fixture refusal"}});
    });
    await page.goto(origin+"/admin/integration-keys");
    await page.getByRole("button",{name:"Create key",exact:true}).click();
    const form = page.locator("main form");
    await form.getByLabel("Read drafts",{exact:true}).uncheck();
    await form.getByLabel("Language",{exact:true}).fill("uk");
    for (const label of ["Read Search settings and index readiness","Change Search settings"]) {
      assert.equal(await form.getByLabel(label,{exact:true}).isDisabled(),true);
    }
    await form.getByLabel("Language",{exact:true}).fill("");
    await form.getByLabel("Read Search settings and index readiness",{exact:true}).check();
    assert.equal(await form.getByLabel("Change Search settings",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),true);
    await form.getByLabel("Key name",{exact:true}).fill("Configuration reader");
    const expiry = await page.evaluate(() => {
      const date = new Date(Date.now()+86400000);
      return new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,16);
    });
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry);
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[0].operations,["getSearchSettings"]);
    assert.deepEqual(writes[0].scope,{});
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});

test("search-settings MCP consent keeps unavailable write authority disabled and requests exact read consent", async () => {
  const {browser,page,requests,errors} = await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const requested = operations.map(id => ({id,semantic_version:1}));
  const pending = {kind:"site_operations",pending_id:id(10),review_context:"search-settings-request",account:"operator",client_name:"Configuration assistant",client_id:"configuration",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:requested.slice(0,1)};
  const writes = [];
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending", route => route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations", route => route.fulfill({json:operationCatalog(operations)}));
    await page.route(origin+"/api/v1/remote-mcp/pending/approve", route => {
      writes.push(route.request().postDataJSON());
      return route.fulfill({status:412,json:{title:"Fixture request changed"}});
    });
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByLabel("Read Search settings and index readiness",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Read Search settings and index readiness",{exact:true}).isChecked(),false);
    assert.equal(await page.getByLabel("Change Search settings",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByRole("button",{name:"Allow access",exact:true}).isDisabled(),true);
    assert.equal(requests.some(request => request.includes("/api/v1/content")),false);
    await page.getByLabel("Read Search settings and index readiness",{exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["getSearchSettings"]}]);
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});
