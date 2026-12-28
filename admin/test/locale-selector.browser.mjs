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
  const desk=await openDesk({session:"site_languages" in session ? session : {...session,site_languages:{default:"en",locales}},viewport:{width:1440,height:900}});
  const articles=tags.map(edition),writes=[];
  await desk.page.route(origin+"/api/v1/types**",route=>route.fulfill({json:route.request().url().endsWith(type.type_id)?{version:1,definition:type}:{items:[type]}}));
  await desk.page.route(origin+"/api/v1/content**",route=>{
    const request=route.request(),path=new URL(request.url()).pathname;
    if(request.method()!=="GET") {writes.push(path);return route.fulfill({status:422,json:{title:"Unexpected write"}});}
    const selected=articles.find(article=>path===`/api/v1/content/${article.content_id}`);
    if(selected) return route.fulfill({json:selected});
    if(path.endsWith("/translations")) return route.fulfill({json:{items:articles}});
    if(path.endsWith("/schedule")) return route.fulfill({status:404,json:{title:"No schedule"}});
    if(path!=="/api/v1/content") return route.fulfill({json:{items:[]}});
    return route.fulfill({json:{items:articles,total:articles.length}});
  });
  return {...desk,articles,writes};
}

async function snapshot(page,name) {
  if(!process.env.PRESSPROUT_LOCALE_SCREENSHOTS) return;
  await mkdir(process.env.PRESSPROUT_LOCALE_SCREENSHOTS,{recursive:true});
  await page.screenshot({path:join(process.env.PRESSPROUT_LOCALE_SCREENSHOTS,name+".png")});
}

const titleField=page=>page.locator(".ps-article-title textarea");
const slugField=page=>page.getByLabel("Slug",{exact:true});
const createDraft=page=>page.getByRole("button",{name:"Create draft",exact:true}).click();

async function startTranslation(page,locale) {
  await page.goto(origin+`/admin/articles/${edition("en").content_id}`);
  await page.getByRole("combobox",{name:"Article languages",exact:true}).selectOption("new:"+locale);
  await page.getByRole("heading",{name:"New translation",exact:true}).waitFor();
}

for(const manual of [false,true]) test(`translation recovery restores the recorded language and ${manual?"custom":"source"} slug`,async()=>{
  const {browser,page,errors}=await fixture(["en"]);
  try {
    await startTranslation(page,"fr");
    await titleField(page).fill("Bonjour");
    if(manual) await slugField(page).fill("bonjour");
    await page.waitForFunction(async expected=>{
      const db=await new Promise(resolve=>{
        const request=indexedDB.open("pressprout-draft-recovery",1);
        request.onsuccess=()=>resolve(request.result);
      });
      try {
        if(!db.objectStoreNames.contains("copies")) return false;
        return await new Promise(resolve=>{
          const read=db.transaction("copies").objectStore("copies").getAll();
          read.onsuccess=()=>resolve(read.result.some(({edits})=>edits.title==="Bonjour" && edits.slug===expected));
        });
      } finally {db.close();}
    },manual?"bonjour":undefined);
    await startTranslation(page,"de");
    await page.getByRole("button",{name:"Recover edits"}).click();
    await page.getByText("Edits recovered. Review them before saving.").waitFor();
    assert.equal(await titleField(page).inputValue(),"Bonjour");
    assert.equal(await titleField(page).getAttribute("lang"),"fr");
    assert.equal(await slugField(page).inputValue(),manual?"bonjour":"article-en");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

for(const conflict of [false,true]) test(`edition adoption locks typing until ${conflict?"conflict resolution":"success"}`,async()=>{
  const {browser,page,articles,errors}=await fixture(["en"]);
  const article=articles[0], endpoint=origin+`/api/v1/content/${article.content_id}/shared-editions`;
  article.body={format:"pressprout.blocks",version:1,blocks:[{id:id(901),type:"core.paragraph",version:1,attrs:{text:"Original text"}}]};
  let resume;
  const held=new Promise(resolve=>{resume=resolve;});
  try {
    await page.route(endpoint,async route=>{
      if(route.request().method()==="GET") return route.fulfill({json:{items:[{edition_id:id(902),created_at:"2026-01-01T00:00:00Z",schema_version:1}]}});
      await held;
      Object.assign(article,{version:2,draft_revision:2});
      if(conflict) return route.fulfill({status:412,json:{title:"Article changed"}});
      article.shared_edition_id=id(902);
      return route.fulfill({json:article});
    });
    await page.goto(origin+`/admin/articles/${article.content_id}`);
    const editable=page.locator('.ps-article-editor [contenteditable="true"]');
    await editable.first().waitFor();
    await page.locator(".ps-language-box summary").click();
    await page.getByLabel("Shared field edition").selectOption(id(902));
    const requested=page.waitForRequest(request=>request.url()===endpoint && request.method()==="POST");
    await page.getByRole("button",{name:"Adopt in this draft"}).click();
    const request=await requested;
    assert.equal(request.headers()["if-match"],'"1"');
    assert.deepEqual(request.postDataJSON(),{edition_id:id(902)});
    assert.equal(await titleField(page).isDisabled(),true);
    assert.equal(await editable.count(),0);
    resume();
    if(conflict) {
      const latest=page.getByRole("button",{name:"Use latest revision"});
      await latest.waitFor();
      assert.equal(await titleField(page).isDisabled(),true);
      assert.equal(await editable.count(),0);
      await latest.click();
    } else await page.getByText("Shared edition adopted in this draft.").waitFor();
    await editable.first().fill("New paragraph");
    await titleField(page).fill("New title");
    assert.deepEqual(errors,[]);
  } finally {resume();await browser.close();}
});

test("translation creation applies root field policies and permits local changes after copying",async()=>{
  const {browser,page,articles,errors}=await fixture(["en"]);
  const source=articles[0],attempts=[];
  const fields=[
    {id:id(11),key:"details",label:"Details",kind:"container",layout:"group",max_rows:1},
    {id:id(12),key:"description",label:"Product description",kind:"text",parent_id:id(11)},
    {id:id(13),key:"sku",label:"SKU",kind:"text",translation_policy:"copy_once"},
    {id:id(14),key:"specs",label:"Specs",kind:"container",layout:"group",max_rows:1,translation_policy:"shared"},
    {id:id(15),key:"size",label:"Product size",kind:"text",parent_id:id(14)},
    {id:id(16),key:"code",label:"Internal code",kind:"text",translation_policy:"excluded"},
  ];
  const sku={value_id:id(91),field_id:id(13),kind:"text",state:"scalar",ordinal:0,text_value:"P-1"};
  source.values=[sku];
  try {
    await page.route(origin+"/api/v1/types/"+type.type_id,route=>route.fulfill({json:{version:1,definition:{...type,fields}}}));
    await page.route(origin+`/api/v1/content/${source.content_id}/translations`,route=>{
      if(route.request().method()!=="POST") return route.fallback();
      const body=route.request().postDataJSON();
      attempts.push(body.values);
      const created={...edition("fr"),...body,values:[...body.values,sku]};
      articles.push(created);
      return route.fulfill({json:created});
    });
    await startTranslation(page,"fr");
    await titleField(page).fill("Bonjour");
    await page.getByText(/Copied fields become editable/).waitFor();
    await page.getByLabel("Product description",{exact:true}).fill("Chaise");
    for(const name of ["SKU","Product size","Internal code"]) assert.equal(await page.getByLabel(name,{exact:true}).count(),0);
    const options=page.getByRole("button",{name:"Screen options"});
    await options.click();
    await page.getByRole("checkbox",{name:"Custom field values JSON"}).check();
    await options.click();
    const json=page.locator(".ps-field-data-box textarea");
    if(!await json.isVisible()) await page.getByRole("button",{name:"Toggle panel: Custom field values JSON"}).click();
    const valid=await json.inputValue();
    await json.fill(JSON.stringify([...JSON.parse(valid),{...sku,field_id:id(15)}]));
    await createDraft(page);
    await page.getByText(/Check custom field JSON entry 3/).waitFor();
    assert.deepEqual(attempts,[]);
    await json.fill(valid);
    await createDraft(page);
    await page.waitForURL("**/articles/"+edition("fr").content_id);
    assert.deepEqual(attempts.map(values=>values.map(value=>value.field_id)),[[id(11),id(12)]]);
    assert.equal(attempts[0][1].text_value,"Chaise");
    const copied=page.getByLabel("SKU",{exact:true});
    assert.equal(await copied.inputValue(),"P-1");
    await copied.fill("P-FR");
    assert.equal(source.values[0].text_value,"P-1");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("translation conflict allows reviewing and accepting the new source before retry",async()=>{
  const {browser,page,articles,errors}=await fixture(["en"]);
  const source=articles[0], attempts=[];
  try {
    await page.route(origin+`/api/v1/content/${source.content_id}/translations`,route=>{
      const request=route.request();
      if(request.method()!=="POST") return route.fallback();
      const body=request.postDataJSON();
      attempts.push([request.headers()["if-match"],body.source_revision,body.title]);
      if(attempts.length===1) return route.fulfill({status:412,json:{title:"Source changed"}});
      return route.fulfill({json:{...edition("fr"),...body}});
    });
    await startTranslation(page,"fr");
    await titleField(page).fill("Bonjour");
    Object.assign(source,{title:"Revised source",version:4,draft_revision:3});
    await createDraft(page);
    const review=page.getByRole("link",{name:"Review source article ↗"});
    assert.equal(await review.getAttribute("href"),"/admin/articles/"+source.content_id);
    assert.equal(await review.getAttribute("target"),"_blank");
    await page.getByRole("button",{name:"Use this source revision"}).click();
    assert.match(await page.locator(".ps-editor-translation").innerText(),/Revised source.*revision 3/);
    await createDraft(page);
    await page.waitForURL("**/articles/"+edition("fr").content_id);
    assert.deepEqual(attempts,[['"1"',1,"Bonjour"],['"4"',3,"Bonjour"]]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("translation choices wait for every page and reserve languages in Trash",async()=>{
  const {browser,page,articles,errors}=await fixture(["en"]);
  try {
    const endpoint=origin+`/api/v1/content/${articles[0].content_id}/translations`;
    let resume;
    const held=new Promise(resolve=>{resume=resolve;});
    await page.route(endpoint+"**",async route=>{
      if(!route.request().url().includes("after=")) return route.fulfill({json:{items:[edition("uk")],next:id(999),trashed_locales:["fr"]}});
      await held;
      return route.fulfill({json:{items:[edition("de")]}});
    });
    const requested=page.waitForRequest(endpoint+"?after="+id(999));
    await page.goto(origin+`/admin/articles/${articles[0].content_id}`);
    await requested;
    assert.equal(await page.locator('option[value^="new:"]').count(),0);
    resume();
    const select=page.locator(".ps-locale-selector select");
    await select.locator('option[value="new:ja"]').waitFor({state:"attached"});
    assert.equal(await select.locator('option[value="new:fr"],option[value="new:de"]').count(),0);
    assert.match(await select.locator('option[value="trashed:fr"]').textContent(),/Restore from Trash/);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("an editor of one language translates into that language only",async()=>{
  // The desk limits this account to Japanese; it may only read the English article.
  const {browser,page,articles,errors}=await fixture(["en"],{...operatorSession,role:"custom:writer",locale:"ja",capabilities:["content"],
    site_languages:{default:"en",locales:["en","ja","uk"]}});
  const source=articles[0],attempts=[];
  let translatable=["ja"];
  try {
    await page.route(origin+`/api/v1/content/${source.content_id}/translations`,route=>{
      if(route.request().method()==="GET") return route.fulfill({json:{items:[],translatable_locales:translatable}});
      const body=route.request().postDataJSON();
      attempts.push(body.locale);
      return route.fulfill({json:{...edition("ja"),...body}});
    });
    await page.goto(origin+`/admin/articles/${source.content_id}`);
    const select=page.getByRole("combobox",{name:"Article languages",exact:true});
    await select.locator('option[value="new:ja"]').waitFor({state:"attached"});
    assert.deepEqual(await select.locator('option[value^="new"]').evaluateAll(options=>options.map(option=>option.value)),["new:ja"]);
    await select.selectOption("new:ja");
    await page.getByRole("heading",{name:"New translation",exact:true}).waitFor();
    assert.equal(await titleField(page).getAttribute("lang"),"ja");
    await titleField(page).fill("記事");
    await createDraft(page);
    await page.waitForURL("**/articles/"+edition("ja").content_id);
    assert.deepEqual(attempts,["ja"]);
    // Somebody who may write in no other language of the article gets no choice at all.
    translatable=undefined;
    await page.goto(origin+`/admin/articles/${source.content_id}`);
    await titleField(page).waitFor();
    await page.locator(".ps-language-box summary").click();
    await page.getByText("No other translations visible.").waitFor();
    assert.equal(await select.count(),0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("translation discovery failure offers no additions",async()=>{
  const {browser,page,articles}=await fixture(["en"]);
  try {
    const endpoint=origin+`/api/v1/content/${articles[0].content_id}/translations`;
    await page.route(endpoint,route=>route.fulfill({status:500,json:{title:"Unavailable"}}));
    await page.goto(origin+`/admin/articles/${articles[0].content_id}`);
    await page.locator(".ps-language-box summary").click();
    await page.getByText(/Could not load translations/).waitFor();
    assert.equal(await page.locator('.ps-locale-selector option[value^="new"]').count(),0);
    assert.equal(await page.getByRole("button",{name:"Create translation"}).isDisabled(),true);
  } finally {await browser.close();}
});

test("generic translation requires an available language and previews the current path",async()=>{
  const {browser,page,articles,errors}=await fixture(["en","uk"],{...operatorSession,site_languages:{default:"en",locales:["fr","en","uk","de"]}});
  const source=articles[0],attempts=[];
  source.path="/original";
  try {
    await page.route(origin+`/api/v1/content/${source.content_id}/translations`,route=>{
      if(route.request().method()!=="POST") return route.fallback();
      const body=route.request().postDataJSON();
      attempts.push(body.locale);
      return route.fulfill({json:{...edition("fr"),...body}});
    });
    await page.goto(origin+`/admin/articles/${source.content_id}`);
    const preview=page.locator(".ps-permalink-url");
    assert.match(await preview.innerText(),/\/original\/$/);
    await page.locator(".ps-language-box summary").click();
    await page.getByRole("button",{name:"Create translation"}).click();
    await page.getByRole("heading",{name:"New translation",exact:true}).waitFor();
    await titleField(page).fill("Bonjour");
    const language=page.locator(".ps-language-box select:enabled");
    await language.waitFor();
    assert.deepEqual(await language.locator("option").evaluateAll(options=>options.map(option=>option.value)),["","fr","de"]);
    assert.equal(await language.evaluate(select=>select.validity.valueMissing),true);
    await createDraft(page);
    assert.deepEqual(attempts,[]);
    await language.selectOption("fr");
    assert.match(await preview.innerText(),/\/fr\/article-en\/$/);
    await slugField(page).fill("bonjour");
    assert.match(await preview.innerText(),/\/fr\/bonjour\/$/);
    await language.selectOption("de");
    assert.match(await preview.innerText(),/\/de\/bonjour\/$/);
    await language.selectOption("fr");
    await createDraft(page);
    await page.waitForURL("**/articles/"+edition("fr").content_id);
    assert.deepEqual(attempts,["fr"]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

async function startDraft(page,save) {
  await page.route(origin+"/api/v1/content",route=>route.request().method()==="POST"?save(route):route.fallback());
  await page.goto(origin+"/admin/articles/new");
  await titleField(page).fill("First");
  await slugField(page).fill("first");
  await createDraft(page);
}

test("sidebar New article opens a blank draft after creation and guards later edits",async()=>{
  const {browser,page,errors}=await fixture(["en"]);
  try {
    const saved={...edition("fr"),title:"First",slug:"first",locale:"en"};
    await startDraft(page,route=>route.fulfill({json:saved}));
    await page.waitForURL("**/articles/"+saved.content_id);
    const link=page.getByRole("link",{name:"New article",exact:true});
    await titleField(page).fill("Second");
    page.once("dialog",dialog=>dialog.dismiss());
    await link.click();
    assert.equal(await titleField(page).inputValue(),"Second");
    await titleField(page).fill("First");
    await link.click();
    await page.waitForURL("**/articles/new");
    assert.equal(await titleField(page).inputValue(),"");
    assert.equal(await slugField(page).inputValue(),"");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("late article creation leaves the newly opened article and its edits in place",async()=>{
  const {browser,page,errors}=await fixture(["en"]);
  try {
    let release;
    const pending=new Promise(resolve=>{release=resolve;});
    const started=page.waitForRequest(request=>request.method()==="POST" && request.url()===origin+"/api/v1/content");
    await startDraft(page,async route=>{
      await pending;
      await route.fulfill({json:edition("fr")});
    });
    await started;
    await page.getByRole("button",{name:"All articles",exact:true}).click();
    page.once("dialog",dialog=>dialog.accept());
    await page.locator(".ps-row-title",{hasText:"Article en"}).click();
    await page.waitForURL("**/articles/"+edition("en").content_id);
    await titleField(page).fill("Keep this");
    const saved=page.waitForResponse(response=>response.request().method()==="POST" && response.url()===origin+"/api/v1/content");
    release();
    await (await saved).finished();
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve()))));
    assert.equal(page.url(),origin+"/admin/articles/"+edition("en").content_id);
    assert.equal(await titleField(page).inputValue(),"Keep this");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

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
  const {browser,page,requests,errors}=await fixture(locales,{...operatorSession,capabilities:["publish"],role:"custom:publisher"});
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

test("missing recovery base keeps the browser copy and server draft separate",async()=>{
  const {browser,page,articles,writes,errors}=await fixture(["en"]);
  const current=articles[0];
  try {
    await page.goto(origin+`/admin/articles/${current.content_id}`);
    await titleField(page).fill("Local title");
    await page.waitForFunction(async ()=>{
      const db=await new Promise(resolve=>{
        const request=indexedDB.open("pressprout-draft-recovery",1);
        request.onsuccess=()=>resolve(request.result);
      });
      try {
        if(!db.objectStoreNames.contains("copies")) return false;
        return await new Promise(resolve=>{
          const read=db.transaction("copies").objectStore("copies").getAll();
          read.onsuccess=()=>resolve(read.result.some(({edits})=>edits.title==="Local title"));
        });
      } finally {db.close();}
    });
    Object.assign(current,{version:2,draft_revision:2,title:"Server title"});
    await page.route(origin+`/api/v1/content/${current.content_id}/revisions/1`,route=>route.fulfill({status:404,json:{title:"Missing revision"}}));
    await page.reload();
    const recover=page.getByRole("button",{name:"Recover edits"});
    await recover.click();
    await page.getByText(/The original revision is unavailable/).waitFor();
    assert.equal(await titleField(page).inputValue(),"Server title");
    assert.equal(await recover.count(),1);
    assert.deepEqual(writes,[]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("new draft recovery keeps field defaults and clears an interrupted recovery chain",async()=>{
  const {browser,page,errors}=await fixture(["en"]);
  try {
    const fields=[{id:id(777),key:"caption",label:"Caption",kind:"text",editor_default:"Default caption"}];
    await page.route(origin+"/api/v1/types/"+type.type_id,route=>route.fulfill({json:{version:1,definition:{...type,fields}}}));
    let created;
    await page.route(origin+"/api/v1/content",route=>{
      if(route.request().method()!=="POST") return route.fallback();
      created=route.request().postDataJSON();
      return route.fulfill({status:201,json:{...edition("en"),...created}});
    });
    const waitForCopies=title=>page.waitForFunction(async title=>{
      const db=await new Promise(resolve=>{
        const request=indexedDB.open("pressprout-draft-recovery",1);
        request.onsuccess=()=>resolve(request.result);
      });
      try {
        if(!db.objectStoreNames.contains("copies")) return false;
        const copies=await new Promise(resolve=>{
          const read=db.transaction("copies").objectStore("copies").getAll();
          read.onsuccess=()=>resolve(read.result);
        });
        return title?copies.some(copy=>copy.edits.title===title && copy.edits.values?.includes("Default caption")):copies.length===0;
      } finally {db.close();}
    },title);
    await page.goto(origin+"/admin/articles/new");
    for(const title of ["Initial title","Recovered title"]) {
      await titleField(page).fill(title);
      await waitForCopies(title);
      await page.reload();
      await page.getByRole("button",{name:"Recover edits"}).first().click();
      await page.getByText("Edits recovered. Review them before saving.").waitFor();
      assert.equal(await titleField(page).inputValue(),title);
    }
    await slugField(page).fill("recovered");
    await createDraft(page);
    await page.getByText("Draft created.",{exact:true}).waitFor();
    assert.equal(created.values[0].text_value,"Default caption");
    await waitForCopies("");
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("publication subscription follows only the open article and can be cleared",async()=>{
  const {browser,page,articles,errors}=await fixture(["en","fr"]);
  const article=articles[0],values=[];
  try {
    await page.route(origin+`/api/v1/content/${article.content_id}/publication-subscription`,route=>{
      if(route.request().method()==="PUT") values.push(route.request().postDataJSON().following);
      return route.fulfill({json:{following:values.at(-1)??false}});
    });
    await page.goto(origin+`/admin/articles/${article.content_id}`);
    await page.getByText("Publication notifications",{exact:true}).click();
    const follow=page.getByLabel("Follow this article",{exact:true});
    await follow.click();
    await follow.click();
    await page.waitForFunction(()=>document.querySelector(".ps-workflow-box details[open] input:enabled:not(:checked)"));
    assert.deepEqual(values,[true,false]);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("language menu uses session languages for every role without requesting /site/reading",{timeout:60000},async()=>{
  const cases=[
    {name:"with settings right", session:{...operatorSession, site_languages:{default:"en", locales:["en","ko","uk"]}}, tag:"SELECT", disabled:false, value:"en"},
    {name:"without settings right", session:{...operatorSession, role:"editor", capabilities:["content","publish"], site_languages:{default:"en", locales:["en","ko","uk"]}}, tag:"SELECT", disabled:false, value:"en"},
    {name:"limited to one language", session:{...operatorSession, role:"translator", locale:"ko", capabilities:["content"], site_languages:{default:"en", locales:["en","ko","uk"]}}, tag:"SELECT", disabled:true, value:"ko"},
    {name:"without configured languages", session:{...operatorSession, role:"editor", capabilities:["content"], site_languages:undefined}, tag:"INPUT", disabled:false, value:"en"},
  ];
  for (const tc of cases) {
    const {browser,page,requests,errors}=await fixture(["en"],tc.session);
    try {
      await page.goto(origin+"/admin/articles/new");
      const control=page.locator(".ps-language-box select, .ps-language-box input");
      await control.waitFor();
      assert.equal(await control.evaluate(el=>el.tagName),tc.tag,tc.name);
      assert.equal(await control.isDisabled(),tc.disabled,tc.name);
      assert.equal(await control.inputValue(),tc.value,tc.name);
      assert.equal(requests.some(url=>url.includes("/site/reading")),false,`${tc.name}: editor must not request /site/reading`);
      assert.deepEqual(errors,[],tc.name);
    } finally {await browser.close();}
  }
});
