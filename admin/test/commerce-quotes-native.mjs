import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { approvedQuoteProduct } from "../examples/commerce-quotes-values.mjs";

// The caller owns the independent packed Go/React host and disposable database.
export async function exerciseOperatorQuotes({ context, rtl, origin, host, identity, dir, product }) {
  const big = {
    id: randomUUID(),
    kind: "physical",
    currency: "UAH",
    exponent: 2,
    variants: [{
      id: randomUUID(),
      sku: "QUOTE-EXACT",
      sale_amount_minor: "9007199254740993",
      private_supplier_cost_minor: "747337",
    }],
  };
  const execute = (command, recordID, expected, file) =>
    JSON.parse(
      host(
        "module",
        "data",
        "run",
        "--actor-id",
        identity.user_id,
        "--record-id",
        recordID,
        "--command",
        command,
        "--expected-version",
        String(expected),
        "--request-id",
        randomUUID(),
        "--file",
        "/fixture/" + file,
      ),
    );
  await writeFile(join(dir, "quote-product.json"), JSON.stringify(big));
  execute("commerce.catalog.save-product", big.id, 0, "quote-product.json");
  await writeFile(join(dir, "quote-empty.json"), "{}");
  execute("commerce.catalog.publish-offer", big.id, 1, "quote-empty.json");
  const cliQuoteID = randomUUID();
  await writeFile(
    join(dir, "quote-request.json"),
    JSON.stringify({ lines: [{ product_id: big.id, variant_id: big.variants[0].id, quantity: 2 }] }),
  );
  const cli = execute("commerce.catalog.create-quote", cliQuoteID, 0, "quote-request.json");
  assert.equal(cli.version, 1);
  assert.equal(JSON.stringify(cli).includes("747337"), false);
  const cliRead = JSON.parse(
    host(
      "module",
      "data",
      "read",
      "--actor-id",
      identity.user_id,
      "--record-id",
      cliQuoteID,
      "--aggregate",
      "commerce.catalog.quotes",
    ),
  );
  assert.equal(cliRead.private_data.total_amount_minor, "18014398509481986");
  assert.deepEqual(cliRead.public_data, {});
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [], requests = [], network = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("response", (response) => {
    const path = new URL(response.url()).pathname;
    if (path.startsWith("/api/v1/modules/")) network.push([path, response.status()]);
  });
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/v1/modules/management/commerce.catalog.create-quote") {
      requests.push({ headers: request.headers(), body: request.postDataJSON() });
    }
  });
  await page.goto(origin + "/admin/extensions/commerce/catalog/quote-inspector");
  await page.getByRole("heading", { name: "Price quotes", exact: true }).waitFor();
  const initialList = await page.evaluate(async () =>
    await (await fetch("/api/v1/modules/aggregates/commerce.catalog.products?limit=10")).json()
  );
  const approved = initialList.items.map((row) => approvedQuoteProduct(row.public_data, row.record_id)).filter(Boolean);
  assert.ok(
    approved.some((item) => item.id === product.id) && approved.some((item) => item.id === big.id),
    "real approved envelope codec failed: " + JSON.stringify(initialList.items.map((row) => ({
      keys: Object.keys(row.public_data),
      productKeys: Object.keys(row.public_data.product ?? {}),
      variantKeys: Object.keys(row.public_data.product?.variants?.[0] ?? {}),
      versionType: typeof row.public_data.version,
      exponentType: typeof row.public_data.product?.exponent,
    }))),
  );
  const choose = async (id, quantity) => {
    await page.getByRole("button", { name: "Browse approved offers", exact: true }).click();
    try {
      await page.getByLabel("Approved product", { exact: true }).selectOption(id);
    } catch (error) {
      throw new Error(
        "Quote browse failed; alerts=" + JSON.stringify(await page.getByRole("alert").allTextContents()) +
          " statuses=" + JSON.stringify(await page.getByRole("status").allTextContents()) + " path=" +
          new URL(page.url()).pathname + " headings=" +
          JSON.stringify(await page.getByRole("heading").allTextContents()) + " network=" + JSON.stringify(network),
        { cause: error },
      );
    }
    await page.getByRole("button", { name: "Add quoted line", exact: true }).click();
    await page.getByLabel("Quantity 1", { exact: true }).fill(String(quantity));
  };
  await choose(product.id, 2);
  const create = page.getByRole("button", { name: "Create immutable quote", exact: true });
  await create.focus();
  await page.keyboard.press("Enter");
  const total = page.getByLabel("Quote total in minor units", { exact: true });
  await total.filter({ hasText: "34" }).waitFor();
  assert.equal(await total.textContent(), "34");
  const firstRecord = requests[0].body.record_id;
  const read = await page.evaluate(
    async (id) => await (await fetch("/api/v1/modules/aggregates/commerce.catalog.quotes/" + id)).json(),
    firstRecord,
  );
  assert.equal(read.private_data.currency, "EUR");
  assert.equal(read.private_data.exponent, 0);
  assert.equal(read.private_data.lines[0].kind, "digital");
  assert.equal(read.private_data.lines[0].unit_amount_minor, "17");
  assert.equal(read.private_data.lines[0].offer_revision, "4");
  assert.equal(read.private_data.lines[0].source_aggregate_version, "6");
  assert.equal(Date.parse(read.private_data.expires_at) - Date.parse(read.private_data.created_at), 900000);
  assert.equal(JSON.stringify(read).includes("private_supplier_cost"), false);
  assert.deepEqual(Object.keys(requests[0].body.payload), ["lines"]);
  assert.deepEqual(Object.keys(requests[0].body.payload.lines[0]).sort(), ["product_id", "quantity", "variant_id"]);
  assert.ok(requests[0].headers["x-pressprout-module-package"].startsWith("commerce.catalog@0.4.0#"));
  assert.ok(
    requests[0].headers["x-pressprout-module-context"].startsWith(identity.site_id + "/" + identity.user_id + "/"),
  );
  // Read a retained quote after a fresh page load, without resubmission.
  await page.reload();
  await page.getByLabel("Saved quote UUID", { exact: true }).fill(firstRecord);
  await page.getByRole("button", { name: "Load quote", exact: true }).click();
  await total.filter({ hasText: "34" }).waitFor();
  assert.equal(requests.length, 1);
  await page.getByRole("button", { name: "New quote", exact: true }).click();
  await choose(big.id, 2);
  await create.click();
  await total.filter({ hasText: "18014398509481986" }).waitFor();
  const exactRecord = requests.at(-1).body.record_id;
  assert.equal(await page.getByLabel("Quote total", { exact: true }).textContent(), "180143985094819.86 UAH");
  assert.equal(await total.textContent(), "18014398509481986");
  assert.equal((await page.locator("body").textContent()).includes("747337"), false);
  // Lose a successful response, then explicitly replay the exact request.
  await page.getByRole("button", { name: "New quote", exact: true }).click();
  await choose(big.id, 2);
  const lostPath = "**/api/v1/modules/management/commerce.catalog.create-quote";
  await page.route(lostPath, async (route) => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    await route.abort("connectionreset");
  });
  const lostBefore = requests.length;
  await create.click();
  await page.getByRole("button", { name: "Retry same quote request", exact: true }).waitFor();
  await page.getByRole("alert").first().waitFor();
  assert.equal(requests.length, lostBefore + 1);
  const lostRequest = requests[lostBefore].body;
  await page.unroute(lostPath);
  const committed = await page.evaluate(
    async (id) => await (await fetch("/api/v1/modules/aggregates/commerce.catalog.quotes/" + id)).json(),
    lostRequest.record_id,
  );
  await page.getByRole("button", { name: "Retry same quote request", exact: true }).click();
  await total.filter({ hasText: "18014398509481986" }).waitFor();
  assert.deepEqual(requests.at(-1).body, lostRequest);
  const recovered = await page.evaluate(
    async (id) => await (await fetch("/api/v1/modules/aggregates/commerce.catalog.quotes/" + id)).json(),
    lostRequest.record_id,
  );
  assert.deepEqual(recovered, committed);
  // Context ABA prevents the initial send. Explicit retry retains identical
  // record/request IDs and cart; fresh catalog metadata does not submit it.
  await page.getByRole("button", { name: "New quote", exact: true }).click();
  await choose(big.id, 3);
  host("module", "disable", "--module", "commerce.catalog");
  host("module", "enable", "--module", "commerce.catalog");
  const before = requests.length;
  await create.click();
  await page.getByRole("alert").first().waitFor();
  assert.equal(requests.length, before);
  await page.getByRole("button", { name: "Retry same quote request", exact: true }).waitFor();
  assert.equal(requests.length, before);
  assert.equal(await page.getByLabel("Quantity 1", { exact: true }).inputValue(), "3");
  await page.getByRole("button", { name: "Retry same quote request", exact: true }).click();
  await total.filter({ hasText: "27021597764222979" }).waitFor();
  assert.equal(requests.length, before + 1);
  const arabic = await rtl.newPage();
  await arabic.goto(origin + "/admin/extensions/commerce/catalog/quote-inspector");
  await arabic.getByRole("heading", { name: "عروض الأسعار", exact: true }).waitFor();
  await arabic.getByLabel("معرّف UUID لعرض سعر محفوظ", { exact: true }).fill(exactRecord);
  await arabic.getByRole("button", { name: "تحميل عرض السعر", exact: true }).click();
  await arabic.getByLabel("إجمالي عرض السعر بأصغر الوحدات", { exact: true }).filter({ hasText: "18014398509481986" })
    .waitFor();
  assert.equal(await arabic.locator("html").getAttribute("dir"), "rtl");
  await page.clock.install();
  await page.clock.fastForward(900001);
  await page.getByText("Expired — retained", { exact: true }).waitFor();
  assert.equal(await total.textContent(), "27021597764222979");
  assert.deepEqual(errors, []);
  await arabic.close();
  await page.close();
}
