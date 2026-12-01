import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
const root = fileURLToPath(new URL("../", import.meta.url));
const { outputFiles } = await build({
  absWorkingDir: root,
  stdin: {
    contents: `
import {useState} from 'react';import {createRoot} from 'react-dom/client';import {QuoteInspector} from './examples/commerce-quotes';import {commerceManifest,quoteViewID} from './examples/commerce-manifest.mjs';
const id=n=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0');
const quote={format:'commerce.catalog.quote',version:1,id:id(3),created_at:'2026-12-01T12:00:00Z',expires_at:'2026-12-01T12:15:00Z',currency:'UAH',exponent:2,total_amount_minor:'18014398509481986',lines:[{product_id:id(1),variant_id:id(2),quantity:2,sku:'APPROVED',kind:'physical',unit_amount_minor:'9007199254740993',line_amount_minor:'18014398509481986',offer_revision:'1',source_aggregate_version:'1'}]};
const owner={ID:'commerce.catalog',Version:'0.3.0',Digest:'a'.repeat(64)};const backend={api:'pressprout.admin',version:1,modules:[{package:owner,aggregates:['commerce.catalog.products','commerce.catalog.quotes'],commands:[{id:'commerce.catalog.create-quote',aggregate:'commerce.catalog.quotes'}]}]};const copy=commerceManifest(backend).extensions[0].views.find(view=>view.id===quoteViewID).messages;
window.quoteWrites=0;window.quoteDirty=0;function Harness(){const[value,setValue]=useState({recordID:id(3),requestID:id(4),pending:true,lines:[{product_id:id(1),variant_id:id(2),quantity:'2'}]});const locale=window.quoteLocale??'en';return <QuoteInspector owner={owner} viewId={quoteViewID} rest='' deskLocale={locale} direction={locale==='ar'?'rtl':'ltr'} access={{read:true,write:false}} readOnly busy={false} setBusy={()=>{}} navigate={()=>{}} t={key=>copy[key]?.[locale]??copy[key]?.en??key} draft={{value,dirty:false,replace:(v,o)=>{if(o?.dirty!==false)window.quoteDirty++;setValue(v)},clear:()=>{}}} client={{list:async()=>({items:[]}),run:async()=>{window.quoteWrites++;throw Error('Read-only command called')},read:async()=>({recordId:id(3),version:'1',privateData:quote,publicData:{}})}}/>};createRoot(document.getElementById('root')).render(<Harness/>);
`,
    resolveDir: root,
    loader: "tsx",
  },
  plugins: [{
    name: "public-sdk-new-id",
    setup(api) {
      api.onResolve({ filter: /^pressprout-admin\/sdk$/ }, () => ({ path: "sdk-id", namespace: "quote-test" }));
      api.onLoad(
        { filter: /.*/, namespace: "quote-test" },
        () => ({ contents: "export const newID=()=>crypto.randomUUID();", loader: "js" }),
      );
    },
  }],
  bundle: true,
  platform: "browser",
  format: "esm",
  write: false,
  jsx: "automatic",
});
test("read-only quote view blocks retries and programmatic submit while retaining exact readable snapshots", async (t) => {
  const browser = await chromium.launch({ channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route(
    "http://quote-view.localhost/**",
    (route) =>
      new URL(route.request().url()).pathname === "/bundle.js"
        ? route.fulfill({ contentType: "text/javascript", body: outputFiles[0].text })
        : route.fulfill({
          contentType: "text/html",
          body: '<!doctype html><div id="root"></div><script type="module" src="/bundle.js"></script>',
        }),
  );
  await page.goto("http://quote-view.localhost/");
  await page.getByRole("button", { name: "New quote", exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "Retry same quote request", exact: true }).isDisabled(), true);
  assert.equal(await page.getByRole("button", { name: "New quote", exact: true }).isDisabled(), true);
  await page.locator("form").evaluate((form) =>
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }))
  );
  assert.equal(await page.evaluate(() => window.quoteWrites), 0);
  assert.equal(await page.evaluate(() => window.quoteDirty), 0);
  await page.getByRole("button", { name: "Load quote", exact: true }).click();
  await page.getByLabel("Quote total", { exact: true }).filter({ hasText: "180143985094819.86 UAH" }).waitFor();
  assert.equal(await page.getByLabel("Quote total in minor units", { exact: true }).textContent(), "18014398509481986");
  assert.equal(await page.evaluate(() => window.quoteWrites), 0);
  assert.equal(await page.evaluate(() => window.quoteDirty), 0);
  assert.deepEqual(errors, []);
});
