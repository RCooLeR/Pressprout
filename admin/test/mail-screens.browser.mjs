import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";

// Tools › Mail against a mocked API: the log (views, notification filter, search, pages,
// details, resolving an unknown delivery and a stale decision), the template editor (preview,
// refused text, save, test send followed to the relay's answer, reset, languages), the
// transport report, Ukrainian, phone width and an editor without the operator grant.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://mail.localhost";
const id = number => `019ac000-0000-7000-8000-${String(number).padStart(12, "0")}`;
const minutesAgo = minutes => new Date(Date.now() - minutes * 60_000).toISOString();

const builtIn = {
  "account.password_reset": {en: {subject:"Reset your Pressprout password", body:"Open this link within 30 minutes.\n\n{{reset_link}}\n\nIgnore this email otherwise."},
    uk: {subject:"Відновлення пароля Pressprout", body:"Відкрийте посилання.\n\n{{reset_link}}"}, pl: {subject:"Ustaw nowe hasło", body:"Otwórz link.\n\n{{reset_link}}"}},
  "account.password_changed": {en: {subject:"Your Pressprout password was changed", body:"Your password was reset."}},
  "form.submit": {en: {subject:"New form submission", body:"A new submission was received for {{form_title}}. Receipt {{receipt_id}}"}},
};
const variables = {
  "account.password_reset": [{name:"reset_link", required:true, body_only:true, sample:"https://desk.example.org/admin/#reset-password=sample-link-for-preview"}, {name:"expires_minutes", sample:"30"}],
  "account.password_changed": [],
  "form.submit": [{name:"form_title", sample:"Seed library request"}, {name:"receipt_id", sample:"019ac000-0000-7000-8000-00000000f0f0"}],
};
const escapeHTML = value => value.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&#34;");

function mailItem(number, state, action, extra = {}) {
  return {mail_id:id(number), state, attempts:state === "queued" ? 0 : 1, created_at:minutesAgo(number), available_at:minutesAgo(number),
    retain_until:new Date(Date.now() + 6 * 86400_000).toISOString(), action, template:action === "form.submit" ? "public-form.v1" : `${action}.v1`, locale:"en", ...extra};
}

async function openDesk(browser, {viewport = {width:1280, height:900}, language, operate = true, workerAge = 1, siteRoutes = false, failedWorker = false, builtin = false} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const state = {
    builtin,
    mail: [
      mailItem(1, "unknown", "account.password_reset", {resendable:true, outcome_code:"smtp_ack_lost", locale:"uk", template:"account.password_reset.site-v3"}),
      mailItem(2, "accepted", "form.submit", {outcome_code:"smtp_250"}),
      mailItem(3, "failed", "account.password_changed", {outcome_code:"smtp_550", attempts:5, locale:"pl"}),
      mailItem(4, "queued", "form.submit", {locale:"uk"}),
      mailItem(5, "unknown", "mail.test", {resendable:false, retain_until:minutesAgo(1), outcome_code:"smtp_ack_lost", template:"mail.test"}),
    ],
    decisions: {},
    saved: {},
    patterns: {version:0, preferences:[]},
    tests: {},
    reconciles: [],
    staleOnce: new Set([id(5)]),
    routes: {version:1, document:{version:1, default:"primary", connections:{primary:{address:"smtp.example.org:587"}}}},
    reloadStale: false,
  };
  const calls = [];
  const context = await browser.newContext({locale:"en-US", viewport});
  if (language) await context.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
  const detail = item => ({...item, history:item.state === "queued" ? [] : [{number:1, started_at:item.created_at, finished_at:item.created_at,
    outcome:item.state === "accepted" ? "accepted" : item.state, outcome_code:item.outcome_code, connection_key:"primary"}], decisions:state.decisions[item.mail_id] ?? [],
    ...(item.mail_id === id(2) ? {postmark_events:[{attempt:1,kind:"delivery",occurred_at:item.created_at},{attempt:1,kind:"bounce",occurred_at:item.created_at},{attempt:1,kind:"complaint",occurred_at:item.created_at}]} : {})});
  const view = (notification, locale) => {
    const saved = state.saved[`${notification}/${locale}`];
    const own = builtIn[notification][locale];
    const fallback = own ?? builtIn[notification].en;
    const base = {notification, locale, variables:variables[notification], default:fallback, default_locale:own ? locale : "en"};
    return saved ? {...base, source:"site", subject:saved.subject, body:saved.body, version:saved.version, updated_at:saved.updated_at}
      : {...base, source:own ? "built-in" : "fallback", subject:fallback.subject, body:fallback.body, version:0};
  };
  const problems = (notification, text) => {
    const found = [];
    if (!text.subject.trim()) found.push({field:"subject", code:"required"});
    for (const [, name] of `${text.subject} ${text.body}`.matchAll(/\{\{\s*([^{}]*?)\s*\}\}/g)) {
      if (!variables[notification].some(variable => variable.name === name)) found.push({field:"body", code:"unknown-variable", variable:name});
    }
    if (notification === "account.password_reset" && !text.body.includes("{{reset_link}}")) found.push({field:"body", code:"missing-variable", variable:"reset_link"});
    return found;
  };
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
    if (path.startsWith("/api/")) calls.push({method, path, query:Object.fromEntries(url.searchParams), body:method === "GET" ? undefined : request.postDataJSON?.()});
    if (path === "/api/v1/session") return reply({username:operate ? "operator" : "editor", role:operate ? "admin" : "editor",
      capabilities:["content", "publish", ...(operate ? ["settings"] : [])], public_origin:"https://public.example", user_id:id(900)});
    if (path === "/api/v1/types") return reply({items:[{type_id:id(90), key:"post", label:"Post"}]});
    if (path === "/api/v1/session/preferences/mail-patterns") {
      if (method === "PUT") {
        if (request.headers()["if-match"] !== '"' + state.patterns.version + '"') return reply({status:412}, 412);
        state.patterns = {version:state.patterns.version + 1, preferences:request.postDataJSON()};
      }
      return reply(state.patterns);
    }
    if (path === "/api/v1/mail/health") {
      const counts = {queued:0, leased:0, accepted:0, failed:0, unknown:0};
      for (const item of state.mail) counts[item.state]++;
      return reply({checked_at:new Date().toISOString(), since:minutesAgo(7 * 1440), counts, oldest_due_at:minutesAgo(4), test_sender:true,
        connections:[{key:"transactional", outcomes:{accepted:41, transient:3, unknown:1}, last_attempt_at:minutesAgo(6), last_outcome:"accepted", last_code:"smtp_250"},
          {key:"retired", outcomes:{failed:1}, last_attempt_at:minutesAgo(3000), last_outcome:"failed", last_code:"smtp_535"}],
        workers:[{worker_id:id(800), started_at:minutesAgo(240), reported_at:minutesAgo(workerAge), transport:state.builtin ? {configuration:"site",sender_routes:0,recovery_key:true,failure_alerts:false,builtin_fallback:true,builtin_fallback_active:true,default:"built-in-direct",connections:[{key:"built-in-direct",transport:"direct",security:"starttls",authentication:false}]} : {configuration:siteRoutes ? "site" : "routes", generation:state.routes.version, default:"transactional", fallback:"backup",
          sender_routes:1, recovery_key:true, failure_alerts:false, connections:[
            {key:"backup", transport:"smtp", address:"standby.example.org:465", security:"implicit", authentication:true, fallback:""},
            {key:"postmark", transport:"postmark", security:"https", authentication:true, from_address:"notices@example.org", message_stream:"outbound"},
            {key:"transactional", transport:"smtp", address:"smtp.example.org:587", security:"starttls", authentication:true, fallback:"backup"}]}},
          ...(failedWorker ? [{worker_id:id(801), started_at:minutesAgo(240), reported_at:minutesAgo(1), transport:{configuration:"site", attempted_generation:7,
            problem:"credential unavailable", sender_routes:0, recovery_key:false, failure_alerts:false, connections:[]}}] : [])]});
    }
    if (path === "/api/v1/mail/routes" && method === "GET") return reply(state.routes);
    if (path === "/api/v1/mail/routes" && method === "PUT") {
      const body = request.postDataJSON();
      if (body.expected_version !== state.routes.version) return reply({status:409, type:"urn:pressprout:problem:stale", title:"Routes changed."}, 409);
      state.routes = {version:state.routes.version + 1, document:body.document};
      return reply(state.routes);
    }
    if (path === "/api/v1/mail/routes/reload" && method === "POST") {
      if (state.reloadStale || request.postDataJSON().expected_version !== state.routes.version) {
        return reply({type:"urn:pressprout:problem:stale", status:409, title:"Routes changed."}, 409);
      }
      state.routes.version++;
      return reply(state.routes);
    }
    if (path === "/api/v1/mail" && method === "GET") {
      const q = (url.searchParams.get("q") ?? "").toLowerCase(), stateFilter = url.searchParams.get("state"), action = url.searchParams.get("action");
      const after = url.searchParams.get("after");
      let items = state.mail.filter(item => (!stateFilter || item.state === stateFilter) && (!action || item.action === action) &&
        (!q || item.mail_id === q || item.outcome_code === q)).sort((a, b) => a.mail_id < b.mail_id ? 1 : -1);
      if (after) items = items.filter(item => item.mail_id < after);
      const page = items.slice(0, 3);
      return reply({items:page, ...(items.length > 3 ? {next:page.at(-1).mail_id} : {})});
    }
    if (path === "/api/v1/mail/test" && method === "POST") {
      const queued = mailItem(50, "queued", "mail.test", {template:"mail.test", created_at:new Date().toISOString()});
      state.mail.push(queued);
      state.tests[queued.mail_id] = 0;
      return reply(queued, 202);
    }
    const mail = path.match(/^\/api\/v1\/mail\/([0-9a-f-]{36})(\/reconcile)?$/);
    if (mail) {
      const item = state.mail.find(entry => entry.mail_id === mail[1]);
      if (!item) return reply({type:"urn:pressprout:problem:not-found", status:404, title:"The resource was not found."}, 404);
      if (mail[2]) {
        const body = request.postDataJSON();
        state.reconciles.push(body);
        if (state.staleOnce.delete(item.mail_id)) {
          item.state = "failed";
          return reply({type:"urn:pressprout:problem:conflict", status:409, title:"The requested change conflicts with the current state."}, 409);
        }
        item.state = body.outcome === "resend" ? "queued" : body.outcome;
        state.decisions[item.mail_id] = [...state.decisions[item.mail_id] ?? [], {decision_id:id(700), attempt:body.expected_attempt, resolution:body.outcome,
          decided_at:new Date().toISOString(), actor_id:id(900)}];
        return reply(item);
      }
      if (item.mail_id in state.tests && ++state.tests[item.mail_id] >= 2) item.state = "accepted";
      return reply(item.mail_id in state.tests && item.state === "accepted"
        ? {...detail(item), history:[{number:1, started_at:item.created_at, finished_at:item.created_at, outcome:"accepted", outcome_code:"smtp_250", connection_key:"transactional"}]}
        : detail(item));
    }
    if (path === "/api/v1/mail/templates") {
      const after = url.searchParams.get("after") ?? "";
      const rows = Object.entries(state.saved).sort(([a], [b]) => a.localeCompare(b))
        .filter(([key]) => key.replace("/", ":").localeCompare(after) > 0);
      const saved = rows.slice(0, 1);
      return reply({locales:["en", "pl", "uk", ...saved.map(([key]) => key.split("/")[1])].filter((v, i, all) => all.indexOf(v) === i).sort(),
        next:rows.length > 1 ? rows[0][0].replace("/", ":") : undefined,
        notifications:Object.keys(builtIn).map(key => ({key, variables:variables[key], built_in_locales:Object.keys(builtIn[key]).sort(),
          saved:saved.filter(([name]) => name.startsWith(key + "/")).map(([name, saved]) => ({notification:key, locale:name.split("/")[1], subject:saved.subject, body:"", version:saved.version, updated_at:saved.updated_at}))}))});
    }
    const template = path.match(/^\/api\/v1\/mail\/templates\/([a-z_.]+)\/([A-Za-z-]+)(\/preview|\/test)?$/);
    if (template) {
      const [, notification, locale, action] = template;
      if (!builtIn[notification]) return reply({type:"urn:pressprout:problem:not-found", status:404, title:"No such notification or language."}, 404);
      const key = `${notification}/${locale}`;
      if (action === "/preview") {
        const body = request.postDataJSON();
        const fill = text => text.replace(/\{\{\s*([a-z_]+)\s*\}\}/g, (_, name) => variables[notification].find(variable => variable.name === name)?.sample ?? "");
        const text = fill(body.body.replace(/\r\n/g, "\n"));
        if (text.startsWith("<!-- pressprout:mjml -->")) {
          const link = variables["account.password_reset"][0].sample;
          const columns = [...text.matchAll(/<mj-column width="(\d+)%"/g)].map(([, width]) =>
            `<div class="mj-column-per-${width} mj-outlook-group-fix" style="display:inline-block;width:100%;vertical-align:top">${width}%</div>`).join("");
          return reply({subject:fill(body.subject), text:"Reset now (" + link + ")", problems:problems(notification, body),
            html:`<html lang="en"><body><table style="width:100%"><tbody><tr><td><div>${columns}</div><a href="${link}" style="background-color:#276b43;color:#ffffff">Reset now</a></td></tr></tbody></table></body></html>`});
        }
        return reply({subject:fill(body.subject), text, problems:problems(notification, body),
          html:`<!DOCTYPE html><html lang="${locale}"><body><p>${escapeHTML(text).replace(/\n\n/g, "</p><p>").replace(/(https:\/\/[^\s<]+)/g, '<a href="$1">$1</a>')}</p></body></html>`});
      }
      if (action === "/test") {
        const body = request.postDataJSON();
        const found = problems(notification, body);
        if (found.length) return reply({type:"urn:pressprout:problem:template", status:422, title:"The template cannot be used.", problems:found}, 422);
        const queued = mailItem(60 + Object.keys(state.tests).length, "queued", "mail.test", {template:`${notification}.test`, locale, created_at:new Date().toISOString()});
        state.mail.push(queued);
        state.tests[queued.mail_id] = 0;
        return reply(queued, 202);
      }
      if (method === "GET") return reply(view(notification, locale));
      if (method === "PUT") {
        const body = request.postDataJSON();
        const found = problems(notification, body);
        if (found.length) return reply({type:"urn:pressprout:problem:template", status:422, title:"The template cannot be used.", problems:found}, 422);
        if ((state.saved[key]?.version ?? 0) !== body.expected_version) return reply({type:"urn:pressprout:problem:conflict", status:409, title:"conflict"}, 409);
        state.saved[key] = {subject:body.subject, body:body.body, version:body.expected_version + 1, updated_at:new Date().toISOString()};
        return reply(view(notification, locale));
      }
      if (method === "DELETE") {
        if (String(state.saved[key]?.version) !== url.searchParams.get("expected_version")) return reply({type:"urn:pressprout:problem:conflict", status:409, title:"conflict"}, 409);
        delete state.saved[key];
        return reply(view(notification, locale));
      }
    }
    return reply({items:[]});
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", error => errors.push(error));
  return {page, state, calls, context, errors};
}

const overflows = page => page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
const launch = () => chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});

test("Mail log filters by state, notification and search, opens details and resolves unknown deliveries", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Mail");
    await page.waitForURL(/\/admin\/tools\/mail$/);
    await page.getByRole("heading", {name:"Mail", exact:true}).waitFor();
    const tabs = page.getByRole("navigation", {name:"Mail sections", exact:true});
    assert.equal(await tabs.getByRole("link", {name:"Log", exact:true}).getAttribute("aria-current"), "page");
    const table = page.getByRole("table", {name:"Mail messages", exact:true});
    await table.getByRole("link", {name:"Test message", exact:true}).waitFor();
    const views = page.getByRole("list", {name:"Filter by delivery state", exact:true});
    await views.getByRole("link", {name:/All\s*\(5\)/}).waitFor();
    assert.equal(await table.locator("tbody tr").count(), 3);
    await page.getByRole("button", {name:"Next page", exact:true}).first().click();
    await table.getByRole("link", {name:"Password reset link", exact:true}).waitFor();
    await table.getByRole("link", {name:"Password changed", exact:true}).waitFor({state:"detached"});
    assert.equal(calls.filter(call => call.path === "/api/v1/mail").at(-1).query.after, id(3));
    await auditExpandedLayout(page, "Mail log");

    await views.getByRole("link", {name:/Unknown\s*\(2\)/}).click();
    await page.waitForURL(/state=unknown/);
    await table.getByRole("link", {name:"Test message", exact:true}).waitFor();
    assert.equal(await table.locator("tbody tr").count(), 2);
    assert.equal(calls.filter(call => call.path === "/api/v1/mail").at(-1).query.state, "unknown");

    await page.getByLabel("Notification", {exact:true}).selectOption("account.password_reset");
    await page.getByRole("button", {name:"Filter", exact:true}).click();
    await page.waitForURL(/action=account.password_reset/);
    await table.getByRole("link", {name:"Test message", exact:true}).waitFor({state:"detached"});
    await table.getByRole("link", {name:"Password reset link", exact:true}).waitFor();
    assert.equal(await table.locator("tbody tr").count(), 1);

    await page.goto(origin + "/admin/tools/mail");
    await page.getByLabel("Search by mail ID or outcome code", {exact:true}).fill("SMTP_550");
    await page.getByRole("button", {name:"Search mail", exact:true}).click();
    await page.waitForURL(/q=SMTP_550/);
    await table.getByRole("link", {name:"Password changed", exact:true}).waitFor();
    assert.equal(await table.locator("tbody tr").count(), 1);
    await page.getByLabel("Search by mail ID or outcome code", {exact:true}).fill("someone@example.org");
    await page.getByRole("button", {name:"Search mail", exact:true}).click();
    await page.getByText("No mail matches “someone@example.org”.", {exact:true}).waitFor();

    // Details and the reviewed decision; the page reloads the message before we read it.
    await page.goto(origin + "/admin/tools/mail?state=unknown");
    await table.getByRole("link", {name:"Password reset link", exact:true}).click();
    await page.waitForURL(new RegExp(`/admin/tools/mail/${id(1)}$`));
    await page.getByText("Site template, version 3", {exact:true}).waitFor();
    const attempts = page.getByRole("table", {name:"Delivery attempts", exact:true});
    await attempts.getByText("primary", {exact:true}).waitFor();
    const resend = page.getByRole("button", {name:"Queue resend", exact:true});
    for (const name of ["Mark accepted", "Mark failed"]) assert.ok(await page.getByRole("button", {name}).isEnabled());
    assert.equal(await resend.isDisabled(), true);
    await page.getByLabel("I accept that resending may deliver a duplicate.", {exact:true}).check();
    await resend.click();
    await page.getByRole("table", {name:"Operator decisions", exact:true}).getByText("Queued for resend", {exact:true}).waitFor();
    await page.getByText("Queued for resend.", {exact:true}).waitFor();
    assert.deepEqual(state.reconciles.at(-1), {outcome:"resend", expected_attempt:1, accept_duplicate:true});
    assert.equal(await page.getByRole("button", {name:"Mark failed", exact:true}).count(), 0);
    await auditExpandedLayout(page, "Mail details after a decision");

    await page.goto(origin + `/admin/tools/mail/${id(5)}`);
    await page.getByText("The message content has expired and cannot be resent.").waitFor();
    assert.equal(await resend.count(), 0);
    assert.equal(await page.getByLabel("I accept that resending may deliver a duplicate.").count(), 0);
    assert.ok(await page.getByRole("button", {name:"Mark accepted"}).isEnabled());
    await page.getByRole("button", {name:"Mark failed", exact:true}).click();
    await page.getByText("Mail status changed. Review the latest status before taking another action.", {exact:true}).waitFor();
    await page.getByText("This message can no longer be sent again", {exact:false}).waitFor();
    await page.goto(origin + "/admin/tools/mail/" + id(99));
    await page.getByText("This message is not in the log.", {exact:false}).waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Mail log keeps its notification filter inside a phone screen in English and Spanish", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    for (const language of ["en", "es"]) {
      const {page, context, errors} = await openDesk(browser, {language, viewport:{width:390, height:844}});
      await page.goto(origin + "/admin/tools/mail");
      const filter = page.locator(`html[lang="${language}"] .ps-mail-filter select`).first();
      await filter.waitFor();
      const box = await filter.boundingBox();
      assert.ok(box.x >= 0 && box.x + box.width <= 390, `${language}: ${JSON.stringify(box)}`);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390, language);
      assert.deepEqual(errors, []);
      await context.close();
    }
  } finally { await browser.close(); }
});

test("Template editor previews, refuses unsafe text, saves, sends a test and resets", {timeout:120_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    state.saved["form.submit/en"] = {subject:"First", body:"Form", version:1, updated_at:minutesAgo(2)};
    state.saved["form.submit/uk"] = {subject:"Друга", body:"Форма", version:1, updated_at:minutesAgo(1)};
    await page.goto(origin + "/admin/tools/mail/templates");
    const list = page.getByRole("table", {name:"Notifications", exact:true});
    await list.getByRole("link", {name:"Password reset link", exact:true}).waitFor();
    assert.equal(await list.locator("tbody tr").count(), 3);
    await page.locator("#ps-mail-template-lang").selectOption({label:"All languages"});
    await list.locator("tbody tr").nth(2).getByRole("link", {name:/Ukrainian\s*Customized/}).waitFor();
    assert.ok(calls.some(call => call.path === "/api/v1/mail/templates" && call.query.after === "form.submit:en"));
    await list.locator("tbody tr").nth(2).getByRole("link", {name:/Polish\s*Not translated/}).waitFor();
    await auditExpandedLayout(page, "Mail templates list");
    await list.getByRole("link", {name:"Password reset link", exact:true}).click();
    await page.waitForURL(/templates\?notification=account\.password_reset&locale=en$/);
    await page.getByRole("heading", {name:"Password reset link", exact:true}).waitFor();
    const subject = page.getByLabel("Subject", {exact:true}), body = page.getByLabel("Message", {exact:true});
    assert.equal(await subject.inputValue(), "Reset your Pressprout password");
    await page.getByText("Built-in text", {exact:true}).waitFor();
    const preview = page.getByRole("document", {name:"HTML preview", exact:true});
    await preview.getByRole("link", {name:"https://desk.example.org/admin/#reset-password=sample-link-for-preview", exact:true}).waitFor();

    // A link in the subject is refused before saving, a missing link by the server.
    await body.fill("Hello <b>friend</b>\n\nNo link here {{password}}");
    await page.getByText("The message must contain {{reset_link}}.", {exact:true}).waitFor();
    await page.getByText("{{password}} is not a variable of this notification.", {exact:true}).waitFor();
    assert.equal(await body.getAttribute("aria-invalid"), "true");
    await page.getByRole("button", {name:"Save template", exact:true}).click();
    await page.getByText("The template cannot be saved. Correct the marked problems.", {exact:true}).waitFor();
    assert.equal(state.saved["account.password_reset/en"], undefined);

    await body.fill("Hello <b>friend</b>\n\nOpen ");
    await body.press("End");
    await page.getByRole("button", {name:"Insert {{reset_link}}", exact:true}).click();
    await page.getByRole("button", {name:"Insert {{expires_minutes}}", exact:true}).click();
    assert.equal(await body.inputValue(), "Hello <b>friend</b>\n\nOpen {{reset_link}}{{expires_minutes}}");
    await page.getByText("The message must contain {{reset_link}}.", {exact:true}).waitFor({state:"detached"});
    // The HTML part shows the markup as text; nothing from the draft becomes an element.
    await preview.getByText("Hello <b>friend</b>", {exact:true}).waitFor();
    assert.equal(await preview.locator("b").count(), 0);
    await page.getByRole("button", {name:"Plain text", exact:true}).click();
    await page.locator(".ps-mail-preview-text").getByText("Hello <b>friend</b>", {exact:false}).waitFor();
    await subject.fill("Reset at Garden Commons");
    await page.getByRole("button", {name:"Save template", exact:true}).click();
    await page.getByText("Customized, version 1", {exact:true}).waitFor();
    await page.getByText("Template saved. New messages use it right away.", {exact:true}).waitFor();
    assert.equal(state.saved["account.password_reset/en"].subject, "Reset at Garden Commons");
    assert.equal(await page.getByRole("button", {name:"Save template", exact:true}).isDisabled(), true);
    await auditExpandedLayout(page, "Mail template editor");

    // The test follows the queue until the relay answers.
    await page.getByRole("button", {name:"Send test", exact:true}).click();
    await page.getByText("Accepted by transactional.", {exact:true}).waitFor({timeout:15_000});
    const sent = calls.find(call => call.path === "/api/v1/mail/templates/account.password_reset/en/test");
    assert.deepEqual(sent.body, {subject:"Reset at Garden Commons", body:"Hello <b>friend</b>\n\nOpen {{reset_link}}{{expires_minutes}}"});
    assert.match(await page.getByRole("link", {name:"View in log", exact:true}).getAttribute("href"), /\/admin\/tools\/mail\/019ac000-/);

    await page.getByRole("button", {name:"Reset to built-in default", exact:true}).click();
    await page.getByRole("button", {name:"Reset", exact:true}).click();
    await page.getByText("Built-in text", {exact:true}).waitFor();
    await page.getByText("The built-in text applies again.", {exact:true}).waitFor();
    assert.equal(await subject.inputValue(), "Reset your Pressprout password");
    assert.equal(state.saved["account.password_reset/en"], undefined);

    // Languages: tabs and another language by code.
    await page.getByRole("navigation", {name:"Template language", exact:true}).getByRole("link", {name:"Ukrainian", exact:true}).click();
    await page.waitForURL(/locale=uk$/);
    await page.getByLabel("Subject", {exact:true}).and(page.locator('[lang="uk"]')).waitFor();
    assert.equal(await subject.inputValue(), "Відновлення пароля Pressprout");
    await page.getByLabel("Another language", {exact:true}).fill("de-at");
    await page.getByRole("button", {name:"Open language", exact:true}).click();
    await page.waitForURL(/locale=de-AT$/);
    await page.getByText("No text in this language yet; English is used.", {exact:true}).waitFor();
    await page.goto(origin + "/admin/tools/mail/templates?notification=account.unknown&locale=en");
    await page.getByText("This notification or language does not exist.", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("MJML designer preserves variables and source through drag, preview, save, reload and test", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, calls, errors} = await openDesk(browser);
    const button = name => page.getByRole("button", {name, exact:true});
    const canvas = page.locator(".ps-mail-sheet");
    const input = index => canvas.locator("[data-block]").nth(index).locator("textarea");
    await page.goto(origin + "/admin/tools/mail/templates?notification=account.password_reset&locale=en");
    await button("Design with MJML").click();
    await canvas.waitFor();
    assert.equal(await input(0).inputValue(), "Open this link within 30 minutes.");
    await input(1).fill("Reset now");
    assert.equal(await page.getByLabel("Button link").inputValue(), "{{reset_link}}");
    await input(0).fill("Hello <b> & wait ");
    await input(0).press("End");
    await button("Insert {{expires_minutes}}").click();
    assert.equal(await input(0).inputValue(), "Hello <b> & wait {{expires_minutes}}");
    await button("Heading").click();
    await input(3).fill("Garden Commons");
    await button("Move block 4 up").click();
    assert.equal(await input(2).inputValue(), "Garden Commons");
    await canvas.locator(".ps-mail-grip").nth(2).dragTo(input(0), {targetPosition:{x:5, y:2}});
    assert.equal(await input(0).inputValue(), "Garden Commons");
    await button("Divider").click();
    await button("Duplicate").click();
    await button("Remove block").click();
    await button("MJML").click();
    const source = page.getByRole("textbox", {name:"MJML"});
    const markup = await source.inputValue();
    assert.match(markup, /Hello &lt;b&gt; &amp; wait \{\{expires_minutes\}\}/);
    assert.match(markup, /href="\{\{reset_link\}\}"/);
    assert.equal(markup.match(/mj-divider/g).length, 1);
    await source.fill(markup.replace("Garden Commons", "<script>bad()</script>"));
    assert.equal(await button("Visual editor").isDisabled(), true);
    await source.fill(markup.replace("Garden Commons", "The garden"));
    await button("Visual editor").click();
    assert.equal(await input(0).inputValue(), "The garden");
    await button("Phone preview").click();
    const preview = page.getByRole("document", {name:"HTML preview"});
    const link = preview.getByRole("link", {name:"Reset now"});
    await link.waitFor();
    assert.equal(await link.evaluate(node => getComputedStyle(node).backgroundColor), "rgb(39, 107, 67)");
    assert.ok((await preview.boundingBox()).width <= 375);
    await button("Save template").click();
    await page.getByText("Customized, version 1", {exact:true}).waitFor();
    const saved = state.saved["account.password_reset/en"].body;
    assert.ok(saved.startsWith("<!-- pressprout:mjml -->\n<mjml>"));
    assert.ok(!saved.includes("sample-link-for-preview"));
    await page.reload();
    await canvas.waitFor();
    assert.equal(await input(2).inputValue(), "Reset now");
    await button("Send test").click();
    await page.getByText("Accepted by transactional.", {exact:true}).waitFor({timeout:15_000});
    assert.equal(calls.find(call => call.path.endsWith("/en/test")).body.body, saved);
    await auditExpandedLayout(page, "Mail designer");
    await page.setViewportSize({width:360, height:800});
    assert.equal(await overflows(page), false);
    await button("Convert to plain text").click();
    await button("Convert to plain text").click();
    const text = await page.getByLabel("Message", {exact:true}).inputValue();
    assert.ok(text.includes("Reset now\n{{reset_link}}") && !text.includes("<mj-"));
    await button("Discard changes").click();
    await canvas.waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Multi-column mail patterns survive reload, move across templates and insert independent copies", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {viewport:{width:1440, height:1000}});
    page.setDefaultTimeout(7000);
    const button = name => page.getByRole("button", {name, exact:true});
    const section = index => page.locator(`[data-section="${index}"]`);
    const column = (s, c) => section(s).locator(`[data-column="${c}"]`);
    // Keep both drag endpoints visible so Playwright never scrolls mid-gesture.
    const centerCanvas = () => page.locator(".ps-mail-sheet").evaluate(node => node.scrollIntoView({block:"center", behavior:"instant"}));
    const savePattern = async (kind, name) => {
      await button(kind).click();
      await page.getByLabel("Pattern name").fill(name);
      await button("Save").click();
      await button(name).waitFor();
    };
    const route = origin + "/admin/tools/mail/templates?notification=";
    await page.goto(route + "account.password_reset&locale=en");
    await button("Design with MJML").click();
    await button("Add section · 33 / 67").click();
    await page.getByRole("slider", {name:"Column 1"}).press("ArrowRight");
    await page.getByText("34% / 66%", {exact:true}).waitFor();
    await centerCanvas();
    await button("Heading").dragTo(column(1, 0).locator(".ps-mail-empty"));
    await column(1, 0).locator("textarea").fill("Contact");
    await savePattern("Save block", "Heading style");
    await centerCanvas();
    await column(0, 0).locator(".ps-mail-grip").last().dragTo(column(1, 1).locator(".ps-mail-empty"));
    assert.equal(await column(1, 1).locator("textarea").inputValue(), "Ignore this email otherwise.");
    await button("Undo").click();
    assert.equal(await column(1, 1).locator("textarea").count(), 0);
    await button("Redo").click();
    await column(1, 1).locator("textarea").fill("Get in touch");
    await button("Section 2").click();
    await savePattern("Save section", "Two-column footer");
    assert.ok(state.patterns.preferences[0].source.startsWith("<mj-text"));
    assert.ok(state.patterns.preferences[1].source.includes('width="34%"'));
    await button("100").click();
    assert.equal(await section(1).locator("[data-column]").count(), 1);
    assert.deepEqual(await section(1).locator("textarea").evaluateAll(nodes => nodes.map(n => n.value)), ["Contact", "Get in touch"]);
    await button("Undo").click();
    await button("Mobile layout").click();
    assert.ok((await column(1, 0).boundingBox()).y < (await column(1, 1).boundingBox()).y);
    await button("Mobile layout").click();
    assert.equal((await column(1, 0).boundingBox()).y, (await column(1, 1).boundingBox()).y);
    const preview = page.locator(".ps-mail-preview-column");
    await preview.first().waitFor();
    const left = await preview.first().boundingBox(), right = await preview.last().boundingBox();
    assert.equal(left.y, right.y);
    assert.ok(Math.abs(left.width / right.width - 34 / 66) < .02);
    await button("Phone preview").click();
    assert.ok((await preview.first().boundingBox()).y < (await preview.last().boundingBox()).y);
    await button("Save template").click();
    await page.getByText("Customized, version 1", {exact:true}).waitFor();
    await page.reload();
    assert.equal(await column(1, 1).locator("textarea").inputValue(), "Get in touch");
    await page.goto(route + "account.password_changed&locale=en");
    await button("Design with MJML").click();
    await button("Two-column footer").click();
    await column(1, 0).locator("textarea").fill("New title");
    await button("Heading style").click();
    assert.equal(await column(1, 0).locator("textarea").last().inputValue(), "Contact");
    await page.getByRole("combobox", {name:"Move block"}).selectOption("1-1");
    assert.equal(await column(1, 1).locator("textarea").last().inputValue(), "Contact");
    await button("Two-column footer").click();
    assert.equal(await column(2, 0).locator("textarea").inputValue(), "Contact");
    await centerCanvas();
    await button("Section 3").dragTo(section(0), {targetPosition:{x:40,y:5}});
    assert.equal(await column(0, 0).locator("textarea").inputValue(), "Contact");
    await button("Pattern options: Heading style").click();
    await button("Delete").click();
    await button("Delete").click();
    await button("Heading style").waitFor({state:"hidden"});
    assert.equal(await column(2, 1).locator("textarea").last().inputValue(), "Contact");
    state.patterns.version++;
    await button("Save section").click();
    await page.getByLabel("Pattern name").fill("Another");
    await button("Save").click();
    await page.getByText("Your patterns changed elsewhere. Refresh and try again.").waitFor();
    await button("Refresh patterns").click();
    await button("Save").click();
    await button("Another").waitFor();
    await button("Section 3").click();
    await button("Add section · 25 / 25 / 25 / 25").click();
    await column(3, 3).locator(".ps-mail-empty").click();
    await button("Text").click();
    await column(3, 3).locator("textarea").fill("Last column");
    await button("Section 4").click();
    await button("Duplicate").click();
    assert.equal(await column(4, 3).locator("textarea").inputValue(), "Last column");
    await page.setViewportSize({width:360,height:820});
    assert.equal(await overflows(page), false);
    await button("MJML").click();
    const source = page.getByRole("textbox", {name:"MJML"});
    const original = await source.inputValue();
    await source.fill(original.replace('width="34%"', 'width="55%"'));
    assert.equal(await button("Visual editor").isDisabled(), true);
    await source.press("Control+z");
    assert.equal(await source.inputValue(), original);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Transport shows the worker's redacted configuration, health and a test message", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByText("Routes file with 3 connections and 1 sender routes", {exact:true}).waitFor();
    await page.getByText("Reporting", {exact:true}).waitFor();
    await page.getByText("2 messages have an unknown outcome and wait for your review.", {exact:false}).waitFor();
    assert.match(await page.getByRole("link", {name:"Review unknown mail", exact:true}).getAttribute("href"), /\/admin\/tools\/mail\?state=unknown$/);
    const connections = page.getByRole("table", {name:"Connections", exact:true});
    assert.equal(await connections.locator("tbody tr").count(), 4);
    await connections.getByText("smtp.example.org:587", {exact:true}).waitFor();
    await connections.getByText("41 sent · 3 retried · 1 unknown", {exact:true}).waitFor();
    await connections.getByText("Not in the reported configuration", {exact:true}).waitFor();
    const text = await page.locator("main").innerText();
    assert.doesNotMatch(text, /password_file|token_file|route-secret/i);
    await auditExpandedLayout(page, "Mail transport");
    await page.getByRole("button", {name:"Send test message", exact:true}).click();
    await page.getByText("Accepted by transactional.", {exact:true}).waitFor({timeout:15_000});
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Site routes reload credentials with version checks and RTL layout", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, calls, errors} = await openDesk(browser, {siteRoutes:true, failedWorker:true});
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByText("The worker could not load version 7: credential unavailable", {exact:false}).first().waitFor();
    assert.match(await page.locator("li").filter({hasText:id(800)}).innerText(), /Version 1/);
    await page.getByRole("button", {name:"Reload credentials", exact:true}).click();
    await page.getByText("Workers using site routes will reload their credentials.", {exact:true}).waitFor();
    assert.deepEqual(calls.find(call => call.path === "/api/v1/mail/routes/reload").body, {expected_version:1});
    assert.equal(state.routes.version, 2);
    state.reloadStale = true;
    await page.getByRole("button", {name:"Reload credentials", exact:true}).click();
    await page.getByText("Someone else changed the mail routes. Reload them; your changes are kept until you do.", {exact:false}).waitFor();
    assert.deepEqual(errors, []);
    const rtl = await openDesk(browser, {siteRoutes:true, language:"ar", viewport:{width:390, height:844}});
    await rtl.page.goto(origin + "/admin/tools/mail/transport");
    await rtl.page.getByRole("button", {name:"إعادة تحميل بيانات الاعتماد", exact:true}).waitFor();
    assert.equal(await overflows(rtl.page), false);
    assert.deepEqual(rtl.errors, []);
  } finally { await browser.close(); }
});

test("A stopped worker, Ukrainian, phone width and an editor without the operator grant", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const stopped = await openDesk(browser, {workerAge:30});
    await stopped.page.goto(origin + "/admin/tools/mail/transport");
    await stopped.page.getByText("Not reporting", {exact:true}).first().waitFor();
    await stopped.context.close();

    const ukrainian = await openDesk(browser, {language:"uk", viewport:{width:390, height:844}});
    await ukrainian.page.goto(origin + "/admin/tools/mail");
    await ukrainian.page.getByRole("heading", {name:"Пошта", exact:true}).waitFor();
    await ukrainian.page.getByRole("navigation", {name:"Розділи пошти", exact:true}).getByRole("link", {name:"Шаблони", exact:true}).click();
    await ukrainian.page.getByRole("table", {name:"Сповіщення", exact:true}).getByRole("link", {name:"Посилання для відновлення пароля", exact:true}).waitFor();
    assert.equal(await overflows(ukrainian.page), false);
    await ukrainian.page.goto(origin + "/admin/tools/mail/templates?notification=form.submit&locale=uk");
    await ukrainian.page.getByText("Тексту цією мовою ще немає; використовується мова: Англійська.", {exact:true}).waitFor();
    assert.equal(await overflows(ukrainian.page), false);
    await ukrainian.page.goto(origin + "/admin/tools/mail/transport");
    await ukrainian.page.getByText("Звітує", {exact:true}).waitFor();
    assert.equal(await overflows(ukrainian.page), false);
    assert.deepEqual(ukrainian.errors, []);
    await ukrainian.context.close();

    const editor = await openDesk(browser, {operate:false});
    await editor.page.goto(origin + "/admin/");
    await editor.page.locator("nav.rc-admin-menu").waitFor();
    assert.equal(await menuEntry(editor.page, "Mail").count(), 0);
    await editor.page.goto(origin + "/admin/tools/mail/transport");
    await editor.page.getByRole("heading", {name:"Mail", exact:true}).waitFor({state:"detached", timeout:3000}).catch(() => undefined);
    assert.equal(editor.calls.some(call => call.path.startsWith("/api/v1/mail")), false);
  } finally { await browser.close(); }
});

test("Postmark facts remain distinct from accepted delivery", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, errors} = await openDesk(browser);
    await page.goto(origin + `/admin/tools/mail/${id(2)}`);
    await page.getByText("Receiving server accepted the message").waitFor();
    await page.getByText("Bounce reported").waitFor();
    await page.getByText("Spam complaint reported").waitFor();
    await page.getByText("Reports describe provider events and do not confirm inbox delivery.", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Mailgun route editor saves a regional connection", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {siteRoutes:true});
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByRole("button", {name:"Add connection", exact:true}).click();
    const form = page.getByRole("form", {name:"New connection"});
    await form.getByLabel("Name", {exact:true}).fill("mailgun");
    await form.getByRole("radio", {name:"Mailgun API"}).check();
    await form.getByLabel("Mailgun region").selectOption("eu");
    await form.getByLabel("Sending domain").fill("example.test");
    await form.getByPlaceholder("/run/secrets/mailgun-token").fill("/run/secrets/mailgun");
    await form.getByRole("button", {name:"Keep connection"}).click();
    await page.getByRole("button", {name:"Save routes", exact:true}).click();
    await page.getByText("Mail routes saved. Workers reload them within a few seconds.", {exact:true}).waitFor();
    assert.deepEqual(state.routes.document.connections.mailgun, {
      transport:"mailgun", region:"eu", domain:"example.test", token_file:"/run/secrets/mailgun",
    });
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});


test("SendGrid route editor saves a regional connection", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {siteRoutes:true});
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByRole("button", {name:"Add connection", exact:true}).click();
    const form = page.getByRole("form", {name:"New connection"});
    await form.getByLabel("Name", {exact:true}).fill("sendgrid");
    await form.getByRole("radio", {name:"SendGrid API"}).check();
    await form.getByLabel("SendGrid region").selectOption("eu");
    await form.getByPlaceholder("/run/secrets/sendgrid-token").fill("/run/secrets/sendgrid");
    await form.getByRole("button", {name:"Keep connection"}).click();
    await page.getByRole("button", {name:"Save routes", exact:true}).click();
    await page.getByText("Mail routes saved. Workers reload them within a few seconds.", {exact:true}).waitFor();
    assert.deepEqual(state.routes.document.connections.sendgrid, {
      transport:"sendgrid", region:"eu", token_file:"/run/secrets/sendgrid",
    });
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Managed mail files preserve the SMTP draft through health refresh and keep route version checks", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    for (const mode of ["new","rotate","concurrent"]) {
      const {page, state, errors, context} = await openDesk(browser, {siteRoutes:true});
      Object.assign(state.routes, {managed_secrets:true, secrets_dir:"/files"});
      if (mode !== "new") Object.assign(state.routes.document.connections.primary, {username:"mailer",password_file:"/files/backup-password"});
      await page.route(origin+"/api/v1/mail/secrets/backup-password", route => {
        const meta = {key:"backup-password", exists:true, path:"/files/backup-password"};
        if (mode !== "new") {
          if (mode === "concurrent") state.routes.version++;
          meta.base_version = state.routes.version++;
          meta.routes_version = state.routes.version;
        }
        return route.fulfill({json:meta});
      });
      await page.clock.install();
      await page.goto(origin + "/admin/tools/mail/transport");
      await page.getByRole("button", {name:"Add connection", exact:true}).click();
      const form = page.getByRole("form", {name:"New connection"});
      await form.getByLabel("Name", {exact:true}).fill("backup");
      await form.getByLabel("SMTP host and port").fill("backup.example.org:587");
      await form.getByLabel("Username").fill("mailer");
      await form.getByText("Paste the password or token to save it in a private file on the server, or set the path of an existing file.").waitFor();
      assert.equal(await form.getByText("Absolute path of the file that holds the password on each worker host.").count(), 0);
      await form.getByLabel("Password file", {exact:true}).fill("fixture");
      await form.getByRole("button", {name:"Save to file"}).click();
      await form.getByText("File path set").waitFor();
      await form.getByRole("button", {name:"Edit file path manually"}).click();
      assert.equal(await form.getByLabel("File path", {exact:true}).inputValue(), "/files/backup-password");
      if (mode !== "new") {
        const refreshed = page.waitForResponse(response => response.url().includes("/mail/health"));
        await page.clock.fastForward(20_000);
        await refreshed;
      }
      await form.getByRole("button", {name:"Keep connection"}).click();
      await page.getByRole("button", {name:"Save routes", exact:true}).click();
      if (mode === "concurrent") {
        await page.getByText(/Someone else changed the mail routes/).waitFor();
        assert.equal(state.routes.document.connections.backup, undefined);
      } else {
        await page.getByText(/Mail routes saved/).waitFor();
        assert.equal(state.routes.document.connections.backup.password_file, "/files/backup-password");
      }
      assert.deepEqual(errors, []);
      await context.close();
    }
  } finally { await browser.close(); }
});

test("The mail setup wizard and stored credentials follow the desk language", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {siteRoutes:true, language:"de"});
    Object.assign(state.routes, {managed_secrets:true, secrets_dir:"/files", secret_keys:["gmail-password"]});
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByRole("button", {name:"Einrichtungsassistent", exact:true}).click();
    await page.getByRole("button", {name:/^Eigener SMTP-Server/}).waitFor();
    await page.getByRole("button", {name:/^Mailgun.*Regionen US \/ EU \/ AU/}).waitFor();
    await page.getByRole("button", {name:/^Gmail.*SMTP · smtp\.gmail\.com:587 \(STARTTLS\)/}).click();
    await page.getByRole("heading", {name:"Gmail / Google Workspace einrichten"}).waitFor();
    await page.getByText(/^Aktivieren Sie die Bestätigung in zwei Schritten/).waitFor();
    const password = page.getByLabel("Google-App-Passwort", {exact:true});
    assert.equal(await password.getAttribute("placeholder"), "Einfügen, um den gespeicherten Wert zu ersetzen…");
    await page.getByLabel("Verbindungsname").fill("other");
    assert.equal(await password.getAttribute("placeholder"), "Einfügen, um in einer Serverdatei zu speichern…");
    await page.setViewportSize({width:390, height:844});
    assert.equal(await overflows(page), false, "long German labels fit a phone");
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Site mail reports distinguish removed routes from stale direct delivery", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    for (const stale of [false,true]) {
      const {page, state, errors} = await openDesk(browser, {siteRoutes:true, builtin:stale, workerAge:stale ? 12 : 1});
      state.routes = {version:0};
      await page.goto(origin + "/admin/tools/mail/transport");
      await page.getByText(stale ? "No recent worker is using the site's routes." : "No routes are saved.", {exact:false}).first().waitFor();
      await page.getByText(stale ? "Not reported" : "No mail transport", {exact:true}).first().waitFor();
      assert.equal(await page.getByText("Automatic delivery to recipient mail servers", {exact:true}).count(), 0);
      assert.deepEqual(errors, []);
    }
  } finally { await browser.close(); }
});

test("Built-in direct mail is clearly reported without local-server configuration", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {builtin:true});
    state.routes = {version:0};
    await page.goto(origin + "/admin/tools/mail/transport");
    await page.getByText("Automatic delivery to recipient mail servers", {exact:true}).first().waitFor();
    await page.getByText(/Not set Automatic delivery to recipient mail servers/).first().waitFor();
    const connections = page.getByRole("table", {name:"Connections", exact:true});
    await connections.getByText("Built-in direct delivery", {exact:true}).waitFor();
    await connections.getByText("STARTTLS", {exact:true}).waitFor();
    assert.doesNotMatch(await page.locator("main").innerText(), /127\.0\.0\.1:25|--mail-local-fallback/);
    await auditExpandedLayout(page, "Built-in mail");
    state.builtin = false;
    await page.getByRole("button", {name:"Refresh",exact:true}).click();
    await page.getByText("Routes file with 3 connections and 1 sender routes", {exact:true}).waitFor();
    assert.equal(await page.getByText("Automatic delivery to recipient mail servers", {exact:true}).count(), 0);
    assert.deepEqual(errors, []);
    const rtl = await openDesk(browser, {builtin:true,language:"ar",viewport:{width:390,height:844}});
    await rtl.page.goto(origin + "/admin/tools/mail/transport");
    await rtl.page.getByText("built-in-direct", {exact:true}).first().waitFor();
    assert.equal(await overflows(rtl.page), false);
    assert.deepEqual(rtl.errors, []);
  } finally { await browser.close(); }
});

test("Template conflicts keep the second tab's draft for comparison, reapplication or discard", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser);
    const other = await page.context().newPage();
    const key = "account.password_changed/en";
    const subject = tab => tab.getByLabel("Subject", {exact:true});
    const body = tab => tab.getByLabel("Message", {exact:true});
    const save = tab => tab.getByRole("button", {name:"Save template", exact:true});
    for (const tab of [page, other]) {
      await tab.goto(origin + "/admin/tools/mail/templates?notification=account.password_changed&locale=en");
      await subject(tab).fill(tab === page ? "First" : "Second");
      await body(tab).fill(tab === page ? "Saved body" : "Local body");
    }
    await save(page).click();
    await page.getByText("Customized, version 1").waitFor();
    await save(other).click();
    await other.getByText("First", {exact:true}).waitFor();
    await other.getByText("Saved body", {exact:true}).waitFor();
    assert.equal(await subject(other).inputValue(), "Second");
    assert.equal(await body(other).inputValue(), "Local body");
    assert.ok(await save(other).isDisabled());
    assert.equal(state.saved[key].version, 1);
    await body(other).fill("Saved body and local body");
    await other.getByRole("button", {name:"Reapply draft"}).click();
    await save(other).click();
    await other.getByText("Customized, version 2").waitFor();
    assert.equal(state.saved[key].subject, "Second");
    assert.equal(state.saved[key].body, "Saved body and local body");
    await subject(page).fill("Another edit");
    await save(page).click();
    await page.getByRole("button", {name:"Reapply draft"}).waitFor();
    await page.getByRole("button", {name:"Discard changes"}).click();
    assert.equal(await subject(page).inputValue(), "Second");
    assert.equal(await body(page).inputValue(), state.saved[key].body);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Sender routes block duplicate addresses before saving and preserve local-part case", {timeout:60_000}, async () => {
  const browser = await launch();
  try {
    const {page, state, errors} = await openDesk(browser, {siteRoutes:true});
    state.routes.document.connections.backup = {address:"backup.example.org:587"};
    const save = page.getByRole("button", {name:"Save routes", exact:true});
    for (const remove of [0, 1]) {
      state.routes.document.senders = {};
      await page.goto(origin + "/admin/tools/mail/transport");
      const add = page.getByRole("button", {name:"Add sender route"});
      await add.click();
      await page.getByLabel("Sender 1", {exact:true}).fill("Mail@example.org");
      await add.click();
      await page.getByLabel("Connection for sender 2", {exact:true}).selectOption("backup");
      const sender = page.getByLabel("Sender 2", {exact:true});
      const version = state.routes.version;
      for (const address of ["Mail@example.org", "Mail@EXAMPLE.org"]) {
        await sender.fill(address);
        await save.click();
        await page.getByText("Keep only one route for " + address + ".").waitFor();
        assert.equal(state.routes.version, version);
      }
      await sender.fill("mail@example.org");
      assert.equal(await page.getByText(/Keep only one route/).count(), 0);
      await sender.fill("Mail@example.org");
      await page.locator(".ps-mail-sender").nth(remove).getByRole("button", {name:"Remove"}).click();
      await save.click();
      await page.getByText("Mail routes saved. Workers reload them within a few seconds.").waitFor();
      assert.deepEqual(state.routes.document.senders, {"Mail@example.org":remove ? "primary" : "backup"});
    }
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
