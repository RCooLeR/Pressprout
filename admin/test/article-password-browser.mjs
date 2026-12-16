import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

test("publishers manage a private edition password from the article editor", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const origin = "http://desk.localhost";
  const publicOrigin = "https://public.example";
  const contentPath = "/api/v1/content/" + id(1);
  const publicationPath = contentPath + "/publication";
  const passwordPath = publicationPath + "/password";
  const type = {type_id:id(3), key:"article", label:"Article"};
  const article = {content_id:id(1), type_id:type.type_id, version:5, draft_revision:2, generation:1, published_revision:1,
    title:"Private reading room", locale:"en", slug:"room", path:"/en/reading-room", visibility:"private", values:[], schema_version:1,
    body:{format:"pressprout.blocks", version:1, blocks:[]}};
  const publicArticle = {...article, content_id:id(2), title:"Public reading room", path:"/en/public-room", visibility:"public"};
  const secret = "fixture publication password";
  let enabled = false, moved = false;
  const writes = [];
  const requests = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale: "en-US"});
    await context.route(origin + "/**", route => {
      const request = route.request();
      const method = request.method();
      const path = new URL(request.url()).pathname;
      const account = request.headers()["x-fixture-account"];
      requests.push({account, path, method, url:request.url()});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      if (path === "/api/v1/session") return route.fulfill({json:{username:"fixture", role:account === "translator" ? "translator" : "publisher",
        site_id:id(4), user_id:id(5), capabilities:["content",...(account !== "translator" ? ["publish"] : [])],  public_origin:publicOrigin}});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields:[]}}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:[article, publicArticle]}});
      if (path === contentPath && method === "GET") return route.fulfill({json:article});
      if (path === "/api/v1/content/" + id(2) && method === "GET") return route.fulfill({json:publicArticle});
      if (path.endsWith("/schedule") && method === "GET") return route.fulfill({status:404});
      if (method !== "GET") writes.push({method, path, tag:request.headers()["if-match"], body:request.postDataJSON()});
      if (path === passwordPath) {
        if (moved) {
          article.path = "/en/final";
          article.version++;
          article.generation++;
          enabled = true;
          moved = false;
        }
        if (method === "PUT") { enabled = true; article.version++; }
        if (method === "DELETE") { enabled = false; article.version++; }
        return route.fulfill({headers:{ETag:`"${article.version}"`}, json:{enabled}});
      }
      if (path === publicationPath && method === "POST") {
        enabled = false;
        article.version++;
        article.generation++;
        article.published_revision = article.draft_revision;
        return route.fulfill({json:article});
      }
      return route.fulfill(method === "GET" ? {json:{items:[], layouts:[]}} : {status:404, json:{title:"Unexpected write"}});
    });
    const open = async (page, title) => {
      const back = page.getByRole("button", {name:"All articles", exact:true});
      if (await back.isVisible()) await back.click();
      await page.getByRole("region", {name:"Articles", exact:true}).getByText(title, {exact:true}).click();
    };
    const button = (page, name) => page.getByRole("button", {name, exact:true});
    const [page, translator] = await Promise.all([context.newPage(), context.newPage()]);
    page.setDefaultTimeout(6000);
    translator.setDefaultTimeout(6000);
    await translator.setExtraHTTPHeaders({"x-fixture-account":"translator"});
    await Promise.all([page.goto(origin + "/admin/"), translator.goto(origin + "/admin/")]);
    await open(translator, article.title);
    await translator.getByRole("heading", {name:"Publish", exact:true}).waitFor();
    assert.equal(await translator.getByRole("heading", {name:"Publication password"}).count(), 0);
    await open(page, publicArticle.title);
    await page.getByRole("link", {name:"View live page"}).waitFor();
    assert.equal(await page.getByRole("heading", {name:"Publication password"}).count(), 0);
    await open(page, article.title);

    const input = page.getByLabel("New publication password");
    const reader = page.getByRole("link", {name:"Open reader link"});
    await button(page, "Set password").waitFor();
    await input.fill(secret);
    assert.equal(await page.evaluate(value => JSON.stringify(localStorage).includes(value) || JSON.stringify(sessionStorage).includes(value), secret), false);
    await open(page, publicArticle.title);
    await page.getByRole("link", {name:"View live page"}).waitFor();
    await open(page, article.title);
    await button(page, "Set password").waitFor();
    assert.equal(await input.inputValue(), "");

    await input.fill(secret);
    await button(page, "Set password").click();
    await page.getByText("Publication password saved.", {exact:true}).waitFor();
    await reader.waitFor();
    assert.equal(await reader.getAttribute("href"), publicOrigin + article.path);
    assert.equal(await input.inputValue(), "");

    await input.fill("replacement reading password");
    await button(page, "Change password").click();
    await button(page, "Remove password").click();
    await page.getByText("Publication password removed.", {exact:true}).waitFor();
    assert.equal(await reader.count(), 0);
    await input.fill(secret);
    await button(page, "Set password").click();
    await reader.waitFor();
    await button(page, "Publish draft revision 2").click();
    await button(page, "Set password").waitFor();
    assert.equal(await reader.count(), 0);
    assert.deepEqual(writes, [
      {method:"PUT", path:passwordPath, tag:'"5"', body:{password:secret}},
      {method:"PUT", path:passwordPath, tag:'"6"', body:{password:"replacement reading password"}},
      {method:"DELETE", path:passwordPath, tag:'"7"', body:null},
      {method:"PUT", path:passwordPath, tag:'"8"', body:{password:secret}},
      {method:"POST", path:publicationPath, tag:'"9"', body:{revision:2, path:article.path, visibility:"private"}},
    ]);
    assert.equal(requests.some(request => request.account === "translator" && request.path === passwordPath), false);
    assert.equal(requests.some(request => request.url.includes(encodeURIComponent(secret))), false);
    await page.getByText("After publishing privately, set a publication password to give readers access.").waitFor();
    await open(page, publicArticle.title);
    await page.getByRole("button", {name:"All articles", exact:true}).waitFor();
    moved = true;
    await open(page, article.title);
    const refresh = button(page, "Refresh publication details");
    await refresh.waitFor();
    assert.equal(await reader.count(), 0);
    await refresh.click();
    await reader.waitFor();
    assert.equal(await reader.getAttribute("href"), new URL(article.path, publicOrigin).href);
  } finally { await browser.close(); }
});
