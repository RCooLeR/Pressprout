import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const operations = ["listNavigationMenus", "getNavigationMenu", "saveNavigationMenu", "getNavigationLocations", "assignNavigationLocations", "deleteNavigationMenu"];
const labels = ["Read navigation menus", "Read a navigation menu", "Change a navigation menu", "Read navigation locations", "Assign navigation locations", "Delete navigation menus"];
const limits = {max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};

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
