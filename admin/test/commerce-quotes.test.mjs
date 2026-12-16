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
import { approvedQuoteProduct, immutableQuote, quoteAmount } from "../examples/commerce-quotes-values.mjs";
import { commerceManifest, createQuoteCommand, quoteAggregate, quoteViewID } from "../examples/commerce-manifest.mjs";
const id = (n) => "10000000-0000-4000-8000-" + String(n).padStart(12, "0");
const line = {
  product_id: id(1),
  variant_id: id(2),
  quantity: 2,
  sku: "APPROVED",
  kind: "physical",
  unit_amount_minor: "9007199254740993",
  line_amount_minor: "18014398509481986",
  offer_revision: "2",
  source_aggregate_version: "5",
};
const quote = {
  format: "commerce.catalog.quote",
  version: 1,
  id: id(3),
  created_at: "2026-12-01T12:00:00Z",
  expires_at: "2026-12-01T12:15:00Z",
  currency: "UAH",
  exponent: 2,
  lines: [line],
  total_amount_minor: "18014398509481986",
};
test("independent quote consumer preserves exact server amounts and validates trusted lifetime", () => {
  assert.deepEqual(immutableQuote(quote, id(3)), quote);
  assert.equal(quoteAmount("9007199254740993", 2), "90071992547409.93");
  assert.equal(quoteAmount("0", 4), "0.0000");
  assert.equal(quoteAmount("17", 0), "17");
  assert.throws(() => quoteAmount("1.00", 2));
  for (
    const bad of [
      { ...quote, exponent: undefined },
      { ...quote, total_amount_minor: null },
      { ...quote, expires_at: "2026-12-01T12:16:00Z" },
      { ...quote, caller_price: "0" },
      { ...quote, lines: [{ ...line, unit_amount_minor: 9007199254740992 }] },
      { ...quote, lines: [{ ...line, quantity: 0 }] },
      { ...quote, lines: [{ ...line, private_supplier_cost_minor: "7" }] },
    ]
  ) assert.throws(() => immutableQuote(bad, id(3)));
  const copy = immutableQuote(quote, id(3));
  copy.lines[0].sku = "changed";
  assert.equal(quote.lines[0].sku, "APPROVED");
});
test("quote picker keeps identities and approved labels, discarding amounts and rejecting supplier data", () => {
  const offer = {
    format: "commerce.catalog.offer",
    version: 1,
    product_id: id(1),
    state: "published",
    offer_revision: "2",
    source_aggregate_version: "5",
    product: {
      id: id(1),
      kind: "physical",
      currency: "UAH",
      exponent: 2,
      variants: [{ id: id(2), sku: "APPROVED", sale_amount_minor: "9007199254740993" }],
    },
  };
  assert.deepEqual(approvedQuoteProduct(offer, id(1)), {
    id: id(1),
    currency: "UAH",
    exponent: 2,
    variants: [{ id: id(2), sku: "APPROVED" }],
  });
  assert.equal(approvedQuoteProduct({ ...offer, state: "withdrawn" }, id(1)), undefined);
  assert.equal(
    approvedQuoteProduct({
      ...offer,
      product: { ...offer.product, variants: [{ ...offer.product.variants[0], private_supplier_cost_minor: "7" }] },
    }, id(1)),
    undefined,
  );
});
test("optional quote view requires actual exact backend declarations and provides EN/UK/AR copy", () => {
  const owner = { ID: "commerce.catalog", Version: "0.3.0", Digest: "a".repeat(64) };
  const backend = {
    api: "pressprout.admin",
    version: 1,
    modules: [{
      package: owner,
      aggregates: ["commerce.catalog.products", quoteAggregate],
      commands: [{ id: createQuoteCommand, aggregate: quoteAggregate }],
    }],
  };
  const manifest = commerceManifest(backend);
  validateOptions({ manifest });
  const view = manifest.extensions[0].views.find((view) => view.id === quoteViewID);
  assert.ok(view);
  assert.deepEqual(view.commands, [createQuoteCommand]);
  const binding = backend.modules[0];
  const aggregate = "commerce.catalog.orders";
  const id = "commerce.catalog.create-order";
  const combined = commerceManifest({modules:[{...binding, aggregates:[...binding.aggregates, aggregate],
    commands:[...binding.commands, {id, aggregate}]}]});
  validateOptions({manifest:combined});
  assert.deepEqual(combined.extensions[0].views.find(item => item.id === quoteViewID).commands, [createQuoteCommand,id]);
  assert.deepEqual(view.aggregates, ["commerce.catalog.products", quoteAggregate]);
  for (const [key, messages] of Object.entries(view.messages)) {
    for (const locale of ["en", "uk", "ar"]) assert.ok(messages[locale], key + " " + locale);
  }
  assert.equal(
    commerceManifest({ ...backend, modules: [{ ...backend.modules[0], commands: [] }] }).extensions[0].views.length,
    1,
  );
});
