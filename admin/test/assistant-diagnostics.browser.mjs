import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {menuEntry, openMenuEntry} from "./desk-menu.mjs";

test("operators can read redacted provider and module timings in both Desk languages", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const id = "00000000-0000-4000-8000-000000000042";
  const sample = {id,started_at:"2026-11-26T11:00:00Z",duration_us:5280,method:"POST",outcome:"provider_error",
    cache:"",assistant_operation:"suggest"};
  const moduleID = "00000000-0000-4000-8000-000000000043";
  const moduleSample = {id:moduleID,started_at:sample.started_at,duration_us:4000000,method:"POST",outcome:"timeout",cache:"",
    module_hook:{module:"library.resource-tools",hook:"library.resource-tools.reading-time",
      kind:"action",outcome:"timeout",duration_us:3000000}};
  const outbound = [
    {operation:"ollama_model_inspection",method:"POST",status:200,outcome:"ok",duration_us:420},
    {operation:"ollama_inference",method:"POST",outcome:"transport_error",duration_us:4500},
  ];
  let details = 0, summaries = 0, expire = false;
  let logs = [];
  let caching = true, purges = 0;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(operate, debug = false) {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    await page.route(origin+"/**",async route=>{
      const url = new URL(route.request().url());
      const reply = body => route.fulfill({contentType:"application/json",body:JSON.stringify(body)});
      switch (url.pathname) {
      case "/admin/tools/diagnostics":
      case "/admin/":
        return route.fulfill({contentType:"text/html",body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      case "/bundle.js":
        return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      case "/api/v1/session":
        return reply({username:operate?"operator":"editor",role:operate?"admin":"editor",site_id:id,user_id:id,
          public_origin:"https://public.example",capabilities:[...(operate ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : debug ? ["debug_bar"] : ["content","publish"])]});
      case "/api/v1/cache/stats":
        return reply({enabled:caching,entries:0,max_entries:caching ? 100 : 0,bytes:0,max_bytes:caching ? 102400 : 0,
          hits:0,misses:0,coalesced:0,bypasses:0,evictions:0});
      case "/api/v1/cache/purge":
        assert.ok(operate);
        assert.equal(route.request().method(),"POST");
        purges++;
        return reply({cleared:0});
      case "/api/v1/diagnostics/logs":
        if (route.request().method() === "DELETE") logs = [];
        return reply({items:logs.filter(row => ["all", row.level].includes(url.searchParams.get("level")))});
      case "/api/v1/diagnostics":
        assert.ok(operate || debug);
        assert.equal(url.searchParams.get("view"),"summary");
        summaries++;
        return reply({enabled:operate,items:expire ? [moduleSample] : [sample,moduleSample]});
      case "/api/v1/diagnostics/"+id:
        assert.ok(operate || debug);
        details++;
        return reply({...sample,publication_event_id:id,route_fingerprint:"redacted",sql_calls:0,block_render_calls:0,outbound_http:outbound});
      case "/api/v1/diagnostics/"+moduleID:
        assert.ok(operate || debug);
        details++;
        return reply({...moduleSample,route_fingerprint:"redacted",sql_calls:0,block_render_calls:0});
      default:
        return reply({items:[]});
      }
    });
    await page.goto(origin+"/admin/"+(debug ? "tools/diagnostics?publication_event="+id+"#diag-events" : ""));
    return page;
  }
  try {
    const editor = await open(false);
    await menuEntry(editor, "Articles").waitFor();
    assert.equal(await menuEntry(editor, "Diagnostics").count(),0);
    const operator = await open(true);
    await openMenuEntry(operator, "Diagnostics");
    const trace = operator.locator(`details[data-trace-id="${id}"] > summary`);
    await trace.waitFor();
    assert.equal(details,0);
    assert.match(await trace.innerText(),/Text suggestions.*Provider error/);
    await trace.click();
    const table = operator.getByRole("table",{name:"Provider HTTP requests",exact:true});
    await table.waitFor();
    assert.match(await table.innerText(),/Ollama model inspection\s+POST\s+200\s+Completed\s+420 µs/);
    assert.match(await table.innerText(),/Ollama inference\s+POST\s+No HTTP response\s+Connection or read failure\s+4.50 ms/);
    const moduleTrace = operator.locator(`details[data-trace-id="${moduleID}"] > summary`);
    assert.match(await moduleTrace.innerText(),/Module action.*Timed out/);
    await moduleTrace.click();
    const moduleTable = operator.getByRole("table",{name:"Module hook",exact:true});
    await moduleTable.waitFor();
    assert.match(await moduleTable.innerText(),/library\.resource-tools\s+library\.resource-tools\.reading-time\s+Timed out\s+3000.00 ms/);
    await operator.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await operator.getByRole("table",{name:"HTTP-запити до постачальника",exact:true}).waitFor();
    assert.match(await trace.innerText(),/Пропозиції щодо тексту.*Помилка постачальника/);
    await operator.getByRole("table",{name:"Обробник модуля",exact:true}).waitFor();
    assert.match(await moduleTrace.innerText(),/Дія модуля.*Вичерпано час очікування/);
    assert.equal(details,2);
    await operator.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    const live = operator.getByLabel("Live auto-refresh");
    await live.check();
    await trace.focus();
    const start = summaries;
    for (let i = 0; i < 2; i++) {
      await operator.waitForResponse(response => response.url().includes("/diagnostics?view=summary"), {timeout:8000});
      await table.waitFor();
      assert.ok(await trace.evaluate(node => node.matches(":focus")));
    }
    assert.ok(summaries >= start + 2);
    assert.equal(details,2);
    expire = true;
    await trace.waitFor({state:"detached", timeout:8000});
    await live.uncheck();
    expire = false;
    await operator.getByRole("button",{name:"Refresh",exact:true}).click();
    await trace.click();
    const reader = await open(false, true);
    await reader.locator('details[data-trace-id="'+id+'"] > summary').click();
    for (const page of [reader, operator]) {
      const expected = page === operator ? 1 : 0;
      await page.getByRole("table",{name:"Provider HTTP requests",exact:true}).waitFor();
      assert.equal(await page.locator('a[href*="publication_event="]').count(),expected);
      assert.equal(await page.getByText("Publication events",{exact:true}).count(),expected);
      await page.getByText("Errors & Warnings",{exact:true}).click();
      await page.getByText("No warnings or errors recorded on this instance.").waitFor();
      const clear = page.getByText("Clear all instance logs",{exact:true});
      assert.equal(await clear.count(),expected);
      if (expected) {
        logs = ["warn","error"].map(level => ({level,id:level,time:sample.started_at,message:"Recorded "+level}));
        await page.getByLabel("Log level").selectOption("warn");
        await page.getByText("Recorded warn").waitFor();
        assert.equal(await page.getByText("Recorded error").count(),0);
        page.once("dialog",dialog => dialog.dismiss());
        await clear.click();
        assert.equal(logs.length,2);
        page.once("dialog",dialog => dialog.accept());
        await clear.click();
        await page.getByText("No warnings or errors recorded on this instance.").waitFor();
        assert.equal(logs.length,0);
      }
      await page.getByText("Cache",{exact:true}).click();
      await page.getByText("Hit ratio",{exact:true}).waitFor();
      await page.getByText("0 / 100 (").waitFor();
      assert.equal(await page.getByText("Purge site cache",{exact:true}).count(),expected);
    }
    caching = false;
    await operator.getByRole("button",{name:"Refresh",exact:true}).click();
    await operator.getByText("HTML caching is disabled on this instance.").waitFor();
    assert.equal(await operator.getByText("Hit ratio",{exact:true}).count(),0);
    await operator.getByRole("button",{name:"Purge site cache"}).click();
    await operator.getByText("Site cache purged.").waitFor();
    assert.equal(purges,1);
  } finally {
    await browser.close();
  }
});
