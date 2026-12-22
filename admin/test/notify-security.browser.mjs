import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";

// The mail, security and identity decisions against a mocked API: notification settings, search
// by recipient address (the address only in a request body), resending a failed message, the
// site's mail routes with credential file references, persisted security events with a 24-hour
// block, temporary IP blocks, and the profile's notification choices.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://notify.localhost";
const id = number => `019ac000-0000-7000-8000-${String(number).padStart(12, "0")}`;
const minutesAgo = minutes => new Date(Date.now() - minutes * 60_000).toISOString();
const later = days => new Date(Date.now() + days * 86400_000).toISOString();

const notifications = [
  {key:"account.password_reset", audience:"recovery"}, {key:"account.new_device_sign_in", audience:"account", optional:true},
  {key:"review.requested", audience:"account", optional:true}, {key:"content.published", audience:"account", optional:true},
  {key:"site.user_created", audience:"site"}, {key:"site.role_changed", audience:"site"}, {key:"form.submit", audience:"form"},
].map(n => ({...n, variables:[], built_in_locales:["en", "pl", "uk"], saved:[]}));

async function openDesk(browser, {viewport = {width:1280, height:900}} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const failed = {mail_id:id(3), state:"failed", attempts:1, outcome_code:"smtp_550", created_at:minutesAgo(30), available_at:minutesAgo(30),
    retain_until:later(6), action:"review.requested", template:"review.requested.v1", locale:"uk"};
  const state = {
    settings:{version:0, notification_sender:"", desk_origin:"", locale:"en", admin_email:"owner@example.org", current_desk_origin:origin},
    routes:{version:0}, failed, resent:false,
    events:[{id:id(40), kind:"locked_out", address:"198.51.100.20", scope:"account", attempts:4, first_at:minutesAgo(20), last_at:minutesAgo(2)},
      {id:id(41), kind:"ip_blocked", address:"203.0.113.7", scope:"203.0.113.0/24", attempts:12, first_at:minutesAgo(90), last_at:minutesAgo(10)}],
    rules:[], prefs:{available:true, version:0, recovery_address:true, notifications:[
      {key:"account.new_device_sign_in", enabled:true}, {key:"review.requested", enabled:true}, {key:"content.published", enabled:true}]},
  };
  const calls = [];
  const context = await browser.newContext({locale:"en-US", viewport});
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    const reply = (json, status = 200) => route.fulfill({status, json});
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      '<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    if (path.startsWith("/api/")) calls.push({method, path, url:request.url(), body:method === "GET" ? undefined : request.postDataJSON?.()});
    const key = `${method} ${path}`;
    switch (key) {
    case "GET /api/v1/session": return reply({username:"operator", role:"admin", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],  
      public_origin:"https://public.example", site_id:id(1), user_id:id(900)});
    case "GET /api/v1/types": return reply({items:[{type_id:id(90), key:"post", label:"Post"}]});
    case "GET /api/v1/mail/health": return reply({checked_at:new Date().toISOString(), since:minutesAgo(7 * 1440), test_sender:true, address_search:true,
      counts:{queued:0, leased:0, accepted:4, failed:1, unknown:0}, connections:[],
      workers:[{worker_id:id(800), started_at:minutesAgo(60), reported_at:minutesAgo(1), transport:{configuration:"site", generation:state.routes.version,
        sender_routes:0, recovery_key:false, failure_alerts:false, connections:state.routes.version ? [{key:"primary", transport:"smtp", address:"smtp.example.org:587",
          security:"starttls", authentication:true}] : []}}]});
    case "GET /api/v1/mail": return reply({items:[failed]});
    case "POST /api/v1/mail/search": return reply({items:[failed]});
    case "GET /api/v1/mail/templates": return reply({notifications, locales:["en", "pl", "uk"]});
    case "GET /api/v1/mail/settings": return reply(state.settings);
    case "PUT /api/v1/mail/settings": {
      const body = request.postDataJSON();
      if (body.expected_version !== state.settings.version) return reply({type:"urn:pressprout:problem:stale", status:409, title:"stale"}, 409);
      state.settings = {...state.settings, version:state.settings.version + 1, notification_sender:body.notification_sender, locale:body.locale, desk_origin:origin};
      return reply(state.settings);
    }
    case "GET /api/v1/mail/routes": return reply(state.routes);
    case "PUT /api/v1/mail/routes": {
      const body = request.postDataJSON();
      if (body.expected_version !== state.routes.version) return reply({type:"urn:pressprout:problem:stale", status:409, title:"stale"}, 409);
      if (body.document === null) { state.routes = {version:0}; return route.fulfill({status:204}); }
      state.routes = {version:state.routes.version + 1, document:body.document, updated_at:new Date().toISOString()};
      return reply(state.routes);
    }
    case `GET /api/v1/mail/${id(3)}`: return reply({...state.failed, resendable:!state.resent, history:[{number:1, started_at:failed.created_at,
      finished_at:failed.created_at, outcome:state.resent ? "failed" : "failed", outcome_code:"smtp_550", connection_key:"primary"}], decisions:[]});
    case `POST /api/v1/mail/${id(3)}/resend`:
      state.resent = true;
      state.failed = {...state.failed, state:"queued", outcome_code:"operator_resend"};
      return reply(state.failed);
    case "GET /api/v1/security/events": {
      const kind = url.searchParams.get("kind"), address = url.searchParams.get("address");
      return reply({events:state.events.filter(e => (!kind || e.kind === kind) && (!address || e.address === address)), retention_days:14, recording:true,
        last_24h:{ip_blocked:12, rate_limited:0, locked_out:4}});
    }
    case "GET /api/v1/security/ip-rules": return reply({rules:state.rules, enforced:true, limit_per_list:256, refresh_seconds:15, client_address:"192.0.2.10"});
    case "POST /api/v1/security/ip-rules": {
      const body = request.postDataJSON();
      const created = new Date();
      const hours = {"1h":1, "24h":24, "7d":168}[body.duration ?? ""];
      const rule = {id:id(60 + state.rules.length), network:body.network.includes("/") ? body.network : body.network + "/32", action:body.action, note:body.note,
        created_at:created.toISOString(), created_by_name:"operator", ...(hours ? {expires_at:new Date(created.getTime() + hours * 3600_000).toISOString()} : {})};
      state.rules.push(rule);
      return reply(rule, 201);
    }
    case "GET /api/v1/security/lockouts": return reply({checked_at:new Date().toISOString(), accounts:[], scopes:{}, unscoped:0});
    case "GET /api/v1/security/geoip": return reply({settings:{auto_update:false, account_id:"", edition:"GeoLite2-City", interval_hours:6, version:0},
      database:{configured:false, loaded:false}, license_key_writable:false, license_key_source:"none"});
    case "GET /api/v1/security/authenticators": return reply({enrollment_available:true, roles:[], operators_without:[], operators_without_total:0});
    case "GET /api/v1/session/notifications": return reply(state.prefs);
    case "PUT /api/v1/session/notifications": {
      const body = request.postDataJSON();
      if (body.email && body.email !== (state.prefs.email ?? "") && body.password !== "operator secret password") {
        return reply({type:"urn:pressprout:problem:password-check", status:403, title:"Check your current password and try again."}, 403);
      }
      state.prefs = {...state.prefs, version:state.prefs.version + 1, email:body.email || undefined, locale:body.locale, notifications:body.notifications.length
        ? state.prefs.notifications.map(n => body.notifications.find(s => s.key === n.key) ?? n) : state.prefs.notifications};
      return reply(state.prefs);
    }
    case "GET /api/v1/session/authenticator": return reply({available:false, enabled:false});
    case "GET /api/v1/session/federation": return reply({enabled:false, linked:false});
    case "GET /api/v1/session/recovery-email": return reply({available:true, email:"operator@example.org"});
    default: return reply({items:[]});
    }
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", error => errors.push(error));
  return {page, state, calls, errors};
}

const overflows = page => page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
const launch = () => chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
const last = (calls, path, method) => calls.filter(call => call.path === path && call.method === method).at(-1);

test("Moved Desk can save the current notification origin without editing", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser);
    Object.assign(state.settings, {version:1, notification_sender:"notify@example.org", desk_origin:"https://old.example.org"});
    await page.goto(origin + "/admin/tools/mail/notifications");
    await page.getByText("Save to use this desk.", {exact:false}).waitFor();
    await page.getByRole("button", {name:"Save notification settings"}).click();
    await page.getByText("Notification settings saved.").waitFor();
    assert.equal(state.settings.desk_origin, origin);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Mail notifications, address search, resend and the site's routes", {timeout:120_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/tools/mail/notifications");
    await page.getByText("The site sends no notifications yet", {exact:false}).waitFor();
    const table = page.getByRole("table", {name:"Notifications", exact:true});
    await table.getByText("Sign-in from a new browser", {exact:true}).waitFor();
    assert.equal(await table.getByText("The administration address", {exact:true}).count(), 2);
    assert.equal(await table.getByText("Form submission", {exact:true}).count(), 0);
    await page.getByLabel("Sender address", {exact:true}).fill("notify@example.org");
    await page.getByLabel("Language of site notifications", {exact:true}).selectOption("uk");
    await page.getByRole("button", {name:"Save notification settings", exact:true}).click();
    await page.getByText("Notification settings saved.", {exact:true}).waitFor();
    assert.deepEqual(last(calls, "/api/v1/mail/settings", "PUT").body, {expected_version:0, notification_sender:"notify@example.org", locale:"uk"});

    await page.goto(origin + "/admin/tools/mail");
    await page.getByRole("textbox", {name:"Find mail sent to an address", exact:true}).fill("Reader@Example.org");
    await page.getByRole("button", {name:"Find mail", exact:true}).click();
    await page.getByRole("button", {name:"Show all mail", exact:true}).waitFor();
    const search = last(calls, "/api/v1/mail/search", "POST");
    assert.equal(search.body.recipient, "Reader@Example.org");
    assert.ok(calls.every(call => !call.url.toLowerCase().includes("reader")), "the address reached a URL");
    assert.ok(!page.url().toLowerCase().includes("reader"));

    await page.goto(origin + `/admin/tools/mail/${id(3)}`);
    const resend = page.getByRole("button", {name:"Send again", exact:true});
    await resend.waitFor();
    assert.equal(await resend.isDisabled(), true);
    await page.getByLabel("I accept that the recipient may receive this message twice.", {exact:true}).check();
    await resend.click();
    await page.getByText("Queued for resend.", {exact:true}).waitFor();
    assert.deepEqual(last(calls, `/api/v1/mail/${id(3)}/resend`, "POST").body, {expected_attempt:1, accept_duplicate:true});
    assert.equal(state.resent, true);

    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByText("No routes are saved.", {exact:false}).first().waitFor();
    await page.getByRole("button", {name:"Add connection", exact:true}).click();
    await page.getByLabel("SMTP host and port", {exact:true}).fill("smtp.example.org:587");
    await page.getByLabel("Username", {exact:true}).fill("mailer");
    await page.getByLabel("Password file", {exact:true}).fill("smtp-password");
    await page.getByRole("button", {name:"Keep connection", exact:true}).click();
    // A connection with a problem stays in its form, and nothing can be saved until it is kept.
    await page.getByText("primary: credential files are absolute paths on the worker host", {exact:false}).waitFor();
    assert.equal(await page.getByRole("button", {name:"Save routes", exact:true}).isDisabled(), true);
    await page.getByLabel("Password file", {exact:true}).fill("/run/secrets/old-password");
    await page.getByRole("button", {name:"Keep connection", exact:true}).click();
    assert.equal(last(calls, "/api/v1/mail/routes", "PUT"), undefined);
    await page.getByRole("table", {name:"Connections in the routes", exact:true}).getByText("primary", {exact:true}).hover();
    await page.getByRole("button", {name:"Edit", exact:true}).click();
    await page.getByLabel("Password file", {exact:true}).fill("/run/secrets/smtp-password");
    await page.getByRole("button", {name:"Keep connection", exact:true}).click();
    await page.getByRole("button", {name:"Save routes", exact:true}).click();
    await page.getByText("Mail routes saved.", {exact:false}).waitFor();
    assert.deepEqual(last(calls, "/api/v1/mail/routes", "PUT").body, {expected_version:0, document:{version:1, default:"primary",
      connections:{primary:{address:"smtp.example.org:587", username:"mailer", password_file:"/run/secrets/smtp-password"}}}});
    await page.getByRole("table", {name:"Connections in the routes", exact:true}).getByText("Set", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Add connection", exact:true}).click();
    await page.getByLabel("Name", {exact:true}).fill("aws");
    await page.getByLabel("Amazon SES API", {exact:true}).check();
    await page.getByLabel("AWS region", {exact:true}).fill("us-east-1");
    await page.getByLabel("SES configuration set", {exact:true}).fill("delivery");
    await page.getByRole("button", {name:"Keep connection", exact:true}).click();
    await page.getByRole("button", {name:"Save routes", exact:true}).click();
    await page.getByText("Mail routes saved.", {exact:false}).waitFor();
    assert.deepEqual(last(calls, "/api/v1/mail/routes", "PUT").body.document.connections.aws,
      {transport:"ses", region:"us-east-1", configuration_set:"delivery"});
    await page.getByRole("table", {name:"Connections in the routes", exact:true}).getByText("Worker managed", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Add connection", exact:true}).click();
    await page.getByLabel("Name", {exact:true}).fill("postmark");
    await page.getByLabel("Postmark API", {exact:true}).check();
    await page.getByLabel("Token file", {exact:true}).fill("/private/postmark-token");
    await page.getByLabel("Postmark server ID", {exact:true}).fill("23");
    await page.getByRole("button", {name:"Keep connection", exact:true}).click();
    await page.getByRole("button", {name:"Save routes", exact:true}).click();
    await page.getByText("Mail routes saved.", {exact:false}).waitFor();
    assert.deepEqual(last(calls, "/api/v1/mail/routes", "PUT").body.document.connections.postmark,
      {transport:"postmark",token_file:"/private/postmark-token",event_server_id:23});
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Security events with full addresses, a 24-hour block and temporary IP blocks", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security");
    await page.getByText("Refused requests in 24 hours", {exact:true}).waitFor();
    await page.goto(origin + "/admin/security/traffic");
    const events = page.getByRole("table", {name:"Refused requests", exact:true});
    await events.getByText("198.51.100.20", {exact:true}).waitFor();
    await events.getByText("Sign-in limit per account", {exact:true}).waitFor();
    await events.getByText("Block entry 203.0.113.0/24", {exact:true}).waitFor();
    await page.getByRole("link", {name:"Lockout", exact:true}).click();
    await page.waitForURL(/kind=locked_out/);
    assert.equal(await events.getByText("203.0.113.7", {exact:true}).count(), 0);
    await events.getByText("198.51.100.20", {exact:true}).hover();
    await page.getByRole("button", {name:"Block 198.51.100.20 for 24 hours", exact:true}).click();
    await page.getByText("198.51.100.20 is blocked for 24 hours.", {exact:true}).waitFor();
    assert.deepEqual(last(calls, "/api/v1/security/ip-rules", "POST").body, {network:"198.51.100.20", action:"block", note:"Lockout", duration:"24h"});

    await page.goto(origin + "/admin/security/ip-lists");
    await page.getByLabel("IP address or network", {exact:true}).fill("192.0.2.0/24");
    await page.getByLabel("Duration", {exact:true}).selectOption("7d");
    await page.getByRole("button", {name:"Add to block list", exact:true}).click();
    await page.getByText("192.0.2.0/24 was added.", {exact:true}).waitFor();
    assert.equal(last(calls, "/api/v1/security/ip-rules", "POST").body.duration, "7d");
    const blocked = page.getByRole("table", {name:"Blocked networks", exact:true});
    await blocked.getByRole("columnheader", {name:"Expires", exact:true}).waitFor();
    await blocked.getByText(/in 7 days|in 6 days/).waitFor();
    await page.getByText("Allow: exempt", {exact:false}).click();
    assert.equal(await page.getByLabel("Duration", {exact:true}).count(), 0);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Profile notifications: a new address takes the password, switches save", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/profile#profile-notifications");
    const section = page.getByRole("region", {name:"Notifications", exact:true});
    await section.getByText("Empty: notifications go to your recovery address.", {exact:true}).waitFor();
    const language = section.getByLabel("Language", {exact:true});
    assert.equal(await language.inputValue(), "en");
    await language.selectOption("uk");
    assert.equal(await section.getByRole("button", {name:"Save notifications", exact:true}).isEnabled(), true);
    await section.getByLabel("Notification address", {exact:true}).fill("news@example.org");
    const save = section.getByRole("button", {name:"Save notifications", exact:true});
    assert.equal(await save.isDisabled(), true);
    await section.getByLabel("Current password", {exact:true}).fill("wrong password value");
    await section.getByLabel("Review requests", {exact:false}).uncheck();
    await save.click();
    await section.getByText("Check your current password and try again.", {exact:true}).waitFor();
    await section.getByLabel("Current password", {exact:true}).fill("operator secret password");
    await save.click();
    await section.getByText("Notifications saved.", {exact:true}).waitFor();
    const body = last(calls, "/api/v1/session/notifications", "PUT").body;
    assert.equal(body.email, "news@example.org");
    assert.equal(body.password, "operator secret password");
    assert.deepEqual(body.notifications.find(n => n.key === "review.requested"), {key:"review.requested", enabled:false});
    assert.equal(await section.getByLabel("Current password", {exact:true}).count(), 0);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("The new screens fit a phone", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, errors} = await openDesk(browser, {viewport:{width:360, height:780}});
    for (const path of ["/admin/tools/mail/notifications", "/admin/tools/mail/transport", "/admin/security/traffic", "/admin/profile"]) {
      await page.goto(origin + path);
      await page.locator("main h1").first().waitFor();
      await page.waitForTimeout(300);
      assert.equal(await overflows(page), false, `${path} overflows at 360 px`);
    }
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("SES settings are readable in a narrow Arabic desk", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, errors} = await openDesk(browser, {viewport:{width:390,height:844}});
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByLabel("Interface language", {exact:true}).selectOption("ar");
    await page.locator('html[lang="ar"][dir="rtl"]').waitFor();
    await page.getByRole("button", {name:"إضافة اتصال", exact:true}).click();
    await page.getByLabel("Amazon SES API", {exact:true}).check();
    await page.getByLabel("منطقة AWS", {exact:true}).fill("us-east-1");
    await page.getByLabel("مجموعة تكوين SES", {exact:true}).fill("delivery");
    assert.equal(await overflows(page), false);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
