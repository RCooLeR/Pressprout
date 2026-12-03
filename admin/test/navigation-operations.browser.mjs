import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const operations = ["listNavigationMenus", "getNavigationMenu", "saveNavigationMenu", "getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"];
const labels = ["Read navigation menus", "Read a navigation menu", "Change a navigation menu", "Read navigation locations", "Assign navigation locations", "Delete navigation menus"];
const limits = {max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};

test("a navigation key grants only the selected operation and rejects every content selector", async () => {
  const {browser,page,errors} = await openDesk();
  const writes = [];
  try {
    await page.route(origin+"/api/v1/types", route => route.fulfill({json:{items:[{type_id:id(61),key:"post",label:"Posts"}]}}));
    await page.route(origin+"/api/v1/content**",route=>route.fulfill({json:{items:[{content_id:id(62),type_id:id(61),locale:"uk",title:"Field guide"}]}}));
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
    for (const label of labels) {
      assert.equal(await form.getByLabel(label,{exact:true}).isDisabled(),true);
    }
    await form.getByLabel("Language",{exact:true}).fill("");
    await form.getByLabel("Content type",{exact:true}).selectOption(id(61));
    for(const label of labels) assert.equal(await form.getByLabel(label,{exact:true}).isDisabled(),true);
    await form.getByLabel("Content type",{exact:true}).selectOption("");
    const picker=form.getByRole("group",{name:"Selected article",exact:true});
    await picker.getByRole("button",{name:"Choose article",exact:true}).click();await picker.getByRole("button",{name:"Search",exact:true}).click();await picker.getByRole("button",{name:/Field guide/}).click();
    for(const label of labels) assert.equal(await form.getByLabel(label,{exact:true}).isDisabled(),true);
    await picker.getByRole("button",{name:"Clear article",exact:true}).click();
    await form.getByLabel("Read navigation locations",{exact:true}).check();
    for (const label of labels.filter(label => label !== "Read navigation locations")) assert.equal(await form.getByLabel(label,{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Read a navigation menu",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Change a navigation menu",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),true);
    await form.getByLabel("Key name",{exact:true}).fill("Configuration reader");
    const expiry = await page.evaluate(() => {
      const date = new Date(Date.now()+86400000);
      return new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,16);
    });
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry);
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[0].operations,["getNavigationLocations"]);
    assert.deepEqual(writes[0].scope,{});
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});

test("navigation MCP consent separates current read and write authority without widening consent", async () => {
  const {browser,page,requests,errors} = await openDesk({session:{...operatorSession,remote_mcp:true},viewport:{width:390,height:844}});
  const requested = operations.map(id => ({id,semantic_version:1}));
  const pending = {kind:"site_operations",pending_id:id(10),review_context:"media-request",account:"operator",client_name:"Configuration assistant",client_id:"configuration",redirect_uri:"https://agent.example/callback",resource:"https://desk.example/mcp",expires_at:"2030-01-01T10:15:00Z",requested_scopes:["admin:read","admin:write"],requested_operations:requested,eligible_operations:[requested[0],requested[2],requested[3],requested[4]]};
  const writes = [];
  try {
    await page.route(origin+"/api/v1/remote-mcp/pending", route => route.fulfill({json:pending}));
    await page.route(origin+"/api/v1/session/integration-keys/operations", route => route.fulfill({json:operationCatalog(operations)}));
    await page.route(origin+"/api/v1/remote-mcp/pending/approve", route => {
      writes.push(route.request().postDataJSON());
      return route.fulfill({status:412,json:{title:"Fixture request changed"}});
    });
    await page.goto(origin+"/admin/remote-mcp/consent");
    await page.getByLabel("Read navigation menus",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Read navigation menus",{exact:true}).isChecked(),false);
    assert.equal(await page.getByLabel("Read a navigation menu",{exact:true}).isDisabled(),true);
    assert.equal(await page.getByLabel("Delete navigation menus",{exact:true}).isDisabled(),true);
    for (const label of labels) assert.equal(await page.getByLabel(label,{exact:true}).isChecked(),false);
    assert.equal(await page.getByRole("button",{name:"Allow access",exact:true}).isDisabled(),true);
    assert.equal(requests.some(request => request.includes("/api/v1/content")),false);
    await page.getByLabel("Read navigation menus",{exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.getByLabel("Change a navigation menu",{exact:true}).isChecked(),false);
    await page.getByLabel("Read navigation menus",{exact:true}).uncheck();
    await page.getByLabel("Assign navigation locations",{exact:true}).check();
    for (const label of labels.filter(label => label !== "Assign navigation locations")) assert.equal(await page.getByLabel(label,{exact:true}).isChecked(),false);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth>innerWidth),false);
    await page.getByRole("button",{name:"Allow access",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes,[{pending_id:pending.pending_id,review_context:pending.review_context,operations:["assignNavigationLocations"]}]);
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});
