import assert from "node:assert/strict";
import test from "node:test";
import {openDesk, origin, operatorSession} from "./analytics-fixture.mjs";

test("Google dashboard keeps test addresses temporary and disconnects without removing tags", {timeout: 90_000}, async () => {
  const {page, browser, errors} = await openDesk();
  try {
    const target = operatorSession.public_origin + "/home";
    const article = operatorSession.public_origin + "/article";
    const calls = [];
    let releaseRefresh;
    let failSeven = true;
    let connected = true;
    let failed = true;
    const config = {pagespeed_url: target, oauth_client_id: "example"};
    await page.route("**/api/v1/measurement/settings", route => {
      calls.push(route.request().method() + " measurement");
      return route.fulfill({json: {enabled: true, measurement_id: "G-TEST123", version: 1}});
    });
    await page.route("**/api/v1/analytics/integrations/google**", async route => {
      const req = route.request();
      if (req.method() === "DELETE") {
        calls.push("disconnect");
        connected = false;
        return route.fulfill({status: 204});
      }
      if (req.method() === "PUT") {
        calls.push(req.postDataJSON().config);
        failed = false;
        return route.fulfill({json: {}});
      }
      if (req.method() === "POST") {
        calls.push(req.postDataJSON());
        return route.fulfill({json: {url: article, mobile: {error: "Article tested"}}});
      }
      const query = new URL(req.url()).searchParams;
      const days = Number(query.get("days"));
      if (days === 28 && query.get("refresh") === "1") await new Promise(resolve => { releaseRefresh = resolve; });
      if (days === 7 && failSeven) {
        failSeven = false;
        return route.fulfill({status:503, json:{detail:"Try again later."}});
      }
      return route.fulfill({json: {
        days, connection: {connected, config: connected ? config : {}, version: connected ? 1 : 0,
          has_secrets: {oauth_client_secret: connected}, linked_services: [{id: "ga4", name: "Site tag", enabled: true}]},
        auth_failed: failed, first_party: {referred_views: 17, consent_total: 0, consent_accepted: 0},
      }});
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const tab = name => page.getByRole("tab", {name, exact: true}).click();
    await page.goto(origin + "/admin/analytics/google");
    await page.getByText("Connected with errors", {exact: true}).waitFor();
    await button("Reconnect Google").click();
    await button("Sign in with Google").waitFor();
    await tab("Speed");
    const address = page.getByLabel("Address to test");
    assert.equal(await address.inputValue(), target);
    await address.fill(article);
    await button("Run PageSpeed test").click();
    await page.getByText("Article tested").waitFor();
    await tab("Connected services");
    await page.getByPlaceholder("412345678").fill("123456");
    const refresh = page.waitForRequest(req => req.url().includes("days=28&refresh=1"));
    await button("Refresh data").click();
    await refresh;
    await page.getByLabel("Date range").selectOption("7");
    await page.getByText("Showing the previous report for 28 days.").waitFor();
    await button("Retry").click();
    await button("Refresh data").waitFor();
    await page.getByText("Showing the previous report for 28 days.").waitFor({state:"hidden"});
    releaseRefresh();
    assert.equal(await page.getByPlaceholder("412345678").inputValue(), "123456");
    await button("Save connection").click();
    await page.getByText("Connected", {exact: true}).waitFor();
    assert.deepEqual(calls[1], {url: article});
    assert.equal(calls[2].ga4_property_id, "123456");
    assert.ok(!("pagespeed_url" in calls[2]));
    await page.reload();
    await page.getByText("Connected", {exact: true}).waitFor();
    await tab("Speed");
    assert.equal(await address.inputValue(), target);
    await tab("Connected services");
    page.once("dialog", dialog => dialog.dismiss());
    await button("Disconnect Google").click();
    assert.ok(!calls.includes("disconnect"));
    page.once("dialog", dialog => dialog.accept());
    await button("Disconnect Google").click();
    await page.getByText("Not connected", {exact: true}).waitFor();
    await page.getByText("Site tag").waitFor();
    assert.equal(await page.getByPlaceholder("xxxx.apps.googleusercontent.com").inputValue(), "");
    assert.equal(calls.filter(item => item === "disconnect").length, 1);
    assert.ok(!calls.includes("PUT measurement"));
    await tab("Key metrics");
    await button("Connected services").waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
