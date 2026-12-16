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
import {useState} from 'react';import {createRoot} from 'react-dom/client';import {preparedOrderFixture} from './test/commerce-orders-fixture.mjs';
import {OrderInspector,QuoteInspector} from './examples/commerce-quotes';import {commerceManifest,quoteViewID,orderViewID} from './examples/commerce-manifest.mjs';
import {commerceDeskOptions} from './examples/commerce-desk';
import {viewID as productViewID} from './examples/commerce-manifest.mjs';
const id=n=>'10000000-0000-4000-8000-'+String(n).padStart(12,'0');
const quote={format:'commerce.catalog.quote',version:1,id:id(3),created_at:'2026-12-01T12:00:00Z',expires_at:'2026-12-01T12:15:00Z',currency:'UAH',exponent:2,total_amount_minor:'18014398509481986',lines:[{product_id:id(1),variant_id:id(2),quantity:2,sku:'APPROVED',kind:'physical',unit_amount_minor:'9007199254740993',line_amount_minor:'18014398509481986',offer_revision:'1',source_aggregate_version:'1'}]};
const owner={ID:'commerce.catalog',Version:'0.3.0',Digest:'a'.repeat(64)};const backend={api:'pressprout.admin',version:1,modules:[{package:owner,aggregates:['commerce.catalog.products','commerce.catalog.quotes'],commands:[{id:'commerce.catalog.create-quote',aggregate:'commerce.catalog.quotes'}]}]};const copy=commerceManifest(backend).extensions[0].views.find(view=>view.id===quoteViewID).messages;
window.quoteWrites=0;window.quoteDirty=0;function Harness(){const[value,setValue]=useState({recordID:id(3),requestID:id(4),pending:true,lines:[{product_id:id(1),variant_id:id(2),quantity:'2'}]});const locale=window.quoteLocale??'en';return <QuoteInspector owner={owner} viewId={quoteViewID} rest='' deskLocale={locale} direction={locale==='ar'?'rtl':'ltr'} access={{read:true,write:false}} readOnly busy={false} setBusy={()=>{}} navigate={()=>{}} t={key=>copy[key]?.[locale]??copy[key]?.en??key} draft={{value,dirty:false,replace:(v,o)=>{if(o?.dirty!==false)window.quoteDirty++;setValue(v)},clear:()=>{}}} client={{list:async()=>({items:[]}),run:async()=>{window.quoteWrites++;throw Error('Read-only command called')},read:async()=>({recordId:id(3),version:'1',privateData:quote,publicData:{}})}}/>};function Writable() {
  const order = window.mode === "order";
  const Inspector = order ? OrderInspector : QuoteInspector;
  const viewID = order ? orderViewID : quoteViewID;
  const aggregate = "commerce.catalog.orders";
  const module = backend.modules[0];
  const manifest = commerceManifest({modules:[{package:owner, aggregates:[...module.aggregates,aggregate],
    commands:[...module.commands,{id:"commerce.catalog.create-order",aggregate}]}]});
  const messages = manifest.extensions[0].views.find(view => view.id === viewID).messages;
  const [value,setValue] = useState(null);
  const client = {
    list: async (_, {after}) => {
      if (_==="commerce.catalog.quotes") return {items:[{recordId:id(3)}]};
      if (window.failBrowse) throw Error("Browse failed");
      const n = Number(after ?? 1);
      const product = {id:id(n), kind:"physical", currency:n===2?"EUR":"USD", exponent:n===3?0:2,
        variants:[{id:id(n+10),sku:"ITEM-"+n,sale_amount_minor:"1"}]};
      return {items:[{recordId:id(n),publicData:{format:"commerce.catalog.offer",version:1,
        product_id:id(n),state:"published",offer_revision:"1",source_aggregate_version:"1",product}}],
        nextCursor:n<4?String(n+1):undefined};
    },
    run: async (_, request) => {
      window.writes.push(request);
      if (window.reject) throw {code:"rejected"};
      if (window.writes.length === 2) throw Error("Lost response");
      return {recordId:request.recordId};
    },
    read: async (_,recordId) => {
      if (_ === "commerce.catalog.products") {
        if (recordId===id(4) || recordId===id(303)) return {publicData:{state:"withdrawn"}};
        const product = {id:recordId,kind:"physical",currency:"USD",exponent:2,
          variants:[{id:recordId===id(1)?id(11):id(302),sku:"CURRENT",sale_amount_minor:"515"}]};
        return {publicData:{format:"commerce.catalog.offer",version:1,product_id:recordId,state:"published",
          offer_revision:"2",source_aggregate_version:"3",product}};
      }
      if (window.failLoad) throw Error("Read failed");
      if (window.mode==="convert") {
        const data=structuredClone(quote);
        data.lines[0].variant_id=id(11);
        data.lines.push({...data.lines[0],product_id:id(4),variant_id:id(14),sku:"OLD"});
        data.total_amount_minor=String(BigInt(data.total_amount_minor)*2n);
        return {recordId,version:"1",privateData:data};
      }
      if (window.copiedOrder) {
        const data = preparedOrderFixture();
        const price=data.pricing_snapshots[0];
        price.lines.push({...price.lines[0],product_id:id(303),variant_id:id(304),sku:"MISSING"});
        price.subtotal_amount_minor=String(BigInt(price.subtotal_amount_minor)*2n);
        return {recordId,version:"1",privateData:{...data,id:recordId}};
      }
      window.reads.push(recordId);
      return {recordId,version:"1",privateData:{...(order?preparedOrderFixture():quote),id:recordId}};
    },
  };
  return <Inspector canOrder t={key=>messages[key].en} draft={{value,replace:setValue}} client={client}
    busy={false} setBusy={()=>{}} readOnly={false}/>;
}
function Product() {
  const Inspector = commerceDeskOptions(backend).views[productViewID];
  const messages = commerceManifest(backend).extensions[0].views.find(view => view.id === productViewID).messages;
  const [value, update] = useState(null);
  const [dirty, changed] = useState(false);
  const client = {run: async (operation, request) => {
    window.writes.push(request);
    if (window.writes.length === 1) throw {code:"rejected"};
    if (window.writes.length === 2) throw Error("Receipt lost");
    if (window.writes.length === 4) throw {code:"public-view-too-large"};
    return {version:String(window.writes.length - 2)};
  }};
  return <Inspector t={key=>messages[key].en} draft={{value,dirty,replace:(v,options)=>{update(v);changed(options?.dirty!==false)}}}
    client={client} setBusy={()=>{}} readOnly={false}/>;
}
window.writes=[];window.reads=[];
createRoot(document.getElementById('root')).render(window.mode==="product"?<Product/>:window.mode?<Writable/>:<Harness/>);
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
        () => ({ contents: "export const newID=()=>crypto.randomUUID();export const AdminWidget=()=>null; export const mountDesk=()=>{};", loader: "js" }),
      );
    },
  }],
  bundle: true,
  platform: "browser",
  format: "esm",
  write: false,
  jsx: "automatic",
});
async function openInspector(t, mode) {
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
  if (mode) await page.addInitScript((value) => window.mode = value, mode);
  await page.goto("http://quote-view.localhost/");
  return { page, errors };
}
test("read-only quote view blocks retries and programmatic submit while retaining exact readable snapshots", async (t) => {
  const { page, errors } = await openInspector(t);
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

for (const mode of ["order", "quote"]) {
  test(mode + " rejects incompatible offers across pages and recovers a second write by UUID", async (t) => {
    const { page, errors } = await openInspector(t, mode);
    page.setDefaultTimeout(5000);
    const order = mode === "order";
    const button = (name) => page.getByRole("button", { name, exact: true });
    const add = button(order ? "Add order line" : "Add quoted line");
    const create = button(order ? "Prepare order" : "Create immutable quote");
    await button("Browse approved offers").click();
    await add.click();
    for (const units of ["EUR · Exponent 2", "USD · Exponent 0"]) {
      await button("Next offer page").click();
      await page.getByText(/All lines must use the same currency/).waitFor();
      assert.ok((await page.locator("select").first().textContent()).includes(units));
      assert.ok(await add.isDisabled());
    }
    await button("Next offer page").click();
    await add.click();
    for (const sku of ["ITEM-1", "ITEM-4"]) {
      const input = page.getByRole("textbox", {name:new RegExp(sku)});
      await input.focus();
      assert.equal(await input.evaluate(item => item === document.activeElement), true);
    }
    await create.click();
    await page.locator("table").waitFor();
    if (!order) await page.getByText("APPROVED", {exact:true}).waitFor();
    const id = (n) => "10000000-0000-4000-8000-" + String(n).padStart(12, "0");
    assert.deepEqual(await page.evaluate(() => window.writes[0].payload), {
      lines: [1, 4].map((n) => ({ product_id: id(n), variant_id: id(n + 10), quantity: 1 })),
    });
    await button(order ? "New prepared order" : "New quote").click();
    await add.click();
    await create.click();
    await page.getByRole("alert").waitFor();
    assert.ok(await add.isDisabled());
    await button(order ? "Load prepared order" : "Load quote").click();
    await page.locator("table").waitFor();
    const { writes, reads } = await page.evaluate(() => ({ writes: window.writes, reads: window.reads }));
    assert.equal(writes.length, 2);
    assert.notEqual(writes[0].recordId, writes[1].recordId);
    assert.deepEqual(reads, writes.map((request) => request.recordId));
    assert.deepEqual(errors, []);
  });
}

test("catalog keeps the first draft through duplicate SKU, rejection, lost receipt and publication limit", async t => {
  const {page, errors} = await openInspector(t, "product");
  page.setDefaultTimeout(6000);
  const click = name => page.getByRole("button", {name, exact:true}).click();
  await click("New product");
  await page.getByLabel("Product kind").selectOption("physical");
  await click("Add variant");
  const sku = page.getByLabel("SKU", {exact:true});
  await sku.first().fill("ONE");
  await sku.last().fill("ONE");
  await click("Save product draft");
  assert.equal(await sku.last().evaluate(input => input === document.activeElement), true);
  assert.equal(await page.evaluate(() => window.writes.length), 0);
  await sku.last().fill("TWO");
  await click("Save product draft");
  await page.getByText("Request rejected.", {exact:false}).waitFor();
  await sku.last().fill("TWO-B");
  await click("Save product draft");
  assert.equal(await sku.first().isDisabled(), true);
  await click("Retry the same request");
  const writes = await page.evaluate(() => window.writes);
  assert.deepEqual(writes[1], writes[2]);
  assert.equal(writes[0].recordId, writes[1].recordId);
  await click("Publish offer");
  await page.getByText("Shorten SKUs", {exact:false}).waitFor();
  await sku.last().fill("T");
  await click("Save product draft");
  await click("Publish offer");
  await page.getByText("Published offer · Offer revision", {exact:false}).waitFor();
  assert.deepEqual(errors, []);
});

test("order correction, read failures, replay after lost response and current-price copy", async t => {
  const {page, errors} = await openInspector(t, "order");
  page.setDefaultTimeout(6000);
  const button = name => page.getByRole("button", {name, exact:true});
  const click = name => button(name).click();
  const load = "Load prepared order";
  await page.evaluate(() => {window.failBrowse=true; window.failLoad=true;});
  await click("Browse approved offers");
  await page.getByText(/Could not browse offers/).waitFor();
  await click(load);
  await page.getByText(/Could not load the saved record/).waitFor();
  assert.equal(await page.getByText(/unconfirmed/i).count(), 0);
  await page.evaluate(() => {window.failBrowse=false; window.reject=true;});
  await click("Browse approved offers");
  await click("Add order line");
  for (let index=0; index<3; index++) await click("Next offer page");
  await click("Add order line");
  await click("Prepare order");
  await page.getByText(/Offer unavailable/).waitFor();
  await button("Remove order line").last().click();
  await page.locator("form input").fill("3");
  await page.evaluate(() => {window.reject=false;});
  await click("Prepare order");
  await click("Retry same order request");
  await page.getByText(/Saved. Load the current UUID/).waitFor();
  const writes = await page.evaluate(() => window.writes);
  assert.notEqual(writes[0].requestId, writes[1].requestId);
  assert.equal(writes[1].payload.lines[0].quantity, 3);
  assert.deepEqual(writes[1], writes[2]);
  await page.evaluate(() => {window.failLoad=false; window.copiedOrder=true;});
  await click(load);
  await page.locator("table").waitFor();
  await click("Copy to new order");
  await page.getByText(/5\.15/).waitFor();
  await page.getByText(/Offer unavailable/).waitFor();
  assert.equal(await page.locator("form input").first().inputValue(), "2");
  assert.ok(await button("Prepare order").isDisabled());
  assert.equal(await page.evaluate(() => window.writes.length), 3);
  assert.deepEqual(errors, []);
});

test("quote recovery and explicit order comparison use retained lines after a reload", async t => {
  const {page, errors} = await openInspector(t, "convert");
  page.setDefaultTimeout(6000);
  const button = name => page.getByRole("button", {name, exact:true});
  await page.reload();
  await button("Browse retained quotes").click();
  await page.getByText(/360287970189639.72 UAH/).waitFor();
  await button("10000000-0000-4000-8000-000000000003").click();
  await button("Copy lines to prepared order").click();
  await page.getByText(/Offer unavailable/).waitFor();
  assert.ok(await button("Prepare order").isDisabled());
  await button("Remove order line").last().click();
  await page.getByText(/10.30 USD.*subtotal changed/).waitFor();
  assert.equal(await button("Prepare order").isEnabled(), true);
  await button("Return to original quote").click();
  await page.getByText("OLD", {exact:true}).waitFor();
  assert.equal(await page.evaluate(() => window.writes.length), 0);
  assert.deepEqual(errors, []);
});
