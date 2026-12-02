import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";
const root = fileURLToPath(new URL("../", import.meta.url));
const { outputFiles } = await build({
  absWorkingDir: root,
  stdin: {
    contents:
      `import {useState} from "react";import{createRoot}from"react-dom/client";import{OrderInspector}from"./examples/commerce-quotes";import{commerceManifest,orderViewID}from"./examples/commerce-manifest.mjs";import{orderID,preparedOrderFixture}from"./test/commerce-orders-fixture.mjs";
 const owner={ID:"commerce.catalog",Version:"0.4.0",Digest:"a".repeat(64)};
 const backend={api:"pressprout.admin",version:1,modules:[{package:owner,aggregates:["commerce.catalog.products","commerce.catalog.orders"],commands:[{id:"commerce.catalog.create-order",aggregate:"commerce.catalog.orders"}]}]};
 const copy=commerceManifest(backend).extensions[0].views.find(v=>v.id===orderViewID).messages;
 window.orderWrites=0;function Harness(){const[value,setValue]=useState({recordID:orderID,requestID:"10000000-0000-4000-8000-000000000305",pending:true,lines:[{product_id:"10000000-0000-4000-8000-000000000301",variant_id:"10000000-0000-4000-8000-000000000302",quantity:"2"}]});return <OrderInspector owner={owner} viewId={orderViewID} rest="" deskLocale="en" direction="ltr" access={{read:true,write:false}} readOnly busy={false} setBusy={()=>{}} navigate={()=>{}} t={key=>copy[key]?.en??key} draft={{value,dirty:false,replace:setValue,clear:()=>{}}} client={{run:async()=>{window.orderWrites++;throw Error("read-only create")},read:async()=>({recordId:orderID,version:"1",privateData:preparedOrderFixture(),publicData:{}})}}/>}createRoot(document.getElementById("root")).render(<Harness/>);`,
    resolveDir: root,
    loader: "tsx",
  },
  plugins: [{
    name: "sdk-id",
    setup(api) {
      api.onResolve({ filter: /^pressprout-admin[/]sdk$/ }, () => ({ path: "id", namespace: "order" }));
      api.onLoad(
        { filter: /.*/, namespace: "order" },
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
test("read-only prepared order retains exact subtotal and unresolved policies without a mutation path", async (t) => {
  const browser = await chromium.launch({ channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage(), errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route(
    "http://order-view.localhost/**",
    (route) =>
      new URL(route.request().url()).pathname === "/bundle.js"
        ? route.fulfill({ contentType: "text/javascript", body: outputFiles[0].text })
        : route.fulfill({
          contentType: "text/html",
          body: '<!doctype html><div id="root"></div><script type="module" src="/bundle.js"></script>',
        }),
  );
  await page.goto("http://order-view.localhost/");
  assert.equal(await page.getByRole("button", { name: "Retry same order request", exact: true }).isDisabled(), true);
  assert.equal(await page.getByRole("button", { name: "New prepared order", exact: true }).isDisabled(), true);
  await page.locator("form").evaluate((form) =>
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }))
  );
  assert.equal(await page.evaluate(() => window.orderWrites), 0);
  await page.getByRole("button", { name: "Load prepared order", exact: true }).click();
  await page.getByLabel("Order subtotal", { exact: true }).filter({ hasText: "180143985094819.86 UAH" }).waitFor();
  await page.getByText("Prepared only — no sale confirmed", { exact: true }).waitFor();
  assert.deepEqual(
    await page.getByRole("region", { name: "Unresolved order policies", exact: true }).locator("dd").allTextContents(),
    ["Not provided", "Not assessed", "Not assessed", "Not reserved", "Not started"],
  );
  assert.equal(await page.getByRole("button", { name: /pay|confirm/i }).count(), 0);
  assert.equal(await page.evaluate(() => window.orderWrites), 0);
  assert.deepEqual(errors, []);
});
