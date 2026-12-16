import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {openMenuEntry} from "./desk-menu.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";

// The Tools screens against a mocked API: the WordPress import (check, a refused upload, a background job with progress and history,
// review), Export links, Backups (configured and not), Redirects (list, search, pages,
// add through the destination search, status change, removal, prefix rules) and the 404 report's
// Create redirect, in English and Ukrainian and at phone width.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://tools.localhost";
const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

async function openDesk(browser, {viewport = {width:1280, height:900}, language} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const state = {
    redirects: [
      {path:"/en/2019/guide", status:308, content_id:id(1), locale:"en", version:4, title:"Seed guide", target_path:"/en/seed-guide", public:true},
      {path:"/old-guide", status:301, content_id:id(1), locale:"en", version:4, title:"Seed guide", target_path:"/en/seed-guide", public:true},
      {path:"/uk/stare", status:302, content_id:id(2), locale:"uk", version:2, title:"Насіння", public:false},
    ],
    patterns: [],
    backups: {can_create:true, configured:true, directory:"/backups", available:true, omitted:0, truncated:false, items:[
      {name:"library-2026-11-28", state:"incomplete", modified_at:"2026-11-28T03:00:00Z", this_site:false, modules:0},
      {name:"library-2026-11-27", manageable:true, state:"complete", created_at:"2026-11-27T02:00:00Z", modified_at:"2026-11-27T02:10:00Z", engine:"postgres", this_site:true, modules:3, inventory_bytes:1_200_000},
    ]},
    busyOnce: true,
    jobPolls: 0,
    jobs: [{job_id:id(80), state:"failed", phase:"importing", actor:"operator", publish:false, path_templates:false, has_uploads:false,
      source_name:"old.xml", items_total:4, items_done:2, attempts:1, problem:"WXR item 3 is malformed", created_at:"2026-11-27T08:00:00Z", updated_at:"2026-11-27T08:01:00Z"}],
  };
  const calls = [];
  const context = await browser.newContext({locale:"en-US", viewport});
  if (language) await context.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (path === "/api/v1/export/wordpress" && url.searchParams.get("preview") === "1") {
      return route.fulfill({json:{articles:3, flattened:1, field_rows:2, missing_images:1}});
    }
    const reply = (json, status = 200) => route.fulfill({status, json});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      '<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    if (path.startsWith("/api/")) calls.push({method, path, query:url.search, body:method === "GET" ? undefined : request.postData()});
    if (path === "/api/v1/session") return reply({username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],   public_origin:"https://public.example"});
    if (path === "/api/v1/types") return reply({items:[{type_id:id(90), key:"post", label:"Post"}, {type_id:id(91), namespace:"library", key:"book", label:"Book"}, {type_id:id(92), namespace:"shop", key:"book", label:"Book"}]});
    if (path === "/api/v1/import/wordpress/inventory") {
      return reply({inventory:{items:3, types:{post:2, page:1}, statuses:{publish:2, draft:1}, locales:{en:2, uk:1}, shortcodes:{gallery:2},
        unsupported:{source_password_protection:1, comments:0}, discussion:{comments:4, items_with_comments:1}}});
    }
    if (path === "/api/v1/import/jobs" && method === "GET") {
      const start = state.jobs.findIndex(job => job.job_id === url.searchParams.get("after")) + 1;
      const items = state.jobs.slice(start, start + 20);
      return reply({items, next:state.jobs.length > start + 20 ? items.at(-1).job_id : undefined, attachments:true, max_uploads_bytes:4 * 1024 ** 3});
    }
    if (path === "/api/v1/import/jobs" && method === "POST") {
      if (state.busyOnce) {
        state.busyOnce = false;
        return reply({type:"urn:pressprout:problem:mapping", status:422, title:"The mapping file is not valid."}, 422);
      }
      const job = {job_id:id(81), state:"queued", phase:"waiting", actor:"operator", publish:true, path_templates:true, has_uploads:true,
        source_name:"commons.xml", items_total:0, items_done:0, attempts:0, created_at:"2026-11-28T09:00:00Z", updated_at:"2026-11-28T09:00:00Z"};
      state.jobs = [job, ...state.jobs];
      return reply(job, 202);
    }
    const jobPath = path.match(/^\/api\/v1\/import\/jobs\/([^/]+)(?:\/(stop|resume|discard))?$/);
    if (jobPath) {
      const job = state.jobs.find(candidate => candidate.job_id === jobPath[1]);
      if (jobPath[2] === "discard") { job.state = "discarded"; return reply(job); }
      if (jobPath[2] === "resume") return reply(Object.assign(job, {state:"queued"}));
      if (jobPath[2]) return reply(job);
      if (job.job_id === id(80) && job.state !== "failed") {
        state.jobPolls++;
        if (state.jobPolls === 1) return reply(Object.assign(job, {state:"stopped"}));
        if (state.jobPolls === 2) return reply(Object.assign(job, {state:"running", items_done:3}));
        const details = Array.from({length:1000}, (_, i) => ({external_id:i+1, outcome:"rejected"}));
        return reply({...Object.assign(job, {state:"completed"}), report:{outcomes:{rejected:1001}, omitted_details:1, details}});
      }
      if (job.job_id === id(81)) {
        state.jobPolls++;
        if (state.jobPolls === 1) Object.assign(job, {state:"running", phase:"importing", items_total:3, items_done:1});
        else Object.assign(job, {state:"completed", items_done:3, problem:"The import finished, and some items need you to reconcile them; the report lists them."});
        if (job.state === "completed") return reply({...job, report:{source_key:"commons", outcomes:{created:2, conflict:1}, published:0, omitted_details:0, complete:true,
          details:[{external_id:9, outcome:"conflict", reason:"target was edited or the identity mapping changed since the previous import", result:{content_id:id(9)}},
            {external_id:7, outcome:"created", result:{content_id:id(7), action:"created"}}]}});
      }
      return reply(job);
    }
    if (path === "/api/v1/import/wordpress/apply") {
      const lines = [{type:"progress", items:0}, {type:"progress", items:2},
        {type:"report", items:3, unreconciled:true, report:{source_key:"commons", outcomes:{created:2, conflict:1}, published:0, omitted_details:0, complete:true,
          details:[{external_id:9, outcome:"conflict", reason:"target was edited or the identity mapping changed since the previous import", result:{content_id:id(9)}},
            {external_id:7, outcome:"created", result:{content_id:id(7), action:"created"}}]}}];
      return route.fulfill({status:200, contentType:"application/x-ndjson", body:lines.map(line => JSON.stringify(line)).join("\n") + "\n"});
    }
    if (path === "/api/v1/queue/overview") return reply({queues:[], workers:[], schedules:[], pending_mail:0, failed_mail:0, outbox_ready:0, outbox_failed:0});
    if (path === "/api/v1/queue/jobs" || path === "/api/v1/audit") {
      const older = url.searchParams.get("before") === "older";
      const event = older ? "older-entry" : "recent-entry";
      const created_at = older ? "2026-11-27T02:00:00Z" : "2026-11-28T02:00:00Z";
      const entry = path === "/api/v1/audit"
        ? {audit_id:id(older ? 20 : 21), content_id:id(30), actor_id:id(40), action:event, revision:1, publication_generation:1, created_at}
        : {job_id:id(older ? 50 : 51), queue:"default", job_type:event, state:"ready", attempts:0, max_attempts:3, created_at};
      const action = url.searchParams.get("action");
      if (path === "/api/v1/audit" && action !== "all") {
        if (action === "content.purged") return reply({items:[{...entry, action, revision:0, purged_revisions:2, purged_audit_entries:5}]});
        const removed = action === "content.redirect_removed";
        return reply({items:[{...entry, action, redirect:{host_id:id(42), path:removed ? "/removed" : "/changed", old_status:301, new_status:removed ? 0 : 308}}]});
      }
      return reply({items:[entry], next:older ? undefined : "older"});
    }
    if (path === "/api/v1/backups/jobs/lost") return reply({detail:"Backup job not found."}, 404);
    if (path === "/api/v1/backups/jobs/transient") return reply({}, 503);
    if (path === "/api/v1/backups/bundles/library-2026-11-27/verify") return reply({}, 422);
    if (path === "/api/v1/backups") {
      if (method === "POST") return reply({id:state.backupID, bundle:"recent", state:"running", started_at:new Date().toISOString()}, 202);
      if (!state.backups.configured) return reply(state.backups);
      const status = {...state.backups, latest_complete_at:state.backups.items[1].created_at};
      if (url.searchParams.get("before") === "older") return reply({...status, items:status.items.slice(1)});
      return reply({...status, items:status.items.slice(0, 1), next:"older", truncated:true});
    }
    if (path === "/api/v1/redirects") {
      const search = url.searchParams.get("q") ?? "", after = url.searchParams.get("after") ?? "";
      const matching = state.redirects.filter(row => row.path.includes(search) && row.path > after).sort((a, b) => a.path < b.path ? -1 : 1);
      const page = matching.slice(0, 2);
      return reply({items:page, ...(matching.length > 2 ? {next:page.at(-1).path} : {})});
    }
    if (path === "/api/v1/content" && url.searchParams.get("state") === "redirect-destinations") {
      return reply({items:[{content_id:id(5), type_id:id(90), locale:"en", title:"Sowing calendar", path:"/en/sowing", version:7, draft_revision:1}]});
    }
    const article = path.match(/^\/api\/v1\/content\/([^/]+)(\/redirects)?$/);
    if (article && !article[2] && method === "GET") return reply({content_id:article[1], type_id:id(90), locale:"en", title:"Sowing calendar", version:7, draft_revision:1, slug:"sowing", body:[], values:[], schema_version:1});
    if (article?.[2]) {
      const body = request.postDataJSON();
      if (method === "PUT") {
        const existing = state.redirects.find(row => row.path === body.path);
        if (body.path === "/en/sowing") return reply({title:"In use"}, 409);
        if (existing && body.create_only && existing.status !== body.status) return reply({type:"urn:pressprout:problem:redirect-exists"}, 409);
        if (existing) existing.status = body.status;
        else state.redirects.push({path:body.path, status:body.status, content_id:article[1], locale:"en", version:body.expected_version + 1, title:"Sowing calendar", target_path:"/en/sowing", public:true});
      } else state.redirects = state.redirects.filter(row => row.path !== body.path);
      return reply({version:body.expected_version + 1});
    }
    if (path === "/api/v1/redirects/patterns") {
      if (method === "GET") return reply({items:state.patterns});
      const body = request.postDataJSON();
      if (method === "PUT") {
        if (!body.source.endsWith("/*")) return reply({title:"Use two different prefixes in the same language."}, 422);
        const current = state.patterns.find(rule => rule.source === body.source);
        if ((current?.version ?? 0) !== body.expected_version) return reply({title:"Conflict"}, 409);
        state.patterns = [...state.patterns.filter(rule => rule.source !== body.source), {source:body.source, target:body.target, status:body.status, version:body.expected_version + 1}];
        return reply(state.patterns.at(-1));
      }
      state.patterns = state.patterns.filter(rule => rule.source !== body.source);
      return route.fulfill({status:204, body:""});
    }
    if (path === "/api/v1/reports/not-found") return reply({enabled:true, items:state.probes && url.searchParams.get("offset") !== "100" ? Array.from({length:100}, (_, i) => ({path:`/probe/${i}.php`, hits:9, last_seen:"2026-11-28T10:00:00Z"})) : [{path:"/legacy/seed", hits:4, last_seen:"2026-11-28T10:00:00Z"}]});
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  return {page, state, calls, context};
}

const overflows = page => page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
const file = (name, content) => ({name, mimeType:name.endsWith(".xml") ? "text/xml" : "application/json", buffer:Buffer.from(content)});

test("Import checks a WordPress export, runs it as a background job with attachments and lists what needs review", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, calls} = await openDesk(browser);
    await page.goto(origin + "/admin/tools/import");
    await page.getByRole("heading", {name:"Import", exact:true}).waitFor();
    const check = page.getByRole("button", {name:"Check export", exact:true});
    const run = page.getByRole("button", {name:"Import articles", exact:true});
    assert.equal(await check.isDisabled(), true);
    assert.equal(await run.isDisabled(), true);
    await page.getByLabel("WordPress export (WXR)", {exact:true}).setInputFiles(file("commons.xml", "<rss/>"));
    await page.getByText("commons.xml", {exact:true}).waitFor();
    await check.click();
    await page.getByRole("table", {name:"Items by type"}).waitFor();
    const figures = page.locator(".ps-import-inventory .ps-stat-grid");
    await figures.getByText("Items in the export", {exact:true}).waitFor();
    assert.equal(await figures.locator("dd").first().textContent(), "3");
    await page.getByRole("table", {name:"Content the importer keeps for review"}).getByText("source_password_protection").waitFor();
    assert.equal(await page.getByRole("table", {name:"Content the importer keeps for review"}).getByText("comments", {exact:true}).count(), 0);
    const inventory = calls.find(call => call.path === "/api/v1/import/wordpress/inventory");
    assert.match(inventory.body, /name="wxr"; filename="commons.xml"/);
    assert.doesNotMatch(inventory.body, /name="publish"/);
    assert.equal(await page.getByRole("list", {name:"Import steps"}).locator('[aria-current="step"]').textContent(), "2Map and import");
    assert.equal(await run.isDisabled(), true, "importing needs the mapping");
    const history = page.getByRole("table", {name:"Recent imports"});
    await history.getByText("old.xml", {exact:true}).waitFor();
    await history.getByText("Failed", {exact:true}).waitFor();
    await page.getByLabel("Mapping file", {exact:true}).setInputFiles(file("mapping.json", '{"source_key":"commons","types":{}}'));
    await page.getByLabel("Uploads folder (ZIP, optional)", {exact:true}).setInputFiles({name:"uploads.zip", mimeType:"application/zip", buffer:Buffer.from("PK\u0005\u0006" + "\u0000".repeat(18))});
    await page.getByLabel("Publish eligible articles on this site", {exact:false}).check();
    await page.getByLabel("Publish articles without an approved path at their type's permalink", {exact:false}).check();
    await run.click();
    await page.getByRole("alert").filter({hasText:"The import could not start."}).waitFor();
    await run.click();
    await page.getByText("Importing… 1 of 3 items", {exact:true}).waitFor();
    await page.getByText("The import runs on the server. You can leave this screen", {exact:false}).waitFor();
    const result = page.getByRole("region", {name:"3. Review the result"});
    await result.getByRole("alert").filter({hasText:"Import finished. 1 items need review."}).waitFor();
    const started = calls.filter(call => call.path === "/api/v1/import/jobs" && call.method === "POST").at(-1);
    assert.match(started.body, /name="mapping"; filename="mapping.json"/);
    assert.match(started.body, /name="uploads"; filename="uploads.zip"/);
    assert.match(started.body, /name="publish"\r\n\r\ntrue/);
    assert.match(started.body, /name="path_templates"\r\n\r\ntrue/);
    assert.equal(calls.filter(call => call.path === "/api/v1/import/wordpress/apply").length, 0);
    const review = result.getByRole("table", {name:"Items to review"});
    await review.getByText("target was edited", {exact:false}).waitFor();
    assert.equal(await review.getByRole("link", {name:"Open draft"}).getAttribute("href"), `/admin/articles/${id(9)}`);
    assert.equal(await review.getByText("7", {exact:true}).count(), 0, "created items stay out of the review list");
    await result.locator(".ps-stat-grid").getByText("Conflicts", {exact:true}).waitFor();
    const download = page.waitForEvent("download");
    await result.getByRole("button", {name:"Download the report (JSON)", exact:true}).click();
    assert.equal((await download).suggestedFilename(), "pressprout-import-commons.json");
    await history.getByText("commons.xml", {exact:true}).waitFor();
    await history.getByRole("button", {name:"Discard", exact:true}).click();
    await page.waitForFunction(() => !document.querySelector('[aria-label="Recent imports"]')?.textContent?.includes("Failed"));
    assert.ok(calls.some(call => call.method === "POST" && call.path === `/api/v1/import/jobs/${id(80)}/discard`));
    await auditExpandedLayout(page, "Import inventory and result");
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "the import fits a phone");
    await result.getByRole("button", {name:"Start another import", exact:true}).click();
    await page.getByRole("region", {name:"3. Review the result"}).waitFor({state:"detached"});
    assert.equal(await check.isDisabled(), true);
  } finally { await browser.close(); }
});

test("Import follows a resumed job on an older page and distinguishes omitted details", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state} = await openDesk(browser);
    const old = {...state.jobs[0], state:"running"};
    state.jobs = Array.from({length:20}, (_, i) => ({...old, job_id:id(100+i), source_name:`new-${i}.xml`, state:"completed",
      report:{outcomes:{rejected:12}, omitted_details:12, details:null}}));
    state.jobs.push(old);
    await page.goto(origin + "/admin/tools/import");
    await page.getByRole("button", {name:"Older imports"}).click();
    await page.getByText("The import stopped before it finished.", {exact:false}).waitFor();
    await page.getByRole("button", {name:"Resume", exact:true}).click();
    await page.getByText("Importing… 3 of 4 items", {exact:true}).waitFor();
    await page.getByText("950 more details are in the report.", {exact:true}).waitFor();
    await page.getByText("Details omitted from the report: 1", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Latest imports"}).click();
    await page.getByRole("row").filter({hasText:"new-0.xml"}).getByRole("button", {name:"View"}).click();
    await page.getByText("Details omitted from the report: 12", {exact:true}).waitFor();
    assert.equal(await page.getByText(/more details are in the report/).count(), 0);
  } finally { await browser.close(); }
});

test("Export, Backups and the 404 report link to what the site already offers", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, calls} = await openDesk(browser);
    await page.goto(origin + "/admin/tools/export");
    await page.getByRole("heading", {name:"Export", exact:true}).waitFor();
    await page.getByRole("combobox", {name:"Content type", exact:true}).selectOption({label:"Post"});
    assert.equal(await page.getByRole("link", {name:"Download type"}).getAttribute("href"), `/api/v1/types/${id(90)}/export`);
    assert.equal(await page.getByRole("link", {name:"Download CSV"}).getAttribute("href"), "/api/v1/reports/not-found.csv");
    assert.equal(await page.getByRole("link", {name:"Download account data"}).getAttribute("href"), "/api/v1/session/export");
    assert.equal(await page.getByRole("link", {name:"Open content packages"}).getAttribute("href"), "/admin/packages");
    await page.getByText("Articles: 3. Page positions lost: 1. Field rows omitted: 2. Inline images omitted: 1.").waitFor();
    await page.getByText(/Only public inline images/).waitFor();
    const wxr = page.getByRole("link", {name:"Download WXR"});
    assert.equal(await wxr.getAttribute("href"), "/api/v1/export/wordpress?status=all");
    await page.getByRole("combobox", {name:"Which articles"}).selectOption({label:"Published only"});
    const types = page.getByRole("combobox", {name:"Content types to export"});
    for (const [namespace, number] of [["library", 91], ["shop", 92]]) {
      await types.selectOption({label:`Book (${namespace}.book)`});
      assert.equal(await wxr.getAttribute("href"), `/api/v1/export/wordpress?status=publish&type_id=${id(number)}`);
    }
    await types.selectOption("");
    assert.equal(await wxr.getAttribute("href"), "/api/v1/export/wordpress?status=publish");

    state.backups.can_download = true;
    state.backups.items.push({...state.backups.items[1], name:"Before upgrade", manageable:false, created_at:"2026-11-26T02:00:00Z"});
    await openMenuEntry(page, "Backups");
    await page.getByRole("heading", {name:"Backups", exact:true}).waitFor();
    await page.getByRole("status").filter({hasText:"Latest backup manifest for this site:"}).waitFor();
    const bundles = page.getByRole("table", {name:"Bundles in the backups folder"});
    await bundles.getByText("No manifest", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Next page"}).first().click();
    await bundles.getByText("library-2026-11-27", {exact:true}).waitFor();
    await bundles.getByText("PostgreSQL", {exact:true}).first().waitFor();
    await bundles.getByText("1.2 MB", {exact:true}).first().waitFor();
    const unmanaged = bundles.getByRole("row").filter({hasText:"Before upgrade"});
    await unmanaged.getByText(/Rename this folder/).waitFor();
    assert.equal(await unmanaged.getByRole("link", {name:"Download"}).count(), 0);
    assert.equal(await unmanaged.getByRole("button", {name:"Delete"}).count(), 0);
    await bundles.getByRole("button", {name:"Verify files"}).click();
    await page.getByText(/Could not verify library-2026-11-27/).waitFor();
    await bundles.getByText("Before upgrade", {exact:true}).waitFor();
    await page.getByText("pressprout backup --output /backups/<new-bundle>", {exact:false}).waitFor();
    const createBackup = page.getByRole("button", {name:"Create backup", exact:true});
    for (const [job, polls] of [["lost", 1], ["transient", 3]]) {
      state.backupID = job;
      await createBackup.click();
      await page.getByText("The outcome of backup recent is unknown.", {exact:false}).waitFor();
      await createBackup.waitFor();
      assert.ok(await createBackup.isEnabled());
      assert.equal(calls.filter(call => call.path === "/api/v1/backups/jobs/" + job).length, polls);
    }
    assert.equal(calls.filter(call => call.path === "/api/v1/backups" && call.method === "POST").length, 2);
    state.backups = {configured:false, available:false, items:[], omitted:0, truncated:false};
    await page.getByRole("button", {name:"Refresh", exact:true}).click();
    await page.getByRole("status").filter({hasText:"start the server with --backup-dir"}).waitFor();
    assert.equal(await page.getByRole("table", {name:"Bundles in the backups folder"}).count(), 0);

    state.probes = true;
    await openMenuEntry(page, "404 report");
    await page.getByText("All listed paths are hidden by the bot filter.").waitFor();
    await page.getByRole("button", {name:"Next 100 paths"}).click();
    const misses = page.getByRole("table", {name:"Missing paths"});
    await misses.getByText("/legacy/seed", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Create redirect for /legacy/seed", exact:true}).click();
    const picker = page.getByRole("group", {name:"Redirect destination"});
    await picker.getByLabel("Search articles", {exact:true}).fill("sow");
    await picker.getByRole("button", {name:"Search", exact:true}).click();
    await picker.getByRole("button", {name:"Select Sowing calendar (en)", exact:true}).click();
    // The article desk opens the chosen article with the path for its Redirects box.
    await page.waitForURL(url => url.pathname === `/admin/articles/${id(5)}`);
    assert.ok(calls.some(call => call.method === "GET" && call.path === `/api/v1/content/${id(5)}`));
  } finally { await browser.close(); }
});

test("Prefix redirect conflicts require reviewing the refreshed rule", {timeout:60_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, context} = await openDesk(browser);
    state.patterns.push({source:"/en/old/*", target:"/en/new/*", status:301, version:1});
    const other = await context.newPage();
    for (const tab of [page, other]) {
      await tab.goto(origin + "/admin/tools/redirects?view=prefix");
      await tab.getByRole("button", {name:"Edit /en/old/*", exact:true}).click();
    }
    const save = tab => tab.getByRole("button", {name:"Save prefix redirect", exact:true}).click();
    const target = page.getByLabel("Target prefix", {exact:true});
    const status = page.getByLabel("Status", {exact:true});
    await target.fill("/en/latest/*");
    await other.getByLabel("Status", {exact:true}).selectOption("308");
    await save(other);
    await other.getByText("Prefix redirect saved.", {exact:true}).waitFor();
    await save(page);
    await page.getByText(/Choose Edit in the refreshed list/).waitFor();
    assert.equal(await target.inputValue(), "/en/latest/*");
    assert.equal(state.patterns[0].version, 2);
    await page.getByRole("button", {name:"Edit /en/old/*", exact:true}).click();
    assert.equal(await target.inputValue(), "/en/new/*");
    assert.equal(await status.inputValue(), "308");
    await target.fill("/en/latest/*");
    await save(page);
    await page.getByText("Prefix redirect saved.", {exact:true}).waitFor();
    assert.deepEqual(state.patterns, [{source:"/en/old/*", target:"/en/latest/*", status:308, version:3}]);
  } finally { await browser.close(); }
});

test("Redirects list, add, change and remove article redirects and prefix rules", {timeout:120_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page, state, calls} = await openDesk(browser);
    page.on("dialog", dialog => dialog.accept());
    await page.goto(origin + "/admin/tools/redirects");
    await page.getByRole("heading", {name:"Redirects", exact:true}).waitFor();
    const table = page.getByRole("table", {name:"Article redirects"});
    await table.getByText("/en/2019/guide", {exact:true}).waitFor();
    await table.getByText("/en/seed-guide", {exact:true}).first().waitFor();
    await page.getByRole("button", {name:"Next page"}).first().click();
    await table.getByText("/uk/stare", {exact:true}).waitFor();
    await table.getByText("Not public", {exact:true}).waitFor();
    await page.getByRole("searchbox", {name:"Search paths"}).fill("old");
    await page.getByRole("button", {name:"Search paths", exact:true}).click();
    await table.getByText("/old-guide", {exact:true}).waitFor();
    assert.equal(await table.getByText("/en/2019/guide", {exact:true}).count(), 0);
    assert.ok(calls.some(call => call.path === "/api/v1/redirects" && new URLSearchParams(call.query).get("q") === "old"));

    const form = page.getByRole("form", {name:"Add redirect"});
    await form.getByLabel("From path", {exact:true}).fill("/calendar-2020");
    const add = form.getByRole("button", {name:"Add redirect", exact:true});
    assert.equal(await add.isDisabled(), true, "a redirect needs a destination");
    const picker = form.getByRole("group", {name:"Redirect destination"});
    await picker.getByLabel("Search articles", {exact:true}).fill("sow");
    await picker.getByRole("button", {name:"Search", exact:true}).click();
    await picker.getByRole("button", {name:"Select Sowing calendar (en)", exact:true}).click();
    await form.getByText("/en/sowing", {exact:true}).waitFor();
    await form.getByLabel("Status", {exact:true}).selectOption("302");
    await add.click();
    await page.getByRole("status").filter({hasText:"Redirect added."}).waitFor();
    const put = calls.filter(call => call.method === "PUT").at(-1);
    assert.equal(put.path, `/api/v1/content/${id(5)}/redirects`);
    assert.deepEqual(JSON.parse(put.body), {path:"/calendar-2020", status:302, expected_version:7, create_only:true});
    assert.equal(await form.getByLabel("From path", {exact:true}).inputValue(), "");
    await form.getByLabel("From path", {exact:true}).fill("/calendar-2020");
    await picker.getByLabel("Search articles", {exact:true}).fill("sow");
    await picker.getByRole("button", {name:"Search", exact:true}).click();
    await picker.getByRole("button", {name:"Select Sowing calendar (en)", exact:true}).click();
    await add.click();
    await page.getByText(/Use Change status to edit it/).waitFor();
    assert.equal(state.redirects.find(row => row.path === "/calendar-2020").status, 302);
    await form.getByLabel("From path", {exact:true}).fill("/en/sowing");
    await add.click();
    await page.getByText(/Choose a different source path/).waitFor();

    await page.getByRole("searchbox", {name:"Search paths"}).fill("");
    await page.getByRole("button", {name:"Search paths", exact:true}).click();
    await table.getByText("/calendar-2020", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Change status of /calendar-2020", exact:true}).click();
    const row = table.getByRole("row").filter({hasText:"/calendar-2020"});
    await row.getByRole("combobox").selectOption("308");
    await row.getByRole("button", {name:"Save status", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Redirect saved."}).waitFor();
    assert.deepEqual(JSON.parse(calls.filter(call => call.method === "PUT").at(-1).body), {path:"/calendar-2020", status:308, expected_version:8});
    await page.getByRole("button", {name:"Remove redirect /calendar-2020", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Redirect removed."}).waitFor();
    const removal = calls.filter(call => call.method === "DELETE").at(-1);
    assert.deepEqual(JSON.parse(removal.body), {path:"/calendar-2020", expected_version:8});
    assert.equal(state.redirects.some(row => row.path === "/calendar-2020"), false);
    await auditExpandedLayout(page, "Redirects list and add form");

    await page.getByRole("link", {name:"Prefix redirects", exact:true}).click();
    await page.waitForURL(url => url.searchParams.get("view") === "prefix");
    const rules = page.getByRole("form", {name:"Save prefix redirect"});
    await rules.getByLabel("Source prefix", {exact:true}).fill("/en/old");
    await rules.getByLabel("Target prefix", {exact:true}).fill("/en/new/*");
    await rules.getByRole("button", {name:"Save prefix redirect", exact:true}).click();
    await page.getByRole("alert").filter({hasText:"Could not save the redirect."}).waitFor();
    await rules.getByLabel("Source prefix", {exact:true}).fill("/en/old/*");
    await rules.getByRole("button", {name:"Save prefix redirect", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Prefix redirect saved."}).waitFor();
    await page.getByRole("table", {name:"Prefix redirects"}).getByText("/en/new/*", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Edit /en/old/*", exact:true}).click();
    assert.equal(await rules.getByLabel("Source prefix", {exact:true}).getAttribute("readonly"), "");
    await rules.getByRole("button", {name:"Cancel", exact:true}).click();
    await page.getByRole("button", {name:"Remove /en/old/*", exact:true}).click();
    await page.getByRole("status").filter({hasText:"Prefix redirect removed."}).waitFor();
    assert.deepEqual(JSON.parse(calls.filter(call => call.method === "DELETE").at(-1).body), {source:"/en/old/*", expected_version:1});

    await page.getByRole("combobox", {name:"Interface language"}).selectOption("uk");
    await page.getByRole("heading", {name:"Переспрямування", exact:true}).waitFor();
    await page.getByRole("link", {name:"Переспрямування статей", exact:true}).click();
    await page.getByRole("table", {name:"Переспрямування статей"}).getByText("/en/2019/guide", {exact:true}).waitFor();
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "redirects fit a phone");
  } finally { await browser.close(); }
});

test("The audit log filters redirect details and permanent deletions for the table and CSV", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page} = await openDesk(browser);
    await page.goto(origin + "/admin/tools/audit");
    for (const [action, details] of [
      ["content.redirect_set", ["/changed", "301 \u2192 308", id(42)]],
      ["content.redirect_removed", ["/removed", "301 \u2192 \u2014", id(42)]],
      ["content.purged", ["Deleted revisions 2", "Deleted audit entries 5"]],
    ]) {
      await page.getByLabel("Filter by action").selectOption(action);
      await page.getByText(action, {exact:true}).waitFor();
      const rows = page.locator("tbody tr");
      assert.equal(await rows.count(), 1);
      for (const detail of details) assert.ok((await rows.innerText()).includes(detail));
      assert.equal(await page.getByRole("link", {name:"Export CSV"}).getAttribute("href"), "/api/v1/audit.csv?action=" + action);
    }
    await page.getByLabel("Filter by action").selectOption("custom");
    await page.getByLabel("Exact action").fill("module.changed");
    await page.getByLabel("From site date").fill("2026-01-01");
    const query = "action=module.changed&start=2026-01-01&end=2026-01-02";
    const request = page.waitForRequest(r => r.url().endsWith("/audit?" + query + "&limit=200"));
    await page.getByLabel("Before site date").fill("2026-01-02");
    await request;
    await page.getByText("module.changed", {exact:true}).waitFor();
    assert.equal(await page.getByRole("link", {name:"Export CSV"}).getAttribute("href"), "/api/v1/audit.csv?" + query);
  } finally {
    await browser.close();
  }
});

test("The audit log and queue append older entries without losing the current page", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page} = await openDesk(browser);
    for (const path of ["audit", "queue#queue-jobs"]) {
      await page.goto(origin + "/admin/tools/" + path);
      const recent = page.getByText("recent-entry", {exact:true});
      const more = page.getByRole("button", {name:"Load more", exact:true});
      await recent.waitFor();
      await more.click();
      await page.getByText("older-entry", {exact:true}).waitFor();
      assert.ok(await recent.isVisible());
      assert.equal(await more.count(), 0);
    }
  } finally {
    await browser.close();
  }
});

test("Queue cancellation and retry distinguish the literal all queue", {timeout:90_000}, async () => {
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const {page} = await openDesk(browser);
    const jobs = ["failed", "exhausted"].map((state, i) => ({job_id:id(70+i), queue:"all", job_type:"task."+state, state, attempts:2, max_attempts:2, created_at:new Date().toISOString()}));
    const retries = [];
    let release;
    const delay = new Promise(resolve => { release = resolve; });
    let disabled = false;
    await page.route("**/api/v1/queue/**", async route => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.pathname.endsWith("/overview")) {
        const last = url.searchParams.get("schedule_after") === "task100";
        return route.fulfill({json:{queues:[{queue:"all",ready:1,delayed:1}], workers:[], schedule_count:101, schedule_next:last ? undefined : "task100",
          schedules:[{task_key:last ? "task101" : "task001", enabled:!disabled}]}});
      }
      if (url.pathname.endsWith("/schedules/task101")) disabled = !req.postDataJSON().enabled;
      if (url.pathname.endsWith("/"+jobs[0].job_id)) await delay;
      const job = jobs.find(item => url.pathname.endsWith("/"+item.job_id));
      if (job) return route.fulfill({json:{job, attempts:[]}});
      if (url.pathname.endsWith("/jobs")) return route.fulfill({json:{items:url.searchParams.get("queue")==="all" && url.searchParams.get("exact_queue")==="true" ? jobs : []}});
      if (url.pathname.endsWith("/"+jobs[1].job_id+"/cancel")) jobs[1].state = "canceled";
      if (url.pathname.endsWith("/retry-failed")) {
        retries.push(req.postDataJSON());
        return route.fulfill({json:{retried:0, skipped:1}});
      }
      return route.fulfill({json:{}});
    });
    await page.goto(origin + "/admin/tools/queue#queue-jobs");
    const filter = page.getByLabel("Filter by queue");
    assert.equal(await filter.inputValue(), "");
    await filter.selectOption("all");
    await page.getByRole("button", {name:"Cancel: task.failed"}).waitFor();
    await page.getByRole("button", {name:"Details: task.failed"}).click();
    await page.getByRole("button", {name:"Details: task.exhausted"}).click();
    const detail = page.getByText("Job details: task.exhausted");
    await detail.waitFor();
    const late = page.waitForResponse(res => res.url().endsWith("/"+jobs[0].job_id));
    release();
    await late;
    await detail.waitFor();
    await page.getByRole("button", {name:"Cancel: task.exhausted"}).click();
    await detail.waitFor({state:"detached"});
    await page.getByRole("button", {name:"Cancel: task.exhausted"}).waitFor({state:"detached"});
    const retry = page.waitForResponse(res => res.url().endsWith("/retry-failed"));
    await page.getByText("Overview", {exact:true}).last().click();
    await page.getByRole("button", {name:"Retry failed jobs in all"}).click();
    await retry;
    assert.deepEqual(retries, [{queue:"all", exact_queue:true}]);
    await page.getByText("Retried 0 · Skipped 1").waitFor();
    await page.getByText("Schedules (101)").click();
    await page.getByRole("button", {name:"Next page"}).click();
    await page.getByRole("button", {name:"Disable: task101"}).click();
    await page.getByRole("button", {name:"Enable: task101"}).waitFor();
  } finally {
    await browser.close();
  }
});
