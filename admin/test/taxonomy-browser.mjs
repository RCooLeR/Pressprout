import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("taxonomy picker preserves assignments, creates persisted terms and supports single-term mappings", {timeout:60_000}, async () => {
  const {outputFiles} = await build({bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic",stdin:{
    resolveDir:fileURLToPath(new URL("../src/",import.meta.url)),loader:"tsx",contents:`
      import {useState} from 'react'; import {createRoot} from 'react-dom/client';
      import {CategoryBox, TagBox, TaxonomySelector} from './taxonomy';
      function App() {const [value,setValue]=useState(new URLSearchParams(location.search).get('assigned') ?? 'other,unloaded');
        const props={locale:"en",value,disabled:false,canCreate:!location.search.includes('readonly'),change:setValue};
        return <>{location.search.includes('single') ? <TaxonomySelector {...props} kind="tag"/> : <><CategoryBox {...props}/><TagBox {...props}/></>}<output>{value}</output></>}
      createRoot(document.getElementById('root')).render(<App/>);`}});
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]});
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const origin = "http://desk.localhost";
  const writes = [], createdTerms = [], termReads = [];
  let failBlocked = true;
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    await page.route(origin+"/**",async route => {
      const req = route.request(), url = new URL(req.url());
      if (url.pathname === "/") return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><aside class="ps-document-sidebar" style="width:300px;margin:12px"><div id="root"></div></aside><script type="module" src="/app.js"></script>'});
      if (url.pathname === "/style.css") return route.fulfill({contentType:"text/css",body:styles[0].text});
      if (url.pathname === "/app.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (req.method() === "POST") {
        const payload=req.postDataJSON();writes.push(payload);
        if (payload.label==="Blocked" && failBlocked) return route.fulfill({status:503,json:{title:"Tag service unavailable."}});
        const term={term_id:createdTerms.length ? `created-${createdTerms.length+1}` : "created",...payload};
        createdTerms.push(term);return route.fulfill({json:term});
      }
      assert.equal(url.pathname,"/api/v1/taxonomy/terms");
      const kind=url.searchParams.get("kind");
      termReads.push({kind,after:url.searchParams.get("after")});
      return route.fulfill({json:kind==="category" ? {items:[{term_id:"news",kind:"category",label:"News"}]} :
        url.searchParams.has("after") ? {items:[{term_id:"java2",kind:"tag",label:"Java",slug:"language"},{term_id:"other",kind:"tag",label:"Travel"},{term_id:"season",kind:"tag",label:"Season"}]} :
        {items:[{term_id:"java1",kind:"tag",label:"Java",slug:"island"},{term_id:"coffee",kind:"tag",label:"Coffee"},{term_id:"comma",kind:"tag",label:"Tea, cake"},...createdTerms],next:"next-page"}});
    });
    await page.goto(origin);
    await page.getByRole("checkbox",{name:"News",exact:true}).check();
    assert.equal(await page.locator("output").textContent(),"news,other,unloaded");
    const tags=page.locator(".ps-taxonomy-tag");
    await tags.getByRole("button",{name:"Remove tag: Travel",exact:true}).waitFor();
    const loadedReadCount=termReads.length;
    assert.equal(termReads.filter(read=>read.kind==="tag").length,2,"assigned tags resolve the remaining cursor once");
    await tags.getByLabel("Tag name",{exact:true}).pressSequentially("coffee");
    await tags.getByRole("button",{name:"Coffee",exact:true}).click();
    assert.equal(termReads.length,loadedReadCount,"typing and clearing a completed tag vocabulary reuse its pages");
    await tags.getByLabel("Tag name",{exact:true}).fill("season");
    await tags.getByRole("button",{name:"Season",exact:true}).waitFor();
    await tags.getByLabel("Tag name",{exact:true}).fill("Café");
    await tags.getByRole("button",{name:"Add tag",exact:true}).and(page.locator(":enabled")).waitFor();
    await tags.getByRole("button",{name:"Add tag",exact:true}).click();
    await tags.getByRole("button",{name:"Remove tag: Café",exact:true}).waitFor();
    assert.deepEqual(writes,[{locale:"en",kind:"tag",label:"Café",slug:"caf%C3%A9"}]);
    assert.equal(await page.locator("output").textContent(),"coffee,created,news,other,unloaded");
    await tags.getByRole("button",{name:"Remove tag: Café",exact:true}).click();
    assert.equal(await page.locator("output").textContent(),"coffee,news,other,unloaded");
    const tagInput=tags.getByLabel("Tag name",{exact:true});
    await tagInput.fill("coffee, Café, Fresh, fresh, Blocked, Later");
    await tags.getByRole("button",{name:"Add tag",exact:true}).and(page.locator(":enabled")).waitFor();
    await tagInput.evaluate(input=>{
      input.dispatchEvent(new KeyboardEvent("keydown",{key:"Enter",bubbles:true,cancelable:true}));
      input.dispatchEvent(new KeyboardEvent("keydown",{key:"Enter",bubbles:true,cancelable:true}));
    });
    await tags.getByRole("alert").filter({hasText:"Tag service unavailable."}).waitFor();
    assert.equal(await tagInput.inputValue(),"Blocked, Later");
    await tags.getByRole("button",{name:"Remove tag: Fresh",exact:true}).waitFor();
    await tags.getByRole("button",{name:"Remove tag: Café",exact:true}).waitFor();
    assert.equal(writes.filter(write=>write.label==="Fresh").length,1,"rapid Enter and repeated names must not create duplicate tags");
    assert.equal(writes.filter(write=>write.label==="Blocked").length,1);
    assert.equal(writes.filter(write=>write.label==="coffee" || write.label==="Café").length,1,"existing localized names are reused");
    failBlocked=false;
    await tags.getByRole("button",{name:"Add tag",exact:true}).and(page.locator(":enabled")).waitFor();
    await tags.getByRole("button",{name:"Add tag",exact:true}).click();
    await tags.getByRole("button",{name:"Remove tag: Later",exact:true}).waitFor();
    assert.equal(await tagInput.inputValue(),"");
    const beforeComma=writes.length;
    await tagInput.fill("Tea");
    await tags.getByRole("button",{name:"Tea, cake",exact:true}).click();
    await tags.getByRole("button",{name:"Remove tag: Tea, cake",exact:true}).waitFor();
    assert.equal(writes.length,beforeComma,"suggestions preserve existing names containing commas");
    await page.setViewportSize({width:360,height:844});
    assert.equal(await page.locator(".ps-taxonomy-selector").count(),2);
    assert.equal(await tags.getByLabel("Tag name",{exact:true}).isVisible(),true);
    assert.equal(await page.getByRole("checkbox",{name:"News",exact:true}).isChecked(),true);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    assert.equal(termReads.length,loadedReadCount,"tag creation and subsequent searches retain the cached vocabulary");
    const inputJava=tags.getByLabel("Tag name",{exact:true});
    await inputJava.fill("JAVA");
    await inputJava.press("Enter");
    await tags.getByRole("alert").filter({hasText:"Choose an existing tag"}).waitFor();
    assert.doesNotMatch(await page.locator("output").textContent(),/java/);
    for (const slug of ["island","language"]) {
      await inputJava.fill("Java");
      await tags.getByRole("button",{name:"Java ("+slug+")",exact:true}).click();
    }
    await page.goto(origin+"/?assigned="+encodeURIComponent(await page.locator("output").textContent()));
    for (const slug of ["island","language"]) await tags.getByRole("button",{name:"Remove tag: Java ("+slug+")",exact:true}).waitFor();
    const beforeReadonly=writes.length;
    await page.goto(origin+"/?readonly");
    const readonlyInput=page.locator(".ps-taxonomy-tag").getByLabel("Tag name",{exact:true});
    await readonlyInput.fill("coffee, Unknown");
    await page.getByRole("button",{name:"Add tag",exact:true}).and(page.locator(":enabled")).waitFor();
    await readonlyInput.press("Enter");
    await page.getByRole("alert").filter({hasText:"Choose an existing tag"}).waitFor();
    assert.equal(await readonlyInput.inputValue(),"Unknown");
    assert.equal(writes.length,beforeReadonly,"authors without term creation permission make no POST requests");
    assert.equal(await page.locator("output").textContent(),"coffee,other,unloaded");
    await page.goto(origin+"/?single");
    await page.locator("summary").click();
    await page.getByRole("checkbox",{name:"Coffee",exact:true}).waitFor();
    const mappingReadCount=termReads.length;
    await page.getByLabel("Find terms",{exact:true}).fill("Season");
    await page.getByRole("checkbox",{name:"Season",exact:true}).waitFor();
    assert.deepEqual(termReads.slice(mappingReadCount),[{kind:"tag",after:"next-page"}],"search continues from the remaining cursor rather than restarting");
    await page.getByLabel("Find terms",{exact:true}).fill("co");
    await page.getByRole("checkbox",{name:"Coffee",exact:true}).check();
    assert.equal(termReads.length,mappingReadCount+1);
    assert.equal(await page.locator("output").textContent(),"coffee");
  } finally {await browser.close();}
});

test("article sidebar groups localized terms and featured image selection, search and preview", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const [script,styles]=await Promise.all([
    build({bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic",stdin:{resolveDir:root+"src/",loader:"tsx",contents:`
      import {useState} from 'react'; import {createRoot} from 'react-dom/client';
      import {DeskLanguageProvider} from './desk-language'; import {CategoryBox, TagBox} from './taxonomy'; import {ReferencePicker} from './reference-picker';
      const media={version_id:'11111111-1111-4111-8111-111111111111',file_id:'22222222-2222-4222-8222-222222222222',name:'garden-photography-with-a-long-filename.jpg',bytes:1024,detected_type:'image/jpeg',editorial:true};
      function App(){const [value,setValue]=useState('');const [terms,setTerms]=useState('');return <DeskLanguageProvider><aside className="ps-document-sidebar" style={{width:'300px',maxWidth:'calc(100vw - 24px)',margin:12}}><CategoryBox locale={location.search.includes('uk')?'uk':'en'} value={terms} disabled={false} canCreate change={setTerms}/><TagBox locale={location.search.includes('uk')?'uk':'en'} value={terms} disabled={false} canCreate change={setTerms}/><section className="ps-featured-box"><ReferencePicker imagePreview kind="image" label="Featured image" value={value} summary={value?{id:value,label:media.name,media}:undefined} disabled={false} autoOpen={false} loading={false} loadFailed={false} onChange={v=>setValue(v??'')}/></section><output>{value}</output></aside></DeskLanguageProvider>}
      createRoot(document.getElementById('root')).render(<App/>);`}}),
    build({absWorkingDir:root,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]}),
  ]);
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
  try {
    const page=await browser.newPage({locale:"en-US"});page.setDefaultTimeout(5000);
    await page.route("http://desk.localhost/**",async route=>{
      const url=new URL(route.request().url());
      if(url.pathname==="/") return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script type="module" src="/app.js"></script>'});
      if(url.pathname==="/app.js")return route.fulfill({body:script.outputFiles[0].text,contentType:"application/javascript"});
      if(url.pathname==="/style.css")return route.fulfill({body:styles.outputFiles[0].text,contentType:"text/css"});
      if(url.pathname.endsWith('/preview'))return route.fulfill({status:403});
      if(url.pathname==='/api/v1/media/selections')return route.fulfill({json:{items:url.searchParams.get('prefix')==='missing'?[]:[{version_id:'11111111-1111-4111-8111-111111111111',file_id:'22222222-2222-4222-8222-222222222222',name:'garden-photography-with-a-long-filename.jpg',bytes:1024,detected_type:'image/jpeg',editorial:true}]}});
      const kind=url.searchParams.get('kind');return route.fulfill({json:{items:locationEmpty(url)?[]:[{term_id:kind,kind,locale:url.searchParams.get('locale'),label:url.searchParams.get('locale')==='uk'?'Садівництво':'Gardening'}]}});
    });
    function locationEmpty(url){return url.searchParams.get('locale')==='uk';}
    for(const locale of ['en','uk']){
      await page.goto('http://desk.localhost/?'+locale);
      await page.evaluate(l=>localStorage.setItem('pressprout.desk.language',l),locale);await page.reload();
      const uk=locale==='uk';
      if(uk) await page.getByText('Цією мовою немає доступних термінів.',{exact:true}).first().waitFor();
      else await page.getByRole('checkbox',{name:'Gardening',exact:true}).waitFor();
      const picker=page.getByRole('group',{name:'Featured image',exact:true});
      await picker.getByRole('button',{name:uk?'Вибрати версію зображення':'Choose image version',exact:true}).click();
      const search=picker.getByRole('searchbox');await search.fill('missing');await search.press('Enter');
      await picker.getByText(uk?'Відповідних версій зображень немає.':'No matching image versions.',{exact:true}).waitFor();
      await search.fill('garden');await search.press('Enter');
      await picker.locator('.ps-reference-results button').click();
      await picker.getByRole('button',{name:uk?'Переглянути зображення':'Preview image',exact:true}).click();
      await picker.locator('.ps-media-preview [role="alert"]').waitFor();
      assert.equal(await picker.getByRole('button',{name:uk?'Замінити версію зображення':'Replace image version',exact:true}).isVisible(),true);
      for(const width of [2400,1440,768,360]){
        await page.setViewportSize({width,height:1000});
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
        const box=await picker.boundingBox();assert.ok(box.width<=300);
        const input=page.locator('.ps-tag-entry input'),add=page.locator('.ps-tag-entry button');
        const a=await input.boundingBox(),b=await add.boundingBox();assert.ok(Math.abs(a.y+a.height-b.y-b.height)<3,'tag add remains beside its input');
      }
      await auditExpandedLayout(page,`Article taxonomy and featured selection ${locale}`);
      await picker.getByRole('button',{name:uk?'Замінити версію зображення':'Replace image version',exact:true}).click();
      await picker.getByRole('searchbox').fill('garden');await picker.getByRole('searchbox').press('Enter');
      await picker.locator('.ps-reference-results button').waitFor();
      for(const width of [2400,1440,768,360]){
        await page.setViewportSize({width,height:1000});
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
        const searchBox=await picker.getByRole('searchbox').boundingBox(),result=await picker.locator('.ps-reference-results').boundingBox();
        assert.ok(result.y>=searchBox.y+searchBox.height,'results follow search controls');
        assert.ok(result.width<=300,'result names wrap inside compact sidebar');
      }
      await auditExpandedLayout(page,`Article featured replacement results ${locale}`);
      await picker.getByRole('button',{name:uk?'Скасувати':'Cancel',exact:true}).click();
      await picker.getByRole('button',{name:uk?'Очистити вибір версії зображення':'Clear image version',exact:true}).click();
      assert.equal(await page.locator('output').textContent(),'');
    }
  } finally {await browser.close();}
});
