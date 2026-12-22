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
      const editable=!location.search.includes('readonly');const article={content_id:'article',draft_revision:3,version:5,body:{blocks:[{type:"core.section",id:"pin",attrs:{}},{type:"core.list",id:"list",attrs:{items:[{id:"row-b",content:[{type:"text",text:"Second label"}]},{id:"row-a",content:[{type:"text",text:"First label"}]}]}}]}};
      createRoot(document.getElementById('root')).render(<main className="ps-article-editor">
        <ArticleReviews article={article} session={{capabilities:[...(editable ? ["content"] : [])]}} blocked={false} initiallyOpen={true} onStale={async()=>{}}/>
        <ArticleQuality article={article} canEdit={editable} blocked={false} initiallyOpen={true}/>
        <QualityPolicy articleID="article" editable={editable}/></main>);`},
    entryPoints:["styles/desk.scss","styles/_article-workflow.scss"],bundle:true,platform:"browser",format:"esm",write:false,
    jsx:"automatic",outdir:"workflow-test",external:["/admin/*"]});
  const javascript=outputFiles.find(file=>file.path.endsWith("stdin.js")).text;
  const css=outputFiles.filter(file=>file.path.endsWith(".css")).map(file=>file.text).join("\n");
  const origin="http://workflow.localhost",writes=[],errors=[];
  let sourceState="visible";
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
      if(path.endsWith("/check"))return route.fulfill({json:{revision:3,created:0,reopened:0,resolved:0,retained:1,unchecked_links:0,unchecked_sections:1}});
      if(path.endsWith("/translations"))return route.fulfill({json:{items:[{content_id:"replacement",title:"Replacement",locale:"fr",draft_revision:6}]}});
      if(path.endsWith("/quality/policy") && request.method()==="GET" && sourceState!=="visible")
        return route.fulfill({json:{version:4,translation_stale:true,source_hidden:sourceState==="hidden",source_unavailable:sourceState==="retired"}});
      if(path.endsWith("/quality/policy"))return route.fulfill({json:{version:2,review_due_at:"2027-12-09T08:30:45.123456Z",translation_stale:true,source_content_id:"source",source_revision:2,current_source_revision:3}});
      if(path.endsWith("/quality"))return route.fulfill({json:{items:url.searchParams.get("state")==="resolved"?[]:[{id:"finding",content_id:"article",rule:"missing_alt",path:"body.image",occurrence:"image",state:"open",version:8,checked_revision:2,current_revision:3,assignee_id:assignee,assignee_username:assignee,can_assign:!readonly},{id:"inherited",content_id:"article",rule:"missing_alt",occurrence:"inherited-image",state:"open",version:1,checked_revision:3,current_revision:3,can_assign:false},...["row-a","row-b"].map(id=>({id,content_id:"article",rule:"broken_local_link",path:"/same",occurrence:id+"/hash",state:"open",version:1,checked_revision:3,current_revision:3,can_assign:false}))]}});
      return route.fulfill({json:{items:[]}});
    });
    await page.goto(origin);
    await page.getByText("Inspect revision 3",{exact:true}).click();
    await page.getByText("Review comments",{exact:true}).click();
    await page.getByText("Change assignment",{exact:true}).click();
    const repeated = page.locator(".ps-finding-list li").filter({hasText:"/same"});
    await repeated.nth(0).getByText("First label").waitFor();
    assert.equal(await page.locator(".ps-finding-list li").filter({hasText:"In a linked section"}).count(),1);
    await repeated.nth(1).getByText("Second label").waitFor();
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
    await page.locator(".ps-workflow-receipt").filter({hasText:/0 new.*0 reopened.*0 resolved.*1 linked sections unchecked/}).waitFor();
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
    readonly=false;
    sourceState="hidden";
    await page.goto(origin);
    await page.getByText("Review date and translation source",{exact:true}).click();
    await page.getByText("You do not have access to the source edition.").waitFor();
    assert.equal(await page.getByText("Find source editions").count(),0);
    sourceState="retired";
    await page.reload();
    await page.getByText("Review date and translation source",{exact:true}).click();
    await page.getByText("The source edition is in the trash.").waitFor();
    await page.getByText("Find source editions").click();
    await page.getByLabel("Source edition",{exact:true}).selectOption("replacement");
    await page.getByText("Inspect source revision 6").click();
    await page.getByText("Acknowledge this source revision").click();
    await page.getByText("Source revision acknowledged.").waitFor();
    assert.deepEqual(writes.at(-1).body,{source_content_id:"replacement",source_revision:6});
    assert.equal(writes.at(-1).version,'"4"');
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});

test("review drafts survive interrupted live history and assignments use the review version", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const {outputFiles}=await build({absWorkingDir:root,stdin:{resolveDir:root,loader:"tsx",contents:`
    import {createRoot} from "react-dom/client";
    import {ArticleReviews} from "./src/editorial-review";
    const root=createRoot(document.getElementById("root"));
    function render(revision) {
      root.render(<ArticleReviews article={{content_id:"article",draft_revision:revision,version:10}}
        session={{user_id:"author",capabilities:["content"]}} blocked={false} initiallyOpen={true} onStale={async()=>{}}/>);
    }
    addEventListener("storage", event=>render(Number(event.newValue)));
    render(3);`},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin="http://review.localhost";
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context=await browser.newContext({locale:"en-US"});
    let interrupted=false,eligible=false,assignment;
    const review={id:"r",revision:3,current_revision:3,content_id:"article",locale:"en",state:"pending",
      requester_id:"author",reviewer_id:"ada",reviewer_username:"Ada",version:4,can_comment:true,requested_at:"2026-11-27T08:00:00Z"};
    await context.route(origin+"/**",route=>{
      const request=route.request(),path=new URL(request.url()).pathname;
      if(path==="/")return route.fulfill({contentType:"text/html",body:'<div id="root"></div><script type="module" src="/bundle.js"></script>'});
      if(path==="/editor")return route.fulfill({contentType:"text/html",body:"Editor"});
      if(path==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
      if(path.endsWith("/reviews/3/assignment")){
        assignment={body:request.postDataJSON(),version:request.headers()["if-match"]};
        return route.fulfill({json:{}});
      }
      if(path.endsWith("/reviewers"))return route.fulfill({json:{items:eligible?[{id:"bea",username:"Bea"}]:[]}});
      if(path.endsWith("/reviews"))return interrupted ? route.abort() : route.fulfill({json:{items:[review]}});
      return route.fulfill({json:{items:[]}});
    });
    const page=await context.newPage(),editor=await context.newPage();
    await editor.goto(origin+"/editor");
    await page.goto(origin);
    await page.getByText("Review comments",{exact:true}).click();
    const field=page.getByLabel("Comment on this revision");
    await field.fill("Unsent feedback");
    await page.getByText("Editorial review",{exact:true}).click();
    await page.getByText("Editorial review",{exact:true}).click();
    assert.equal(await field.inputValue(),"Unsent feedback");
    Object.assign(review,{revision:4,current_revision:4,can_decide:true});
    await page.getByText("Refresh review history").click();
    await page.getByText("Reload draft",{exact:true}).waitFor();
    assert.equal(await page.getByText("Approve revision 4",{exact:true}).count(),0);
    assert.equal(await page.getByText("Request review",{exact:true}).count(),0);
    Object.assign(review,{revision:3,can_decide:false});
    interrupted=true;
    review.current_revision=4;
    await editor.evaluate(()=>localStorage.setItem("revision","4"));
    await page.locator(".ps-review-history > [role=alert]").waitFor();
    interrupted=false;
    await page.getByText("Refresh review history").click();
    await page.getByText("Review comments",{exact:true}).click();
    assert.equal(await field.inputValue(),"Unsent feedback");
    await page.getByText(/every future revision/).waitFor();
    await page.getByText(/No independent publisher/).waitFor();
    assert.equal(await page.getByText("Request review",{exact:true}).isDisabled(),true);
    eligible=true;
    await page.getByText("Retry reviewers").click();
    await page.getByRole("combobox").selectOption("bea");
    assert.equal(await page.getByText("Request review",{exact:true}).isEnabled(),true);
    review.current_revision=3;
    await page.reload();
    await page.getByRole("combobox").selectOption("bea");
    await page.getByText("Update reviewer").click();
    await page.getByText("Reviewer updated.").waitFor();
    assert.deepEqual(assignment,{body:{reviewer_id:"bea"},version:'"4"'});
    Object.assign(review,{state:"approved",reviewer_id:null,reviewer_username:null,decided_at:"2026-11-27T12:00:00Z",decided_by_username:"Bea"});
    await page.reload();
    await page.getByText(/Decision recorded by Bea/).waitFor();
  } finally {await browser.close();}
});

test("signed syndication drops a stale update preview when another session delivers a revocation", async () => {
  const root = fileURLToPath(new URL("../", import.meta.url));
  const {outputFiles} = await build({
    absWorkingDir: root, bundle: true, write: false, jsx: "automatic", format: "esm",
    stdin: {resolveDir: root, loader: "tsx", contents: `
      import {createRoot} from "react-dom/client";
      import {ArticleSyndication} from "./src/syndication";
      createRoot(document.getElementById("root")).render(
        <ArticleSyndication id="article" locale="en" canEdit disabled={false} onChanged={async () => {}}/>
      );`},
  });
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    const subscription = {state: "active", version: 2, proposal_kind: "update", proposal_state: "pending",
      latest_generation: 2, accepted_generation: 1, source_locale: "en", key_id: "a".repeat(64)};
    const writes = [];
    await page.route("http://review.localhost/**", route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (path === "/") return route.fulfill({contentType: "text/html", body: '<div id="root"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType: "text/javascript", body: outputFiles[0].text});
      if (request.method() === "GET") return route.fulfill({json: {subscription}});
      const input = request.postDataJSON();
      writes.push(input);
      if (input.operation === "preview" && input.expected_version !== subscription.version) {
        return route.fulfill({status:412, json:{title:"Preview again."}});
      }
      if (input.operation === "detach") {
        Object.assign(subscription, {version: 5, state: "detached", proposal_state: "accepted"});
        return route.fulfill({json: {subscription}});
      }
      if (input.operation === "preview-consent") return route.fulfill({json: {plan: {fingerprint: "renewal", entries: [{}]}}});
      if (input.operation === "consent") return route.fulfill({json: {subscription: {...subscription, version: 6, state: "active"}, draft: {revision: 8}}});
      if (input.operation === "preview") return route.fulfill({json: {subscription, plan: {fingerprint: "preview", entries: [{
        changes: [{path: "title", source_changed: true, local_changed: true, resolution: input.choices.title || "conflict",
          local_excerpt: "Local headline", incoming_excerpt: "Incoming headline"}],
      }]}}});
      return route.fulfill({json: {subscription: {...subscription, version: 4, state: "revoked", proposal_state: "accepted"}}});
    });
    await page.goto("http://review.localhost/");
    const toggle = page.getByText("Signed syndication", {exact: true});
    await toggle.click();
    const preview = page.getByRole("button", {name: "Preview proposal"});
    await preview.click();
    await page.getByText("Local headline").waitFor();
    await page.getByText("Incoming headline").waitFor();
    await page.getByLabel("Choice for title").selectOption("local");
    Object.assign(subscription, {version: 3, latest_generation: 3});
    await preview.click();
    await page.getByText(/Review generation 3 before continuing/).waitFor();
    await preview.click();
    await page.getByText("Incoming headline").waitFor();
    assert.equal(writes.at(-1).expected_version,3);
    assert.deepEqual(writes.at(-1).choices,{});
    await page.getByLabel("Choice for title").selectOption("local");
    await preview.click();
    await page.getByRole("button", {name: "Accept into draft", disabled: false}).waitFor();
    await toggle.click();
    Object.assign(subscription, {version: 3, latest_generation: 3, proposal_kind: "revocation"});
    await toggle.click();
    const revoke = page.getByRole("button", {name: "Accept revocation"});
    await revoke.waitFor();
    assert.equal(await page.getByText("Accept into draft").count(), 0);
    await revoke.click();
    await page.getByText("Revoked", {exact: true}).waitFor();
    assert.deepEqual(writes.at(-1), {operation: "accept", expected_version: 3});
    page.once("dialog", dialog => dialog.accept());
    await page.getByRole("button", {name: "Detach signed subscription"}).click();
    await page.getByText("Detached", {exact: true}).waitFor();
    const update = {format: "pressprout.syndication", version: 1, key_id: subscription.key_id, source_site_id: "site",
      source_content_id: "article", source_locale: "en", kind: "update", generation: 4};
    await page.getByLabel("Signed proposal", {exact: true}).setInputFiles({
      name: "signed.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(update)),
    });
    await page.getByLabel("Trusted source fingerprint").fill(subscription.key_id);
    await page.getByRole("button", {name: "Preview subscription"}).click();
    await page.getByRole("button", {name: "Renew subscription"}).click();
    await page.getByText("Draft revision 8 is ready for local review.").waitFor();
    assert.deepEqual(writes.at(-1), {operation: "consent", expected_version: 5, expected_plan: "renewal",
      choices: {}, update, trusted_key_id: subscription.key_id});
  } finally {
    await browser.close();
  }
});

test("history isolates text edits and identifies historical shared editions", async()=>{
  const root=fileURLToPath(new URL("../",import.meta.url));
  const {outputFiles}=await build({absWorkingDir:root,stdin:{resolveDir:root,loader:"tsx",contents:`
    import {createRoot} from "react-dom/client";
    import {History} from "./src/history";
    createRoot(document.getElementById("root")).render(<History article={window.article} layoutName={()=>""} />);
  `},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin="http://revisions.localhost";
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage();
    page.setDefaultTimeout(5000);
    const blocks=Array.from({length:100},(_,i)=>({id:String(i),version:1,type:"core.paragraph",attrs:{text:"Unchanged."}}));
    const article={content_id:"article",draft_revision:2,shared_edition_id:"new-edition",body:{blocks}};
    blocks[90].attrs.text="Due May 25.";
    const original={...structuredClone(article),revision:1,shared_edition_id:"old-edition",created_at:"2026-10-01T00:00:00Z"};
    original.body.blocks[3].attrs.text+=" Removed sentence.";
    original.body.blocks[90].attrs.text="Due May 22.";
    await page.route(origin+"/**",route=>{
      const path=new URL(route.request().url()).pathname;
      if(path==="/")return route.fulfill({contentType:"text/html",body:'<div id="root"></div><script>window.article='+JSON.stringify(article)+'</script><script type="module" src="/bundle.js"></script>'});
      if(path==="/bundle.js")return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
      return route.fulfill({json:path.endsWith("/1")?original:{items:[original]}});
    });
    await page.goto(origin);
    await page.getByLabel("Compare with saved draft").selectOption("1");
    await page.getByText("The shared editions differ.").waitFor();
    await page.getByText("old-edition").waitFor();
    await page.getByText("new-edition").waitFor();
    const changes=page.locator("summary").filter({hasText:/^Block /});
    assert.deepEqual(await changes.allTextContents(),["Block 4","Block 91"]);
    await changes.first().press("Enter");
    await changes.last().press("Enter");
    await page.getByText("Removed sentence.",{exact:true}).waitFor();
    assert.equal(await page.locator("ins").innerText(),"25");
    assert.equal(await page.locator("del").last().innerText(),"22");
  } finally {await browser.close();}
});
