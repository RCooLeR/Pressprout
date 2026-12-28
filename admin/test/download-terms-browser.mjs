import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("operators create packages with terms and retain unsaved edits while reviewing version history", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),entryPoints:["styles/desk.scss"],
    plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]});
  const origin = "http://desk.localhost";
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const packageID = id(1);
  const termsPath = `/api/v1/downloads/packages/${packageID}/terms`;
  let created, createdBody, current;
  const history = new Map([[0,{version:0,text:"",acceptances:0}]]);
  const calls = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    await page.route(origin+"/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const method = request.method();
      const json = (payload, status=200) => route.fulfill({json:payload,status});
      if (/^\/admin\/[^.]*$/.test(url.pathname)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname === "/style.css") return route.fulfill({contentType:"text/css",body:styles[0].text});
      if (url.pathname === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (url.pathname === "/api/v1/session") return json({username:"operator",role:"admin",site_id:id(2),user_id:id(3),
        public_origin:"https://public.example",capabilities:["content","seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]});
      if (url.pathname === "/api/v1/media/files" || url.pathname === `/api/v1/media/files/${id(4)}/versions`) return json({items:[{file_id:id(4),version_id:id(5),
        name:"guide.pdf",bytes:1024,detected_type:"application/pdf",editorial:false}]});
      if (url.pathname === "/api/v1/media/packages" && method === "POST") {
        created = request.postDataJSON();
        createdBody = request.postData();
        current = {version:1,text:created.terms,acceptances:7};
        history.set(current.version,current);
        return json({package_id:packageID},201);
      }
      const summary = `"package_id":"${packageID}","label":"guide.pdf","grant_quota":9007199254740997,
          "grants_issued":0,"revoked":false,"download_limit":17,"version_count":1,"transfers":0,"terms_required":true,"password_protected":false`;
      if (url.pathname === "/api/v1/downloads/packages") return route.fulfill({contentType:"application/json", body:`{"items":[{${summary}}]}`});
      if (url.pathname === "/api/v1/downloads/packages/counts") return json({all:1,active:1,expired:0,revoked:0});
      if (url.pathname === `/api/v1/downloads/packages/${packageID}`) return route.fulfill({contentType:"application/json",
        body:`{${summary},"terms_version":1,"password_version":0,"versions":[{"version_id":"${id(5)}","file_id":"${id(4)}","name":"guide.pdf",
          "bytes":1024,"detected_type":"application/pdf","sha256":"${"a".repeat(64)}","uploaded_at":"2026-11-20T10:00:00Z","grants_issued":0,"transfers":0}]}`});
      if (url.pathname === `/api/v1/downloads/packages/${packageID}/statistics/daily`) return json({package_id:packageID,
        from:url.searchParams.get("from"),until:url.searchParams.get("until"),days:[]});
      if (url.pathname === `/api/v1/downloads/packages/${packageID}/statistics`) return json({package_id:packageID,
        from:url.searchParams.get("from"),until:url.searchParams.get("until"),grants_issued:0,get_requests:0,head_requests:0,range_requests:0,
        full_responses:0,partial_responses:0,not_modified:0,failed_responses:0,unfinished_requests:0,bytes_written:0});
      if (url.pathname === termsPath) {
        const version = url.searchParams.get("version");
        if (method === "GET") {
          calls.push(version);
          return json(version === null ? current : history.get(Number(version)));
        }
        const attempted = request.postDataJSON().text;
        calls.push({tag:request.headers()["if-match"],text:attempted});
        if (request.headers()["if-match"] !== `"${current.version}"`) return json({title:"Stale"},412);
        current = {version:current.version+1,text:attempted,acceptances:0};
        history.set(current.version,current);
        return json(current);
      }
      if (url.pathname.endsWith("/texts")) return json({version_id:id(5),locale:url.searchParams.get("locale"),alt:"",caption:"",revision:0});
      return json({items:[],layouts:[]});
    });
    page.setDefaultTimeout(6_000);
    const button = (name, scope=page) => scope.getByRole("button",{name,exact:true});
    await page.goto(origin+"/admin/");
    await openMenuEntry(page, "Media");
    await page.getByRole("link",{name:"guide.pdf",exact:true}).click();
    const details = page.getByRole("dialog",{name:"Attachment details",exact:true});
    await details.getByRole("link",{name:"Download package",exact:true}).click();
    const create = button("Create package");
    const input = page.getByRole("textbox",{name:"Download terms (optional)",exact:true});
    await input.fill("ї".repeat(8192)+"a");
    assert.equal(await create.isDisabled(),true);
    await input.fill("Follow the field guide.\nKeep a copy.");
    const quota = page.getByRole("textbox",{name:"Grant quota",exact:true});
    await quota.fill("9223372036854775808");
    assert.equal(await create.isDisabled(),true);
    await quota.fill("9007199254740997");
    await page.getByRole("textbox",{name:"Download limit per grant",exact:true}).fill("17");
    await page.getByRole("textbox",{name:"Download limit per account",exact:true}).fill("0");
    await create.click();
    await page.getByRole("status").filter({hasText:packageID}).waitFor();
    assert.deepEqual({...created,quota:undefined},{version_id:id(5),label:"guide.pdf",terms:"Follow the field guide.\nKeep a copy.",quota:undefined,download_limit:17});
    assert.match(createdBody,/"quota":9007199254740997[,}]/);

    await page.keyboard.press("Escape");
    await details.waitFor({state:"detached"});
    await openMenuEntry(page, "All downloads");
    // The list shows the exact quota and the per-grant limit among the access chips.
    const row = page.getByRole("row").filter({has:page.getByRole("link",{name:"guide.pdf",exact:true})});
    await row.getByText("0 of 9,007,199,254,740,997 grants",{exact:true}).waitFor();
    await row.getByText("17 per grant",{exact:true}).waitFor();
    await page.setViewportSize({width:360,height:844});
    await page.mouse.move(1,1);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.setViewportSize({width:1280,height:1000});
    await page.getByRole("link",{name:"guide.pdf",exact:true}).click();
    await page.waitForURL(`${origin}/admin/downloads/${packageID}`);
    const editor = page.getByRole("region",{name:/^(Download terms|Умови завантаження)$/});
    const text = editor.getByRole("textbox",{name:/^Download terms$|^Умови завантаження$/});
    assert.equal(await text.inputValue(),created.terms);
    await editor.getByText("Acceptance is required before downloading.",{exact:true}).waitFor();
    await text.fill("My unsaved terms\nSecond paragraph.");
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    assert.equal(await text.inputValue(),"My unsaved terms\nSecond paragraph.");
    current = {version:2,text:"Another operator’s terms.",acceptances:2};
    history.set(2,current);
    await button("Зберегти умови",editor).click();
    await editor.getByRole("alert").filter({hasText:"Ваші правки залишилися"}).waitFor();
    await button("Переглянути останні збережені умови",editor).click();
    await editor.getByText("Another operator’s terms.",{exact:true}).waitFor();
    assert.equal(await text.inputValue(),"My unsaved terms\nSecond paragraph.");
    await button("Залишити мої правки",editor).click();
    await button("Зберегти умови",editor).click();
    await editor.getByRole("status").filter({hasText:"Умови завантаження збережено."}).waitFor();
    await editor.getByText("Історія умов",{exact:true}).click();
    await button("Попередня версія",editor).click();
    await editor.getByText("Another operator’s terms.",{exact:true}).waitFor();
    await button("Попередня версія",editor).click();
    const historic = editor.locator("details");
    await historic.getByText("Версія 1",{exact:true}).waitFor();
    assert.equal(await historic.getByText("Прийняття умов",{exact:true}).locator("xpath=following-sibling::dd").textContent(),"7");
    await text.fill("");
    await button("Зберегти умови",editor).click();
    await editor.getByText("Для завантаження не потрібно приймати умови.",{exact:true}).waitFor();
    assert.deepEqual(calls,[null,{tag:'"1"',text:"My unsaved terms\nSecond paragraph."},null,
      {tag:'"2"',text:"My unsaved terms\nSecond paragraph."},"2","1",{tag:'"3"',text:""}]);
  } finally {await browser.close();}
});
