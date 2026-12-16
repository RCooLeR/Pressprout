// Exercise the real review component with deterministic local API responses.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("AI review requires consent and individual application, preserving edits and rejecting races", {timeout:60_000}, async () => {
  const article = {content_id:"10000000-0000-4000-8000-000000000001", locale:"en", title:"Saved title", version:3, draft_revision:2,
    body:{format:"pressprout.blocks", version:1, seo:{title:"Private search title",social_title:"Saved social title",twitter_description:"Saved Twitter description",noindex:true,nofollow:true,max_snippet:20}, opaque:{retain:"Other JSON"}, blocks:[
      {id:"10000000-0000-4000-8000-000000000002", type:"core.paragraph", version:1, attrs:{text:"Saved paragraph"}},
      {id:"10000000-0000-4000-8000-000000000003",type:"core.image",version:1,attrs:{version_id:"10000000-0000-4000-8000-000000000004",alt:"Saved image alt",caption:"Saved image caption"}},
    ]}};
  const session = {username:"editor", role:"editor", site_id:"20000000-0000-4000-8000-000000000001",
    user_id:"20000000-0000-4000-8000-000000000002", capabilities:["content","seo"], ai_assistance:true};
  const {outputFiles} = await build({stdin:{contents:`
    import React, {useState} from "react";
    import {createRoot} from "react-dom/client";
    import {AISuggestions} from "./src/ai-suggestions";
    import {DeskLanguageProvider, DeskLanguageSelect} from "./src/desk-language";
    const initial = ${JSON.stringify(article)};
    function Harness() {
      const [article, setArticle] = useState(initial);
      const [draft, setDraft] = useState({title:article.title, body:JSON.stringify(article.body)});
      const [busy, setBusy] = useState(false);
      return <main><DeskLanguageSelect/><label>Current title<input value={draft.title} onChange={e => setDraft({...draft,title:e.target.value})}/></label>
        <label>Current paragraph<input value={JSON.parse(draft.body).blocks[0].attrs.text} onChange={e => {
          const body=JSON.parse(draft.body);body.blocks[0].attrs.text=e.target.value;setDraft({...draft,body:JSON.stringify(body)});
        }}/></label>
        <textarea aria-label="Current body" value={draft.body} onChange={event=>setDraft(previous=>({...previous,body:event.target.value}))}/>
        <AISuggestions key={article.version} article={article} session={${JSON.stringify(session)}} draft={draft} disabled={busy} apply={setDraft}/>
        <button onClick={async () => {setBusy(true);await fetch('/api/v1/content/'+article.content_id,{method:'PUT',
          headers:{'Content-Type':'application/json'},body:JSON.stringify(draft)});
          setArticle({...article,version:article.version+1,draft_revision:article.draft_revision+1});setBusy(false);
        }}>Save draft</button></main>;
    }
    createRoot(document.getElementById("root")).render(<DeskLanguageProvider><Harness/></DeskLanguageProvider>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))},
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const requests = [];
  let remoteVersion = article.version;
  let currentSession = session;
  let sessionStatus = 200;
  let delayed = false, reject = false;
  let release;
  let changes = [{field:"title", value:'Suggested <b data-ai-payload>title</b>'}];
  const server = createServer(async (request, response) => {
    if (request.url === "/bundle.js") {response.setHeader("Content-Type", "application/javascript");response.end(outputFiles[0].text);return;}
    if (!request.url.startsWith("/api/")) {response.setHeader("Content-Type", "text/html");response.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
    let raw = ""; for await (const chunk of request) raw += chunk;
    requests.push({method:request.method, url:request.url, version:request.headers["if-match"], body:raw ? JSON.parse(raw) : undefined});
    response.setHeader("Content-Type", "application/json");
    if (request.url === "/api/v1/session") {
      response.statusCode = sessionStatus;
      response.end(JSON.stringify(sessionStatus === 200 ? currentSession : {detail:"Sign in required."}));return;
    }
    if (request.method === "POST") {
      if (reject) {response.statusCode=429;response.end(JSON.stringify({title:"Busy"}));return;}
      const payload = {revision:article.draft_revision, changes};
      if (delayed) await new Promise(resolve => {release=resolve;});
      response.end(JSON.stringify(payload));
    } else response.end(JSON.stringify({...article, version:remoteVersion}));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    const browserProblems=[];
    page.on("pageerror",error=>browserProblems.push(error.message));
    page.setDefaultTimeout(5000);
    const origin = `http://127.0.0.1:${server.address().port}`;
    const button = name => page.getByRole("button", {name, exact:true});
    const share = () => button("Share selected text and request suggestions");
    const open = async () => {
      await page.goto(origin);
      assert.equal(await page.getByLabel("Writing brief", {exact:true}).count(), 0);
      const summary = page.getByText("AI writing suggestions", {exact:true});
      await summary.focus();
      await page.keyboard.press("Enter");
      await page.getByLabel("Writing brief", {exact:true}).fill("Make the title clearer");
    };
    await open();
    assert.equal(await page.getByRole("checkbox", {checked:true}).count(), 0);
    assert.equal(await share().isDisabled(), true);
    assert.equal(requests.length, 0);
    await page.getByRole("checkbox", {name:"Title", exact:true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.getByRole("checkbox", {name:"Title", exact:true}).isChecked(), true);
    await page.getByLabel("Current paragraph", {exact:true}).fill("Unrelated local paragraph");
    await page.getByLabel("Interface language", {exact:true}).selectOption("uk");
    const localizedBrief = page.getByLabel("Редакційне завдання", {exact:true});
    assert.equal(await localizedBrief.inputValue(), "Make the title clearer");
    assert.equal(await localizedBrief.getAttribute("lang"), article.locale);
    assert.equal(await page.getByRole("checkbox", {name:"Назва", exact:true}).isChecked(), true);
    assert.equal(requests.length, 0);
    const localizedShare = button("Надіслати вибраний текст й отримати пропозиції");
    await localizedShare.focus(); await page.keyboard.press("Enter");
    const localizedReview = page.getByRole("region", {name:"Перегляд пропозицій ШІ", exact:true});
    await localizedReview.waitFor();
    assert.equal(await localizedReview.getByText(changes[0].value, {exact:true}).getAttribute("lang"), article.locale);
    await page.getByLabel("Мова інтерфейсу", {exact:true}).selectOption("en");
    await page.getByRole("region", {name:"Review AI suggestions", exact:true}).waitFor();
    assert.deepEqual(requests[0], {method:"POST", url:`/api/v1/content/${article.content_id}/ai-suggestions`, version:'"3"',
      body:{brief:"Make the title clearer", fields:["title"]}});
    assert.equal(await page.locator("[data-ai-payload]").count(), 0);
    const panel = page.getByText("AI writing suggestions", {exact:true});
    await panel.click();await button("Use Title suggestion").waitFor({state:"hidden"});await panel.click();
    await button("Use Title suggestion").waitFor();
    assert.equal(await page.getByLabel("Writing brief", {exact:true}).inputValue(),"Make the title clearer");
    assert.equal(await page.getByRole("checkbox",{name:"Title",exact:true}).isChecked(),true);
    assert.equal(requests.length,1);
    await button("Use Title suggestion").focus(); await page.keyboard.press("Enter");
    await page.getByRole("status").filter({hasText:"Title suggestion added"}).waitFor();
    assert.equal(await page.getByLabel("Current title").inputValue(), changes[0].value);
    assert.equal(await page.getByLabel("Current paragraph").inputValue(), "Unrelated local paragraph");
    assert.equal(requests.some(request => request.method === "PUT"), false);
    await button("Save draft").click();
    await page.waitForFunction(() => document.querySelector('input').value.startsWith("Suggested"));
    assert.equal(requests.find(request => request.method === "PUT").body.title, changes[0].value);

    await open();
    await page.getByLabel("Current title").fill("My local title");
    await page.getByRole("checkbox", {name:"Title", exact:true}).check();
    await page.getByText("Saved title", {exact:true}).waitFor();
    await share().click();
    await button("Use Title suggestion").waitFor();
    assert.equal(await button("Use Title suggestion").isDisabled(), true);
    await page.getByText(/This field changed in your editor/).waitFor();
    await button("Dismiss Title suggestion").focus(); await page.keyboard.press("Enter");
    assert.equal(await button("Use Title suggestion").count(), 0);

    await open();
    await page.getByRole("checkbox", {name:"Title", exact:true}).check();
    await share().click();
    await button("Use Title suggestion").waitFor();
    remoteVersion++;
    await button("Use Title suggestion").click();
    await page.getByRole("alert").filter({hasText:"saved draft changed"}).waitFor();
    assert.equal(await page.getByLabel("Current title").inputValue(), "Saved title");
    assert.equal(await button("Use Title suggestion").count(), 0);

    for (const revoked of [
      {status:401, session},
      {status:200, session:{...session, user_id:"20000000-0000-4000-8000-000000000003"}},
      {status:200, session:{...session, capabilities:[]}},
      {status:200, session:{...session, ai_assistance:false}},
      {status:200, session:{...session, locale:"uk"}},
    ]) {
      await open();
      await page.getByRole("checkbox", {name:"Title", exact:true}).check();
      await share().click();
      await button("Use Title suggestion").waitFor();
      const before = requests.length;
      currentSession = revoked.session; sessionStatus = revoked.status;
      await button("Use Title suggestion").click();
      await page.getByRole("alert").waitFor();
      assert.equal(await page.getByLabel("Current title").inputValue(), "Saved title");
      assert.deepEqual(requests.slice(before).map(request => request.url), ["/api/v1/session"]);
      currentSession = session; sessionStatus = 200;
    }

    currentSession = session; sessionStatus = 200; remoteVersion = article.version;
    changes = [{field:"seo_title", value:"Control\u0085character"}];
    await open();
    await page.getByRole("checkbox", {name:"Search title override", exact:true}).check();
    await share().click();
    await page.getByRole("alert").filter({hasText:"does not fit this field"}).waitFor();
    assert.equal(await button("Use Search title override suggestion").count(), 0);
    const platform = [
      {field:"social_title",label:"Social title override"},
      {field:"social_description",label:"Social description override"},
      {field:"twitter_title",label:"Twitter title override"},
      {field:"twitter_description",label:"Twitter description override"},
    ];
    changes = platform.map(({field})=>({field,value:`Proposed ${field}`}));
    await open();
    for (const {label} of platform) await page.getByRole("checkbox",{name:label,exact:true}).check();
    await share().click();
    await button("Use Social title override suggestion").waitFor();
    assert.deepEqual(requests.at(-1).body.fields,platform.map(({field})=>field));
    const sourceBody=JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue());
    await button("Use Social title override suggestion").click();
    await button("Use Social title override suggestion").waitFor({state:"detached"});
    let currentBody=JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue());
    assert.deepEqual(currentBody,{...sourceBody,seo:{...sourceBody.seo,social_title:"Proposed social_title"}});
    await button("Dismiss Twitter description override suggestion").click();
    assert.equal(await button("Use Twitter description override suggestion").count(),0);
    assert.equal(JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue()).seo.twitter_description,"Saved Twitter description");
    for (const {field,label} of platform.filter(({field})=>["social_description","twitter_title"].includes(field))) {
      await button(`Use ${label} suggestion`).click();
      await button(`Use ${label} suggestion`).waitFor({state:"detached"});
      const nextBody=JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue());
      assert.deepEqual(nextBody,{...currentBody,seo:{...currentBody.seo,[field]:`Proposed ${field}`}});
      currentBody=nextBody;
    }
    assert.equal(currentBody.seo.title,"Private search title");
    assert.equal(requests.filter(request=>request.method==="POST").at(-1).body.fields.includes("seo_title"),false);

    changes = [{field:"seo_title",value:"Proposed search title"}];
    await open();
    await page.getByRole("checkbox",{name:"Search title override",exact:true}).check();
    await page.getByRole("checkbox",{name:"Search description override",exact:true}).check();
    await share().click();
    const omitted = page.getByRole("status").filter({hasText:"No proposal for: Search description override."});
    await omitted.waitFor();
    assert.match(await omitted.textContent(),/request suggestions for these fields separately/);
    assert.equal(await button("Use Search description override suggestion").count(),0);
    await page.getByRole("checkbox",{name:"Search title override",exact:true}).uncheck();
    reject = true;
    await share().click();
    await page.getByText("Busy",{exact:true}).waitFor();
    assert.equal(await button("Use Search title override suggestion").isEnabled(),true);
    reject = false;
    const titleChanges = changes;
    changes = [{field:"seo_description",value:"A revised description"}];
    await share().click();
    await button("Use Search description override suggestion").waitFor();
    assert.equal(await button("Use Search title override suggestion").isEnabled(),true);
    changes = titleChanges;
    await page.getByRole("checkbox",{name:"Search title override",exact:true}).check();
    await share().click();
    await omitted.waitFor();
    const beforePartial = JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue());
    await button("Use Search title override suggestion").click();
    await page.getByRole("status").filter({hasText:"Search title override suggestion added"}).waitFor();
    assert.deepEqual(JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue()),
      {...beforePartial,seo:{...beforePartial.seo,title:"Proposed search title"}});
    await omitted.waitFor();
    await share().click();
    await button("Dismiss Search title override suggestion").click();
    await omitted.waitFor();
    assert.equal(await button("Use Search title override suggestion").count(),0);
    changes = [];
    await share().click();
    await page.getByRole("status").filter({hasText:"No changes suggested."}).waitFor();
    assert.equal(await omitted.count(),0);

    const imageID="10000000-0000-4000-8000-000000000003";
    changes=[{field:`block:${imageID}:alt`,value:"Observed red petals"},{field:`block:${imageID}:caption`,value:"An observed flower detail"}];
    await open();
    assert.deepEqual(browserProblems,[]);
    assert.equal(await page.getByLabel("Writing brief",{exact:true}).count(),1);
    await page.getByLabel("Writing brief",{exact:true}).fill("I observed red petals around a yellow center. Improve the alt text and caption using only those facts.");
    await page.getByText(/describe only visual details you have observed/).waitFor();
    await page.getByRole("checkbox",{name:"Image 2 alt text",exact:true}).check();
    await page.getByRole("checkbox",{name:"Image 2 caption",exact:true}).check();
    await share().click();await button("Use Image 2 alt text suggestion").waitFor();
    assert.deepEqual(requests.at(-1).body.fields,[`block:${imageID}:alt`,`block:${imageID}:caption`]);
    await button("Use Image 2 alt text suggestion").click();
    await page.getByRole("status").filter({hasText:"Image 2 alt text suggestion added"}).waitFor();
    let currentImage=JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue()).blocks[1];
    assert.deepEqual(currentImage.attrs,{version_id:article.body.blocks[1].attrs.version_id,alt:"Observed red petals",caption:"Saved image caption"});
    await button("Dismiss Image 2 caption suggestion").click();
    assert.equal(await button("Use Image 2 caption suggestion").count(),0);
    assert.equal(requests.some(request=>request.url.endsWith("/preview")),false);
    changes=[changes[0]];await open();await page.getByRole("checkbox",{name:"Image 2 alt text",exact:true}).check();
    await share().click();await button("Use Image 2 alt text suggestion").waitFor();
    const changedImageBody=JSON.parse(await page.getByLabel("Current body",{exact:true}).inputValue());
    changedImageBody.blocks[1].attrs.version_id="10000000-0000-4000-8000-000000000099";
    await page.getByLabel("Current body",{exact:true}).fill(JSON.stringify(changedImageBody));
    assert.equal(await button("Use Image 2 alt text suggestion").isDisabled(),true);

    changes = [{field:"title", value:"New title"}]; delayed = true;
    await open();
    await page.getByRole("checkbox", {name:"Title", exact:true}).check();
    await share().click();
    await button("Waiting for AI review…").waitFor();
    while (!release) await new Promise(resolve=>setTimeout(resolve,10));
    await button("Stop").press("Enter");
    await share().waitFor();
    release();
    release=undefined;
    await share().click();
    await button("Waiting for AI review…").waitFor();
    while (!release) await new Promise(resolve=>setTimeout(resolve,10));
    await button("Save draft").click();
    await page.waitForFunction(() => !document.querySelector("details").open);
    release();
    assert.equal(await button("Use Title suggestion").count(), 0);
    assert.equal(await page.getByLabel("Current title").inputValue(), "Saved title");
  } finally {
    release?.(); await browser.close(); server.closeAllConnections(); await new Promise(resolve => server.close(resolve));
  }
});
