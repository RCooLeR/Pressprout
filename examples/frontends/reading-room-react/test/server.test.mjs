import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "node:http";
import { once } from "node:events";
import { createReaderServer } from "../server/main.mjs";

async function listen(server) { server.listen(0, "127.0.0.1"); await once(server, "listening"); return "http://127.0.0.1:" + server.address().port; }
async function close(server) { await new Promise(resolve => server.close(resolve)); }
test("server HTML revalidates current publications, keeps credentials private and respects no-store", async () => {
  const calls = []; let revision = 1, withdrawn = false, privateRead = false, invalidCursor = false, redirects = "local", redirectStatus = 301, futureBody = false;
  let cms;
  const upstream = createServer((req, res) => {
    calls.push({ path: req.url, headers: req.headers });
    const url = new URL(req.url, cms); const endpoint = url.pathname.replace("/_pressprout/api/v1/", "");
    res.setHeader("Content-Type", "application/json"); res.setHeader("Cache-Control", privateRead ? "private, no-store" : "no-cache");
    const send = data => res.end(JSON.stringify(data));
    if (endpoint === "site") return send({ site_title: "A <quiet> site", tagline: "Public stories" });
    if (endpoint === "navigation") return send({ items: [{ label: "Story", url: cms + "/en/story" }] });
    if (endpoint === "content" || endpoint === "search") {
      if (invalidCursor) { res.statusCode = 400; return send({ error: "invalid cursor" }); }
      if (url.searchParams.get("q") === "missing") return send({ items: [] });
      if (url.searchParams.get("after") === "second+page" && url.searchParams.get("type") === "post") {
        return send({ items: [{ id: "second", title: "Typed post", canonical_url: cms + "/en/second" }] });
      }
      return send({ items: [], next_cursor: "second+page" });
    }
    if (endpoint === "content/resolve") {
      if (url.searchParams.get("path") === "/old") { res.statusCode = redirectStatus; res.setHeader("Location", redirects === "local" ? "/_pressprout/api/v1/content/resolve?path=%2Fen%2Fstory" : "https://elsewhere.example/_pressprout/api/v1/content/resolve?path=%2Fen%2Fstory"); return res.end(); }
      if (withdrawn) { res.statusCode = 404; return send({ error: "gone", private_debug: "never relay diagnostics" }); }
      return send({ id: "story", locale: "en", title: "Revision " + revision, excerpt: "A story", canonical_url: cms + "/en/story", fields: {}, translations: [], posts_page: true,
        collections_url: cms + "/_pressprout/api/v1/content/collections?path=%2Fen%2Fstory",
        body: futureBody ? { format: "future", version: 2 } : { format: "pressprout.public-blocks", version: 1, incomplete: false, blocks: [{ type: "paragraph", text: "Public text <script>" }] } });
    }
    if (endpoint === "content/collections") return send({ content_id: "story", collections: [{ name: "posts", kind: "posts", items: [], next_cursor: "later", url: cms + "/_pressprout/api/v1/content/collections?path=%2Fen%2Fstory&name=posts&filter.year=2026" }] });
    res.statusCode = 404; send({ error: "unknown" });
  });
  cms = await listen(upstream); const server = await createReaderServer(cms); const reader = await listen(server);
  try {
    const target = reader + "/?path=%2Fen%2Fstory";
    let response = await fetch(target, { headers: { Cookie: "private=session", Authorization: "Bearer secret", Origin: "https://caller.example" } });
    assert.equal(response.status, 200); const firstTag = response.headers.get("ETag"); assert.ok(firstTag); assert.equal(response.headers.get("Cache-Control"), "no-cache");
    let html = await response.text(); assert.match(html, /<title>Revision 1 · A &lt;quiet&gt; site<\/title>/); assert.match(html, /Public text &lt;script&gt;/); assert.doesNotMatch(html, /<script/); assert.match(html, /filter.year%3D2026/);
    for (const call of calls) for (const header of ["cookie", "authorization", "origin"]) assert.equal(call.headers[header], undefined);
    const count = calls.length; response = await fetch(target, { headers: { "If-None-Match": firstTag } });
    assert.equal(response.status, 304); assert.equal(await response.text(), ""); assert.ok(calls.length > count, "304 must consult the CMS");
    revision = 2; response = await fetch(target, { headers: { "If-None-Match": firstTag } }); assert.equal(response.status, 200); assert.notEqual(response.headers.get("ETag"), firstTag); assert.match(await response.text(), /Revision 2/);
    response = await fetch(target, { method: "HEAD" }); assert.equal(response.status, 200); assert.equal(await response.text(), ""); assert.ok(response.headers.get("ETag"));
    withdrawn = true; response = await fetch(target, { headers: { "If-None-Match": firstTag } }); assert.equal(response.status, 404); assert.equal(response.headers.get("ETag"), null); assert.equal(response.headers.get("Cache-Control"), "no-store"); assert.doesNotMatch(await response.text(), /Revision|diagnostics/); withdrawn = false;
    privateRead = true; response = await fetch(target, { headers: { "If-None-Match": "*" } }); assert.equal(response.status, 200); assert.equal(response.headers.get("ETag"), null); assert.equal(response.headers.get("Cache-Control"), "no-store"); await response.text(); privateRead = false;
    for (redirectStatus of [301, 302, 307, 308]) { response = await fetch(reader + "/?path=%2Fold"); assert.equal(response.status, 200); assert.match(await response.text(), /Revision 2/); }
    redirects = "external"; response = await fetch(reader + "/?path=%2Fold"); assert.equal(response.status, 503); assert.equal(response.headers.get("ETag"), null); await response.text();
    for (const query of ["path=", "path=%2Fen%2Fstory&collection=http%3A%2F%2F%5B", "locale=en&locale=ar", "software_release=", "collection=", "path=%2Fen%2Fstory&q=x", "path=%2Fen%2Fstory&collection=" + encodeURIComponent(cms + "/api/v1/settings")]) {
      response = await fetch(reader + "/?" + query); assert.equal(response.status, 400, query); assert.equal(response.headers.get("Cache-Control"), "no-store"); await response.text();
    }
    response = await fetch(reader + "/?locale=en&type=post&q=story"); html = await response.text();
    assert.doesNotMatch(html, /No stories/);
    assert.match(html, /name="type"[^>]*checked[^>]*value="post"|checked[^>]*name="type"[^>]*value="post"/);
    assert.match(html, /type=post&amp;q=story&amp;after=second%2Bpage/);
    html = await (await fetch(reader + "/?locale=en&type=post&q=story&after=second%2Bpage")).text();
    assert.match(html, /Typed post/);
    assert.doesNotMatch(html.match(/<form.*?<\/form>/s)[0], /name="after"/);
    html = await (await fetch(reader + "/?locale=en&q=missing")).text();
    assert.match(html, /No stories match your search/);
    assert.doesNotMatch(html, /name="type"/);
    response = await fetch(reader + "/?locale=en&software_release=v1.0.0&topic_id=install"); html = await response.text(); assert.equal(response.status, 200); assert.match(html, /software_release=v1.0.0&amp;topic_id=install&amp;after=second%2Bpage/);
    invalidCursor = true; response = await fetch(reader + "/?after=old"); assert.equal(response.status, 400); await response.text(); invalidCursor = false;
    futureBody = true; response = await fetch(target); assert.equal(response.status, 200); html = await response.text(); assert.match(html, /Some parts of this story/); assert.match(html, /Read on the original site/);
    response = await fetch(target, { method: "POST" }); assert.equal(response.status, 405); assert.equal(response.headers.get("Allow"), "GET, HEAD"); await response.text();
  } finally { await close(server); await close(upstream); }
});
