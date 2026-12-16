import assert from "node:assert/strict";
import test from "node:test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

// The SEO section: the dashboard's counts and links, one SEO settings form across six tabs (the
// draft survives tab and menu switches, checks mirror the server, title placeholders and the
// separator, robots and schema per type, verification codes, robots.txt, the media picker sets
// the social image, a stale save keeps the edits), the old /admin/seo address and the editor's view.
test("SEO section edits the site defaults across tabs and keeps old addresses", {timeout: 90_000}, async () => {
  const {outputFiles} = await build({
    entryPoints: [fileURLToPath(new URL("../src/main.tsx", import.meta.url))], bundle: true,
    platform: "browser", format: "esm", write: false, jsx: "automatic",
  });
  const css = await readFile(new URL("../dist/admin.css", import.meta.url));
  const id = number => `90000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const operator = {username: "owner", role: "admin", site_id: "site", user_id: "owner-id", capabilities:["content","publish","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"],  
    public_origin: "https://garden.example"};
  const editor = {username: "editor", role: "editor", site_id: "site", user_id: "editor-id", capabilities:["content"],  
    public_origin: "https://garden.example"};
  let session = operator;
  const share = {version_id: id(1), file_id: id(101), name: "share.jpg", detected_type: "image/jpeg", bytes: 2048, editorial: true, featured_rendition: true};
  const banner = {version_id: id(2), file_id: id(102), name: "banner.png", detected_type: "image/png", bytes: 4096, editorial: true, featured_rendition: true};
  const svg = {...banner, version_id: id(4), file_id: id(104), name: "mark.svg", detected_type: "image/svg+xml"};
  const privateLogo = {version_id: id(3), file_id: id(103), name: "private-logo.png", detected_type: "image/png", bytes: 512, editorial: false, featured_rendition: false};
  let saved = {version: 1, settings: {title_pattern: "{title} | Garden", social_image: share.version_id,
    types: {post: {description: "Posts from the garden"}}}};
  const puts = [];
  const overview = {drafts: 12, uneditable: 1, missing_title: 9, missing_description: 5, missing_focus: 7, noindex: 2, never_published: 3,
    pending_changes: 4, complete: true, quality: {missing_alt: 3}};
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://localhost");
    const json = (value, status = 200, headers = {}) => {
      response.writeHead(status, {"Content-Type": status >= 400 ? "application/problem+json" : "application/json", ...headers});
      response.end(JSON.stringify(value));
    };
    if (url.pathname === "/bundle.js") {response.setHeader("Content-Type", "application/javascript"); response.end(outputFiles[0].text); return;}
    if (url.pathname === "/admin.css") {response.setHeader("Content-Type", "text/css"); response.end(css); return;}
    if (url.pathname === "/api/v1/session") return json(session);
    if (url.pathname === "/api/v1/types") return json({items: [{type_id: id(10), key: "post", label: "Posts"}, {type_id: id(11), key: "seed", label: "Seeds"}]});
    if (url.pathname === "/api/v1/content") return json({items: []});
    if (url.pathname === "/api/v1/seo/overview") return json(overview);
    if (url.pathname === "/api/v1/seo/drafts") return json({items: []});
    if (url.pathname === "/api/v1/media/selections/summaries") {
      const ids = (url.searchParams.get("ids") ?? "").split(",");
      return json({items: [share, banner, privateLogo].filter(item => ids.includes(item.version_id))});
    }
    if (url.pathname === "/api/v1/media/files") return json({...svg, version_id: id(5), file_id: id(105), name: "new.svg", featured_rendition: false});
    if (url.pathname === "/api/v1/media/selections") return json({items: [banner, privateLogo, share, svg]});
    if (url.pathname === "/api/v1/site/seo") {
      if (session !== operator) return json({type: "urn:pressprout:problem:forbidden", status: 403, title: "Forbidden"}, 403);
      if (request.method === "PUT") {
        let body = "";
        for await (const chunk of request) body += chunk;
        const settings = JSON.parse(body);
        puts.push({tag: request.headers["if-match"], settings});
        if (request.headers["if-match"] !== `"${saved.version}"`) {
          return json({type: "urn:pressprout:problem:stale", status: 409, title: "Stale"}, 409, {ETag: `"${saved.version}"`});
        }
        saved = {version: saved.version + 1, settings};
      }
      return json(saved, 200, {ETag: `"${saved.version}"`});
    }
    if (url.pathname.startsWith("/api/")) return json({type: "urn:pressprout:problem:not-found", status: 404, title: "Not found"}, 404);
    response.setHeader("Content-Type", "text/html");
    response.setHeader("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:");
    response.end('<link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  let browser;
  try {
    browser = await chromium.launch({channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US", viewport: {width: 1440, height: 1000}});
    page.setDefaultTimeout(8000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const dialogs = [];
    page.on("dialog", dialog => { dialogs.push(dialog.message()); void dialog.dismiss(); });

    // The dashboard counts drafts and checks the site defaults.
    await page.goto(origin + "/admin/seo/dashboard");
    await page.getByRole("heading", {name: "SEO dashboard", exact: true}).waitFor();
    const tiles = page.getByRole("list", {name: "Drafts at a glance"});
    await tiles.getByRole("link", {name: "5 No search description of their own"}).waitFor();
    assert.equal(await tiles.getByRole("link", {name: "12 Drafts checked"}).getAttribute("href"), "/admin/seo/drafts");
    const defaults = page.locator(".ps-seo-defaults");
    await defaults.getByText("share.jpg", {exact: true}).waitFor();
    await defaults.getByText("{title} | Garden", {exact: true}).waitFor();
    assert.equal(await defaults.getByRole("img", {name: "Needs attention"}).count(), 2, "description and organization are missing");
    assert.equal(await page.locator(".ps-seo-quality").getByText("3", {exact: true}).count(), 1);
    assert.equal(await page.getByRole("link", {name: "Open quality findings"}).getAttribute("href"), "/admin/quality");
    assert.equal(await page.locator(".ps-seo-tools").getByRole("link", {name: "Open"}).first().getAttribute("href"), "/admin/tools/redirects");
    assert.equal(await page.locator(".ps-seo-sitemaps").getByRole("link", {name: "View"}).first().getAttribute("href"), "https://garden.example/sitemap.xml");
    await page.getByText("Drafts in an older body format: 1.", {exact: false}).waitFor();
    assert.equal(await menuEntry(page, "Dashboard").getAttribute("aria-current"), "page");

    // General: the pattern is checked as the server does; switching tabs keeps the draft.
    await openMenuEntry(page, "General");
    await page.getByRole("heading", {name: "SEO settings", exact: true}).waitFor();
    const save = page.getByRole("button", {name: "Save changes", exact: true});
    const pattern = page.getByRole("textbox", {name: "Title pattern", exact: true});
    assert.equal(await pattern.inputValue(), "{title} | Garden");
    assert.equal(await save.isDisabled(), true);
    await pattern.fill("Garden");
    await page.getByText("Use {title} exactly once; {site} and {sep} are the other placeholders.").waitFor();
    assert.equal(await save.isDisabled(), true);
    await pattern.fill("{title} {sep} {site}");
    await page.getByText("Example: Planting a rain garden – Garden Commons", {exact: false}).waitFor();
    await page.getByRole("radio", {name: "|", exact: true}).check();
    await page.getByText("Example: Planting a rain garden | Garden Commons", {exact: false}).waitFor();
    await page.getByRole("textbox", {name: "Custom separator", exact: true}).fill(" / ");
    await page.getByText("Use up to 8 characters without spaces at either end or braces.").waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("radio", {name: "|", exact: true}).check();
    await page.getByRole("textbox", {name: "Default search description", exact: true}).fill("Seeds, tools and know-how.");
    assert.equal(await save.isEnabled(), true);

    await page.getByRole("navigation", {name: "SEO settings sections"}).getByRole("link", {name: "Titles & Meta"}).click();
    await page.getByRole("textbox", {name: "Title pattern for Seeds"}).fill("{title} seeds");
    await page.getByText("Example: Planting a rain garden seeds").waitFor();
    assert.equal(await page.getByRole("textbox", {name: "Default search description for Posts"}).inputValue(), "Posts from the garden");
    await page.getByRole("group", {name: "Robots for Seeds"}).getByRole("checkbox", {name: "No index", exact: true}).check();
    await page.getByText("Kept out of sitemaps, feeds and language alternates.").waitFor();
    await page.getByRole("combobox", {name: "Schema type for Posts"}).selectOption("BlogPosting");
    assert.match(page.url(), /\/admin\/seo\/settings\?tab=titles$/);

    // Social through the menu: the picker sets an image with a public rendition; X without "@".
    await openMenuEntry(page, "Social");
    assert.equal(await menuEntry(page, "Social").getAttribute("aria-current"), "page");
    const social = page.locator(".ps-seo-image").first();
    await social.getByText("share.jpg", {exact: true}).waitFor();
    await social.getByText("Public rendition on").waitFor();
    await social.getByRole("button", {name: "Change image: Default social image"}).click();
    const picker = page.getByRole("dialog", {name: "Default social image"});
    await picker.getByText("SEO images must be JPEG, PNG, GIF or WebP. SVG is unavailable.").waitFor();
    assert.equal(await picker.getByRole("button", {name: "mark.svg"}).isDisabled(), true);
    await picker.getByRole("button", {name: "banner.png", exact: true}).click();
    await picker.getByRole("button", {name: "Use this image", exact: true}).click();
    await picker.waitFor({state: "detached"});
    await social.getByText("banner.png", {exact: true}).waitFor();
    await page.getByRole("textbox", {name: "X username"}).fill("@garden_commons");

    // Schema: a logo without a public rendition and profiles without an address are refused.
    await page.getByRole("navigation", {name: "SEO settings sections"}).getByRole("link", {name: "Schema"}).click();
    await page.getByRole("textbox", {name: "Social profiles"}).fill("https://social.example/garden");
    await page.getByText("Profiles and a logo need the organization's address.").first().waitFor();
    await page.getByText("Fix the marked fields on", {exact: false}).waitFor({state: "detached"});
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("textbox", {name: "Organization name"}).fill("Garden Commons");
    await page.getByRole("textbox", {name: "Organization address"}).fill("https://garden.example/about");
    await page.getByRole("button", {name: "Choose image: Logo"}).click();
    const logoPicker = page.getByRole("dialog", {name: "Logo"});
    assert.equal(await logoPicker.getByRole("button", {name: "mark.svg"}).isDisabled(), true);
    await logoPicker.getByRole("tab", {name: "Upload files"}).click();
    await logoPicker.locator('input[type=file]').setInputFiles({name: "new.svg", mimeType: "image/svg+xml", buffer: Buffer.from("<svg/>")});
    assert.equal(await logoPicker.getByRole("button", {name: "new.svg"}).isDisabled(), true);
    assert.equal(await logoPicker.getByRole("button", {name: "Use this image"}).isDisabled(), true);
    await logoPicker.getByRole("button", {name: "private-logo.png", exact: true}).click();
    await logoPicker.getByRole("button", {name: "Use this image", exact: true}).click();
    await page.getByText("Turn on the public rendition of this image in the media library, or choose another.").waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.locator(".ps-seo-image").getByRole("button", {name: "Remove: Logo"}).click();
    assert.equal(await save.isEnabled(), true);

    // Webmaster tools: a pasted meta tag keeps its code; robots.txt shows the file crawlers get.
    await openMenuEntry(page, "Webmaster tools");
    await page.getByRole("textbox", {name: "Google Search Console"}).fill('<meta name="google-site-verification" content="g-123_abc" />');
    await page.getByRole("textbox", {name: "Bing Webmaster Tools"}).fill("not a code!");
    await page.getByText("Paste the verification code or its meta tag.").waitFor();
    assert.equal(await save.isDisabled(), true);
    await page.getByRole("textbox", {name: "Bing Webmaster Tools"}).fill("");
    await openMenuEntry(page, "robots.txt");
    await page.getByRole("textbox", {name: "Rules"}).fill("User-agent: *\nDisallow: /drafts/\n");
    const served = page.locator(".ps-seo-robots-preview pre");
    await served.getByText("Sitemap: https://garden.example/sitemap.xml", {exact: false}).waitFor();
    assert.match(await served.textContent(), /^User-agent: \*\nDisallow: \/drafts\/\n\nSitemap: /);
    assert.equal(await page.getByRole("link", {name: "Open the saved robots.txt"}).getAttribute("href"), "https://garden.example/robots.txt");
    assert.equal(await save.isEnabled(), true);
    assert.deepEqual(dialogs, [], "switching tabs of one form must not ask to leave");

    // Someone saved meanwhile: the stale save keeps the edits and offers both copies.
    saved = {version: 2, settings: {...saved.settings, description: "Changed elsewhere"}};
    await save.click();
    await page.getByText("These settings changed elsewhere. Your edits are still here.").waitFor();
    await page.getByRole("button", {name: "Review saved settings"}).click();
    await page.getByRole("button", {name: "Keep my changes"}).click();
    await save.click();
    await page.getByText("SEO settings saved. Public pages use them at once.").waitFor();
    assert.deepEqual(puts.map(put => put.tag), ['"1"', '"2"']);
    assert.deepEqual(puts.at(-1).settings, {
      title_pattern: "{title} {sep} {site}", title_separator: "|", description: "Seeds, tools and know-how.",
      organization_name: "Garden Commons", organization_url: "https://garden.example/about", x_username: "garden_commons",
      social_image: banner.version_id, organization_same_as: ["https://social.example/garden"],
      verification: {google: "g-123_abc"}, robots_txt: "User-agent: *\nDisallow: /drafts/",
      types: {post: {description: "Posts from the garden", schema_type: "BlogPosting"}, seed: {title_pattern: "{title} seeds", robots: {noindex: true}}},
    });
    assert.equal(await save.isDisabled(), true);

    // The old editorial address opens SEO drafts in the SEO section.
    await page.goto(origin + "/admin/seo");
    await page.getByRole("heading", {name: "SEO drafts", level: 1, exact: true}).waitFor();
    assert.equal(await menuEntry(page, "SEO drafts").getAttribute("aria-current"), "page");

    // An account without the seo capability has no SEO section.
    session = editor;
    await page.goto(origin + "/admin/seo/dashboard");
    await page.getByRole("heading", {name: "This screen is not available"}).waitFor();
    assert.equal(await menuEntry(page, "SEO drafts").count(), 0);
    await page.goto(origin + "/admin/seo/settings?tab=social");
    await page.getByRole("heading", {name: "SEO settings", exact: true}).waitFor({state: "detached"});
    assert.deepEqual(errors, []);
  } finally {
    await browser?.close();
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
  }
});
