import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const label = "Create translation drafts from current source";
const operations = ["createTranslation", "createDraft", "listTranslations"];
const limits = {max_active_per_owner:25, max_active_per_site:1000, max_expiry_days:90, max_retained_per_owner:250, max_retained_per_site:10000};
const typeID = id(61), articleID = id(62);

test("translation consent starts empty and grants no creation or translation discovery implicitly", async () => {
  const {browser, page, requests, errors} = await openDesk({session:{...operatorSession, remote_mcp:true}, viewport:{width:390, height:844}});
  const writes = [];
  const requested = operations.map(id => ({id, semantic_version:1}));
  const pending = {kind:"site_operations", pending_id:id(10), review_context:"translation-creation-request", account:"operator", client_name:"Assistant", client_id:"client", redirect_uri:"https://agent.example/callback", resource:"https://desk.example/mcp", expires_at:"2030-01-01T10:15:00Z", requested_scopes:["admin:read", "admin:write"], requested_operations:requested, eligible_operations:requested.slice(0, 1)};
  try {
    await page.route(origin + "/api/v1/remote-mcp/pending", route => route.fulfill({json:pending}));
    await page.route(origin + "/api/v1/session/integration-keys/operations", route => route.fulfill({json:operationCatalog(operations)}));
    await page.route(origin + "/api/v1/remote-mcp/pending/approve", route => {
      writes.push(route.request().postDataJSON());
      return route.fulfill({status:412, json:{title:"Fixture request changed"}});
    });
    await page.goto(origin + "/admin/remote-mcp/consent");
    const permission = page.getByLabel(label, {exact:true});
    await permission.waitFor();
    assert.equal(await permission.isChecked(), false);
    assert.equal(await page.getByRole("button", {name:"Allow access", exact:true}).isDisabled(), true);
    assert.equal(await page.getByLabel("Create article drafts", {exact:true}).isDisabled(), true);
    assert.equal(await page.getByLabel("Read article translations", {exact:true}).isDisabled(), true);
    assert.equal(requests.some(request => request.includes("/api/v1/content")), false);
    await permission.focus();
    await page.keyboard.press("Space");
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    await page.getByRole("button", {name:"Allow access", exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes, [{pending_id:pending.pending_id, review_context:pending.review_context, operations:["createTranslation"]}]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
