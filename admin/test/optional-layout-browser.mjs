import assert from "node:assert/strict";
import {mkdir} from "node:fs/promises";
import {join} from "node:path";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("optional desk destinations and recovery screens fit desktop and narrow viewports", {timeout:60000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),
    entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]});
  const css = styles[0].text;
  const origin = "http://optional-desk.localhost";
  const output = process.env.PRESSPROUT_LAYOUT_OUTPUT;
  if (output) await mkdir(output,{recursive:true});
  const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const longHost = "https://" + "editorial".repeat(6) + ".example.test";
  const gateRevision = {version:1,created_at:"2026-12-01T00:00:00Z",operation:"apply",policy:{schema_version:2,mode:"detect-only",exceptions:[],paranoia_level:1,
    protection:{rate_enabled:true,requests_per_minute:600,not_found_per_minute:30,crawler_requests_per_minute:120,crawler_not_found_per_minute:10,
      login_failures:5,reset_attempts:5,window_minutes:10,lockout_minutes:30,brute_force:true,wordpress_probes:true,
      allow_ips:[],block_ips:[],login_paths:["/api/v1/session"],reset_paths:["/api/v1/account-recovery/request"],ignore_404:[]}}};
  const gateSite = {id:id(1),active:gateRevision,catalog:[],history:[gateRevision],events:[],traffic:[],blocks:[]};
  let mode = "operator";
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US",viewport:{width:1440,height:1000}});
    page.setDefaultTimeout(5000);
    page.on("pageerror",error => errors.push(error.message));
    await page.route(origin + "/**",async route => {
      const {pathname:path} = new URL(route.request().url());
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",body:'<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"></head><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script></body></html>'});
      if (path === "/style.css") return route.fulfill({contentType:"text/css",body:css});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/session") return mode === "anonymous" ? route.fulfill({status:401,json:{}}) : route.fulfill({json:{username:"layout-editor",role:mode === "operator" ? "admin" : "editor",site_id:id(1),user_id:id(2),public_origin:"https://example.test",capabilities:["content","publish",...(mode === "operator" ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])],aegrail_gate:true,can_manage_network:true}});
      if (path === "/api/v1/security/geoip") return route.fulfill({json:{settings:{auto_update:false,account_id:"",edition:"GeoLite2-City",interval_hours:6,version:0},
        database:{configured:false,loaded:false},license_key_writable:false,license_key_source:"none"}});
      if (path === "/api/v1/security/ip-rules") return route.fulfill({json:{rules:[],enforced:true,limit_per_list:256,refresh_seconds:15,client_address:"192.0.2.44"}});
      if (path === "/api/v1/security/lockouts") return route.fulfill({json:{checked_at:"2026-12-01T00:00:00Z",accounts:[],scopes:{},unscoped:0}});
      if (path === "/api/v1/security/authenticators") return route.fulfill({json:{enrollment_available:true,operators_without_total:0,roles:[],operators_without:[]}});
      if (path === "/api/v1/security/aegrail-gate" && route.request().resourceType() === "fetch") return route.fulfill({json:{sites:[gateSite]}});
      if (path === "/api/v1/security/aegrail-gate") return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><h1>Host security events</h1><p>Local fixture content. Frame navigation remains independent.</p>'});
      if (path === "/api/v1/network/sites") return route.fulfill({json:{items:[{site_id:id(3),host_id:id(4),display_name:"International editorial publishing workspace",public_origin:longHost,desk_origin:longHost.replace("https://","https://desk."),version:1},{site_id:id(5),host_id:id(6),display_name:"Reserved editorial workspace",public_origin:longHost,desk_origin:longHost.replace("https://","https://desk."),provision_state:"pending",provision_key:"international-editorial-workspace-pending-setup",version:1},{site_id:id(9),host_id:id(10),display_name:"Installed international editorial workspace",public_origin:longHost,desk_origin:longHost.replace("https://","https://desk."),provision_state:"installed",provision_key:"installed-editorial-workspace",version:1}]}});
      if (path === "/api/v1/editorial/media-rights/expiring") return route.fulfill({json:{items:[{version_id:id(7),name:"Photo with a detailed editorial rights description",territory:"GLOBAL",expires_at:"2027-01-01T00:00:00Z"}]}});
      if (path.endsWith("/usage")) return route.fulfill({json:{items:[{content_id:id(8),revision:1,ordinal:1,title:"Editorial article with expiring global rights",locale:"en",location:"featured"}]}});
      if (path === "/api/v1/session/authenticator") return route.fulfill({json:{available:true,enabled:false}});
      if (path === "/api/v1/session/export/fields") return route.fulfill({json:{items:Array.from({length:25},(_,index) => ({
        key:"profile-"+index,title:"Regional editorial profile field group "+(index+1),
      }))}});
      if (path === "/api/v1/session/authenticator/setup") return route.fulfill({json:{secret:"LOCAL-LAYOUT-FIXTURE-NOT-A-REAL-KEY",setup_token:"local-fixture-token"}});
      if (path === "/api/v1/account-recovery") return route.fulfill({json:{enabled:true}});
      if (path === "/api/v1/account-recovery/request") return route.fulfill({status:202,json:{accepted:true}});
      return route.fulfill({json:{items:[],layouts:[]}});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const audit = async label => {
      await page.evaluate(() => document.fonts.ready);
      // A wide list table scrolls inside its own box; the page around it must still fit.
      const metrics = await page.evaluate(() => ({viewport:innerWidth,width:document.documentElement.scrollWidth,main:getComputedStyle(document.querySelector("main")).display,overflow:[...document.querySelectorAll("main input,main select,main button,main iframe,main a")].filter(element => {const rect=element.getBoundingClientRect();return rect.width > 0 && !element.closest(".rc-list-table-scroll") && (rect.right > innerWidth + 1 || rect.left < -1);}).map(element=>({tag:element.tagName,text:element.textContent?.slice(0,70)}))}));
      assert.equal(metrics.width <= metrics.viewport, true,`${label}: ${JSON.stringify(metrics)}`);
      assert.notEqual(metrics.main,"none");
      assert.deepEqual(metrics.overflow,[],label);
      const dialog = page.getByRole("dialog");
      if (await dialog.count()) {
        const bounds = await dialog.boundingBox();
        assert.ok(bounds.x >= 0 && bounds.x + bounds.width <= metrics.viewport,`${label}: dialog fits viewport`);
        assert.equal(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth),true,`${label}: dialog content fits`);
      }
      if (output) await page.screenshot({path:join(output,`${label}.png`),fullPage:true});
      console.log(`${label}: viewport ${metrics.viewport}px, document ${metrics.width}px; main ${metrics.main}`);
    };
    for (const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1000});
      mode="operator";
      await page.goto("about:blank");
      await page.goto(origin + "/admin/");
      const account = page.locator(".ps-account-menu");
      const accountToggle = account.locator(":scope > summary");
      await accountToggle.click();
      const exportsToggle = account.getByText("Export my profile fields",{exact:true});
      await exportsToggle.click();
      const lastGroup = account.getByRole("link",{name:"Download Regional editorial profile field group 25 (JSON)"});
      await lastGroup.waitFor();
      await lastGroup.focus();
      const exportBounds = await account.locator(".ps-account-panel").boundingBox();
      assert.ok(exportBounds.y >= 0 && exportBounds.y + exportBounds.height <= 1000,"account exports stay in the viewport");
      const linkBounds = await lastGroup.boundingBox();
      assert.ok(linkBounds.y >= exportBounds.y && linkBounds.y + linkBounds.height <= exportBounds.y + exportBounds.height,"last export can be reached by keyboard");
      await audit(`account-exports-${width}`);
      await page.keyboard.press("Escape");
      assert.equal(await account.evaluate(element => element.open),false);
      assert.equal(await accountToggle.evaluate(element => element === document.activeElement),true);
      await accountToggle.click();
      // A click on empty page below the account panel: outside the menu, and it opens nothing.
      await page.mouse.click(width - 5, 995);
      assert.equal(await account.evaluate(element => element.open),false);
      await accountToggle.click();
      await exportsToggle.click();
      await button("Authenticator app").click();
      await page.getByRole("dialog",{name:"Authenticator app",exact:true}).waitFor();
      await audit(`authenticator-dialog-${width}`);
      await button("Set up authenticator").click();
      await page.getByLabel("Authenticator code",{exact:true}).waitFor();
      await audit(`authenticator-setup-${width}`);
      await page.keyboard.press("Escape");
      assert.equal(await page.getByRole("dialog").count(),0);
      assert.equal(await account.evaluate(element => element.open),true);
      await accountToggle.click();
      if (width <= 760) {
        await button("Menu").click();
        await menuEntry(page, "Security").focus();
        await page.keyboard.press("Escape");
        assert.equal(await button("Menu").getAttribute("aria-expanded"),"false");
        assert.equal(await button("Menu").evaluate(element => element === document.activeElement),true);
        await button("Menu").click();
        // The phone menu lists only the current section's screens, so Security comes first.
        await openMenuEntry(page, "Security");
        await page.getByRole("heading",{name:"Security",exact:true}).waitFor();
        await button("Menu").click();
        assert.equal(await menuEntry(page, "Aegrail Gate").isVisible(),true);
      }
      await openMenuEntry(page, "Aegrail Gate");
      await page.getByRole("heading",{name:"Aegrail Gate",exact:true}).waitFor();
      await page.getByRole("heading",{name:"Mode",exact:true}).waitFor();
      if (width <= 760) assert.equal(await page.locator("main").evaluate(element => element === document.activeElement),true);
      await audit(`gate-${width}`);
      await button("Raw Gate HTML panel").click();
      await page.frameLocator("iframe").getByRole("heading",{name:"Host security events"}).waitFor();
      await audit(`gate-raw-${width}`);
      if (width <= 760) await button("Menu").click();
      await openMenuEntry(page, "Network");
      await page.getByRole("heading",{name:"Network sites",exact:true}).waitFor();
      await page.getByText("Reserved editorial workspace",{exact:true}).waitFor();
      await audit(`network-${width}`);
      await button("Register site").click();
      await page.getByRole("group",{name:"Register site",exact:true}).waitFor();
      await audit(`network-register-${width}`);
      mode="editor";
      await page.reload();
      if (width <= 760) await button("Menu").click();
      // An editor's Media section holds only the rights report, so on a phone its name opens it.
      await openMenuEntry(page, width <= 760 ? "Media" : "Media rights");
      await page.getByRole("heading",{name:"Expiring media rights",exact:true}).waitFor();
      await button("Find expiring rights").click();
      await page.getByText("Photo with a detailed editorial rights description",{exact:true}).waitFor();
      await audit(`media-rights-${width}`);
      mode="anonymous";
      await page.reload();
      await page.getByRole("heading",{name:"Publishing desk",exact:true}).waitFor();
      await audit(`sign-in-${width}`);
      await button("Forgot your password?").click();
      await page.getByRole("heading",{name:"Reset your password",exact:true}).waitFor();
      await audit(`recovery-${width}`);
      await page.getByLabel("Username",{exact:true}).fill("editor");
      await button("Send reset link").click();
      await page.getByRole("status").filter({hasText:"If this account"}).waitFor();
      await audit(`recovery-confirm-${width}`);
      await page.goto(origin + "/admin/#reset-password=" + "A".repeat(43));
      await page.getByRole("heading",{name:"Choose a new password",exact:true}).waitFor();
      await audit(`reset-${width}`);
      await page.getByLabel("New password",{exact:true}).fill("A local fixture password");
      await page.getByLabel("Confirm new password",{exact:true}).fill("A different fixture password");
      await button("Reset password").click();
      await page.getByRole("alert").filter({hasText:"The passwords do not match"}).waitFor();
      await audit(`reset-mismatch-${width}`);
    }
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
