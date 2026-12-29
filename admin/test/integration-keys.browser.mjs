import assert from "node:assert/strict";
import test from "node:test";
import {mkdir, readFile} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, id, operatorSession, editorSession} from "./analytics-fixture.mjs";

const limits={max_active_per_owner:25,max_active_per_site:1000,max_expiry_days:90,max_retained_per_owner:250,max_retained_per_site:10000};
const keyID=id(60);
const credential=letter=>`ppk1_${keyID}_${letter.repeat(43)}`;
const instant=days=>new Date(Date.now()+days*86400000).toISOString();
const keyFixture=owner=>({id:keyID,owner_id:owner,name:"Editorial service",version:1,status:"active",policy:{capabilities:["content","seo"],locale:"uk",expires_at:instant(7)},created_at:new Date().toISOString(),updated_at:new Date().toISOString()});
async function snapshot(page,name) {
  if (!process.env.PRESSPROUT_KEY_SCREENSHOT_DIR) return;
  await mkdir(process.env.PRESSPROUT_KEY_SCREENSHOT_DIR,{recursive:true});
  await page.screenshot({path:join(process.env.PRESSPROUT_KEY_SCREENSHOT_DIR,name+".png"),fullPage:true});
}

// Menus belong to the whole site. Media also works inside a language, within the limits for pictures.
async function narrowLanguage(form,submit) {
  const menus=form.getByLabel("Manage menus",{exact:true}), media=form.getByLabel("Manage media",{exact:true}), language=form.getByLabel("Language",{exact:true});
  await language.fill("uk");
  await form.getByText("Clear this permission to use a language.").waitFor();
  assert.equal(await form.getByRole("button",{name:submit,exact:true}).isDisabled(),true);
  await menus.uncheck();
  assert.equal(await language.inputValue(),"uk");
  assert.equal(await menus.isDisabled(),true);
  assert.equal(await media.isEnabled(),true);
  await language.fill("");
  assert.equal(await menus.isEnabled(),true);
  await language.fill("uk");
}

test("key owners can narrow language and recover from quota and inactive errors",{timeout:60000},async()=>{
  const {browser,page,errors}=await openDesk();
  const key={...keyFixture(operatorSession.user_id),created_at:instant(-31),policy:{capabilities:["content","media","menus"],expires_at:instant(7)}};
  try {
    await page.route(origin+"/api/v1/session/integration-keys**",route=>{
      if(route.request().method()==="GET")return route.fulfill({json:{available:true,items:[key],limits}});
      const code=route.request().url().endsWith("/rotate")?"inactive":"quota";
      return route.fulfill({status:409,json:{type:"urn:pressprout:problem:integration-key-"+code}});
    });
    await page.goto(origin+"/admin/integration-keys");
    const button=name=>page.getByRole("button",{name,exact:true});
    const form=page.locator("main form");
    await button("Reduce access").click();
    assert.equal(await button("Save reduced access").isDisabled(),true);
    await form.getByText(/30-day MCP window has closed/).waitFor();
    await narrowLanguage(form,"Save reduced access");
    assert.equal(await button("Save reduced access").isEnabled(),true);
    await button("Cancel").click();
    await button("Create key").click();
    await form.getByLabel("Key name",{exact:true}).fill("Service");
    await form.getByLabel("Edit content",{exact:true}).check();
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(instant(60).slice(0,16));
    await form.getByText(/HTTP only/).waitFor();
    await form.getByRole("button",{name:"Create key",exact:true}).click();
    await page.getByText(/Revoke unused keys.*history to expire/).waitFor();
    await button("Cancel").click();
    await button("Rotate secret").click();
    await button("Confirm rotation").click();
    await page.getByText(/inactive.*create a replacement/).waitFor();
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("owner key controls preserve consent, exact CAS, one-time secrets and uncertain outcomes", {timeout:120000}, async () => {
  const {browser,page,errors}=await openDesk({viewport:{width:1440,height:1000}});
  let key, conflict=true, readFailure=false, loseRotation=false;
  const writes=[];
  try {
    await page.route(origin+"/api/v1/session/integration-keys**",async route=>{
      const request=route.request(), path=new URL(request.url()).pathname;
      if(request.method()==="GET") return route.fulfill({status:readFailure?503:200,json:readFailure?{title:"Unavailable"}:{available:true,items:key?[key]:[],limits}});
      const body=request.postDataJSON();
      writes.push({method:request.method(),path,tag:request.headers()["if-match"],body});
      if(request.method()==="POST" && path.endsWith("integration-keys")) {
        assert.deepEqual(body.capabilities,["content","seo"]); assert.equal(body.locale,"uk");
        key={...keyFixture(operatorSession.user_id),name:body.name,policy:{capabilities:body.capabilities,locale:body.locale,expires_at:body.expires_at}};
        return route.fulfill({json:{key,credential:credential("A")}});
      }
      assert.equal(request.headers()["if-match"],`"${key.version}"`);
      if(path.endsWith("/policy")) {
        if(conflict) return route.fulfill({status:412,json:{title:"Changed"}});
        assert.deepEqual(body.capabilities,["seo"]); assert.equal(body.locale,"uk"); assert.equal(body.expires_at,key.policy.expires_at);
        key={...key,version:key.version+1,policy:body};return route.fulfill({json:{key}});
      }
      if(path.endsWith("/rotate")) {
        key={...key,version:key.version+1};
        return route.fulfill({status:loseRotation?503:200,json:loseRotation?{title:"Unavailable"}:{key,credential:credential("B")}});
      }
      if(request.method()==="DELETE") {key={...key,version:key.version+1,status:"revoked",revoked_at:new Date().toISOString()};return route.fulfill({json:{key}});}
      throw new Error("Unexpected key operation");
    });
    await page.goto(origin+"/admin/integration-keys");
    await page.getByRole("button",{name:"Create key",exact:true}).click();
    const form=page.locator("main form");
    await form.getByLabel("Key name",{exact:true}).fill("Editorial service");
    await form.getByLabel("Edit content",{exact:true}).check();
    await form.getByLabel("Manage menus",{exact:true}).check();
    await narrowLanguage(form,"Create key");
    await form.getByLabel("Edit SEO",{exact:true}).check();
    await form.getByLabel("Language",{exact:true}).fill("uk");
    const local=await page.evaluate(()=>{const d=new Date(Date.now()+7*86400000);d.setSeconds(0,0);const p=n=>String(n).padStart(2,"0");return `${d.getFullYear()}-${p(d.getMonth()+1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;});
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(local);
    await snapshot(page,"integration-key-create-desktop");
    await form.getByRole("button",{name:"Create key",exact:true}).focus(); await page.keyboard.press("Enter");
    await page.getByLabel("Key secret",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Key secret",{exact:true}).inputValue(),credential("A"));
    assert.equal(await page.evaluate(()=>JSON.stringify({...localStorage,...sessionStorage}).includes("ppk1_")),false);
    await page.evaluate(()=>Object.defineProperty(navigator,"clipboard",{configurable:true,value:{writeText:async()=>{}}}));
    await page.getByRole("button",{name:"Copy secret",exact:true}).click(); await page.getByText("Copied",{exact:true}).waitFor();
    await page.getByRole("button",{name:"I have saved the secret",exact:true}).click();
    assert.equal(await page.getByLabel("Key secret",{exact:true}).count(),0);
    await page.getByRole("button",{name:"Reduce access",exact:true}).click();
    await form.getByLabel("Edit content",{exact:true}).uncheck();
    assert.equal(await form.getByLabel("Language",{exact:true}).isDisabled(),true);
    assert.equal(await form.getByLabel("Publish",{exact:true}).isDisabled(),true);
    await form.getByRole("button",{name:"Save reduced access",exact:true}).click();
    await page.getByText("This key changed. Reload the keys and review its current permissions before trying again.",{exact:true}).waitFor();
    assert.equal(await form.getByLabel("Edit content",{exact:true}).isChecked(),false);
    assert.equal(await form.getByRole("button",{name:"Save reduced access",exact:true}).isDisabled(),true);
    readFailure=true;
    await page.getByRole("button",{name:"Reload keys and discard edits",exact:true}).click();
    await page.getByText("Could not load keys.",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Create key",exact:true}).isDisabled(),true);
    readFailure=false;conflict=false;
    await page.getByRole("button",{name:"Reload keys",exact:true}).click();
    await page.getByRole("button",{name:"Reduce access",exact:true}).click();
    await form.getByLabel("Edit content",{exact:true}).uncheck();
    await form.getByRole("button",{name:"Save reduced access",exact:true}).click();
    await page.getByText("Key updated.",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Rotate secret",exact:true}).click();
    await page.getByRole("button",{name:"Confirm rotation",exact:true}).click();
    await page.getByLabel("Key secret",{exact:true}).waitFor();
    assert.equal(await page.getByLabel("Key secret",{exact:true}).inputValue(),credential("B"));
    await page.getByRole("button",{name:"I have saved the secret",exact:true}).click();
    loseRotation=true;
    await page.getByRole("button",{name:"Rotate secret",exact:true}).click();
    await page.getByRole("button",{name:"Confirm rotation",exact:true}).click();
    await page.getByText("The request may have completed. Reload keys before acting again. If a secret was lost, revoke or rotate its key.",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Confirm rotation",exact:true}).isDisabled(),true);
    await page.getByRole("button",{name:"Reload keys and discard edits",exact:true}).click();
    await page.getByRole("button",{name:"Revoke key",exact:true}).click();
    await page.getByRole("button",{name:"Confirm revocation",exact:true}).click();
    await page.getByText("Revoked",{exact:true}).waitFor();
    assert.equal(writes.filter(x=>x.path.endsWith("/rotate")).length,2);
    assert.equal(await page.getByRole("button",{name:"Revoke key",exact:true}).count(),0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("operator view is revoke-only and unavailable transport leaves inspection usable",{timeout:60000},async()=>{
  const {browser,page,errors}=await openDesk({viewport:{width:390,height:844}});
  let key=keyFixture(id(77));
  try {
    await page.route(origin+"/api/v1/users/*/integration-keys**",async route=>{
      if(route.request().method()==="GET")return route.fulfill({json:{available:false,unavailable_reason:"https_required",items:[key],limits}});
      assert.equal(route.request().method(),"DELETE");assert.equal(route.request().headers()["if-match"],'"1"');
      key={...key,version:2,status:"revoked",revoked_at:new Date().toISOString()};return route.fulfill({json:{key}});
    });
    await page.goto(origin+"/admin/user-integration-keys/"+id(77));
    await page.getByRole("button",{name:"Revoke key",exact:true}).waitFor();
    for(const name of ["Create key","Rotate secret","Reduce access"])assert.equal(await page.getByRole("button",{name,exact:true}).count(),0);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
    await snapshot(page,"integration-key-operator-mobile");
    await page.getByRole("button",{name:"Revoke key",exact:true}).click();await page.getByRole("button",{name:"Confirm revocation",exact:true}).click();await page.getByText("Revoked",{exact:true}).waitFor();
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});


test("Arabic key controls retain RTL layout and keyboard access on mobile",{timeout:60000},async()=>{
  const {browser,page,errors}=await openDesk({session:editorSession,viewport:{width:390,height:844}});
  const locales=JSON.parse(await readFile(new URL("../src/locales/ar.json",import.meta.url),"utf8"));
  const catalog=locales["features/integration-keys/messages"], users=locales["features/users/users-messages"];
  try {
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.route(origin+"/api/v1/session/integration-keys**",route=>route.fulfill({json:{available:true,items:[],limits}}));
    await page.goto(origin+"/admin/integration-keys");
    await page.getByRole("heading",{name:catalog["Integration keys"],exact:true,level:1}).waitFor();
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    await page.getByRole("button",{name:catalog["Create key"],exact:true}).focus();await page.keyboard.press("Enter");
    const form=page.locator("main form");
    await form.getByLabel(catalog["Key name"],{exact:true}).fill("خدمة التحرير");
    assert.equal(await form.getByLabel(users["Edit content"],{exact:true}).isDisabled(),false);
    assert.equal(await form.getByLabel(users["Manage settings"],{exact:true}).isDisabled(),true);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
    await snapshot(page,"integration-key-create-arabic-mobile");
    await form.getByRole("button",{name:catalog["Cancel"],exact:true}).focus();await page.keyboard.press("Enter");
    assert.equal(await form.count(),0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("language correction preserves the form and same-name confirmations identify their row", {timeout:90000}, async()=>{
  const {browser,page,errors}=await openDesk();
  const keys=[keyFixture(operatorSession.user_id), {...keyFixture(operatorSession.user_id),id:id(88),created_at:instant(-2)}];
  try {
    let submitted;
    await page.route(origin+"/api/v1/session/integration-keys**",route=>{
      if(route.request().method()==="GET") return route.fulfill({json:{available:true,items:keys,limits}});
      submitted=route.request().postDataJSON();
      return route.fulfill({status:409,json:{type:"urn:pressprout:problem:integration-key-quota"}});
    });
    await page.goto(origin+"/admin/integration-keys");
    const button=name=>page.getByRole("button",{name,exact:true});
    for(const [index,action] of ["Rotate secret","Revoke key"].entries()){
      const row=button(action).nth(index);
      await row.press("Enter");
      const group=page.locator('[aria-labelledby="ps-key-target"]');
      await group.waitFor();
      assert.equal(await group.evaluate(el=>el===document.activeElement),true);
      assert.equal(await group.locator("code").textContent(),keys[index].id);
      assert.equal(await group.locator("time").getAttribute("datetime"),keys[index].created_at);
      await button("Cancel").press("Enter");
      await page.waitForFunction(el=>el===document.activeElement,await row.elementHandle());
    }
    await button("Create key").click();
    const form=page.locator("main form");
    await form.getByLabel("Key name",{exact:true}).fill("Service");
    await form.getByLabel("Edit content",{exact:true}).check();
    await form.getByLabel("Expiry (your time zone)",{exact:true}).fill(instant(7).slice(0,16));
    await form.getByLabel("Language",{exact:true}).fill("en-us");
    const submit=form.getByRole("button",{name:"Create key",exact:true});
    assert.equal(await submit.isDisabled(),true);
    await button("Use en-US").click();
    await submit.click();
    await page.getByText(/Revoke unused keys.*history to expire/).waitFor();
    assert.equal(submitted.locale,"en-US");
    assert.equal(submitted.name,"Service");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
