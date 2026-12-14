// Private image previews under the admin CSP: the shared preview component loads on demand,
// reports each failure and drops stale requests; the library's grid fetches thumbnails of
// images only (rasters as JPEG, an SVG as its sanitized document), as data URLs with the
// session cookie; descriptions are edited per version in the attachment details.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("private media previews load on demand, retry, discard stale versions and keep descriptions per version", {timeout:60_000}, async () => {
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const image = (number, file, name, type, created) => ({version_id:id(number), file_id:id(file), name, detected_type:type, bytes:123, editorial:false,
    created_at:created, attached:false});
  const latest = image(9,11,"Alpha.png","image/png","2026-11-20T10:00:00Z"), other = image(8,12,"Beta.gif","image/gif","2026-11-19T10:00:00Z");
  const old = image(3,11,"Alpha old.jpg","image/jpeg","2026-10-01T10:00:00Z");
  const drawing = image(5,15,"Drawing.svg","image/svg+xml","2026-11-01T09:00:00Z");
  const items = [{...latest, version_count:2},other,image(4,14,"Document.pdf","application/pdf","2026-11-01T10:00:00Z"),drawing];
  const svg = Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="8" height="4" viewBox="0 0 8 4"><rect width="8" height="4" fill="#1f4d38"/></svg>');
  const {outputFiles} = await build({stdin:{contents:`
    import React from "react";import {createRoot} from "react-dom/client";
    import {Media} from "./src/features/media/library";import {MediaPreview} from "./src/media-preview";
    const params = new URLSearchParams(location.search);
    function Previews() {
      const [version, setVersion] = React.useState(${JSON.stringify(latest)});
      const [shown, setShown] = React.useState(false);
      return <div><button type="button" onClick={() => setShown(value => !value)}>Toggle preview</button>
        <button type="button" onClick={() => setVersion(${JSON.stringify(other)})}>Switch version</button>
        {shown && <MediaPreview key={version.version_id} version={version}/>}</div>;
    }
    createRoot(document.getElementById("root")).render(<div className="ps-admin">{params.get("view") === "preview" ? <Previews/>
      : <Media onOpen={() => {}} onDirty={() => {}} session={{capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings","content"]}}/>}</div>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  let jpeg;
  const previews = [];
  const descriptions = new Map([[latest.version_id,{description:"",revision:0}],[old.version_id,{description:"Older photograph",revision:1}]]);
  const descriptionWrites = [];
  const statuses = new Map();
  const waiting = new Map();
  const released = new Map();
  let oversized = false, unsupported = false, malformed = false;
  const server = createServer(async (request,response) => {
    const url = new URL(request.url, "http://localhost");
    if (url.pathname === "/bundle.js") {response.setHeader("Content-Type","application/javascript");response.end(outputFiles[0].text);return;}
    if (url.pathname === "/admin.css") {response.setHeader("Content-Type","text/css");response.end(css);return;}
    const descriptionMatch = url.pathname.match(/^\/api\/v1\/media\/versions\/([^/]+)\/description$/);
    if (descriptionMatch) {
      const version = descriptionMatch[1];
      let saved = descriptions.get(version) ?? {description:"",revision:0};
      response.setHeader("Content-Type","application/json");
      if (request.method === "PUT") {
        let raw = "";
        for await (const chunk of request) raw += chunk;
        const {description} = JSON.parse(raw);
        descriptionWrites.push({version,description,revision:request.headers["if-match"]});
        if (request.headers["if-match"] !== `"${saved.revision}"`) {
          response.statusCode = 412;
          response.end(JSON.stringify({title:"Description changed"}));return;
        }
        saved = {description,revision:saved.revision+1};
        descriptions.set(version,saved);
      }
      response.end(JSON.stringify({version_id:version,...saved}));return;
    }
    const match = url.pathname.match(/^\/api\/v1\/media\/versions\/([^/]+)\/preview$/);
    if (match) {
      const version=match[1];previews.push({version,cookie:request.headers.cookie,accept:request.headers.accept});
      if (waiting.has(version)) await new Promise(resolve => released.set(version,resolve));
      const status=statuses.get(version) ?? 200;
      response.statusCode=status;response.setHeader("Cache-Control","private, no-store");
      const drawn = version === drawing.version_id;
      response.setHeader("Content-Type",unsupported ? "image/png" : status !== 200 ? "application/problem+json" : drawn ? "image/svg+xml" : "image/jpeg");
      if (status === 200 && oversized) {response.write(Buffer.alloc(2*1024*1024));response.end(Buffer.alloc(1));return;}
      response.end(status !== 200 ? JSON.stringify({title:"Preview rejected"}) : malformed ? Buffer.from("Not a JPEG") : drawn ? svg : jpeg);return;
    }
    if (url.pathname.startsWith("/api/")) {
      response.setHeader("Content-Type","application/json");
      if (url.pathname.endsWith("/texts")) {response.end(JSON.stringify({version_id:"", locale:url.searchParams.get("locale"), alt:"", caption:"", revision:0}));return;}
      if (url.pathname === "/api/v1/site/reading") {response.end(JSON.stringify({default_locale:"en", locales:[{locale:"en"}]}));return;}
      if (url.pathname === "/api/v1/media/files/months") {response.end(JSON.stringify({items:[{month:"2026-11", files:4}]}));return;}
      const versions = url.pathname.match(/^\/api\/v1\/media\/files\/([^/]+)\/versions$/);
      response.end(JSON.stringify({items:!versions ? items : versions[1] === latest.file_id ? [latest,old] : items.filter(item => item.file_id === versions[1])}));return;
    }
    response.setHeader("Content-Type","text/html");
    response.setHeader("Content-Security-Policy","default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'");
    response.end('<link rel="stylesheet" href="/admin.css"><div id="root"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise(resolve => server.listen(0,"127.0.0.1",resolve));
  const origin=`http://127.0.0.1:${server.address().port}`;
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context=await browser.newContext({locale:"en-US"});
    await context.addCookies([{name:"session",value:"preview-session",url:origin}]);
    const page=await context.newPage();page.setDefaultTimeout(5000);
    const violations=[];
    page.on("console",message => { if (/Content Security Policy/i.test(message.text())) violations.push(message.text()); });
    await page.addInitScript(() => {
      const fetch=window.fetch;window.previewOptions=[];
      window.fetch=(input,options) => {
        if (String(input).endsWith("/preview")) window.previewOptions.push({credentials:options.credentials,cache:options.cache,redirect:options.redirect});
        return fetch(input,options);
      };
    });
    await page.goto(origin+"/?view=preview");
    jpeg=Buffer.from(await page.evaluate(() => {
      const canvas=document.createElement("canvas");canvas.width=2;canvas.height=2;
      return canvas.toDataURL("image/jpeg").split(",")[1];
    }),"base64");
    const button=name=>page.getByRole("button",{name,exact:true});
    const loaded=async name => {
      const picture=page.getByRole("img",{name:`Preview of ${name}`,exact:true});
      await picture.waitFor();await picture.evaluate(element => element.decode());return picture;
    };

    // The shared preview component fetches nothing until asked, then reports every failure.
    assert.equal(previews.length,0);
    await button("Toggle preview").click();
    const shown=await loaded(latest.name);
    assert.match(await shown.getAttribute("src"),/^data:image\/jpeg;base64,/);
    assert.deepEqual(previews,[{version:latest.version_id,cookie:"session=preview-session",accept:"image/jpeg, image/svg+xml"}]);
    assert.deepEqual(await page.evaluate(() => window.previewOptions),[{credentials:"same-origin",cache:"no-store",redirect:"error"}]);
    await button("Toggle preview").click();
    for (const [status,text] of [[422,"could not be decoded"],[503,"temporarily unavailable"],[429,"capacity is busy"],[403,"can no longer open"],[401,"session ended"]]) {
      statuses.set(latest.version_id,status);await button("Toggle preview").click();
      await page.getByRole("alert").filter({hasText:text}).waitFor();assert.equal(await page.getByRole("img").count(),0);
      statuses.set(latest.version_id,200);await button("Retry image preview").click();
      await loaded(latest.name);await button("Toggle preview").click();
    }
    for (const [flag,text] of [["oversized","2 MiB"],["unsupported","unsupported preview image"],["malformed","could not be displayed"]]) {
      if (flag === "oversized") oversized=true; else if (flag === "unsupported") unsupported=true; else malformed=true;
      await button("Toggle preview").click();
      await page.getByRole("alert").filter({hasText:text}).waitFor();await button("Toggle preview").click();
      oversized=unsupported=malformed=false;
    }
    waiting.set(latest.version_id,true);await button("Toggle preview").click();
    await page.getByRole("status").filter({hasText:"Loading private image preview"}).waitFor();
    const replaced=page.waitForEvent("requestfailed",{predicate:request => request.url().endsWith(`/${latest.version_id}/preview`)});
    await button("Switch version").click();await replaced;await loaded(other.name);
    released.get(latest.version_id)();waiting.delete(latest.version_id);
    assert.equal(await page.getByRole("img").count(),1);

    // The grid loads thumbnails of decodable images only, as data URLs.
    previews.length=0;
    await page.evaluate(() => { window.previewOptions=[]; });
    await page.goto(origin+"/");
    const tile=name=>page.getByRole("link",{name,exact:true});
    await tile("Document.pdf").waitFor();
    await page.waitForFunction(() => document.querySelectorAll(".ps-tile img").length >= 3);
    const fetched=[...new Set(previews.map(entry => entry.version))].sort();
    assert.deepEqual(fetched,[other.version_id,latest.version_id,drawing.version_id].sort(),"only images (not the PDF) request previews");
    assert.ok(previews.every(entry => entry.cookie === "session=preview-session" && entry.accept === "image/jpeg, image/svg+xml"));
    assert.ok((await page.evaluate(() => window.previewOptions)).every(entry => entry.credentials === "same-origin" && entry.cache === "no-store" && entry.redirect === "error"));
    for (const source of await page.locator(".ps-tile img").evaluateAll(images => images.map(element => element.getAttribute("src")))) {
      assert.match(source,/^data:image\/(jpeg|svg\+xml);base64,/);
    }
    assert.match(await tile("Drawing.svg").locator("img").getAttribute("src"),/^data:image\/svg\+xml;base64,/);
    assert.equal(await tile("Document.pdf").locator("img").count(),0);

    // Descriptions belong to one version: the newest by default, an older one from Versions.
    await tile(latest.name).click();
    const dialog=page.getByRole("dialog",{name:"Attachment details"});
    await dialog.waitFor();
    const field=dialog.getByLabel("Version description",{exact:true});
    const save=dialog.getByRole("button",{name:"Save media description",exact:true});
    await field.fill("Reading room");
    await save.click();
    await dialog.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:latest.version_id,description:"Reading room",revision:'"0"'});

    descriptions.set(latest.version_id,{description:"Reading room with a window",revision:2});
    await field.fill("Reading room and oak shelves");
    await save.click();
    await dialog.getByRole("alert").filter({hasText:"saved description changed"}).waitFor();
    assert.equal(await save.isDisabled(),true);
    await dialog.getByRole("button",{name:"Load latest description",exact:true}).click();
    await dialog.getByText("Saved description: Reading room with a window",{exact:true}).waitFor();
    assert.equal(await field.inputValue(),"Reading room and oak shelves");
    await save.click();
    await dialog.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.equal(descriptionWrites.at(-1).revision,'"2"');

    await dialog.getByRole("link",{name:"Versions (2)"}).click();
    await dialog.getByRole("button",{name:"Show this version",exact:true}).click();
    await dialog.getByText("You are looking at an older version.").waitFor();
    await field.waitFor();
    await page.waitForFunction(() => document.querySelector("textarea[id^='media-description-input']")?.value === "Older photograph");
    await field.fill("");
    await save.click();
    await dialog.getByRole("status").filter({hasText:"Media description cleared"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:old.version_id,description:"",revision:'"1"'});
    assert.equal(descriptions.get(latest.version_id).description,"Reading room and oak shelves");
    await field.fill("   ");
    assert.equal(await save.isDisabled(),true);
    const atLimit="é".repeat(512);
    await field.fill(`  ${atLimit}é  `);
    await dialog.getByRole("alert").filter({hasText:"1024 UTF-8 bytes"}).waitFor();
    assert.equal(await save.isDisabled(),true);
    await field.fill(`  ${atLimit}  `);
    await save.click();
    await dialog.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:old.version_id,description:atLimit,revision:'"2"'});
    // A document has no description, only a caption.
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"detached"});
    await tile("Document.pdf").click();
    await dialog.getByRole("heading",{name:"Alt text and caption"}).waitFor();
    assert.equal(await dialog.getByLabel("Version description").count(),0);
    assert.equal(await dialog.getByLabel("Alternative text").count(),0);
    assert.deepEqual(violations,[]);
  } finally {for (const release of released.values()) release();await browser.close();server.closeAllConnections();await new Promise(resolve => server.close(resolve));}
});
