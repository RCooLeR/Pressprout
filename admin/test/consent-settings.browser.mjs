import assert from "node:assert/strict";
import test from "node:test";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, editorSession} from "./analytics-fixture.mjs";

function setting(version=1) {
  const notices={en:{title:"Choose your privacy",description:"Allow optional services?",privacy_url:"/privacy"},uk:{title:"Ваша приватність",description:"Оберіть необов'язкові сервіси.",privacy_url:"/privacy"}};
  const ga4={id:"ga4",name:"Google Analytics",description:"Audience measurement",provider:"Google",category:"analytics",kind:"ga4",measurement_id:"G-EXAMPLE",policy_url:"https://example.com/privacy",storage:[]};
  return {enabled:true,notices,choice_ttl_days:180,receipt_retention_days:365,services:[],version,default_article_slot:"present",
    policy:{schema_version:1,site:"example",epoch:"epoch",version,expires_after_days:180,retention_days:365,notices,services:[ga4]}};
}

test("consent settings save localized notices while preview stays isolated", {timeout:60000}, async () => {
  const {browser,page,errors}=await openDesk();
  let value=setting(), writes=0, providers=0;
  try {
    await page.route("https://**", async route=>{providers++; await route.abort();});
    await page.route(origin+"/api/v1/consent/policies", route=>route.fulfill({json:{policies:[value.policy]}}));
    await page.route(origin+"/api/v1/consent/receipts", route=>route.fulfill({json:{receipts:[]}}));
    await page.route(origin+"/api/v1/consent/settings", async route=>{
      if(route.request().method()==="GET") return route.fulfill({json:value});
      writes++;
      assert.equal(route.request().headers()["if-match"],'"1"');
      const incoming=route.request().postDataJSON();
      assert.equal(incoming.notices.uk.title,"Оновлена приватність");
      assert.deepEqual(incoming.services,[]);
      value={...value,...incoming,version:2};
      value.policy={...value.policy,notices:incoming.notices,version:2};
      return route.fulfill({json:value});
    });
    await page.goto(origin+"/admin/analytics/consent");
    await page.getByLabel("Notice language").selectOption("uk");
    await page.getByLabel("Notice title",{exact:true}).fill("Оновлена приватність");
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.equal(writes,1);
    await page.getByRole("button",{name:"Accept all",exact:true}).click();
    await page.waitForTimeout(100);
    assert.equal(providers,0);
    assert.equal(await page.evaluate(()=>localStorage.getItem("rcooler.consent.v1.preview")),null);
    assert.deepEqual(errors,[]);
    if(process.env.PRESSPROUT_TEST_ARTIFACT_DIR) {
      await mkdir(process.env.PRESSPROUT_TEST_ARTIFACT_DIR,{recursive:true});
      await page.screenshot({path:join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR,"consent-desk-desktop.png"),fullPage:true});
      await page.setViewportSize({width:390,height:844});
      await page.screenshot({path:join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR,"consent-desk-mobile.png"),fullPage:true});
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
    }
  } finally {await browser.close();}
});

test("consent conflict preserves unsaved edits until explicit reload", {timeout:60000}, async ()=>{
  const {browser,page}=await openDesk();
  let reads=0;
  try {
    await page.route(origin+"/api/v1/consent/policies",route=>route.fulfill({json:{policies:[]}}));
    await page.route(origin+"/api/v1/consent/receipts",route=>route.fulfill({json:{receipts:[]}}));
    await page.route(origin+"/api/v1/consent/settings",async route=>{
      if(route.request().method()==="GET") {reads++; return route.fulfill({json:setting(reads)});}
      return route.fulfill({status:409,json:{error:{code:"stale",message:"Changed"}}});
    });
    await page.goto(origin+"/admin/analytics/consent");
    await page.getByLabel("Notice title",{exact:true}).fill("Unsaved notice");
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Notice title",{exact:true}).inputValue(),"Unsaved notice");
    assert.equal(await page.getByRole("button",{name:"Save changes",exact:true}).isDisabled(),true);
    assert.equal(reads,1);
    await page.getByRole("button",{name:"Reload settings",exact:true}).click();
    await page.waitForFunction(()=>document.querySelector('input[maxlength="120"]')?.value==="Choose your privacy");
    assert.equal(reads,2);
  } finally {await browser.close();}
});

test("editors cannot open consent administration", {timeout:60000}, async ()=>{
  const {browser,page,requests}=await openDesk({session:editorSession});
  try {
    await page.goto(origin+"/admin/analytics/consent");
    await page.locator("main").waitFor();
    assert.equal(await page.getByLabel("Enable consent controls",{exact:true}).count(),0);
    assert.equal(requests.some(value=>value.includes("/api/v1/consent/")),false);
  } finally {await browser.close();}
});

test("consent regional settings and preview preserve operator scope without network", {timeout:60000}, async () => {
  const {browser,page,errors}=await openDesk();
  let value=setting(), submitted, providers=0;
  value.regional={rules_version:"2026-12-03",applicable_profiles:[]};
  value.policy.regional=value.regional;
  try {
    await page.route("https://**", async route=>{providers++;await route.abort();});
    await page.route(origin+"/api/v1/consent/policies",route=>route.fulfill({json:{policies:[]}}));
    await page.route(origin+"/api/v1/consent/receipts",route=>route.fulfill({json:{receipts:[]}}));
    await page.route(origin+"/api/v1/consent/settings",async route=>{
      if(route.request().method()==="GET") return route.fulfill({json:value});
      submitted=route.request().postDataJSON();
      value={...value,...submitted,version:2};
      value.policy={...value.policy,regional:submitted.regional,version:2};
      return route.fulfill({json:value});
    });
    await page.goto(origin+"/admin/analytics/consent");
    await page.getByLabel("Region profile",{exact:true}).selectOption("us-ca");
    await page.getByLabel("Additional applicable profile",{exact:true}).check();
    await page.getByRole("button",{name:"Add regional notice",exact:true}).click();
    await page.getByLabel("Regional notice title",{exact:true}).fill("California privacy choices");
    await page.getByLabel("Privacy rights request URL",{exact:true}).fill("/privacy/requests");
    await page.getByLabel("Privacy rights appeal URL",{exact:true}).fill("/privacy/appeal");
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(submitted.regional.applicable_profiles,["us-ca"]);
    assert.equal(submitted.regional.notices["us-ca"].en.title,"California privacy choices");
    assert.equal(submitted.regional.rights.en.request_url,"/privacy/requests");
    await page.getByLabel("Preview profile",{exact:true}).selectOption("us-ca");
    await page.getByLabel("Preview country code",{exact:true}).fill("US");
    await page.getByLabel("Preview Global Privacy Control",{exact:true}).check();
    await page.getByRole("heading",{name:"California privacy choices",exact:true}).waitFor();
    await page.getByRole("button",{name:"Privacy preferences",exact:true}).click();
    assert.equal(await page.getByRole("dialog").getByRole("checkbox",{name:"Do not sell my personal information",exact:true}).isDisabled(),true);
    assert.equal(providers,0);
    assert.equal(await page.evaluate(()=>localStorage.getItem("rcooler.consent.privacy.v1.preview")),null);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("vendor tag options load from saved settings and save with the services", {timeout:60000}, async () => {
  const {browser,page,errors}=await openDesk();
  let value=setting(), submitted, providers=0;
  const gtm={id:"tag-manager",name:"Google Tag Manager",description:"Site tags",provider:"Google",category:"analytics",kind:"gtm",tag_id:"GTM-ABC123",policy_url:"https://example.com/privacy",storage:[]};
  value.services=[gtm];
  value.vendors={mode:"basic",google:{ga4_delivery:"direct"}};
  value.policy={...value.policy,services:[gtm,...value.policy.services],vendors:value.vendors};
  try {
    await page.route("https://**", async route=>{providers++; await route.abort();});
    await page.route(origin+"/api/v1/consent/policies", route=>route.fulfill({json:{policies:[value.policy]}}));
    await page.route(origin+"/api/v1/consent/receipts", route=>route.fulfill({json:{receipts:[]}}));
    await page.route(origin+"/api/v1/consent/settings", async route=>{
      if(route.request().method()==="GET") return route.fulfill({json:value});
      submitted=route.request().postDataJSON();
      value={...value,...submitted,version:2};
      return route.fulfill({json:value});
    });
    await page.goto(origin+"/admin/analytics/consent");
    const delivery=page.getByLabel("GA4 delivery beside Tag Manager",{exact:true});
    await delivery.waitFor();
    assert.equal(await delivery.inputValue(),"direct");
    assert.equal(await page.getByRole("button",{name:"Save changes",exact:true}).isDisabled(),true);
    await delivery.selectOption("gtm");
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(submitted.vendors,{mode:"basic",google:{ga4_delivery:"gtm"}});
    assert.equal(submitted.services[0].tag_id,"GTM-ABC123");
    assert.equal(providers,0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
