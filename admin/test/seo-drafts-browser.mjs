import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("SEO drafts stage sparse edits, continue past conflicts and reconcile only on request", {timeout: 60_000}, async () => {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle: true,
    platform: "browser", format: "esm", write: false, jsx: "automatic",
  });
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  const session = {username: "editor", role: "editor", site_id: "site", user_id: "editor-id", capabilities:["content","seo"],
    seo_preview: {site_titles: {en: "Edition"}, title_pattern: "{title} {sep} {site}", title_separator: "-",
      description: "Site copy", types: {article: {description: "Article copy"}}}};
  let identity = session;
  const draft = (content_id, title, seo, editable = true) => ({
    content_id, title, type_key: "article", locale: "en", version: 1, draft_revision: 1, seo, editable,
  });
  const rows = new Map([
    ["a", draft("a", "Alpha", {title: "Old alpha", description: "Original description"})],
    ["b", draft("b", "Beta", {title: "Old beta", social_title: "Old social"})],
    ["c", draft("c", "Gamma", {title: "Old gamma"}, false)],
    ["d", draft("d", "Delta", {title: "Old delta"})],
  ]);
  const patches = [];
  const searches = [];
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://localhost");
    const json = (value, status = 200) => {
      response.writeHead(status, {"Content-Type": "application/json"});
      response.end(JSON.stringify(value));
    };
    if (url.pathname === "/bundle.js") {response.setHeader("Content-Type", "application/javascript"); response.end(outputFiles[0].text); return;}
    if (url.pathname === "/admin.css") {response.setHeader("Content-Type", "text/css"); response.end(css); return;}
    if (url.pathname === "/api/v1/session") return json(identity);
    if (url.pathname === "/api/v1/types") return json({items: [{type_id: "type", key: "article", label: "Article"}]});
    if (url.pathname === "/api/v1/content") return json({items: []});
    if (url.pathname === "/api/v1/seo/drafts") {
      searches.push(Object.fromEntries(url.searchParams));
      if (url.searchParams.has("after")) return json({items: [rows.get("d")]});
      return json({items: ["a", "b", "c"].map(id => rows.get(id)), next: "c"});
    }
    const id = url.pathname.match(/^\/api\/v1\/content\/([a-z])\/seo$/)?.[1];
    if (id && request.method === "PATCH") {
      let body = "";
      for await (const chunk of request) body += chunk;
      const changes = JSON.parse(body);
      const tag = request.headers["if-match"];
      patches.push({id, tag, changes});
      const row = rows.get(id);
      if (tag !== `"${row.version}"`) return json(row, 412);
      const saved = {...row, version: row.version + 1, draft_revision: row.draft_revision + 1,
        seo: {...row.seo, ...changes}};
      rows.set(id, saved);
      return json(saved);
    }
    response.setHeader("Content-Type", "text/html");
    response.setHeader("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'");
    response.end('<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5000);
    await page.goto(`http://127.0.0.1:${server.address().port}`);
    await openMenuEntry(page, "SEO drafts");
    const row = name => page.getByRole("article", {name});
    const title = name => row(name).getByRole("textbox", {name: "Search title"});
    const save = page.getByRole("button", {name: "Save changed drafts"}).first();
    const report = text => page.getByRole("status").filter({hasText: text});
    const field = page.getByRole("combobox", {name: "SEO field"});
    await row("Alpha").waitFor();
    await row("Beta").getByRole("button", {name: "SERP preview"}).click();
    await title("Beta").fill("");
    const snippet = row("Beta").locator(".ps-seo-serp-preview");
    await snippet.getByText("Beta - Edition", {exact: true}).waitFor();
    await snippet.getByText("Article copy", {exact: true}).waitFor();
    assert.equal(await snippet.getByText("Inherited").count(), 2);
    await title("Beta").fill("Old beta");
    assert.equal(await row("Gamma").getByRole("checkbox", {name: "Select Gamma"}).isDisabled(), true);
    await row("Alpha").getByRole("checkbox", {name: "Select Alpha"}).check();
    await row("Beta").getByRole("checkbox", {name: "Select Beta"}).check();
    await field.selectOption("title");
    await page.getByRole("textbox", {name: "Value"}).fill("Shared title");
    await page.getByRole("button", {name: "Apply to 2 selected"}).click();
    assert.equal(await title("Alpha").inputValue(), "Shared title");
    assert.equal(await title("Beta").inputValue(), "Shared title");
    await row("Beta").getByText("Social metadata and crawler directives").click();
    await row("Beta").getByRole("checkbox", {name: "No index"}).check();

    await page.getByRole("button", {name: "Load drafts", exact: true}).click();
    await page.getByRole("button", {name: "Keep editing", exact: true}).click();
    assert.equal(searches.length, 1);
    await page.getByRole("button", {name: "Load more drafts"}).click();
    await row("Delta").waitFor();
    assert.equal(searches[1].after, "c");
    assert.equal(await title("Beta").inputValue(), "Shared title");
    await title("Delta").fill("Third proposal");
    assert.equal(patches.length, 0);

    rows.set("b", {...rows.get("b"), version: 2, draft_revision: 2, seo: {title: "Other editor", social_title: "Fresh social"}});
    await save.click();
    await report("2 saved · 1 failed").waitFor();
    assert.deepEqual(patches, [
      {id: "a", tag: '"1"', changes: {title: "Shared title"}},
      {id: "b", tag: '"1"', changes: {title: "Shared title", noindex: true}},
      {id: "d", tag: '"1"', changes: {title: "Third proposal"}},
    ]);
    assert.equal(await title("Beta").isDisabled(), true);
    assert.equal(await save.count(), 0);
    const comparison = row("Beta").getByRole("table");
    for (const value of ["Old beta", "Other editor", "Shared title"]) await comparison.getByText(value, {exact: true}).waitFor();
    await row("Beta").getByRole("button", {name: "Keep proposed changes for review"}).click();
    assert.equal(patches.length, 3);
    assert.equal(await title("Beta").inputValue(), "Shared title");
    assert.equal(await row("Beta").getByRole("textbox", {name: "Social title"}).inputValue(), "Fresh social");
    await title("Beta").fill("Reconciled title");
    await save.click();
    await report("1 saved · 0 failed").waitFor();
    assert.deepEqual(patches.at(-1), {id: "b", tag: '"2"', changes: {title: "Reconciled title", noindex: true}});
    assert.equal(rows.get("a").seo.description, "Original description");
    assert.equal(rows.get("b").seo.social_title, "Fresh social");

    await field.selectOption("description");
    await page.getByRole("button", {name: "Clear selected override"}).click();
    assert.equal(await row("Alpha").getByRole("textbox", {name: "Search description"}).inputValue(), "");
    page.once("dialog", dialog => dialog.dismiss());
    await openMenuEntry(page, "All articles");
    await page.getByRole("heading", {name: "SEO drafts", exact: true}).waitFor();
    identity = {...session, username: "other", user_id: "other-id"};
    await save.click();
    await page.getByRole("alert").filter({hasText: "Your session changed"}).waitFor();
    assert.equal(patches.length, 4);
  } finally {
    await browser?.close();
    await new Promise(resolve => server.close(resolve));
  }
});
