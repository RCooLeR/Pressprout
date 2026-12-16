import assert from "node:assert/strict";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

async function serveDesk() {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle: true, platform: "browser", format: "esm", jsx: "automatic", write: false,
  });
  const server = createServer((request, response) => {
    if (request.url === "/bundle.js") {
      response.writeHead(200, {"Content-Type": "application/javascript"}).end(outputFiles[0].text);
      return;
    }
    response.writeHead(200, {"Content-Type": "text/html"}).end('<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise((resolve, reject) => server.once("error", reject).listen(0, "127.0.0.1", resolve));
  return {
    desk: `http://127.0.0.1:${server.address().port}/admin/?from=mail`,
    close: () => new Promise(resolve => server.close(resolve)),
  };
}

test("the publishing desk requests and redeems password resets without retaining the link fragment", {timeout: 60_000}, async () => {
  const {desk, close} = await serveDesk();
  const token = "A".repeat(43);
  const password = "a fresh desk password";
  const requests = [];
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5_000);
    let enabled = false;
    let signedIn = false;
    let requestStatus = 429;
    let resetStatus = 400;
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      const hash = path.endsWith("/account-recovery/reset") ? await page.evaluate(() => location.hash) : undefined;
      requests.push({path, method, body: request.postDataJSON(), hash});
      if (path === "/api/v1/session") {
        if (method === "POST") signedIn = true;
        return signedIn ? route.fulfill({json: {username: "another editor", capabilities:["content"]}})
          : route.fulfill({status: 401, json: {}});
      }
      if (path === "/api/v1/types" || path === "/api/v1/content") return route.fulfill({json: {items: []}});
      if (path === "/api/v1/account-recovery") return route.fulfill({json: {enabled}});
      if (path === "/api/v1/account-recovery/request") {
        return requestStatus === 202 ? route.fulfill({status: 202, json: {accepted: true}})
          : route.fulfill({status: 429, headers: {"Retry-After": "1"}, json: {}});
      }
      if (path === "/api/v1/account-recovery/reset") {
        if (resetStatus === 204) signedIn = false;
        return route.fulfill({status: resetStatus});
      }
      return route.fulfill({status: 404});
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const field = name => page.getByLabel(name, {exact: true});
    const alert = text => page.getByRole("alert").filter({hasText: text}).waitFor();
    const resets = () => requests.filter(({path}) => path.endsWith("/account-recovery/reset"));
    const forgot = button("Forgot your password?");
    const checkConfig = page.waitForResponse(response => response.url().endsWith("/account-recovery"));
    await page.goto(desk);
    await checkConfig;
    await button("Sign in").waitFor();
    assert.equal(await forgot.count(), 0);

    enabled = true;
    await page.reload();
    await field("Username").fill("editor");
    await forgot.click();
    assert.equal(await field("Username").inputValue(), "editor");
    assert.equal(await field("Username").getAttribute("autocomplete"), "username");
    await field("Username").fill("  editor  ");
    await field("Username").press("Enter");
    await alert("Too many recovery requests");
    requestStatus = 202;
    await button("Send reset link").click();
    await page.getByRole("status").filter({hasText: "If this account can receive password reset email"}).waitFor();
    assert.deepEqual(requests.filter(({path}) => path.endsWith("/request")).map(({body}) => body),
      [{username: "editor"}, {username: "editor"}]);
    await button("Back to sign in").click();
    await button("Sign in").waitFor();

    signedIn = true;
    await page.goto(`${desk}#accept-invitation=invalid`);
    await alert("Request a password reset with your username on the sign-in page or ask the site administrator to send a reset link.");
    const beforeMalformed = requests.length;
    await page.goto(`${desk}#reset-password=invalid`);
    await alert("This reset link is invalid or has expired");
    assert.equal(page.url(), desk);
    assert.equal(requests.length, beforeMalformed);
    await button("Back to publishing desk").click();
    await button("Sign out").waitFor();
    await page.getByRole("status").filter({hasText: "No articles yet."}).waitFor();

    // A link opened in an already signed-in tab stays on that document.
    await page.evaluate(fragment => { location.hash = fragment; }, `reset-password=${token}`);
    await field("New password").waitFor();
    assert.equal(page.url(), desk);
    assert.equal(await button("Sign out").count(), 0);
    assert.equal(await field("New password").getAttribute("autocomplete"), "new-password");
    await field("New password").fill(password);
    await field("Confirm new password").fill("a different password");
    await field("Confirm new password").press("Enter");
    await alert("The passwords do not match");
    assert.equal(resets().length, 0);
    await field("Confirm new password").fill(password);
    await button("Reset password").click();
    await alert("This reset link is invalid or has expired");
    assert.equal(await field("New password").count(), 0);

    const beforeReset = requests.length;
    await page.goto(`${desk}#reset-password=${token}`);
    await field("New password").waitFor();
    assert.equal(page.url(), desk);
    assert.equal(requests.length, beforeReset);
    await page.goto("about:blank");
    await page.goto(`${desk}#reset-password=${token}`);
    await field("New password").waitFor();
    assert.equal(page.url(), desk);
    assert.equal(requests.length, beforeReset);
    await field("New password").fill(password);
    await field("Confirm new password").fill(password);
    resetStatus = 422;
    await button("Reset password").click();
    await alert("Use at least 15 characters");
    resetStatus = 204;
    await button("Reset password").click();
    await page.getByRole("status").filter({hasText: "Password reset. Sign in with your new password."}).waitFor();
    assert.equal(await button("Sign out").count(), 0);
    assert.deepEqual(resets().map(({body, hash}) => ({body, hash})), Array.from({length: 3}, () => ({body: {token, password}, hash: ""})));
    await field("Username").fill("editor");
    await field("Password").fill(password);
    await button("Sign in").click();
    await button("Sign out").waitFor();
    await page.getByRole("status").filter({hasText: "No articles yet."}).waitFor();
    assert.deepEqual(requests.find(({path, method}) => path.endsWith("/session") && method === "POST").body, {username: "editor", password});
  } finally {
    await browser?.close();
    await close();
  }
});

test("account forms and notices follow the desk language without repeating requests", {timeout: 60_000}, async () => {
  const {desk, close} = await serveDesk();
  const token = "A".repeat(43);
  const password = "a fresh desk password";
  const requests = [];
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "uk-UA"});
    page.setDefaultTimeout(5_000);
    let recoveryStatus = 429;
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      requests.push({path, method: request.method(), language: request.headers()["accept-language"]});
      if (path === "/api/v1/session") {
        return route.fulfill({status: 401, json: {detail: "Sign in with a valid account."}});
      }
      if (path === "/api/v1/account-recovery") return route.fulfill({json: {enabled: true}});
      if (path === "/api/v1/account-recovery/request") {
        return route.fulfill({status: recoveryStatus, json: {}});
      }
      if (path === "/api/v1/account-recovery/reset") return route.fulfill({status: 204});
      return route.fulfill({status: 404});
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const field = name => page.getByLabel(name, {exact: true});
    const alert = hasText => page.getByRole("alert").filter({hasText}).waitFor();
    const status = hasText => page.getByRole("status").filter({hasText}).waitFor();
    const switchLanguage = async (current, choice, expected, waitForText) => {
      const before = requests.length;
      await page.getByRole("combobox", {name: current}).selectOption(choice);
      await waitForText();
      assert.equal(await page.locator("html").getAttribute("lang"), expected);
      assert.equal(requests.length, before);
    };

    await page.goto(desk);
    await button("Забули пароль?").waitFor();
    assert.equal(await page.locator("html").getAttribute("lang"), "uk");
    await field("Ім’я користувача").fill("editor");
    await field("Пароль").fill(password);
    await button("Увійти").click();
    await alert("Введіть дійсні облікові дані.");
    await switchLanguage("Мова інтерфейсу", "en", "en", () => alert("Sign in with a valid account."));
    assert.equal(await field("Username").inputValue(), "editor");
    assert.equal(await field("Password").inputValue(), password);
    await page.reload();
    await button("Forgot your password?").waitFor();
    assert.equal(await page.locator("html").getAttribute("lang"), "en");

    await button("Forgot your password?").click();
    await field("Username").fill("editor");
    await button("Send reset link").click();
    await alert("Too many recovery requests.");
    await switchLanguage("Interface language", "auto", "uk", () => alert("Забагато запитів на відновлення."));
    assert.equal(await field("Ім’я користувача").inputValue(), "editor");
    recoveryStatus = 202;
    await button("Надіслати посилання для відновлення").click();
    await status("Якщо цей обліковий запис може отримувати листи для відновлення пароля");

    await page.evaluate(fragment => { location.hash = fragment; }, `reset-password=${token}`);
    await field("Новий пароль").fill(password);
    await field("Підтвердьте новий пароль").fill("a different password");
    await button("Змінити пароль").click();
    await alert("Паролі не збігаються.");
    assert.equal(page.url(), desk);
    await switchLanguage("Мова інтерфейсу", "en", "en", () => alert("The passwords do not match."));
    assert.equal(page.url(), desk);
    assert.equal(await field("New password").inputValue(), password);
    assert.equal(await field("Confirm new password").inputValue(), "a different password");
    await field("Confirm new password").fill(password);
    await button("Reset password").click();
    await status("Password reset. Sign in with your new password.");
    await button("Forgot your password?").waitFor();
    await switchLanguage("Interface language", "uk", "uk", () => status("Пароль змінено. Увійдіть із новим паролем."));
    assert.deepEqual(requests.filter(({method, path}) => method === "POST" && path.includes("/account-recovery/"))
      .map(({path, language}) => [path, language]), [
      ["/api/v1/account-recovery/request", "en"],
      ["/api/v1/account-recovery/request", "uk"],
      ["/api/v1/account-recovery/reset", "en"],
    ]);
    assert.equal(requests.filter(({method, path}) => method === "POST" && path === "/api/v1/session").length, 1);

    const blocked = await browser.newPage({locale: "en-GB"});
    blocked.setDefaultTimeout(5_000);
    await blocked.addInitScript(() => {
      Object.defineProperty(window, "localStorage", {get() { throw new DOMException("Storage blocked", "SecurityError"); }});
    });
    await blocked.route("**/api/v1/**", route => route.fulfill({status: 401, json: {}}));
    await blocked.goto(desk);
    await blocked.getByRole("button", {name: "Sign in", exact: true}).waitFor();
    assert.equal(await blocked.locator("html").getAttribute("lang"), "en");
    await blocked.getByRole("combobox", {name: "Interface language"}).selectOption("uk");
    await blocked.getByRole("button", {name: "Увійти", exact: true}).waitFor();
    assert.equal(await blocked.locator("html").getAttribute("lang"), "uk");
    await blocked.reload();
    await blocked.getByRole("button", {name: "Sign in", exact: true}).waitFor();
    assert.equal(await blocked.locator("html").getAttribute("lang"), "en");
  } finally {
    await browser?.close();
    await close();
  }
});
