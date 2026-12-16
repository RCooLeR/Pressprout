import assert from "node:assert/strict";
import {test} from "node:test";
import {browseProducts, privateProduct, publicSummary} from "../examples/commerce-values.mjs";

const id = n => `019ab080-0000-7000-8000-${String(n).padStart(12, "0")}`;
const product = () => ({id: id(1), kind: "physical", currency: "UAH", exponent: 2, variants: [
  {id: id(2), sku: "ONE", sale_amount_minor: "9007199254740993", private_supplier_cost_minor: "991337"},
]});
const publication = () => ({format: "commerce.catalog.offer", version: 1, product_id: id(1), state: "published", offer_revision: "1", source_aggregate_version: "1", product: {...product(), variants: [{id: id(2), sku: "ONE", sale_amount_minor: "9007199254740993"}]}});

test("operator draft decoder preserves exact values and discards retained approved source", () => {
  const legacy = product(); delete legacy.kind;
  const decoded = privateProduct(legacy, id(1));
  assert.equal(decoded.legacy, true);
  assert.equal(decoded.product.kind, "");
  assert.equal(decoded.offer.state, "unpublished");
  const record = {format: "commerce.catalog.record", version: 2, draft: {...product(), kind: "digital", currency: "EUR", exponent: 0}, offer: {state: "published", offer_revision: "1", source_aggregate_version: "1", approved_source: product()}};
  const current = privateProduct(record, id(1));
  assert.equal(current.product.variants[0].sale_amount_minor, "9007199254740993");
  assert.equal(current.product.currency, "EUR");
  assert.equal(current.product.kind, "digital");
  assert.equal(Object.hasOwn(current.offer, "approved_source"), false);
  assert.equal(JSON.stringify(current).match(/991337/g).length, 1);
  assert.throws(() => privateProduct(record, id(3)));
  assert.throws(() => privateProduct({...record, version: 3}, id(1)));
  assert.throws(() => privateProduct({...legacy, kind: ""}, id(1)));
  assert.throws(() => privateProduct({...record, offer: {...record.offer, offer_revision: 1}}, id(1)));
  assert.throws(() => privateProduct({...record, draft: {...record.draft, exponent: null}}, id(1)));
});

test("listing uses only explicit approved envelope and never a private price", () => {
  assert.equal(publicSummary(product()), undefined, "legacy public data is not publication");
  assert.deepEqual(publicSummary(publication()), {state: "published", currency: "UAH", skus: ["ONE"], remaining: 0});
  const withdrawn = {...publication(), state: "withdrawn", offer_revision: "2"}; delete withdrawn.product;
  assert.deepEqual(publicSummary(withdrawn), {state: "withdrawn", skus: [], remaining: 0});
  for (const cost of ["991337", null]) {
    const bad = publication(); bad.product.variants[0].private_supplier_cost_minor = cost;
    assert.equal(publicSummary(bad), undefined);
  }
  for (const amount of ["01", "1e3", "9223372036854775808", null, 17]) {
    const bad = publication(); bad.product.variants[0].sale_amount_minor = amount;
    assert.equal(publicSummary(bad), undefined);
  }
  const exact = publication(); exact.product.variants[0].sale_amount_minor = "9223372036854775807";
  assert.ok(publicSummary(exact));
});

test("management SKU lookup follows cursors and keeps old approvals separate from draft summaries", async () => {
  const states = ["unpublished", "withdrawn", "published"];
  const client = {
    async list(_, {after}) {
      const index = Number(after ?? 0);
      return {items:[{recordId:id(index + 1)}], nextCursor:index < 2 ? String(index + 1) : undefined};
    },
    async read(_, recordId) {
      const index = Number(recordId.slice(-1)) - 1;
      const draft = {...product(), id:recordId};
      draft.variants[0].sku = "DRAFT-" + index;
      return {recordId, version:"3", publicData:index === 2 ? publication() : {},
        privateData:{format:"commerce.catalog.record", version:2, draft, offer:{state:states[index],
          offer_revision:index ? "2" : "0", source_aggregate_version:index ? "1" : "0"}}};
    },
  };
  for (const index of [0, 1, 2]) {
    const {items} = await browseProducts(client, "products", "draft-" + index);
    assert.deepEqual(items[0].draftSKUs, ["DRAFT-" + index]);
    assert.equal(JSON.stringify(items).includes("991337"), false);
    if (index === 2) assert.deepEqual(publicSummary(items[0].publicData).skus, ["ONE"]);
  }
});
