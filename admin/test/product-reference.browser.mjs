import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const root = fileURLToPath(new URL("../", import.meta.url));
const id = (n) => "10000000-0000-4000-8000-" + String(n).padStart(12, "0");
const { outputFiles } = await build({
  absWorkingDir: root,
  stdin: {
    contents: `
import {useState} from 'react'; import {createRoot} from 'react-dom/client';
import {ProductReferencePicker,useProductReferenceContext} from './src/product-reference-picker';
import {DeskLanguageProvider} from './src/desk-language'; import {loadDeskLocale} from './src/desk-language-packs';
const options=window.pickerOptions; localStorage.setItem('pressprout.desk.language',options.locale); await loadDeskLocale(options.locale);
function Harness(){const[value,setValue]=useState(options.value);const session={username:'picker',role:'admin',site_id:options.site, user_id:options.actor,capabilities:["content",...(options.operate ? ["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"] : [])]};
 const access=useProductReferenceContext(session,options.article,'native-article');return <><ProductReferencePicker value={value} onChange={setValue} articleID={options.article} context={access.context} retry={access.retry} disabled={!options.operate}/><output aria-label="Local draft identity">{value}</output></>;}
createRoot(document.getElementById('root')).render(<DeskLanguageProvider><Harness/></DeskLanguageProvider>);
`,
    resolveDir: root,
    loader: "tsx",
  },
  bundle: true,
  platform: "browser",
  format: "esm",
  write: false,
  jsx: "automatic",
});
const script = outputFiles[0].text;
async function fixture(t, { locale = "en", operate = true, missing = false, stale = false } = {}) {
  const browser = await chromium.launch({ channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome" });
  t.after(() => browser.close());
  const page = await browser.newPage({ locale, viewport: { width: 360, height: 800 } });
  page.setDefaultTimeout(10000);
  const state = { requests: [], writes: [], errors: [], stale };
  page.on("pageerror", (e) => state.errors.push(e.message));
  const options = { locale, operate, value: id(3), site: id(1), actor: id(2), article: id(4) };
  const module = {
    package: { ID: "commerce.catalog", Version: "0.2.0", Digest: "a".repeat(64) },
    generation: "3",
    aggregates: ["commerce.catalog.products"],
    commands: [],
  };
  await page.route("http://picker.localhost/**", async (route) => {
    const r = route.request(), u = new URL(r.url());
    if (r.method() !== "GET") state.writes.push(r.url());
    if (u.pathname === "/") {
      return route.fulfill({
        contentType: "text/html",
        body:
          '<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><div id="root"></div><script>window.pickerOptions=' +
          JSON.stringify(options) + '</script><script type="module" src="/bundle.js"></script>',
      });
    }
    if (u.pathname === "/bundle.js") return route.fulfill({ contentType: "text/javascript", body: script });
    if (u.pathname === "/api/v1/modules/admin") {
      return route.fulfill({ json: { site_id: id(1), user_id: id(2), modules: missing ? [] : [module] } });
    }
    if (u.pathname.includes("/module-block-targets/")) {
      state.requests.push({ url: r.url(), headers: r.headers() });
      assert.equal(r.headers()["x-pressprout-module-context"], id(1) + "/" + id(2) + "/3");
      assert.equal(r.headers()["x-pressprout-module-package"], "commerce.catalog@0.2.0#" + "a".repeat(64));
      if (state.stale && u.searchParams.has("after")) return route.fulfill({ status: 409, json: { title: "stale" } });
      if (u.searchParams.has("selected")) {
        return route.fulfill({ json: { items: [{ record_id: id(3), label: "Original approved SKU" }] } });
      }
      return route.fulfill({
        json: u.searchParams.has("after")
          ? { items: [{ record_id: id(5), label: "Long approved SKU ".repeat(14) }] }
          : { items: [], next_cursor: "next-approved-page" },
      });
    }
    return route.fulfill({ status: 404, json: { title: "missing" } });
  });
  await page.goto("http://picker.localhost/");
  return { page, state };
}
test("keyboard picker advances an empty filtered page, bounds choices and edits only local identity", async (t) => {
  const { page, state } = await fixture(t);
  const group = page.getByRole("group", { name: "Product reference", exact: true });
  await group.getByText("Original approved SKU", { exact: true }).waitFor();
  const browse = group.getByRole("button", { name: "Browse approved products", exact: true });
  await browse.focus();
  await page.keyboard.press("Enter");
  await group.getByText("No approved products on this page.", { exact: true }).waitFor();
  const next = group.getByRole("button", { name: "More products", exact: true });
  await next.focus();
  await page.keyboard.press("Enter");
  const choice = group.getByRole("button", { name: /^Long approved SKU/ });
  await choice.waitFor();
  await choice.focus();
  await page.keyboard.press("Space");
  assert.equal(await page.getByLabel("Local draft identity").textContent(), id(5));
  assert.equal(await group.getByRole("button", { name: "Cancel", exact: true }).count(), 0);
  assert.deepEqual(state.writes, []);
  assert.deepEqual(state.errors, []);
});
test("stale activation context preserves local reference and requires explicit reload", async (t) => {
  const { page, state } = await fixture(t, { stale: true });
  const group = page.getByRole("group", { name: "Product reference", exact: true });
  await group.getByRole("button", { name: "Browse approved products", exact: true }).click();
  await group.getByRole("button", { name: "More products", exact: true }).click();
  await group.getByRole("alert").waitFor();
  assert.equal(await page.getByLabel("Local draft identity").textContent(), id(3));
  assert.equal(await group.getByRole("button", { name: "Browse approved products", exact: true }).count(), 0);
  const count = state.requests.length;
  await page.waitForTimeout(50);
  assert.equal(state.requests.length, count);
  await group.getByRole("button", { name: "Reload product access", exact: true }).click();
  await group.getByRole("button", { name: "Browse approved products", exact: true }).waitFor();
});
test("Arabic picker uses RTL, keyboard Escape and a retained unavailable identity", async (t) => {
  const { page } = await fixture(t, { locale: "ar" });
  const group = page.getByRole("group", { name: "مرجع المنتج", exact: true });
  const browse = group.getByRole("button", { name: "تصفح المنتجات المعتمدة", exact: true });
  await browse.click();
  await group.getByRole("button", { name: "مزيد من المنتجات", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  assert.equal(await page.locator("html").getAttribute("dir"), "rtl");
  // Escape closes the picker on the next render; wait for it rather than read it at once.
  await browse.and(page.locator('[aria-expanded="false"]')).waitFor();
  assert.equal(await browse.evaluate((el) => el === document.activeElement), true);
  assert.equal(await group.locator("code").getAttribute("dir"), "ltr");
});
test("missing module or editorial-only access keeps the original reference without a catalog browse", async (t) => {
  for (const options of [{ missing: true }, { operate: false }]) {
    const { page, state } = await fixture(t, options);
    await page.getByText(id(3), { exact: true }).first().waitFor();
    if (options.missing) await page.getByRole("button", { name: "Reload product access", exact: true }).waitFor();
    assert.equal(await page.getByRole("button", { name: "Browse approved products", exact: true }).count(), 0);
    assert.equal(await page.getByLabel("Local draft identity").textContent(), id(3));
    assert.equal(state.requests.length, 0);
  }
});
