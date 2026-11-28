import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import {createServer} from "node:http";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
const admin = {user_id:id(1), username:"admin", role:"admin", version:1};
const editor = {user_id:id(2), username:"edit_name", role:"editor", version:2};
const session = {site_id:id(3), user_id:admin.user_id, username:admin.username, role:admin.role, can_edit:true, can_operate:true};
const changedAt = "2026-11-24T12:00:00Z";

test("operators can page users, review grant history, and resolve concurrent grant edits explicitly",{timeout:60_000},async()=>{
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",jsx:"automatic",write:false});
  const server = createServer((request,response)=>{
    if (request.url === "/bundle.js") {
      response.writeHead(200,{"Content-Type":"application/javascript"}).end(outputFiles[0].text);
      return;
    }
    response.writeHead(200,{"Content-Type":"text/html"}).end('<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>');
  });
  await new Promise((resolve,reject)=>server.once("error",reject).listen(0,"127.0.0.1",resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  let browser, finishWrite;
  try {
    browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(5_000);
    const requests = [];
    const grants = new Map([[admin.user_id,admin],[editor.user_id,editor]]);
    const oldChange = {version:1, actor_id:admin.user_id, changed_at:changedAt,before:{role:"translator",locale:"uk"},after:{role:"editor"}};
    const changes = new Map([[editor.user_id,[{...oldChange,version:2},oldChange]]]);
    let currentSession = {...session,can_operate:false};
    let writeFault = 0;
    let pendingWrite;
    await page.route("**/api/v1/**",async route=>{
      const request = route.request();
      const url = new URL(request.url());
      const query = Object.fromEntries(url.searchParams);
      const {pathname:path} = url;
      const method = request.method();
      requests.push({path,method,query,version:request.headers()["if-match"],body:request.postDataJSON()});
      if (path==="/api/v1/session") return route.fulfill({json:currentSession});
      if (path==="/api/v1/content" || path==="/api/v1/types") return route.fulfill({json:{items:[]}});
      if (path==="/api/v1/users") return route.fulfill({json:query.prefix || query.after ? {items:!query.prefix || editor.username.startsWith(query.prefix) ? [grants.get(editor.user_id)] : []} :
        {items:[grants.get(admin.user_id)],next:admin.username}});
      if (path==="/api/v1/users/roles") return route.fulfill({json:query.after ? {items:[{id:"custom:desk",label:"Desk editor"}]} :
        {items:[{id:"custom:newsletter",label:"Newsletter editor"}],next:"custom:newsletter"}});
      const [,userID,action] = path.match(/^\/api\/v1\/users\/([^/]+)\/(grant|grant-history)$/) ?? [];
      if (action==="grant-history") {
        const entries = changes.get(userID) ?? [];
        const eligible = query.before ? entries.filter(change=>change.version<Number(query.before)) : entries;
        return route.fulfill({json:{items:eligible.slice(0,1),next:eligible.length>1 ? String(eligible[0].version) : undefined}});
      }
      if (action==="grant" && method==="PUT") {
        if (pendingWrite) await pendingWrite;
        if (writeFault) return route.fulfill({status:writeFault,json:{detail:"Grant rejected."}});
        const saved = grants.get(userID);
        if (request.headers()["if-match"]!==`"${saved.version}"`) return route.fulfill({status:412,json:{detail:"Grant changed."}});
        const body = request.postDataJSON();
        const updated = {user_id:userID,username:saved.username,version:saved.version+1,...body};
        const before = {role:saved.role,locale:saved.locale,content_id:saved.content_id};
        changes.set(userID,[{version:updated.version, actor_id:admin.user_id,changed_at:changedAt,before,after:body},...(changes.get(userID) ?? [])]);
        grants.set(userID,updated);
        return route.fulfill({json:updated});
      }
      return route.fulfill({status:404,json:{detail:"Unexpected request."}});
    });

    const button = name=>page.getByRole("button",{name,exact:true});
    const role = page.getByRole("combobox",{name:"Role",exact:true});
    const locale = page.getByLabel("Locale",{exact:true});
    const article = page.getByLabel("Article ID (optional)",{exact:true});
    const save = button("Save grant");
    const writes = ()=>requests.filter(request=>request.method==="PUT");
    const open = async()=>{await openMenuEntry(page, "Users");await page.getByRole("heading",{name:"Users",exact:true}).waitFor();};
    await page.goto(origin);
    await menuEntry(page, "Articles").waitFor();
    assert.equal(await menuEntry(page, "Users").count(),0);
    assert.equal(requests.some(request=>request.path.startsWith("/api/v1/users")),false);

    currentSession = session;
    await page.reload();
    await open();
    await button("Load more users").click();
    await button(`Manage ${editor.username}`).waitFor();
    assert.equal(requests.find(request=>request.query.after===admin.username)?.path,"/api/v1/users");
    const prefix = page.getByLabel("Username prefix",{exact:true});
    await prefix.fill("edit_%");
    const search = page.waitForResponse(response=>new URL(response.url()).searchParams.get("prefix")==="edit_%");
    await button("Search users").click();
    await search;
    await page.getByText("No users found.",{exact:true}).waitFor();
    await prefix.fill("edit_");
    await button("Search users").click();
    await button(`Manage ${editor.username}`).click();
    const heading = page.getByRole("heading",{name:`Grant for ${editor.username}`,exact:true});
    assert.ok(await heading.evaluate(element=>element===document.activeElement));
    await role.selectOption("translator");
    await save.click();
    assert.equal(await locale.evaluate(element=>element.validity.valueMissing),true);
    assert.equal(writes().length,0);
    await locale.fill("uk");
    await article.fill("not-a-uuid");
    await save.click();
    await page.getByRole("alert").filter({hasText:"valid article UUID"}).waitFor();
    assert.equal(writes().length,0);
    await article.fill(id(4));
    await button("Load more roles").click();
    await role.selectOption("custom:desk");
    assert.equal(requests.find(request=>request.query.after==="custom:newsletter")?.path,"/api/v1/users/roles");

    await page.getByText("Grant history",{exact:true}).click();
    await button("Load more grant history").click();
    await page.getByText("From translator · uk · All articles",{exact:true}).last().waitFor();
    await auditExpandedLayout(page, "Users grant and populated history");
    assert.equal(requests.find(request=>request.query.before==="2")?.path,`/api/v1/users/${editor.user_id}/grant-history`);
    grants.set(editor.user_id,{...editor,role:"publisher",version:3});
    await save.click();
    await page.getByRole("alert").filter({hasText:"This grant changed"}).waitFor();
    assert.equal(await save.isDisabled(),true);
    assert.equal(writes().length,1);
    await button("Reload current grant").click();
    await page.getByRole("status").filter({hasText:"Current grant loaded"}).waitFor();
    assert.equal(await role.inputValue(),"publisher");
    assert.equal(await locale.inputValue(),"");
    assert.equal(await article.inputValue(),"");
    assert.equal(writes().length,1);

    await role.selectOption("custom:desk");
    await locale.fill("uk");
    await article.fill(id(4));
    const confirm = page.waitForEvent("dialog");
    const navigate = openMenuEntry(page, "Articles");
    await (await confirm).dismiss();
    await navigate;
    assert.equal(await role.inputValue(),"custom:desk");
    pendingWrite = new Promise(resolve=>{finishWrite=resolve;});
    const submitted = page.waitForRequest(request=>request.method()==="PUT");
    await save.click();
    await submitted;
    await openMenuEntry(page, "Articles");
    await page.getByRole("heading",{name:`Grant for ${editor.username}`,exact:true}).waitFor();
    assert.equal(await save.isDisabled(),true);
    finishWrite();
    await page.getByRole("status").filter({hasText:"Grant saved."}).waitFor();
    await page.getByText(`To custom:desk · uk · ${id(4)}`,{exact:true}).waitFor();
    assert.equal(writes().at(-1).version,'"3"');
    assert.deepEqual(writes().at(-1).body,{role:"custom:desk",locale:"uk",content_id:id(4)});

    await page.getByLabel("Username prefix",{exact:true}).fill("");
    await button("Search users").click();
    await button("Manage admin").click();
    await role.selectOption("editor");
    writeFault = 409;
    await save.click();
    await page.getByRole("alert").filter({hasText:"must keep a site-wide operator"}).waitFor();
    assert.equal(await role.inputValue(),"editor");
    writeFault = 0;
    await save.click();
    await page.getByRole("alert").filter({hasText:"Your grant was saved. Sign in again"}).waitFor();
    await page.getByRole("heading",{name:"Publishing desk",exact:true}).waitFor();
    await page.getByLabel("Username",{exact:true}).waitFor();
    assert.equal(await menuEntry(page, "Users").count(),0);

    await page.reload();
    await open();
    await button("Load more users").click();
    await button(`Manage ${editor.username}`).click();
    assert.equal(await role.inputValue(),"custom:desk");
    await role.selectOption("publisher");
    writeFault = 403;
    await save.click();
    await page.getByRole("alert").filter({hasText:"Your access to manage users changed."}).waitFor();
    assert.equal(writes().length,5);
  } finally {
    finishWrite?.();
    await browser?.close();
    server.closeAllConnections();
    await new Promise(resolve=>server.close(resolve));
  }
});
