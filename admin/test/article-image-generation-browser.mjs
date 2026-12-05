import assert from "node:assert/strict";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const articleDocument = {format:"pressprout.blocks", version:1, seo:{title:"Search title"}, blocks:[
  {id:id(4), type:"core.paragraph", version:1, attrs:{text:"First paragraph"}},
  {id:id(5), type:"core.paragraph", version:1, attrs:{text:"Second paragraph"}},
  {id:id(13), type:"core.paragraph", version:1, attrs:{text:"Final paragraph"}},
]};
const article = {content_id:id(1), type_id:id(12), version:3, draft_revision:2, locale:"en", title:"Saved article",
  slug:"saved-article", body:articleDocument, values:{}, schema_version:1, featured_image_version_id:id(6)};
const session = {site_id:id(2), user_id:id(3), username:"operator", role:"operator", locale:article.locale, content_id:article.content_id,
  capabilities:["content","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],  ai_image_generation:true};
const initial = {title:"Working title", body:JSON.stringify(articleDocument), featuredImage:id(6)};
const image = {file_id:id(7), version_id:id(8), name:"Generated.png", detected_type:"image/png", bytes:512, editorial:false};
const generationPath = "/api/v1/media/image-generations";
const contentPath = `/api/v1/content/${article.content_id}`;

async function editorBundle() {
  const {outputFiles} = await build({stdin:{contents:`
    import React, {useState} from "react";
    import {createRoot} from "react-dom/client";
    import {ArticleImageGeneration} from "./src/article-image-generation";
    import {DeskLanguageProvider, DeskLanguageSelect} from "./src/desk-language";

    function Harness() {
      const [draft,setDraft] = useState(${JSON.stringify(initial)});
      return <>
        <DeskLanguageSelect/>
        <label>Current cover<input aria-label="Current cover" value={draft.featuredImage} onChange={event=>setDraft({...draft,featuredImage:event.target.value})}/></label>
        <label>Current body<textarea aria-label="Current body" value={draft.body} onChange={event=>setDraft({...draft,body:event.target.value})}/></label>
        <ArticleImageGeneration article={${JSON.stringify(article)}} session={${JSON.stringify(session)}} draft={draft} disabled={false}
          apply={next=>setDraft(previous=>({...previous,...next}))}/>
      </>;
    }
    createRoot(document.getElementById("root")).render(<DeskLanguageProvider><Harness/></DeskLanguageProvider>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))},
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  return outputFiles[0].text;
}

test("generated article images require explicit preparation and staging against a current target", {timeout:60_000}, async () => {
  const bundle = await editorBundle();
  const server = createServer((request,response) => {
    if (request.url === "/bundle.js") {
      response.writeHead(200, {"Content-Type":"application/javascript"}).end(bundle);
      return;
    }
    response.writeHead(200, {"Content-Type":"text/html"}).end('<div id="root"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise((resolve,reject) => server.once("error",reject).listen(0,"127.0.0.1",resolve));
  let browser, completeGeneration;
  try {
    browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    const recent = [];
    const generationRequests = [];
    const renditionRequests = [];
    const rejectedRequests = [];
    let media = image;
    let currentSession = session;
    let savedArticle = article;
    let waitForGeneration, waitForRefresh;
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const method = request.method();
      if (path === generationPath && method === "GET") return route.fulfill({json:{items:recent}});
      if (path === generationPath && method === "POST") {
        const payload = request.postDataJSON();
        generationRequests.push(payload);
        const version = generationRequests.length === 1 ? image : {...image, version_id:id(9)};
        const job = {id:payload.request_id, state:"completed", version_id:version.version_id, model:"local-image-model",
          created_at:"2026-11-24T12:00:00Z", updated_at:"2026-11-24T12:00:00Z"};
        if (waitForGeneration) await waitForGeneration;
        recent.unshift(job);
        media = version;
        return route.fulfill({status:202,json:job});
      }
      if (method === "GET") {
        const selected = recent.find(job=>path === generationPath + "/" + job.id);
        if (selected) {
          if (waitForRefresh) await waitForRefresh;
          return route.fulfill({json:selected});
        }
        if (path === "/api/v1/session") return route.fulfill({json:currentSession});
        if (path === contentPath) return route.fulfill({json:savedArticle});
        if (path === "/api/v1/media/selections/summaries") {
          return route.fulfill({json:{items:url.searchParams.get("ids") === media.version_id ? [media] : []}});
        }
      }
      const rendition = path.match(/^\/api\/v1\/media\/versions\/([^/]+)\/(featured|inline)-rendition$/);
      if (method === "PUT" && rendition?.[1] === media.version_id) {
        const payload = request.postDataJSON();
        renditionRequests.push({kind:rendition[2], payload});
        media = {...media,[`${rendition[2]}_rendition`]:true};
        return route.fulfill({json:media});
      }
      rejectedRequests.push({path, method});
      return route.fulfill({status:404,json:{detail:"Unexpected request"}});
    });

    await page.goto(`http://127.0.0.1:${server.address().port}`);
    const button = name => page.getByRole("button",{name,exact:true});
    const body = page.getByLabel("Current body",{exact:true});
    const cover = page.getByLabel("Current cover",{exact:true});
    const placement = page.getByRole("combobox",{name:/^Illustration placement/});
    const review = page.getByRole("region",{name:"Place generated image",exact:true});
    const alert = page.getByRole("alert");
    const enabled = name => page.getByRole("button",{name,exact:true}).and(page.locator(":enabled"));
    const open = async () => {
      await page.getByText("Generate a private image with AI",{exact:true}).click();
      await page.getByRole("heading",{name:"Recent image requests",exact:true}).waitFor();
    };
    const submit = async brief => {
      waitForGeneration = new Promise(resolve => {completeGeneration=resolve;});
      await page.getByLabel("Image brief",{exact:true}).fill(brief);
      const request = page.waitForRequest(request=>request.method()==="POST" && new URL(request.url()).pathname===generationPath);
      await button("Generate private image").click();
      await request;
    };
    const finish = async () => {
      completeGeneration();
      await review.waitFor();
    };
    const prepare = async kind => {
      const response = page.waitForResponse(response=>response.url().endsWith(`/${kind}-rendition`) && response.request().method()==="PUT");
      await button(`Prepare ${kind} rendition`).click();
      assert.equal((await response).ok(),true);
      await review.getByRole("status").filter({hasText:`Public ${kind} rendition prepared`}).waitFor();
    };

    await open();
    await placement.selectOption(`after:${articleDocument.blocks[0].id}`);
    const inlineBrief = "A botanical illustration of an oak leaf";
    await submit(inlineBrief);
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    const translatedBrief = page.getByLabel("Завдання для створення зображення",{exact:true});
    assert.equal(await translatedBrief.inputValue(),inlineBrief);
    assert.equal(await translatedBrief.getAttribute("lang"),"en");
    assert.equal(generationRequests.length,1);
    const working = structuredClone(articleDocument);
    working.blocks[1].attrs.text = "Edited while the image was being generated";
    await body.fill(JSON.stringify(working));
    completeGeneration();
    await page.getByRole("heading",{name:"Завершено",exact:true}).waitFor();
    assert.equal(await page.getByRole("combobox",{name:"Місце розміщення ілюстрації",exact:true}).inputValue(),
      `after:${articleDocument.blocks[0].id}`);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    await review.waitFor();
    assert.deepEqual(Object.keys(generationRequests[0]).sort(),["brief","request_id"]);
    assert.equal(generationRequests[0].brief,inlineBrief);
    assert.equal(renditionRequests.length,0);
    assert.deepEqual(JSON.parse(await body.inputValue()),working);

    await prepare("inline");
    assert.deepEqual(JSON.parse(await body.inputValue()),working);
    const insert = button("Insert generated image");
    assert.equal(await insert.isDisabled(),true);
    const alt = page.getByLabel("Generated image alt text",{exact:true});
    const decorative = page.getByRole("checkbox",{name:"Generated image is decorative",exact:true});
    await decorative.check();
    await enabled("Insert generated image").waitFor();
    await decorative.uncheck();
    assert.equal(await insert.isDisabled(),true);
    await alt.fill("Lobed green oak leaf");
    const caption = page.getByRole("textbox",{name:/^Generated image caption/});
    await caption.fill("An oak leaf in late summer");
    await enabled("Insert generated image").waitFor();
    // Refreshing a finished job must keep a placement review the operator is typing.
    let finishRefresh;
    waitForRefresh = new Promise(resolve => {finishRefresh=resolve;});
    const refreshing = page.waitForRequest(request=>request.url().endsWith("/" + generationRequests[0].request_id));
    await button("Refresh image request").click();
    await refreshing;
    assert.equal(await caption.inputValue(),"An oak leaf in late summer");
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await page.getByRole("region",{name:"Розмістити створене зображення",exact:true}).waitFor();
    assert.equal(await page.getByLabel("Підпис створеного зображення",{exact:true}).inputValue(),"An oak leaf in late summer");
    assert.equal(await page.getByLabel("Альтернативний текст створеного зображення",{exact:true}).inputValue(),"Lobed green oak leaf");
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    finishRefresh();
    waitForRefresh = undefined;
    await enabled("Insert generated image").waitFor();
    assert.equal(await alt.inputValue(),"Lobed green oak leaf");
    const changedAnchor = structuredClone(working);
    changedAnchor.blocks.shift();
    await body.fill(JSON.stringify(changedAnchor));
    assert.equal(await insert.isDisabled(),true);
    assert.deepEqual(JSON.parse(await body.inputValue()),changedAnchor);
    await placement.selectOption(`after:${working.blocks[1].id}`);
    await button("Use this placement").click();
    await alt.fill("Lobed green oak leaf");
    await caption.fill("An oak leaf in late summer");
    await insert.click();
    await page.waitForFunction(() => JSON.parse(document.querySelector('[aria-label="Current body"]').value).blocks.some(block=>block.type==="core.image"));
    const inserted = JSON.parse(await body.inputValue());
    assert.deepEqual(inserted.seo,working.seo);
    assert.deepEqual(inserted.blocks[0],working.blocks[1]);
    assert.equal(inserted.blocks[1].type,"core.image");
    assert.deepEqual(inserted.blocks[1].attrs,{version_id:image.version_id,alt:"Lobed green oak leaf",caption:"An oak leaf in late summer"});
    assert.deepEqual(inserted.blocks.slice(2),[working.blocks[2]]);
    assert.equal(await cover.inputValue(),initial.featuredImage);
    assert.equal(generationRequests.length,1);

    await button("Start a new image request").click();
    await placement.selectOption("featured");
    await submit("A wide illustration of an oak tree");
    const competingCover = id(10);
    await cover.fill(competingCover);
    await finish();
    const setCover = button("Set generated cover");
    assert.equal(await setCover.isDisabled(),true);
    assert.equal(await cover.inputValue(),competingCover);
    await button("Use this placement").click();
    await prepare("featured");
    assert.equal(await cover.inputValue(),competingCover);

    for (const stale of ["session","grant","revision"]) {
      if (stale === "session") currentSession = {...session,user_id:id(11)};
      else if (stale === "grant") currentSession = {...session,capabilities:session.capabilities.filter(capability => capability !== "media")};
      else savedArticle = {...article,draft_revision:article.draft_revision+1};
      await setCover.click();
      await alert.filter({hasText:stale==="revision" ? /saved article/i : /session/i}).waitFor();
      assert.equal(await cover.inputValue(),competingCover);
      assert.deepEqual(JSON.parse(await body.inputValue()),inserted);
      currentSession = session;
      savedArticle = article;
    }
    await setCover.click();
    await page.waitForFunction(expected=>document.querySelector('[aria-label="Current cover"]').value===expected,id(9));
    assert.deepEqual(JSON.parse(await body.inputValue()),inserted);
    const completedRequest = generationRequests.at(-1).request_id;
    const summary = page.getByText("Generate a private image with AI",{exact:true});
    await summary.click();
    await review.waitFor({state:"hidden"});
    await open();
    const selected = page.getByRole("region",{name:"Selected image request",exact:true});
    await selected.getByText(completedRequest,{exact:true}).waitFor();
    assert.equal(generationRequests.length,2);

    await page.reload();
    await open();
    await selected.getByText(completedRequest,{exact:true}).waitFor();
    await review.waitFor();
    assert.equal(await setCover.isDisabled(),true);
    await button("Use this placement").click();
    await setCover.click();
    await page.waitForFunction(expected=>document.querySelector('[aria-label="Current cover"]').value===expected,id(9));
    assert.equal(await body.inputValue(),initial.body);
    assert.deepEqual(renditionRequests,[{kind:"inline",payload:{enabled:true}},{kind:"featured",payload:{enabled:true}}]);
    assert.equal(generationRequests.length,2);
    assert.deepEqual(rejectedRequests,[]);
  } finally {
    completeGeneration?.();
    await browser?.close();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
  }
});
