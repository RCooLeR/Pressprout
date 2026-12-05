import assert from "node:assert/strict";
import test from "node:test";
import {execFileSync} from "node:child_process";
import {readFile} from "node:fs/promises";
import {createServer} from "node:http";
import {join} from "node:path";
import {chromium} from "playwright";

const moduleDir = execFileSync("go", ["list", "-f", "{{.Dir}}", "github.com/RCooLeR/kit/measurement"],
  {cwd:new URL("../..", import.meta.url), encoding:"utf8"}).trim();
const runtime = await readFile(join(moduleDir, "runtime.js"), "utf8");
const text = {title:"Analytics preferences", description:"Allow analytics?", accept:"Allow analytics", reject:"Decline analytics", settings:"Analytics preferences"};

test("GA4 remains blocked until consent, preserves denial and rechecks policy", {timeout:60_000}, async t => {
  let enabled = true, policy = 1, calls = 0, delayNext = false, stallNext = false, epoch = "00000000-0000-0000-0000-000000000000";
  const server = createServer((req,res) => {
    if (req.url?.startsWith("/config?")) {
      calls++;
      const path = new URL(req.url, "http://fixture").searchParams.get("path");
      if (path !== "/article") { res.writeHead(404); res.end(); return; }
      const response = JSON.stringify({enabled, id:"G-TEST123", policy, scope:"019ac000-0000-7000-8000-000000000001", epoch, text});
      const send = () => { res.writeHead(200, {"Content-Type":"application/json", "Cache-Control":"no-store"}); res.end(response); };
      if (stallNext) { stallNext = false; setTimeout(send, 5000); }
      else if (delayNext) { delayNext = false; setTimeout(send, 300); } else send();
    } else if (req.url === "/runtime.js") {
      res.writeHead(200, {"Content-Type":"application/javascript"});
      res.end(runtime);
    } else {
      res.writeHead(200, {"Content-Type":"text/html; charset=utf-8", "Content-Security-Policy":"default-src 'self'; script-src 'self' https://www.googletagmanager.com; connect-src 'self'"});
      res.end('<!doctype html><html lang="en"><head><script defer src="/runtime.js" data-measurement-config="/config"></script></head><body><main>Public article</main></body></html>');
    }
  });
  await new Promise(resolve => server.listen(0,"127.0.0.1",resolve));
  const origin = "http://127.0.0.1:" + server.address().port;
  let browser;
  t.after(async () => {await browser?.close(); await new Promise(resolve => server.close(resolve));});
  browser = await chromium.launch({headless:true, channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const context = await browser.newContext();
  let remote = 0;
  const awaitRemote = async expected => {
    const end = Date.now() + 3000;
    while (remote < expected && Date.now() < end) await new Promise(resolve => setTimeout(resolve, 20));
    assert.equal(remote, expected);
  };
  await context.route("https://www.googletagmanager.com/**", async route => {remote++; await route.fulfill({status:200,contentType:"application/javascript",body:""});});
  const page = await context.newPage();
  await page.goto(origin + "/article");
  await page.getByRole("button", {name:"Allow analytics"}).waitFor();
  assert.equal(remote,0);
  await page.getByRole("button", {name:"Allow analytics"}).click();
  await page.waitForFunction(() => Array.isArray(window.rcoolerMeasurementLayer) && window.rcoolerMeasurementLayer.length === 5);
  // The measurement layer fills before the tag script request reaches the route.
  await awaitRemote(1);
  const commands = await page.evaluate(() => window.rcoolerMeasurementLayer.map(x => Array.from(x)));
  assert.deepEqual(commands.map(x => x[0]), ["consent","consent","js","config","event"]);
  assert.equal(commands[0][2].analytics_storage,"denied");
  assert.equal(commands[1][2].ad_storage,"denied");
  assert.equal(commands[3][2].send_page_view,false);
  assert.equal(commands[4][2].page_referrer,"");
  assert.equal(commands[4][2].page_location,origin + "/article");
  await page.reload();
  await page.waitForFunction(() => Array.isArray(window.rcoolerMeasurementLayer) && window.rcoolerMeasurementLayer.length === 5);
  await awaitRemote(2);
  await page.getByRole("button", {name:"Analytics preferences", exact:true}).click();
  await page.getByRole("button", {name:"Decline analytics"}).click();
  await page.waitForLoadState("load");
  await page.waitForTimeout(100);
  assert.equal(remote,2);
  await page.reload();
  await page.waitForTimeout(100);
  assert.equal(await page.getByRole("button", {name:"Allow analytics"}).count(),0);
  assert.equal(remote,2);
  await page.goto(origin + "/article?secret=example");
  await page.waitForTimeout(100);
  assert.equal(remote,2);
  await page.goto(origin + "/article#private");
  await page.waitForTimeout(100);
  assert.equal(remote,2);
  await page.goto(origin + "/article");
  await page.getByRole("button", {name:"Analytics preferences", exact:true}).click();
  const resumedRequest = page.waitForRequest("https://www.googletagmanager.com/**");
  await page.getByRole("button", {name:"Allow analytics"}).click();
  await resumedRequest;
  await page.waitForFunction(() => Array.isArray(window.rcoolerMeasurementLayer));
  await awaitRemote(3);
  const other = await context.newPage();
  const otherRequest = other.waitForRequest("https://www.googletagmanager.com/**");
  await other.goto(origin + "/article");
  await otherRequest;
  await other.waitForFunction(() => Array.isArray(window.rcoolerMeasurementLayer));
  await awaitRemote(4);
  const firstReload = page.waitForEvent("load");
  await other.evaluate(() => localStorage.clear());
  await firstReload;
  await page.waitForTimeout(100);
  assert.equal(remote,4);
  await other.close();
  await page.getByRole("button", {name:"Allow analytics"}).waitFor();
  policy = 2;
  await page.getByRole("button", {name:"Allow analytics"}).click();
  await page.waitForTimeout(100);
  assert.equal(remote,4);
  enabled = false;
  await page.reload();
  await page.waitForTimeout(100);
  assert.equal(remote,4);
  const disabledCalls = calls;
  await page.evaluate(() => history.pushState({}, "", "/private"));
  await page.waitForTimeout(100);
  assert.equal(calls, disabledCalls);
  assert.equal(new URL(page.url()).pathname, "/private");
  enabled = true; policy = 3;
  await page.evaluate(epochValue => localStorage.setItem("rcooler.measurement-consent.v1.019ac000-0000-7000-8000-000000000001",
    JSON.stringify({policy:3,id:"G-TEST123",epoch:epochValue,allow:true})), epoch);
  delayNext = true;
  const race = await context.newPage();
  await race.goto(origin + "/article", {waitUntil:"domcontentloaded"});
  await race.evaluate(() => history.pushState({}, "", "/private"));
  await race.waitForURL(origin + "/private");
  await race.waitForTimeout(500);
  assert.equal(remote,4);
  await race.close();
  // A restored installation can reuse the numeric version and destination, but not its epoch.
  epoch = "019ac000-0000-7000-8000-000000000002";
  await page.goto(origin + "/article");
  await page.getByRole("button", {name:"Allow analytics"}).waitFor();
  assert.equal(remote,4);
  await page.evaluate(() => localStorage.clear());
  stallNext = true;
  await page.reload();
  await page.waitForTimeout(4500);
  assert.equal(await page.getByRole("button", {name:"Allow analytics"}).count(), 0);
  assert.equal(remote,4);
  await page.reload();
  const finalRequest = page.waitForRequest("https://www.googletagmanager.com/**");
  await page.getByRole("button", {name:"Allow analytics"}).click();
  await finalRequest;
  await page.waitForFunction(() => Array.isArray(window.rcoolerMeasurementLayer));
  await awaitRemote(5);
  const disabledReload = page.waitForEvent("load", {timeout:16000});
  enabled = false;
  await disabledReload;
  await page.waitForTimeout(100);
  assert.equal(remote,5);
  assert.ok(calls >= 4);
});

test("English, Ukrainian and Arabic consent labels use native catalog text", {timeout:30_000}, async t => {
  const catalogs = {};
  const template = await readFile(new URL("../../internal/rendering/default.html", import.meta.url), "utf8");
  const styles = template.match(/<style>([\s\S]*?)<\/style>/)?.[1];
  assert.ok(styles);
  for (const locale of ["en", "uk", "ar"]) {
    catalogs[locale] = JSON.parse(await readFile(new URL(`../../internal/i18n/locales/${locale}.json`, import.meta.url), "utf8")).measurement;
  }
  const server = createServer((req, res) => {
    const request = new URL(req.url, "http://fixture");
    if (request.pathname === "/config") {
      const locale = request.searchParams.get("lang");
      const messages = catalogs[locale];
      res.writeHead(200, {"Content-Type":"application/json"});
      res.end(JSON.stringify({enabled:true,id:"G-TEST123",policy:1,scope:"019ac000-0000-7000-8000-000000000001",epoch:"00000000-0000-0000-0000-000000000000",text:{
        title:messages["Analytics preferences"],description:messages["Allow this site to use Google Analytics to measure public page visits?"],
        accept:messages["Allow analytics"],reject:messages["Decline analytics"],settings:messages["Analytics preferences"]}}));
    } else if (request.pathname === "/runtime.js") {
      res.writeHead(200, {"Content-Type":"application/javascript"}); res.end(runtime);
    } else {
      const locale = request.pathname.slice(1);
      res.writeHead(200, {"Content-Type":"text/html; charset=utf-8"});
      res.end(`<!doctype html><html lang="${locale}" dir="${locale === "ar" ? "rtl" : "ltr"}"><head><style>${styles}</style><script defer src="/runtime.js" data-measurement-config="/config"></script></head><body><main>Article</main></body></html>`);
    }
  });
  await new Promise(resolve => server.listen(0,"127.0.0.1",resolve));
  const browser = await chromium.launch({headless:true, channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  t.after(async () => {await browser.close(); await new Promise(resolve => server.close(resolve));});
  let remote = 0;
  for (const locale of ["en", "uk", "ar"]) {
    const context = await browser.newContext({viewport:{width:320,height:640}});
    await context.route("https://www.googletagmanager.com/**", async route => {remote++; await route.abort();});
    const page = await context.newPage();
    await page.goto(`http://127.0.0.1:${server.address().port}/${locale}`);
    const allow = page.getByRole("button", {name:catalogs[locale]["Allow analytics"]});
    await allow.waitFor();
    assert.equal(await allow.evaluate(el => getComputedStyle(el).direction), locale === "ar" ? "rtl" : "ltr");
    assert.equal(await allow.evaluate(el => document.activeElement === el), false);
    const prompt = page.locator(".rcooler-measurement-prompt");
    const bounds = await prompt.boundingBox();
    assert.ok(bounds && bounds.x >= 0 && bounds.x + bounds.width <= 320);
    await page.getByRole("button", {name:catalogs[locale]["Decline analytics"]}).click();
    const preferences = page.getByRole("button", {name:catalogs[locale]["Analytics preferences"]});
    await preferences.click();
    assert.equal(await allow.evaluate(el => document.activeElement === el), true);
    await page.getByRole("button", {name:catalogs[locale]["Decline analytics"]}).click();
    assert.equal(await preferences.evaluate(el => document.activeElement === el), true);
    assert.equal(remote,0);
    await context.close();
  }
});
