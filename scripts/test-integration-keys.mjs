import assert from "node:assert/strict";
import {pathToFileURL} from "node:url";

// This driver accepts only the disposable native fixture. Secrets arrive on
// stdin and stay in memory; neither browser traces nor response bodies are saved.
let step = "fixture input";
let browser;
const progress = value => {step = value; console.log("key-desk-proof: " + value);};
try {
  const origin = new URL(process.argv[2]);
  assert.equal(origin.protocol, "http:");
  assert.equal(origin.hostname, "127.0.0.1");
  assert.equal(origin.pathname, "/");
  assert.equal(origin.search + origin.hash + origin.username + origin.password, "");
  let input = "";
  for await (const chunk of process.stdin) {input += chunk; assert.ok(input.length <= 8192);}
  const fixture = JSON.parse(input);
  input = "";
  for (const name of ["owner_username", "owner_password", "writer_username", "writer_password", "writer_id", "article_id", "other_article_id", "type_id"]) assert.ok(typeof fixture[name] === "string" && fixture[name]);
  const base = origin.origin;
  const dependency = process.env.PRESSPROUT_PLAYWRIGHT_MODULE
    ? pathToFileURL(process.env.PRESSPROUT_PLAYWRIGHT_MODULE).href
    : new URL("../admin/node_modules/playwright/index.mjs", import.meta.url).href;
  const {chromium} = await import(dependency);
  browser = await chromium.launch({headless:true, channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  let pageErrors = 0;
  const signIn = async (username, password) => {
    const context = await browser.newContext({locale:"en-US", viewport:{width:1440,height:1000}});
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    page.on("pageerror", () => {pageErrors++;});
    await page.goto(base + "/admin/integration-keys");
    await page.getByLabel("Username", {exact:true}).fill(username);
    await page.getByLabel("Password", {exact:true}).fill(password);
    await page.getByRole("button", {name:"Sign in", exact:true}).click();
    await page.getByRole("button", {name:"Create key", exact:true}).waitFor();
    return {context, page};
  };
  const credential = async page => {
    const field = page.getByLabel("Key secret", {exact:true});
    await field.waitFor();
    const value = await field.inputValue();
    assert.ok(/^ppk1_[a-f0-9-]{36}_[A-Za-z0-9_-]{43}$/.test(value));
    assert.equal(await page.evaluate(() => JSON.stringify({...localStorage,...sessionStorage}).includes("ppk1_")), false);
    await page.getByRole("button", {name:"I have saved the secret", exact:true}).click();
    assert.equal(await field.count(), 0);
    return value;
  };
  const create = async (page, name, scoped) => {
    await page.getByRole("button", {name:"Create key", exact:true}).click();
    const form = page.locator("main form");
    await form.getByLabel("Key name", {exact:true}).fill(name);
    if (scoped) {
      await form.getByLabel("Save drafts", {exact:true}).check();
      await form.getByLabel("Language", {exact:true}).fill("en");
      await form.getByLabel("Content type", {exact:true}).selectOption(fixture.type_id);
      const picker = form.getByRole("group", {name:"Selected article", exact:true});
      await picker.getByRole("button", {name:"Choose article", exact:true}).click();
      await picker.getByRole("button", {name:"Search", exact:true}).click();
      await picker.getByRole("button", {name:/Key Desk article/}).click();
    }
    const expires = await page.evaluate(() => {
      const date = new Date(Date.now() + 3600000), pad = value => String(value).padStart(2,"0");
      return `${date.getFullYear()}-${pad(date.getMonth()+1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
    });
    await form.getByLabel("Expiry (your time zone)", {exact:true}).fill(expires);
    await form.getByRole("button", {name:"Create key", exact:true}).click();
    return credential(page);
  };
  const request = (key, path, options = {}) => fetch(base + path, {...options,
    headers:{Authorization:"Bearer " + key, ...(options.headers ?? {})}, signal:AbortSignal.timeout(15000)});
  const articlePath = "/api/v1/content/" + fixture.article_id;
  const otherPath = "/api/v1/content/" + fixture.other_article_id;
  progress("owner sign in and create");
  const owner = await signIn(fixture.owner_username, fixture.owner_password);
  let key = await create(owner.page, "Native owner key", true);
  progress("native read and draft save");
  let response = await request(key, articlePath);
  assert.equal(response.status, 200);
  const tag = response.headers.get("etag");
  const article = await response.json();
  assert.equal(article.title, "Key Desk article");
  response = await request(key, articlePath, {method:"HEAD"});
  assert.equal(response.status, 200); assert.equal(await response.text(), "");
  assert.ok([403,404].includes((await request(key, otherPath)).status));
  assert.equal((await request(key, articlePath, {headers:{Origin:base}})).status, 403);
  assert.equal((await owner.context.request.get(base+articlePath, {headers:{Authorization:"Bearer "+key}})).status(), 400);
  const draft = {title:"Saved by native key", slug:article.slug, body:article.body, values:article.values ?? []};
  response = await request(key, articlePath, {method:"PUT", headers:{"Content-Type":"application/json", "If-Match":tag}, body:JSON.stringify(draft)});
  assert.equal(response.status, 200); assert.equal((await response.json()).title, draft.title);
  assert.equal((await request(key, articlePath, {method:"PUT", headers:{"Content-Type":"application/json", "If-Match":tag}, body:JSON.stringify(draft)})).status, 412);
  progress("reduce rotate and revoke");
  await owner.page.getByRole("button", {name:"Reduce access", exact:true}).click();
  await owner.page.getByLabel("Save drafts", {exact:true}).uncheck();
  await owner.page.getByRole("button", {name:"Save reduced access", exact:true}).click();
  await owner.page.getByText("Key updated.", {exact:true}).waitFor();
  response = await request(key, articlePath); assert.equal(response.status, 200);
  const reducedTag = response.headers.get("etag");
  response = await request(key, articlePath, {method:"PUT", headers:{"Content-Type":"application/json", "If-Match":reducedTag}, body:JSON.stringify(draft)});
  assert.ok([401,403].includes(response.status)); assert.equal(response.headers.get("etag"), null);
  await owner.page.getByRole("button", {name:"Rotate secret", exact:true}).click();
  await owner.page.getByRole("button", {name:"Confirm rotation", exact:true}).click();
  const rotated = await credential(owner.page);
  assert.ok(rotated !== key);
  assert.equal((await request(key, articlePath)).status, 401);
  key = rotated;
  assert.equal((await request(key, articlePath)).status, 200);
  await owner.page.getByRole("button", {name:"Revoke key", exact:true}).click();
  await owner.page.getByRole("button", {name:"Confirm revocation", exact:true}).click();
  await owner.page.getByText("Revoked", {exact:true}).waitFor();
  assert.equal((await request(key, articlePath)).status, 401);
  progress("scoped writer and ordinary logout");
  const writer = await signIn(fixture.writer_username, fixture.writer_password);
  const writerKey = await create(writer.page, "Native writer key", false);
  assert.equal((await request(writerKey, articlePath)).status, 200);
  assert.ok([403,404].includes((await request(writerKey, otherPath)).status));
  assert.ok((await writer.context.request.delete(base+"/api/v1/session", {headers:{Origin:base}})).ok());
  await writer.context.close();
  assert.equal((await request(writerKey, articlePath)).status, 200);
  progress("operator inspection and revocation");
  await owner.page.goto(base + "/admin/user-integration-keys/" + fixture.writer_id);
  await owner.page.getByRole("button", {name:"Revoke key", exact:true}).waitFor();
  for (const name of ["Create key", "Rotate secret", "Reduce access"]) assert.equal(await owner.page.getByRole("button", {name,exact:true}).count(), 0);
  await owner.page.getByRole("button", {name:"Revoke key", exact:true}).click();
  await owner.page.getByRole("button", {name:"Confirm revocation", exact:true}).click();
  await owner.page.getByText("Revoked", {exact:true}).waitFor();
  assert.equal((await request(writerKey, articlePath)).status, 401);
  assert.equal(pageErrors, 0);
  await owner.context.close();
  progress("passed");
} catch {
  console.error("key-desk-proof: failed " + step);
  process.exitCode = 1;
} finally {
  if (browser) await browser.close();
}
