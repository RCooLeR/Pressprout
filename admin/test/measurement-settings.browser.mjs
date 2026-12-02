import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin} from "./analytics-fixture.mjs";

test("measurement conflict retains edits until an explicit discard and reload", {timeout:60000}, async () => {
  const {browser, page} = await openDesk();
  let reads = 0, writes = 0;
  try {
    await page.route(origin + "/api/v1/measurement/settings", async route => {
      if (route.request().method() === "GET") {
        reads++;
        if (reads === 2) return route.fulfill({status:500,json:{error:{code:"unavailable",message:"Retry"}}});
        return route.fulfill({json: reads === 1
          ? {enabled:false,measurement_id:"G-ORIGINAL",version:1,default_article_slot:"present"}
          : {enabled:false,measurement_id:"G-SAVED",version:2,default_article_slot:"present"}});
      }
      writes++;
      assert.equal(route.request().headers()["if-match"], '"1"');
      return route.fulfill({status:409,json:{error:{code:"stale",message:"Changed"}}});
    });
    await page.goto(origin + "/admin/analytics/measurement");
    const id = page.getByLabel("Measurement ID");
    await id.fill("G-UNSAVED");
    await page.getByLabel("Enable Google Analytics").check();
    await page.getByRole("button", {name:"Save changes"}).click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.").waitFor();
    assert.equal(await id.inputValue(),"G-UNSAVED");
    assert.equal(await page.getByLabel("Enable Google Analytics").isChecked(),true);
    assert.equal(reads,1);
    assert.equal(writes,1);
    assert.equal(await page.getByRole("button",{name:"Save changes"}).isDisabled(),true);
    await page.getByRole("button",{name:"Reload settings (Discard changes)"}).click();
    await page.getByText("Could not load the setting.").waitFor();
    assert.equal(await id.inputValue(),"G-UNSAVED");
    assert.equal(await page.getByLabel("Enable Google Analytics").isChecked(),true);
    await page.getByRole("button",{name:"Reload settings (Discard changes)"}).click();
    await page.waitForFunction(() => document.querySelector('input[maxlength="34"]')?.value === "G-SAVED");
    assert.equal(await page.getByLabel("Enable Google Analytics").isChecked(),false);
    assert.equal(reads,3);
  } finally { await browser.close(); }
});
