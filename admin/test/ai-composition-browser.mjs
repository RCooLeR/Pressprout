// Exercise the real composition component without sending local article inputs.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("new-form composition requires explicit review and preserves local edits across proposal and account races", {timeout:60_000}, async () => {
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const scope = {draft_id:id(1), type_id:id(2), locale:"en-us"};
  const session = {username:"editor", role:"editor", site_id:id(3), user_id:id(4), capabilities:["content"], ai_composition:true};
  const initial = {title:"", slug:"local-slug", values:[{local:"Custom value"}], body:JSON.stringify({format:"pressprout.blocks", version:1,
    blocks:[{id:id(5), type:"core.paragraph", version:1, attrs:{text:"Private local paragraph"}}], seo:{title:"Private metadata", noindex:true}})};
  const {outputFiles} = await build({stdin:{contents:`
    import React, {useState} from "react";
    import {createRoot} from "react-dom/client";
    import {AIComposition} from "./src/ai-composition";
    import {BlocksEditor} from "./src/blocks";
    function Harness() {
      const [pending, setPending] = useState(false);
      const classic = location.search === "?classic";
      const [scope, setScope] = useState(${JSON.stringify(scope)});
      const [draft, setDraft] = useState(classic && sessionStorage.saved ? JSON.parse(sessionStorage.saved) : ${JSON.stringify(initial)});
      const [busy, setBusy] = useState(false);
      return <main>
        <label>Current title<input value={draft.title} onChange={e => setDraft({...draft,title:e.target.value})}/></label>
        <label>Current body<textarea value={draft.body} onChange={e => setDraft({...draft,body:e.target.value})}/></label>
        <label>Current locale<input value={scope.locale} onChange={e => setScope({...scope,locale:e.target.value})}/></label>
        <label>Current type<input value={scope.type_id} onChange={e => setScope({...scope,type_id:e.target.value})}/></label>
        {classic && <BlocksEditor value={draft.body} change={body => setDraft(previous => ({...previous,body}))}
          locale={scope.locale} referenceScope="" savedOpaque={new Set()} disabled={busy} onSourceDirty={setPending}/>}
        <AIComposition pendingBodySource={pending} scope={scope} session={${JSON.stringify(session)}} draft={draft} disabled={busy}
          apply={next => setDraft(previous => ({...previous,...next}))}/>
        <button onClick={() => setScope({...scope,draft_id:crypto.randomUUID()})}>Replace new form</button>
        <button onClick={async () => {setBusy(true);await fetch('/api/v1/content',{method:'POST',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({...draft,...scope})});if (classic) sessionStorage.saved=JSON.stringify(draft);setBusy(false);}}>Create draft</button>
      </main>;
    }
    createRoot(document.getElementById("root")).render(<Harness/>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const requests = [];
  let currentSession = session;
  let sessionStatus = 200;
  let status = 200;
  let delayed = false;
  let release;
  const proposedTitle = 'Proposed <b data-ai-composition>title</b>';
  const blocks = [{kind:"paragraph", text:"Proposed first paragraph"}, {kind:"heading", text:"Proposed second heading"}];
  const server = createServer(async (request, response) => {
    if (request.url === "/bundle.js") {response.setHeader("Content-Type", "application/javascript");response.end(outputFiles[0].text);return;}
    if (!request.url.startsWith("/api/")) {response.setHeader("Content-Type", "text/html");response.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
    let raw = ""; for await (const chunk of request) raw += chunk;
    const body = raw ? JSON.parse(raw) : undefined;
    requests.push({url:request.url, method:request.method, body});
    response.setHeader("Content-Type", "application/json");
    if (request.url === "/api/v1/session") {response.statusCode=sessionStatus;response.end(JSON.stringify(sessionStatus === 200 ? currentSession : {detail:"Sign in required."}));return;}
    if (request.url === "/api/v1/content/ai-compose") {
      const payload = {draft_id:body.draft_id, type_id:body.type_id, requested_locale:body.locale, locale:body.locale === "en-us" ? "en-US" : body.locale,
        title:proposedTitle, blocks};
      if (delayed) await new Promise(resolve => {release=resolve;});
      response.statusCode=status;response.end(JSON.stringify(status === 200 ? payload : {detail:"AI capacity is busy."}));return;
    }
    if (request.url.startsWith("/api/v1/types/")) {response.end(JSON.stringify({version:1,definition:{type_id:request.url.split("/").pop(),key:"article"}}));return;}
    response.end("{}");
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage();page.setDefaultTimeout(5000);
    const button = name => page.getByRole("button", {name, exact:true});
    const check = name => page.getByRole("checkbox", {name, exact:true});
    const open = async () => {
      await page.goto(`http://127.0.0.1:${server.address().port}`);
      assert.equal(await page.getByLabel("Composition brief").count(), 0);
      await page.getByText("Compose with AI", {exact:true}).focus(); await page.keyboard.press("Enter");
      await page.getByLabel("Composition brief").fill("Write an introductory article about gardening.");
    };
    const propose = async () => {
      await button("Share brief and compose proposal").click();
      await page.getByRole("region", {name:"Review composition proposal"}).waitFor();
    };
    const accept = () => button("Add selected text to form");
    await open();assert.equal(requests.length, 0);
    await propose();
    assert.deepEqual(requests[0], {url:"/api/v1/content/ai-compose",method:"POST",
      body:{...scope,brief:"Write an introductory article about gardening."}});
    assert.equal(await page.getByRole("checkbox", {checked:true}).count(), 0);
    assert.equal(await accept().isDisabled(), true);
    assert.equal(await page.locator("[data-ai-composition]").count(), 0);
    await check("Use proposed title").focus();await page.keyboard.press("Space");
    await check("Use proposed heading 2").check();await check("Use proposed paragraph 1").check();
    const summary = page.getByText("Compose with AI", {exact:true});
    await summary.click();await accept().waitFor({state:"hidden"});await summary.click();await accept().waitFor();
    assert.equal(await page.getByLabel("Composition brief").inputValue(),requests[0].body.brief);
    assert.equal(await check("Use proposed paragraph 1").isChecked(),true);
    assert.equal(requests.length,1);
    await accept().focus();await page.keyboard.press("Enter");
    await page.getByRole("status").filter({hasText:"Selected text added"}).waitFor();
    assert.equal(await page.getByLabel("Current title").inputValue(), proposedTitle);
    const next = JSON.parse(await page.getByLabel("Current body").inputValue());
    assert.deepEqual(next.blocks.map(block => block.type), ["core.paragraph","core.paragraph","core.heading"]);
    assert.equal(next.blocks[0].attrs.text,"Private local paragraph");assert.equal(next.blocks[2].attrs.level,2);
    assert.equal(new Set(next.blocks.map(block => block.id)).size,3);assert.deepEqual(next.seo, JSON.parse(initial.body).seo);
    assert.equal(await accept().count(),0);
    assert.equal(requests.filter(request => request.url === "/api/v1/content").length,0);
    const saved = page.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/content");
    await button("Create draft").click();await saved;
    assert.equal(requests.at(-1).body.slug,initial.slug);assert.deepEqual(requests.at(-1).body.values,initial.values);

    await open();await propose();
    await page.getByLabel("Current title").fill("My working title");
    assert.equal(await check("Use proposed title").isDisabled(),true);
    await check("Use proposed paragraph 1").check();await accept().click();
    await page.getByRole("status").filter({hasText:"Your edited title was kept"}).waitFor();
    assert.equal(await page.getByLabel("Current title").inputValue(),"My working title");

    await open();await propose();await check("Use proposed paragraph 1").check();
    await page.getByLabel("Current body").fill("[]");
    await page.getByRole("alert").filter({hasText:"native block document"}).waitFor();assert.equal(await accept().isDisabled(),true);
    await check("Use proposed paragraph 1").uncheck();await check("Use proposed title").check();
    await accept().click();await page.getByRole("status").filter({hasText:"Selected text added"}).waitFor();
    assert.equal(await page.getByLabel("Current body").inputValue(),"[]");

    for (const revoked of [{status:401,session}, {status:200,session:{...session,user_id:id(9)}},
      {status:200,session:{...session,role:"reader"}}, {status:200,session:{...session,ai_composition:false}},
      {status:200,session:{...session,locale:"uk"}}]) {
      await open();await propose();await check("Use proposed title").check();
      currentSession=revoked.session;sessionStatus=revoked.status;
      await accept().click();await page.getByRole("alert").waitFor();
      assert.equal(await page.getByLabel("Current title").inputValue(),"");
      currentSession=session;sessionStatus=200;
    }

    for (const replace of [() => page.getByLabel("Current locale").fill("uk"),
      () => page.getByLabel("Current type").fill(id(8)), () => button("Replace new form").click()]) {
      await open();delayed=true;
      await button("Share brief and compose proposal").click();
      await button("Waiting for composition review…").waitFor();
      await replace();await button("Share brief and compose proposal").waitFor();
      release();delayed=false;
      assert.equal(await accept().count(),0);assert.equal(await page.getByLabel("Current title").inputValue(),"");
    }
    await page.goto(`http://127.0.0.1:${server.address().port}?classic`);
    await summary.click();await page.getByLabel("Composition brief").fill("Write a paragraph");
    await propose();await check("Use proposed paragraph 1").check();
    await page.locator(".ps-classic-tabs").getByText("Code",{exact:true}).click();
    const html = page.getByLabel("Body HTML");
    await html.fill("<p>Edited</p><iframe></iframe>");
    const warning = page.getByText("Fix the body HTML", {exact:false});
    await warning.waitFor();assert.equal(await accept().isDisabled(),true);
    await html.fill("<p>Edited</p>");await warning.waitFor({state:"hidden"});
    const intercepted = Promise.withResolvers();
    await page.route("**/api/v1/types/*",route => intercepted.resolve(route),{times:1});
    await accept().click();
    const route = await intercepted.promise;
    await html.fill("<p>Repaired</p><iframe></iframe>");await warning.waitFor();
    await route.continue();
    await button("Share brief and compose proposal").waitFor();
    assert.equal(await check("Use proposed paragraph 1").isChecked(),true);
    await html.fill("<p>Repaired</p>");await accept().click();
    await page.getByRole("status").filter({hasText:"Selected text added"}).waitFor();
    const before = requests.filter(request => request.url === "/api/v1/content").length;
    await button("Create draft").click();await page.waitForFunction(()=>!!sessionStorage.saved);
    assert.equal(requests.filter(request => request.url === "/api/v1/content").length,before+1);
    await page.reload();await page.locator(".ps-classic-tabs").getByText("Code",{exact:true}).click();
    assert.equal(await html.inputValue(),"<p>Repaired</p><p>Proposed first paragraph</p>");
    await summary.click();await page.getByLabel("Composition brief").fill("Another proposal");await propose();
    await button("Replace new form").click();
    assert.equal(await page.getByLabel("Composition brief").inputValue(),"");assert.equal(await accept().count(),0);

    status=429;await open();await button("Share brief and compose proposal").click();
    await page.getByRole("alert").filter({hasText:"AI capacity is busy"}).waitFor();
    assert.equal(await accept().count(),0);
  } finally {release?.();await browser.close();server.closeAllConnections();await new Promise(resolve => server.close(resolve));}
});
