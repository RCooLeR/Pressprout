import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";
import {operationCatalog} from "./operation-fixture.mjs";

const operations = ["listReadingTargets", "getReadingSettings", "setReadingSettings"];
const limits = {max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};

test("a page-choice key grants discovery without reading or changing settings", async () => {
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
    for (const label of ["Find homepage and posts page choices","Read reading settings","Change reading settings"]) {
      assert.equal(await form.getByLabel(label,{exact:true}).isDisabled(),true);
    }
    await form.getByLabel("Language",{exact:true}).fill("");
    await form.getByLabel("Find homepage and posts page choices",{exact:true}).check();
    assert.equal(await form.getByLabel("Read reading settings",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Change reading settings",{exact:true}).isChecked(),false);
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),true);
    await form.getByLabel("Key name",{exact:true}).fill("Configuration reader");
    const expiry = await page.evaluate(() => {
      const date = new Date(Date.now()+86400000);
      return new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,16);
    });
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(expiry);
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByRole("alert").waitFor();
    assert.deepEqual(writes[0].operations,["listReadingTargets"]);
    assert.deepEqual(writes[0].scope,{});
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});
