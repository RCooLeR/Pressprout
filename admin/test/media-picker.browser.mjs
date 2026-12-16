import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// The media picker the editors open: editors pick shared versions without private previews and
// receive the library alt text and caption for the article's language; operators can also
// upload inside the picker and pick several versions.
test("media picker returns versions with library texts and uploads for operators", {timeout:60_000}, async () => {
  const id = number => `80000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const version = (number, name, type = "image/png") => ({version_id:id(number), file_id:id(number + 100), name, detected_type:type, bytes:4096,
    created_at:"2026-11-20T10:00:00Z", editorial:true, featured_rendition:number === 9, inline_rendition:false});
  let selections = [version(9, "reading-room.png"), version(8, "seed-packet.jpg", "image/jpeg"), version(7, "winter-beds.png")];
  const {outputFiles} = await build({stdin:{contents:`
    import React from "react";import {createRoot} from "react-dom/client";import {MediaPicker} from "./src/features/media";
    const operator = new URLSearchParams(location.search).get("role") === "operator";
    const session = {username:"u", role:operator ? "admin" : "editor", capabilities:["content",...(operator ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])],   public_origin:""};
    function Harness() {
      const [open, setOpen] = React.useState(true);
      return <div className="ps-admin">{open ? <MediaPicker session={session} title="Featured image" confirmLabel="Set featured image"
        locale="uk" multiple={operator} initialSelection={location.search.includes("initial") ? ["${id(6)}"] : []} disabledIDs={new Set(["${id(7)}"])}
        onSelect={picks => { window.picks = picks; setOpen(false); }} onClose={() => { window.pickerClosed = true; setOpen(false); }}/>
        : <button type="button" onClick={() => setOpen(true)}>Choose image</button>}</div>;
    }
    createRoot(document.getElementById("root")).render(<Harness/>);
  `, loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  const requests = [];
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://localhost");
    if (url.pathname === "/bundle.js") {response.setHeader("Content-Type", "application/javascript"); response.end(outputFiles[0].text); return;}
    if (url.pathname === "/admin.css") {response.setHeader("Content-Type", "text/css"); response.end(css); return;}
    if (!url.pathname.startsWith("/api/")) {
      response.setHeader("Content-Type", "text/html");
      response.setHeader("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:");
      response.end('<link rel="stylesheet" href="/admin.css"><div id="root"></div><script type="module" src="/bundle.js"></script>');
      return;
    }
    requests.push(`${request.method} ${url.pathname}${url.search}`);
    response.setHeader("Content-Type", "application/json");
    if (url.pathname === "/api/v1/media/selections/summaries") {
      response.end(JSON.stringify({items:selections.filter(item => url.searchParams.get("ids").split(",").includes(item.version_id))})); return;
    }
    if (url.pathname === "/api/v1/media/selections") {
      const prefix = url.searchParams.get("prefix") ?? "";
      const items = selections.filter(item => item.name.startsWith(prefix));
      const before = url.searchParams.get("before");
      if (!before && !prefix) {response.end(JSON.stringify({items:items.slice(0, 2), next:items[1].version_id})); return;}
      response.end(JSON.stringify({items:before ? items.filter(item => item.version_id < before) : items})); return;
    }
    const texts = /^\/api\/v1\/media\/versions\/([^/]+)\/texts$/.exec(url.pathname);
    if (texts) {
      const saved = texts[1] === id(9) ? {alt:"Читальна зала", caption:"Східне крило."} : {alt:"", caption:""};
      response.end(JSON.stringify({version_id:texts[1], locale:url.searchParams.get("locale"), revision:texts[1] === id(9) ? 1 : 0, ...saved})); return;
    }
    if (url.pathname === "/api/v1/media/files" && request.method === "POST") {
      for await (const chunk of request) void chunk;
      const uploaded = version(20, url.searchParams.get("name"));
      response.statusCode = 201; response.end(JSON.stringify({...uploaded, editorial:false})); return;
    }
    if (url.pathname.endsWith("/preview")) {response.statusCode = 404; response.end("{}"); return;}
    response.statusCode = 404; response.end(JSON.stringify({title:"Not found"}));
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));

    // An editor picks a shared image; the pick carries the library texts for the article's language.
    await page.goto(origin + "/");
    const dialog = page.getByRole("dialog", {name:"Featured image"});
    await dialog.waitFor();
    const tile = name => dialog.getByRole("button", {name, exact:true});
    await tile("reading-room.png").waitFor();
    assert.equal(await dialog.getByRole("tab").count(), 0, "editors cannot upload");
    assert.ok(requests.includes("GET /api/v1/media/selections?limit=40&kind=image"), requests.join("\n"));
    await dialog.getByRole("button", {name:"Load more", exact:true}).click();
    await tile("winter-beds.png").waitFor();
    assert.equal(await tile("winter-beds.png").isDisabled(), true);
    const confirm = dialog.getByRole("button", {name:"Set featured image", exact:true});
    assert.equal(await confirm.isDisabled(), true);
    await tile("reading-room.png").click();
    assert.equal(await tile("reading-room.png").getAttribute("aria-pressed"), "true");
    const side = dialog.getByRole("complementary", {name:"Attachment details"});
    await side.getByText("Читальна зала", {exact:true}).waitFor();
    await side.getByText("Featured image prepared · Inline image not prepared", {exact:true}).waitFor();
    await tile("seed-packet.jpg").click();
    assert.equal(await tile("reading-room.png").getAttribute("aria-pressed"), "false", "one image at a time");
    await tile("reading-room.png").click();
    await dialog.getByRole("status").filter({hasText:"1 selected"}).waitFor();
    await confirm.click();
    await dialog.waitFor({state:"detached"});
    const picks = await page.evaluate(() => window.picks);
    assert.equal(picks.length, 1);
    assert.equal(picks[0].version.version_id, id(9));
    assert.deepEqual(picks[0].texts, {locale:"uk", alt:"Читальна зала", caption:"Східне крило."});
    assert.ok(!requests.some(entry => entry.endsWith("/preview")), "editors never request private previews");

    // Search narrows by filename; Escape closes without a pick.
    await page.getByRole("button", {name:"Choose image", exact:true}).click();
    await dialog.getByLabel("Search media").fill("seed");
    await dialog.getByRole("button", {name:"Search", exact:true}).click();
    await tile("seed-packet.jpg").waitFor();
    await tile("reading-room.png").waitFor({state:"detached"});
    await page.keyboard.press("Escape");
    await dialog.waitFor({state:"detached"});
    assert.equal(await page.evaluate(() => window.pickerClosed), true);
    await page.getByRole("button", {name:"Choose image", exact:true}).waitFor();

    // An operator uploads inside the picker; the new image is selected beside an existing one.
    await page.goto(origin + "/?role=operator");
    await dialog.waitFor();
    await dialog.getByRole("tab", {name:"Upload files"}).click();
    await dialog.getByLabel("New file", {exact:true}).setInputFiles({name:"new-cover.png", mimeType:"image/png", buffer:Buffer.from("png")});
    await tile("new-cover.png").waitFor();
    assert.equal(await dialog.getByRole("tab", {name:"Media Library"}).getAttribute("aria-selected"), "true");
    assert.equal(await tile("new-cover.png").getAttribute("aria-pressed"), "true");
    await tile("seed-packet.jpg").click();
    await dialog.getByRole("status").filter({hasText:"2 selected"}).waitFor();
    await dialog.getByRole("button", {name:"Set featured image", exact:true}).click();
    await dialog.waitFor({state:"detached"});
    const operatorPicks = await page.evaluate(() => window.picks.map(pick => [pick.version.name, pick.texts?.alt]));
    assert.deepEqual(operatorPicks, [["new-cover.png", ""], ["seed-packet.jpg", ""]]);
    await page.getByRole("button", {name:"Choose image"}).click();
    await tile("reading-room.png").click();
    await dialog.getByLabel("Search media").fill("seed");
    await dialog.getByRole("button", {name:"Search", exact:true}).click();
    await tile("reading-room.png").waitFor({state:"detached"});
    selections = selections.slice(1);
    await confirm.click();
    await dialog.getByRole("alert").filter({hasText:"no longer available"}).waitFor();
    assert.ok(await confirm.isDisabled());
    selections.push(version(6, "off-page.png"));
    await page.goto(origin + "/?initial");
    await tile("seed-packet.jpg").waitFor();
    assert.equal(await tile("off-page.png").count(), 0);
    await confirm.click();
    await dialog.waitFor({state:"detached"});
    assert.equal(await page.evaluate(() => window.picks[0].version.name), "off-page.png");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
  }
});
