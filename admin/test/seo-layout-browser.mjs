import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {mkdir, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";

test("SEO keeps phrase actions and real results together across widths and owns its form", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const {outputFiles}=await build({absWorkingDir:root,plugins:[deskSassPlugin()],entryPoints:["src/main.tsx","styles/desk.scss"],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic",outdir:"seo-layout",external:["/admin/*"]});
  const javascript=outputFiles.find(file=>file.path.endsWith("main.js")).text;
  const css=outputFiles.find(file=>file.path.endsWith("desk.css")).text;
  const id=number=>`50000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const type={type_id:id(1),key:"post",label:"Post"};
  const body={format:"pressprout.blocks",version:1,blocks:[
    {id:id(3),type:"core.heading",version:1,attrs:{level:2,text:"Planning the beds"}},
    {id:id(4),type:"core.paragraph",version:1,attrs:{text:"A rain garden "+"holds water close to the roots and improves the soil ".repeat(27)+"."}},
    {id:id(5),type:"core.paragraph",version:1,attrs:{text:"We plant flowers beside the path. We plant grasses beside the pond. We plant shrubs beside the fence."}},
  ]};
  const article={content_id:id(2),type_id:type.type_id,title:"Rain garden field notes",slug:"field-notes",locale:"en",version:1,draft_revision:1,
    schema_version:1,body,values:[]};
  let focus={version:1,phrases:[],related:[]};
  const writes=[],draftWrites=[],reads=[],errors=[],evidence=[];
  const origin="http://seo-layout.localhost";
  const artifactDir=process.env.PRESSPROUT_SEO_ARTIFACT_DIR;
  if(artifactDir)await mkdir(artifactDir,{recursive:true});
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    // "editor" edits content and SEO, "author" content only, "viewer" neither.
    async function open(editable=true, capabilities=editable ? ["content","seo"] : ["publish"]) {
      const context=await browser.newContext({locale:"en-US",viewport:{width:1440,height:1100}});
      await context.route(origin+"/**",route=>{
        const request=route.request(),path=new URL(request.url()).pathname;
        if(/^\/admin\/[^.]*$/.test(path))return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>'+css+'</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
        if(path==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:javascript});
        if(path==="/api/v1/session")return route.fulfill({json:{username:editable?"author":"reviewer",role:editable?"editor":"publisher",capabilities,public_origin:"https://public.example"}});
        if(path==="/api/v1/types")return route.fulfill({json:{items:[type]}});
        if(path==="/api/v1/types/"+type.type_id)return route.fulfill({json:{version:1,definition:{...type,namespace:"core",fields:[]}}});
        if(path.endsWith("/seo-focus")) {
          if(request.method()==="PUT") {writes.push(request.postDataJSON());focus={...request.postDataJSON(),version:focus.version+1};}
          else reads.push(path);
          return route.fulfill({json:focus});
        }
        if(path==="/api/v1/content")return route.fulfill({json:{items:[article]}});
        if(path==="/api/v1/content/"+article.content_id) {
          if(request.method()!=="GET")draftWrites.push(request.postDataJSON());
          return route.fulfill({json:article});
        }
        if(path.endsWith("/schedule"))return route.fulfill({status:204});
        return route.fulfill({json:{items:[],layouts:[]}});
      });
      const page=await context.newPage();page.setDefaultTimeout(5_000);
      page.on("pageerror",error=>errors.push(error.message));
      await page.goto(origin+"/admin/");
      await page.getByRole("region",{name:"Articles",exact:true}).getByRole("link",{name:article.title,exact:true}).click();
      await page.locator(".ps-article-seo").waitFor();
      await page.locator(".ps-focus-panel > summary").click();
      await page.locator(".ps-readability-panel > summary").click();
      await page.getByRole("textbox",{name:"Primary phrase",exact:true}).waitFor();
      return page;
    }
    const page=await open();
    const seo=page.locator(".ps-article-seo");
    const group=page.getByRole("group",{name:"Primary phrase",exact:true});
    const phrase=group.getByRole("textbox",{name:"Primary phrase",exact:true});
    const button=name=>page.getByRole("button",{name,exact:true});
    const metric=label=>group.locator("dl > div").filter({has:page.getByText(label,{exact:true})}).locator("dd");
    // Both boxes come from one frame: results that arrive late still move the row down the page.
    async function rowBoxes(field,action) {
      const actionElement=await action.elementHandle();
      return field.evaluate((input,button)=>[input,button].map(element=>element.getBoundingClientRect().toJSON()),actionElement);
    }
    async function capture(state,width) {
      await page.setViewportSize({width,height:1100});
      const measurement=await seo.evaluate(element=>({viewport:innerWidth,documentWidth:document.documentElement.scrollWidth,
        width:element.getBoundingClientRect().width,phraseWidth:element.querySelector('.ps-focus-input-row input')?.getBoundingClientRect().width,
        openPanels:[...element.querySelectorAll("details")].map(panel=>({title:panel.querySelector("summary")?.textContent,open:panel.open}))}));
      assert.ok(measurement.documentWidth<=width+1);
      assert.ok(measurement.phraseWidth<650,"a phrase field has a readable measure even on a very wide editor");
      const [fieldBox,action]=await rowBoxes(phrase,group.getByRole("button",{name:"Add variant",exact:true}));
      assert.ok(action.x>=fieldBox.x+fieldBox.width,"the variant action stays beside its phrase");
      assert.ok(Math.abs(action.y+action.height-fieldBox.y-fieldBox.height)<3);
      evidence.push({state,...measurement});
      if(artifactDir)await seo.screenshot({path:join(artifactDir,`${state}-${width}.png`)});
    }
    assert.equal(await group.locator("dl").count(),0);
    await group.getByText("Enter a focus phrase to see matches in this draft.",{exact:true}).waitFor();
    for(const width of [360,768,1440,2400])await capture("empty",width);

    await phrase.fill("rain garden");
    assert.equal(await metric("Article title").textContent(),"1");
    assert.equal(await metric("Slug").textContent(),"0");
    assert.equal(await metric("Headings").textContent(),"0");
    assert.equal(await metric("Body text").textContent(),"1");
    await group.getByRole("button",{name:"Add variant",exact:true}).click();
    await group.getByRole("textbox",{name:"Variant 1",exact:true}).fill("rain gardens");
    await button("Add related phrase").click();
    const related=page.getByRole("group",{name:"Related phrase 1",exact:true});
    await related.getByRole("textbox",{name:"Related phrase 1",exact:true}).fill("soil");
    assert.equal(await related.locator("dl > div").filter({has:page.getByText("Article title",{exact:true})}).locator("dd").textContent(),"0");
    assert.ok(Number(await page.locator(".ps-readability-count").first().textContent())>0);
    assert.ok(await page.locator(".ps-readability-checks li").count()>0);
    for(const width of [360,768,1440,2400])await capture("populated",width);

    const metadata=page.getByRole("textbox",{name:"Search title",exact:true});
    await metadata.fill("x".repeat(300));
    await page.locator(".ps-seo-tabs").getByRole("button",{name:"Social",exact:true}).click();
    assert.equal(await page.locator("#article-draft-form").evaluate(form=>form.reportValidity()),false);
    await metadata.waitFor({state:"visible"});
    assert.equal(await phrase.evaluate(input=>input.form.classList.contains("ps-focus-form")),true);
    await phrase.press("Enter");
    await page.getByText("Focus phrases saved.",{exact:true}).waitFor();
    assert.equal(writes.length,1);assert.equal(draftWrites.length,0);
    assert.deepEqual(writes[0],{phrases:["rain garden","rain gardens"],related:[["soil"]]});
    await metadata.fill("A resilient rain garden");
    for(const tab of ["Social","Advanced","General"]) {
      await page.locator(".ps-seo-tabs").getByRole("button",{name:tab,exact:true}).click();
      if(artifactDir)await seo.screenshot({path:join(artifactDir,`tab-${tab.toLowerCase()}-2400.png`)});
    }
    await page.getByRole("textbox",{name:"Article body",exact:true}).fill("A short clear sentence.");
    await page.getByText("No readability issues found by these checks.",{exact:true}).waitFor();
    assert.deepEqual(await page.locator(".ps-readability-count").allTextContents(),["0","0","0"]);
    assert.equal(await metric("Body text").textContent(),"0");
    await capture("clear",2400);
    await page.getByRole("button",{name:"Switch to dark theme",exact:true}).click();
    await capture("clear-dark",360);
    await page.setViewportSize({width:2400,height:1100});
    const beforeLanguage=reads.length;
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    assert.equal(await page.getByRole("textbox",{name:"Основна фраза",exact:true}).inputValue(),"rain garden");
    assert.equal(reads.length,beforeLanguage);
    await page.getByRole("button",{name:"Зберегти ключові фрази",exact:true}).waitFor();
    for(const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1100});
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
      const primaryUK=page.getByRole("group",{name:"Основна фраза",exact:true});
      const [fieldBox,actionBox]=await rowBoxes(primaryUK.getByRole("textbox",{name:"Основна фраза",exact:true}),
        primaryUK.getByRole("button",{name:"Додати варіант",exact:true}));
      assert.ok(Math.abs(actionBox.y+actionBox.height-fieldBox.y-fieldBox.height)<3);
      evidence.push({state:"populated-uk",viewport:width,documentWidth:await page.evaluate(()=>document.documentElement.scrollWidth)});
      if(artifactDir)await seo.screenshot({path:join(artifactDir,`populated-uk-${width}.png`)});
    }

    // Whoever edits SEO edits all SEO fields: an author with content only sees them read-only.
    const author=await open(true,["content"]);
    await author.getByText("Only accounts with the SEO capability change these fields.",{exact:true}).waitFor();
    assert.equal(await author.getByRole("textbox",{name:"Search title",exact:true}).isDisabled(),true);
    assert.equal(await author.getByRole("textbox",{name:"Primary phrase",exact:true}).isDisabled(),true);
    assert.equal(await author.getByRole("button",{name:"Save focus phrases",exact:true}).count(),0);
    assert.equal(await author.getByRole("textbox",{name:"Article body",exact:true}).isDisabled(),false);
    const viewer=await open(false);
    assert.equal(await viewer.getByText("Only accounts with the SEO capability change these fields.",{exact:true}).count(),0);
    assert.equal(await viewer.getByRole("textbox",{name:"Primary phrase",exact:true}).isDisabled(),true);
    assert.equal(await viewer.getByRole("button",{name:"Save focus phrases",exact:true}).count(),0);
    assert.equal(await viewer.getByRole("button",{name:"Add variant",exact:true}).count(),0);
    if(artifactDir)await viewer.locator(".ps-article-seo").screenshot({path:join(artifactDir,"readonly-1440.png")});
    focus={version:focus.version+1,phrases:[],related:[]};
    const emptyViewer=await open(false);
    await emptyViewer.getByText("No focus phrase has been set for this article.",{exact:true}).waitFor();
    assert.equal(await emptyViewer.locator(".ps-focus-metrics").count(),0);
    await emptyViewer.setViewportSize({width:360,height:1100});
    assert.ok(await emptyViewer.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1));
    if(artifactDir)await emptyViewer.locator(".ps-article-seo").screenshot({path:join(artifactDir,"readonly-empty-360.png")});
    assert.deepEqual(errors,[]);
    if(artifactDir)await writeFile(join(artifactDir,"coverage.json"),JSON.stringify({evidence,focusWrites:writes.length,draftWrites:draftWrites.length,errors},null,2));
  } finally {await browser.close();}
});
