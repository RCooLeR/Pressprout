import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// The Security section against a mocked API: Status with the Aegrail Gate mode switch, Traffic
// views, IP lists (own-network confirmation, removal), Rate limits (versioned save, conflict, Gate
// rates), Login security (lockouts, clearing, adoption), a server without Gate, an editor without
// the operator grant, phone width and Ukrainian.
const root = fileURLToPath(new URL("../", import.meta.url));
const bundle = build({entryPoints:[root + "src/main.tsx"], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
const stylesheet = build({absWorkingDir:root, entryPoints:["styles/desk.scss"], plugins:[deskSassPlugin()], bundle:true, write:false, external:["/admin/*"]});
const origin = "http://security.localhost";
const id = number => `019ac000-0000-7000-8000-${String(number).padStart(12, "0")}`;
const minutesAgo = minutes => new Date(Date.now() - minutes * 60_000).toISOString();
const siteID = id(1);

const protection = {rate_enabled:true, requests_per_minute:600, not_found_per_minute:30, crawler_requests_per_minute:120, crawler_not_found_per_minute:10,
  login_failures:5, reset_attempts:5, window_minutes:10, lockout_minutes:30, brute_force:true, wordpress_probes:true,
  allow_ips:[], block_ips:["192.0.2.0/24"], login_paths:["/api/v1/session"], reset_paths:["/api/v1/account-recovery/request"], ignore_404:["/favicon.ico"]};
const defaults = {window_minutes:15, account_attempts:10, source_attempts:40, reset_account_attempts:5, reset_source_attempts:30, reset_confirm_attempts:40, version:0};

async function openDesk(browser, {viewport = {width:1280, height:900}, language, operate = true, gate = true, liveGate = true} = {}) {
  const [{outputFiles}, {outputFiles:css}] = await Promise.all([bundle, stylesheet]);
  const state = {
    revision: {version:3, created_at:minutesAgo(90), operation:"apply", policy:{schema_version:2, mode:"detect-only", exceptions:[], paranoia_level:1, protection}},
    events: [
      {time:minutesAgo(2), site_id:siteID, route:"/wp-login.php", rule_id:1200006, action:"detected", request_id:"a1"},
      {time:minutesAgo(5), site_id:siteID, route:"Site page", rule_id:942100, action:"blocked", request_id:"a2"},
      {time:minutesAgo(9), site_id:siteID, route:"/api/…", rule_id:1200002, action:"blocked", request_id:"a3"},
    ],
    staleGate: false,
    traffic: [
      {time:minutesAgo(1), site_id:siteID, route:"Site page", method:"GET", ip:"192.0.2.7", class:"other", action:"allowed", status:200, request_id:"r1"},
      {time:minutesAgo(3), site_id:siteID, route:"/wp-login.php", method:"POST", ip:"203.0.113.50", class:"crawler", action:"blocked", status:403, rule_id:1200006, request_id:"r2"},
      {time:minutesAgo(4), site_id:siteID, route:"/api/…", method:"GET", ip:"198.51.100.20", class:"other", action:"detected", status:200, rule_id:942100, request_id:"r3"},
    ],
    blocks: [{ip:"203.0.113.50", until:new Date(Date.now() + 1_200_000).toISOString(), reason:"login-failures"}, {ip:"198.51.100.21", until:new Date(Date.now() + 300_000).toISOString(), reason:"rate-limit"}],
    policy: {...defaults},
    staleLimits: false,
    rules: [
      {id:id(10), network:"203.0.113.0/24", action:"block", note:"Scanner", created_at:minutesAgo(600), created_by:id(900), created_by_name:"operator", hits:{count:12, last:minutesAgo(3)}},
      {id:id(11), network:"198.51.100.7/32", action:"allow", note:"Office", created_at:minutesAgo(1200)},
    ],
    lockouts: {checked_at:new Date().toISOString(), accounts:[{user_id:id(20), username:"maria", scope:"account", attempts:10, limit:10, until:new Date(Date.now() + 600_000).toISOString()}],
      scopes:{account:2, source:3, "article-password-edition":1}, unscoped:0},
  };
  const calls = [];
  const context = await browser.newContext({locale:"en-US", viewport});
  if (language) await context.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
  const gateSite = () => ({sites:[{id:siteID, active:state.revision, history:[state.revision], events:state.events, ...(liveGate ? {traffic:state.traffic, blocks:state.blocks} : {})}]});
  await context.route(origin + "/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    const reply = (json, status = 200, headers = {}) => route.fulfill({status, json, headers});
    const problem = (status, code, title) => reply({type:"urn:pressprout:problem:" + code, status, title}, status);
    if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html", body:'<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1">' +
      '<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
    if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css[0].text});
    if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
    if (path.startsWith("/api/")) calls.push({method, path, query:Object.fromEntries(url.searchParams), headers:request.headers(), body:method === "GET" || method === "DELETE" ? undefined : request.postDataJSON?.()});
    if (path === "/api/v1/session") return reply({username:operate ? "operator" : "editor", role:operate ? "admin" : "editor", can_edit:true, can_publish:true,
      can_operate:operate, aegrail_gate:operate && gate, public_origin:"https://public.example", site_id:siteID, user_id:id(900)});
    if (path === "/api/v1/types") return reply({items:[{type_id:id(90), key:"post", label:"Post"}]});
    if (path === "/api/v1/security/aegrail-gate") {
      if (request.headers().accept?.includes("text/html") && !request.headers().accept?.includes("application/json")) {
        return route.fulfill({contentType:"text/html", body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><h1>Gate panel fixture</h1>'});
      }
      if (method === "POST") {
        const body = request.postDataJSON();
        if (state.staleGate || body.expected_version !== state.revision.version) {
          state.staleGate = false;
          state.revision = {...state.revision, version:state.revision.version + 1};
          return route.fulfill({status:409, contentType:"text/plain", body:"active version changed; reload the page\n"});
        }
        if (body.action === "unblock-temporary") {
          // A release changes no policy revision, like Gate.
          if (!state.blocks.some(block => block.ip === body.ip)) return route.fulfill({status:422, contentType:"text/plain", body:"temporary block has already expired or does not exist\n"});
          state.blocks = state.blocks.filter(block => block.ip !== body.ip);
          return reply(gateSite());
        }
        if (body.policy.protection?.requests_per_minute === 0) return route.fulfill({status:422, contentType:"text/plain", body:"traffic-control thresholds or time windows are outside supported bounds\n"});
        state.revision = {version:state.revision.version + 1, created_at:new Date().toISOString(), operation:"apply", policy:body.policy};
      }
      return reply(gateSite());
    }
    if (path === "/api/v1/security/sign-in-limits") {
      if (method === "PUT") {
        const version = Number(JSON.parse(request.headers()["if-match"] ?? '"-1"'));
        if (state.staleLimits || version !== state.policy.version) {
          state.staleLimits = false;
          return reply({type:"urn:pressprout:problem:stale", status:409, title:"Sign-in limits have changed."}, 409, {ETag:`"${state.policy.version + 1}"`});
        }
        state.policy = {...request.postDataJSON(), version:version + 1, updated_at:new Date().toISOString(), updated_by:id(900)};
      }
      return reply({policy:state.policy, defaults, fixed:[{scope:"oidc-source", attempts:40, window_minutes:15}, {scope:"download-password-package", attempts:100, window_minutes:15}]},
        200, {ETag:`"${state.policy.version}"`});
    }
    if (path === "/api/v1/security/lockouts") return reply(state.lockouts);
    const lockout = path.match(/^\/api\/v1\/security\/lockouts\/([0-9a-f-]{36})$/);
    if (lockout && method === "DELETE") {
      state.lockouts = {...state.lockouts, accounts:state.lockouts.accounts.filter(account => account.user_id !== lockout[1]), scopes:{...state.lockouts.scopes, account:1}};
      return route.fulfill({status:204});
    }
    if (path === "/api/v1/security/authenticators") return reply({enrollment_available:true, operators_without_total:1,
      roles:[{role:"admin", users:2, authenticator:1, linked_sign_in:0}, {role:"editor", users:5, authenticator:2, linked_sign_in:1}],
      operators_without:[{user_id:id(21), username:"olena"}]});
    if (path === "/api/v1/security/ip-rules" && method === "GET") return reply({rules:state.rules, enforced:true, limit_per_list:256, refresh_seconds:15,
      counting_since:minutesAgo(240), client_address:"192.0.2.44"});
    if (path === "/api/v1/security/ip-rules" && method === "POST") {
      const body = request.postDataJSON();
      if (body.network === "10.0.0.0/7") return problem(422, "network-too-broad", "Use an IPv4 network of /8 or narrower.");
      if (body.network === "192.0.2.44" && body.action === "block" && !body.confirm_own_network) return problem(409, "own-network", "This network includes your own address.");
      const network = body.network.includes("/") ? body.network : body.network + "/32";
      const rule = {id:id(30 + state.rules.length), network, action:body.action, note:body.note, created_at:new Date().toISOString(), created_by:id(900), created_by_name:"operator"};
      state.rules = [...state.rules, rule];
      return reply(rule, 201);
    }
    const rule = path.match(/^\/api\/v1\/security\/ip-rules\/([0-9a-f-]{36})$/);
    if (rule && method === "DELETE") {
      state.rules = state.rules.filter(item => item.id !== rule[1]);
      return route.fulfill({status:204});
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
const button = (page, name) => page.getByRole("button", {name, exact:true});

test("Security status shows the firewall and the site's protections and switches Gate to enforce", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/");
    await openMenuEntry(page, "Status");
    await page.waitForURL(/\/admin\/security$/);
    await page.getByRole("heading", {name:"Security", exact:true}).waitFor();
    const tiles = page.getByRole("list", {name:"Security at a glance"});
    await tiles.getByText("Detect only", {exact:true}).waitFor();
    assert.match(await tiles.textContent(), /Blocked in 24 hours/);
    await tiles.getByRole("link", {name:/2\s*Blocked in 24 hours/}).waitFor();
    await tiles.getByRole("link", {name:/4\s*Locked out now/}).waitFor();
    await tiles.getByRole("link", {name:/43%\s*Accounts with an authenticator/}).waitFor();
    await page.getByText("1 site operators have no authenticator.").waitFor();
    await page.getByText("Revision 3, activated").waitFor();
    await page.getByText("Not connected", {exact:true}).waitFor();
    const events = page.getByRole("table", {name:"Newest firewall events"});
    assert.equal(await events.getByRole("row").count(), 4);

    await button(page, "Switch to enforce").click();
    await page.getByRole("group", {name:"Refuse requests that match a detector from now on?"}).waitFor();
    await button(page, "Switch to enforce").click();
    await page.getByText("Firewall policy saved.").waitFor();
    const change = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/aegrail-gate");
    assert.deepEqual({site:change.body.site_id, version:change.body.expected_version, action:change.body.action, mode:change.body.policy.mode},
      {site:siteID, version:3, action:"apply", mode:"enforce"});
    assert.deepEqual(change.body.policy.protection, protection, "the mode switch keeps every other setting");
    await page.getByRole("list", {name:"Security at a glance"}).getByText("Enforcing", {exact:true}).waitFor();

    // A change from elsewhere: Gate refuses the stale revision and the screen reloads it.
    state.staleGate = true;
    await button(page, "Switch to detect only").click();
    await button(page, "Switch to detect only").click();
    await page.getByText("The firewall policy changed elsewhere.", {exact:false}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Traffic filters firewall events by action and lists refusals of the site's block list", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security/traffic");
    await page.getByRole("heading", {name:"Traffic", exact:true}).waitFor();
    const events = page.getByRole("table", {name:"Firewall rule events"});
    await events.getByText("942100", {exact:true}).waitFor();
    assert.equal(await events.getByRole("row").count(), 4);
    await page.getByRole("link", {name:/^Blocked/}).first().click();
    await page.waitForURL(/action=blocked/);
    await events.getByText("1200006", {exact:true}).waitFor({state:"detached"});
    await events.getByText("1200002", {exact:true}).waitFor();
    const refused = page.getByRole("table", {name:"Refused by the site's block list"});
    await refused.getByText("203.0.113.0/24", {exact:true}).waitFor();
    await refused.getByText("12", {exact:true}).waitFor();
    assert.equal(await page.getByRole("link", {name:"Open the firewall panel"}).getAttribute("href"), "/admin/security/aegrail-gate?tab=events");
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Live traffic refreshes, filters, pauses and blocks an address in Gate; an older Gate links to its panel", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security/traffic");
    const live = page.getByRole("table", {name:"Live traffic"});
    await live.getByText("192.0.2.7", {exact:true}).waitFor();
    assert.equal(await live.getByRole("row").count(), 4);
    await live.getByText("Crawler", {exact:false}).waitFor();

    // A new request appears on the next refresh, without reloading the screen.
    state.traffic = [{time:new Date().toISOString(), site_id:siteID, route:"/robots.txt", method:"GET", ip:"192.0.2.99", class:"other", action:"allowed", status:200, request_id:"r4"}, ...state.traffic];
    await live.getByText("192.0.2.99", {exact:true}).waitFor({timeout:12_000});

    await page.getByLabel("Gate action", {exact:true}).selectOption("blocked");
    await live.getByText("192.0.2.7", {exact:true}).waitFor({state:"detached"});
    assert.equal(await live.getByRole("row").count(), 2);
    await page.getByLabel("Gate action", {exact:true}).selectOption("");
    await page.getByLabel("Search address, route or request ID", {exact:true}).fill("198.51.100");
    assert.equal(await live.getByRole("row").count(), 2);
    await page.getByLabel("Search address, route or request ID", {exact:true}).fill("nothing-like-this");
    await live.getByText("No requests match these filters.").waitFor();
    await page.getByLabel("Search address, route or request ID", {exact:true}).fill("");

    await button(page, "Pause").click();
    assert.equal(await button(page, "Resume").getAttribute("aria-pressed"), "true");
    await page.getByText("Paused. Resume to see new requests.", {exact:false}).waitFor();
    const reads = calls.filter(call => call.method === "GET" && call.path === "/api/v1/security/aegrail-gate").length;
    await page.waitForTimeout(6000);
    assert.equal(calls.filter(call => call.method === "GET" && call.path === "/api/v1/security/aegrail-gate").length, reads, "a paused table does not refresh");
    await button(page, "Resume").click();

    await page.getByRole("button", {name:"Block 198.51.100.20 in Aegrail Gate", exact:true}).click();
    await page.getByRole("group", {name:"Block 198.51.100.20 in Aegrail Gate?"}).getByRole("button", {name:"Block", exact:true}).click();
    await page.getByText("Firewall policy saved.").waitFor();
    const change = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/aegrail-gate");
    assert.deepEqual(change.body.policy.protection.block_ips, ["192.0.2.0/24", "198.51.100.20"]);
    await page.getByRole("button", {name:"Block 198.51.100.20 in Aegrail Gate", exact:true}).waitFor({state:"detached"});
    assert.deepEqual(errors, []);
    await page.context().close();

    const older = await openDesk(browser, {liveGate:false});
    await older.page.goto(origin + "/admin/security/traffic");
    await older.page.getByRole("table", {name:"Firewall rule events"}).getByText("942100", {exact:true}).waitFor();
    assert.equal(await older.page.getByRole("table", {name:"Live traffic"}).count(), 0);
    await older.page.getByRole("link", {name:"Open live traffic"}).click();
    await older.page.waitForURL(/\/admin\/security\/aegrail-gate\?tab=traffic$/);
    assert.match(await older.page.locator("iframe.ps-security-frame").getAttribute("src"), /tab=traffic/);
    assert.match(await older.page.locator("iframe.ps-security-frame").getAttribute("src"), new RegExp(`site=${siteID}`));
    assert.deepEqual(older.errors, []);
  } finally {
    await browser.close();
  }
});

test("IP lists add networks, confirm blocking the operator's own network and remove entries", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security/ip-lists");
    await page.getByRole("heading", {name:"IP lists", exact:true}).waitFor();
    const blocked = page.getByRole("table", {name:"Blocked networks"});
    await blocked.getByText("203.0.113.0/24", {exact:true}).waitFor();
    await page.getByRole("table", {name:"Allowed networks"}).getByText("198.51.100.7/32", {exact:true}).waitFor();
    const network = page.getByLabel("IP address or network", {exact:true});

    await network.fill("10.0.0.0/7");
    await button(page, "Add to block list").click();
    await page.getByText("Use an IPv4 network of /8 or narrower, or an IPv6 network of /16 or narrower.").waitFor();

    await button(page, "Use my address").click();
    assert.equal(await network.inputValue(), "192.0.2.44");
    await page.getByLabel("Note", {exact:true}).fill("Testing");
    await button(page, "Add to block list").click();
    await page.getByText("This network includes your own address.", {exact:false}).waitFor();
    await button(page, "Block anyway").click();
    await page.getByText("192.0.2.44/32 was added.").waitFor();
    const added = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/ip-rules");
    assert.deepEqual(added.body, {network:"192.0.2.44", action:"block", note:"Testing", confirm_own_network:true});
    await blocked.getByText("192.0.2.44/32", {exact:true}).waitFor();

    await page.getByRole("radio", {name:/Allow:/}).check();
    await network.fill("2001:db8::/48");
    await button(page, "Add to allow list").click();
    await page.getByText("2001:db8::/48 was added.").waitFor();
    await page.getByRole("table", {name:"Allowed networks"}).getByText("2001:db8::/48", {exact:true}).waitFor();

    await page.getByRole("button", {name:"Remove 203.0.113.0/24", exact:true}).click();
    await page.getByRole("group", {name:"Remove 203.0.113.0/24 from this list?"}).getByRole("button", {name:"Remove", exact:true}).click();
    await blocked.getByText("203.0.113.0/24", {exact:true}).waitFor({state:"detached"});
    assert.ok(calls.some(call => call.method === "DELETE" && call.path === `/api/v1/security/ip-rules/${id(10)}`));

    // Gate's own lists save through its versioned policy.
    const gateBlock = page.getByLabel("Gate block list", {exact:true});
    assert.equal(await gateBlock.inputValue(), "192.0.2.0/24");
    await gateBlock.fill("192.0.2.0/24\n 198.51.100.66 \n");
    await button(page, "Save Gate lists").click();
    await page.getByText("Firewall policy saved.").waitFor();
    const change = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/aegrail-gate");
    assert.deepEqual(change.body.policy.protection.block_ips, ["192.0.2.0/24", "198.51.100.66"]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Rate limits save with the version, keep edits on a conflict and save Gate request rates", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, state, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security/rate-limits");
    await page.getByRole("heading", {name:"Rate limits", exact:true}).waitFor();
    const account = page.getByLabel("Sign-in attempts per account", {exact:true});
    assert.equal(await account.inputValue(), "10");
    await account.fill("2");
    await page.getByText("Enter a whole number from 3 to 100.").waitFor();
    assert.equal(await button(page, "Save changes").isDisabled(), true);
    await account.fill("6");
    await button(page, "Save changes").click();
    await page.getByText("Sign-in limits saved.").waitFor();
    const save = calls.findLast(call => call.method === "PUT");
    assert.equal(save.headers["if-match"], '"0"');
    assert.equal(save.body.account_attempts, 6);
    assert.equal(state.policy.version, 1);

    state.staleLimits = true;
    await page.getByLabel("Counting window (minutes)", {exact:true}).fill("30");
    await button(page, "Save changes").click();
    await page.getByText("Sign-in limits changed elsewhere. Your edits are still here.").waitFor();
    assert.equal(await page.getByLabel("Counting window (minutes)", {exact:true}).inputValue(), "30");
    await button(page, "Use the defaults").click();
    assert.equal(await account.inputValue(), "10");

    await page.getByRole("table", {name:"Fixed limits"}).getByText("Linked sign-in, per address", {exact:true}).waitFor();
    const rate = page.getByLabel("Requests per minute per address", {exact:true});
    await rate.fill("900");
    await button(page, "Save request rates").click();
    await page.getByText("Firewall policy saved.").waitFor();
    const change = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/aegrail-gate");
    assert.equal(change.body.policy.protection.requests_per_minute, 900);
    assert.deepEqual(change.body.policy.protection.ignore_404, ["/favicon.ico"]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Login security lists lockouts, clears an account and shows authenticator adoption", {timeout:90_000}, async () => {
  const browser = await launch();
  try {
    const {page, calls, errors} = await openDesk(browser);
    await page.goto(origin + "/admin/security/login");
    await page.getByRole("heading", {name:"Login security", exact:true}).waitFor();
    const locked = page.getByRole("table", {name:"Locked accounts"});
    assert.equal(await locked.getByRole("link", {name:"maria", exact:true}).getAttribute("href"), `/admin/users/${id(20)}`);
    await page.getByText("Sign-in, per address", {exact:true}).waitFor();
    await page.getByText("Article passwords, per article", {exact:true}).waitFor();
    await page.getByText("Names that match no account", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Clear the attempts of maria", exact:true}).click();
    await page.getByRole("group", {name:"Let maria try again now?"}).getByRole("button", {name:"Clear", exact:true}).click();
    await page.getByText("Attempts of maria were cleared.").waitFor();
    assert.ok(calls.some(call => call.method === "DELETE" && call.path === `/api/v1/security/lockouts/${id(20)}`));
    await page.getByText("No account is locked out.").waitFor();

    const roles = page.getByRole("table", {name:"Authenticators by role"});
    await roles.getByText("1 (50%)", {exact:true}).waitFor();
    assert.equal(await roles.getByRole("link", {name:"Administrator", exact:true}).getAttribute("href"), "/admin/users?role=admin");
    assert.equal(await page.getByRole("table", {name:"Operators without an authenticator"}).getByRole("link", {name:"olena"}).getAttribute("href"), `/admin/users/${id(21)}`);
    assert.equal(await page.getByLabel("Failed sign-ins before a lockout", {exact:true}).inputValue(), "5");
    assert.equal(await page.getByRole("link", {name:"Open brute-force protection"}).count(), 0, "Gate's locks are listed here, not only in its panel");

    const gateLocks = page.getByRole("table", {name:"Addresses Gate locked out"});
    await gateLocks.getByText("Failed sign-ins", {exact:true}).waitFor();
    await gateLocks.getByText("Too many requests", {exact:true}).waitFor();
    await page.getByRole("button", {name:"Release 203.0.113.50", exact:true}).click();
    await page.getByRole("group", {name:"Let 203.0.113.50 send requests again now?"}).getByRole("button", {name:"Release", exact:true}).click();
    await page.getByText("The temporary block of 203.0.113.50 was released.").waitFor();
    const release = calls.findLast(call => call.method === "POST" && call.path === "/api/v1/security/aegrail-gate");
    assert.deepEqual(release.body, {site_id:siteID, expected_version:3, action:"unblock-temporary", ip:"203.0.113.50"});
    await gateLocks.getByText("203.0.113.50", {exact:true}).waitFor({state:"detached"});
    await gateLocks.getByText("198.51.100.21", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("Security works without Gate, stays out of an editor's menu and fits a phone in Ukrainian", {timeout:120_000}, async () => {
  const browser = await launch();
  try {
    {
      const {page, calls, errors} = await openDesk(browser, {gate:false});
      await page.goto(origin + "/admin/security");
      await page.getByRole("list", {name:"Security at a glance"}).getByText("Not enabled", {exact:true}).waitFor();
      await page.getByText("Aegrail Gate is not enabled on this server.", {exact:false}).first().waitFor();
      assert.equal(await menuEntry(page, "Aegrail Gate").count(), 0);
      assert.equal(calls.some(call => call.path === "/api/v1/security/aegrail-gate"), false);
      await page.goto(origin + "/admin/security/traffic");
      await page.getByText("Without Aegrail Gate, Pressprout records no per-request traffic.").waitFor();
      assert.deepEqual(errors, []);
      await page.context().close();
    }
    {
      const {page, errors} = await openDesk(browser, {operate:false});
      await page.goto(origin + "/admin/");
      await page.locator("nav.rc-admin-menu").waitFor();
      assert.equal(await menuEntry(page, "Status").count(), 0);
      assert.equal(await menuEntry(page, "IP lists").count(), 0);
      assert.deepEqual(errors, []);
      await page.context().close();
    }
    {
      const {page, errors} = await openDesk(browser, {viewport:{width:360, height:844}, language:"uk"});
      for (const [path, heading] of [["security", "Безпека"], ["security/traffic", "Трафік"], ["security/ip-lists", "Списки IP"], ["security/rate-limits", "Ліміти спроб"], ["security/login", "Безпека входу"]]) {
        await page.goto(origin + "/admin/" + path);
        await page.getByRole("heading", {name:heading, exact:true}).waitFor();
        await page.waitForLoadState("networkidle");
        assert.equal(await overflows(page), false, `${path} fits a phone`);
      }
      assert.deepEqual(errors, []);
    }
  } finally {
    await browser.close();
  }
});
