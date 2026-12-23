import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

// Each test builds the desk and drives Chrome; the full browser suite runs three files at once, so
// one step can wait well past a second on a busy machine. Steps get room, the flows stay exact.
const stepTimeout = 15_000;
const testTimeout = 120_000;

async function buildDesk() {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle: true, platform: "browser", format: "esm", jsx: "automatic", write: false,
  });
  const {outputFiles: styles} = await build({absWorkingDir: fileURLToPath(new URL("../", import.meta.url)),
    entryPoints: ["styles/desk.scss"], plugins: [deskSassPlugin()], bundle: true, write: false, external: ["/admin/*"]});
  return {outputFiles, styles};
}

let assets;
async function serveDesk() {
  const {outputFiles, styles} = await (assets ??= buildDesk());
  const server = createServer((request, response) => {
    if (request.url === "/admin/admin.css") {
      response.writeHead(200, {"Content-Type": "text/css"}).end(styles[0].text);
      return;
    }
    if (/^\/admin\/social\/(apple-(en|pl|uk)\.png|google\.png|google-sans-medium\.woff2)$/.test(request.url)) {
      const path = request.url.slice("/admin/".length);
      const type = path.endsWith(".woff2") ? "font/woff2" : "image/png";
      response.writeHead(200, {"Content-Type": type}).end(readFileSync(new URL(`../${path}`, import.meta.url)));
      return;
    }
    if (request.url === "/bundle.js") {
      response.writeHead(200, {"Content-Type": "application/javascript"}).end(outputFiles[0].text);
      return;
    }
    response.writeHead(200, {
      "Content-Type": "text/html",
      "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
    }).end('<link rel="stylesheet" href="/admin/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise((resolve, reject) => server.once("error", reject).listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  return {origin, desk: origin + "/admin/", close: () => new Promise(resolve => server.close(resolve))};
}

test("the Desk enrolls an authenticator without resending the seed, then prompts for the next code", {timeout: testTimeout}, async () => {
  const {desk, close} = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(stepTimeout);
    const session = {username: "editor", capabilities:["content"]};
    const setup = {secret: "JBSWY3DPEHPK3PXP", uri: "otpauth://totp/editor", setup_token: "opaque-fixture-token"};
    let enabled = false;
    let signedIn = true;
    const loginRequests = [];
    const recoveryCodes = ["abcde-fghjk", "bcdef-ghjkm", "cdefg-hjkmn", "defgh-jkmnp", "efghj-kmnpq", "fghjk-mnpqr", "ghjkm-npqrs", "hjkmn-pqrst", "jkmnp-qrstu", "kmnpq-rstuv"];
    const enableRequests = [];
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      switch (path) {
      case "/api/v1/session":
        if (method === "POST") {
          loginRequests.push(request.postDataJSON());
          if (!request.postDataJSON().code && !request.postDataJSON().recovery_code) {
            return route.fulfill({status: 401, json: {type: "urn:pressprout:problem:authenticator-required", title: "Enter your authenticator code."}});
          }
          if (request.postDataJSON().code !== "012345") {
            return route.fulfill({status: 401, json: {title: "Sign in with a valid account."}});
          }
          signedIn = true;
        }
        return signedIn ? route.fulfill({json: session}) : route.fulfill({status: 401, json: {}});
      case "/api/v1/session/authenticator":
        if (method === "GET") return route.fulfill({json: {available: true, enabled}});
        enableRequests.push(request.postDataJSON());
        if (enableRequests.length === 1) return route.fulfill({status: 403, json: {type: "urn:pressprout:problem:password-check", title: "Check your password and authenticator code and try again."}});
        if (enableRequests.length === 2) return route.fulfill({status: 410, json: {type: "urn:pressprout:problem:authenticator-setup-expired"}});
        enabled = true;
        signedIn = false;
        return route.fulfill({json: {recovery_codes: recoveryCodes}});
      case "/api/v1/session/authenticator/setup":
        return route.fulfill({json: setup});
      case "/api/v1/types":
      case "/api/v1/content":
        return route.fulfill({json: {items: []}});
      default:
        return route.fulfill({status: 404});
      }
    });
    const button = name => page.getByRole("button", {name, exact: true});
    const field = name => page.getByLabel(name, {exact: true});
    const status = page.waitForResponse(response => new URL(response.url()).pathname === "/api/v1/session/authenticator");
    await page.goto(desk);
    await status;
    await page.locator(".ps-account-menu > summary").click();
    await button("Authenticator app").click();
    await button("Set up authenticator").click();
    await page.getByText(setup.secret).waitFor();
    await button("Close").click();
    assert.equal(await page.getByText(setup.secret).count(), 0);
    await button("Authenticator app").click();
    assert.equal(await page.getByText(setup.secret).count(), 0);
    await button("Set up authenticator").click();
    await page.getByText(setup.secret).waitFor();
    await field("Password").fill("local test password");
    await field("Authenticator code").fill("010203");
    await button("Enable authenticator").click();
    await page.getByRole("alert").filter({hasText: "Check your password and authenticator code and try again."}).waitFor();
    await page.getByText(setup.secret).waitFor();
    assert.equal(await field("Password").inputValue(), "");
    await field("Password").fill("local test password");
    await field("Authenticator code").fill("020304");
    await button("Enable authenticator").click();
    await page.getByRole("alert").filter({hasText: "replace the old entry"}).waitFor();
    assert.equal(await page.getByText(setup.secret).count(), 0);
    assert.deepEqual(enableRequests.map(body => body.setup_token), [setup.setup_token, setup.setup_token]);
    setup.secret = "NEWSETUPKEY";
    setup.setup_token = "fresh-token";
    await button("Set up authenticator").click();
    await page.getByText(setup.secret).waitFor();
    assert.equal(await field("Password").inputValue(), "");
    await field("Password").fill("local test password");
    await field("Authenticator code").fill("010203");
    await button("Enable authenticator").click();
    // The recovery codes show once, before signing in again.
    const codes = page.getByRole("region", {name: "Save your recovery codes", exact: true});
    assert.deepEqual(await codes.getByRole("listitem").allTextContents(), recoveryCodes);
    assert.equal(await codes.getByRole("link", {name: "Download codes", exact: true}).getAttribute("download"), "pressprout-recovery-codes.txt");
    await button("I saved my recovery codes").click();
    await page.getByRole("status").filter({hasText: "Authenticator enabled."}).waitFor();
    assert.equal(await page.getByText(recoveryCodes[0]).count(), 0);
    assert.deepEqual(enableRequests.slice(2), [{password: "local test password", setup_token: setup.setup_token, code: "010203"}]);
    assert.equal(await page.getByText(setup.secret).count(), 0);
    assert.equal(page.url(), desk);
    const storage = await page.evaluate(() => JSON.stringify([Object.entries(localStorage), Object.entries(sessionStorage)]));
    assert.equal(storage.includes(setup.secret) || storage.includes(setup.setup_token) || storage.includes(recoveryCodes[0]), false);

    await field("Username").fill("editor");
    await field("Password").fill("local test password");
    await button("Sign in").click();
    await page.getByRole("alert").filter({hasText: "Enter your authenticator code."}).waitFor();
    assert.equal(await field("Authenticator code").getAttribute("autocomplete"), "one-time-code");
    assert.equal(await field("Authenticator code").evaluate(input => document.activeElement === input), true);
    await field("Authenticator code").fill("123456");
    await button("Sign in").click();
    await page.getByRole("alert").filter({hasText: "Sign in with a valid account."}).waitFor();
    assert.equal(await field("Authenticator code").inputValue(), "");
    // A recovery code stands in for the authenticator code.
    await button("Use a recovery code").click();
    assert.equal(await field("Recovery code").evaluate(input => document.activeElement === input && input.autocomplete === "off"), true);
    await field("Recovery code").fill("zzzzz-zzzzz");
    await button("Sign in").click();
    await page.getByRole("alert").filter({hasText: "Sign in with a valid account."}).waitFor();
    await button("Use your authenticator app").click();
    await field("Authenticator code").fill("012345");
    await button("Sign in").click();
    await page.locator(".ps-account-menu > summary").click();
    await button("Authenticator app").click();
    await page.getByText("Your authenticator app is enabled.").waitFor();
    assert.deepEqual(loginRequests, [
      {username: "editor", password: "local test password"},
      {username: "editor", password: "local test password", code: "123456"},
      {username: "editor", password: "local test password", recovery_code: "zzzzz-zzzzz"},
      {username: "editor", password: "local test password", code: "012345"},
    ]);
  } finally {
    await browser?.close();
    await close();
  }
});

test("passive sign-in tries once per tab and returns to both local and explicit sign-in choices", {timeout: testTimeout}, async () => {
  const {desk, origin, close} = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const context = await browser.newContext({locale: "en-US"});
    const starts = [];
    let signedIn = false;
    await context.route("**/api/v1/**", async route => {
      const request = route.request();
      switch (new URL(request.url()).pathname) {
      case "/api/v1/federation":
        return route.fulfill({json: {enabled: true, passive: true}});
      case "/api/v1/federation/start":
        starts.push(request.postDataJSON());
        return route.fulfill({json: {authorization_url: origin + "/issuer"}});
      case "/api/v1/session":
        if (request.method() === "DELETE") {
          signedIn = false;
          return route.fulfill({status: 204});
        }
        if (request.method() === "POST") signedIn = true;
        return signedIn ? route.fulfill({json: {username: "editor", capabilities:["content"]}}) : route.fulfill({status: 401, json: {}});
      case "/api/v1/types":
      case "/api/v1/content":
        return route.fulfill({json: {items: []}});
      default:
        return route.fulfill({status: 404});
      }
    });
    await context.route("**/issuer", route => {
      signedIn = starts.length > 1;
      return route.fulfill({status: 303, headers: {Location: signedIn ? desk : desk + "?signin=local"}});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(stepTimeout);
    const button = name => page.getByRole("button", {name, exact: true});
    const firstRedirect = page.waitForResponse(response => response.url() === origin + "/issuer");
    const destination = desk + "profile?view=details#profile-security";
    await page.goto(destination);
    await firstRedirect;
    await button("Sign in with your organization").waitFor();
    assert.equal(page.url(), destination);
    assert.deepEqual(starts, [{passive: true}]);

    await page.reload();
    await page.getByLabel("Username", {exact: true}).fill("editor");
    await page.getByLabel("Password", {exact: true}).fill("local test password");
    await button("Sign in").click();
    await button("Sign out").waitFor();
    assert.equal(page.url(), destination);
    await button("Sign out").click();
    await button("Sign in with your organization").waitFor();
    assert.deepEqual(starts, [{passive: true}]);
    await page.goto(destination);
    const explicitRedirect = page.waitForResponse(response => response.url() === origin + "/issuer");
    await button("Sign in with your organization").click();
    await explicitRedirect;
    await button("Sign out").waitFor();
    assert.equal(page.url(), destination);
    await page.goto(desk);
    await button("Sign out").waitFor();
    assert.equal(page.url(), desk);
    signedIn = false;
    assert.deepEqual(starts, [{passive: true}, {}]);

    const blockedStorage = await context.newPage();
    await blockedStorage.addInitScript(() => Object.defineProperty(window, "sessionStorage", {
      get() { throw new Error("Storage unavailable"); },
    }));
    await blockedStorage.goto(desk);
    await blockedStorage.getByRole("button", {name: "Sign in with your organization"}).waitFor();
    assert.deepEqual(starts, [{passive: true}, {}]);

    const passive = await context.newPage();
    await passive.goto(destination);
    await passive.getByRole("button", {name: "Sign out"}).waitFor();
    assert.equal(passive.url(), destination);
    assert.deepEqual(starts, [{passive: true}, {}, {passive: true}]);
  } finally {
    await browser?.close();
    await close();
  }
});

test("the Desk offers only the configured social providers in order and sends the selected provider", {timeout: testTimeout}, async () => {
  const {desk, origin, close} = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(stepTimeout);
    let enabled = false;
    const starts = [];
    await page.route("**/api/v1/**", async route => {
      const request = route.request();
      switch (new URL(request.url()).pathname) {
      case "/api/v1/federation":
        return route.fulfill({json: {
          enabled, social_providers: ["github", "unknown", "apple", "google", "toString", "facebook", "github", null],
        }});
      case "/api/v1/federation/start":
        starts.push(request.postDataJSON());
        if (starts.length === 1) {
          return route.fulfill({status: 503, json: {title: "The service is temporarily unavailable."}});
        }
        return route.fulfill({json: {authorization_url: origin + "/issuer"}});
      default:
        return route.fulfill({status: 401, json: {}});
      }
    });
    await page.route("**/issuer", route => route.fulfill({status: 200, body: "Issuer fixture"}));
    const button = name => page.getByRole("button", {name, exact: true});
    const federation = page.waitForResponse("**/api/v1/federation");
    await page.goto(desk);
    await federation;
    await button("Sign in").waitFor();
    assert.deepEqual(await page.getByRole("button", {name: /Sign in with/}).allTextContents(), []);

    enabled = true;
    await page.route("**/api/v1/federation", route => route.fulfill({
      json: {enabled, direct_provider: "google", social_providers: ["google"]},
    }), {times: 1});
    await page.reload();
    await button("Sign in with Google").waitFor();
    assert.deepEqual(await page.getByRole("button", {name: /Sign in with/}).allTextContents(), ["Sign in with Google"]);
    await page.reload();
    await button("Sign in with Facebook").waitFor();
    assert.deepEqual(await page.getByRole("button", {name: /Sign in with/}).allTextContents(), [
      "Sign in with your organization", "Sign in with GitHub", "Sign in with Apple", "Sign in with Google", "Sign in with Facebook",
    ]);
    assert.deepEqual(starts, []);

    const appleArt = locale => button(locale === "pl" ? "Zaloguj się przez Apple" : locale === "uk" ? "Увійти через Apple" : "Sign in with Apple").locator("img");
    const checkAppleArt = async locale => {
      await appleArt(locale).waitFor();
      await page.waitForFunction(path => [...document.images].some(img => img.src.endsWith(path) && img.naturalWidth > 0), `/social/apple-${locale}.png`);
    };
    await checkAppleArt("en");
    await page.getByRole("combobox").selectOption("pl");
    await button("Zaloguj się przez Google").waitFor();
    await checkAppleArt("pl");
    await page.getByRole("combobox").selectOption("uk");
    await button("Увійти через Google").waitFor();
    await checkAppleArt("uk");
    await page.getByRole("combobox").selectOption("de");
    const german = button("Mit Apple anmelden");
    await german.waitFor();
    assert.equal(await german.locator("img").count(), 0);
    assert.equal(await german.locator("span").evaluate(label => label.offsetWidth > 1), true);
    await page.getByRole("combobox").selectOption("en");

    const google = button("Sign in with Google");
    await page.waitForFunction(() => [...document.images].some(img => img.src.endsWith("/social/google.png") && img.naturalWidth > 0));
    assert.equal(await page.evaluate(async () => (await document.fonts.load('500 14px "Google Sans"')).length), 1);
    await google.focus();
    await page.keyboard.press("Enter");
    await page.getByRole("alert").filter({hasText: "The service is temporarily unavailable."}).waitFor();
    assert.equal(await google.evaluate(element => document.activeElement === element), true);
    assert.equal(await google.isEnabled(), true);
    const redirect = page.waitForURL(origin + "/issuer");
    await button("Sign in with Apple").click();
    await redirect;
    assert.deepEqual(starts, [{provider: "google"}, {provider: "apple"}]);
  } finally {
    await browser?.close();
    await close();
  }
});

test("sign-in identifies its host and announces local keyboard submission", {timeout: testTimeout}, async () => {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(stepTimeout);
    let release;
    const waiting = new Promise(resolve => { release = resolve; });
    await page.route(desk.origin + "/api/v1/**", async route => {
      if (route.request().url().endsWith("/session")) {
        if (route.request().method() === "POST") await waiting;
        return route.fulfill({status:401, json:{title:"Sign in with a valid account."}});
      }
      return route.fulfill({json:{enabled:false}});
    });
    await page.goto(desk.desk);
    const host = new URL(desk.origin).host;
    await page.getByText(host, {exact:true}).waitFor();
    await page.waitForFunction(host => document.title.includes(host), host);
    const previous = await page.title();
    await page.getByRole("combobox").selectOption("uk");
    await page.waitForFunction(previous => document.title !== previous && document.title.includes(location.host), previous);
    await page.getByRole("combobox").selectOption("en");
    await page.getByLabel("Username", {exact:true}).fill("editor");
    const field = page.getByLabel("Password", {exact:true});
    await field.fill("fixture");
    await field.press("Enter");
    const status = page.getByRole("status").filter({hasText:"Signing in…"});
    await status.waitFor();
    release();
    await page.getByRole("alert").waitFor();
    assert.equal(await status.count(), 0);
  } finally {
    await browser?.close();
    await desk.close();
  }
});

test("external choices retry without clearing the form and identify the pending provider", {timeout: testTimeout}, async () => {
  const desk = await serveDesk();
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(stepTimeout);
    let release, finish, attempts = 0;
    const loading = new Promise(resolve => { release = resolve; });
    const opening = new Promise(resolve => { finish = resolve; });
    await page.route("**/apple-en.png", route => route.fulfill({status:404}));
    await page.route("**/api/v1/**", async route => {
      if (route.request().url().endsWith("/federation")) {
        if (++attempts > 1) return route.fulfill({json:{enabled:true, social_providers:["apple","github"]}});
        await loading;
        return route.fulfill({status:503, json:{}});
      }
      if (route.request().url().endsWith("/federation/start")) {
        await opening;
        return route.fulfill({status:503, json:{title:"The service is temporarily unavailable."}});
      }
      return route.fulfill({status:401, json:{}});
    });
    await page.goto(desk.desk);
    await page.getByText("Loading sign-in options…").waitFor();
    const name = page.getByLabel("Username");
    await name.fill("editor");
    release();
    await page.getByRole("button", {name:"Retry"}).press("Enter");
    const apple = page.getByRole("button", {name:"Sign in with Apple"});
    await apple.waitFor();
    await apple.locator("img").waitFor({state:"detached"});
    for (const forcedColors of ["none", "active"]) {
      await page.emulateMedia({forcedColors});
      assert.equal(await apple.locator("span").evaluate(label => label.offsetWidth > 1), true);
    }
    assert.equal(await name.inputValue(), "editor");
    const github = page.getByRole("button", {name:"Sign in with GitHub"});
    await github.press("Enter");
    await page.getByText("Opening GitHub…").waitFor();
    await page.getByRole("button", {name:"Sign in", exact:true}).waitFor();
    finish();
    await page.getByRole("alert").waitFor();
    assert.equal(await github.evaluate(button => button === document.activeElement), true);
    assert.equal(await github.isEnabled(), true);
  } finally {
    await browser?.close();
    await desk.close();
  }
});
