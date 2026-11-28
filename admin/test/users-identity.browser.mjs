import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// Account identity in the desk with a mocked API: custom roles edited in the Roles matrix (a
// capability change asks before it signs holders out), an operator's authenticator reset for
// another account, the profile's provider link and recovery address, the recovery address
// confirmation page and the sign-in notice after a link.
const id = number => `30000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

async function serveDesk() {
  const {outputFiles} = await build({entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle: true, platform: "browser", format: "esm", jsx: "automatic", write: false});
  const server = createServer((request, response) => {
    if (request.url === "/admin/admin.css") {
      response.writeHead(200, {"Content-Type": "text/css"}).end(readFileSync(new URL("../dist/admin.css", import.meta.url)));
      return;
    }
    if (request.url === "/bundle.js") {
      response.writeHead(200, {"Content-Type": "application/javascript"}).end(outputFiles[0].text);
      return;
    }
    response.writeHead(200, {"Content-Type": "text/html"})
      .end('<link rel="stylesheet" href="/admin/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise((resolve, reject) => server.once("error", reject).listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  return {origin, close: () => { server.closeAllConnections(); return new Promise(resolve => server.close(resolve)); }};
}

const matrix = {
  capabilities: ["content.read_draft", "content.preview", "content.edit", "content.publish", "discussion.moderate", "forms.review", "site.manage_themes", "site.operate"],
  roles: [
    {id: "admin", label: "Administrator", scope: "site-wide", capabilities: ["content.read_draft", "content.preview", "content.edit", "content.publish", "discussion.moderate", "forms.review", "site.manage_themes", "site.operate"]},
    {id: "editor", label: "Editor", scope: "any", capabilities: ["content.read_draft", "content.preview", "content.edit", "discussion.moderate", "forms.review"]},
    {id: "publisher", label: "Publisher", scope: "any", capabilities: ["content.read_draft", "content.preview", "content.publish"]},
    {id: "translator", label: "Translator", scope: "locale", capabilities: ["content.read_draft", "content.preview", "content.edit"]},
  ],
};

test("operators edit custom roles and reset authenticators; holders link sign-in and confirm a recovery address", {timeout: 180_000}, async () => {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US", viewport: {width: 1440, height: 1000}});
    page.setDefaultTimeout(15_000);
    const member = {user_id: id(7), username: "marta", role: "custom:proof", version: 4, authenticator: true, linked_sign_in: false};
    const state = {
      signedIn: true, operatorAuthenticator: false,
      roles: [{id: "custom:proof", label: "Proofreader", capabilities: ["content.read_draft", "content.preview"], version: 1}],
      held: {"admin": 1, "custom:proof": 2},
      activity: [],
      recovery: {available: true, email: "old@example.org"},
    };
    const session = {site_id: id(1), user_id: id(2), username: "oksana", role: "admin", locale: "", can_edit: true, can_operate: true, public_origin: ""};
    const requests = [];
    const refuse = (route, status, type) => route.fulfill({status, json: {type: "urn:pressprout:problem:" + type, title: "Refused."}});
    const record = (action, details) => state.activity.unshift({id: id(100 + state.activity.length), action, created_at: "2026-11-28T10:00:00Z",
      actor_id: session.user_id, actor_username: "oksana", ...details});
    await page.route("https://accounts.example/**", route => route.fulfill({contentType: "text/html", body: "<title>Provider</title><h1>Provider sign-in</h1>"}));
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = decodeURIComponent(url.pathname);
      const method = request.method();
      const body = request.postDataJSON();
      const match = request.headers()["if-match"];
      requests.push({path, method, body, match, query: url.search});
      if (path === "/api/v1/session") {
        if (method === "POST") state.signedIn = true;
        return state.signedIn ? route.fulfill({json: session}) : route.fulfill({status: 401, json: {}});
      }
      if (method === "GET" && path === "/api/v1/federation") return route.fulfill({json: {enabled: true}});
      if (method === "GET" && path === "/api/v1/account-recovery") return route.fulfill({json: {enabled: true}});
      if (method === "POST" && path === "/api/v1/account-recovery/email/confirm") {
        return body.token === "a".repeat(42) + "A" ? route.fulfill({status: 204}) : refuse(route, 400, "recovery-link");
      }
      if (!state.signedIn) return route.fulfill({status: 401, json: {title: "Sign in with a valid account."}});
      const role = state.roles.find(entry => path === "/api/v1/roles/" + entry.id);
      switch (`${method} ${path}`) {
      case "GET /api/v1/content": case "GET /api/v1/types": case "GET /api/v1/session/export/fields": case "GET /api/v1/user-field-groups":
      case "GET /api/v1/session/sessions":
        return route.fulfill({json: {items: []}});
      case "GET /api/v1/users/capabilities": return route.fulfill({json: matrix});
      case "GET /api/v1/users/counts":
        return route.fulfill({json: {total: 3, roles: Object.entries(state.held).filter(([, count]) => count).map(([role, count]) => ({role, count}))}});
      case "GET /api/v1/users/roles": return route.fulfill({json: {items: state.roles}});
      case "POST /api/v1/users/roles": {
        const created = {...body, version: 1};
        state.roles.push(created);
        record("role.created", {role_id: created.id, details: {label: created.label, capabilities: created.capabilities}});
        return route.fulfill({status: 201, json: created});
      }
      case "GET /api/v1/users/activity": return route.fulfill({json: {items: state.activity}});
      case "GET /api/v1/users/" + member.user_id: return route.fulfill({json: member});
      case "GET /api/v1/users/" + member.user_id + "/grant-history":
        return route.fulfill({json: {items: [{version: 1, actor_id: session.user_id, changed_at: "2026-11-28T09:00:00Z", before: {role: ""}, after: {role: "custom:proof"}}]}});
      case "DELETE /api/v1/users/" + member.user_id + "/authenticator":
        if (body.password !== "operator secret password" || body.code !== "246810") return refuse(route, 403, "password-check");
        Object.assign(member, {authenticator: false, version: member.version + 1});
        record("account.authenticator_reset", {user_id: member.user_id, username: "marta", details: {notified: true}});
        return route.fulfill({json: {notified: true}});
      case "GET /api/v1/session/authenticator": return route.fulfill({json: {available: true, enabled: state.operatorAuthenticator}});
      case "GET /api/v1/session/federation": return route.fulfill({json: {enabled: true, linked: false, social_providers: ["github"]}});
      case "POST /api/v1/session/federation/link":
        if (body.password !== "holder secret password") return refuse(route, 403, "password-check");
        return route.fulfill({json: {authorization_url: "https://accounts.example/authorize?state=fixture"}});
      case "GET /api/v1/session/recovery-email": return route.fulfill({json: state.recovery});
      case "PUT /api/v1/session/recovery-email":
        if (body.password !== "holder secret password") return refuse(route, 403, "password-check");
        state.recovery = {...state.recovery, pending: {email: body.email, expires_at: "2026-11-29T10:00:00Z"}};
        return route.fulfill({status: 202, json: {pending: state.recovery.pending}});
      }
      if (role && method === "PUT") {
        if (match !== `"${role.version}"`) return refuse(route, 412, "stale");
        const changed = JSON.stringify(body.capabilities) !== JSON.stringify(role.capabilities);
        Object.assign(role, body, {version: role.version + 1});
        record("role.updated", {role_id: role.id, details: {label: role.label, capabilities: role.capabilities, signed_out: changed ? state.held[role.id] ?? 0 : 0}});
        return route.fulfill({json: {...role, signed_out: changed ? state.held[role.id] ?? 0 : 0}});
      }
      if (role && method === "DELETE") {
        if (state.held[role.id]) return refuse(route, 409, "role-in-use");
        if (match !== `"${role.version}"`) return refuse(route, 412, "stale");
        state.roles = state.roles.filter(entry => entry !== role);
        record("role.deleted", {role_id: role.id, details: {label: role.label, capabilities: role.capabilities}});
        return route.fulfill({status: 204});
      }
      return route.fulfill({status: 404, json: {title: "Unexpected request."}});
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const last = (path, method) => requests.findLast(request => request.path === path && request.method === method);

    // Roles: add a role in its own column.
    await page.goto(desk.origin + "/admin/users/roles");
    await page.getByRole("heading", {name: "Roles", exact: true}).waitFor();
    await page.getByRole("columnheader", {name: /Proofreader/}).getByRole("link", {name: "2 users"}).waitFor();
    await button("Add role").click();
    const editor = page.getByRole("group", {name: "New role"});
    await page.getByRole("textbox", {name: "Role name"}).fill("Fact Checker");
    assert.equal(await page.getByRole("textbox", {name: "Role ID after custom:"}).inputValue(), "fact-checker");
    assert.equal(await page.getByRole("checkbox", {name: "Manage users and settings for Fact Checker"}).count(), 0);
    await page.getByRole("checkbox", {name: "Preview drafts for Fact Checker"}).check();
    assert.equal(await page.getByRole("checkbox", {name: "Read drafts for Fact Checker"}).isDisabled(), true);
    await editor.getByRole("button", {name: "Add role"}).click();
    await page.getByText("Role Fact Checker added.").waitFor();
    assert.deepEqual(last("/api/v1/users/roles", "POST").body,
      {id: "custom:fact-checker", label: "Fact Checker", capabilities: ["content.read_draft", "content.preview"]});
    await page.getByRole("columnheader", {name: /Fact Checker/}).waitFor();

    // A new name keeps the holders signed in, so it saves without asking.
    await button("Edit the role Proofreader").click();
    await page.getByRole("textbox", {name: "Role name"}).fill("Proof reader");
    await button("Save role").click();
    await page.getByText("Role Proof reader saved.").waitFor();
    assert.equal(last("/api/v1/roles/custom:proof", "PUT").match, '"1"');

    // A capability change signs out the role's holders: the screen asks first.
    await button("Edit the role Proof reader").click();
    await page.getByText("2 accounts hold this role.", {exact: false}).waitFor();
    await page.getByRole("checkbox", {name: "Publish for Proof reader"}).check();
    await button("Save role").click();
    await page.getByText("Save Proof reader? Everyone holding it is signed out and signs in again with the new capabilities.").waitFor();
    const puts = requests.filter(request => request.method === "PUT").length;
    await button("Keep editing").click();
    assert.equal(requests.filter(request => request.method === "PUT").length, puts);
    await button("Save role").click();
    await button("Save and sign them out").click();
    await page.getByText("Role Proof reader saved. 2 accounts were signed out.").waitFor();
    assert.deepEqual(last("/api/v1/roles/custom:proof", "PUT").body,
      {label: "Proof reader", capabilities: ["content.read_draft", "content.preview", "content.publish"]});
    assert.equal(last("/api/v1/roles/custom:proof", "PUT").match, '"2"');

    // A role that accounts hold cannot be deleted; an unused one can.
    await button("Delete the role Proof reader").click();
    await page.getByText("Give those accounts another role before you delete Proof reader.", {exact: false}).waitFor();
    assert.equal(last("/api/v1/roles/custom:proof", "DELETE"), undefined);
    await button("Cancel").click();
    await button("Delete the role Fact Checker").click();
    await button("Delete role").click();
    await page.getByText("Role Fact Checker deleted.").waitFor();
    assert.equal(last("/api/v1/roles/custom:fact-checker", "DELETE").match, '"1"');
    await page.getByText("Role changes", {exact: true}).click();
    const changes = page.locator(".ps-users-activity");
    await changes.getByText("Deleted the role Fact Checker").waitFor();
    await changes.getByText("Created the role Fact Checker").waitFor();
    assert.ok(requests.some(request => request.path === "/api/v1/users/activity" && request.query.includes("kind=role")));

    // Authenticator reset: an operator without an authenticator is sent to their profile first.
    await page.goto(desk.origin + "/admin/users/" + member.user_id);
    await page.getByRole("heading", {name: "Edit user marta"}).waitFor();
    await page.locator(".ps-users-reset > summary").click();
    await page.getByText("Set up an authenticator on your own profile first.", {exact: false}).waitFor();
    state.operatorAuthenticator = true;
    await page.reload();
    await page.locator(".ps-users-reset > summary").click();
    await page.getByLabel("Your password", {exact: true}).fill("operator secret password");
    await page.getByLabel("Code from your authenticator", {exact: true}).fill("135791");
    await page.locator(".ps-users-reset").getByRole("button", {name: "Reset authenticator"}).click();
    await page.getByText("Check your password and authenticator code and try again.").waitFor();
    await page.getByLabel("Code from your authenticator", {exact: true}).fill("246810");
    await page.locator(".ps-users-reset").getByRole("button", {name: "Reset authenticator"}).click();
    await page.getByText("Authenticator turned off for marta. All their sessions ended.").waitFor();
    await page.getByText("A notice went to their recovery address.").first().waitFor();
    await page.locator(".ps-users-reset").waitFor({state: "detached"});
    await page.getByText("No authenticator", {exact: true}).waitFor();
    // The first grant of an account added in the desk reads as such.
    await page.getByText("Grant history", {exact: true}).click();
    await page.getByText("Account added with Proof reader · All languages · All articles").waitFor();

    // Profile: a link that came back taken is explained; a new link goes to the provider.
    await page.goto(desk.origin + "/admin/profile?link=taken");
    await page.getByText("That identity is already linked to another account on this site.", {exact: false}).waitFor();
    // Recovery address: a new one waits for its confirmation link.
    await page.getByText("old@example.org", {exact: true}).waitFor();
    await page.getByText("Change the recovery address", {exact: true}).click();
    const recovery = page.getByRole("region", {name: "Account recovery"});
    await recovery.getByLabel("New address", {exact: true}).fill("new@example.org");
    await recovery.locator(".ps-users-link-zone").getByLabel("Password", {exact: true}).fill("wrong password value");
    await button("Send confirmation link").click();
    await page.getByText("Check your current password and try again.").waitFor();
    await recovery.locator(".ps-users-link-zone").getByLabel("Password", {exact: true}).fill("holder secret password");
    await button("Send confirmation link").click();
    await page.getByText("We sent a confirmation link to new@example.org. The address is used once you open the link.").waitFor();
    await page.getByText("Waiting for confirmation: new@example.org.", {exact: false}).waitFor();
    assert.deepEqual(last("/api/v1/session/recovery-email", "PUT").body, {password: "holder secret password", email: "new@example.org"});

    const linked = page.getByRole("region", {name: "Linked sign-in"});
    await linked.getByLabel("Password", {exact: true}).fill("holder secret password");
    await linked.getByRole("button", {name: "Link a GitHub account"}).click();
    await page.waitForURL("https://accounts.example/authorize?state=fixture");
    assert.deepEqual(last("/api/v1/session/federation/link", "POST").body, {password: "holder secret password", provider: "github"});

    // The confirmation link asks for a click, then confirms without a session.
    state.signedIn = false;
    await page.goto(desk.origin + "/admin/#confirm-recovery-email=" + "a".repeat(42) + "A");
    await page.getByRole("heading", {name: "Confirm your recovery address"}).waitFor();
    assert.equal(new URL(page.url()).hash, "");
    await button("Confirm this address").click();
    await page.getByText("Recovery address confirmed. Password reset links go to it from now on.").waitFor();
    await page.goto(desk.origin + "/admin/#confirm-recovery-email=" + "b".repeat(42) + "A");
    await button("Confirm this address").click();
    await page.getByText("This confirmation link is invalid or has expired.", {exact: false}).waitFor();

    // After a successful link the desk returns to sign-in with a notice.
    await page.goto(desk.origin + "/admin/?signin=linked");
    await page.getByText("Linked sign-in added. Sign in again with your password or your organization.").waitFor();
    assert.equal(new URL(page.url()).search, "");
  } finally {
    await browser?.close();
    await desk.close();
  }
});
