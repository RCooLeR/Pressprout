import assert from "node:assert/strict";
import test from "node:test";
import {mkdir, readFile} from "node:fs/promises";
import {join} from "node:path";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";

const locales=["en",...JSON.parse(await readFile(new URL("../src/desk-locales.json",import.meta.url),"utf8")).filter(tag=>tag!=="en")];
const type={type_id:id(301),namespace:"core",key:"post",label:"Post",fields:[]};
const edition=locale=>({content_id:id(400+locales.indexOf(locale)),type_id:type.type_id,locale,title:`Article ${locale}`,slug:`article-${locale}`,
  body:[],values:[],version:1,draft_revision:1,schema_version:1,published_revision:locale==="uk"?0:1,visibility:locale==="ja"?"private":"public"});

async function fixture(tags=locales,session=operatorSession) {
  const desk=await openDesk({session,viewport:{width:1440,height:900}});
  const articles=tags.map(edition),writes=[];
  await desk.page.route(origin+"/api/v1/types**",route=>route.fulfill({json:route.request().url().endsWith(type.type_id)?{version:1,definition:type}:{items:[type]}}));
  await desk.page.route(origin+"/api/v1/site/reading",route=>route.fulfill({json:{default_locale:"en",locales:locales.map(locale=>({locale}))}}));
  await desk.page.route(origin+"/api/v1/content**",route=>{
    const request=route.request(),path=new URL(request.url()).pathname;
    if(request.method()!=="GET") {writes.push(path);return route.fulfill({status:422,json:{title:"Unexpected write"}});}
    const selected=articles.find(article=>path===`/api/v1/content/${article.content_id}`);
    if(selected) return route.fulfill({json:selected});
    if(path.endsWith("/translations")) return route.fulfill({json:{items:articles}});
    if(path.endsWith("/schedule")) return route.fulfill({status:404,json:{title:"No schedule"}});
    return route.fulfill({json:{items:articles,total:articles.length}});
  });
  return {...desk,articles,writes};
}

async function snapshot(page,name) {
  if(!process.env.PRESSPROUT_LOCALE_SCREENSHOTS) return;
  await mkdir(process.env.PRESSPROUT_LOCALE_SCREENSHOTS,{recursive:true});
  await page.screenshot({path:join(process.env.PRESSPROUT_LOCALE_SCREENSHOTS,name+".png")});
}

test("thirty editions fit one selector while status and unsaved navigation protection remain intact",{timeout:60000},async()=>{
  const {browser,page,writes,errors}=await fixture();
  const messages=JSON.parse(await readFile(new URL("../src/locales/uk.json",import.meta.url),"utf8"))["features/editor/editor-messages"];
  try {
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","uk"));
    await page.goto(origin+`/admin/articles/${edition("vi").content_id}`);
    const select=page.getByRole("combobox",{name:messages["Article languages"],exact:true});
    await select.locator(`option[value="edition:${edition("en").content_id}"]`).waitFor({state:"attached"});
    assert.equal(await select.locator("option").count(),30);
    assert.match(await select.locator(`option[value="edition:${edition("uk").content_id}"]`).innerText(),new RegExp(messages.Draft));
    assert.match(await select.locator(`option[value="edition:${edition("ja").content_id}"]`).innerText(),new RegExp(messages.Private));
    assert.equal(await page.locator(".ps-locale-tabs").count(),0);
    assert.ok((await page.locator(".ps-locale-selector").boundingBox()).height<65);
    await snapshot(page,"article-languages-uk-desktop");
    await page.setViewportSize({width:360,height:844});
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    assert.ok((await page.locator(".ps-locale-selector").boundingBox()).height<100);
    await snapshot(page,"article-languages-uk-mobile");
    const title=page.locator(".ps-article-title textarea");
    await title.fill("Keep these unsaved edits");
    const rejected=new Promise(resolve=>page.once("dialog",async dialog=>{await dialog.dismiss();resolve();}));
    await select.selectOption(`edition:${edition("en").content_id}`);
    await rejected;
    assert.equal(await title.inputValue(),"Keep these unsaved edits");
    assert.equal(await select.inputValue(),`edition:${edition("vi").content_id}`);
    const accepted=new Promise(resolve=>page.once("dialog",async dialog=>{await dialog.accept();resolve();}));
    await select.selectOption(`edition:${edition("en").content_id}`);
    await accepted;
    await page.waitForURL(`**/articles/${edition("en").content_id}`);
    assert.equal(await page.locator(".ps-article-title textarea").inputValue(),"Article en");
    assert.deepEqual(writes,[]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("missing translations use the same chooser and cannot be created from unsaved edits",{timeout:60000},async()=>{
  const {browser,page,writes,errors}=await fixture(["en","uk"]);
  try {
    await page.goto(origin+`/admin/articles/${edition("en").content_id}`);
    const select=page.getByRole("combobox",{name:"Article languages",exact:true});
    await select.locator('option[value="new:fr"]').waitFor({state:"attached"});
    await page.locator(".ps-article-title textarea").fill("Unsaved");
    assert.equal(await select.locator('optgroup[label="Add translation"]').isDisabled(),true);
    await page.locator(".ps-article-title textarea").fill("Article en");
    await select.selectOption("new:fr");
    await page.getByRole("heading",{name:"New translation",exact:true}).waitFor();
    assert.equal(await page.locator(".ps-article-title textarea").getAttribute("lang"),"fr");
    assert.deepEqual(writes,[]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("Arabic mobile edition navigation supports the keyboard without translation authority",{timeout:60000},async()=>{
  const {browser,page,requests,errors}=await fixture(locales,{...operatorSession,can_edit:false,can_publish:false,can_operate:false,role:"viewer"});
  const messages=JSON.parse(await readFile(new URL("../src/locales/ar.json",import.meta.url),"utf8"))["features/editor/editor-messages"];
  try {
    await page.addInitScript(()=>localStorage.setItem("pressprout.desk.language","ar"));
    await page.setViewportSize({width:390,height:844});
    await page.goto(origin+`/admin/articles/${edition("ar").content_id}`);
    const select=page.getByRole("combobox",{name:messages["Article languages"],exact:true});
    await select.locator(`option[value="edition:${edition("en").content_id}"]`).waitFor({state:"attached"});
    assert.equal(await select.locator('option[value^="new"]').count(),0);
    assert.equal(requests.some(request=>request.includes("/site/reading")),false);
    assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await snapshot(page,"article-languages-ar-mobile");
    await select.focus();
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await page.waitForURL(url=>!url.pathname.endsWith(edition("ar").content_id));
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
