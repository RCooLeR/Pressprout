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
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Notice language").selectOption("uk");
    await page.getByLabel("Notice title",{exact:true}).fill("Оновлена приватність");
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.equal(writes,1);
    await page.getByText("Live Preview",{exact:true}).click();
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
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Notice title",{exact:true}).fill("Unsaved notice");
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Notice title",{exact:true}).inputValue(),"Unsaved notice");
    assert.equal(await page.getByRole("button",{name:"Save changes",exact:true}).first().isDisabled(),true);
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
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Region profile",{exact:true}).selectOption("us-ca");
    await page.getByLabel("Additional applicable profile",{exact:true}).check();
    await page.getByRole("button",{name:"Add regional notice",exact:true}).click();
    await page.getByLabel("Regional notice title",{exact:true}).fill("California privacy choices");
    await page.getByLabel("Privacy rights request URL",{exact:true}).fill("/privacy/requests");
    await page.getByLabel("Privacy rights appeal URL",{exact:true}).fill("/privacy/appeal");
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(submitted.regional.applicable_profiles,["us-ca"]);
    assert.equal(submitted.regional.notices["us-ca"].en.title,"California privacy choices");
    const rights = submitted.regional.profile_rights["us-ca"].en;
    assert.equal(rights.request_url,"/privacy/requests");
    assert.equal(rights.appeal_url,"/privacy/appeal");
    assert.equal(submitted.regional.rights,undefined);
    await page.getByText("Live Preview",{exact:true}).click();
    await page.getByLabel("Preview profile",{exact:true}).selectOption("us-ca");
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
    await page.locator(".ps-consent-advanced summary").click();
    const delivery=page.getByLabel("GA4 delivery beside Tag Manager",{exact:true});
    await delivery.waitFor();
    assert.equal(await delivery.inputValue(),"direct");
    assert.equal(await page.getByRole("button",{name:"Save changes",exact:true}).first().isDisabled(),true);
    await delivery.selectOption("gtm");
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(submitted.vendors,{mode:"basic",google:{ga4_delivery:"gtm"}});
    assert.equal(submitted.services[0].tag_id,"GTM-ABC123");
    assert.equal(providers,0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

async function consentDesk() {
  const desk = await openDesk();
  const {page} = desk;
  const value = setting();
  const writes = [];
  await page.route(origin + "/api/v1/analytics/integrations", route => route.fulfill({json:{providers:[]}}));
  await page.route(origin + "/api/v1/consent/settings", route => {
    if (route.request().method() === "PUT") {
      writes.push(route.request().postDataJSON());
      Object.assign(value, writes.at(-1), {version:value.version+1});
    }
    return route.fulfill({json:value});
  });
  return {...desk, value, writes};
}

test("operators can declare announcement analytics beside an unrelated custom service", {timeout:60000}, async () => {
  const {page,browser,writes,value} = await consentDesk();
  try {
    value.services.push({id:"other",kind:"custom",category:"analytics",provider:"Other",name:"Other",description:"Other",policy_url:"/privacy",storage:[]});
    await page.goto(origin + "/admin/analytics/consent");
    await page.locator(".ps-consent-add-card").click();
    await page.locator(".ps-consent-pick").filter({hasText:"Announcement analytics"}).click();
    await page.getByText("Add to site",{exact:true}).click();
    const card = page.locator(".ps-consent-card").filter({hasText:"Announcement analytics"});
    await card.getByText("Paused",{exact:true}).waitFor();
    await card.getByRole("button",{name:"Banner texts, regions & advanced policy"}).click();
    await page.getByLabel("Data uses reviewed",{exact:true}).last().check();
    await page.getByLabel("Sensitive data",{exact:true}).last().uncheck();
    await card.getByText("Enabled",{exact:true}).waitFor();
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    const service = writes[0].services[1];
    assert.equal(service.kind,"custom");
    assert.equal(service.category,"analytics");
    assert.equal(service.id,"announcement-analytics");
    assert.equal(service.policy_url,"/privacy");
    assert.deepEqual(service.storage,[{name:"pressprout-announcements",type:"localStorage"}]);
  } finally { await browser.close(); }
});

test("consent duration survives a save and reload", {timeout:60000}, async () => {
  const {page,browser,writes} = await consentDesk();
  try {
    await page.goto(origin + "/admin/analytics/consent");
    const option = page.getByLabel("Remember choices until changed or the policy is replaced");
    await page.locator(".ps-consent-advanced summary").click();
    await option.check();
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.equal(writes[0].remember_until_change,true);
    await page.reload();
    await page.locator(".ps-consent-advanced summary").click();
    assert.equal(await option.isChecked(),true);
  } finally {await browser.close();}
});

test("regional exclusions follow renamed services and clear on removal", {timeout:60000}, async () => {
  const {page,browser,value,writes} = await consentDesk();
  try {
    value.services = [{id:"video",kind:"youtube",name:"Training video",provider:"Example",category:"marketing",
      description:"Watch a video",policy_url:"https://example.com/privacy",storage:[]}];
    value.regional = {rules_version:"2026-12-16",applicable_profiles:[],blocked_services:{"us-ca":["video"]}};
    await page.goto(origin + "/admin/analytics/consent");
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Service ID",{exact:true}).fill("training");
    const save = page.getByRole("button",{name:"Save changes",exact:true}).first();
    await save.click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(writes[0].regional.blocked_services,{"us-ca":["training"]});
    await page.locator(".ps-consent-card").filter({hasText:"Training video"}).getByRole("button",{name:"Remove"}).click();
    await save.click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(writes[1].regional.blocked_services,{});
  } finally {await browser.close();}
});

test("consent presets keep existing service identifiers and distinguish tag loading from embeds", {timeout:90000}, async () => {
  const {page,browser,value,writes} = await consentDesk();
  try {
    const custom = {id:"clarity",kind:"script",name:"Original counter",provider:"Original",category:"analytics",description:"Original description",policy_url:"https://example.com/privacy",storage:[]};
    value.services = [custom];
    value.vendors = {mode:"basic",google:{ga4_delivery:"direct"}};
    await page.route(origin + "/api/v1/measurement/settings", route => route.fulfill({json:{enabled:true,measurement_id:"G-EXAMPLE",version:1}}));
    await page.goto(origin + "/admin/analytics/consent");
    const card = name => page.locator(".ps-consent-card").filter({hasText:name});
    await card("Google Analytics 4").getByText("Loads only after consent").waitFor();
    for (const name of ["Microsoft Clarity","YouTube"]) {
      await page.locator(".ps-consent-add-card").click();
      await page.locator(".ps-consent-pick").filter({hasText:name}).click();
      if (name === "Microsoft Clarity") await page.getByPlaceholder("k2m9x7q1ab").fill("abc123");
      await page.getByText("Add to site",{exact:true}).click();
    }
    await card("YouTube").getByRole("button",{name:"Banner texts, regions & advanced policy"}).click();
    await page.getByLabel("Loading mode",{exact:true}).selectOption("advanced");
    await card("Google Analytics 4").getByText("Can load before a choice").waitFor();
    await card("YouTube").getByText("Paused",{exact:true}).waitFor();
    await page.getByLabel("Data uses reviewed",{exact:true}).last().check();
    await card("YouTube").getByText("Paused",{exact:true}).waitFor();
    await page.getByLabel("Sensitive data",{exact:true}).last().uncheck();
    await card("YouTube").getByText("Placeholder until consent").waitFor();
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual(writes[0].services[0],custom);
    assert.equal(writes[0].services[1].id,"clarity-2");
    assert.equal(writes[0].services[2].processing.sensitive_data,false);
    assert.notEqual(writes[0].services[1].description,custom.description);
    await page.reload();
    await card("Original counter").waitFor();
    await card("Microsoft Clarity").waitFor();
  } finally {await browser.close();}
});

test("consent desk preserves pending services and copy through search and GA saves", async () => {
  const {page,browser,value,writes} = await consentDesk();
  try {
    await page.route(origin + "/api/v1/measurement/settings", route => {
      if (route.request().method() === "PUT") {
        value.policy.version++;
        value.policy.services[0].measurement_id = "G-NEW";
      }
      return route.fulfill({json:{enabled:true,measurement_id:value.policy.services[0].measurement_id,version:value.policy.version}});
    });
    await page.route(origin + "/api/v1/analytics/integrations/google", route =>
      route.fulfill({json:{...route.request().postDataJSON(),provider:"google",version:1,has_secrets:{}}}));
    await page.goto(origin + "/admin/analytics/consent");
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Notice title",{exact:true}).fill("Keep these edits");
    await page.locator(".ps-consent-add-card").click();
    await page.locator(".ps-consent-pick").filter({hasText:"YouTube"}).click();
    await page.getByText("Add to site",{exact:true}).click();
    await page.locator(".ps-consent-add-card").click();
    await page.locator(".ps-consent-pick").filter({hasText:"Google Search Console"}).click();
    await page.getByLabel("Site URL",{exact:true}).fill("https://public.example/");
    await page.getByText("Save integration",{exact:true}).click();
    await page.getByText("Integration saved.",{exact:true}).waitFor();
    await page.locator(".ps-consent-card").filter({hasText:"Google Analytics 4"}).getByText("Configure").click();
    await page.getByPlaceholder("G-XXXXXXXXXX").fill("G-NEW");
    await page.getByText("Save Google Analytics",{exact:true}).click();
    await page.locator(".ps-consent-tile").getByText("v2").waitFor();
    await page.getByText("Live Preview",{exact:true}).click();
    await page.getByText("Keep these edits",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Save changes",exact:true}).click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.equal(writes[0].notices.en.title,"Keep these edits");
    assert.equal(writes[0].services[0].kind,"youtube");
  } finally {await browser.close();}
});

test("consent desk retries only the failed module switch", async () => {
  const {page,browser,writes} = await consentDesk();
  let active = true, attempts = 0, reads = 0;
  try {
    await page.route(origin + "/api/v1/site/modules", route => {
      reads++;
      return route.fulfill({json:{modules:[{id:"consent",on:active}]}});
    });
    await page.route(origin + "/api/v1/site/modules/consent", route => {
      assert.deepEqual(route.request().postDataJSON(),{on:false});
      if (++attempts === 1) return route.fulfill({status:409,json:{title:"Failed"}});
      active = false;
      return route.fulfill({json:{modules:[{id:"consent",on:false}]}});
    });
    await page.goto(origin + "/admin/analytics/consent");
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Enable consent controls",{exact:true}).uncheck();
    await page.getByRole("button",{name:"Save changes",exact:true}).first().click();
    await page.getByText("Settings saved. Consent controls are still active.",{exact:true}).waitFor();
    assert.equal(await page.getByText("Settings saved.",{exact:true}).count(),0);
    await page.getByText("Retry disabling consent").click();
    await page.getByText("Settings saved.",{exact:true}).waitFor();
    assert.deepEqual([writes.length,reads,attempts,active],[1,1,2,false]);
  } finally {await browser.close();}
});

for (const first of ["policies","receipts"]) test("consent desk isolates failures and pages with " + first + " first", async () => {
  const {page,browser,value} = await consentDesk();
  let fail = false;
  try {
    for (const name of ["policies","receipts"]) {
      await page.route(origin + "/api/v1/consent/" + name + "**", async route => {
        if (name !== first) await new Promise(resolve => setTimeout(resolve,100));
        if (name === "receipts" && fail) return route.fulfill({status:500,json:{title:"Failed"}});
        const next = new URL(route.request().url()).searchParams.get("cursor");
        const receipt = {receipt_id:"a",policy_version:9,received_at:new Date().toISOString(),choices:{analytics:true},locale:"en"};
        return route.fulfill({json:{[name]:next ? [] : [name==="policies" ? value.policy : receipt],next_cursor:next ? undefined : "older"}});
      });
    }
    await page.goto(origin + "/admin/analytics/consent#consent-log");
    const receipts = page.getByRole("region",{name:"Consent history"});
    const policies = page.getByRole("region",{name:"Policy history"});
    await receipts.getByText("v9").waitFor();
    await policies.getByText("Next page").click();
    await policies.getByText("No policy history yet.").waitFor();
    fail = true;
    await page.getByText("Services & Banner Setup",{exact:true}).click();
    await page.getByText("Consent Log",{exact:true}).click();
    await receipts.getByText("Retry").waitFor();
    await policies.getByText("Next page").waitFor();
    assert.equal(await receipts.getByText(/v9|No consent records yet/).count(),0);
    fail = false;
    await receipts.getByText("Retry").click();
    await receipts.getByText("Next page").click();
    await receipts.getByText("No consent records yet.").waitFor();
    await receipts.getByText("Previous page").click();
    await receipts.getByText("v9").waitFor();
  } finally {await browser.close();}
});

test("consent receipt opens its localized policy across epochs", async () => {
  const {page,browser,value} = await consentDesk();
  try {
    await page.route(origin+"/api/v1/consent/receipts",route=>route.fulfill({json:{receipts:[{receipt_id:"receipt-id",epoch:"earlier",policy_version:1,received_at:new Date().toISOString(),choices:{},locale:"en"}]}}));
    await page.route(origin+"/api/v1/consent/policies**",route=>{
      const older = route.request().url().includes("cursor=older");
      const previous = {...value.policy,epoch:"earlier",notices:{en:{...value.notices.en,title:"Original choice"}}};
      return route.fulfill({json:{policies:[older ? previous : value.policy],next_cursor:older ? undefined : "older"}});
    });
    await page.goto(origin + "/admin/analytics/consent#consent-log");
    const receipts = page.getByRole("region",{name:"Consent history"});
    await receipts.getByText("receipt-id").waitFor();
    await receipts.getByText("View policy").click();
    await receipts.getByText("Original choice",{exact:true}).waitFor();
  } finally {await browser.close();}
});

test("consent desk flags concurrent settings changes after GA save", async () => {
  const {page,browser,value} = await consentDesk();
  try {
    await page.route(origin + "/api/v1/measurement/settings", route => {
      if (route.request().method() === "PUT") value.version++;
      return route.fulfill({json:{enabled:true,measurement_id:"G-TEST",version:value.version}});
    });
    await page.goto(origin + "/admin/analytics/consent");
    await page.locator(".ps-consent-advanced summary").click();
    await page.getByLabel("Notice title",{exact:true}).fill("Keep this title");
    await page.locator(".ps-consent-card").filter({hasText:"Google Analytics 4"}).getByText("Configure").click();
    await page.getByPlaceholder("G-XXXXXXXXXX").fill("G-NEW");
    await page.getByText("Save Google Analytics",{exact:true}).click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.").waitFor();
    assert.equal(await page.getByLabel("Notice title",{exact:true}).inputValue(),"Keep this title");
    assert.equal(await page.getByRole("button",{name:"Save changes",exact:true}).first().isDisabled(),true);
  } finally {await browser.close();}
});
