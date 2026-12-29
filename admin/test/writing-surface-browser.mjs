import assert from "node:assert/strict";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

// This harness exercises the same lazy rich editor and native body contracts as the CMS.
test("Classic writing preserves native IDs, source, unsupported data and keyboard insertion", {timeout:30_000}, async () => {
  const original = [{type:"paragraph",text:"First line"},{type:"heading",text:"Field guide"},{type:"paragraph",text:"Closing words"}];
  const {outputFiles} = await build({stdin:{contents:`
    import React, {useState} from "react";
    import {createRoot} from "react-dom/client";
    import {BlocksEditor} from "./src/blocks";
    function App() {
      const [body,setBody] = useState(${JSON.stringify(JSON.stringify(original))});
      const [pending,setPending] = useState(false);
      return <form onSubmit={event=>event.preventDefault()}>
        <BlocksEditor value={body} change={setBody} disabled={false} onSourceDirty={setPending}
          referenceScope="test" locale="en" savedOpaque={new Set()}/>
        <button type="button" onClick={()=>setBody(value=>JSON.stringify({...JSON.parse(value),seo:{title:"New metadata"}}))}>Update metadata</button>
        <button type="button" onClick={()=>setBody(value=>{const body=JSON.parse(value);return JSON.stringify({...body,blocks:[...body.blocks,{id:"30000000-0000-4000-8000-000000000001",type:"extension.custom",version:1,attrs:{private:"Keep this"}}]});})}>Add external block</button>
        <output id="body">{body}</output><output id="pending">{String(pending)}</output>
      </form>;
    }
    createRoot(document.getElementById("app")).render(<App/>);`,resolveDir:process.cwd(),loader:"tsx"},
    bundle:true,write:false,format:"esm",platform:"browser",jsx:"automatic"});
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    await page.route("http://desk.localhost/**", route=>route.fulfill(route.request().url().endsWith("bundle.js")
      ? {contentType:"text/javascript",body:outputFiles[0].text}
      : {contentType:"text/html",body:'<div id="app"></div><script type="module" src="/bundle.js"></script>'}));
    await page.goto("http://desk.localhost/");
    const button = name=>page.getByRole("button",{name,exact:true});
    const body = async()=>JSON.parse(await page.locator("#body").textContent());
    const editor = page.getByRole("textbox",{name:"Article body",exact:true});
    await editor.waitFor();
    assert.equal(await editor.count(),1);
    assert.equal(await page.locator(".ps-block").count(),0);
    const structure = page.getByRole("group",{name:"Article body structure",exact:true});
    assert.equal(await structure.getByRole("button",{name:"Add list item",exact:true}).count(),0);
    assert.equal(await structure.getByRole("button",{name:"Indent list item",exact:true}).count(),0);
    assert.equal(await structure.getByRole("combobox",{name:"Text style",exact:true}).count(),1);
    const style=structure.getByRole("combobox",{name:"Text style",exact:true});
    assert.deepEqual(await style.locator("option").evaluateAll(options=>options.map(option=>option.value)),["","2","3","4","5","6"]);
    assert.equal(await structure.getByRole("button",{name:"Bulleted list",exact:true}).getAttribute("title"),"Bulleted list");
    await editor.focus();
    assert.deepEqual(await body(),original);
    const originalElement = await editor.elementHandle();
    await editor.evaluate(element=>{
      const text=element.querySelector("p").firstChild;
      window.getSelection().setBaseAndExtent(text,0,text,3);
      element.dispatchEvent(new MouseEvent("mouseup",{bubbles:true}));
    });
    await page.getByRole("group",{name:"Article body formatting",exact:true}).getByRole("button",{name:"Bold",exact:true}).click();
    const first = await body();
    assert.equal(first.blocks[0].type,"core.rich-text");
    assert.equal(first.blocks[0].attrs.document.content[0].content[0].text,"Fir");
    assert.equal(first.blocks[0].attrs.document.content[0].content[0].marks[0].type,"bold");
    assert.equal(await editor.evaluate((current,original)=>current===original,originalElement),true);
    assert.equal(await editor.evaluate(element=>document.activeElement===element),true);
    const ids = first.blocks.map(block=>block.id);
    await editor.locator("h2").click();
    assert.equal(await structure.getByRole("button",{name:"Block quote",exact:true}).isDisabled(),true);
    assert.equal(await structure.getByRole("button",{name:"Bulleted list",exact:true}).isDisabled(),true);
    assert.deepEqual((await body()).blocks.map(block=>block.id),ids);


    await page.locator(".ps-classic-tabs").getByRole("button",{name:"Code",exact:true}).click();
    const source = page.getByRole("textbox",{name:"Body HTML",exact:true});
    assert.match(await source.inputValue(),/<strong>Fir<\/strong>/);
    await source.fill((await source.inputValue()).replace("Closing words","Updated closing words"));
    assert.deepEqual((await body()).blocks.map(block=>block.id),ids);
    assert.equal((await body()).blocks[2].attrs.text,"Updated closing words");
    const beforeInvalid = await body();
    await source.fill('<p data-unknown="keep">Unsupported attribute</p>');
    assert.equal(await source.evaluate(input=>input.checkValidity()),false);
    assert.equal(await page.locator("#pending").textContent(),"true");
    assert.equal(await button("Visual").isDisabled(),true);
    assert.deepEqual(await body(),beforeInvalid);
    assert.match(await source.inputValue(),/data-unknown/);
    await button("Update metadata").click();
    assert.match(await source.inputValue(),/data-unknown/);
    assert.equal(await source.evaluate(input=>input.checkValidity()),false);
    assert.equal(await page.locator("#pending").textContent(),"true");
    assert.equal((await body()).seo.title,"New metadata");
    assert.deepEqual((await body()).blocks,beforeInvalid.blocks);
    await button("Revert code changes").click();
    assert.equal(await source.evaluate(input=>input.checkValidity()),true);
    assert.equal(await page.locator("#pending").textContent(),"false");
    await button("Visual").click();

    const insert = page.locator(".ps-insert-menu > summary");
    await insert.focus();
    await insert.press("Enter");
    await button("Add paragraph").click();
    assert.equal(await page.locator(".ps-insert-menu").getAttribute("open"),null);
    assert.equal(await insert.evaluate(element=>document.activeElement===element),true);
    await insert.press("Enter");
    await button("Add heading").focus();
    await button("Add heading").press("Escape");
    assert.equal(await page.locator(".ps-insert-menu").getAttribute("open"),null);
    assert.equal(await insert.evaluate(element=>document.activeElement===element),true);
    await insert.press("Enter");
    await page.locator("#body").click();
    assert.equal(await page.locator(".ps-insert-menu").getAttribute("open"),null);
    await insert.evaluate(element=>new Promise(resolve=>requestAnimationFrame(()=>resolve(document.activeElement===element)))).then(focused=>assert.equal(focused,true));
    assert.equal((await body()).blocks.length,4);
    assert.deepEqual((await body()).blocks.slice(0,3).map(block=>block.id),ids);
    assert.equal(await page.locator(".ps-classic-status").textContent(),"Words: 7");

    await button("Block editor").click();
    assert.equal(await page.locator(".ps-block").count(),4);
    await button("Classic editor").click();
    await editor.waitFor();
    await button("Edit JSON").click();
    const json = page.getByRole("textbox",{name:"Article body JSON",exact:true});
    const mixed = {format:"pressprout.blocks",version:1,blocks:[
      first.blocks[0],{id:"20000000-0000-4000-8000-000000000001",type:"extension.custom",version:1,attrs:{private:"preserved"}},
    ]};
    await json.fill(JSON.stringify(mixed));
    await button("Visual editor").click();
    assert.equal(await page.locator(".ps-classic-body").count(),0);
    assert.deepEqual(await body(),mixed);
    assert.equal(await page.locator(".ps-block").count(),2);

    await button("Edit JSON").click();
    await json.fill("[]");
    await button("Visual editor").click();
    await editor.focus();
    assert.deepEqual(await body(),[]);
    // Without the desk stylesheet an empty editor has no height, and fill() waits for a visible one.
    await page.keyboard.type("A new page begins here");
    assert.equal((await body()).blocks[0].attrs.text,"A new page begins here");
    await page.getByRole("group",{name:"Article body structure",exact:true}).getByRole("button",{name:"Bulleted list",exact:true}).click();
    assert.equal(await structure.getByRole("button",{name:"Add list item",exact:true}).count(),1);
    assert.equal(await structure.getByRole("button",{name:"Indent list item",exact:true}).count(),1);
    assert.equal(await structure.getByRole("button",{name:"Block quote",exact:true}).isDisabled(),true);
    assert.equal(await style.locator('option[value="2"]').isDisabled(),true);
    const list = (await body()).blocks[0];
    assert.equal(list.type,"core.list");
    assert.deepEqual((await body()).list_blocks,[list.id]);
    const itemID=list.attrs.items[0].id;
    await page.locator(".ps-classic-tabs").getByRole("button",{name:"Code",exact:true}).click();
    const listSource=await source.inputValue();
    await source.fill(listSource.replace("<ul>","<ul><li>Inserted item</li>"));
    assert.equal((await body()).blocks[0].id,list.id);
    assert.equal((await body()).blocks[0].attrs.items[1].id,itemID);
    await button("Visual").click();
    await page.locator(".ps-body-excerpt > summary").click();
    await page.getByLabel("Excerpt (optional)",{exact:true}).fill("A concise summary");
    assert.equal((await body()).excerpt,"A concise summary");
    assert.equal((await body()).blocks[0].attrs.items[1].id,itemID);

    await page.locator(".ps-classic-tabs").getByRole("button",{name:"Code",exact:true}).click();
    await source.fill('<p data-private="keep">Pending source</p>');
    await button("Add external block").click();
    assert.match(await source.inputValue(),/data-private/);
    assert.equal(await page.locator("#pending").textContent(),"true");
    await source.fill("<p>A replacement must not erase the extension</p>");
    assert.equal(await source.evaluate(input=>input.checkValidity()),false);
    assert.equal((await body()).blocks.at(-1).attrs.private,"Keep this");
    await button("Revert code changes").click();
    assert.equal(await page.locator(".ps-classic-body").count(),0);
    assert.equal((await body()).blocks.at(-1).attrs.private,"Keep this");
  } finally {await browser.close();}
});
