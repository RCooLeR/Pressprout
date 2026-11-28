// Real media-library controls must never fetch private images before an operator asks.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("private media previews load on demand, hide, retry and discard stale versions under the admin CSP", {timeout:60_000}, async () => {
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const image = (number, file, name, type) => ({version_id:id(number), file_id:id(file), name, detected_type:type, bytes:123, editorial:false});
  const latest = image(1,11,"Alpha.png","image/png"), other = image(2,12,"Beta.gif","image/gif"), old = image(3,11,"Alpha old.jpg","image/jpeg");
  const items = [latest,other,image(4,14,"Document.pdf","application/pdf"),image(5,15,"Drawing.svg","image/svg+xml")];
  const {outputFiles} = await build({stdin:{contents:`
    import React from "react";import {createRoot} from "react-dom/client";import {Media} from "./src/media";
    createRoot(document.getElementById("root")).render(<div className="ps-admin"><Media onOpen={() => {}} onDirty={() => {}} session={{can_operate:true}}/></div>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  let jpeg;
  const previews = [];
  const descriptions = new Map([[latest.version_id,{description:"",revision:0}],[old.version_id,{description:"Older photograph",revision:1}]]);
  const descriptionWrites = [];
  const statuses = new Map();
  const waiting = new Map();
  const released = new Map();
  let oversized = false;
  let unsupported = false;
  let malformed = false;
  const server = createServer(async (request,response) => {
    if (request.url === "/bundle.js") {response.setHeader("Content-Type","application/javascript");response.end(outputFiles[0].text);return;}
    if (request.url === "/admin.css") {response.setHeader("Content-Type","text/css");response.end(css);return;}
    const descriptionMatch = request.url.match(/^\/api\/v1\/media\/versions\/([^/]+)\/description$/);
    if (descriptionMatch) {
      const version = descriptionMatch[1];
      let saved = descriptions.get(version);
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
    const match = request.url.match(/^\/api\/v1\/media\/versions\/([^/]+)\/preview$/);
    if (match) {
      const version=match[1];previews.push({version,cookie:request.headers.cookie,accept:request.headers.accept});
      if (waiting.has(version)) await new Promise(resolve => released.set(version,resolve));
      const status=statuses.get(version) ?? 200;
      response.statusCode=status;response.setHeader("Cache-Control","private, no-store");
      response.setHeader("Content-Type",unsupported ? "image/svg+xml" : status === 200 ? "image/jpeg" : "application/problem+json");
      if (status === 200 && oversized) {response.write(Buffer.alloc(2*1024*1024));response.end(Buffer.alloc(1));return;}
      response.end(status !== 200 ? JSON.stringify({title:"Preview rejected"}) : malformed ? Buffer.from("Not a JPEG") : jpeg);return;
    }
    if (request.url.startsWith("/api/")) {
      response.setHeader("Content-Type","application/json");
      response.end(JSON.stringify({items:request.url === `/api/v1/media/files/${latest.file_id}/versions` ? [latest,old] : items}));return;
    }
    response.setHeader("Content-Type","text/html");
    response.setHeader("Content-Security-Policy","default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'");
    response.end('<link rel="stylesheet" href="/admin.css"><div id="root"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise(resolve => server.listen(0,"127.0.0.1",resolve));
  const origin=`http://127.0.0.1:${server.address().port}`;
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context=await browser.newContext();
    await context.addCookies([{name:"session",value:"preview-session",url:origin}]);
    const page=await context.newPage();page.setDefaultTimeout(5000);
    await page.addInitScript(() => {
      const fetch=window.fetch;window.previewOptions=[];
      window.fetch=(input,options) => {
        if (String(input).endsWith("/preview")) window.previewOptions.push({credentials:options.credentials,cache:options.cache,redirect:options.redirect});
        return fetch(input,options);
      };
    });
    await page.goto(origin);
    jpeg=Buffer.from(await page.evaluate(() => {
      const canvas=document.createElement("canvas");canvas.width=2;canvas.height=2;
      return canvas.toDataURL("image/jpeg").split(",")[1];
    }),"base64");
    const row=version => page.getByRole("listitem").filter({has:page.getByText(version,{exact:true})});
    const preview=version => row(version).getByRole("button",{name:/^Preview image /});
    const hide=version => row(version).getByRole("button",{name:/^Hide preview /});
    const loaded=async name => {
      const image=page.getByRole("img",{name:`Preview of ${name}`,exact:true});
      await image.waitFor();await image.evaluate(element => element.decode());return image;
    };
    await row(latest.version_id).waitFor();assert.equal(previews.length,0);
    assert.equal(await row(id(4)).getByRole("button",{name:/^Preview image /}).count(),0);
    assert.equal(await row(id(5)).getByRole("button",{name:/^Preview image /}).count(),0);
    await preview(latest.version_id).focus();await page.keyboard.press("Enter");
    const thumbnail=await loaded(latest.name);
    assert.match(await thumbnail.getAttribute("src"),/^data:image\/jpeg;base64,/);
    assert.deepEqual(previews,[{version:latest.version_id,cookie:"session=preview-session",accept:"image/jpeg"}]);
    assert.deepEqual(await page.evaluate(() => window.previewOptions),[{credentials:"same-origin",cache:"no-store",redirect:"error"}]);
    await hide(latest.version_id).click();assert.equal(await page.getByRole("img").count(),0);assert.equal(previews.length,1);

    for (const [status,text] of [[422,"could not be decoded"],[503,"temporarily unavailable"],[429,"capacity is busy"],[403,"can no longer open"],[401,"session ended"]]) {
      statuses.set(latest.version_id,status);await preview(latest.version_id).click();
      await page.getByRole("alert").filter({hasText:text}).waitFor();assert.equal(await page.getByRole("img").count(),0);
      statuses.set(latest.version_id,200);await page.getByRole("button",{name:"Retry image preview",exact:true}).click();
      await loaded(latest.name);await hide(latest.version_id).click();
    }
    oversized=true;await preview(latest.version_id).click();
    await page.getByRole("alert").filter({hasText:"2 MiB"}).waitFor();await hide(latest.version_id).click();oversized=false;
    unsupported=true;await preview(latest.version_id).click();
    await page.getByRole("alert").filter({hasText:"unsupported preview image"}).waitFor();await hide(latest.version_id).click();unsupported=false;
    malformed=true;await preview(latest.version_id).click();
    await page.getByRole("alert").filter({hasText:"could not be displayed"}).waitFor();await hide(latest.version_id).click();malformed=false;

    waiting.set(latest.version_id,true);await preview(latest.version_id).click();
    await page.getByRole("status").filter({hasText:"Loading private image preview"}).waitFor();
    const replaced=page.waitForEvent("requestfailed",{predicate:request => request.url().endsWith(`/${latest.version_id}/preview`)});
    await preview(other.version_id).click();await replaced;await loaded(other.name);
    released.get(latest.version_id)();waiting.delete(latest.version_id);
    assert.equal(await page.getByRole("img").count(),1);assert.equal(await hide(latest.version_id).count(),0);
    await row(latest.version_id).getByRole("button",{name:"Versions and replacement",exact:true}).click();
    await row(old.version_id).waitFor();assert.equal(await page.getByRole("img").count(),0);
    const beforeHistory=previews.length;await preview(old.version_id).click();await loaded(old.name);
    assert.equal(previews.length,beforeHistory+1);assert.equal(previews.at(-1).version,old.version_id);
    await page.getByRole("button",{name:"All private files",exact:true}).click();
    await row(other.version_id).waitFor();assert.equal(await page.getByRole("img").count(),0);

    waiting.set(latest.version_id,true);await preview(latest.version_id).click();
    await page.getByRole("status").filter({hasText:"Loading private image preview"}).waitFor();
    const closed=page.waitForEvent("requestfailed",{predicate:request => request.url().endsWith(`/${latest.version_id}/preview`)});
    await hide(latest.version_id).click();await closed;released.get(latest.version_id)();waiting.delete(latest.version_id);
    assert.equal(await page.getByRole("img").count(),0);

    const field=page.getByLabel("Version description",{exact:true});
    const edit=version=>row(version).getByRole("button",{name:/^Edit description /});
    const save=page.getByRole("button",{name:"Save media description",exact:true});
    assert.equal(await edit(id(4)).count(),0);
    assert.equal(await field.count(),0);
    await edit(latest.version_id).click();
    await field.fill("Reading room");
    await save.click();
    await page.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:latest.version_id,description:"Reading room",revision:'"0"'});

    descriptions.set(latest.version_id,{description:"Reading room with a window",revision:2});
    await field.fill("Reading room and oak shelves");
    await save.click();
    await page.getByRole("alert").filter({hasText:"saved description changed"}).waitFor();
    assert.equal(await save.isDisabled(),true);
    await page.getByRole("button",{name:"Load latest description",exact:true}).click();
    await page.getByText("Saved description: Reading room with a window",{exact:true}).waitFor();
    assert.equal(await field.inputValue(),"Reading room and oak shelves");
    await save.click();
    await page.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.equal(descriptionWrites.at(-1).revision,'"2"');

    await row(latest.version_id).getByRole("button",{name:"Versions and replacement",exact:true}).click();
    await edit(old.version_id).click();
    await field.waitFor();
    assert.equal(await field.inputValue(),"Older photograph");
    await field.fill("");
    await save.click();
    await page.getByRole("status").filter({hasText:"Media description cleared"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:old.version_id,description:"",revision:'"1"'});
    assert.equal(descriptions.get(latest.version_id).description,"Reading room and oak shelves");
    await field.fill("   ");
    assert.equal(await save.isDisabled(),true);

    const atLimit="é".repeat(512);
    await field.fill(`  ${atLimit}é  `);
    await page.getByRole("alert").filter({hasText:"1024 UTF-8 bytes"}).waitFor();
    assert.equal(await save.isDisabled(),true);
    await field.fill(`  ${atLimit}  `);
    await save.click();
    await page.getByRole("status").filter({hasText:"Media description saved"}).waitFor();
    assert.deepEqual(descriptionWrites.at(-1),{version:old.version_id,description:atLimit,revision:'"2"'});
    assert.equal(await field.inputValue(),atLimit);
    assert.equal(await save.isDisabled(),true);
  } finally {for (const release of released.values()) release();await browser.close();server.closeAllConnections();await new Promise(resolve => server.close(resolve));}
});
