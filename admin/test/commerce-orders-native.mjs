import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";

export async function exercisePreparedOrders({ context, rtl, origin, host, identity, dir, product }) {
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors = [], requests = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/v1/modules/management/commerce.catalog.create-order") {
      requests.push({ headers: request.headers(), body: request.postDataJSON() });
    }
  });
  const read = async (id) =>
    page.evaluate(
      async (id) => await (await fetch("/api/v1/modules/aggregates/commerce.catalog.orders/" + id)).json(),
      id,
    );
  await page.goto(origin + "/admin/extensions/commerce/catalog/order-inspector");
  await page.getByRole("heading", { name: "Prepared orders", exact: true }).waitFor();
  const choose = async (quantity) => {
    await page.getByRole("button", { name: "Browse approved offers", exact: true }).click();
    await page.getByLabel("Approved product", { exact: true }).selectOption(product.id);
    await page.getByRole("button", { name: "Add order line", exact: true }).click();
    await page.getByLabel("Quantity 1", { exact: true }).fill(String(quantity));
  };
  await choose(2);
  const create = page.getByRole("button", { name: "Prepare order", exact: true });
  await create.focus();
  await page.keyboard.press("Enter");
  const subtotal = page.getByLabel("Order subtotal in minor units", { exact: true });
  await subtotal.filter({ hasText: "34" }).waitFor();
  const firstID = requests[0].body.record_id, retained = await read(firstID);
  assert.equal(retained.private_data.state, "prepared");
  assert.equal(retained.private_data.prepared_by_actor_id, identity.user_id);
  assert.equal(retained.private_data.active_pricing_revision, "1");
  assert.deepEqual(retained.private_data.policies, {
    customer: "unprovided",
    tax: "unassessed",
    shipping: "unassessed",
    stock: "unreserved",
    payment: "not_started",
  });
  const firstPricing = retained.private_data.pricing_snapshots[0];
  assert.equal(firstPricing.currency, "EUR");
  assert.equal(firstPricing.exponent, 0);
  assert.equal(firstPricing.subtotal_amount_minor, "34");
  assert.equal(firstPricing.lines[0].kind, "digital");
  assert.equal(firstPricing.lines[0].offer_revision, "4");
  assert.deepEqual(retained.public_data, {});
  assert.deepEqual(Object.keys(requests[0].body.payload), ["lines"]);
  assert.deepEqual(Object.keys(requests[0].body.payload.lines[0]).sort(), ["product_id", "quantity", "variant_id"]);
  assert.ok(requests[0].headers["x-pressprout-module-package"].startsWith("commerce.catalog@0.4.0#"));
  await page.getByText("Prepared only — no sale confirmed", { exact: true }).waitFor();
  const policies = page.getByRole("region", { name: "Unresolved order policies", exact: true });
  assert.deepEqual(await policies.locator("dd").allTextContents(), [
    "Not provided",
    "Not assessed",
    "Not assessed",
    "Not reserved",
    "Not started",
  ]);
  assert.equal(await page.getByRole("button", { name: /pay|confirm/i }).count(), 0);
  assert.equal((await page.locator("body").textContent()).includes("991337"), false);
  // A deliberately new order reprices the newly published private draft; the
  // earlier prepared order keeps its own immutable revision and unresolved state.
  await writeFile(join(dir, "order-empty.json"), "{}");
  host(
    "module",
    "data",
    "run",
    "--actor-id",
    identity.user_id,
    "--record-id",
    product.id,
    "--command",
    "commerce.catalog.publish-offer",
    "--expected-version",
    "8",
    "--request-id",
    randomUUID(),
    "--file",
    "/fixture/order-empty.json",
  );
  await page.getByRole("button", { name: "New prepared order", exact: true }).click();
  await choose(1);
  host("module", "disable", "--module", "commerce.catalog");
  host("module", "enable", "--module", "commerce.catalog");
  const before = requests.length;
  await create.click();
  await page.getByRole("alert").first().waitFor();
  assert.equal(requests.length, before, "stale generation submitted an order");
  assert.equal(await page.getByLabel("Quantity 1", { exact: true }).inputValue(), "1");
  await page.getByRole("button", { name: "Retry same order request", exact: true }).click();
  await subtotal.filter({ hasText: "9007199254740993" }).waitFor();
  assert.equal(await page.getByLabel("Order subtotal", { exact: true }).textContent(), "90071992547409.93 UAH");
  const secondID = requests.at(-1).body.record_id;
  assert.notEqual(firstID, secondID);
  assert.deepEqual(await read(firstID), retained, "later preparation rewrote historical order pricing");
  await page.reload();
  await page.getByLabel("Saved order UUID", { exact: true }).fill(firstID);
  await page.getByRole("button", { name: "Load prepared order", exact: true }).click();
  await subtotal.filter({ hasText: "34" }).waitFor();
  assert.equal(requests.length, before + 1);
  const arabic = await rtl.newPage();
  await arabic.goto(origin + "/admin/extensions/commerce/catalog/order-inspector");
  await arabic.getByRole("heading", { name: "الطلبات المُحضّرة", exact: true }).waitFor();
  await arabic.getByLabel("معرّف UUID لطلب محفوظ", { exact: true }).fill(firstID);
  await arabic.getByRole("button", { name: "تحميل الطلب المُحضّر", exact: true }).click();
  await arabic.getByText("مُحضّر فقط — لم يُؤكّد البيع", { exact: true }).waitFor();
  assert.equal(await arabic.locator("html").getAttribute("dir"), "rtl");
  await page.clock.install();
  await page.clock.fastForward(900001);
  await page.getByText("Prepared — pricing review expired", { exact: true }).waitFor();
  assert.equal(await subtotal.textContent(), "34");
  assert.deepEqual(errors, []);
  await arabic.close();
  await page.close();
}
