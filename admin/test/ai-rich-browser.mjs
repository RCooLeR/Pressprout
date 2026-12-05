// Rich-text suggestions address raw text nodes while preserving formatting and bounded field navigation.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("rich suggestions preserve node structure, reject occurrence reorder and page the native node budget",{timeout:60_000},async()=> {
  const id="10000000-0000-4000-8000-000000000001";
  const nodes=[{type:"text",text:" Leading ",marks:[{type:"bold"}]},{type:"hardBreak"},
    {type:"text",text:"Linked text",marks:[{type:"link",attrs:{href:"/guide?x=1#part",target:"_blank",rel:"nofollow external"}},{type:"italic"},{type:"subscript"}]},
    ...["Repeated","Neighbor","Repeated"].map(text=>({type:"text",text,marks:[{type:"bold"}]}))];
  const body={format:"pressprout.blocks",version:1,blocks:[{id,type:"core.rich-text",version:1,attrs:{document:{type:"doc",content:[{type:"paragraph",content:nodes}]}}}],seo:{title:"Unrelated metadata"}};
  const article={content_id:"20000000-0000-4000-8000-000000000001",version:3,draft_revision:2,title:"Saved title",locale:"en",body};
  const session={site_id:"30000000-0000-4000-8000-000000000001",user_id:"30000000-0000-4000-8000-000000000002",role:"editor",capabilities:["content","seo"],ai_assistance:true};
  const {outputFiles}=await build({stdin:{contents:`
    import React,{useState} from 'react';import {createRoot} from 'react-dom/client';import {AISuggestions} from './src/ai-suggestions';
    const source=${JSON.stringify(article)};
    if(new URLSearchParams(location.search).has('scale'))source.body.blocks[0].attrs.document.content[0].content=Array.from({length:9999},(_,index)=>({type:'text',text:'Segment '+index}));
    function Harness(){const [article,setArticle]=useState(source);const [draft,setDraft]=useState({title:'Local title',body:JSON.stringify(source.body)});
      return <main><textarea aria-label='Current body' value={draft.body} onChange={event=>setDraft({...draft,body:event.target.value})}/>
        <AISuggestions key={article.version} article={article} session={${JSON.stringify(session)}} draft={draft} disabled={false} apply={setDraft}/>
        <button onClick={async()=>{await fetch('/api/v1/content/'+article.content_id,{method:'PUT',body:JSON.stringify(draft)});setArticle({...article,version:article.version+1});}}>Save draft</button></main>;
    }createRoot(document.getElementById('root')).render(<Harness/>);
  `,loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url))},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const requests=[];
  const server=createServer(async(request,response)=> {
    if(request.url==="/bundle.js"){response.setHeader("Content-Type","application/javascript");response.end(outputFiles[0].text);return;}
    if(!request.url.startsWith("/api/")){response.setHeader("Content-Type","text/html");response.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
    let raw="";for await(const chunk of request)raw+=chunk;
    const input=raw?JSON.parse(raw):undefined;requests.push({path:request.url,method:request.method,version:request.headers["if-match"],body:input});
    response.setHeader("Content-Type","application/json");
    if(request.url.endsWith("/ai-suggestions")){
      const scaled=input.fields.some(field=>field.endsWith(":9998"));
      response.end(JSON.stringify({revision:article.draft_revision,changes:input.fields.map(field=>({field,value:field==="seo_title" ? "Updated metadata" : field.endsWith(":0:0") ? scaled ? "Improved" : " Improved " : "Updated linked text"}))}));return;
    }
    response.end(JSON.stringify(request.url==="/api/v1/session"?session:article));
  });
  await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
  try {
    const page=await browser.newPage();page.setDefaultTimeout(5000);
    const button=name=>page.getByRole("button",{name,exact:true});
    const check=name=>page.getByRole("checkbox",{name,exact:true});
    const label=index=>`Rich text 1, paragraph 1, text ${index}`;
    const open=async(scale=false)=> {
      await page.goto(`http://127.0.0.1:${server.address().port}/${scale?"?scale=1":""}`);
      assert.equal(await page.getByLabel("Writing brief",{exact:true}).count(),0);
      await page.getByText("AI writing suggestions",{exact:true}).focus();await page.keyboard.press("Enter");
      await page.getByLabel("Writing brief",{exact:true}).fill("Improve only these checked text segments.");
    };
    await open();assert.equal(requests.length,0);
    assert.equal(await check(label(2)).count(),0);
    await check(label(1)).check();await check(label(3)).check();
    await button("Share selected text and request suggestions").click();
    await button(`Use ${label(1)} suggestion`).waitFor();
    assert.deepEqual(requests[0],{path:`/api/v1/content/${article.content_id}/ai-suggestions`,method:"POST",version:'"3"',body:{brief:"Improve only these checked text segments.",fields:[`block:${id}:rich:0:0`,`block:${id}:rich:0:2`]}});
    await button(`Use ${label(1)} suggestion`).focus();await page.keyboard.press("Enter");
    await button(`Use ${label(1)} suggestion`).waitFor({state:"detached"});
    assert.equal(await button(`Use ${label(3)} suggestion`).isEnabled(),true);
    await button(`Use ${label(3)} suggestion`).click();await button(`Use ${label(3)} suggestion`).waitFor({state:"detached"});
    const expected=structuredClone(body);expected.blocks[0].attrs.document.content[0].content[0].text=" Improved ";expected.blocks[0].attrs.document.content[0].content[2].text="Updated linked text";
    assert.deepEqual(JSON.parse(await page.getByLabel("Current body").inputValue()),expected);
    assert.equal(requests.some(request=>request.method==="PUT"),false);
    const saved=page.waitForResponse(response=>response.request().method()==="PUT");await button("Save draft").click();await saved;
    assert.equal(requests.at(-1).body.title,"Local title");assert.deepEqual(JSON.parse(requests.at(-1).body.body),expected);

    for (const [attribute, value] of [["target","_self"], ["rel","sponsored"]]) {
      await open();
      await check(label(3)).check();
      await button("Share selected text and request suggestions").click();
      const pending = button(`Use ${label(3)} suggestion`);
      await pending.waitFor();
      assert.equal(await pending.isEnabled(),true);
      const edited = structuredClone(body);
      edited.blocks[0].attrs.document.content[0].content[2].marks[0].attrs[attribute] = value;
      const bodyField = page.getByLabel("Current body");
      await bodyField.fill(JSON.stringify(edited));
      assert.equal(await pending.isDisabled(),true);
      await page.getByRole("status").filter({hasText:"field changed in your editor"}).waitFor();
      assert.deepEqual(JSON.parse(await bodyField.inputValue()),edited);
    }

    await open();
    await check(label(3)).check();
    await check("Search title override").check();
    await button("Share selected text and request suggestions").click();
    const pendingScript = button(`Use ${label(3)} suggestion`);
    const pendingSearchTitle = button("Use Search title override suggestion");
    await pendingScript.waitFor();
    assert.equal(await pendingScript.isEnabled(),true);
    const switched = structuredClone(body);
    switched.blocks[0].attrs.document.content[0].content[2].marks[2].type = "superscript";
    const bodyField = page.getByLabel("Current body");
    await bodyField.fill(JSON.stringify(switched));
    assert.equal(await pendingScript.isDisabled(),true);
    await page.getByRole("status").filter({hasText:"field changed in your editor"}).waitFor();
    assert.equal(await pendingSearchTitle.isEnabled(),true);
    await pendingSearchTitle.click();
    await pendingSearchTitle.waitFor({state:"detached"});
    switched.seo.title = "Updated metadata";
    assert.deepEqual(JSON.parse(await bodyField.inputValue()),switched);

    await open();await check(label(4)).check();await button("Share selected text and request suggestions").click();await button(`Use ${label(4)} suggestion`).waitFor();
    const reordered=structuredClone(body),content=reordered.blocks[0].attrs.document.content[0].content;
    [content[4],content[5]]=[content[5],content[4]];
    await page.getByLabel("Current body").fill(JSON.stringify(reordered));
    assert.equal(await button(`Use ${label(4)} suggestion`).isDisabled(),true);
    await page.getByRole("status").filter({hasText:"field changed in your editor"}).waitFor();

    await open(true);assert.ok(await page.getByRole("checkbox").count()<=40);
    await check(label(1)).check();await button("Next saved fields").click();
    assert.equal(await check(label(1)).count(),0);await page.getByRole("status").filter({hasText:"1 selected"}).waitFor();
    await page.getByLabel("Find saved text fields").fill("Segment 9998");await check(label(9999)).check();
    assert.equal(await page.getByRole("checkbox").count(),1);
    await page.getByLabel("Find saved text fields").fill("");assert.equal(await check(label(1)).isChecked(),true);
    await button("Share selected text and request suggestions").click();await button(`Use ${label(1)} suggestion`).waitFor();
    assert.deepEqual(requests.at(-1).body.fields,[`block:${id}:rich:0:0`,`block:${id}:rich:0:9998`]);
    assert.ok(await page.getByRole("checkbox").count()<=40);
  } finally {await browser.close();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
});
