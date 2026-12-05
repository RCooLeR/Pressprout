import assert from "node:assert/strict";
import {createHash, randomBytes} from "node:crypto";
import {pathToFileURL} from "node:url";

// Disposable local fixture only. Never print credentials, response bodies,
// browser URLs containing codes, or assertion values.
let step = "fixture input", browser;
const progress = value => {step = value; console.log("analytics-desk-proof: " + value);};
try {
  const origin = new URL(process.argv[2]);
  assert.equal(origin.protocol, "http:");
  assert.equal(origin.hostname, "127.0.0.1");
  assert.equal(origin.pathname, "/");
  assert.equal(origin.username + origin.password + origin.search + origin.hash, "");
  let input = "";
  for await (const chunk of process.stdin) {input += chunk; assert.ok(input.length <= 8192);}
  const fixture = JSON.parse(input);
  input = "";
  for (const name of ["owner_username", "owner_password", "writer_username", "writer_password", "article_id", "client_origin"]) {
    assert.ok(typeof fixture[name] === "string" && fixture[name]);
  }
  const client = new URL(fixture.client_origin);
  assert.equal(client.protocol, "http:");
  assert.equal(client.hostname, "localhost");
  assert.equal(client.username + client.password + client.search + client.hash, "");
  const base = origin.origin, redirect = client.origin + "/cb";
  const dependency = process.env.PRESSPROUT_PLAYWRIGHT_MODULE
    ? pathToFileURL(process.env.PRESSPROUT_PLAYWRIGHT_MODULE).href
    : new URL("../admin/node_modules/playwright/index.mjs", import.meta.url).href;
  const {chromium} = await import(dependency);
  browser = await chromium.launch({headless:true, channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  let errors = 0;
  const signIn = async (username, password) => {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440,height:1000}});
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    page.on("pageerror", () => {errors++;});
    await page.goto(base + "/admin/integration-keys");
    await page.getByLabel("Username", {exact:true}).fill(username);
    await page.getByLabel("Password", {exact:true}).fill(password);
    await page.getByRole("button", {name:"Sign in",exact:true}).click();
    await page.getByRole("heading", {name:"Integration keys",exact:true}).first().waitFor();
    return {context, page};
  };
  const request = (secret, path, options = {}) => fetch(base + path, {...options,
    headers:{Authorization:"Bearer " + secret, ...(options.headers ?? {})}, signal:AbortSignal.timeout(15000)});
  const sessionJSON = async (context, path) => {
    const response = await context.request.get(base + path);
    assert.equal(response.status(), 200);
    return response.json();
  };
  const denied = response => assert.ok([401,403].includes(response.status));
  const settingsPath = "/api/v1/analytics/settings", summaryPath = "/api/v1/analytics/summary";

  progress("owner key creation");
  const owner = await signIn(fixture.owner_username, fixture.owner_password);
  const {page} = owner;
  await page.getByRole("button", {name:"Create key",exact:true}).click();
  const form = page.locator("main form");
  await form.getByLabel("Key name", {exact:true}).fill("Native reporting key");
  await form.getByLabel("Read drafts", {exact:true}).uncheck();
  await form.getByLabel("Read analytics summary", {exact:true}).check();
  await form.getByLabel("Read analytics settings", {exact:true}).check();
  await form.getByLabel("Export analytics", {exact:true}).check();
  assert.equal(await form.getByLabel("Language", {exact:true}).isDisabled(), true);
  assert.equal(await form.getByLabel("Change analytics settings", {exact:true}).isChecked(), false);
  const expiry = await page.evaluate(() => {
    const date = new Date(Date.now() + 3600000);
    return new Date(date.getTime() - date.getTimezoneOffset()*60000).toISOString().slice(0,16);
  });
  await form.getByLabel("Expiry (your time zone)", {exact:true}).fill(expiry);
  await form.getByRole("button", {name:"Create key",exact:true}).click();
  const secretField = page.getByLabel("Key secret", {exact:true});
  await secretField.waitFor();
  const key = await secretField.inputValue();
  assert.match(key, /^ppk1_[a-f0-9-]{36}_[A-Za-z0-9_-]{43}$/);
  assert.equal(await page.evaluate(() => JSON.stringify({...localStorage,...sessionStorage}).includes("ppk1_")), false);
  await page.getByRole("button", {name:"I have saved the secret",exact:true}).click();

  progress("session and key report parity");
  const summary = await sessionJSON(owner.context, summaryPath);
  assert.equal(summary.views, 7);
  let response = await request(key, summaryPath);
  assert.equal(response.status, 200);
  assert.match(response.headers.get("cache-control"), /no-store/);
  assert.deepEqual(await response.json(), summary);
  response = await request(key, settingsPath);
  assert.equal(response.status, 200);
  const readSetting = await response.json(), readTag = response.headers.get("etag");
  assert.deepEqual(readSetting, await sessionJSON(owner.context, settingsPath));
  denied(await request(key, settingsPath, {method:"PUT",headers:{"Content-Type":"application/json","If-Match":readTag},body:JSON.stringify({enabled:false,not_found_monitor:false})}));
  denied(await request(key, "/api/v1/content/" + fixture.article_id));

  const consent = async (choices, state) => {
    const verifier = randomBytes(32).toString("base64url");
    const query = new URLSearchParams({response_type:"code",client_id:"analytics-browser",redirect_uri:redirect,resource:base+"/mcp",
      scope:"content analytics",code_challenge:createHash("sha256").update(verifier).digest("base64url"),code_challenge_method:"S256",state});
    progress("opening oauth client");
    await page.goto(client.origin);
    await page.locator("#connect").evaluate((element,href) => element.setAttribute("href",href),base+"/oauth/authorize?"+query);
    const [initial] = await Promise.all([
      page.waitForResponse(response => new URL(response.url()).origin === base && new URL(response.url()).pathname === "/oauth/authorize"),
      page.locator("#connect").click(),
    ]);
    let authorization = initial;
    if (authorization.status() === 429) {
      assert.equal(authorization.headers()["retry-after"], "1");
      await new Promise(resolve => setTimeout(resolve, 1100));
      authorization = await page.reload();
    }
    assert.equal(authorization.status(),200);
    await page.getByRole("link", {name:"Continue to the desk",exact:true}).click();
    progress("reviewing requested scopes");
    await page.getByRole("heading", {name:"Connect an AI agent",exact:true}).waitFor();
    await page.getByLabel("View analytics", {exact:true}).waitFor();
    assert.equal(await page.getByLabel("Choose a saved article").count(), 0);
    for (const checkbox of await page.getByRole("checkbox").all()) assert.equal(await checkbox.isChecked(), false);
    assert.equal(await page.getByRole("button", {name:"Connect",exact:true}).isDisabled(), true);
    for (const name of choices) await page.getByLabel(name, {exact:true}).check();
    progress("approving selected scopes");
    await Promise.all([page.waitForURL(url => url.origin === client.origin && url.pathname === "/cb"),page.getByRole("button", {name:"Connect",exact:true}).click()]);
    const callback = new URL(page.url());
    assert.equal(callback.searchParams.get("state"), state);
    assert.ok(callback.searchParams.get("code"));
    progress("exchanging authorization code");
    const token = await fetch(base+"/oauth/token", {method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},
      body:new URLSearchParams({grant_type:"authorization_code",client_id:"analytics-browser",redirect_uri:redirect,resource:base+"/mcp",code:callback.searchParams.get("code"),code_verifier:verifier}),signal:AbortSignal.timeout(15000)});
    assert.equal(token.status, 200);
    return (await token.json()).access_token;
  };
  let rpcID = 0;
  const rpc = async (token, method, params) => {
    const response = await fetch(base+"/mcp", {method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json",Accept:"application/json, text/event-stream","MCP-Protocol-Version":"2025-11-25"},
      body:JSON.stringify({jsonrpc:"2.0",id:++rpcID,method,params}),signal:AbortSignal.timeout(15000)});
    if (response.status !== 200) console.error("analytics-desk-http-status: " + response.status);
    assert.equal(response.status,200);
    return await response.json();
  };
  const initialize = async token => {
    const response = await rpc(token,"initialize",{protocolVersion:"2025-11-25",capabilities:{},clientInfo:{name:"analytics-native-fixture",version:"1"}});
    assert.equal(response.error, undefined);
  };
  const call = async (token, name, args = {}) => {
    const response = await rpc(token,"tools/call",{name,arguments:args});
    assert.equal(response.error, undefined);
    assert.notEqual(response.result.isError, true);
    assert.equal(response.result.content.length, 1);
    assert.equal(response.result.content[0].type, "text");
    return JSON.parse(response.result.content[0].text);
  };
  const revokeConnection = async token => {
    await page.goto(base+"/admin/agents");
    const [revoked] = await Promise.all([
      page.waitForResponse(response => response.request().method() === "POST" && /^\/api\/v1\/agents\/connections\/[^/]+\/revoke$/.test(new URL(response.url()).pathname)),
      page.getByRole("button", {name:"Revoke",exact:true}).click(),
    ]);
    assert.equal(revoked.status(),204);
    await page.getByText("Revoked", {exact:true}).first().waitFor();
    assert.equal((await request(token,"/mcp",{method:"POST",headers:{"Content-Type":"application/json",Accept:"application/json, text/event-stream"},body:"{}"})).status,401);
  };

  progress("turning agent connections on");
  await page.goto(base+"/admin/settings/agents");
  await page.getByLabel("Let agents connect", {exact:true}).check();
  await page.getByRole("button", {name:"Save",exact:true}).click();
  await page.getByText("Saved.", {exact:true}).waitFor();

  progress("a content scope gives no reports");
  const contentToken = await consent(["Edit content"],"analytics-content");
  await initialize(contentToken);
  const contentList = await rpc(contentToken,"tools/list",{});
  assert.equal(contentList.error, undefined);
  assert.equal(contentList.result.tools.some(tool => tool.name.startsWith("getAnalytics") || tool.name === "exportAnalytics"), false);
  const refused = await rpc(contentToken,"tools/call",{name:"getAnalyticsSummary",arguments:{}});
  assert.ok(refused.error || refused.result?.isError === true);
  await revokeConnection(contentToken);

  progress("analytics scope and shared read reports");
  const readToken = await consent(["View analytics"],"analytics-read");
  progress("initializing report tools");
  await initialize(readToken);
  progress("listing report tools");
  const list = await rpc(readToken,"tools/list",{});
  assert.equal(list.error, undefined);
  const names = list.result.tools.map(tool => tool.name);
  for (const name of ["exportAnalytics","getAnalyticsSettings","getAnalyticsSummary","setAnalyticsSettings"]) assert.ok(names.includes(name), name);
  assert.equal(names.includes("createDraft"), false);
  progress("comparing approved report values");
  assert.deepEqual(await call(readToken,"getAnalyticsSummary"),summary);
  const settingResult = await call(readToken,"getAnalyticsSettings");
  assert.deepEqual(settingResult.setting,readSetting);
  assert.equal(settingResult.etag,readTag);
  progress("csv and structured export parity");
  const csvResponse = await request(key,"/api/v1/analytics/export.csv?report=days");
  assert.equal(csvResponse.status,200);
  assert.match(csvResponse.headers.get("content-type"),/^text\/csv/);
  const csv = await csvResponse.text();
  const firstExport = await call(readToken,"exportAnalytics",{report:"days",limit:2});
  assert.equal(firstExport.rows.length,2);
  assert.ok(firstExport.next);
  const lastExport = await call(readToken,"exportAnalytics",{cursor:firstExport.next,limit:100});
  assert.equal(lastExport.next,undefined);
  assert.deepEqual(lastExport.columns,firstExport.columns);
  const exportRows = [...firstExport.rows,...lastExport.rows];
  assert.equal(firstExport.total_rows,exportRows.length);
  assert.equal(firstExport.total_csv_bytes,Buffer.byteLength(csv));
  // This fixture uses the days report, whose cells are dates and integers.
  assert.equal([firstExport.columns,...exportRows].map(row=>row.join(",")).join("\r\n")+"\r\n",csv);
  await revokeConnection(readToken);

  progress("settings write and native parity");
  const writeToken = await consent(["View analytics"],"analytics-write");
  await initialize(writeToken);
  const before = await call(writeToken,"getAnalyticsSettings");
  const changed = await call(writeToken,"setAnalyticsSettings",{if_match:before.etag,enabled:before.setting.enabled,not_found_monitor:!before.setting.not_found_monitor});
  assert.notEqual(changed.etag,before.etag);
  assert.equal(changed.setting.not_found_monitor,!before.setting.not_found_monitor);
  assert.deepEqual(changed.setting,await sessionJSON(owner.context,settingsPath));
  const stale = await rpc(writeToken,"tools/call",{name:"setAnalyticsSettings",arguments:{if_match:before.etag,enabled:false,not_found_monitor:false}});
  assert.equal(stale.error,undefined);
  assert.equal(stale.result.isError,true);
  assert.deepEqual(JSON.parse(stale.result.content[0].text),{conflict:true,etag:changed.etag});
  await revokeConnection(writeToken);

  progress("key reduction and revocation");
  await page.goto(base+"/admin/integration-keys");
  await page.getByRole("button", {name:"Reduce access",exact:true}).click();
  await page.getByLabel("Read analytics settings", {exact:true}).uncheck();
  await page.getByRole("button", {name:"Save reduced access",exact:true}).click();
  await page.getByText("Key updated.", {exact:true}).waitFor();
  assert.equal((await request(key,summaryPath)).status,200);
  denied(await request(key,settingsPath));
  await page.getByRole("button", {name:"Revoke key",exact:true}).click();
  await page.getByRole("button", {name:"Confirm revocation",exact:true}).click();
  await page.getByText("Revoked", {exact:true}).waitFor();
  assert.equal((await request(key,summaryPath)).status,401);

  progress("scoped writer cannot grant site reports");
  const writer = await signIn(fixture.writer_username,fixture.writer_password);
  const catalog = await sessionJSON(writer.context,"/api/v1/session/integration-keys/operations");
  assert.equal(catalog.operations.some(operation => operation.scope_kind === "site" && operation.eligible),false);
  assert.equal(errors,0);
  await writer.context.close();
  await owner.context.close();
  progress("passed");
} catch (error) {
  console.error("analytics-desk-proof: failed at " + step);
  if (["AssertionError", "SyntaxError", "TypeError", "Error", "TimeoutError"].includes(error?.name)) console.error("analytics-desk-error: " + error.name);
  if (/^[A-Z][A-Z0-9_]{0,63}$/.test(error?.cause?.code ?? "")) console.error("analytics-desk-cause: " + error.cause.code);
  const diagnostic = String(error?.message ?? "");
  if (["fetch failed", "terminated", "Failed to fetch"].includes(diagnostic)) console.error("analytics-desk-proof: transport failure");
  if (diagnostic.startsWith("Cannot read properties of")) console.error("analytics-desk-proof: missing response property");
  if (diagnostic.includes("is not a function")) console.error("analytics-desk-proof: invalid function");
  if (diagnostic.includes("header")) console.error("analytics-desk-proof: invalid header");
  const location = String(error?.stack ?? "").match(/test-analytics-operations\.mjs:(\d+:\d+)/);
  if (location) console.error("analytics-desk-location: " + location[1]);
  process.exitCode = 1;
} finally {
  await browser?.close();
}
