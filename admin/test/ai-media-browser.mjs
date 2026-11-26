// Exercise image search consent, conflict handling and explicit local placement with the real review component.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("saved image suggestions require consent and preserve current content until ordinary save",{timeout:60_000},async()=> {
  const id=number=>`10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const article={content_id:id(1),version:3,draft_revision:2,locale:"en",title:"Saved article"};
  const initial={title:"Local title",slug:"Local slug",values:[{custom:"Local custom value"}],featuredImage:id(2),
    body:JSON.stringify({format:"pressprout.blocks",version:1,seo:{title:"Local search title"},blocks:[{id:id(3),type:"core.paragraph",version:1,attrs:{text:"Local paragraph"}}]})};
  const session={site_id:id(4),user_id:id(5),username:"editor",role:"editor",can_edit:true,can_operate:false,ai_media_suggestions:true};
  const image={version_id:id(6),name:"Observed flower.jpg"};
  const readingRoom={version_id:id(9),name:"IMG_0142.jpg",description:"Reading room with oak bookshelves"};
  const {outputFiles}=await build({stdin:{contents:`
    import React,{useState} from "react";import {createRoot} from "react-dom/client";import {AIMediaSuggestions} from "./src/ai-media-suggestions";
    import {DeskLanguageProvider, DeskLanguageSelect} from "./src/desk-language";
    function Harness(){const [article,setArticle]=useState(${JSON.stringify(article)});const [draft,setDraft]=useState(${JSON.stringify(initial)});const [busy,setBusy]=useState(false);
      return <main><DeskLanguageSelect/><label>Current cover<input value={draft.featuredImage} onChange={e=>setDraft({...draft,featuredImage:e.target.value})}/></label>
        <label>Current body<textarea value={draft.body} onChange={e=>setDraft({...draft,body:e.target.value})}/></label>
        <AIMediaSuggestions key={article.version} article={article} session={${JSON.stringify(session)}} draft={draft} disabled={busy}
          apply={next=>setDraft(previous=>({...previous,body:next.body,featuredImage:next.featuredImage}))}/>
        <button onClick={async()=>{setBusy(true);await fetch('/api/v1/content/'+article.content_id,{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(draft)});
          setArticle({...article,version:article.version+1});setBusy(false);}}>Save draft</button></main>;
    }createRoot(document.getElementById('root')).render(<DeskLanguageProvider><Harness/></DeskLanguageProvider>);
  `,loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url))},bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const requests=[];
  let currentSession=session, remoteVersion=article.version, available=true, noMatch=false, delayed=false, release, jpeg;
  const server=createServer(async(request,response)=> {
    if(request.url==="/bundle.js"){response.setHeader("Content-Type","application/javascript");response.end(outputFiles[0].text);return;}
    if(!request.url.startsWith("/api/")){response.setHeader("Content-Type","text/html");response.end('<div id="root"></div><script type="module" src="/bundle.js"></script>');return;}
    let raw="";for await(const chunk of request)raw+=chunk;
    const body=raw?JSON.parse(raw):undefined;requests.push({path:request.url,method:request.method,version:request.headers["if-match"],body});
    response.setHeader("Content-Type","application/json");
    if(request.url.endsWith("/ai-media-suggestions")){
      const result={revision:article.draft_revision,placement:body.placement,...(!noMatch?{image:body.description_query ? readingRoom : image}:{})};
      if(delayed)await new Promise(resolve=>release=resolve);response.end(JSON.stringify(result));return;
    }
    if(request.url==="/api/v1/session"){response.end(JSON.stringify(currentSession));return;}
    if(request.url.includes("/ai-media-preview/")){
      response.setHeader("Content-Type","image/jpeg");
      response.setHeader("Cache-Control","private, no-store");
      response.end(jpeg);return;
    }
    if(request.url.startsWith("/api/v1/media/selections/summaries")){
      const selection=request.url.endsWith(readingRoom.version_id) ? readingRoom : image;
      response.end(JSON.stringify({items:available?[{...selection,detected_type:"image/jpeg",editorial:true,featured_rendition:true,inline_rendition:true}]:[]}));return;
    }
    response.end(JSON.stringify({...article,version:remoteVersion}));
  });
  await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});
  try {
    const page=await browser.newPage({locale:"en-US"});page.setDefaultTimeout(5000);
    const button=name=>page.getByRole("button",{name,exact:true});
    const open=async(placement="inline")=> {
      await page.goto(`http://127.0.0.1:${server.address().port}`);
      assert.equal(await page.getByLabel("Image-search brief").count(),0);
      await page.getByText("Find an image with AI",{exact:true}).focus();await page.keyboard.press("Enter");
      await page.getByLabel("Image-search brief").fill("Choose a filename for observed red flower petals");
      await page.getByLabel("Literal filename prefix (optional)").fill("Flower ");
      await page.getByLabel("Suggested image placement",{exact:true}).selectOption(placement);
    };
    const find=async()=>{await button("Share brief and filenames to find an image").click();await page.getByRole("region",{name:"Review suggested image"}).waitFor();};
    await open();assert.equal(requests.length,0);
    await find();assert.deepEqual(requests[0],{path:`/api/v1/content/${article.content_id}/ai-media-suggestions`,method:"POST",version:'"3"',
      body:{brief:"Choose a filename for observed red flower petals",prefix:"Flower ",placement:"inline"}});
    assert.equal(await button("Append suggested inline image").isDisabled(),true);
    assert.equal(await button("Preview suggested image").count(),1);
    assert.equal(requests.some(request=>request.path.includes("/ai-media-preview/")),false);
    const working=JSON.parse(initial.body);working.blocks[0].attrs.text="Edited while model reviewed";
    await page.getByLabel("Current body").fill(JSON.stringify(working));
    await page.getByLabel("Suggested image alt text").fill("Observed red petals around a yellow center");
    await page.getByLabel("Suggested image caption (optional)").fill("An observed flower detail");
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    const translatedAlt = page.getByLabel("Альтернативний текст запропонованого зображення",{exact:true});
    assert.equal(await translatedAlt.inputValue(),"Observed red petals around a yellow center");
    assert.equal(await translatedAlt.getAttribute("lang"),"en");
    assert.equal(await page.getByLabel("Підпис запропонованого зображення (необов’язково)",{exact:true}).inputValue(),"An observed flower detail");
    assert.equal(requests.length,1);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    await button("Append suggested inline image").focus();await page.keyboard.press("Enter");
    await page.getByRole("status").filter({hasText:"inline image appended"}).waitFor();
    const current=JSON.parse(await page.getByLabel("Current body").inputValue());
    assert.equal(current.blocks[0].attrs.text,"Edited while model reviewed");assert.deepEqual(current.seo,working.seo);
    assert.equal(current.blocks[1].type,"core.image");assert.notEqual(current.blocks[1].id,id(3));
    assert.deepEqual(current.blocks[1].attrs,{version_id:image.version_id,alt:"Observed red petals around a yellow center",caption:"An observed flower detail"});
    assert.equal(await page.getByLabel("Current cover").inputValue(),initial.featuredImage);
    assert.equal(requests.some(request=>request.method==="PUT"),false);
    const saved=page.waitForResponse(response=>response.request().method()==="PUT");await button("Save draft").click();await saved;
    assert.equal(requests.at(-1).body.title,initial.title);assert.equal(requests.at(-1).body.slug,initial.slug);assert.deepEqual(requests.at(-1).body.values,initial.values);

    await open("featured");await find();await page.getByLabel("Current cover").fill(id(7));
    assert.equal(await button("Use as featured image").isDisabled(),true);await page.getByRole("status").filter({hasText:"Your featured image changed"}).waitFor();
    await open("featured");await find();await button("Use as featured image").click();
    await page.getByRole("status").filter({hasText:"featured image added"}).waitFor();assert.equal(await page.getByLabel("Current cover").inputValue(),image.version_id);
    assert.equal(await page.getByLabel("Current body").inputValue(),initial.body);
    await open();await find();await page.getByRole("checkbox",{name:"Suggested image is decorative",exact:true}).check();
    await button("Append suggested inline image").click();await page.getByRole("status").filter({hasText:"inline image appended"}).waitFor();
    assert.deepEqual(JSON.parse(await page.getByLabel("Current body").inputValue()).blocks[1].attrs,{version_id:image.version_id,alt:"",caption:"",decorative:true});

    for(const reject of ["media","version","session"]){
      await open("featured");await find();if(reject==="media")available=false;if(reject==="version")remoteVersion++;if(reject==="session")currentSession={...session,user_id:id(8)};
      await button("Use as featured image").click();await page.getByRole("alert").waitFor();
      assert.equal(await page.getByLabel("Current cover").inputValue(),initial.featuredImage);assert.equal(await page.getByLabel("Current body").inputValue(),initial.body);
      available=true;remoteVersion=article.version;currentSession=session;
    }
    noMatch=true;await open();await button("Share brief and filenames to find an image").click();
    await page.getByRole("status").filter({hasText:"No matching available image"}).waitFor();assert.equal(await button("Append suggested inline image").count(),0);noMatch=false;
    await open();delayed=true;await button("Share brief and filenames to find an image").click();
    const canceled=page.waitForEvent("requestfailed",{predicate:request=>request.url().endsWith("/ai-media-suggestions")});
    await page.getByLabel("Literal filename prefix (optional)").fill("Different");await canceled;release();delayed=false;
    assert.equal(await page.getByRole("region",{name:"Review suggested image"}).count(),0);

    await open("featured");
    await page.getByLabel("Literal filename prefix (optional)").fill("IMG_");
    await page.getByLabel("Description search words (optional)").fill("  reading room  ");
    const described=button("Share brief, filenames and descriptions to find an image");
    assert.equal(await button("Share brief and filenames to find an image").count(),0);
    await described.click();
    const review=page.getByRole("region",{name:"Review suggested image"});
    await review.getByRole("heading",{name:readingRoom.name,exact:true}).waitFor();
    await review.getByText(readingRoom.version_id,{exact:true}).waitFor();
    await review.getByText(`Operator description: ${readingRoom.description}`,{exact:true}).waitFor();
    assert.equal(requests.at(-1).body.description_query,"reading room");
    assert.equal(requests.at(-1).body.prefix,"IMG_");
    jpeg=Buffer.from(await page.evaluate(() => document.createElement("canvas").toDataURL("image/jpeg").split(",")[1]),"base64");
    await button("Preview suggested image").click();
    const approved=review.getByRole("img",{name:`Preview of ${readingRoom.name}`,exact:true});
    await approved.waitFor();
    await approved.evaluate(image=>image.decode());
    assert.equal(requests.at(-1).path,`/api/v1/content/${article.content_id}/ai-media-preview/featured/${readingRoom.version_id}?article_version=3`);
    const beforeLanguageSwitch = requests.length;
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await page.getByRole("img",{name:`Попередній перегляд «${readingRoom.name}»`,exact:true}).waitFor();
    assert.equal(requests.length,beforeLanguageSwitch);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    await page.getByLabel("Description search words (optional)").fill("entrance");
    assert.equal(await review.count(),0);
    await page.getByLabel("Description search words (optional)").fill("reading room");
    await described.click();
    await review.waitFor();
    available=false;
    await button("Use as featured image").click();
    await page.getByRole("alert").filter({hasText:"no longer available"}).waitFor();
    assert.equal(await page.getByLabel("Current cover").inputValue(),initial.featuredImage);
    available=true;
    await described.click();
    await review.waitFor();
    await button("Use as featured image").click();
    await page.getByRole("status").filter({hasText:"featured image added"}).waitFor();
    assert.equal(await page.getByLabel("Current cover").inputValue(),readingRoom.version_id);
  }finally{release?.();await browser.close();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));}
});
