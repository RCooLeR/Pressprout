import assert from "node:assert/strict";
import {pathToFileURL} from "node:url";

const dependency = process.env.PRESSPROUT_PLAYWRIGHT_MODULE
  ? pathToFileURL(process.env.PRESSPROUT_PLAYWRIGHT_MODULE).href
  : new URL("../admin/node_modules/playwright/index.mjs", import.meta.url).href;
const {chromium} = await import(dependency);
const [api, allowed, denied] = process.argv.slice(2);
for (const value of [api, allowed, denied]) {
  const url = new URL(value);
  assert.equal(url.protocol, "http:");
  assert.equal(url.hostname, "127.0.0.1");
}
const browser = await chromium.launch({headless:true, channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
try {
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(allowed);
  const read = async (path, options = {}) => page.evaluate(async ({url,options}) => {
    try {
      const response = await fetch(url, {credentials:"omit", cache:"no-store", ...options});
      return {status:response.status, text:await response.text(), etag:response.headers.get("etag"),
        link:response.headers.get("link"), language:response.headers.get("content-language"),
        markdown:response.headers.get("x-pressprout-markdown-version")};
    } catch (error) {
      return {blocked:error instanceof TypeError};
    }
  }, {url:api+path, options});
  const path = "/_pressprout/api/v1/content/resolve?path=%2Fguide";
  const first = await read(path);
  assert.equal(first.status, 200);
  assert.equal(JSON.parse(first.text).title, "Public guide");
  assert.ok(first.etag);
  assert.equal(first.language, "en");
  const head = await read(path, {method:"HEAD"});
  assert.equal(head.status, 200);
  assert.equal(head.text, "");
  assert.equal(head.etag, first.etag);
  const cached = await read(path, {headers:{"If-None-Match":first.etag}});
  assert.equal(cached.status, 304);
  assert.equal(cached.etag, first.etag);
  const markdown = await read(path+"&format=markdown");
  assert.equal(markdown.status, 200);
  assert.equal(markdown.markdown, "1");
  assert.ok(markdown.link?.includes("/guide"));
  assert.match(markdown.text, /Public guide/);
  await context.addCookies([{name:"session-fixture", value:"disposable", url:api}]);
  assert.equal((await read(path, {credentials:"include"})).blocked, true);
  assert.equal((await read(path, {headers:{Authorization:"Bearer disposable"}})).blocked, true);
  assert.equal((await read("/api/v1/content/fixture")).blocked, true);
  assert.equal((await read("/mcp")).blocked, true);
  await page.goto(denied);
  assert.equal((await read(path)).blocked, true);
  await page.goto(allowed);
  assert.equal((await fetch(api+"/fixture/withdraw", {method:"POST"})).status, 204);
  const withdrawn = await read(path, {headers:{"If-None-Match":first.etag}});
  assert.equal(withdrawn.status, 404);
  assert.equal(withdrawn.etag, null);
  assert.doesNotMatch(withdrawn.text, /Public guide/);
  console.log("Chromium CORS: public GET/HEAD, exposed validators/Markdown headers, preflight/304, denied origin/credentials/bearer/private routes, withdrawal passed.");
} finally {
  await browser.close();
}
