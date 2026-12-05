import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";

test("article review, findings and policy keep populated actions together at every width", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const {outputFiles}=await build({absWorkingDir:root,plugins:[deskSassPlugin()],
    stdin:{resolveDir:root,loader:"tsx",contents:`import React from 'react';import {createRoot} from 'react-dom/client';
      import {ArticleReviews} from './src/editorial-review';import {ArticleQuality} from './src/content-quality';
      import {QualityPolicy} from './src/quality-policy';
      const editable=!location.search.includes('readonly');const article={content_id:'article',draft_revision:3,version:5};
      createRoot(document.getElementById('root')).render(<main className="ps-article-editor">
        <ArticleReviews article={article} session={{capabilities:[...(editable ? ["content"] : [])]}} blocked={false} initiallyOpen={true} onStale={async()=>{}}/>
        <ArticleQuality article={article} canEdit={editable} blocked={false} initiallyOpen={true}/>
        <QualityPolicy articleID="article" editable={editable}/></main>);`},
    entryPoints:["styles/desk.scss","styles/_article-workflow.scss"],bundle:true,platform:"browser",format:"esm",write:false,
    jsx:"automatic",outdir:"workflow-test",external:["/admin/*"]});
  const javascript=outputFiles.find(file=>file.path.endsWith("stdin.js")).text;
  const css=outputFiles.filter(file=>file.path.endsWith(".css")).map(file=>file.text).join("\n");
  const origin="http://workflow.localhost",writes=[],errors=[];
  let state="pending",assignee="ada",readonly=false,requestOnly=false;
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage({viewport:{width:1440,height:1100},locale:"en-US"});
    page.on("pageerror",error=>errors.push(error.message));
    await page.route(origin+"/**",route=>{
      const request=route.request(),url=new URL(request.url()),path=url.pathname;
      if(path==="/")return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>'+css+'</style><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script>'});
      if(path==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:javascript});
      if(request.method()!=="GET")writes.push({path,body:request.postDataJSON(),version:request.headers()["if-match"]});
      if(path.endsWith("/decision")){state=request.postDataJSON().decision;return route.fulfill({json:{}});}
      if(path.endsWith("/comments"))return route.fulfill({json:request.method()==="GET"?{items:[{id:"comment",author_username:"ada",body:"Please check the image caption before publication.",created_at:"2026-11-27T09:00:00Z"}]}:{}});
      if(path.endsWith("/reviewers"))return route.fulfill({json:{items:[{id:"ada",username:"ada"}]}});
      if(path.endsWith("/reviews") && request.method()==="POST")return route.fulfill({json:{}});
      if(path.endsWith("/reviews") && requestOnly)return route.fulfill({json:{items:[]}});
      if(path.endsWith("/reviews"))return route.fulfill({json:{items:[{id:"review",content_id:"article",revision:3,current_revision:3,locale:"en",title:"Field guide",state,version:4,requester_username:"author",reviewer_username:"ada",requested_at:"2026-11-27T08:00:00Z",request_note:"Check the facts and image captions.",can_decide:!readonly,can_comment:!readonly}]}});
      if(path.endsWith("/previews"))return route.fulfill({json:{url:"https://preview.example/revision/3"}});
      if(path.includes("/revisions/"))return route.fulfill({json:{title:"Field guide",slug:"field-guide",body:[{type:"paragraph",text:"Saved revision."}],values:[]}});
      if(path.endsWith("/assignees"))return route.fulfill({json:{items:[{id:"ada",username:"ada"},{id:"sam",username:"sam"}]}});
      if(path.endsWith("/assignment")){assignee=request.postDataJSON().assignee_id;return route.fulfill({json:{}});}
      if(path.endsWith("/check"))return route.fulfill({json:{revision:3,created:0,reopened:0,resolved:0,retained:1,unchecked_links:0}});
      if(path.endsWith("/quality/policy"))return route.fulfill({json:{version:2,review_due_at:"2027-12-09T08:30:45.123456Z",translation_stale:true,source_content_id:"source",source_revision:2,current_source_revision:3}});
      if(path.endsWith("/quality"))return route.fulfill({json:{items:url.searchParams.get("state")==="resolved"?[]:[{id:"finding",content_id:"article",rule:"missing_alt",path:"body.image",occurrence:"image",state:"open",version:8,checked_revision:2,current_revision:3,assignee_id:assignee,assignee_username:assignee,can_assign:!readonly}]}});
      return route.fulfill({json:{items:[]}});
    });
    await page.goto(origin);
    await page.getByText("Inspect revision 3",{exact:true}).click();
    await page.getByText("Review comments",{exact:true}).click();
    await page.getByText("Change assignment",{exact:true}).click();
    await page.getByText("Review date and translation source",{exact:true}).click();
    await page.getByRole("button",{name:"Inspect source revision 3",exact:true}).click();
    await page.getByText("Source blocks and fields",{exact:true}).click();
    await page.getByText("Saved blocks and fields",{exact:true}).click();
    await page.getByLabel("Decision note",{exact:true}).fill("Please add a descriptive caption.");
    await page.locator(".ps-review-comment-form textarea").fill("I checked the saved revision.");
    const artifacts=process.env.PRESSPROUT_WORKFLOW_ARTIFACT_DIR;
    if(artifacts)await mkdir(artifacts,{recursive:true});
    for(const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1100});
      assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false,`overflow at ${width}`);
      const composer=await page.locator(".ps-review-comment-form textarea").boundingBox();
      assert.ok(composer.width<=705,`bounded composer at ${width}`);
      if(artifacts)await page.screenshot({path:join(artifacts,`workflow-${width}.png`),fullPage:true});
    }
    await page.getByRole("button",{name:"Add comment",exact:true}).click();
    await page.getByText("Comment added.",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Create revision preview",exact:true}).click();
    await page.getByRole("link",{name:"Open revision preview"}).waitFor();
    await page.getByRole("combobox",{name:"Assignee",exact:true}).selectOption("sam");
    await page.getByRole("button",{name:"Save assignment",exact:true}).click();
    await page.getByText("sam",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Check saved draft",exact:true}).click();
    await page.locator(".ps-workflow-receipt").filter({hasText:/0 new.*0 reopened.*0 resolved/}).waitFor();
    await page.getByRole("button",{name:"Acknowledge this source revision",exact:true}).click();
    await page.getByText("Source revision acknowledged.",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Request changes",exact:true}).click();
    await page.getByText("Review decision saved.",{exact:true}).waitFor();
    assert.equal(writes.find(item=>item.path.endsWith("/decision")).version,'"4"');
    assert.equal(writes.find(item=>item.path.endsWith("/assignment")).version,'"8"');
    assert.equal(writes.find(item=>item.path.endsWith("/quality/policy")).body.review_due_at,"2027-12-09T08:30:45.123456Z");
    assert.equal(writes.find(item=>item.path.endsWith("/comments")).body.body,"I checked the saved revision.");
    assert.ok(writes.find(item=>item.path.endsWith("/comments")).body.request_id);
    assert.equal(writes.some(item=>item.path==="/api/v1/content/article"),false);
    requestOnly=true;
    await page.goto(origin);
    await page.getByRole("combobox",{name:"Reviewer",exact:true}).selectOption("ada");
    await page.getByLabel("Review note",{exact:true}).fill("Check the updated facts.");
    await page.getByRole("button",{name:"Request review",exact:true}).click();
    await page.getByText("Review requested.",{exact:true}).waitFor();
    const request=writes.find(item=>item.path.endsWith("/reviews"));
    assert.equal(request.body.revision,3);
    assert.equal(request.body.reviewer_id,"ada");
    assert.equal(request.version,'"5"');
    requestOnly=false;readonly=true;
    await page.goto(origin+"/?readonly");
    await page.getByText("Review comments",{exact:true}).click();
    await page.getByText("Please check the image caption before publication.",{exact:true}).waitFor();
    assert.equal(await page.locator(".ps-review-comment-form,.ps-review-decision,.ps-finding-assignment").count(),0);
    assert.equal(await page.getByRole("button",{name:"Check saved draft",exact:true}).count(),0);
    await page.getByText("Review date and translation source",{exact:true}).click();
    await page.getByLabel("Next review due (UTC)",{exact:true}).waitFor();
    assert.equal(await page.getByRole("button",{name:"Save review date",exact:true}).count(),0);
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
