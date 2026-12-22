import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// The desk for narrow custom roles. The mocked API refuses what the server refuses for the same
// grant, so a screen or background request the role cannot use shows up as a refused address.
const origin = "http://roles.localhost";
const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const type = {type_id:id(1), key:"post", label:"Post"};
const field = {id:id(2), key:"topic", label:"Topic", kind:"text"};
const article = {content_id:id(3), type_id:type.type_id, type_key:"post", title:"Seed list", locale:"en", slug:"seed-list", version:1, draft_revision:1};
const allModules = ["forms", "discussion", "downloads", "analytics", "consent", "api-keys", "quality", "collaboration"];

let bundle;
async function openDesk(capabilities, {locale = "", modules = allModules, ...more} = {}) {
  bundle ??= build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"})
    .then(result => result.outputFiles[0].text);
  const script = await bundle;
  const has = (...names) => names.some(name => capabilities.includes(name));
  const drafts = has("content", "seo", "publish"), siteWide = !locale;
  const settings = has("settings") && siteWide, forms = settings || has("forms") && siteWide;
  const on = name => modules.includes(name);
  // Whether the grant may use an address, its answer, and the module it belongs to.
  const routes = [
    [/^\/types$/, drafts || forms, () => ({items:[type]})],
    [/^\/types\/[^/]+$/, drafts || forms, () => ({version:1, definition:{...type, fields:[field]}})],
    [/^\/content\/counts$/, drafts, () => ({types:[], locales:["en"]})],
    [/^\/content(\/recent-edits|\/filters)?$/, drafts, () => ({items:[article], total:1})],
    [/^\/(reviews|editorial-calendar)$/, drafts, () => ({items:[]})],
    [/^\/quality$/, drafts, () => ({items:[]}), "quality"],
    [/^\/site\/reading$/, settings, () => ({version:1, default_locale:"en", locales:[{locale:"en"}, {locale:"fr"}]})],
    [/^\/site\/editing$/, drafts || settings, () => ({version:1, exclusive_editing:false}), "collaboration"],
    [/^\/site\/health$/, settings, () => ({database:{engine:"postgres", server_version:"17.2"}, schema:{version:1, required:1, dirty:false}})],
    [/^\/(mail|mail\/health|backups|diagnostics)$/, settings, () => ({items:[], counts:{}, workers:[], configured:false, enabled:false})],
    [/^\/media\/files\/months$/, has("media") && siteWide, () => ({items:[{month:"2026-10", files:3}]})],
    [/^\/forms$/, settings || has("forms"), () => ({items:[]}), "forms"],
    [/^\/forms\/[^/]+$/, forms, () => ({key:"contact", version:1}), "forms"],
    [/^\/recaptcha\/settings$/, forms, () => ({settings:{version:0, enabled:false, site_key:""}, secret_configured:false, test_key:false}), "forms"],
    [/^\/form-submissions$/, has("forms"), () => ({items:[]}), "forms"],
    [/^\/analytics\/summary$/, has("analytics") && siteWide, () => ({enabled:true, views:0, previous_views:0, days:[], top_articles:[]}), "analytics"],
    [/^\/measurement\/settings$/, settings, () => ({enabled:true, measurement_id:"G-TEST123", version:1}), "consent"],
    [/^\/analytics\/integrations\/google\/dashboard$/, (settings || has("analytics")) && siteWide && (on("analytics") || on("consent")), () => ({days:28,
      connection:{connected:true, config:{}, version:1, has_secrets:{}, linked_services:[{id:"ga4", name:"Site tag", enabled:true}]},
      first_party:{referred_views:4, consent_total:0, consent_accepted:0}})],
    [/^\/session\/notifications$/, true, () => ({available:false, version:0, recovery_address:false, notifications:[]})],
    [/^\/session\//, true, () => ({items:[], social_providers:[]})],
  ];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const refused = [], saved = [], errors = [];
  const page = await browser.newPage({locale:"en-US", viewport:{width:1280, height:900}});
  page.setDefaultTimeout(5_000);
  page.on("pageerror", error => errors.push(error.message));
  await page.route(origin + "/**", async route => {
    const request = route.request();
    const {pathname} = new URL(request.url());
    if (/^\/admin\/[^.]*$/.test(pathname)) return route.fulfill({contentType:"text/html",
      body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
    if (pathname === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:script});
    const path = pathname.replace("/api/v1", "");
    if (path === "/session") return route.fulfill({json:{site_id:id(8), user_id:id(9), username:"narrow", role:"custom:narrow", capabilities, locale, modules,
      public_origin:"https://public.example", ...more}});
    const [, allowed, answer, module] = routes.find(([pattern]) => pattern.test(path)) ?? [];
    if (!allowed || module && !on(module)) {
      refused.push(`${request.method()} ${path}`);
      return route.fulfill({status:allowed ? 404 : 403, contentType:"application/problem+json", body:JSON.stringify({title:"Refused", detail:"Refused for this role."})});
    }
    if (request.method() !== "GET") saved.push({path, body:request.postDataJSON()});
    return route.fulfill({json:answer()});
  });
  const menu = page.getByRole("navigation", {name:"Workspace", exact:true});
  return {page, menu, refused, saved, errors,
    open: async path => { await page.goto(origin + "/admin/" + path);
      await menu.waitFor().catch(error => { throw errors.length ? new Error(errors.join("\n")) : error; }); },
    address: () => new URL(page.url()).pathname,
    links: () => menu.getByRole("link").evaluateAll(links => links.map(link => link.getAttribute("href"))),
    /** Nothing the role may not use was asked for, and no error reached the reader. */
    clean: async name => {
      await page.waitForLoadState("networkidle");
      assert.deepEqual(refused, [], `${name}: refused requests`);
      assert.deepEqual(errors, [], `${name}: page errors`);
      assert.equal(await page.getByText("Could not load content types.").count(), 0, `${name}: types notice`);
    },
    close: () => browser.close()};
}

const heading = (desk, name) => desk.page.getByRole("heading", {name, level:1, exact:true}).waitFor();

for (const {name, capabilities, home, title, link, linkTitle} of [
  {name:"media", capabilities:["media"], home:"/admin/overview", title:"Overview", link:"profile", linkTitle:"Profile"},
  {name:"analytics", capabilities:["analytics"], home:"/admin/overview", title:"Overview", link:"analytics/google", linkTitle:"Google"},
  {name:"forms", capabilities:["forms"], home:"/admin/contributions", title:"Contributions", link:"tools/forms", linkTitle:"Form builder"},
  {name:"settings", capabilities:["settings"], home:"/admin/overview", title:"Overview", link:"settings/writing", linkTitle:"Writing settings"},
  {name:"drafts", capabilities:["content"], home:"/admin/", title:"Articles", link:"calendar", linkTitle:"Editorial calendar"},
]) {
  test(`a ${name} role opens the desk and a direct address without refused requests`, {timeout:60_000}, async () => {
    const desk = await openDesk(capabilities, {analytics_providers:["google"]});
    try {
      await desk.open("");
      await heading(desk, title);
      assert.equal(desk.address(), home);
      await desk.clean(name + " index");
      await desk.open(link);
      await heading(desk, linkTitle);
      await desk.clean(name + " direct address");
      if (name !== "drafts") {
        await desk.open("articles");
        await heading(desk, "This screen is not available");
        await desk.page.locator("main").getByRole("link", {name:title, exact:true}).click();
        await heading(desk, title);
        await desk.clean(name + " unavailable screen");
      }
    } finally { await desk.close(); }
  });
}

test("a role without any area starts on its profile", {timeout:60_000}, async () => {
  const desk = await openDesk([]);
  try {
    await desk.open("");
    await heading(desk, "Profile");
    assert.equal(desk.address(), "/admin/profile");
    assert.ok(!(await desk.links()).includes("/admin/overview"));
    await desk.clean("no area");
  } finally { await desk.close(); }
});

test("a site-wide forms role creates a form", {timeout:60_000}, async () => {
  const desk = await openDesk(["forms"]);
  try {
    await desk.open("tools/forms");
    const {page} = desk;
    await page.getByLabel("Form key").fill("contact");
    await page.getByLabel("Title", {exact:true}).fill("Contact");
    await page.getByLabel("Content type").selectOption(type.type_id);
    await page.getByLabel(/^Topic/).check();
    await page.getByRole("button", {name:"Save form", exact:true}).click();
    await page.getByText("Form saved.").waitFor();
    assert.deepEqual(desk.saved.map(({path, body}) => [path, body.type_id, body.field_ids]), [["/forms/contact", type.type_id, [field.id]]]);
    await desk.clean("forms");
  } finally { await desk.close(); }
});

test("a language-scoped role keeps its drafts and submissions without site-wide controls", {timeout:60_000}, async () => {
  const desk = await openDesk(["content", "seo", "forms"], {locale:"fr"});
  try {
    await desk.open("");
    await heading(desk, "Articles");
    const links = await desk.links();
    for (const path of ["contributions", "seo/dashboard", "seo/drafts"]) assert.ok(links.includes("/admin/" + path), path);
    for (const path of ["tools/redirects", "tools/404", "tools/forms", "seo/settings"]) assert.ok(!links.includes("/admin/" + path), path);
    await desk.open("contributions");
    await heading(desk, "Contributions");
    await desk.clean("scoped");
    await desk.open("tools/redirects");
    await heading(desk, "This screen is not available");
  } finally { await desk.close(); }
});

test("Google reports stay open with Consent off, without its tag controls", {timeout:60_000}, async () => {
  const desk = await openDesk(["analytics", "settings"], {modules:allModules.filter(name => name !== "consent"), analytics_providers:["google"]});
  try {
    await desk.open("analytics/google");
    const {page} = desk;
    await page.getByRole("tab", {name:"Connected services", exact:true}).click();
    await page.getByText("Site tag", {exact:true}).waitFor();
    await page.getByText("Paused", {exact:true}).waitFor();
    assert.equal(await page.getByRole("button", {name:"Save GA4 tag", exact:true}).count(), 0);
    assert.equal(await page.getByRole("link", {name:"Manage services", exact:true}).count(), 0);
    assert.ok((await desk.links()).includes("/admin/analytics/google"));
    await desk.clean("consent off");
  } finally { await desk.close(); }
});
