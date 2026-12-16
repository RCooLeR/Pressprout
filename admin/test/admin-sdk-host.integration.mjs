import assert from "node:assert/strict";
import test from "node:test";
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve, sep } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { chromium } from "playwright";
import { adminRoot, packedConsumer } from "./admin-sdk-consumer.mjs";
import { exerciseNativeProductReference } from "./product-reference-native.mjs";
import { exerciseOperatorQuotes } from "./commerce-quotes-native.mjs";
import { exercisePreparedOrders } from "./commerce-orders-native.mjs";

function command(binary, args, cwd) {
  return execFileSync(binary, args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], maxBuffer: 8 << 20 });
}

test("packed commerce desk runs in an independent embedded Go host", { timeout: 240000 }, async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "pressprout-admin-host-")), repository = resolve(adminRoot, "..");
  const resolved = await realpath(dir), temporary = await realpath(tmpdir());
  assert.ok(resolved.startsWith(temporary + sep));
  const suffix = randomUUID().replaceAll("-", "");
  const network = "pressprout-admin-" + suffix, container = "pressprout-admin-db-" + suffix;
  let networkCreated = false, containerCreated = false, browser;
  t.after(async () => {
    await browser?.close();
    if (containerCreated) command("docker", ["rm", "-f", container], dir);
    if (networkCreated) command("docker", ["network", "rm", network], dir);
    await rm(resolved, { recursive: true, force: true });
  });
  await mkdir(join(dir, "cmd/manifest"), { recursive: true });
  await writeFile(
    join(dir, "go.mod"),
    "module independent-commerce-desk.example\n\ngo 1.27.5\n\nrequire github.com/RCooLeR/Pressprout v0.0.0\n\nreplace github.com/RCooLeR/Pressprout => /src\n",
  );
  await writeFile(join(dir, "go.sum"), await readFile(join(repository, "go.sum")));
  await writeFile(
    join(dir, "cmd/manifest/main.go"),
    `package main
import("encoding/json";"os";"github.com/RCooLeR/Pressprout/pkg/host";"github.com/RCooLeR/Pressprout/modules/commerce/catalog")
func main(){manifest,err:=host.DescribeAdminModules(catalog.Register);if err!=nil{panic(err)};if err=json.NewEncoder(os.Stdout).Encode(manifest);err!=nil{panic(err)}}
`,
  );
  await writeFile(
    join(dir, "main.go"),
    `package main
import("context";"embed";"io/fs";"os";"github.com/RCooLeR/Pressprout/pkg/host";"github.com/RCooLeR/Pressprout/pkg/extension";"github.com/RCooLeR/Pressprout/modules/commerce/catalog")
//go:embed web
var files embed.FS
func main(){assets,err:=fs.Sub(files,"web");if err!=nil{panic(err)};bundle,err:=host.LoadAdminBundle(assets);if err!=nil{panic(err)};if err=host.RunWithOptions(context.Background(),os.Args,os.Stdout,host.Options{Modules:[]func(*extension.Builder)error{catalog.Register},Admin:bundle});err!=nil{panic(err)}}
`,
  );
  const modcache = command("go", ["env", "GOMODCACHE"], repository).trim();
  const goArgs = [
    "run",
    "--rm",
    "--pull",
    "never",
    "--network",
    "none",
    "--mount",
    `type=bind,src=${repository},dst=/src,readonly`,
    "--mount",
    `type=bind,src=${dir},dst=/consumer`,
    "--mount",
    `type=bind,src=${modcache},dst=/gomodcache,readonly`,
    "--mount",
    "type=volume,src=pressprout-go-check-cache,dst=/root/.cache/go-build",
    "-e",
    "GOMODCACHE=/gomodcache",
    "-e",
    "GOWORK=off",
    "-e",
    "GOPROXY=off",
    "-e",
    "CGO_ENABLED=0",
    "-w",
    "/consumer",
    "golang:1.27.5",
  ];
  // A read-only Go overlay lets separately reviewed SDK work be exercised
  // without copying its source into this package or changing the host build.
  if (process.env.PRESSPROUT_TEST_GO_OVERLAY) {
    const overlay = JSON.parse(await readFile(process.env.PRESSPROUT_TEST_GO_OVERLAY, "utf8"));
    const replacements = {};
    for (const [source, target] of Object.entries(overlay.Replace)) {
      assert.ok(resolve(source).startsWith(repository + sep), "overlay target must belong to the tested repository");
      const mounted = "/sdk-overlay/" + Object.keys(replacements).length + ".go";
      goArgs.splice(goArgs.indexOf("golang:1.27.5"), 0,
        "--mount", `type=bind,src=${target},dst=${mounted},readonly`);
      replacements["/src/" + resolve(source).slice(repository.length + 1).replaceAll(sep, "/")] = mounted;
    }
    await writeFile(join(dir, "go-overlay.json"), JSON.stringify({ Replace: replacements }));
    goArgs.splice(goArgs.indexOf("golang:1.27.5"), 0, "-e", "GOFLAGS=-overlay=/consumer/go-overlay.json");
  }
  const backend = JSON.parse(command("docker", [...goArgs, "go", "run", "-mod=mod", "./cmd/manifest"], dir));
  await packedConsumer(t, { directory: dir, backend });
  command("docker", [...goArgs, "go", "build", "-mod=mod", "-o", "/consumer/desk-host", "."], dir);
  command("docker", [
    "network",
    "create",
    "--driver",
    "bridge",
    "--opt",
    "com.docker.network.bridge.enable_ip_masquerade=false",
    network,
  ], dir);
  networkCreated = true;
  command("docker", [
    "run",
    "-d",
    "--pull",
    "never",
    "--name",
    container,
    "--network",
    network,
    "-e",
    "POSTGRES_HOST_AUTH_METHOD=trust",
    "-e",
    "POSTGRES_DB=pressprout_fixture",
    "--mount",
    `type=bind,src=${dir},dst=/fixture,readonly`,
    "-p",
    "127.0.0.1::8080",
    "postgres:19-alpine",
  ], dir);
  containerCreated = true;
  const until = Date.now() + 30000;
  for (;;) {
    try {
      command("docker", ["exec", container, "pg_isready", "-U", "postgres"], dir);
      break;
    } catch {
      if (Date.now() > until) throw new Error("Disposable PostgreSQL did not become ready.");
      await delay(100);
    }
  }
  const port = command("docker", ["port", container, "8080/tcp"], dir).trim().split(":").at(-1),
    origin = `http://127.0.0.1:${port}`;
  const password = randomUUID();
  await writeFile(join(dir, "database.dsn"), "postgres://postgres@127.0.0.1/pressprout_fixture?sslmode=disable", {
    mode: 0o600,
  });
  await writeFile(join(dir, "operator.password"), password, { mode: 0o600 });
  const hostArgs = ["/fixture/desk-host", "--engine", "postgres", "--dsn-file", "/fixture/database.dsn"];
  const host = (...args) => command("docker", ["exec", container, ...hostArgs, ...args], dir);
  host("site", "init", "--username", "desk-owner", "--password-file", "/fixture/operator.password");
  host("module", "enable", "--module", "commerce.catalog");
  command("docker", [
    "exec",
    "-d",
    container,
    "sh",
    "-c",
    'exec "$@" >/tmp/pressprout-host.log 2>&1',
    "sh",
    ...hostArgs,
    "serve",
    "--listen",
    "0.0.0.0:8080",
    "--ops-listen",
    "127.0.0.1:8081",
    "--public-origin",
    origin,
    "--admin-origin",
    origin,
  ], dir);
  const serving = Date.now() + 30000;
  for (;;) {
    try {
      if ((await fetch(origin + "/admin/")).ok) break;
    } catch {}
    if (Date.now() > serving) throw new Error("Independent desk host did not become ready.");
    await delay(100);
  }
  browser = await chromium.launch({ channel: process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome" });
  const context = await browser.newContext({ locale: "en-US", viewport: { width: 1280, height: 900 } }),
    page = await context.newPage();
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const requests = [];
  page.on("request", (request) => {
    if (request.url().includes("/modules/management/")) {
      requests.push({ headers: request.headers(), body: request.postData() });
    }
  });
  const signIn = async () => {
    await page.getByRole("textbox", { name: "Username", exact: true }).fill("desk-owner");
    await page.getByLabel("Password", { exact: true }).fill(password);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
  };
  await page.goto(origin + "/admin/extensions/commerce/catalog/probe");
  await signIn();
  const longTitle = "An independently bundled catalog inspector with a deliberately long accessible navigation label";
  await page.getByRole("heading", { name: longTitle, exact: true }).waitFor();
  assert.equal(await page.getByRole("textbox", { name: "Read only exact value" }).inputValue(), "9007199254740993");
  assert.equal(await page.getByLabel("Unchanged value").textContent(), "9007199254740993");
  await page.getByText("001.9007199254740993", { exact: true }).waitFor();
  assert.equal(await page.getByText("Hidden private value", { exact: true }).count(), 0);
  const open = page.getByRole("button", { name: "Open catalog", exact: true });
  await open.focus();
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: "Product inspector", exact: true }).waitFor();
  const identity = await page.evaluate(async () => await (await fetch("/api/v1/session")).json());
  const product = {
    id: randomUUID(),
    kind: "physical",
    currency: "UAH",
    exponent: 2,
    variants: [{
      id: randomUUID(),
      sku: "PACKED-INITIAL",
      sale_amount_minor: "9007199254740993",
      private_supplier_cost_minor: "991337",
    }],
  };
  const saveCLI = (version) => {
    const request = randomUUID();
    return host(
      "module",
      "data",
      "run",
      "--actor-id",
      identity.user_id,
      "--record-id",
      product.id,
      "--command",
      "commerce.catalog.save-product",
      "--expected-version",
      String(version),
      "--request-id",
      request,
      "--file",
      "/fixture/product.json",
    );
  };
  await writeFile(join(dir, "product.json"), JSON.stringify(product), { mode: 0o600 });
  saveCLI(0);
  await page.getByRole("button", { name: "Browse products", exact: true }).click();
  await page.getByRole("button", { name: product.id, exact: true }).waitFor();
  await page.getByRole("listitem").filter({ hasText: "No published offer" }).waitFor();
  await page.getByRole("button", { name: product.id, exact: true }).click();
  assert.equal(await page.getByRole("textbox", { name: "Product UUID", exact: true }).inputValue(), product.id);
  await page.getByRole("textbox", { name: "Product UUID", exact: true }).fill(product.id);
  await page.getByRole("button", { name: "Load product", exact: true }).click();
  const sku = page.getByRole("textbox", { name: "SKU", exact: true }),
    amount = page.getByRole("textbox", { name: "Sale amount in minor units", exact: true });
  await sku.waitFor();
  assert.equal(await amount.inputValue(), "9007199254740993");
  assert.equal(
    await page.getByRole("textbox", { name: "Private supplier cost in minor units", exact: true }).inputValue(),
    "991337",
  );
  await sku.fill("PACKED-SAVED");
  await page.getByRole("button", { name: "Save product draft", exact: true }).click();
  await page.getByText("Saved draft", { exact: true }).waitFor();
  assert.equal(requests.length, 1);
  assert.ok(
    requests[0].headers["x-pressprout-module-context"].startsWith(identity.site_id + "/" + identity.user_id + "/"),
  );
  assert.ok(requests[0].headers["x-pressprout-module-package"].startsWith("commerce.catalog@0.4.0#"));
  assert.equal(JSON.parse(requests[0].body).payload.variants[0].sale_amount_minor, "9007199254740993");
  const readOffer = () => page.evaluate(
    async ({ id }) => await (await fetch("/api/v1/modules/aggregates/commerce.catalog.products/" + id)).json(),
    product,
  );
  const waitVersion = (version) => page.locator("form output").first()
    .filter({ hasText: new RegExp("^" + version + "$") }).waitFor();
  const publish = page.getByRole("button", { name: "Publish offer", exact: true });
  await publish.click();
  await waitVersion(3);
  const approved = (await readOffer()).public_data;
  assert.equal(approved.offer_revision, "1");
  assert.equal(approved.source_aggregate_version, "2");
  assert.equal(approved.product.kind, "physical");
  assert.equal(approved.product.variants[0].sale_amount_minor, "9007199254740993");
  assert.equal(JSON.stringify(approved).includes("991337"), false);
  if (process.env.PRESSPROUT_TEST_ARTIFACT_DIR) {
    await mkdir(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, { recursive: true });
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, "catalog-offer-en.png"), fullPage: true });
  }
  await page.getByLabel("Currency code", { exact: true }).fill("EUR");
  await page.getByLabel("Minor-unit exponent", { exact: true }).fill("0");
  await page.getByLabel("Product kind", { exact: true }).selectOption("digital");
  await amount.fill("17");
  const removeVariant = page.getByRole("button", { name: "Remove variant", exact: true });
  await page.getByRole("button", { name: "Add variant", exact: true }).click();
  assert.equal(await removeVariant.count(), 2);
  await removeVariant.last().click();
  assert.equal(await removeVariant.count(), 0);
  assert.equal(await amount.inputValue(), "17");
  await page.getByRole("button", { name: "Save product draft", exact: true }).click();
  await page.getByText("Saved draft", { exact: true }).waitFor();
  await waitVersion(4);
  assert.deepEqual((await readOffer()).public_data, approved, "a draft currency/kind/price edit changed the approved offer");
  await publish.click();
  await waitVersion(5);
  const updated = (await readOffer()).public_data;
  assert.equal(updated.offer_revision, "2");
  assert.equal(updated.source_aggregate_version, "4");
  assert.equal(updated.product.currency, "EUR");
  assert.equal(updated.product.exponent, 0);
  assert.equal(updated.product.kind, "digital");
  assert.equal(updated.product.variants[0].id, approved.product.variants[0].id);
  assert.equal(updated.product.variants[0].sale_amount_minor, "17");
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Withdraw offer", exact: true }).click();
  await waitVersion(6);
  const withdrawn = (await readOffer()).public_data;
  assert.equal(withdrawn.offer_revision, "3");
  assert.equal(withdrawn.product, undefined);
  await publish.click();
  await waitVersion(7);
  assert.equal((await readOffer()).public_data.offer_revision, "4");
  await sku.fill("UNSAVED-CONFLICT");
  product.variants[0].sku = "EXTERNAL-EDIT";
  await writeFile(join(dir, "product.json"), JSON.stringify(product));
  saveCLI(7);
  await page.getByRole("button", { name: "Save product draft", exact: true }).click();
  await page.getByRole("alert").filter({ hasText: "This record changed." }).waitFor();
  assert.equal(await sku.inputValue(), "UNSAVED-CONFLICT");
  await page.getByText("Unsaved draft", { exact: true }).waitFor();
  const afterConflictCount = requests.length;
  host("module", "disable", "--module", "commerce.catalog");
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Load product", exact: true }).click();
  await page.getByRole("button", { name: "Refresh extension availability", exact: true }).waitFor();
  host("module", "enable", "--module", "commerce.catalog");
  await page.getByRole("button", { name: "Refresh extension availability", exact: true }).click();
  await sku.waitFor();
  assert.equal(await sku.inputValue(), "UNSAVED-CONFLICT");
  assert.equal(requests.length, afterConflictCount, "availability refresh implicitly saved a draft");
  await context.clearCookies();
  await page.getByRole("button", { name: "Save product draft", exact: true }).click();
  await page.getByRole("button", { name: "Sign in", exact: true }).waitFor();
  await signIn();
  await sku.waitFor();
  assert.equal(await sku.inputValue(), "UNSAVED-CONFLICT");
  assert.equal(requests.length, afterConflictCount, "session recovery implicitly saved a draft");
  const rtl = await browser.newContext({ locale: "ar", viewport: { width: 1280, height: 900 } });
  await rtl.addCookies(await context.cookies());
  const rtlPage = await rtl.newPage();
  await rtlPage.goto(origin + "/admin/extensions/commerce/catalog/probe");
  await rtlPage.getByRole("heading", { name: "فاحص الكتالوج", exact: true }).waitFor();
  assert.equal(await rtlPage.locator("html").getAttribute("dir"), "rtl");
  assert.equal(await rtlPage.getByRole("textbox", { name: "Read only exact value" }).inputValue(), "9007199254740993");
  await rtlPage.getByRole("button", { name: "Open catalog", exact: true }).click();
  await rtlPage.getByRole("heading", { name: "فاحص المنتجات", exact: true }).waitFor();
  await rtlPage.getByLabel("معرّف UUID للمنتج", { exact: true }).fill(product.id);
  await rtlPage.getByRole("button", { name: "تحميل المنتج", exact: true }).click();
  await rtlPage.getByLabel("نوع المنتج", { exact: true }).waitFor();
  assert.equal(await rtlPage.getByLabel("رمز العملة", { exact: true }).inputValue(), "UAH");
  if (process.env.PRESSPROUT_TEST_ARTIFACT_DIR) {
    await rtlPage.screenshot({ path: join(process.env.PRESSPROUT_TEST_ARTIFACT_DIR, "catalog-offer-ar.png"), fullPage: true });
  }
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Open SDK probe", exact: true }).click();
  await page.getByRole("heading", { name: longTitle, exact: true }).waitFor();
  await page.getByText("opaque-exact-0001", { exact: true }).waitFor();
  await page.getByText("Old widget error", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Switch widget identity", exact: true }).click();
  assert.equal(
    await page.getByRole("textbox", { name: "Validity message", exact: true }).getAttribute("aria-invalid"),
    "false",
  );
  await page.clock.install();
  const delayedPath = "/api/v1/modules/aggregates/commerce.catalog.products/21000000-0000-4000-8000-000000000099";
  let delayedRoute;
  await page.route("**" + delayedPath, (route) => {
    delayedRoute = route;
  });
  const sent = page.waitForRequest((request) => new URL(request.url()).pathname === delayedPath);
  await page.getByRole("button", { name: "Start delayed read", exact: true }).click();
  await sent;
  await page.getByLabel("Work state").filter({ hasText: "busy" }).waitFor();
  await page.getByRole("button", { name: "Open catalog", exact: true }).click();
  assert.equal(
    await page.getByRole("heading", { name: longTitle, exact: true }).count(),
    1,
    "busy work did not block navigation",
  );
  await page.clock.fastForward(15001);
  await page.getByRole("alert").filter({ hasText: "The operation timed out." }).waitFor();
  await page.getByLabel("Work state").filter({ hasText: "ready" }).waitFor();
  assert.match(await page.getByLabel("Scoped draft").textContent(), /timed-draft/);
  await delayedRoute?.abort().catch(() => {});
  await page.unroute("**" + delayedPath);
  await page.clock.resume();
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Open catalog", exact: true }).click();
  await sku.waitFor();
  assert.equal(await sku.inputValue(), "UNSAVED-CONFLICT");
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: "Open SDK probe", exact: true }).click();
  await page.getByRole("button", { name: "Fail SDK view", exact: true }).click();
  assert.equal(
    await page.getByRole("button", { name: "Refresh extension availability", exact: true }).isEnabled(),
    true,
  );
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("link", { name: "Product inspector", exact: true }).click();
  await sku.waitFor();
  const missing = await fetch(origin + "/admin/chunks/absent-ABCDEFG2.js");
  assert.equal(missing.status, 404);
  assert.equal((await missing.text()).includes("pressprout-admin"), false);
  await exerciseNativeProductReference({ context, origin, product, host });
  await exerciseOperatorQuotes({ context, rtl, origin, host, identity, dir, product });
  await exercisePreparedOrders({ context, rtl, origin, host, identity, dir, product });
  assert.deepEqual(errors, []);
  await rtl.close();
  await context.close();
});
