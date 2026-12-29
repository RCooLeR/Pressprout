import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// Users and roles with a mocked API: the list with role views, search and a bulk role change; Add
// user; Edit user with validation, several grants, concurrent edits, the leave guard and access
// changes; Roles with network sites.
const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const changedAt = "2026-11-24T12:00:00Z";
const capabilities = ["content", "seo", "publish", "media", "menus", "taxonomy", "discussion", "forms", "themes", "analytics", "downloads", "users", "settings"];
const builtIn = [
  {id: "admin", label: "Administrator", scope: "site-wide", capabilities},
  {id: "editor", label: "Editor", scope: "any", capabilities: ["content", "seo", "media", "taxonomy", "discussion", "forms"]},
  {id: "publisher", label: "Publisher", scope: "any", capabilities: ["publish"]},
  {id: "translator", label: "Translator", scope: "locale", capabilities: ["content", "seo"]},
];
const customRoles = [
  {id: "custom:desk", label: "Desk editor", capabilities: ["content"], version: 1},
  {id: "custom:newsletter", label: "Newsletter editor", capabilities: ["seo"], version: 1},
];

// One entry of an account's grants, for every garden and content type.
const siteGrant = (role, ...locales) => ({role, all_gardens: true, all_locales: !locales.length, ...(locales.length ? {locales} : {}), all_types: true});
// An account's access as the server answers it: the grants, with the first one's role and language beside them.
const access = ({grants, role, locale}) => {
  const list = grants ?? [siteGrant(role, ...(locale ? [locale] : []))];
  return {role: list[0]?.role ?? "", ...(list[0]?.locales ? {locale: list[0].locales[0]} : {}), grants: list};
};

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

// The mocked site: accounts, grant writes with versions, history, roles, counts and network sites.
function siteAPI(page, state) {
  const requests = [];
  return {requests, ready: page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const query = Object.fromEntries(url.searchParams);
    const {pathname: path} = url;
    const method = request.method();
    const body = request.postDataJSON();
    requests.push({path, method, query, version: request.headers()["if-match"], body});
    if (path === "/api/v1/session") return state.signedIn ? route.fulfill({json: state.session}) : route.fulfill({status: 401, json: {}});
    if (path === "/api/v1/content" || path === "/api/v1/types") return route.fulfill({json: {items: []}});
    if (path === "/api/v1/session/authenticator") return route.fulfill({json: {available: false, enabled: false}});
    if (path === "/api/v1/users" && method === "GET") {
      let rows = [...state.users.values()].sort((a, b) => a.username.localeCompare(b.username));
      if (query.role) rows = rows.filter(user => user.role === query.role);
      if (query.q) rows = rows.filter(user => [user.username, user.display_name].some(text => text?.toLowerCase().includes(query.q.toLowerCase())));
      if (query.prefix) rows = rows.filter(user => user.username.startsWith(query.prefix.toLowerCase()));
      if (query.after) rows = rows.filter(user => user.username > query.after);
      const limit = Number(query.limit ?? 50);
      return route.fulfill({json: {items: rows.slice(0, limit), next: rows.length > limit ? rows[limit - 1].username : undefined}});
    }
    if (path === "/api/v1/users" && method === "POST") {
      if (state.createFault) return route.fulfill({status: state.createFault.status, json: {type: "urn:pressprout:problem:" + state.createFault.type, title: "Refused."}});
      const user = {user_id: id(90), username: body.username.toLowerCase(), ...access(body), version: 1};
      state.users.set(user.user_id, {...user, authenticator: false, linked_sign_in: false});
      return route.fulfill({status: 201, json: user});
    }
    if (path === "/api/v1/users/counts") {
      const roles = new Map();
      for (const user of state.users.values()) roles.set(user.role, (roles.get(user.role) ?? 0) + 1);
      return route.fulfill({json: {total: state.users.size, roles: [...roles].sort().map(([role, count]) => ({role, count}))}});
    }
    if (path === "/api/v1/users/capabilities") return route.fulfill({json: {capabilities, roles: builtIn}});
    if (path === "/api/v1/users/roles") return route.fulfill({json: query.after ? {items: customRoles.slice(1)} : {items: customRoles.slice(0, 1), next: customRoles[0].id}});
    if (path === "/api/v1/network/sites") return route.fulfill({json: {items: state.sites}});
    if (path === "/api/v1/account-recovery") return state.recovery ? route.fulfill({json: {enabled: true}}) : route.fulfill({status: 404, json: {}});
    const [, userID, action] = path.match(/^\/api\/v1\/users\/([^/]+)(?:\/(grant|grant-history|password-reset))?$/) ?? [];
    if (action === "password-reset" && method === "POST") {
      state.resets = (state.resets ?? 0) + 1;
      return state.resets === 1 ? route.fulfill({status: 202, json: {sent: true}})
        : route.fulfill({status: 409, json: {type: "urn:pressprout:problem:reset-pending", title: "Pending."}});
    }
    if (userID && !action) {
      const user = state.users.get(userID);
      return user ? route.fulfill({json: user}) : route.fulfill({status: 404, json: {title: "Not found."}});
    }
    if (action === "grant-history") {
      const entries = state.changes.get(userID) ?? [];
      const eligible = query.before ? entries.filter(change => change.version < Number(query.before)) : entries;
      return route.fulfill({json: {items: eligible.slice(0, 1), next: eligible.length > 1 ? String(eligible[0].version) : undefined}});
    }
    if (action === "grant" && method === "PUT") {
      if (state.pendingWrite) await state.pendingWrite;
      if (state.writeFault) return route.fulfill({status: state.writeFault, json: {title: "Grant rejected."}});
      const saved = state.users.get(userID);
      if (request.headers()["if-match"] !== `"${saved.version}"`) return route.fulfill({status: 412, json: {title: "Grant changed."}});
      const updated = {user_id: userID, username: saved.username, version: saved.version + 1, ...access(body)};
      state.changes.set(userID, [{version: updated.version, actor_id: id(1), changed_at: changedAt,
        before: {role: saved.role, locale: saved.locale}, after: body}, ...(state.changes.get(userID) ?? [])]);
      state.users.set(userID, {...updated, authenticator: saved.authenticator, linked_sign_in: saved.linked_sign_in});
      return route.fulfill({json: updated});
    }
    return route.fulfill({status: 404, json: {title: "Unexpected request."}});
  })};
}

function fixture() {
  const admin = {user_id: id(1), username: "admin", role: "admin", version: 1, authenticator: true, linked_sign_in: false};
  const editor = {user_id: id(2), username: "edit_name", role: "editor", version: 2, authenticator: false, linked_sign_in: true};
  const translator = {user_id: id(3), username: "olena", role: "translator", locale: "uk", version: 4, authenticator: false, linked_sign_in: false};
  const oldChange = {version: 1, actor_id: id(1), changed_at: changedAt, before: {role: "translator", locale: "uk"}, after: {role: "editor"}};
  return {
    admin, editor, translator, signedIn: true,
    session: {site_id: id(50), user_id: admin.user_id, username: admin.username, role: "admin", capabilities:["content","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],  can_manage_network: true, public_origin: "",
      site_languages: {default: "en", locales: ["en", "uk"], trailing_slash: true}},
    users: new Map([admin, editor, translator].map(user => [user.user_id, user])),
    changes: new Map([[editor.user_id, [{...oldChange, version: 2}, oldChange]]]),
    sites: [
      {site_id: id(50), display_name: "Garden Commons", public_origin: "https://garden.example", desk_origin: "https://desk.garden.example", version: 1},
      {site_id: id(51), display_name: "Seed Library", public_origin: "https://seeds.example", desk_origin: "https://desk.seeds.example", version: 1},
      {site_id: id(52), display_name: "Allotments", public_origin: "https://allotments.example", desk_origin: "https://desk.allotments.example", version: 1, provision_state: "pending"},
    ],
  };
}

async function withDesk(run) {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US", viewport: {width: 1440, height: 1000}});
    page.setDefaultTimeout(15_000);
    await run(page, desk.origin);
  } finally {
    await browser?.close();
    await desk.close();
  }
}

test("operators filter users by role, search them and change roles in bulk", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = fixture();
  state.session = {...state.session, capabilities: state.session.capabilities.filter(capability => capability !== "users"), can_manage_network: false};
  const {requests, ready} = siteAPI(page, state);
  await ready;
  const button = name => page.getByRole("button", {name, exact: true});
  const views = page.getByRole("list", {name: "Filter users by role"});
  const rows = () => page.locator(".rc-list-table tbody tr").filter({has: page.locator(".ps-users-name")});

  await page.goto(origin + "/admin/");
  await menuEntry(page, "All articles").waitFor();
  assert.equal(await menuEntry(page, "All users").count(), 0);
  await menuEntry(page, "Profile").waitFor({state: "attached"});
  assert.equal(requests.some(request => request.path.startsWith("/api/v1/users")), false);

  state.session = fixture().session;
  await page.goto(origin + "/admin/");
  await openMenuEntry(page, "All users");
  await page.getByRole("heading", {name: "Users", exact: true}).waitFor();
  await views.getByRole("link", {name: "All (3)"}).waitFor();
  await views.getByRole("link", {name: "Translator (1)"}).waitFor();
  assert.equal(await rows().count(), 3);
  await page.getByText("Password only").first().waitFor();

  await views.getByRole("link", {name: "Editor (1)"}).click();
  await page.waitForURL(/\/admin\/users\?role=editor$/);
  await page.getByRole("link", {name: "edit_name", exact: true}).waitFor();
  assert.equal(await rows().count(), 1);
  assert.equal(requests.findLast(request => request.path === "/api/v1/users")?.query.role, "editor");

  await views.getByRole("link", {name: "All (3)"}).click();
  await page.getByRole("searchbox", {name: "Search users"}).fill("ol");
  await page.getByRole("search").getByRole("button", {name: "Search users"}).click();
  await page.waitForURL(/s=ol/);
  await page.getByText("Search results for “ol”").waitFor();
  await page.getByRole("link", {name: "olena", exact: true}).waitFor();
  assert.equal(requests.findLast(request => request.path === "/api/v1/users")?.query.q, "ol");
  state.translator.display_name = "Олена Петренко";
  await page.getByRole("searchbox", {name:"Search users"}).fill("Петренко");
  await page.getByRole("search").getByRole("button", {name:"Search users"}).click();
  await page.getByText("Олена Петренко").waitFor();
  assert.equal(await page.getByRole("link", {name:"View owned articles"}).getAttribute("href"), "/admin/articles?author=" + state.translator.user_id);
  assert.equal(await rows().count(), 1);

  // Bulk: the operator's own account is skipped, a translator needs a language.
  await views.getByRole("link", {name: "All (3)"}).click();
  await page.getByRole("link", {name: "olena", exact: true}).waitFor();
  await page.getByRole("checkbox", {name: "Select all"}).check();
  await page.getByRole("combobox", {name: "Bulk actions"}).selectOption({label: "Change role to Translator"});
  await page.locator(".rc-bulk-actions").getByRole("button", {name: "Apply"}).click();
  const notice = page.locator(".rc-notice").filter({hasText: "Changed 0 accounts to Translator."});
  await notice.waitFor();
  await notice.getByText("Your own account was left unchanged.").waitFor();
  await notice.getByText("These accounts need a language to become translators: edit_name").waitFor();
  assert.equal(requests.filter(request => request.method === "PUT").length, 0);

  await page.getByRole("checkbox", {name: "Select edit_name"}).check();
  await page.getByRole("checkbox", {name: "Select olena"}).check();
  await page.getByRole("combobox", {name: "Bulk actions"}).selectOption({label: "Change role to Publisher"});
  await page.locator(".rc-bulk-actions").getByRole("button", {name: "Apply"}).click();
  await page.locator(".rc-notice").filter({hasText: "Changed 2 accounts to Publisher."}).waitFor();
  const writes = requests.filter(request => request.method === "PUT");
  assert.deepEqual(writes.map(write => [write.path, write.version, write.body]), [
    [`/api/v1/users/${state.editor.user_id}/grant`, '"2"', {role: "publisher"}],
    [`/api/v1/users/${state.translator.user_id}/grant`, '"4"', {role: "publisher", locale: "uk"}],
  ]);
  await views.getByRole("link", {name: "Publisher (2)"}).waitFor();
  await auditExpandedLayout(page, "Users list after a bulk role change");

  await page.locator(".rc-list-table").getByRole("link", {name: "Edit olena"}).click();
  await page.waitForURL(new RegExp(`/admin/users/${state.translator.user_id}$`));
  await page.getByRole("heading", {name: "Edit user olena", exact: true}).waitFor();
}));

test("the user list keeps its bulk actions inside a phone screen in English and French", {timeout: 60_000}, async () => withDesk(async (page, origin) => {
  await siteAPI(page, fixture()).ready;
  await page.setViewportSize({width: 390, height: 844});
  for (const language of ["en", "fr"]) {
    await page.addInitScript(value => localStorage.setItem("pressprout.desk.language", value), language);
    await page.goto(origin + "/admin/users");
    const actions = page.locator(`html[lang="${language}"] .rc-bulk-actions select`).first();
    await actions.waitFor();
    const box = await actions.boundingBox();
    assert.ok(box.x >= 0 && box.x + box.width <= 390, `${language}: ${JSON.stringify(box)}`);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), 390, language);
  }
}));

test("operators add a user with a generated password and a valid grant", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = fixture();
  const {requests, ready} = siteAPI(page, state);
  await ready;
  const field = name => page.getByLabel(name, {exact: true});
  const submit = page.locator("form").getByRole("button", {name: "Add user", exact: true});
  await page.goto(origin + "/admin/users/new");
  await page.getByRole("heading", {name: "Add user", exact: true}).waitFor();
  await field("Username (required)").fill("-bad");
  await submit.click();
  await page.getByText("Enter a valid username.").waitFor();
  await field("Username (required)").fill("New.Writer");
  await field("Password (required)").fill("short");
  await submit.click();
  await page.getByText("The password is too short or too long.").waitFor();
  await page.getByRole("button", {name: "Generate password"}).click();
  const generated = await field("Password (required)").inputValue();
  assert.equal(generated.length, 24);
  assert.equal(await field("Password (required)").getAttribute("type"), "text");
  await page.getByRole("combobox", {name: "Role"}).selectOption("translator");
  await submit.click();
  await page.getByText("Select at least one language.").waitFor();
  assert.equal(requests.some(request => request.method === "POST"), false);
  await page.getByRole("checkbox", {name: "uk", exact: true}).check();
  state.createFault = {status: 409, type: "username-taken"};
  await submit.click();
  await page.getByText("Another account uses this username. Choose another one.").waitFor();
  state.createFault = undefined;
  await submit.click();
  await page.waitForURL(new RegExp(`/admin/users/${id(90)}\\?added=1$`));
  await page.getByText("User added.").waitFor();
  await page.getByRole("heading", {name: "Edit user new.writer", exact: true}).waitFor();
  const post = requests.find(request => request.method === "POST");
  assert.deepEqual(post.body, {username: "New.Writer", password: generated, grants: [siteGrant("translator", "uk")]});
}));

test("operators invite a user by email and mail an account a reset link", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = {...fixture(), recovery: true};
  const {requests, ready} = siteAPI(page, state);
  await ready;
  const field = name => page.getByLabel(name, {exact: true});
  await page.goto(origin + "/admin/users/new");
  await page.getByRole("heading", {name: "Add user", exact: true}).waitFor();
  const invite = page.getByRole("radio", {name: "Email an invitation to choose a password"});
  await invite.waitFor();
  assert.equal(await invite.isChecked(), true);
  assert.equal(await field("Password (required)").count(), 0);
  const submit = page.locator("form").getByRole("button", {name: "Add user and send invitation", exact: true});
  await field("Username (required)").fill("newcomer");
  await field("Email (required)").fill("not an address");
  await submit.click();
  await page.getByText("Enter one email address such as name@example.org.").waitFor();
  assert.equal(requests.some(request => request.method === "POST"), false);
  await field("Email (required)").fill("newcomer@example.org");
  await submit.click();
  await page.waitForURL(new RegExp(`/admin/users/${id(90)}\\?added=1&invited=1$`));
  await page.getByText("User added. The invitation email is on its way; its link works for 72 hours.").waitFor();
  const post = requests.find(request => request.method === "POST" && request.path === "/api/v1/users");
  assert.equal(post.body.invite_email, "newcomer@example.org");
  assert.equal("password" in post.body, false);
  const send = page.getByRole("button", {name: "Send password reset link"});
  await send.click();
  await page.getByText("Reset link sent.").waitFor();
  await send.click();
  await page.getByText("An invitation or password reset link still works. Ask them to check their mail.").waitFor();
  assert.equal(requests.filter(request => request.path === `/api/v1/users/${id(90)}/password-reset`).length, 2);
}));

test("operators edit a grant, resolve concurrent edits and lose access cleanly", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = fixture();
  const {requests, ready} = siteAPI(page, state);
  await ready;
  const button = name => page.getByRole("button", {name, exact: true});
  const role = page.getByRole("combobox", {name: "Role", exact: true});
  const ukrainian = page.getByRole("checkbox", {name: "uk", exact: true});
  const save = button("Save access");
  const writes = () => requests.filter(request => request.method === "PUT");

  await page.goto(origin + "/admin/users/" + state.editor.user_id);
  await page.getByRole("heading", {name: "Edit user edit_name", exact: true}).waitFor();
  await page.getByText("Linked sign-in", {exact: true}).waitFor();
  await role.locator("option", {hasText: "Newsletter editor"}).waitFor({state: "attached"});
  await role.selectOption("translator");
  await save.click();
  await page.getByText("Select at least one language.").waitFor();
  assert.equal(writes().length, 0);
  await ukrainian.check();
  await role.selectOption("custom:desk");

  await page.getByText("Grant history", {exact: true}).click();
  await button("Load more grant history").click();
  await page.getByText("From Translator · uk", {exact: true}).last().waitFor();
  await auditExpandedLayout(page, "Edit user with grant history");

  // Another operator saved first: the save is refused until the reader reloads the grant.
  state.users.set(state.editor.user_id, {...state.users.get(state.editor.user_id), ...access({role: "publisher"}), version: 3});
  await save.click();
  await page.getByText("This grant changed since you opened it.", {exact: false}).waitFor();
  assert.equal(await save.isDisabled(), true);
  assert.equal(writes().length, 1);
  await button("Reload current grant").click();
  await page.getByText("Current grant loaded. Review it before making changes.").waitFor();
  assert.equal(await role.inputValue(), "publisher");
  assert.equal(await page.getByRole("radio", {name: "All languages", exact: true}).isChecked(), true);
  assert.equal(await ukrainian.count(), 0);

  // Unsaved changes ask before leaving; a write in flight keeps the screen.
  await role.selectOption("custom:desk");
  await page.getByRole("radio", {name: "Selected languages", exact: true}).check();
  await ukrainian.check();
  const confirm = page.waitForEvent("dialog");
  const leaving = openMenuEntry(page, "All articles");
  await (await confirm).dismiss();
  await leaving;
  assert.equal(await role.inputValue(), "custom:desk");
  // A second grant adds to the first; both are saved together.
  await button("+ Add grant").click();
  await role.nth(1).selectOption("publisher");
  await page.getByLabel("End date (optional)", {exact: true}).nth(1).fill("2035-12-31");
  let finishWrite;
  state.pendingWrite = new Promise(resolve => { finishWrite = resolve; });
  const submitted = page.waitForRequest(request => request.method() === "PUT");
  await save.click();
  await submitted;
  await openMenuEntry(page, "All articles");
  await page.getByRole("heading", {name: "Edit user edit_name", exact: true}).waitFor();
  assert.equal(await save.isDisabled(), true);
  finishWrite();
  state.pendingWrite = undefined;
  await page.getByText("Access saved.", {exact: true}).waitFor();
  assert.equal(writes().at(-1).version, '"3"');
  assert.deepEqual(writes().at(-1).body, {grants: [siteGrant("custom:desk", "uk"), {...siteGrant("publisher"), ends_at: "2036-01-01T00:00:00Z"}]});
  // Access stops as the next day begins; the history names the last day, as the form does.
  await page.getByText("To Desk editor · uk; Publisher · All languages · Through 2035-12-31", {exact: true}).waitFor();

  // The operator's own account: the last administrator stays, a saved change signs out.
  await page.goto(origin + "/admin/users/" + state.admin.user_id);
  await page.getByText("This is your account.", {exact: false}).waitFor();
  await role.selectOption("editor");
  state.writeFault = 409;
  await save.click();
  await page.getByText("The site must keep a site-wide administrator.", {exact: false}).waitFor();
  state.writeFault = 0;
  await save.click();
  await page.getByRole("alert").filter({hasText: "Your grant was saved. Sign in again"}).waitFor();
  await page.getByLabel("Username", {exact: true}).waitFor();

  state.session = fixture().session;
  await page.goto(origin + "/admin/users/" + state.translator.user_id);
  await role.selectOption("publisher");
  state.writeFault = 403;
  await save.click();
  await page.getByRole("alert").filter({hasText: "Your access to manage users changed."}).waitFor();
  await page.goto(origin + "/admin/users/" + id(77));
  await page.getByText("This account does not exist on this site.").waitFor();
}));

test("the roles screen reads the policy from the server and links network sites", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = fixture();
  const {ready} = siteAPI(page, state);
  await ready;
  await page.goto(origin + "/admin/users/roles");
  const matrix = page.getByRole("table", {name: "Capabilities by role"});
  await matrix.waitFor();
  await matrix.getByRole("columnheader", {name: /Newsletter editor custom/}).waitFor();
  await matrix.getByRole("link", {name: "1 user"}).first().waitFor();
  await matrix.getByRole("link", {name: "No users"}).first().waitFor();
  const publish = matrix.getByRole("row", {name: /^Publish/});
  assert.deepEqual(await publish.locator("td").evaluateAll(cells => cells.map(cell => cell.querySelector("[aria-label='Yes']") ? "yes" : "no")),
    ["yes", "no", "yes", "no", "no", "no"]);
  await matrix.getByRole("cell", {name: "One language required"}).waitFor();
  const sites = page.locator(".ps-users-sites");
  await sites.getByRole("link", {name: "All users"}).waitFor();
  assert.equal(await sites.getByRole("link", {name: "Manage users on Seed Library"}).getAttribute("href"), "https://desk.seeds.example/admin/users");
  await sites.getByText("Not ready yet").waitFor();
  await auditExpandedLayout(page, "Roles and network sites");
}));

test("staff can save a Unicode directory name without changing the username", {timeout: 120_000}, async () => withDesk(async (page, origin) => {
  const state = fixture();
  await siteAPI(page, state).ready;
  let stored = {display_name:"", version:0};
  await page.route("**/api/v1/session/display-name", route => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      assert.equal(body.expected_version, stored.version);
      stored = {display_name:body.display_name, version:stored.version+1};
    }
    return route.fulfill({json:stored});
  });
  await page.goto(origin + "/admin/profile");
  await page.getByText("Staff display name", {exact:true}).click();
  await page.getByLabel("Staff display name", {exact:true}).fill("Олена Петренко");
  await page.getByRole("button", {name:"Save display name"}).click();
  await page.getByText("Display name saved.").waitFor();
  assert.equal(stored.display_name,"Олена Петренко");
  assert.equal(await page.getByLabel("Username", {exact:true}).inputValue(), state.session.username);
}));
