import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry} from "./desk-menu.mjs";

// The profile screen with a mocked API: every reader reaches it from the account menu; sessions
// end elsewhere; password, authenticator and linked sign-in changes recheck the password and
// return to sign-in with a notice.
const id = number => `20000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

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

test("Profile keeps unlinking available and retries direct linking with Google only", {timeout: 90_000}, async () => {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(15_000);
    let linked = true;
    await page.route("**/api/v1/**", route => {
      switch (new URL(route.request().url()).pathname) {
      case "/api/v1/session":
        return route.fulfill({json: {site_id: id(1), user_id: id(2), username: "editor", role: "editor", capabilities: ["content"]}});
      case "/api/v1/session/federation":
        return route.fulfill({json: linked ? {enabled: false, linked} :
          {enabled: true, linked, direct_provider: "google", social_providers: ["google"]}});
      case "/api/v1/types": case "/api/v1/content": case "/api/v1/session/sessions": case "/api/v1/session/export/fields":
        return route.fulfill({json: {items: []}});
      default:
        return route.fulfill({status: 404, json: {title: "Unavailable"}});
      }
    });
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(desk.origin + "/admin/profile#profile-security");
    await page.getByText("Linked, provider unavailable").waitFor().catch(error => { throw new Error(errors.join(", ") || error.message); });
    assert.equal(await page.getByText("You can sign in with your organization or a social account.").count(), 0);
    await page.getByText("Unlink the account", {exact: true}).click();
    await page.getByRole("button", {name: "Unlink", exact: true}).waitFor();
    linked = false;
    await page.goto(desk.origin + "/admin/profile?link=failed");
    await page.getByRole("button", {name: "Link a Google account"}).waitFor();
    assert.equal(await page.getByRole("button", {name: "Link your organization account"}).count(), 0);
    await page.locator(".ps-users-link-zone").getByLabel("Password", {exact: true}).waitFor();
  } finally {
    await browser?.close();
    await desk.close();
  }
});

test("readers manage their own password, authenticator, sessions and linked sign-in", {timeout: 120_000}, async () => {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US", viewport: {width: 1440, height: 1000}});
    page.setDefaultTimeout(15_000);
    const state = {
      signedIn: true, authenticator: {available: true, enabled: true, recovery_codes_remaining: 2}, linked: true,
      bulkAttempts: 0,
      sessions: [
        {id: "current", signed_in_at: "2026-11-28T09:12:00Z", expires_at: "2026-11-28T17:12:00Z", current: true},
        {id: "phone", signed_in_at: "2026-11-28T06:05:25Z", expires_at: "2026-11-28T14:05:25Z", current: false},
        {id: "laptop", signed_in_at: "2026-11-28T06:05:00Z", expires_at: "2026-11-28T14:05:00Z", current: false},
      ],
    };
    const session = {site_id: id(1), user_id: id(2), username: "olena", role: "translator", locale: "uk", capabilities:["content"],  public_origin: ""};
    const requests = [];
    const newCodes = ["abcde-fghjk", "bcdef-ghjkm", "cdefg-hjkmn", "defgh-jkmnp", "efghj-kmnpq", "fghjk-mnpqr", "ghjkm-npqrs", "hjkmn-pqrst", "jkmnp-qrstu", "kmnpq-rstuv"];
    const refuse = (route, status, type) => route.fulfill({status, json: {type: "urn:pressprout:problem:" + type, title: "Refused."}});
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const {pathname: path} = new URL(request.url());
      const method = request.method();
      const body = request.postDataJSON();
      requests.push({path, method, body});
      if (path === "/api/v1/session") {
        if (method === "POST") state.signedIn = true;
        return state.signedIn ? route.fulfill({json: session}) : route.fulfill({status: 401, json: {}});
      }
      if (!state.signedIn) return route.fulfill({status: 401, json: {title: "Sign in with a valid account."}});
      switch (`${method} ${path}`) {
      case "GET /api/v1/content": case "GET /api/v1/types": case "GET /api/v1/session/export/fields":
        return route.fulfill({json: {items: []}});
      case "GET /api/v1/session/authenticator": return route.fulfill({json: state.authenticator});
      case "GET /api/v1/session/federation": return route.fulfill({json: {enabled: true, linked: state.linked, social_providers: ["google", "github"]}});
      case "GET /api/v1/session/sessions": {
        const after = new URL(request.url()).searchParams.get("after");
        if (!after) return route.fulfill({json: {items: state.sessions.slice(0, 2), next: state.sessions.length > 2 ? "phone" : undefined}});
        assert.equal(after, "phone");
        return route.fulfill({json: {items: state.sessions.slice(2)}});
      }
      case "DELETE /api/v1/session/sessions":
        if (++state.bulkAttempts === 1) return route.fulfill({status: 503, json: {title: "Try later."}});
        state.sessions = state.sessions.filter(entry => entry.current);
        return route.fulfill({json: {ended: 1}});
      case "DELETE /api/v1/session/sessions/laptop":
        state.sessions = state.sessions.filter(entry => entry.id !== "laptop");
        return route.fulfill({status: 204});
      case "POST /api/v1/session/authenticator/recovery-codes":
        if (body.code !== "112233") return refuse(route, 403, "password-check");
        state.authenticator = {...state.authenticator, recovery_codes_remaining: 10};
        return route.fulfill({json: {recovery_codes: newCodes}});
      case "PUT /api/v1/session/password":
        if (body.current_password !== "old secret password") return refuse(route, 403, "password-check");
        state.signedIn = false;
        return route.fulfill({status: 204});
      case "DELETE /api/v1/session/authenticator":
        if (body.code !== "123456") return refuse(route, 403, "password-check");
        state.signedIn = false;
        state.authenticator = {available: true, enabled: false};
        return route.fulfill({status: 204});
      case "DELETE /api/v1/session/federation":
        state.signedIn = false;
        state.linked = false;
        return route.fulfill({status: 204});
      default:
        return route.fulfill({status: 404, json: {title: "Unexpected request."}});
      }
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const field = name => page.getByLabel(name, {exact: true});
    const openProfile = async () => {
      await page.goto(desk.origin + "/admin/");
      await page.locator(".ps-account-menu > summary").click();
      await page.getByRole("link", {name: "Edit profile"}).click();
      await page.getByRole("heading", {name: "Profile", exact: true}).waitFor();
    };

    await openProfile();
    assert.equal(new URL(page.url()).pathname, "/admin/profile");
    assert.equal(await page.locator(".ps-account-menu").evaluate(menu => menu.open), false);
    await menuEntry(page, "Profile").waitFor({state: "attached"});
    assert.equal(await menuEntry(page, "All users").count(), 0);
    await page.getByText("olena · Translator · uk").waitFor();
    assert.equal(requests.some(request => request.path.startsWith("/api/v1/users")), false);

    // Sessions: this browser stays; one other session ends on its own, then the rest.
    await page.getByText("Sessions & keys", {exact: true}).click();
    const sessions = page.getByRole("table", {name: "Your sessions"});
    await sessions.getByRole("cell", {name: "This browser"}).waitFor();
    assert.equal(await sessions.getByRole("cell", {name: "Another session"}).count(), 2);
    assert.equal(await sessions.getByRole("row").filter({hasText: "This browser"}).getByRole("button").count(), 0);
    const rows = sessions.getByRole("row");
    const phone = await rows.nth(2).locator("time").first().innerText();
    const laptop = await rows.nth(3).locator("time").first().innerText();
    assert.notEqual(phone, laptop);
    const selected = rows.nth(3).getByRole("button", {name: /Sign out of this session/});
    assert.ok((await selected.getAttribute("aria-label")).includes(laptop));
    await selected.click();
    await page.getByText("Signed out of the session.").waitFor();
    assert.equal(requests.some(request => request.method === "DELETE" && request.path === "/api/v1/session/sessions/laptop"), true);
    // The list reloads after the notice: wait until one other session is left.
    await sessions.getByRole("cell", {name: "Another session"}).nth(1).waitFor({state: "detached"});
    await sessions.getByRole("cell", {name: "Another session"}).waitFor();
    assert.deepEqual(state.sessions.map(item => item.id), ["current", "phone"]);
    const refresh = page.waitForResponse(response => response.url().endsWith("/session/sessions") && response.request().method() === "GET");
    await button("Sign out everywhere else").click();
    await refresh;
    await page.getByText(/Could not sign out everywhere else/).waitFor();
    assert.equal(state.bulkAttempts, 1);
    assert.equal(state.sessions.length, 2);
    await button("Sign out everywhere else").click();
    await page.getByText("Signed out of 1 other session.").waitFor();
    await sessions.getByRole("cell", {name: "Another session"}).waitFor({state: "detached"});
    assert.equal(await button("Sign out everywhere else").isDisabled(), true);

    // Password: checked here first, then by the server; success returns to sign-in.
    await page.getByText("Password & 2FA", {exact: true}).click();
    await field("Current password").fill("wrong password");
    await field("New password").fill("a brand new long password");
    await field("Confirm new password").fill("a different long password");
    await button("Change password").click();
    await page.getByText("The passwords do not match.").waitFor();
    await field("Confirm new password").fill("a brand new long password");
    await button("Change password").click();
    await page.getByText("Enter your current password.").waitFor();
    assert.equal(await field("Current password").inputValue(), "");
    const dirty = page.waitForEvent("dialog");
    const leaving = menuEntry(page, "All articles").first().evaluate(link => link.click());
    await (await dirty).dismiss();
    await leaving;
    await field("Current password").fill("old secret password");
    await button("Change password").click();
    await page.getByText("Password changed. Sign in with your new password.").waitFor();
    assert.deepEqual(requests.findLast(request => request.path === "/api/v1/session/password").body,
      {current_password: "old secret password", password: "a brand new long password"});

    // Recovery codes: few are left; a new set needs the password and a fresh code, and shows once.
    state.signedIn = true;
    await openProfile();
    await page.getByText("Password & 2FA", {exact: true}).click();
    await page.getByText("Unused recovery codes: 2").waitFor();
    await page.getByText("Few recovery codes are left. Make new ones.").waitFor();
    const renew = page.locator("details").filter({has: page.locator("summary", {hasText: "Make new recovery codes"})});
    await renew.locator("summary").click();
    await renew.getByLabel("Password", {exact: true}).fill("old secret password");
    await renew.getByLabel("Authenticator code", {exact: true}).fill("654321");
    await renew.getByRole("button", {name: "Make new recovery codes", exact: true}).click();
    await page.getByText("Check your password and authenticator code and try again.").waitFor();
    await renew.getByLabel("Authenticator code", {exact: true}).fill("112233");
    await renew.getByRole("button", {name: "Make new recovery codes", exact: true}).click();
    const shown = page.getByRole("region", {name: "Save your recovery codes", exact: true});
    await shown.waitFor();
    assert.deepEqual(await shown.getByRole("listitem").allTextContents(), newCodes);
    await page.getByText("Unused recovery codes: 10").waitFor();
    assert.equal(await page.getByText("Few recovery codes are left. Make new ones.").count(), 0);
    assert.deepEqual(requests.findLast(request => request.path === "/api/v1/session/authenticator/recovery-codes").body,
      {password: "old secret password", code: "112233"});

    // Authenticator: turning it off needs the password and a fresh code.
    await openProfile();
    await page.getByText("Password & 2FA", {exact: true}).click();
    await page.getByText("A code from your authenticator app is required after your password.").waitFor();
    await page.getByText(/Lost your device.*pressprout user authenticator-reset/).waitFor();
    await page.getByText("Turn off the authenticator", {exact: true}).click();
    const twoStep = page.locator("details").filter({has: page.locator("summary", {hasText: "Turn off the authenticator"})});
    await twoStep.getByLabel("Password", {exact: true}).fill("old secret password");
    await twoStep.getByLabel("Authenticator code", {exact: true}).fill("654321");
    await button("Turn off authenticator").click();
    await page.getByText("Check your password and authenticator code and try again.").waitFor();
    assert.equal(await twoStep.getByLabel("Authenticator code", {exact: true}).inputValue(), "");
    await twoStep.getByLabel("Authenticator code", {exact: true}).fill("123456");
    await button("Turn off authenticator").click();
    await page.getByText("Authenticator turned off. Sign in with your password.").waitFor();

    // Without an authenticator the profile offers the menu's enrollment dialog.
    state.signedIn = true;
    await openProfile();
    await page.getByText("Password & 2FA", {exact: true}).click();
    await button("Set up authenticator").click();
    await page.getByRole("dialog").getByText("Add a second step to password sign-in", {exact: false}).waitFor();
    await page.getByRole("dialog").getByRole("button", {name: "Close"}).click();

    // Linked sign-in: the providers are named, the link is not; unlinking signs out.
    await page.getByText("Available on this site: organization, Google, GitHub.").waitFor();
    await page.getByText("Unlink the account", {exact: true}).click();
    await page.locator(".ps-users-danger-zone").getByLabel("Password", {exact: true}).fill("old secret password");
    await button("Unlink").click();
    await page.getByText("Linked sign-in removed. Sign in with your password.").waitFor();
    assert.deepEqual(requests.findLast(request => request.path === "/api/v1/session/federation" && request.method === "DELETE").body,
      {password: "old secret password"});

    // The screen speaks the desk language.
    state.signedIn = true;
    await page.evaluate(() => localStorage.setItem("pressprout.desk.language", "uk"));
    await page.goto(desk.origin + "/admin/profile");
    await page.getByRole("heading", {name: "Профіль", exact: true}).waitFor();
    await page.getByText("Пароль і 2FA", {exact: true}).click();
    await page.getByRole("heading", {name: "Двоетапний вхід", exact: true}).waitFor();
  } finally {
    await browser?.close();
    await desk.close();
  }
});
