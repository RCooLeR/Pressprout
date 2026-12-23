import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin} from "./analytics-fixture.mjs";

test("measurement conflict retains edits until the page is reloaded", {timeout:60000}, async () => {
  const {browser, page, errors} = await openDesk();
  const conflict = "Measurement settings changed. Reload before saving.";
  let reads = 0, writes = 0;
  try {
    await page.route(origin + "/api/v1/analytics/integrations/google**", route => route.fulfill({json:{
      days:28, connection:{connected:false,config:{},version:0,has_secrets:{},linked_services:[]},
      auth_failed:false, first_party:{referred_views:0,consent_total:0,consent_accepted:0},
    }}));
    await page.route(origin + "/api/v1/measurement/settings", async route => {
      if (route.request().method() === "GET") {
        reads++;
        return route.fulfill({json: reads === 1
          ? {enabled:false,measurement_id:"G-ORIGINAL",version:1,default_article_slot:"present"}
          : {enabled:false,measurement_id:"G-SAVED",version:2,default_article_slot:"present"}});
      }
      writes++;
      assert.equal(route.request().headers()["if-match"], '"1"');
      assert.deepEqual(route.request().postDataJSON(), {enabled:true,measurement_id:"G-UNSAVED"});
      return route.fulfill({status:409,json:{status:409,title:conflict}});
    });
    // The former address of these settings opens the Google screen, which holds them now.
    await page.goto(origin + "/admin/analytics/measurement");
    const services = page.getByRole("tab", {name:"Connected services", exact:true});
    await services.click();
    const id = page.getByLabel("Measurement ID");
    const enabled = page.getByRole("checkbox", {name:"Google Analytics 4"});
    assert.equal(await id.inputValue(),"G-ORIGINAL");
    await id.fill("G-UNSAVED");
    await enabled.check();
    await page.getByRole("button", {name:"Save GA4 tag", exact:true}).click();
    await page.getByText(conflict, {exact:true}).waitFor();
    assert.equal(await id.inputValue(),"G-UNSAVED");
    assert.equal(await enabled.isChecked(),true);
    assert.equal(reads,1);
    assert.equal(writes,1);
    await page.reload();
    await services.click();
    assert.equal(await id.inputValue(),"G-SAVED");
    assert.equal(await enabled.isChecked(),false);
    assert.equal(reads,2);
    assert.equal(writes,1);
    assert.deepEqual(errors,[]);
  } finally { await browser.close(); }
});
