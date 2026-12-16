import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {openDesk, origin, id, operatorSession} from "./analytics-fixture.mjs";

// Agent connections on a mocked desk: the consent screen an agent's authorization lands on, the
// connected agents list, the approval inbox and the site's agent settings.

const session = {...operatorSession, remote_mcp: true, capabilities: [...operatorSession.capabilities, "agents"]};
const callback = "http://127.0.0.1:43123/callback";
const pending = {kind: "agent", pending_id: id(20), review_context: "agent-request", account: "operator", client_name: "Claude",
  client_id: "https://claude.ai/oauth/claude-code-client-metadata", metadata_document: true, native: true, redirect_uri: callback,
  redirect_host: "127.0.0.1", resource: "https://desk.example/mcp", requested_scopes: ["content", "publish", "users"],
  eligible_scopes: ["content", "publish"], locale: "uk", can_connect: true, connections_enabled: true, lifetime_hours: 720,
  expires_at: "2030-01-01T10:15:00Z"};
const changed = {status: 412, json: {title: "The request changed. Connect again."}};

async function consent(request, {viewport, answer = () => changed} = {}) {
  const desk = await openDesk({session, viewport});
  const writes = [];
  await desk.page.route(origin + "/api/v1/remote-mcp/pending", route => route.fulfill({json: request}));
  await desk.page.route(origin + "/api/v1/remote-mcp/pending/*", route => {
    writes.push({path: new URL(route.request().url()).pathname, body: route.request().postDataJSON()});
    return route.fulfill(answer());
  });
  return {...desk, writes};
}

test("agent consent starts empty, offers only eligible scopes and grants exactly the chosen ones", async () => {
  const {browser, page, writes, requests, errors} = await consent(pending);
  try {
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByRole("heading", {name: "Connect an AI agent", exact: true}).waitFor();
    const boxes = page.getByRole("checkbox");
    assert.equal(await boxes.count(), 3);
    for (const box of await boxes.all()) assert.equal(await box.isChecked(), false);
    assert.equal(await page.getByLabel("Manage users", {exact: true}).isDisabled(), true);
    await page.getByText("Your role cannot give this.", {exact: true}).waitFor();
    await page.getByText("This agent runs on your own computer: it receives the result on a local address.", {exact: true}).waitFor();
    await page.getByText("Your language limit (uk) also applies to the agent.", {exact: true}).waitFor();
    await page.getByText(/^The connection ends no later than .+, or earlier if you sign out everywhere else or revoke it\./).waitFor();
    const connect = page.getByRole("button", {name: "Connect", exact: true});
    assert.equal(await connect.isDisabled(), true);
    await page.getByLabel("Edit content", {exact: true}).focus();
    await page.keyboard.press("Space");
    assert.equal(await page.getByLabel("Publish", {exact: true}).isChecked(), false);
    await connect.click();
    await page.getByRole("alert").filter({hasText: "The request changed"}).waitFor();
    assert.deepEqual(writes, [{path: "/api/v1/remote-mcp/pending/approve",
      body: {pending_id: pending.pending_id, review_context: pending.review_context, scopes: ["content"]}}]);
    assert.equal(await boxes.count(), 0);
    assert.equal(requests.some(request => request.includes("/api/v1/content")), false);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("agent consent returns only to the registered callback", async () => {
  let answer = {json: {redirect: "https://evil.example/callback?code=stolen"}};
  const {browser, page, writes, errors} = await consent(pending, {answer: () => answer});
  try {
    await page.route("http://127.0.0.1:43123/**", route => route.fulfill({contentType: "text/html", body: "<p>Callback received</p>"}));
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByLabel("Edit content", {exact: true}).check();
    await page.getByLabel("Publish", {exact: true}).check();
    await page.getByRole("button", {name: "Connect", exact: true}).click();
    await page.getByRole("alert").filter({hasText: "Request unavailable"}).waitFor();
    assert.deepEqual(writes[0].body.scopes, ["content", "publish"]);
    assert.equal(new URL(page.url()).origin, origin);
    answer = {json: {redirect: callback + "?code=abc&state=s"}};
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByLabel("Edit content", {exact: true}).check();
    await Promise.all([page.waitForURL(url => url.origin === "http://127.0.0.1:43123" && url.pathname === "/callback"),
      page.getByRole("button", {name: "Connect", exact: true}).click()]);
    assert.equal(new URL(page.url()).searchParams.get("code"), "abc");
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("agent consent explains a switched-off site or a role without the capability, and can still decline", async () => {
  const {browser, page, writes, errors} = await consent({...pending, connections_enabled: false});
  try {
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByText("Agent connections are turned off on this site. An administrator can turn on the Agents module under Settings › Modules.", {exact: true}).waitFor();
    for (const box of await page.getByRole("checkbox").all()) assert.equal(await box.isDisabled(), true);
    assert.equal(await page.getByRole("button", {name: "Connect", exact: true}).isDisabled(), true);
    await page.route(origin + "/api/v1/remote-mcp/pending", route => route.fulfill({json: {...pending, can_connect: false}}));
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByText("Your account cannot connect agents. An administrator can give your role the Connect AI agents capability.", {exact: true}).waitFor();
    for (const box of await page.getByRole("checkbox").all()) assert.equal(await box.isDisabled(), true);
    assert.equal(await page.getByRole("button", {name: "Connect", exact: true}).isDisabled(), true);
    await page.getByRole("button", {name: "Do not connect", exact: true}).click();
    await page.getByRole("alert").filter({hasText: "The request changed"}).waitFor();
    assert.deepEqual(writes, [{path: "/api/v1/remote-mcp/pending/deny", body: {pending_id: pending.pending_id, review_context: pending.review_context}}]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("Arabic agent consent reads right to left on a phone without overflow", async () => {
  const messages = JSON.parse(await readFile(new URL("../src/locales/ar.json", import.meta.url), "utf8"))["features/remote-mcp/agent-messages"];
  const {browser, page, errors} = await consent(pending, {viewport: {width: 390, height: 844}});
  try {
    await page.addInitScript(() => localStorage.setItem("pressprout.desk.language", "ar"));
    await page.goto(origin + "/admin/remote-mcp/consent");
    await page.getByRole("heading", {name: messages["Connect an AI agent"], exact: true}).waitFor();
    assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
    assert.equal(await page.locator("main").getAttribute("lang"), "ar");
    assert.equal(await page.getByRole("checkbox").count(), 3);
    await page.getByRole("button", {name: messages["Do not connect"], exact: true}).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

const connection = {id: id(30), actor_id: id(99), account: "operator", client_id: pending.client_id, client_name: "Claude", redirect_uri: callback,
  scopes: ["content", "seo", "publish", "settings"], direct_publication: false, status: "active", approved_at: "2030-01-01T08:00:00Z", expires_at: "2030-01-01T16:00:00Z",
  last_used_at: "2030-01-01T09:00:00Z"};

async function agents(deskSession) {
  const desk = await openDesk({session: deskSession});
  const lists = [], writes = [];
  let direct = false;
  await desk.page.route(origin + "/api/v1/agents/connections?**", route => {
    lists.push(new URL(route.request().url()).searchParams.toString());
    return route.fulfill({json: {items: [{...connection, direct_publication: direct}, {...connection, id: id(31), client_name: "Copilot", status: "revoked"}]}});
  });
  await desk.page.route(origin + "/api/v1/agents/connections/*/*", route => {
    if (route.request().method() === "PUT") direct = route.request().postDataJSON().direct;
    writes.push({method: route.request().method(), path: new URL(route.request().url()).pathname, body: route.request().postDataJSON()});
    return route.fulfill({json: {ok: true}});
  });
  return {...desk, lists, writes};
}
const listed = page => page.waitForRequest(request => request.url().includes("/api/v1/agents/connections?"));

test("connected agents let users-only managers list and revoke without changing approval", async () => {
  const {browser, page, writes, errors} = await agents({...session, role: "manager", capabilities: ["users", "agents"]});
  try {
    await page.goto(origin + "/admin/agents");
    await page.getByLabel("All connections on this site").check();
    await page.getByRole("columnheader", {name: "Account", exact: true}).waitFor();
    await page.getByRole("button", {name: "Revoke"}).waitFor();
    assert.equal(await page.getByRole("button", {name: /approval/}).count(), 0);
    await Promise.all([listed(page), page.getByRole("button", {name: "Revoke"}).click()]);
    assert.equal(writes[0].path, `/api/v1/agents/connections/${connection.id}/revoke`);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("connected agents show their access and revoke, and only managers with site-wide publishing can bypass approval", async () => {
  const {browser, page, lists, writes, errors} = await agents(session);
  try {
    await page.goto(origin + "/admin/agents");
    await page.getByRole("heading", {name: "Connected agents", exact: true}).waitFor();
    await page.getByRole("cell", {name: "Edit content, Edit SEO"}).first().waitFor();
    assert.equal(await page.getByRole("button", {name: "Revoke", exact: true}).count(), 1);
    await page.getByText(/publishing.*trashing articles.*updating schemas.*purging caches/).waitFor();
    await Promise.all([listed(page), page.getByRole("button", {name: "Allow changes without approval", exact: true}).click()]);
    await page.getByText("Changes without approval", {exact: true}).waitFor();
    await Promise.all([listed(page), page.getByRole("button", {name: "Require approval for changes", exact: true}).click()]);
    await Promise.all([listed(page), page.getByRole("button", {name: "Revoke", exact: true}).click()]);
    assert.deepEqual(writes, [
      {method: "PUT", path: `/api/v1/agents/connections/${connection.id}/direct-publication`, body: {direct: true}},
      {method: "PUT", path: `/api/v1/agents/connections/${connection.id}/direct-publication`, body: {direct: false}},
      {method: "POST", path: `/api/v1/agents/connections/${connection.id}/revoke`, body: {}},
    ]);
    await Promise.all([page.waitForRequest(request => request.url().includes("all=1")), page.getByLabel("All connections on this site").check()]);
    await page.getByRole("columnheader", {name: "Account", exact: true}).waitFor();
    assert.equal(lists[0], "limit=50");
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
  const editor = await agents({...session, role: "editor", capabilities: ["content", "agents"]});
  try {
    await editor.page.goto(origin + "/admin/agents");
    await editor.page.getByRole("cell", {name: "Edit content, Edit SEO"}).first().waitFor();
    assert.equal(await editor.page.getByRole("button", {name: "Revoke", exact: true}).count(), 1);
    assert.equal(await editor.page.getByRole("button", {name: "Allow changes without approval", exact: true}).count(), 0);
    assert.equal(await editor.page.getByLabel("All connections on this site").count(), 0);
    assert.deepEqual(editor.errors, []);
  } finally { await editor.browser.close(); }
});

test("the approval inbox shows the exact arguments, approves and sends a rejection reason", async () => {
  const {browser, page, errors} = await openDesk({session});
  const prefix = "/uk/" + "garden/".repeat(24);
  const request = {id: id(40), account: "olena", client_name: "Claude", operation: "publish", content_id: id(1), locale: "uk", title: "Компост за шість тижнів",
    arguments: {content_id: id(1), revision: 11, path:prefix + "spring"}, status: "pending", created_at: "2030-01-01T09:00:00Z", expires_at: "2030-01-02T09:00:00Z", can_decide: true};
  const lists = [], writes = [];
  let direct = false;
  let decision = {status: "failed", outcome: "revision_changed"};
  const reloaded = () => page.waitForRequest(item => item.url().includes("/api/v1/agents/requests?"));
  try {
    await page.route(origin + "/api/v1/agents/requests?**", route => {
      lists.push(new URL(route.request().url()).searchParams.toString());
      return route.fulfill({json: {items: [request, {...request, id:id(42), arguments:{path:prefix + "summer"}, title:"Summer", can_decide:false}, {...request, id: id(41), operation: "trashArticle", arguments:{note:prefix}, title: "Seed swap draft", status: "unconfirmed", can_decide: false}]}});
    });
    await page.route(origin + "/api/v1/agents/requests/*/*", route => {
      writes.push({path: new URL(route.request().url()).pathname, body: route.request().postDataJSON()});
      return route.fulfill({json: decision});
    });
    await page.goto(origin + "/admin/agents/requests");
    await page.getByRole("heading", {name: "Publish: Компост за шість тижнів", exact: true}).waitFor();
    await page.getByRole("heading", {name: "Move to trash: Seed swap draft", exact: true}).waitFor();
    await page.getByText("Result unconfirmed", {exact: true}).waitFor();
    await page.getByText("Claude, on behalf of olena", {exact: true}).first().waitFor();
    await page.setViewportSize({width:375, height:720});
    for (const suffix of ["spring", "summer"]) {
      const path = page.getByText(prefix + suffix, {exact:true});
      await path.waitFor();
      assert.equal(await path.evaluate(element => element.getBoundingClientRect().right <= innerWidth), true);
    }
    await page.getByText("Show full value").press("Enter");
    await page.getByText(prefix, {exact:true}).waitFor();
    const args = page.locator(".ps-agent-request-arguments").first();
    assert.equal(await args.getByText("Revision", {exact: true}).count(), 1);
    assert.equal(await args.getByText("content_id", {exact: true}).count(), 0);
    assert.equal(await page.getByRole("button", {name: "Approve", exact: true}).count(), 1);
    await Promise.all([reloaded(), page.getByRole("button", {name: "Approve", exact: true}).click()]);
    await page.getByRole("alert").filter({hasText: "Failed: revision_changed"}).waitFor();
    decision = {status:"unconfirmed"};
    await Promise.all([reloaded(), page.getByRole("button", {name:"Approve", exact:true}).click()]);
    await page.getByRole("alert").filter({hasText:"Check the article before retrying."}).waitFor();
    decision = {status: "rejected"};
    await page.getByPlaceholder("Reason for rejecting (optional)").fill("Wait for the photos");
    await Promise.all([reloaded(), page.getByRole("button", {name: "Reject", exact: true}).click()]);
    assert.deepEqual(writes, [
      {path: `/api/v1/agents/requests/${request.id}/approve`, body: {}},
      {path: `/api/v1/agents/requests/${request.id}/approve`, body: {}},
      {path: `/api/v1/agents/requests/${request.id}/reject`, body: {reason: "Wait for the photos"}},
    ]);
    assert.equal(lists[0], "limit=50&status=pending");
    await Promise.all([page.waitForRequest(item => item.url().includes("/api/v1/agents/requests?") && !item.url().includes("status=")),
      page.getByLabel("Show waiting requests only").uncheck()]);
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});

test("agent settings save the allowed hosts, the any-client opt-in and the connection lifetime", async () => {
  const {browser, page, errors} = await openDesk({session});
  const writes = [];
  let remote = true;
  try {
    await page.route(origin + "/api/v1/agents/settings", route => {
      if (route.request().method() === "GET") {
        return route.fulfill({json: {settings: {any_client: false, client_domains: ["claude.ai"], connection_lifetime_hours: 8, version: 3}, remote_mcp: remote}});
      }
      const body = route.request().postDataJSON();
      writes.push(body);
      return route.fulfill({json: {settings: {...body, version: body.version + 1}}});
    });
    await page.goto(origin + "/admin/settings/agents");
    await page.getByRole("heading", {name: "Agent settings", exact: true}).waitFor();
    const hosts = page.getByLabel("Allowed agent hosts");
    await hosts.waitFor();
    await page.getByText("Agents connect while the Agents module is on (Settings › Modules). Turning it off ends every connection.", {exact: true}).waitFor();
    assert.equal(await hosts.inputValue(), "claude.ai");
    await hosts.fill("claude.ai\n  vscode.dev \n");
    await page.getByRole("button", {name: "Save", exact: true}).click();
    await page.getByRole("status").filter({hasText: "Saved."}).waitFor();
    assert.deepEqual(writes, [{any_client: false, client_domains: ["claude.ai", "vscode.dev"], connection_lifetime_hours: 8, version: 3}]);
    assert.equal(await hosts.inputValue(), "claude.ai\nvscode.dev");
    await page.getByLabel("Allow any agent with an https client ID metadata document").check();
    const lifetime = page.getByLabel("Connection lifetime in hours");
    assert.equal(await lifetime.inputValue(), "8");
    await lifetime.fill("721");
    await page.getByRole("button", {name: "Save", exact: true}).click();
    assert.equal(writes.length, 1);
    await lifetime.fill("720");
    await page.getByRole("button", {name: "Save", exact: true}).click();
    await page.getByRole("status").filter({hasText: "Saved."}).waitFor();
    assert.deepEqual(writes[1], {any_client: true, client_domains: ["claude.ai", "vscode.dev"], connection_lifetime_hours: 720, version: 4});
    assert.equal(await lifetime.inputValue(), "720");
    remote = false;
    await page.goto(origin + "/admin/settings/agents");
    await page.getByText("Remote MCP is not configured for this site. Agents connect once an operator configures it.", {exact: true}).waitFor();
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
});
