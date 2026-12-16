import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry, reloadDesk} from "./desk-menu.mjs";

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
let deskBundle;
const buildDesk = () => deskBundle ??= build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
  bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const phraseField = panel => panel.getByLabel("Phrases to check",{exact:true});
const openPhraseCheck = async panel => {
  const summary = panel.getByText("Check exact phrases",{exact:true});
  await summary.waitFor();
  const field = phraseField(panel);
  if (!await field.isVisible()) await summary.click();
  return field;
};
const phraseResult = (panel, status, phrase) => panel.getByText(status + " phrases",{exact:true})
  .locator("xpath=following-sibling::ul[1]").getByText(phrase,{exact:true});

test("external editorial review stages selected changes and protects the saved draft", {timeout:60_000}, async () => {
  const session = {site_id:id(81), user_id:id(82), username:"translator", role:"translator", locale:"uk",
    content_id:id(80), capabilities:["content","seo","publish"],  external_editorial:true, public_origin:"http://public.localhost"};
  const type = {type_id:id(83), key:"article", label:"Article"};
  const article = {content_id:id(80), type_id:type.type_id, locale:"uk", title:"Бібліотека", slug:"library",
    version:7, draft_revision:4, published_revision:4, visibility:"public", path:"/uk/library", schema_version:1, values:[],
    body:{format:"pressprout.blocks", version:1, seo:{description:"Початковий опис."},
      blocks:[{id:id(84), type:"core.paragraph", version:1, attrs:{text:"Початковий абзац."}}]}};
  const image = {file_id:id(85), version_id:id(86), name:"Library.jpg", detected_type:"image/jpeg",
    editorial:true, featured_rendition:true};
  const replacement = {...image, version_id:id(90), name:"New library cover.jpg"};
  const proposal = {paragraph:"Новий абзац.", seo_description:"Новий опис.", featured_image_version_id:image.version_id};
  const scope = {share_text:true, share_seo:true, share_media:true};
  let grant = {id:id(87), content_id:article.content_id, version:7, revision:4, ...scope,
    expires_at:new Date(Date.now() + 300_000).toISOString(), active:true};
  const token = "test-secret-visible-once";
  const articlePath = "/api/v1/content/" + article.content_id;
  const externalPath = articlePath + "/external-editorial";
  const {outputFiles} = await buildDesk();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale: "en-US"});
    const page = await context.newPage();
    page.setDefaultTimeout(5_000);
    const writes = [];
    const previews = [];
    const traffic = [];
    page.on("request", request => traffic.push(request.url() + (request.postData() ?? "")));
    let jpeg, published = article;
    let saved = article, connection = {grant:null, proposal:null}, coverEligible = true;
    let stagedCoverCheck;
    await context.route("http://public.localhost/uk/library", route =>
      route.fulfill({contentType:"text/html; charset=utf-8",body:`<p>${published.body.blocks.at(-1).attrs.text}</p>`}));
    await context.route("http://desk.localhost/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (method !== "GET") writes.push({path,method,tag:request.headers()["if-match"],body:request.postDataJSON()});
      assert.equal(request.url().includes(token), false);
      if (path === "/api/v1/session") return route.fulfill({json:request.headers()["x-test-session"] === "publisher" ?
        {...session,user_id:id(91),username:"publisher",role:"publisher",capabilities:["publish"],external_editorial:false} : session});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1,definition:{...type,fields:[]}}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:[saved]}});
      if (path === articlePath && method === "GET") return route.fulfill({json:saved});
      if (path === articlePath + "/schedule" && method === "GET") return route.fulfill({status:404});
      if (path === articlePath && method === "PUT") {
        saved = {...saved,...request.postDataJSON(),version:8,draft_revision:5};
        connection = {...connection, grant:{...grant,active:false}};
        return route.fulfill({json:saved});
      }
      if (path === articlePath + "/publication" && method === "POST") {
        assert.equal(request.headers()["x-test-session"],"publisher");
        assert.equal(request.headers()["if-match"],'"8"');
        assert.equal(request.postDataJSON().revision,5);
        saved = {...saved,version:9,published_revision:5};
        published = saved;
        return route.fulfill({json:saved});
      }
      if (path === externalPath && method === "POST") {
        if (connection.proposal && !request.postDataJSON().discard_proposal) {
          return route.fulfill({status:409,json:{detail:"Connection changed."}});
        }
        connection = {grant,proposal:null};
        return route.fulfill({status:201,json:{...connection,token}});
      }
      if (path === externalPath && method === "GET") return route.fulfill({json:connection});
      if (path === "/api/v1/media/selections/summaries") {
        if (stagedCoverCheck) {
          const check = stagedCoverCheck;
          stagedCoverCheck = undefined;
          check.started();
          await check.resume;
        }
        return route.fulfill({json:{items:[image,replacement]
          .filter(item=>item.version_id===new URL(request.url()).searchParams.get("ids"))
          .map(item=>({...item,editorial:coverEligible}))}});
      }
      if (path.endsWith("/preview")) {
        previews.push(path);
        const current = connection.grant?.active && connection.proposal?.featured_image_version_id;
        const expected = externalPath + "/" + connection.grant?.id + "/covers/" + current + "/preview";
        if (!current || path !== expected) return route.fulfill({status:404});
        assert.equal(request.headers()["accept"],"image/jpeg, image/svg+xml");
        assert.equal(request.headers()["x-test-session"],undefined);
        return route.fulfill({contentType:"image/jpeg",body:jpeg});
      }
      return route.fulfill(method === "GET" ? {json:{items:[],layouts:[]}} : {status:404,json:{title:"Unexpected write"}});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const field = name => page.getByLabel(name,{exact:true});
    const text = value => page.getByText(value,{exact:true});
    const holdCoverCheck = () => {
      const started = Promise.withResolvers();
      const resume = Promise.withResolvers();
      stagedCoverCheck = {started:started.resolve, resume:resume.promise};
      return {started:started.promise, resume:resume.resolve};
    };
    await page.goto("http://desk.localhost/admin/");
    jpeg = Buffer.from(await page.evaluate(() => {
      const canvas = document.createElement("canvas");
      canvas.width = 2;
      canvas.height = 2;
      return canvas.toDataURL("image/jpeg").split(",")[1];
    }),"base64");
    await page.getByRole("region",{name:"Articles",exact:true}).getByText(article.title,{exact:true}).click();
    const panel = text("External editorial client");
    await panel.click();
    const create = button("Create external access token");
    assert.equal(await create.isDisabled(),true);
    await field("Saved title and paragraph excerpts").check();
    await field("Saved search description").check();
    await field("Eligible cover images from the library").check();
    const beforeScopeLanguage = traffic.length;
    await field("Interface language").selectOption("uk");
    await text("Зовнішній редакційний клієнт").waitFor();
    assert(await field("Збережений заголовок і уривки абзаців").isChecked());
    assert(await field("Збережений опис для пошуку").isChecked());
    assert(await field("Доступні обкладинки з медіатеки").isChecked());
    assert.equal(traffic.length,beforeScopeLanguage);
    await field("Мова інтерфейсу").selectOption("auto");
    await create.click();
    await text(token).waitFor();
    await text("pressprout mcp --admin-origin http://desk.localhost --token-file <path>").waitFor();
    assert.deepEqual(writes,[{path:externalPath,method:"POST",tag:'"7"',body:scope}]);
    const beforeTokenLanguage = traffic.length;
    await field("Interface language").selectOption("uk");
    const tokenPanel = page.getByRole("region",{name:"Токен зовнішнього доступу",exact:true});
    await tokenPanel.getByText(token,{exact:true}).waitFor();
    assert.match(await text(/^Доступ діє до /).textContent(),/збережений опис для пошуку/);
    assert.equal(traffic.length,beforeTokenLanguage);
    await field("Мова інтерфейсу").selectOption("auto");
    assert.equal(JSON.stringify(await context.storageState({indexedDB:true})).includes(token),false);
    assert.equal(await page.evaluate(secret => JSON.stringify({...sessionStorage}).includes(secret),token),false);
    await panel.click();
    await text(token).waitFor({state:"detached"});
    await panel.click();
    await text("Waiting for an external proposal.").waitFor();
    assert.equal(await text(token).count(),0);

    connection = {grant, proposal};
    await field("Saved title and paragraph excerpts").check();
    await button("Replace external access token").click();
    await button("Discard proposal and replace external access token").waitFor();
    assert.deepEqual(writes.pop().body,{...scope,share_seo:false,share_media:false,expected_id:grant.id,discard_proposal:false});
    await text(image.name).waitFor();
    const phrase = await openPhraseCheck(page);
    const privatePhrase = "невідома точна фраза";
    const beforeComparison = traffic.length;
    await phrase.fill(`Новий абзац\nНові абзаци\n${privatePhrase}`);
    const paragraphReview = page.getByRole("region",{name:"Proposed paragraph",exact:true});
    const seoReview = page.getByRole("region",{name:"Proposed search description",exact:true});
    assert.equal(await paragraphReview.locator(".ps-ai-text > span").getAttribute("lang"),article.locale);
    assert.equal(await seoReview.locator(".ps-ai-text > span").getAttribute("lang"),article.locale);
    await phraseResult(paragraphReview,"Present","Новий абзац").waitFor();
    await phraseResult(paragraphReview,"Missing","Нові абзаци").waitFor();
    await phraseResult(seoReview,"Missing","Новий абзац").waitFor();
    assert.equal(await page.getByRole("region",{name:"Proposed cover image",exact:true}).getByRole("region",{name:"Phrase comparison"}).count(),0);
    assert.equal(await field("Article body").count(),1);
    assert.equal(await text("Proposed paragraph staged. Use Save draft to keep it.").count(),0);
    assert.equal(traffic.length,beforeComparison);
    assert(!JSON.stringify(await context.storageState({indexedDB:true})).includes(privatePhrase));
    assert.equal(await page.evaluate(value => JSON.stringify({...sessionStorage}).includes(value),privatePhrase),false);
    const otherTab = await context.newPage();
    otherTab.setDefaultTimeout(5_000);
    await otherTab.goto("http://desk.localhost/admin/");
    await otherTab.getByRole("region",{name:"Articles",exact:true}).getByText(article.title,{exact:true}).click();
    await otherTab.getByText("External editorial client",{exact:true}).click();
    assert.equal(await (await openPhraseCheck(otherTab)).inputValue(),"");
    await otherTab.getByRole("button",{name:"Dismiss proposed paragraph"}).click();
    const toggle = otherTab.getByText("External editorial client",{exact:true});
    await toggle.click();
    await otherTab.getByText(image.name,{exact:true}).waitFor({state:"detached"});
    await toggle.click();
    await otherTab.getByText(image.name,{exact:true}).waitFor();
    assert.equal(await otherTab.getByRole("button",{name:"Use proposed paragraph"}).count(),0);
    connection = {grant:{...grant,id:id(94)},proposal};
    await otherTab.getByRole("button",{name:"Refresh external proposal"}).click();
    await otherTab.getByRole("button",{name:"Use proposed paragraph"}).waitFor();

    type.settings = {supports:["featured_image"]};
    await reloadDesk(otherTab);
    await otherTab.getByRole("region",{name:"Articles",exact:true}).getByText(article.title,{exact:true}).click();
    await toggle.click();
    await otherTab.getByRole("button",{name:"Use proposed cover image"}).waitFor();
    for (const label of ["Saved title and paragraph excerpts","Saved search description"]) {
      assert.equal(await otherTab.getByLabel(label,{exact:true}).count(),0);
    }
    for (const name of ["Use proposed paragraph","Use proposed search description"]) {
      assert.equal(await otherTab.getByRole("button",{name,exact:true}).count(),0);
    }
    delete type.settings;
    await otherTab.close();
    connection = {grant,proposal};
    await button("Refresh external proposal").click();
    await button("Use proposed paragraph").waitFor();
    assert.equal(await (await openPhraseCheck(page)).inputValue(),`Новий абзац\nНові абзаци\n${privatePhrase}`);
    assert.deepEqual(previews,[]);
    const openPreview = async item => {
      await button("Preview proposed cover").click();
      const displayed = page.getByRole("img",{name:"Preview of " + item.name,exact:true});
      await displayed.waitFor();
      assert.equal(await displayed.evaluate(async img => {await img.decode(); return img.naturalWidth;}),2);
      assert.match(await displayed.getAttribute("src"),/^data:image\/jpeg;base64,/);
      return displayed;
    };
    const firstPreview = await openPreview(image);
    const nextGrant = {...grant,id:id(92)};
    connection = {grant:nextGrant,proposal:{...proposal,featured_image_version_id:replacement.version_id}};
    await button("Refresh external proposal").click();
    await firstPreview.waitFor({state:"detached"});
    await text(replacement.name).waitFor();
    assert.equal(await text(image.name).count(),0);
    assert.equal(await (await openPhraseCheck(page)).inputValue(),"");
    const nextPreview = await openPreview(replacement);
    connection = {grant:{...nextGrant,active:false},proposal:null};
    await button("Refresh external proposal").click();
    await nextPreview.waitFor({state:"detached"});
    await text("External access is no longer active.").waitFor();
    assert.equal(await button("Preview proposed cover").count(),0);
    assert.deepEqual(previews,[
      externalPath + "/" + grant.id + "/covers/" + image.version_id + "/preview",
      externalPath + "/" + nextGrant.id + "/covers/" + replacement.version_id + "/preview",
    ]);

    connection = {grant, proposal:{featured_image_version_id:image.version_id}};
    await button("Refresh external proposal").click();
    await text(image.name).waitFor();
    assert.equal(await page.getByText("Check exact phrases",{exact:true}).count(),0);

    connection = {grant, proposal};
    await button("Refresh external proposal").click();
    await button("Use proposed paragraph").waitFor();
    await text(image.name).waitFor();
    const acceptCover = button("Use proposed cover image");
    const coverWithdrawn = text("The proposed cover is no longer available for review.");
    coverEligible = false;
    await acceptCover.click();
    await coverWithdrawn.waitFor();
    const remaining = {paragraph:proposal.paragraph,seo_description:proposal.seo_description};
    connection = {grant,proposal:remaining,cover_unavailable:true};
    await button("Refresh external proposal").click();
    // The cover warning is already visible from the preceding availability check.
    await button("Refresh external proposal").and(page.locator(":enabled")).waitFor();
    await coverWithdrawn.waitFor();
    assert.equal(await acceptCover.count(),0);
    assert.equal(await text(image.name).count(),0);
    assert.equal(await text(image.version_id).count(),0);
    assert.equal(await button("Use proposed paragraph").isEnabled(),true);
    assert.equal(await button("Use proposed search description").isEnabled(),true);
    assert.equal(await button("Revoke external access").isEnabled(),true);
    await button("Use proposed search description").click();
    await text("Proposed search description staged. Use Save draft to keep it.").waitFor();
    await page.getByRole("navigation", {name:"Search and social metadata"}).getByRole("button", {name:"General"}).click();
    assert.equal(await field("Search description").inputValue(),proposal.seo_description);
    await field("Search description").fill(article.body.seo.description);
    grant = {...grant,id:id(89)};
    connection = {grant,proposal:null,cover_unavailable:true};
    await button("Refresh external proposal").click();
    await button("Use proposed paragraph").waitFor({state:"detached"});
    await coverWithdrawn.waitFor();
    assert.equal(await text("Waiting for an external proposal.").count(),0);
    assert.equal(await button("Revoke external access").isEnabled(),true);

    coverEligible = true;
    grant = {...grant,id:id(88)};
    connection = {grant,proposal};
    await button("Refresh external proposal").click();
    await text(image.name).waitFor();
    const acceptParagraph = button("Use proposed paragraph");
    saved = {...article,version:8};
    await (await openPhraseCheck(page)).fill(privatePhrase);
    await acceptParagraph.click();
    await text("The saved draft or external access changed. Reload the article and review the current proposal.").waitFor();
    assert.equal(await field("Article body").count(),1);
    assert.equal(await acceptParagraph.count(),0);
    assert.equal(await page.getByText("Check exact phrases",{exact:true}).count(),0);
    const beforeStaleLanguage = traffic.length;
    await field("Interface language").selectOption("uk");
    await text("Збережена чернетка або зовнішній доступ змінилися. Перезавантажте статтю й перегляньте поточну пропозицію.").waitFor();
    assert.equal(await button("Використати запропонований абзац").count(),0);
    assert.equal(traffic.length,beforeStaleLanguage);
    await field("Мова інтерфейсу").selectOption("auto");
    saved = article;
    await reloadDesk(page);
    await page.getByRole("region",{name:"Articles",exact:true}).getByText(article.title,{exact:true}).click();
    await panel.click();
    await text(image.name).waitFor();
    const publishDraft = button("Update");
    assert.equal(await publishDraft.isEnabled(),true);
    const canceledCheck = holdCoverCheck();
    try {
      await acceptCover.click();
      await canceledCheck.started;
      assert.equal(await publishDraft.isDisabled(),true);
      await publishDraft.evaluate(button => button.form.requestSubmit());
      assert.equal(await button("Preview proposed cover").isEnabled(),true);
      await panel.click();
      await publishDraft.and(page.locator(":enabled")).waitFor();
    } finally {
      canceledCheck.resume();
    }
    assert.equal(writes.length,1);
    await panel.click();
    await text(image.name).waitFor();
    await field("Title").fill("Ручна назва");
    await page.locator(".ps-classic-tabs").getByRole("button",{name:"Code",exact:true}).click();
    await field("Body HTML").fill("<p>unfinished<");
    await text("Fix the body HTML or revert your code changes before adding text to the body.").first().waitFor();
    assert.equal(await acceptParagraph.isDisabled(),true);
    await field("Body HTML").fill("<p>Ручна правка.</p>");
    await page.locator(".ps-classic-tabs").getByRole("button",{name:"Visual",exact:true}).click();
    await acceptParagraph.click();
    await text("Proposed paragraph staged. Use Save draft to keep it.").waitFor();
    await panel.click();
    await panel.click();
    await text(image.name).waitFor();
    assert.equal(await acceptParagraph.count(),0);
    await page.getByRole("navigation", {name:"Search and social metadata"}).getByRole("button", {name:"General"}).click();
    await field("Search description").fill("Мій опис.");
    await text("The search description changed in your working draft.").waitFor();
    assert.equal(await button("Use proposed search description").isDisabled(),true);
    await button("Dismiss proposed search description").click();
    const warning = page.waitForEvent("dialog");
    const saving = button("Save draft").click();
    const dialog = await warning;
    assert.match(dialog.message(),/Cover image/);
    await dialog.dismiss();
    await saving;
    assert.equal(writes.length,1);
    const coverCheck = holdCoverCheck();
    const saveDraft = button("Save draft");
    assert.equal(await saveDraft.isEnabled(),true);
    try {
      await acceptCover.click();
      await coverCheck.started;
      assert.equal(await saveDraft.isDisabled(),true,"a dirty draft must wait for cover validation");
      const beforeStageLanguage = traffic.length;
      await field("Interface language").selectOption("uk");
      await text("Перевіряємо вибрану пропозицію…").waitFor();
      assert(await button("Зберегти чернетку").isDisabled());
      assert.equal(traffic.length,beforeStageLanguage);
      await field("Мова інтерфейсу").selectOption("auto");
      await field("Title").fill("Назва під час перевірки");
      await field("Title").press("Enter");
      await saveDraft.evaluate(button => button.form.requestSubmit());
      assert.equal(writes.length,1);
    } finally {
      coverCheck.resume();
    }
    await text("Proposed cover image staged. Use Save draft to keep it.").waitFor();
    assert.equal(writes.length,1);
    await saveDraft.click();
    await text("Draft saved.").waitFor();
    assert.equal(writes.length,2);
    const [,save] = writes;
    assert.equal(save.path,articlePath);
    assert.equal(save.method,"PUT");
    assert.equal(save.tag,'"7"');
    assert.equal(save.body.title,"Назва під час перевірки");
    assert.deepEqual(save.body.body.blocks.map(block => block.attrs.text),["Ручна правка.",proposal.paragraph]);
    assert.equal(save.body.body.seo.description,"Мій опис.");
    assert.equal(save.body.featured_image_version_id,image.version_id);
    assert.equal(saved.published_revision,4);
    const reader = await context.newPage();
    reader.setDefaultTimeout(5_000);
    await reader.goto("http://public.localhost/uk/library");
    await reader.getByText("Початковий абзац.",{exact:true}).waitFor();
    const publisher = await context.newPage();
    publisher.setDefaultTimeout(5_000);
    await publisher.setExtraHTTPHeaders({"x-test-session":"publisher"});
    await publisher.goto("http://desk.localhost/admin/");
    await publisher.getByRole("region",{name:"Articles",exact:true})
      .getByText(saved.title,{exact:true}).click();
    await publisher.getByRole("button",{name:"Publish draft revision 5",exact:true}).click();
    await publisher.getByText("Publication updated.",{exact:true}).waitFor();
    assert.equal(saved.published_revision,5);
    await reader.reload();
    await reader.getByText(proposal.paragraph,{exact:true}).waitFor();
    assert.equal(JSON.stringify(writes).includes(token),false);
    assert(!traffic.some(entry => entry.includes(encodeURIComponent(privatePhrase)) || entry.includes(privatePhrase)));
  } finally {
    await browser.close();
  }
});

test("saved insertions pin boundaries, preserve manual edits and recheck permission/version",{timeout:60_000},async()=>{
 const initial={format:"pressprout.blocks",version:1,blocks:[1,2,3].map(n=>({id:id(n),type:"core.paragraph",version:1,attrs:{text:`Original${n}`}})),opaque:{keep:"Exact"}};
 const article={content_id:id(20),locale:"uk",title:"Saved",version:7,draft_revision:4};
 const session={username:"translator",role:"translator",site_id:id(21),user_id:id(22),locale:"uk",capabilities:["content","seo"],ai_insertions:true};
 const {outputFiles}=await build({stdin:{contents:`
 import React,{useState} from "react";import{createRoot}from"react-dom/client";import{AIInsertions}from"./src/ai-insertions";
 import{DeskLanguageProvider,DeskLanguageSelect}from"./src/desk-language";
 const initial=${JSON.stringify(initial)};
 function Harness(){const[body,setBody]=useState(JSON.stringify(initial));const[title,setTitle]=useState("Manual title");return <main>
 <DeskLanguageSelect/>
 <label>Working title<input value={title} onChange={e=>setTitle(e.target.value)}/></label>
 <textarea aria-label="Working body" value={body} onChange={e=>setBody(e.target.value)}/>
 <AIInsertions article={${JSON.stringify(article)}} session={${JSON.stringify(session)}} body={body} disabled={false} apply={setBody}/></main>}
 createRoot(document.getElementById("root")).render(<DeskLanguageProvider><Harness/></DeskLanguageProvider>);`,loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url))},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
 const requests=[];let currentSession=session,currentVersion=7,delayed=false,release;
 const server=createServer(async(req,res)=>{
  if(req.url==="/bundle.js"){res.setHeader("Content-Type","application/javascript");res.end(outputFiles[0].text);return;}
  if(!req.url.startsWith("/api/")){res.setHeader("Content-Type","text/html");res.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
  let raw="";for await(const chunk of req)raw+=chunk;
  requests.push({url:req.url,method:req.method,tag:req.headers["if-match"],body:raw?JSON.parse(raw):undefined});res.setHeader("Content-Type","application/json");
  if(req.url.endsWith("/ai-insertions")){
   if(delayed)await new Promise(resolve=>release=resolve);
   res.end(JSON.stringify({revision:4,blocks:[{kind:"paragraph",text:"First addition"},{kind:"heading",text:"Second heading"},{kind:"paragraph",text:"Declined addition"}]}));
  }else if(req.url.endsWith("/session"))res.end(JSON.stringify(currentSession));
  else res.end(JSON.stringify({...article,version:currentVersion}));
 });
 await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
 const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
 try{
  const page=await browser.newPage({locale: "en-US"});page.setDefaultTimeout(5000);
  const open=async position=>{await page.goto(`http://127.0.0.1:${server.address().port}`);await page.getByText("Insert text with AI",{exact:true}).click();await page.getByLabel("Insertion brief",{exact:true}).fill("Write a short addition in Ukrainian");await page.getByLabel("Insertion point",{exact:true}).selectOption(position);};
  const propose=()=>page.getByRole("button",{name:"Share brief and propose inserted text",exact:true}).click();
  const accept=()=>page.getByRole("button",{name:"Insert selected text into form",exact:true});
  await open(`after:${id(1)}`);await propose();await page.getByRole("region",{name:"Review insertion proposal"}).waitFor();
  assert.deepEqual(requests[0],{url:`/api/v1/content/${article.content_id}/ai-insertions`,method:"POST",tag:'"7"',body:{brief:"Write a short addition in Ukrainian"}});
  const changed=structuredClone(initial);changed.blocks[2].attrs.text="My unrelated manual edit";
  await page.getByLabel("Working body",{exact:true}).fill(JSON.stringify(changed));await page.getByLabel("Working title",{exact:true}).fill("Keep title");
  await page.getByLabel("Use proposed heading 2",{exact:true}).check();await page.getByLabel("Use proposed paragraph 1",{exact:true}).check();
  const summary=page.getByText("Insert text with AI",{exact:true});
  await summary.click();await accept().waitFor({state:"hidden"});await summary.click();await accept().waitFor();
  assert.equal(requests.length,1);
  await page.getByRole("button",{name:"Dismiss proposed paragraph 3",exact:true}).click();
  await page.getByLabel("Interface language",{exact:true}).selectOption("uk");
  assert.equal(await page.getByLabel("Місце вставлення",{exact:true}).inputValue(), `after:${id(1)}`);
  assert.equal(await page.getByLabel("Завдання для вставлення",{exact:true}).inputValue(), "Write a short addition in Ukrainian");
  assert.equal(await page.getByLabel("Використати запропонований заголовок 2",{exact:true}).isChecked(), true);
  assert.equal(await page.getByText("Second heading",{exact:true}).getAttribute("lang"), article.locale);
  assert.equal(await page.getByRole("region",{name:"Пропозиція для вставлення 3",exact:true}).count(), 0);
  await page.getByRole("button",{name:"Вставити вибраний текст у форму",exact:true}).click();
  await page.getByRole("status").filter({hasText:"Вибраний текст вставлено до робочої версії."}).waitFor();
  await page.getByLabel("Мова інтерфейсу",{exact:true}).selectOption("en");
  await page.getByRole("status").filter({hasText:"Selected text inserted"}).waitFor();
  const staged=JSON.parse(await page.getByLabel("Working body",{exact:true}).inputValue());
  assert.deepEqual(staged.blocks.map(b=>b.attrs.text),["Original1","First addition","Second heading","Original2","My unrelated manual edit"]);
  assert.equal(staged.blocks[2].attrs.level,2);assert.equal(new Set(staged.blocks.map(b=>b.id)).size,5);assert.deepEqual(staged.opaque,initial.opaque);
  assert.equal(await page.getByLabel("Working title",{exact:true}).inputValue(),"Keep title");assert.equal(requests.some(r=>r.method==="PUT"),false);

  delayed=true;await open("end");await propose();
  const appended=structuredClone(initial);appended.blocks.push({id:id(99),type:"core.paragraph",version:1,attrs:{text:"Manual appended end"}});
  await page.getByLabel("Working body",{exact:true}).fill(JSON.stringify(appended));release();
  await page.getByRole("region",{name:"Review insertion proposal"}).waitFor();await page.getByText(/insertion boundary changed/).waitFor();assert.equal(await accept().isDisabled(),true);delayed=false;

  for(const revoke of ["permission","version"]){
   currentSession=session;currentVersion=7;await open("beginning");await propose();await page.getByLabel("Use proposed paragraph 1",{exact:true}).check();
   if(revoke==="permission")currentSession={...session,ai_insertions:false};else currentVersion=8;
   await accept().click();await page.getByRole("alert").waitFor();assert.equal(await page.getByLabel("Working body",{exact:true}).inputValue(),JSON.stringify(initial));
  }
 }finally{release?.();await browser.close();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
});

test("saved article stages AI paragraph, search description and library image in one ordinary save", {timeout:60_000}, async () => {
  const session = {site_id:id(21), user_id:id(22), username:"translator", role:"translator", locale:"uk", capabilities:["content","seo"],
    ai_insertions:true, ai_assistance:true, ai_media_suggestions:true, ai_writing_guides:true, public_origin:"http://public.localhost"};
  const type = {type_id:id(23), key:"article", label:"Article"};
  const original = {id:id(24), type:"core.paragraph", version:1, attrs:{text:"Початковий абзац читальної зали."}};
  const article = {content_id:id(20), type_id:type.type_id, locale:"uk", title:"Читальна зала", slug:"reading-room",
    version:7, draft_revision:4, published_revision:4, visibility:"public", path:"/uk/reading-room", schema_version:1, values:[],
    body:{format:"pressprout.blocks", version:1, seo:{title:"Назва для пошуку",description:"Початковий опис."}, blocks:[original]}};
  const image = {file_id:id(25), version_id:id(26), name:"Reading room.jpg", detected_type:"image/jpeg",
    editorial:true, inline_rendition:true};
  const paragraph = "Спокійне читання біля великого вікна.";
  const description = "Світла читальна зала бібліотеки.";
  const alt = "Книжкові полиці біля вікна";
  const articlePath = "/api/v1/content/" + article.content_id;
  const {outputFiles} = await buildDesk();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5_000);
    const requests = [];
    let saved = article;
    await page.route("http://desk.localhost/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      requests.push({path,method,tag:request.headers()["if-match"],body:request.postDataJSON()});
      if (path === "/api/v1/session") return route.fulfill({json:session});
      if (path === "/api/v1/ai/writing-guides/uk") return route.fulfill({json:{locale:"uk",version:2,instructions:"Вживайте прості речення."}});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) {
        return route.fulfill({json:{version:1, definition:{...type,fields:[]}}});
      }
      if (path === "/api/v1/content") return route.fulfill({json:{items:[saved]}});
      if (path === articlePath && method === "GET") return route.fulfill({json:saved});
      if (path === articlePath && method === "PUT") {
        saved = {...saved,...request.postDataJSON(),version:article.version+1,draft_revision:article.draft_revision+1};
        return route.fulfill({json:saved});
      }
      if (path === articlePath + "/ai-insertions") return route.fulfill({json:{revision:article.draft_revision,blocks:[{kind:"paragraph",text:paragraph}]}});
      if (path === articlePath + "/ai-suggestions") return route.fulfill({json:{revision:article.draft_revision,
        changes:[{field:"seo_description",value:description}]}});
      if (path === articlePath + "/ai-media-suggestions") return route.fulfill({json:{revision:article.draft_revision,placement:"inline",image}});
      if (path === "/api/v1/media/selections/summaries") return route.fulfill({json:{items:[image]}});
      return route.fulfill(method === "GET" ? {json:{items:[],layouts:[]}} : {status:404,json:{title:"Unexpected write"}});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const field = name => page.getByLabel(name,{exact:true});
    const status = text => page.getByRole("status").filter({hasText:text}).waitFor();
    const chooseGuide = async panel => {
      const controls = page.getByText(panel,{exact:true}).locator("..");
      await controls.getByRole("button",{name:"Preview writing guide",exact:true}).click();
      await controls.getByText("Вживайте прості речення.",{exact:true}).waitFor();
      const use = controls.getByRole("checkbox",{name:"Use this writing guide",exact:true});
      assert.equal(await use.isChecked(),false);
      await use.check();
    };
    await page.goto("http://desk.localhost/admin/");
    await page.getByRole("region",{name:"Articles",exact:true}).getByText(article.title,{exact:true}).click();
    const revisionDetails = page.locator(".ps-publish-revisions");
    await revisionDetails.locator("summary").click();
    await revisionDetails.locator("dl > div").filter({has:page.getByText("Draft revision",{exact:true})}).getByText("4",{exact:true}).waitFor();

    await page.getByText("Insert text with AI",{exact:true}).click();
    await field("Insertion point").selectOption("end");
    await field("Insertion brief").fill("Додай один абзац про читання.");
    await chooseGuide("Insert text with AI");
    await button("Share brief and propose inserted text").click();
    const insertion = page.getByRole("region",{name:"Review insertion proposal",exact:true});
    const phrases = "біля великого вікна\nбіля великих вікон\nлокальна фраза";
    await (await openPhraseCheck(insertion)).fill(phrases);
    await phraseResult(insertion,"Present","біля великого вікна").waitFor();
    await phraseResult(insertion,"Missing","біля великих вікон").waitFor();
    assert.equal(await button("Insert selected text into form").isDisabled(),true);
    await field("Use proposed paragraph 1").check();
    await button("Insert selected text into form").click();
    await status("Selected text inserted");

    await page.getByText("AI writing suggestions",{exact:true}).click();
    await page.getByRole("checkbox",{name:"Search description override",exact:true}).check();
    await field("Writing brief").fill("Напиши короткий опис читальної зали.");
    await chooseGuide("AI writing suggestions");
    await button("Share selected text and request suggestions").click();
    const suggestions = page.getByRole("region",{name:"Review AI suggestions",exact:true});
    await (await openPhraseCheck(suggestions)).fill("читальна зала\nчитальні зали\nлокальна фраза");
    await phraseResult(suggestions,"Present","читальна зала").waitFor();
    await phraseResult(suggestions,"Missing","читальні зали").waitFor();
    assert.equal(await page.getByRole("status").filter({hasText:"Search description override suggestion added"}).count(),0);
    await button("Use Search description override suggestion").click();
    await status("Search description override suggestion added");

    await page.getByText("Find an image with AI",{exact:true}).click();
    await field("Image-search brief").fill("Обери зображення читальної зали.");
    await field("Suggested image placement").selectOption("inline");
    await button("Share brief and filenames to find an image").click();
    await field("Suggested image alt text").fill(alt);
    await button("Append suggested inline image").click();
    await status("Suggested inline image appended");

    const writes = () => requests.filter(request => request.method === "PUT");
    const proposals = requests.filter(request => request.method === "POST");
    assert.deepEqual(proposals.map(({path,tag})=>[path,tag]),["/ai-insertions","/ai-suggestions","/ai-media-suggestions"]
      .map(endpoint=>[articlePath+endpoint,'"7"']));
    assert.deepEqual(proposals.map(request=>request.body.writing_guide_version),[2,2,undefined]);
    assert.equal(writes().length,0);
    assert.equal(saved,article);
    await button("Save draft").click();
    await status("Draft saved.");
    assert.equal(writes().length,1);
    const [{path,tag,body}] = writes();
    assert.equal(path,articlePath);
    assert.equal(tag,'"7"');
    assert.equal(body.title,article.title);
    assert.equal(body.slug,article.slug);
    assert.deepEqual(body.values,article.values);
    assert.deepEqual(body.body.seo,{title:article.body.seo.title,description});
    assert.deepEqual(body.body.blocks.map(block=>block.type),["core.paragraph","core.paragraph","core.image"]);
    assert.deepEqual(body.body.blocks[0],original);
    assert.equal(body.body.blocks[1].attrs.text,paragraph);
    assert.deepEqual(body.body.blocks[2].attrs,{version_id:image.version_id,alt,caption:""});
    assert.equal(new Set(body.body.blocks.map(block=>block.id)).size,3);
    assert.equal(saved.content_id,article.content_id);
    assert.equal(saved.draft_revision,5);
    assert.equal(saved.published_revision,4);
    await revisionDetails.locator("dl > div").filter({has:page.getByText("Draft revision",{exact:true})}).getByText("5",{exact:true}).waitFor();
    assert.equal(requests.filter(request => request.method === "POST").length,3);
    assert(!JSON.stringify(requests).includes("локальна фраза"));
  } finally {
    await browser.close();
  }
});

test("writing guide management compares stale edits and composition requires fresh locale-specific consent", {timeout:60_000}, async () => {
  const session = {site_id:id(31), user_id:id(32), username:"operator", role:"admin", capabilities:["content","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"], 
    ai_writing_guides:true,  public_origin:"http://public.localhost"};
  const type = {type_id:id(33), key:"article", label:"Article"};
  const guides = new Map([
    ["en",{locale:"en",version:0,instructions:""}],
    ["en-US",{locale:"en-US",version:3,instructions:"Use US English."}],
    ["uk",{locale:"uk",version:7,instructions:"Вживайте прості речення."}],
  ]);
  const canonical = locale => locale === "EN-us" ? "en-US" : locale;
  const {outputFiles} = await buildDesk();
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5_000);
    const writes = [], proposals = [];
    const traffic = [];
    page.on("request", request => traffic.push(request.url() + (request.postData() ?? "")));
    let active = session;
    let access = true;
    await page.route("http://desk.localhost/**",async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/session") return route.fulfill({json:active});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1,definition:{...type,fields:[]}}});
      if (path.startsWith("/api/v1/ai/writing-guides/")) {
        if (!access) return route.fulfill({status:403,json:{title:"Writing guide access denied."}});
        const requested = path.split("/").at(-1);
        const locale = canonical(requested);
        const guide = guides.get(locale);
        if (request.method() === "GET") return route.fulfill({json:requested === locale ? guide : {...guide,requested_locale:requested}});
        const tag = request.headers()["if-match"];
        const body = request.postDataJSON();
        writes.push({locale,tag,body});
        if (tag !== `"${guide.version}"`) return route.fulfill({status:412,json:{type:"urn:pressprout:problem:writing_guide_stale"}});
        const saved = {...guide,...body,version:guide.version+1};
        guides.set(locale,saved);
        return route.fulfill({json:saved});
      }
      if (path === "/api/v1/content/ai-compose") {
        const {draft_id,type_id,locale,writing_guide_version} = request.postDataJSON();
        proposals.push({locale,version:writing_guide_version});
        if (!access && writing_guide_version !== undefined) {
          return route.fulfill({status:403,json:{title:"Writing guide access denied."}});
        }
        if (writing_guide_version !== undefined && writing_guide_version !== guides.get(canonical(locale)).version) {
          return route.fulfill({status:412,json:{type:"urn:pressprout:problem:writing_guide_stale"}});
        }
        return route.fulfill({json:{draft_id,type_id,locale:canonical(locale),requested_locale:locale,title:"Draft idea",blocks:[{kind:"paragraph",text:"Draft text"}]}});
      }
      return route.fulfill({json:{items:[],layouts:[]}});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const field = name => page.getByLabel(name,{exact:true});
    const text = value => page.getByText(value,{exact:true});
    const use = page.getByRole("checkbox",{name:"Use this writing guide",exact:true});
    const save = button("Save writing guide");
    await page.goto("http://desk.localhost/admin/");
    await openMenuEntry(page, "Writing guides");
    await field("Guide locale").fill("en");
    await button("Load writing guide").click();
    await field("Writing guide instructions").fill("ї".repeat(2049));
    assert.equal(await save.isDisabled(),true);
    await text("Use at most 4096 UTF-8 bytes in the writing guide.").waitFor();
    const requestsBeforeSwitch = traffic.length;
    await field("Interface language").selectOption("uk");
    const instructions = field("Текст настанов");
    assert.equal(await instructions.inputValue(), "ї".repeat(2049));
    assert.equal(await instructions.getAttribute("lang"), "en");
    await text("Текст настанов може містити до 4096 байтів у кодуванні UTF-8.").waitFor();
    assert.equal(await button("Зберегти настанови").isDisabled(), true);
    await field("Мова інтерфейсу").selectOption("en");
    assert.equal(traffic.length, requestsBeforeSwitch);
    await field("Writing guide instructions").fill("Use short sentences.");
    await save.click();
    await text("Writing guide saved.").waitFor();
    assert.deepEqual(writes[0],{locale:"en",tag:'"0"',body:{instructions:"Use short sentences."}});
    guides.set("en",{locale:"en",version:2,instructions:"Avoid jargon."});
    await field("Writing guide instructions").fill("Use plain words.");
    await save.click();
    await text("The saved writing guide changed. Reload it to compare with your unsaved instructions.").waitFor();
    assert.equal(await save.isDisabled(),true);
    await field("Interface language").selectOption("uk");
    await text("Збережені настанови змінилися. Завантажте їх знову, щоб порівняти зі своїми правками.").waitFor();
    await button("Завантажити настанови знову").click();
    await text("Avoid jargon.").waitFor();
    assert.equal(await text("Avoid jargon.").getAttribute("lang"), "en");
    await field("Мова інтерфейсу").selectOption("en");
    assert.equal(await field("Writing guide instructions").inputValue(),"Use plain words.");
    await field("Writing guide instructions").fill("");
    await save.click();
    await text("Writing guide cleared.").waitFor();
    assert.deepEqual(writes.at(-1),{locale:"en",tag:'"2"',body:{instructions:""}});

    active = {...session, capabilities:session.capabilities.filter(capability => capability !== "settings"), ai_composition:true};
    await reloadDesk(page);
    await button("New article").click();
    assert.equal(await menuEntry(page, "Writing guides").count(),0);
    await text("Compose with AI").click();
    await field("Locale").fill("uk");
    await button("Preview writing guide").click();
    await text("Вживайте прості речення.").waitFor();
    assert.equal(await use.isChecked(),false);
    await use.check();
    await field("Title").fill("Ручна назва");
    await field("Composition brief").fill("Запропонуй вступ.");
    guides.set("uk",{locale:"uk",version:8,instructions:"Короткий вступ без жаргону."});
    await button("Share brief and compose proposal").click();
    await text("The writing guide changed. Refresh and review it before choosing it again.").waitFor();
    assert.equal(await field("Title").inputValue(),"Ручна назва");
    await button("Refresh writing guide").click();
    await text("Короткий вступ без жаргону.").waitFor();
    assert.equal(await use.isChecked(),false);
    await use.check();
    await button("Share brief and compose proposal").click();
    await page.getByRole("region",{name:"Review composition proposal",exact:true}).waitFor();
    const phrase = await openPhraseCheck(page);
    await phrase.fill("Draft idea\nDraft texts\nprivate phrase");
    const composition = page.getByRole("region",{name:"Review composition proposal",exact:true});
    await phraseResult(composition,"Present","Draft idea").waitFor();
    assert.equal(await phraseResult(composition,"Missing","Draft texts").count(),2);
    assert.equal(await button("Add selected text to form").isDisabled(),true);
    assert.equal(await field("Title").inputValue(),"Ручна назва");
    const requestsBeforeReview = traffic.length;
    await field("Interface language").selectOption("uk");
    assert.equal(await field("Фрази для перевірки").inputValue(), "Draft idea\nDraft texts\nprivate phrase");
    assert.equal(await field("Фрази для перевірки").getAttribute("lang"), "uk");
    await field("Використати ці настанови").waitFor();
    assert.equal(await field("Використати ці настанови").isChecked(), true);
    assert.equal(await text("Відсутні фрази").count(), 2);
    await field("Мова інтерфейсу").selectOption("en");
    assert.equal(traffic.length, requestsBeforeReview);

    access = false;
    await button("Share brief and compose proposal").click();
    await text("Access changed. Refresh the writing guide to check whether you can still use it.").waitFor();
    assert.equal(await use.count(),0);
    assert.equal(await field("Title").inputValue(),"Ручна назва");
    await button("Refresh writing guide").click();
    await text("Writing guide access denied.").waitFor();
    access = true;
    await field("Locale").fill("EN-us");
    assert.equal(await phrase.count(),0);
    await button("Preview writing guide").click();
    await text("Writing guide for en-US · Version 3").waitFor();
    await text("Use US English.").waitFor();
    assert.equal(await use.isChecked(),false);
    await use.check();
    await field("Composition brief").fill("Propose a US English introduction.");
    await button("Share brief and compose proposal").click();
    await page.getByRole("region",{name:"Review composition proposal",exact:true}).waitFor();
    assert.equal(await phrase.inputValue(),"");
    await field("Locale").fill("en");
    await button("Preview writing guide").click();
    await text("There is no writing guide for en.").waitFor();
    assert.equal(await use.count(),0);
    await field("Composition brief").fill("Propose a short introduction.");
    await button("Share brief and compose proposal").click();
    await page.getByRole("region",{name:"Review composition proposal",exact:true}).waitFor();
    assert.deepEqual(proposals,[
      {locale:"uk",version:7},{locale:"uk",version:8},{locale:"uk",version:8},{locale:"EN-us",version:3},{locale:"en",version:undefined},
    ]);
    await (await openPhraseCheck(composition)).fill("Draft text\nprivate phrase");
    await phraseResult(composition,"Present","Draft text").waitFor();
    await field("Use proposed paragraph 1").check();
    await button("Add selected text to form").click();
    await page.getByRole("status").filter({hasText:"Selected text added to the form"}).waitFor();
    assert.equal(await field("Title").inputValue(),"Ручна назва");
    assert(!traffic.some(entry => entry.includes("private phrase")));
  } finally {
    await browser.close();
  }
});
