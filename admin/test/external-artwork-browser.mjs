import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

test("two tabs recover one approved artwork job and stage it in one ordinary draft save", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const contentPath = "/api/v1/content/" + id(1);
  const externalPath = contentPath + "/external-editorial";
  const generationPath = "/api/v1/media/image-generations";
  const mediaPath = "/api/v1/media/versions/" + id(11);
  const savedBody = {format:"pressprout.blocks",version:1,seo:{description:"Existing description"},blocks:[
    {id:id(2),type:"core.paragraph",version:1,attrs:{text:"First paragraph"}},
    {id:id(3),type:"core.paragraph",version:1,attrs:{text:"Second paragraph"}},
  ]};
  const type = {type_id:id(4),key:"article",label:"Article"};
  const original = {content_id:id(1),type_id:type.type_id,version:7,draft_revision:2,published_revision:1,
    title:"Reading room",locale:"en",slug:"room",body:savedBody,values:[],schema_version:1};
  const operator = {username:"operator",role:"admin",site_id:id(5),user_id:id(6),capabilities:["content","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],
    ai_image_generation:true,external_editorial:true,public_origin:"http://public.localhost"};
  const proposal = {artwork_brief:{brief:"A reading room with soft daylight.\nKeep the composition simple.",placement:"inline"}};
  const image = {file_id:id(12),version_id:id(11),name:"Approved image.jpg",detected_type:"image/jpeg",editorial:false};
  let saved = original, grant, held, decision = "", job, prepared = false, jpeg;
  let creationCount = 0, looks = 0;
  const writes = [];
  const scopedJobs = [];
  const previewReads = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale: "en-US"});
    await context.route(origin + "/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname, method = request.method();
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (method !== "GET") writes.push({path,method,tag:request.headers()["if-match"],body:request.postDataJSON()});
      if (path === "/api/v1/session") {
        const role = request.headers()["x-fixture-account"];
        const session = role === "translator" ? {...operator,role:"translator",user_id:id(8),capabilities:["content","seo"],ai_image_generation:false} :
          role === "without-provider" ? {...operator,ai_image_generation:false} : operator;
        return route.fulfill({json:session});
      }
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1,definition:{...type,fields:[]}}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:[saved]}});
      if (path === contentPath && method === "GET") return route.fulfill({json:saved});
      if (path === contentPath && method === "PUT") {
        saved = {...saved,...request.postDataJSON(),version:8,draft_revision:3};
        grant = {...grant, active:false};
        return route.fulfill({json:saved});
      }
      if (path === externalPath && method === "GET") return route.fulfill({json:{grant:grant ?? null,proposal:held ?? null,artwork_decision:decision}});
      if (path === externalPath && method === "POST") {
        grant = {id:id(20 + looks++),content_id:id(1),version:saved.version,revision:saved.draft_revision,
          active:true,expires_at:new Date(Date.now()+300_000).toISOString(),...request.postDataJSON()};
        held = null;
        decision = "";
        return route.fulfill({status:201,json:{grant,proposal:null,token:"synthetic-token"}});
      }
      if (path === externalPath + "/" + grant?.id + "/artwork/dismiss" && method === "POST") {
        decision = "dismissed";
        return route.fulfill({status:204});
      }
      if (path === externalPath + "/" + grant?.id + "/artwork/approve" && method === "POST") {
        if (decision === "dismissed") return route.fulfill({status:409,json:{title:"Artwork already dismissed"}});
        if (decision === "approved") return route.fulfill({status:200,json:job});
        decision = "approved";
        creationCount++;
        job = {id:grant.id,state:"queued",model:"fixture",created_at:"2026-11-25T00:00:00Z",updated_at:"2026-11-25T00:00:00Z"};
        return route.fulfill({status:202,json:job});
      }
      if (path === generationPath && method === "GET") return route.fulfill({json:{items:job ? [job] : []}});
      if (path === generationPath + "/" + job?.id && method === "GET") {
        scopedJobs.push(job.id);
        return route.fulfill({json:job});
      }
      if (path === mediaPath + "/preview" && method === "GET") {
        previewReads.push(path);
        return route.fulfill({contentType:"image/jpeg",body:jpeg});
      }
      if (path === mediaPath + "/inline-rendition" && method === "PUT") {
        prepared = true;
        return route.fulfill({json:{inline_rendition:true}});
      }
      if (path === "/api/v1/media/selections/summaries") return route.fulfill({json:{items:
        url.searchParams.get("ids") === image.version_id ? [{...image,inline_rendition:prepared}] : []}});
      return route.fulfill(method === "GET" ? {json:{items:[],layouts:[]}} : {status:404,json:{title:"Unexpected write"}});
    });

    const open = async page => {
      page.setDefaultTimeout(6_000);
      await page.goto(origin + "/admin/");
      await page.getByRole("region",{name:"Articles",exact:true}).getByText(original.title,{exact:true}).click();
      await page.getByLabel("Title",{exact:true}).waitFor();
    };
    const button = (page,name) => page.getByRole("button",{name,exact:true});
    const text = (page,value) => page.getByText(value,{exact:true});
    const show = page => text(page,"External editorial client").click();
    const pull = page => button(page,"Refresh external proposal").click();
    const share = async (page,label) => {
      await page.getByLabel("Allow the client to propose an artwork brief",{exact:true}).check();
      await button(page,label).click();
      await text(page,"synthetic-token").waitFor();
      await button(page,"Hide external access token").click();
    };
    const brief = page => page.getByRole("region",{name:"Proposed artwork",exact:true});
    const imageRequest = page => page.getByRole("region",{name:"Approved artwork image generation",exact:true});
    const approved = "Approve and generate image";
    const [first,second,translator] = await Promise.all([context.newPage(),context.newPage(),context.newPage()]);
    await translator.setExtraHTTPHeaders({"x-fixture-account":"translator"});
    await open(translator);
    await show(translator);
    await button(translator,"Refresh external proposal").waitFor();
    assert.equal(await translator.getByLabel("Allow the client to propose an artwork brief",{exact:true}).count(),0);
    await translator.close();
    await second.setExtraHTTPHeaders({"x-fixture-account":"without-provider"});
    await Promise.all([open(first),open(second)]);
    jpeg = Buffer.from(await first.evaluate(() => {
      const canvas = document.createElement("canvas");
      canvas.width = 2;
      canvas.height = 2;
      return canvas.toDataURL("image/jpeg").split(",")[1];
    }),"base64");
    await show(first);
    await share(first,"Create external access token");
    assert.deepEqual(writes[0].body,{share_text:false,share_seo:false,share_media:false,share_artwork:true});
    held = proposal;
    await pull(first);
    await button(first,approved).waitFor();
    assert.equal(await brief(first).locator(".ps-ai-text").textContent(),proposal.artwork_brief.brief);
    const beforeProposalLanguage = writes.length;
    await first.getByLabel("Interface language",{exact:true}).selectOption("uk");
    const localizedArtwork = first.getByRole("region",{name:"Запропонована ілюстрація",exact:true});
    await localizedArtwork.getByText("Запропоноване розміщення в тексті статті",{exact:true}).waitFor();
    assert.equal(await localizedArtwork.locator(".ps-ai-text").getAttribute("lang"),"en");
    assert.equal(await localizedArtwork.locator(".ps-ai-text").textContent(),proposal.artwork_brief.brief);
    assert(await button(first,"Схвалити й створити зображення").isEnabled());
    assert.equal(writes.length,beforeProposalLanguage);
    assert.equal(creationCount,0);
    await first.getByLabel("Мова інтерфейсу",{exact:true}).selectOption("auto");
    assert.equal(await first.getByText("Check exact phrases",{exact:true}).count(),0);
    await show(second);
    await button(second,"Dismiss artwork proposal").waitFor();
    assert.equal(await button(second,approved).count(),0);
    await button(second,"Dismiss artwork proposal").click();
    await text(second,"Artwork proposal dismissed.").waitFor();
    await button(first,approved).click();
    await text(first,"Artwork proposal dismissed.").waitFor();
    assert.equal(creationCount,0);
    await first.getByLabel("Interface language",{exact:true}).selectOption("uk");
    await text(first,"Пропозицію ілюстрації відхилено.").waitFor();
    assert.equal(await button(first,"Схвалити й створити зображення").count(),0);
    await first.getByLabel("Мова інтерфейсу",{exact:true}).selectOption("auto");
    await share(first,"Discard proposal and replace external access token");
    const approvedID = grant.id;
    held = proposal;
    await pull(first);
    await second.setExtraHTTPHeaders({});
    await open(second);
    await show(second);
    await button(first,approved).click();
    await imageRequest(first).getByRole("heading",{name:"Queued",exact:true}).waitFor();
    await button(second,approved).click();
    await imageRequest(second).getByRole("heading",{name:"Queued",exact:true}).waitFor();
    const approvals = writes.filter(write=>write.path.endsWith("/artwork/approve"));
    assert.equal(approvals.length,3);
    assert(approvals.every(write=>write.method==="POST" && write.tag==='"7"' && Object.keys(write.body).length===0));
    assert.equal(creationCount,1);
    assert.equal(saved.draft_revision,2);
    assert.equal(saved.published_revision,1);
    assert.deepEqual(previewReads,[]);
    await open(first);
    await button(first,"Review last approved artwork").click();
    await imageRequest(first).getByRole("heading",{name:"Queued",exact:true}).waitFor();
    assert(scopedJobs.length>=3 && scopedJobs.every(read=>read===approvedID));
    assert.equal(await imageRequest(first).getByRole("button",{name:"Generate private image",exact:true}).count(),0);
    job = {...job,state:"completed",version_id:image.version_id};
    await button(imageRequest(first),"Refresh image request").click();
    await button(first,"Preview generated image").click();
    const shown = imageRequest(first).getByRole("img");
    await shown.waitFor();
    assert.equal(await shown.evaluate(async item=>{await item.decode();return item.naturalWidth;}),2);
    assert.deepEqual(previewReads,[mediaPath + "/preview"]);
    const placement = imageRequest(first).getByRole("combobox",{name:"Illustration placement",exact:true});
    assert.equal(await placement.inputValue(),"");
    assert.equal(await placement.getByRole("option",{name:"Featured image",exact:true}).count(),0);
    assert.equal(await button(first,"Use this placement").isDisabled(),true);
    assert.equal(await button(first,"Prepare inline rendition").isDisabled(),true);
    await placement.selectOption("after:" + id(2));
    await button(first,"Use this placement").click();
    await button(first,"Prepare inline rendition").click();
    await first.getByLabel("Generated image alt text",{exact:true}).fill("Sunlight in the reading room");
    await first.getByLabel("Generated image caption",{exact:true}).fill("A quiet afternoon");
    await button(first,"Insert generated image").click();
    await text(first,"Image inserted in the working draft. Use Save draft to keep it.").waitFor();
    assert.equal(writes.filter(write=>write.path===contentPath).length,0);
    assert.equal(writes.filter(write=>write.path===generationPath).length,0);
    await button(first,"Save draft").click();
    await text(first,"Draft saved.").waitFor();
    const saves = writes.filter(write=>write.path===contentPath);
    assert.equal(saves.length,1);
    assert.equal(saves[0].tag,'"7"');
    assert.equal(saved.body.blocks[1].type,"core.image");
    assert.deepEqual(saved.body.blocks[1].attrs,{version_id:image.version_id,alt:"Sunlight in the reading room",
      caption:"A quiet afternoon"});
    assert.deepEqual(saved.body.blocks.filter(block=>block.type!=="core.image"),savedBody.blocks);
    assert.deepEqual(saved.body.seo,savedBody.seo);
    assert.equal(saved.published_revision,1);
    assert.equal(writes.filter(write=>write.path.endsWith("/publication")).length,0);
    await open(first);
    await button(first,"Review last approved artwork").click();
    await imageRequest(first).getByRole("heading",{name:"Completed",exact:true}).waitFor();
    assert.equal(await imageRequest(first).getByRole("combobox",{name:"Illustration placement",exact:true}).inputValue(),"");
    assert.equal(creationCount,1);
  } finally {
    await browser.close();
  }
});
