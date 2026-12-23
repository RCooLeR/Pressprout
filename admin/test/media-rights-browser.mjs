// Exercise scoped usage and replacement through the publishing desk navigation.
import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("publishing desk keeps rights usage and replacement in the selected stage", {timeout: 60_000}, async () => {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle: true,
    platform: "browser", format: "esm", write: false, jsx: "automatic",
  });
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const media = {name: "Expiring photo", version_id: id(1), territory: "US", expires_at: "2027-03-03T12:00:00Z"};
  const replacement = {version_id: id(2), file_id: id(3), name: "Renewed photo", detected_type: "image/jpeg", bytes: 100, editorial: true};
  const type = {type_id: id(5), key: "article", label: "Article"};
  const article = {content_id: id(4), type_id: type.type_id, locale: "en", title: "Current article draft", draft_revision: 12,
    version: 7, slug: "article", body: {format: "pressprout.blocks", version: 1, blocks: []}, values: [], schema_version: 1};
  const occurrence = {content_id: article.content_id, revision: 9, ordinal: 2, title: "Scheduled article", locale: "en",
    due_at: "2027-03-02T12:00:00Z", location: "featured", action: "publish"};
  const reportEndpoint = "/api/v1/editorial/media-rights/expiring";
  const usageEndpoint = `/api/v1/media/versions/${media.version_id}/usage`;
  const articleEndpoint = `/api/v1/content/${article.content_id}`;
  const preview = {version: article.version, location: "featured", replacement_name: replacement.name, alt: "Trail view",
    caption: "Northern trail", rendition_kind: "gallery", original_rendition_width: 300, original_rendition_height: 200,
    rendition_width: 200, rendition_height: 200};
  const reportQueries = [];
  const usageQueries = [];
  const changes = [];
  let role = "publisher";
  let applied = false;
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://localhost");
    const json = (value, status = 200) => {
      response.writeHead(status, {"Content-Type": "application/json"});
      response.end(JSON.stringify(value));
    };
    if (url.pathname === "/bundle.js") {
      response.setHeader("Content-Type", "application/javascript");
      return response.end(outputFiles[0].text);
    }
    if (url.pathname === "/api/v1/session") return json({username: role, role, site_id: id(6), user_id: id(7),
      capabilities:[...(role === "editor" ? ["content"] : []),...(role === "publisher" ? ["publish"] : [])]});
    if (url.pathname === reportEndpoint) {
      reportQueries.push(Object.fromEntries(url.searchParams));
      return json(url.searchParams.has("after") ? {items: [{...media, version_id: id(8), name: "Second photo"}]} :
        {items: [media], next: "expiry-cursor"});
    }
    if (url.pathname === usageEndpoint) {
      const stage = url.searchParams.get("scope");
      usageQueries.push(stage);
      if (stage === "scheduled") return json({items: [occurrence]});
      if (stage === "public") return json({items: [{...occurrence, revision: 6, title: "Public article", route: "/article", due_at: undefined}]});
      return json({items: applied ? [] : [{...occurrence, title: article.title, revision: article.draft_revision, due_at: undefined}]});
    }
    if (url.pathname === "/api/v1/media/selections" || url.pathname === "/api/v1/media/selections/summaries") return json({items: [replacement]});
    if (url.pathname === articleEndpoint) return json(article);
    if (url.pathname === "/api/v1/types") return json({items: [type]});
    if (url.pathname === `/api/v1/types/${type.type_id}`) return json({version: 1, definition: {...type, fields: []}});
    if (url.pathname.endsWith("/schedule")) return json({title: "No schedule"}, 404);
    if (request.method === "POST" && url.pathname.startsWith(articleEndpoint)) {
      let body = "";
      for await (const chunk of request) body += chunk;
      changes.push({path: url.pathname, version: request.headers["if-match"], body: JSON.parse(body)});
      if (url.pathname.endsWith("/apply")) {
        applied = true;
        return json({...article, draft_revision: 13, version: 8});
      }
      return json(preview);
    }
    if (url.pathname.startsWith("/api/")) return json({items: [], layouts: []});
    response.writeHead(200, {"Content-Type": "text/html", "Content-Security-Policy": "default-src 'none'; script-src 'self'; connect-src 'self'"});
    response.end('<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5000);
    const button = name => page.getByRole("button", {name, exact: true});
    const stage = page.getByLabel("Revision selection");
    const whereUsed = page.getByText("Where used", {exact: true});
    const openReport = async () => {
      await openMenuEntry(page, "Media rights");
      await page.getByRole("heading", {name: "Expiring media rights"}).waitFor();
      assert.equal(await menuEntry(page, "Library").count(), 0);
    };
    const find = () => button("Find expiring rights").click();
    const chooseReplacement = async () => {
      await page.getByRole("group", {name: "Replacement version"}).getByRole("button", {name: "Search", exact: true}).click();
      await page.getByRole("button", {name: /^Select image version Renewed photo/}).click();
      await button("Preview change").click();
      await page.getByText("Download packages and grants stay bound to their original versions.", {exact: true}).waitFor();
    };

    await page.goto(`http://127.0.0.1:${server.address().port}`);
    await openReport();
    // The report opens with the next 30 days of the draft stage.
    await page.getByText("Loading expiration report…", {exact: true}).waitFor({state: "detached"});
    const [opening] = reportQueries.splice(0);
    assert.equal(opening.scope, "draft");
    assert.equal(Date.parse(opening.to) - Date.parse(opening.from), 30 * 24 * 60 * 60 * 1000);
    await page.getByLabel("From (UTC, inclusive)").fill("2027-03-01T00:00");
    await page.getByLabel("Until (UTC, exclusive)").fill("2027-04-01T00:00");
    await page.getByLabel("Filter by territory").fill("us");
    await stage.selectOption("scheduled");
    await find();
    await whereUsed.click();
    await button("Scheduled article").waitFor();
    assert.deepEqual(reportQueries, [{from: "2027-03-01T00:00:00.000Z", to: "2027-04-01T00:00:00.000Z", territory: "US", scope: "scheduled"}]);
    assert.deepEqual(usageQueries, ["scheduled"]);
    assert.equal(await stage.count(), 1);
    assert.equal(await button("Open rights").count(), 0);
    await button("Preview replacement").click();
    await chooseReplacement();
    await page.getByText("Read-only preview.", {exact: true}).waitFor();
    await page.getByText("Alt text retained · Trail view", {exact: true}).waitFor();
    await page.getByText("Original public rendition: Gallery image · 300 × 200 px", {exact: true}).waitFor();
    await page.getByText("Replacement public rendition: Gallery image · 200 × 200 px", {exact: true}).waitFor();
    assert.equal(await button("Save changed draft").count(), 0);
    assert.deepEqual(changes, [{path: `${articleEndpoint}/media-replacement-preview`, version: undefined,
      body: {target_id: media.version_id, source_revision: 9, ordinal: 2, scope: "scheduled", replacement_id: replacement.version_id}}]);
    await button("More expirations").click();
    await page.getByText("Second photo", {exact: true}).waitFor();
    assert.deepEqual(reportQueries[1], {...reportQueries[0], after: "expiry-cursor"});

    await stage.selectOption("public");
    assert.equal(await button("Scheduled article").count(), 0);
    assert.equal(await button("More expirations").count(), 0);
    await find();
    await whereUsed.click();
    await button("Public article").waitFor();
    assert.equal(usageQueries.at(-1), "public");
    await button("Public article").click();
    await page.getByLabel("Title", {exact: true}).waitFor();
    assert.equal(await page.getByLabel("Title", {exact: true}).inputValue(), article.title);

    role = "editor";
    await page.reload();
    await openReport();
    await find();
    await whereUsed.click();
    await button("Replace this occurrence").click();
    assert.equal(usageQueries.at(-1), "draft");
    await chooseReplacement();
    await button("Save changed draft").click();
    await page.getByText("Saved draft revision 13.", {exact: false}).waitFor();
    assert.deepEqual(changes.slice(1), ["preview", "apply"].map(action => ({path: `${articleEndpoint}/reference-change/${action}`,
      version: action === "apply" ? '"7"' : undefined,
      body: {kind: "media", target_id: media.version_id, source_revision: 12, ordinal: 2, replacement_id: replacement.version_id}})));
    await stage.selectOption("public");
    await find();
    await whereUsed.click();
    await button("Preview replacement").waitFor();
    assert.equal(await button("Replace this occurrence").count(), 0);
  } finally {
    await browser?.close();
    await new Promise(resolve => server.close(resolve));
  }
});
