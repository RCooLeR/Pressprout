import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("site options preserve nested values across locale and version conflicts", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const base = "/api/v1/options";
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const schemaVersion = "9007199254740993";
  const fields = [
    {id:id(1),key:"headline",kind:"text",label:"Journal headline"},
    {id:id(2),key:"serial",kind:"integer",label:"Journal serial"},
    {id:id(3),key:"contacts",kind:"container",label:"Contacts",max_rows:4},
    {id:id(4),key:"display",kind:"text",label:"Contact name",parent_id:id(3)},
  ];
  const originals = [
    {field_id:id(1),value_id:id(5),kind:"text",state:"scalar",ordinal:0,text_value:"Saved heading"},
    {field_id:id(2),value_id:id(6),kind:"integer",state:"scalar",ordinal:1,integer_value:"EXACT_SERIAL"},
    {field_id:id(3),value_id:id(7),row_id:id(8),kind:"container",state:"container",ordinal:2},
    {field_id:id(4),value_id:id(9),parent_value_id:id(7),kind:"text",state:"scalar",ordinal:0,text_value:"Old name"},
  ];
  const journal = {key:"journal",title:"Journal details",version:"EXACT_SCHEMA"};
  const contacts = {key:"support",title:"Support details",version:1};
  let english = {page:{...journal,fields},locale:"en",version:0,values:originals};
  const uk = {page:{...journal,fields},locale:"uk",version:0,values:[]};
  const support = {page:{...contacts,fields:[]},locale:"uk",version:0,values:[]};
  const requests = [];
  let releaseUkrainian;
  const holdUkrainian = new Promise(resolve=>{releaseUkrainian=resolve;});
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(operate) {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    await page.route(origin+"/**",async route=>{
      const request = route.request();
      const {pathname:path,searchParams:query} = new URL(request.url());
      const method = request.method();
      const reply = (value,status=200)=>route.fulfill({status,contentType:"application/json",body:JSON.stringify(value)
        .replaceAll('"EXACT_SCHEMA"',schemaVersion).replaceAll('"EXACT_SERIAL"',"9007199254740995")});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/session") return reply({username:operate?"operator":"editor",role:operate?"admin":"editor",
        site_id:id(10),user_id:id(operate?11:12),public_origin:"https://public.example",capabilities:[...(operate ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : ["content","publish"])]});
      if (!path.startsWith(base)) return reply({items:[]});
      assert.equal(operate,true);
      const body = request.postData();
      const match = request.headers()["if-match"];
      requests.push({path,method,body,match,query:query.toString()});
      if (path === base) return reply(query.get("after") ? {items:[contacts]} : {items:[journal],next:"journal"});
      if (path === base+"/journal/uk") {
        await holdUkrainian;
        await reply(uk).catch(()=>{});
        return;
      }
      if (path === base+"/support/uk") return reply(support);
      assert.equal(path,base+"/journal/en");
      if (method === "GET") return reply(english);
      const stamp = english.page.version === "EXACT_SCHEMA" ? schemaVersion : String(english.page.version);
      if (match !== `"${stamp}.${english.version}"`) return reply({},409);
      assert.deepEqual(Object.keys(JSON.parse(body)),["values"]);
      assert.match(body,/"integer_value":9007199254740995/);
      const values = JSON.parse(body.replace("9007199254740995",'"EXACT_SERIAL"')).values;
      english = {...english,version:english.version+1,values};
      return reply(english);
    });
    await page.goto(origin+"/admin/");
    return page;
  }
  try {
    const notOperator = await open(false);
    await menuEntry(notOperator, "All articles").waitFor();
    assert.equal(await menuEntry(notOperator, "Site options").count(),0);
    const page = await open(true);
    const button = name=>page.getByRole("button",{name,exact:true});
    const field = name=>page.getByLabel(name,{exact:true});
    await openMenuEntry(page, "Site options");
    await button("More options pages").click();
    await button("Open options page Support details").waitFor();
    assert.equal(requests[1].query,"limit=25&after=journal");
    await button("Open options page Journal details").click();
    assert.equal(await field("Journal serial").inputValue(),"9007199254740995");
    await field("Contact name").fill("New contact");
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    assert.equal(await field("Contact name").getAttribute("lang"),"en");
    assert.equal(await field("Contact name").inputValue(),"New contact");
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");

    english = {...english,version:1,values:originals.map(value=>value.field_id===id(4)?{...value,text_value:"Newer remote name"}:value)};
    await button("Save options").click();
    await page.getByRole("alert").filter({hasText:"Your edits are still here."}).waitFor();
    assert.equal(requests.filter(request=>request.method==="PUT").at(-1).match,`"${schemaVersion}.0"`);
    assert.equal(await field("Contact name").inputValue(),"New contact");
    await button("Review latest saved options").click();
    const latest = page.getByRole("region",{name:"Latest saved options",exact:true});
    assert.equal(await latest.getByLabel("Contact name",{exact:true}).inputValue(),"Newer remote name");
    await auditExpandedLayout(page, "Options nested values and conflict review");
    await button("Keep my edits").click();
    await button("Save options").click();
    await page.getByRole("status").filter({hasText:"Options saved."}).waitFor();
    const write = requests.filter(request=>request.method==="PUT").at(-1);
    assert.equal(write.match,`"${schemaVersion}.1"`);
    assert.deepEqual(JSON.parse(write.body).values.find(value=>value.field_id===id(4)),{...originals[3],text_value:"New contact"});

    await field("Journal headline").fill("Unsaved heading");
    english = {...english,page:{...english.page,version:900},values:originals};
    await button("Save options").click();
    await button("Review latest saved options").click();
    await latest.getByText("The page fields changed. Use the saved options to continue with the new fields.",{exact:true}).waitFor();
    assert.equal(await button("Keep my edits").count(),0);
    assert.equal(await page.locator('form').getByLabel("Journal headline",{exact:true}).inputValue(),"Unsaved heading");
    await button("Use saved options").click();
    assert.equal(await field("Journal headline").inputValue(),"Saved heading");

    const readingUkrainian = page.waitForRequest(request=>request.url().endsWith(base+"/journal/uk"));
    await field("Edition locale").fill("UK");
    await button("Load locale").click();
    await readingUkrainian;
    await button("Open options page Support details").click();
    await page.getByRole("region",{name:"Support details",exact:true}).waitFor();
    releaseUkrainian();
    assert.equal(await page.getByText("Options for uk",{exact:true}).count(),1);
    assert.equal(await page.getByRole("region",{name:"Journal details",exact:true}).count(),0);
  } finally {
    releaseUkrainian();
    await browser.close();
  }
});
