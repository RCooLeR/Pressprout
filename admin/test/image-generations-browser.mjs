// Exercise operator creation, recovery and bounded status transport through the real Media desk.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("operator image generation preserves request keys and requires separate private-image decisions", {timeout:60_000}, async () => {
  const id=number=>`10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const session={username:"operator",role:"operator",site_id:id(1),user_id:id(2),capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],ai_image_generation:true};
  const versionID=id(90), fileID=id(91);
  const {outputFiles}=await build({stdin:{contents:`
    import React from "react";import {createRoot} from "react-dom/client";import {Media} from "./src/features/media/library";
    const session=${JSON.stringify(session)};session.ai_image_generation=new URLSearchParams(location.search).get('enabled')!=='false';
    if (location.search==="?other") session.user_id="10000000-0000-4000-8000-000000000003";
    createRoot(document.getElementById('root')).render(<Media session={session} onOpen={()=>{}} onDirty={()=>{}}/>);
  `,loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url))},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const requests=[], jobs=new Map(), statusSteps=new Map();
  let behavior="drop_before", createState="queued", statusCode=200, listCode=200, jpeg, releaseStatus, holdStatus=false;
  let rejectionStatus=400, rejectionType="validation", rejectionDetail="The brief is invalid.";
  const makeJob=(requestID,state)=>({id:requestID,state,model:"local-image-model",created_at:"2026-11-24T12:00:00Z",updated_at:"2026-11-24T12:00:00Z",
    ...(state==="completed" ? {version_id:versionID} : {})});
  const server=createServer(async (request,response)=> {
    if (request.url==="/bundle.js") {response.setHeader("Content-Type","application/javascript");response.end(outputFiles[0].text);return;}
    if (!request.url.startsWith("/api/")) {response.setHeader("Content-Type","text/html");response.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
    let raw="";for await (const chunk of request) raw+=chunk;
    const body=raw ? JSON.parse(raw) : undefined;requests.push({path:request.url,method:request.method,body});
    response.setHeader("Content-Type","application/json");
    const endpoint="/api/v1/media/image-generations";
    const url=new URL(request.url,"http://localhost");
    if (url.pathname===endpoint && request.method==="GET") {
      assert.equal(url.searchParams.get("limit"),"20");
      const all=[...jobs.values()].reverse(),before=url.searchParams.get("before");
      const start=before ? all.findIndex(job=>job.id===before)+1 : 0;
      const items=all.slice(start,start+20),next=start+20<all.length ? items.at(-1).id : undefined;
      response.statusCode=listCode;response.end(JSON.stringify(listCode===200 ? {items,next} : {detail:"No access"}));return;
    }
    if (request.url===endpoint && request.method==="POST") {
      if (behavior==="drop_before") {response.end("{");return;}
      if (behavior==="budget") {response.statusCode=429;response.end(JSON.stringify({detail:"Generation budget reached"}));return;}
      if (behavior==="reject") {
        response.statusCode=rejectionStatus;response.end(JSON.stringify({type:`urn:pressprout:problem:${rejectionType}`,detail:rejectionDetail}));return;
      }
      if (behavior==="conflict") {
        jobs.set(body.request_id,makeJob(body.request_id,"completed"));
        response.statusCode=409;response.end(JSON.stringify({detail:"A different brief already uses this request ID."}));return;
      }
      const job=jobs.get(body.request_id) ?? makeJob(body.request_id,createState);jobs.set(job.id,job);
      if (behavior==="drop_after") {response.end("{");return;}
      response.statusCode=202;response.end(JSON.stringify(job));return;
    }
    if (request.url.startsWith(endpoint+"/")) {
      const requestID=request.url.slice(endpoint.length+1).split("/")[0];
      if (request.method==="POST") {
        const job=makeJob(requestID,jobs.get(requestID)?.state==="uncertain" ? "cancelled" : "cancel_requested");
        jobs.set(requestID,job);if (job.state==="cancel_requested") statusSteps.set(requestID,["cancelled"]);
        response.end(JSON.stringify(job));return;
      }
      if (holdStatus) await new Promise(resolve=>releaseStatus=resolve);
      if (statusCode!==200) {response.statusCode=statusCode;response.end(JSON.stringify({detail:"No access"}));return;}
      const steps=statusSteps.get(requestID);
      if (steps?.length) jobs.set(requestID,makeJob(requestID,steps.shift()));
      const job=jobs.get(requestID);response.statusCode=job ? 200 : 404;
      response.end(JSON.stringify(job ?? {detail:"Request not found"}));return;
    }
    if (request.url===`/api/v1/media/versions/${versionID}/preview`) {response.setHeader("Content-Type","image/jpeg");response.end(jpeg);return;}
    response.end(JSON.stringify({items:[...jobs.values()].some(job=>job.state==="completed") ? [{version_id:versionID,file_id:fileID,name:"Generated.png",bytes:512,detected_type:"image/png",editorial:false}] : []}));
  });
  await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
  const origin=`http://127.0.0.1:${server.address().port}`;
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage();page.setDefaultTimeout(8000);
    await page.addInitScript(()=> {
      const timeout=window.setTimeout.bind(window);
      window.setTimeout=(callback,delay,...args)=>timeout(callback,delay===2000 ? 50 : delay,...args);
    });
    const button=name=>page.getByRole("button",{name,exact:true});
    const summary=()=>page.getByText("Generate a private image with AI",{exact:true});
    const opened=async()=> {await summary().focus();await page.keyboard.press("Enter");await page.getByRole("heading",{name:"Recent image requests",exact:true}).waitFor();
      await page.getByText("Loading recent image requests…",{exact:true}).waitFor({state:"detached"});};
    const selected=()=>page.getByRole("region",{name:"Selected image request",exact:true});
    const posts=()=>requests.filter(request=>request.path==="/api/v1/media/image-generations" && request.method==="POST");
    const recovery=()=>page.evaluate(()=>Object.entries(sessionStorage).filter(([key])=>key.startsWith("pressprout:image-generation:")));
    const newRequest=async()=> {await button("Start a new image request").click();await button("Generate private image").waitFor();};
    await page.goto(origin+"?enabled=false");await page.getByRole("heading",{name:"Media Library",exact:true}).waitFor();
    assert.equal(await summary().count(),0);assert.equal(requests.some(request=>request.path.includes("image-generations")),false);
    await page.goto(origin);await summary().waitFor();assert.equal(posts().length,0);
    assert.equal(requests.some(request=>request.path.includes("image-generations")),false);
    jpeg=Buffer.from(await page.evaluate(()=> {const canvas=document.createElement("canvas");canvas.width=2;canvas.height=2;return canvas.toDataURL("image/jpeg").split(",")[1];}),"base64");
    await opened();await page.getByLabel("Image brief").fill("г".repeat(2049));
    await page.getByRole("alert").filter({hasText:"4096 UTF-8 bytes"}).waitFor();assert.equal(await button("Generate private image").isDisabled(),true);
    const originalBrief="A watercolor botanical study";
    await page.getByLabel("Image brief").fill(originalBrief);await button("Generate private image").click();
    await page.getByRole("status").filter({hasText:"outcome is unknown"}).waitFor();
    assert.equal(posts().length,1);const first=posts()[0].body;
    assert.deepEqual(Object.keys(first).sort(),["brief","request_id"]);assert.equal(first.brief,originalBrief);
    assert.equal(await page.getByLabel("Image brief").isDisabled(),true);
    assert.deepEqual(await recovery(),[[`pressprout:image-generation:${session.site_id}/${session.user_id}`,first.request_id]]);
    assert.equal(await button("Retry same image request").isDisabled(),true);
    await button("Refresh image request").click();await page.getByRole("status").filter({hasText:"request was not found"}).waitFor();
    behavior="accept";statusSteps.set(first.request_id,["running","completed"]);
    await button("Retry same image request").click();await selected().getByRole("heading",{name:"Completed",exact:true}).waitFor();
    assert.deepEqual(posts()[1].body,first);assert.deepEqual(await recovery(),[]);
    // The completed image joins the library grid, which loads operator thumbnails itself.
    await page.getByRole("link",{name:"Generated.png",exact:true}).waitFor();
    await button("Preview generated image").click();
    const preview=page.getByRole("img",{name:`Preview of Generated image ${first.request_id}`,exact:true});await preview.waitFor();await preview.evaluate(image=>image.decode());
    await button("Hide generated image preview").click();assert.equal(await preview.count(),0);
    assert.equal(requests.some(request=>/editorial|featured-rendition|inline-rendition/.test(request.path)),false);

    await newRequest();await page.getByLabel("Image brief").fill("Another image");await button("Generate private image").click();
    await button("Cancel image request").waitFor();const second=posts().at(-1).body.request_id;assert.notEqual(second,first.request_id);
    await button("Cancel image request").click();await selected().getByRole("heading",{name:"Cancelled",exact:true}).waitFor();
    assert.deepEqual(requests.find(request=>request.path.endsWith(`/${second}/cancel`)).body,{});
    await newRequest();createState="uncertain";await page.getByLabel("Image brief").fill("Uncertain image");await button("Generate private image").click();
    await button("Abandon uncertain request").waitFor();assert.equal(await button("Start a new image request").isDisabled(),false);
    await page.getByRole("status").filter({hasText:"Provider completion is unknown"}).waitFor();
    const uncertainID=posts().at(-1).body.request_id;
    const other=await browser.newPage();
    await other.goto(origin+"?other");await other.getByText("Generate a private image with AI",{exact:true}).click();
    await other.getByText(/Some image requests have uncertain outcomes/).waitFor();
    createState="queued";
    await other.getByLabel("Image brief").fill("A separate illustration");
    await other.getByRole("button",{name:"Generate private image",exact:true}).click();
    await other.getByRole("button",{name:"Cancel image request"}).waitFor();
    assert.equal(jobs.get(uncertainID).state,"uncertain");
    await other.close();
    await button("Abandon uncertain request").click();await selected().getByRole("heading",{name:"Cancelled",exact:true}).waitFor();

    await newRequest();behavior="drop_after";createState="queued";await page.getByLabel("Image brief").fill("Private brief not retained");await button("Generate private image").click();
    await page.getByRole("status").filter({hasText:"outcome is unknown"}).waitFor();const recovered=posts().at(-1).body.request_id;const beforeReload=posts().length;
    jobs.set(recovered,makeJob(recovered,"completed"));await page.reload();await opened();
    await selected().getByRole("heading",{name:"Completed",exact:true}).waitFor();assert.equal(posts().length,beforeReload);
    assert.equal(await page.getByLabel("Image brief").inputValue(),"");assert.deepEqual(await recovery(),[]);

    await newRequest();behavior="drop_before";await page.getByLabel("Image brief").fill("Re-enter this original brief");await button("Generate private image").click();
    await page.getByRole("status").filter({hasText:"outcome is unknown"}).waitFor();const absent=posts().at(-1).body;
    await page.reload();await opened();await page.getByRole("status").filter({hasText:"private brief was not retained"}).waitFor();
    assert.equal(await page.getByLabel("Image brief").inputValue(),"");assert.equal(await page.getByLabel("Image brief").isEnabled(),true);
    behavior="accept";createState="completed";await page.getByLabel("Image brief").fill(absent.brief);await button("Retry same image request").click();
    await selected().getByRole("heading",{name:"Completed",exact:true}).waitFor();assert.deepEqual(posts().at(-1).body,absent);

    await newRequest();behavior="budget";await page.getByLabel("Image brief").fill("Budget-limited request");await button("Generate private image").click();
    await page.getByRole("alert").filter({hasText:"daily image-generation budget"}).waitFor();const budgetCount=posts().length;
    await page.getByRole("alert").filter({hasText:"midnight UTC"}).waitFor();
    assert.equal(await page.getByLabel("Image brief").isEnabled(),true);
    assert.equal(await page.getByLabel("Image brief").inputValue(),"Budget-limited request");
    assert.deepEqual(await recovery(),[]);
    assert.equal(await page.getByRole("status").filter({hasText:"outcome is unknown"}).count(),0);
    await page.waitForTimeout(150);assert.equal(posts().length,budgetCount);
    for (const status of [400,422,503]) {
      behavior="reject";rejectionStatus=status;
      rejectionType=status===503 ? "image_generation_disabled" : "validation";
      rejectionDetail=status===503 ? "Image generation is not configured for this site." : `The image brief was rejected (${status}).`;
      const text=`Editable rejected brief ${status}`;
      await page.getByLabel("Image brief").fill(text);await button("Generate private image").click();
      await page.getByRole("alert").filter({hasText:rejectionDetail}).waitFor();
      assert.equal(await page.getByLabel("Image brief").isEnabled(),true);
      assert.equal(await page.getByLabel("Image brief").inputValue(),text);
      assert.deepEqual(await recovery(),[]);
      assert.equal(await page.getByRole("status").filter({hasText:"outcome is unknown"}).count(),0);
    }
    for (const status of [500,503]) {
      behavior="reject";rejectionStatus=status;rejectionType="provider_unavailable";rejectionDetail="The provider response was lost.";
      await page.getByLabel("Image brief").fill(`Ambiguous failure ${status}`);await button("Generate private image").click();
      await page.getByRole("status").filter({hasText:"outcome is unknown"}).waitFor();
      assert.equal(await page.getByLabel("Image brief").isDisabled(),true);assert.equal((await recovery()).length,1);
      await button("Refresh image request").click();await page.getByRole("status").filter({hasText:"request was not found"}).waitFor();await newRequest();
    }
    behavior="conflict";await page.getByLabel("Image brief").fill("Conflicting recovered key");await button("Generate private image").click();
    await page.getByRole("status").filter({hasText:"conflicts with an existing request"}).waitFor();
    assert.equal(await page.getByLabel("Image brief").isDisabled(),true);
    await button("Refresh image request").click();await selected().getByRole("heading",{name:"Completed",exact:true}).waitFor();
    await newRequest();
    for (const status of [401,403]) {
      behavior="reject";rejectionStatus=status;rejectionType="forbidden";rejectionDetail="No operator access.";
      await page.getByLabel("Image brief").fill("Forbidden create");await button("Generate private image").click();
      await page.getByRole("alert").filter({hasText:"Sign in again with operator access"}).waitFor();
      assert.equal(await page.getByRole("status").filter({hasText:"outcome is unknown"}).count(),0);
      assert.equal(await button("Refresh image request").isDisabled(),true);
      await page.evaluate(()=>sessionStorage.clear());await page.reload();await opened();
    }
    behavior="accept";createState="running";statusCode=403;
    await page.getByLabel("Image brief").fill("Revoked role request");await button("Generate private image").click();
    await page.getByRole("alert").filter({hasText:"Sign in again with operator access"}).waitFor();
    assert.equal(await button("Refresh image request").isDisabled(),true);assert.equal(await button("Cancel image request").isDisabled(),true);
    const forbiddenCount=requests.length;await page.waitForTimeout(150);assert.equal(requests.length,forbiddenCount);

    statusCode=200;listCode=401;await page.reload();await opened();
    await page.getByRole("alert").filter({hasText:"Sign in again with operator access"}).waitFor();assert.equal(await button("Generate private image").isDisabled(),true);
    listCode=200;await page.reload();await opened();
    const beforePolling=requests.filter(request=>request.method==="GET" && /image-generations\/[^/]+$/.test(request.path)).length;
    await page.getByRole("button",{name:`Inspect image request ${posts().at(-1).body.request_id}`,exact:true}).click();
    await page.getByRole("status").filter({hasText:"Automatic status checks paused after two minutes"}).waitFor();
    const afterPolling=requests.filter(request=>request.method==="GET" && /image-generations\/[^/]+$/.test(request.path)).length;
    assert.equal(afterPolling-beforePolling,60);
    await page.waitForTimeout(150);
    assert.equal(requests.filter(request=>request.method==="GET" && /image-generations\/[^/]+$/.test(request.path)).length,afterPolling);
    holdStatus=true;const pendingStatus=page.waitForRequest(request=>request.method()==="GET" && /image-generations\/[^/]+$/.test(new URL(request.url()).pathname));
    await button("Refresh image request").click();await pendingStatus;const aborted=page.waitForEvent("requestfailed",{predicate:request=>/image-generations\/[^/]+$/.test(new URL(request.url()).pathname)});
    await summary().click();await aborted;releaseStatus();holdStatus=false;
    const closedCount=requests.length;await page.waitForTimeout(150);assert.equal(requests.length,closedCount);
    jobs.clear();
    jobs.set(id(100),{...makeJob(id(100),"running"),provider_mismatch:true});
    for(let n=101;n<=120;n++) jobs.set(id(n),makeJob(id(n),"queued"));
    await page.reload();await opened();
    const rows=page.getByRole("button",{name:/Inspect image request/});
    assert.equal(await rows.count(),20);
    const unsent = "  Keep this draft\nwith spacing.  ";
    const beforeInspect = posts().length;
    const brief = page.getByLabel("Image brief");
    await brief.fill(unsent);
    for(const number of [119,118]) {
      await button("Inspect image request "+id(number)).click();
      assert.equal(await brief.inputValue(),"");
    }
    await newRequest();
    assert.equal(await brief.inputValue(),unsent);
    assert.equal(posts().length,beforeInspect);
    await button("Inspect image request "+id(120)).click();
    statusSteps.set(id(120),["running"]);
    await button("Load older image requests").click();
    await selected().getByRole("heading",{name:"Running",exact:true}).waitFor();
    await button("Inspect image request "+id(100)).click();
    await selected().getByText(/Keep a worker with the original configuration/).waitFor();
    await button("Cancel image request").click();
    await selected().getByRole("heading",{name:"Cancelled",exact:true}).waitFor();
    assert.equal(jobs.get(id(100)).state,"cancelled");
    assert.equal(await rows.count(),21);
    assert.equal(await button("Load older image requests").count(),0);
  } finally {releaseStatus?.();await browser.close();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
});
