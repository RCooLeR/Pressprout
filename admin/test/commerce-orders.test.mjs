import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
const { outputFiles } = await build({
  stdin: {
    contents: 'export {validateOptions} from "./src/admin-extension-state";',
    resolveDir: fileURLToPath(new URL("../", import.meta.url)),
    loader: "ts",
  },
  bundle: true,
  platform: "node",
  format: "esm",
  write: false,
});
const { validateOptions } = await import(
  "data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64")
);

import { preparedOrder } from "../examples/commerce-orders-values.mjs";
import { commerceManifest, createOrderCommand, orderAggregate, orderViewID } from "../examples/commerce-manifest.mjs";
import { orderID, preparedOrderFixture } from "./commerce-orders-fixture.mjs";

test("prepared order consumer retains historical exact subtotal and rejects completed policy claims", () => {
  const source = preparedOrderFixture();
  const decoded = preparedOrder(source, orderID);
  assert.equal(decoded.pricing_snapshots[0].subtotal_amount_minor, "18014398509481986");
  source.pricing_snapshots[0].lines[0].sku = "MUTATED";
  assert.equal(decoded.pricing_snapshots[0].lines[0].sku, "PREPARED");
  for (
    const mutate of [
      (value) => {
        value.state = "paid";
      },
      (value) => {
        value.payable_total_amount_minor = "0";
      },
      (value) => {
        value.active_pricing_revision = "2";
      },
      (value) => {
        value.pricing_snapshots.push(structuredClone(value.pricing_snapshots[0]));
      },
      (value) => {
        value.pricing_snapshots[0].subtotal_amount_minor = null;
      },
      (value) => {
        delete value.pricing_snapshots[0].exponent;
      },
      (value) => {
        value.pricing_snapshots[0].valid_until = "2026-12-01T12:30:00Z";
      },
      (value) => {
        value.policies.tax = "assessed";
      },
      (value) => {
        value.policies.shipping = "free";
      },
      (value) => {
        value.policies.stock = "reserved";
      },
      (value) => {
        value.policies.customer = null;
      },
      (value) => {
        value.prepared_by_actor_id = "00000000-0000-0000-0000-000000000000";
      },
      (value) => {
        value.pricing_snapshots[0].lines[0].private_supplier_cost_minor = "747337";
      },
    ]
  ) {
    const bad = preparedOrderFixture();
    mutate(bad);
    assert.throws(() => preparedOrder(bad, orderID));
  }
  assert.throws(() => preparedOrder(preparedOrderFixture(), "10000000-0000-4000-8000-000000000999"));
});
test("prepared order view requires both exact backend declarations and labels unresolved subtotal", async () => {
  const owner = { ID: "commerce.catalog", Version: "0.4.0", Digest: "a".repeat(64) };
  const backend = (aggregates = [], commands = []) => ({
    api: "pressprout.admin",
    version: 1,
    modules: [{ package: owner, aggregates, commands }],
  });
  for (
    const fixture of [
      backend(),
      backend([orderAggregate]),
      backend([], [{ id: createOrderCommand, aggregate: orderAggregate }]),
      backend([orderAggregate], [{ id: createOrderCommand, aggregate: "commerce.catalog.products" }]),
    ]
  ) {
    assert.equal(commerceManifest(fixture).extensions[0].views.some((view) => view.id === orderViewID), false);
  }
  const manifest = commerceManifest(
    backend(["commerce.catalog.products", orderAggregate], [{ id: createOrderCommand, aggregate: orderAggregate }]),
  );
  const view = manifest.extensions[0].views.find((view) => view.id === orderViewID);
  assert.deepEqual(view.aggregates, ["commerce.catalog.products", orderAggregate]);
  assert.deepEqual(view.commands, [createOrderCommand]);
  for (const locale of ["en", "uk", "ar"]) {
    for (const message of Object.values(view.messages)) assert.equal(typeof message[locale], "string");
    assert.ok(view.messages["order-not-payable"][locale].length > 30);
  }
  assert.doesNotThrow(() => validateOptions({ manifest }));
});
