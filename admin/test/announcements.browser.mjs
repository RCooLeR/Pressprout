import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {openDesk, operatorSession, origin} from "./analytics-fixture.mjs";

test("operators prepare, prioritize and publish announcements with version checks", {timeout: 60_000}, async () => {
  const session = {...operatorSession, modules: ["announcements"], site_languages: {default: "en", locales: ["en", "uk"]}};
  const {browser, page, errors} = await openDesk({session});
  let saved = {items: [], version: 0};
  const writes = [];
  try {
    await page.route(origin + "/api/v1/site/announcements", route => {
      const request = route.request();
      if (request.method() === "PUT") {
        writes.push(request.headers()["if-match"]);
        if (writes.at(-1) !== '"' + saved.version + '"') return route.fulfill({status: 409, json: {title: "Conflict"}});
        saved = {...request.postDataJSON(), version: saved.version + 1};
      }
      return route.fulfill({json: saved});
    });
    await page.goto(origin + "/admin/settings/announcements");
    const main = page.locator("main");
    const button = name => main.getByRole("button", {name, exact: true});
    await main.getByText("No announcements yet.").waitFor();
    await button("Add announcement").click();
    const first = main.locator(".rc-postbox").first();
    await first.getByLabel("Title", {exact: true}).fill("Product news");
    await first.getByLabel("Message *").fill("Try the new editor");
    await first.getByLabel("Link text").fill("Read more");
    await first.getByLabel("Link URL").fill("/changes");
    await first.getByLabel("Display").selectOption("card");
    await first.getByLabel("Language").selectOption("uk");
    await first.getByLabel("Path").fill("/uk");
    await first.getByRole("switch", {name: "Include subpages"}).click();
    await first.getByLabel("From (UTC)").fill("2035-12-24T09:00:00");
    await first.getByLabel("To (UTC)").fill("2035-12-25T09:00:00");
    assert.equal(await first.locator(".ps-announcement-preview").getAttribute("data-placement"), "card");
    assert.equal(await first.locator(".ps-badge").textContent(), "Draft");
    await first.getByRole("switch", {name: /Publish/}).click();
    assert.equal(await first.locator(".ps-badge").textContent(), "Scheduled");
    await button("Add announcement").click();
    await first.getByLabel("Message *").fill("Second message");
    await first.getByRole("button", {name: /box down/}).click();
    await button("Save changes").click();
    await main.getByText("Settings saved.").waitFor();
    assert.deepEqual(writes, ['"0"']);
    assert.deepEqual(saved.items[0], {title: "Product news", message: "Try the new editor", link_label: "Read more",
      link_url: "/changes", locale: "uk", path: "/uk", descendants: true, placement: "card", enabled: true,
      delay_seconds: 0, starts_at: "2035-12-24T09:00:00Z", ends_at: "2035-12-25T09:00:00Z"});
    assert.equal(saved.items[1].enabled, false);
    await page.setViewportSize({width: 390, height: 844});
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "phone layout overflows");
    await first.getByRole("button", {name: "Remove"}).click();
    saved.version++;
    await button("Save changes").click();
    await button("Review saved settings").click();
    await button("Use saved settings").click();
    assert.equal(await main.locator(".ps-announcements .rc-postbox").count(), 2);
    assert.deepEqual(writes, ['"0"', '"1"']);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("announcement totals, estimated browsers and click-through rates follow the saved ID", {timeout: 60_000}, async () => {
  const {browser, page, errors} = await openDesk({session: {...operatorSession, modules: ["analytics", "announcements", "consent"]}});
  try {
    const counts = {views: 40, viewers: 32, clicks: 5, clickers: 4, dismissals: 7, dismissers: 6};
    const item = {enabled:true, title:"Launch", message:"Try it", link_label:"Visit", link_url:"/offer",
      placement:"card", delay_seconds:0, locale:"", path:"", descendants:false};
    await page.route(origin + "/api/v1/site/announcements", route => route.fulfill({json:{
      version:3, tracking:true, statistics:{launch:counts}, items:[{...item,id:"other",title:"Other"},{...item,id:"launch"}],
    }}));
    await page.goto(origin + "/admin/settings/announcements");
    const report = page.getByRole("region",{name:"Announcement analytics"});
    await report.getByText("12.5%").waitFor();
    assert.equal(await report.getByRole("link", {name:"Launch"}).getAttribute("href"), "/admin/analytics/announcements?announcement=launch");
    assert.deepEqual(await report.locator("tbody tr").last().locator("td small").allTextContents(), ["32","4","6"]);
    assert.equal(await report.locator("tbody tr").first().locator("td").last().textContent(), "—");
    await page.setViewportSize({width:390,height:844});
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    assert.ok(await report.locator(".ps-announcement-scroll").evaluate(el => el.scrollWidth <= el.clientWidth));
    assert.equal(await report.locator("tbody td").first().evaluate(el => getComputedStyle(el).whiteSpace),"nowrap");
    await page.getByRole("button",{name:"Remove",exact:true}).first().click();
    await page.getByText("Removing an announcement also deletes its statistics.").waitFor();
    assert.ok(await report.getByRole("button",{name:"Refresh statistics"}).isDisabled());
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("public announcements use plain text, expire and respect dismissal on cached pages", {timeout: 60_000}, async () => {
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({viewport: {width: 360, height: 720}});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    const base = "/_pressprout/announcements/";
    const assets = new URL("../../internal/httpserver/announcements/", import.meta.url);
    const script = await readFile(new URL("runtime.js", assets));
    const css = await readFile(new URL("style.css", assets));
    const message = {title: "Offer", message: "<em>Plain text</em>", link_label: "Details", link_url: "/offer",
      key: "launch", placement: "bar", close_label: "Close", delay_seconds: 0};
    const queries = [];
    await page.route("http://public.localhost/**", route => {
      const url = new URL(route.request().url());
      if (url.pathname === base + "runtime.js") return route.fulfill({contentType: "text/javascript", body: script});
      if (url.pathname === base + "style.css") return route.fulfill({contentType: "text/css", body: css});
      if (url.pathname === base + "current") {
        queries.push(Object.fromEntries(url.searchParams));
        return route.fulfill({json: message});
      }
      return route.fulfill({contentType: "text/html", body: '<!doctype html><body><main>Article</main><script data-consent-config="/consent"></script><script defer src="' +
        base + 'runtime.js" data-locale="uk"></script></body>'});
    });
    const panel = page.locator("pressprout-announcement");
    await page.goto("http://public.localhost/uk/новини?tracking=ignored#heading");
    await panel.locator(".bar").waitFor();
    assert.equal(await panel.getByRole("button", {name: "Close"}).textContent(), "×");
    assert.deepEqual(queries, [{locale: "uk", path: "/uk/новини"}]);
    assert.equal(await panel.locator("em").count(), 0);
    assert.equal(await panel.locator("#message").textContent(), message.message);
    assert.equal(await panel.getByRole("link", {name: "Details"}).getAttribute("href"), "http://public.localhost/offer");
    await panel.getByRole("button", {name: "Close"}).click();
    await panel.waitFor({state: "detached"});
    await page.reload();
    await page.waitForFunction(() => performance.getEntriesByType("resource").some(entry => entry.name.includes("/current?")));
    assert.equal(await panel.count(), 0);
    message.key = "offer";
    message.placement = "dialog";
    await page.reload();
    await panel.getByRole("dialog", {name: "Offer"}).waitFor();
    await page.keyboard.press("Escape");
    await panel.waitFor({state: "detached"});
    message.key = "another";
    await page.reload();
    await panel.getByRole("dialog").waitFor();
    await page.evaluate(() => {
      const banner = document.createElement("div");
      banner.className = "consent-banner";
      banner.textContent = "Privacy settings";
      document.body.append(banner);
    });
    await panel.waitFor({state: "detached"});
    message.key = "notice";
    message.placement = "card";
    message.expires_in_ms = 1200;
    await page.reload();
    await panel.locator(".card").waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await panel.waitFor({state: "detached"});
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("consented announcement events use only the selected Google route and count browser reach once", {timeout: 90_000}, async t => {
  // Use the installed consent adapter with isolated HTTP replies, including
  // its real receipt lifecycle and tag layer. No visitor data leaves the test.
  const consent = (await build({entryPoints:[fileURLToPath(new URL("../node_modules/@rcooler/consent/dist/runtime.js", import.meta.url))],
    platform:"browser", bundle:true, write:false})).outputFiles[0].text;
  const assets = new URL("../../internal/httpserver/announcements/", import.meta.url);
  const runtime = await readFile(new URL("runtime.js", assets));
  const css = await readFile(new URL("style.css", assets));
  const base = "/_pressprout/announcements/";
  const message = {id:"62415688-0a0b-4a78-9baa-f773fa077f33",key:"x".repeat(64),title:"A private title",
    message:"Offer text",placement:"bar",close_label:"Close",link_label:"Details",link_url:"/product?data=private",delay_seconds:0,statistics:true};
  const service = {id:"announcement-analytics",kind:"custom",name:"Announcement analytics",category:"analytics",
    description:"Counts actions",provider:"Pressprout",policy_url:"/privacy",storage:[{name:"pressprout-announcements",type:"localStorage"}],
    processing:{sharing:false,sale:false,sensitive_data:false,targeted_advertising:false}};
  const google = {...service,id:"ga4",kind:"ga4",measurement_id:"G-TEST123",storage:[]};
  const container = {...service,id:"gtm",kind:"gtm",tag_id:"GTM-TEST123",storage:[]};
  const browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    for (const mode of ["direct","gtm","both-direct","gtm-only","restricted","local"]) await t.test(mode, async () => {
      const page = await browser.newPage();
      page.setDefaultTimeout(5000);
      const services = [service];
      if (!["local","gtm-only"].includes(mode)) services.push(google);
      if (["gtm","gtm-only","both-direct"].includes(mode)) services.push(container);
      const policy = {schema_version:1, site:"news", epoch:"test", version:1, expires_after_days:90, retention_days:365,
        notices:{en:{title:"Preferences",description:"Choose services",privacy_url:"/privacy"}}, services};
      if (services.length === 3) policy.vendors = {mode:"basic",google:{ga4_delivery:mode === "gtm" ? "gtm" : "direct"}};
      if (mode === "gtm-only") policy.vendors = {mode:"advanced"};
      const config = {enabled:true,policy,allowed_services:mode === "restricted" ? [service.id] : services.map(s => s.id),
        receipt_url:"/receipts",receipt_version:2,recheck_after_seconds:30};
      const posts = [], errors = [];
      let receipt, resume;
      const gate = new Promise(resolve => { resume = resolve; });
      page.on("pageerror", e => errors.push(e.message));
      await page.route("**/*", async route => {
        const req = route.request();
        const url = new URL(req.url());
        if (url.host === "www.googletagmanager.com") return route.fulfill({contentType:"text/javascript",body:""});
        if (url.host !== "public.localhost") return route.abort();
        if (url.pathname === "/consent.js") return route.fulfill({contentType:"text/javascript",body:consent});
        if (url.pathname === "/config") return route.fulfill({json:config});
        if (url.pathname === "/receipts") {
          receipt = req.postDataJSON();
          await gate;
          return route.fulfill({json:{receipt_id:receipt.event_id, event_id:receipt.event_id,
            received_at:new Date().toISOString(),expires_at:new Date(Date.now()+86400000).toISOString()}});
        }
        if (url.pathname === base+"runtime.js") return route.fulfill({contentType:"text/javascript",body:runtime});
        if (url.pathname === base+"style.css") return route.fulfill({contentType:"text/css",body:css});
        if (url.pathname === base+"current") return route.fulfill({json:message});
        if (url.pathname === base+"event") {
          posts.push({body:req.postDataJSON(),origin:req.headers().origin,referrer:req.headers().referer});
          return route.fulfill({status:204});
        }
        return route.fulfill({contentType:"text/html",body:'<!doctype html><head><script defer data-consent-config="/config" src="/consent.js"></script></head><body><main>Page</main><script defer src="'+base+'runtime.js" data-locale="en"></script></body>'});
      });
      const panel = page.locator("pressprout-announcement");
      const layer = () => page.evaluate(() => (window.dataLayer || window.rcoolerConsentLayer || []).flatMap(item =>
        item?.event?.startsWith("announcement_") ? [{route:"gtm",name:item.event,fields:item}] :
        item?.[0] === "event" && item[1].startsWith("announcement_") ? [{route:"direct",name:item[1],fields:item[2]}] : []));
      const settle = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
      const waitFor = async expected => {
        for (let n=0; n<80 && posts.length < expected; n++) await settle();
        assert.equal(posts.length,expected,JSON.stringify(errors));
      };
      try {
        await page.goto("http://public.localhost/news");
        await panel.locator(".bar").waitFor();
        if (mode === "local") {
          await panel.evaluate(el => { el.style.position="absolute"; el.style.top="150vh"; });
        }
        await page.evaluate(async () => {
          const {controller} = await window.rcoolerConsent;
          window.choose = analytics => controller.decide({analytics,marketing:false,preferences:false});
          window.decision = window.choose(true);
        });
        await page.waitForFunction(async () => (await window.rcoolerConsent).controller.state.pending);
        await settle();
        assert.equal(posts.length,0);
        assert.deepEqual(await layer(),[]);
        assert.equal(await page.evaluate(() => localStorage.getItem("pressprout-announcements")),null);
        resume();
        assert.equal(await page.evaluate(() => window.decision),true);
        if (mode === "local") {
          await settle();
          assert.equal(posts.length,0, "an offscreen bar is not a view");
          await panel.scrollIntoViewIfNeeded();
        }
        await waitFor(1);
        assert.deepEqual(posts[0].body,{action:"view",first:true,id:message.id,key:message.key,consent_event:receipt.event_id});
        assert.equal(posts[0].origin,"http://public.localhost");
        assert.equal(posts[0].referrer,"http://public.localhost/");
        await page.reload();
        await panel.locator(".bar").waitFor();
        await waitFor(2);
        assert.equal(posts[1].body.first,false);
        const link = panel.getByRole("link");
        await link.evaluate(el => el.addEventListener("click", event => event.preventDefault()));
        await link.click();
        await waitFor(3);
        if (mode === "local") {
          await page.evaluate(async () => (await window.rcoolerConsent).controller.decide({analytics:false,marketing:false,preferences:false}));
          assert.equal(await page.evaluate(() => localStorage.getItem("pressprout-announcements")),null);
        }
        await panel.getByRole("button").click();
        await panel.waitFor({state:"detached"});
        await settle();
        await waitFor(mode === "local" ? 3 : 4);
        assert.deepEqual(posts.map(p => p.body.action),["view","view","click","dismiss"].slice(0,mode === "local" ? 3 : 4));
        const events = await layer();
        if (["restricted","local"].includes(mode)) assert.deepEqual(events,[]);
        else {
          assert.deepEqual(events.map(e => e.name),["announcement_view","announcement_click","announcement_dismiss"]);
          for (const e of events) {
            assert.equal(e.route,mode.startsWith("gtm") ? "gtm" : "direct");
            assert.equal(e.fields.announcement_id,message.id);
            assert.equal(e.fields.announcement_placement,"bar");
            if (e.route === "direct") assert.equal(e.fields.send_to,google.measurement_id);
            assert.doesNotMatch(JSON.stringify(e),/private|consent_event|Offer text|product/);
          }
        }
        assert.deepEqual(errors,[]);
      } finally { resume(); await page.close(); }
    });
  } finally { await browser.close(); }
});
