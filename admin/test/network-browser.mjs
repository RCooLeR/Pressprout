import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

const firstID = "019b0000-0000-7000-8000-000000000001";
const secondID = "019b0000-0000-7000-8000-000000000002";
const hostID = "019b0000-0000-7000-8000-000000000003";
const provisionID = "019b0000-0000-7000-8000-000000000004";
const provisionHostID = "019b0000-0000-7000-8000-000000000005";
const routePath = "/api/v1/network/sites";
const provisionPath = "/api/v1/network/provisions";

test("Network is independent of site permissions and preserves stale edits", {timeout:60_000}, async () => {
  const {outputFiles} = await build({stdin:{
    contents:`import {createRoot} from 'react-dom/client';
      import {DeskLanguageProvider} from './src/desk-language';
      import {Workspace} from './src/workspace';
      const session = {username:'reader', role:'editor', public_origin:'https://example.test',
        capabilities:[],   
        can_manage_network:new URLSearchParams(location.search).get('network')==='yes'};
      createRoot(document.getElementById('fixture')).render(<DeskLanguageProvider>
        <Workspace session={session} close={()=>{}}/>
      </DeskLanguageProvider>);`,
    loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url)),
  },bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const writes = [], reads = [];
  const reservations = [];
  const second = {site_id:secondID,host_id:hostID,display_name:"Second site",public_origin:"javascript:alert(1)",
    desk_origin:"https://second-desk.example",version:1};
  let first, provision, revoked = false;
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    await page.route(origin+"/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.pathname === "/") return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="fixture"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (url.pathname === "/api/v1/session/authenticator") return route.fulfill({json:{available:false,enabled:false}});
      // An account without site permissions starts at its own profile.
      if (url.pathname === "/api/v1/session/notifications") return route.fulfill({json:{available:false,version:0,recovery_address:false,notifications:[]}});
      if (url.pathname.startsWith("/api/v1/session/")) return route.fulfill({json:{items:[]}});
      if (url.pathname === "/api/v1/types" || url.pathname === "/api/v1/content" || url.pathname === "/api/v1/content/filters") return route.fulfill({json:{items:[]}});
      if (url.pathname === provisionPath && request.method() === "POST") {
        const {key,...details} = request.postDataJSON();
        reservations.push(request.postDataJSON());
        if (key === "existing") return route.fulfill({status:409,json:{}});
        provision = {...details,site_id:provisionID,host_id:provisionHostID,provision_key:key,provision_state:"pending",can_cancel:true,version:1};
        return route.fulfill({json:provision});
      }
      assert.ok(url.pathname.startsWith(routePath),url.pathname);
      if (request.method() === "GET") {
        assert.equal(url.searchParams.get("limit"),"25");
        const after = url.searchParams.get("after");
        reads.push(after);
        return route.fulfill({json:after ? {items:[second,...(provision ? [provision] : [])]} :
          first ? {items:[first,...(provision ? [provision] : [])],next:firstID} : {items:[]}});
      }
      if (revoked) return route.fulfill({status:403,json:{detail:"private backend text"}});
      if (url.pathname === routePath+"/"+provisionID+"/activate") {
        assert.equal(request.headers()["if-match"],'"2"');
        provision = {...provision,provision_state:"ready",version:3};
        return route.fulfill({json:provision});
      }
      if (request.method() === "DELETE") {
        if (provision.provision_state === "pending" && !provision.can_cancel) return route.fulfill({status:409,json:{} });
        assert.equal(url.pathname,routePath+"/"+provisionID);
        assert.equal(request.headers()["if-match"],`"${provision.version}"`);
        assert.deepEqual(request.postDataJSON(),{host_id:provisionHostID});
        provision = undefined;
        return route.fulfill({status:204});
      }
      const body = request.postDataJSON();
      const tag = request.headers()["if-match"];
      writes.push({body,tag,method:request.method()});
      if (request.method() === "POST") {
        assert.equal(url.pathname,routePath);
        first = {...body,version:1};
        return route.fulfill({json:first});
      }
      assert.equal(url.pathname,routePath+"/"+firstID);
      assert.equal(body.site_id,undefined);
      if (tag !== `"${first.version}"`) return route.fulfill({status:409,json:{}});
      first = {...first,...body,version:first.version+1};
      return route.fulfill({json:first});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const field = name => page.getByLabel(name,{exact:true});
    await page.goto(origin);
    await menuEntry(page, "Profile").waitFor();
    assert.equal(await menuEntry(page, "All articles").count(),0);
    assert.equal(await menuEntry(page, "Network").count(),0);
    assert.equal(reads.length,0);
    await page.goto(origin+"?network=yes");
    await openMenuEntry(page, "Network");
    await page.getByRole("heading",{name:"Network sites"}).waitFor();
    await page.getByText("No sites are registered in this directory.").waitFor();
    await button("Register site").click();
    assert.equal(await field("Site ID").evaluate(element => element === document.activeElement),true);
    await field("Site ID").fill(firstID);
    await field("Host ID").fill(hostID);
    await field("Display name").fill("First site");
    await field("Public origin").fill("http://outside.example");
    await field("Desk origin").fill("http://127.0.0.1:8181");
    assert.equal(await button("Save directory entry").isDisabled(),true);
    await field("Public origin").fill("https://first.example");
    await field("Desk origin").fill("https://first.example:8443");
    assert.equal(await button("Save directory entry").isDisabled(),true);
    await field("Desk origin").fill("https://first.example");
    await button("Save directory entry").click();
    await page.getByText("Directory entry saved.").waitFor();
    assert.equal(await field("Site ID").getAttribute("readonly"),"");
    assert.equal(await field("Host ID").getAttribute("readonly"),"");
    assert.equal(await page.getByRole("link",{name:/Open public site/}).getAttribute("href"),"https://first.example");
    assert.equal(await page.getByRole("link",{name:/Open desk/}).getAttribute("href"),"https://first.example/admin/");
    first = {...first,version:2,display_name:"Saved elsewhere"};
    await field("Display name").fill("Keep my local title");
    await button("Save directory entry").click();
    await page.getByText("This site changed elsewhere. Your edits are still here.").waitFor();
    await button("Reload saved details").click();
    await page.getByRole("heading",{name:"Latest saved details"}).waitFor();
    assert.equal(await field("Display name").inputValue(),"Keep my local title");
    await auditExpandedLayout(page, "Network directory edit and conflict");
    await button("Keep my edits").click();
    await button("Save directory entry").click();
    await page.getByText("Directory entry saved.").waitFor();
    assert.deepEqual(writes.map(({tag,method})=>[tag,method]),[[undefined,"POST"],['"1"',"PUT"],['"2"',"PUT"]]);
    await auditExpandedLayout(page, "Network populated directory");
    await button("Cancel").click();
    // Refresh the view to consume the page cursor supplied by the directory.
    await openMenuEntry(page, "Profile");
    await openMenuEntry(page, "Network");
    await button("Show more sites").click();
    const secondRow = page.getByRole("listitem").filter({hasText:"Second site"});
    await secondRow.waitFor();
    assert.equal(await secondRow.getByRole("link",{name:/Open public site/}).count(),0);
    assert.equal(await secondRow.getByRole("link",{name:/Open desk/}).getAttribute("href"),"https://second-desk.example/admin/");
    assert.ok(reads.includes(firstID));
    await button("Reserve a new site").click();
    assert.equal(await field("Site ID").count(),0);
    assert.equal(await field("Host ID").count(),0);
    await field("Display name").fill("Third publication");
    await field("Public origin").fill("https://third.example");
    await field("Desk origin").fill("https://desk.third.example");
    await field("Provision key").fill("Third Publication");
    const reserve = button("Save site reservation");
    assert.equal(await reserve.isDisabled(),true);
    await field("Provision key").fill("existing");
    await reserve.click();
    await page.getByRole("alert").filter({hasText:"This key or address is already in use."}).waitFor();
    assert.equal(await field("Display name").inputValue(),"Third publication");
    await field("Provision key").fill("third-publication");
    await reserve.click();
    await page.getByRole("status").filter({hasText:"Site reservation saved."}).waitFor();
    assert.deepEqual(reservations.at(-1),{
      key:"third-publication",display_name:"Third publication",public_origin:"https://third.example",desk_origin:"https://desk.third.example",
    });
    const third = page.getByRole("listitem").filter({hasText:"Third publication"});
    await third.getByText("Pending provisioning",{exact:false}).waitFor();
    await third.getByText("pressprout network provision --key third-publication",{exact:true}).waitFor();
    assert.equal(await third.getByRole("link").count(),0);
    assert.equal(await third.getByRole("button",{name:"Edit Third publication",exact:true}).isDisabled(),true);
    const reserved = provision;
    page.once("dialog",dialog => dialog.accept());
    await button("Cancel reservation for Third publication").click();
    await third.waitFor({state:"detached"});
    provision = {...reserved};
    await button("Refresh sites").click();
    await third.waitFor();
    provision.can_cancel = false;
    page.once("dialog",dialog => dialog.accept());
    await button("Cancel reservation for Third publication").click();
    await third.getByText(/Resume provisioning/).waitFor();
    assert.equal(await button("Cancel reservation for Third publication").count(),0);
    provision = {...reserved,provision_state:"installed",can_cancel:false,version:2};
    await button("Refresh sites").click();
    await third.getByText(/Installed, awaiting routing/).waitFor();
    assert.equal(await third.getByRole("link").count(),0);
    page.once("dialog",dialog => dialog.accept());
    await button("Activate Third publication").click();
    await third.getByText("Ready",{exact:false}).waitFor();
    assert.equal(await third.getByRole("link",{name:/Open public site/}).getAttribute("href"),"https://third.example");
    await third.getByRole("button",{name:"Edit Third publication",exact:true}).click();
    assert.equal(await field("Site ID").inputValue(),provisionID);
    assert.equal(await field("Host ID").getAttribute("readonly"),"");
    await button("Cancel").click();
    page.once("dialog",dialog => dialog.accept());
    await button("Unregister Third publication").click();
    await third.waitFor({state:"detached"});
    await page.getByRole("combobox",{name:"Interface language"}).selectOption("uk");
    await page.getByRole("heading",{name:"Сайти мережі"}).waitFor();
    assert.equal(await button("Зарезервувати новий сайт").isVisible(),true);
    await button("Редагувати «Keep my local title»").click();
    await field("Відображувана назва").fill("Нова назва");
    revoked = true;
    await button("Зберегти запис каталогу").click();
    await page.getByRole("alert").filter({hasText:"Ви більше не маєте доступу до мережі."}).waitFor();
    assert.equal(await page.getByText("private backend text").count(),0);
    assert.equal(await field("Відображувана назва").count(),0);
  } finally {
    await browser.close();
  }
});
