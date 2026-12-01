import assert from "node:assert/strict";
import test from "node:test";
import { build } from "esbuild";
import { fileURLToPath } from "node:url";
import { readFile } from "node:fs/promises";
const root = fileURLToPath(new URL("../", import.meta.url));
const { outputFiles } = await build({
  absWorkingDir: root,
  stdin: {
    contents:
      'export * from "./src/product-reference-client"; export {newBlock} from "./src/features/editor/blocks/block-model";',
    resolveDir: root,
  },
  bundle: true,
  platform: "node",
  format: "esm",
  write: false,
});
const model = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
const id = (n) => "10000000-0000-4000-8000-" + String(n).padStart(12, "0");
const owner = {
  package: { ID: "commerce.catalog", Version: "0.2.0", Digest: "a".repeat(64) },
  generation: "3",
  aggregates: ["commerce.catalog.products"],
  commands: [],
};

test("product context belongs to the exact authenticated site/actor and compiled owner", () => {
  const state = { siteId: id(1), actorId: id(2), modules: [owner] };
  assert.equal(model.productContext(state, id(1), id(2)).module, owner);
  assert.throws(() => model.productContext(state, id(3), id(2)));
  assert.throws(() => model.productContext(state, id(1), id(3)));
  assert.throws(() => model.productContext({ ...state, modules: [] }, id(1), id(2)));
});
test("native product references serialize only stable product identity and preserve opaque shapes", () => {
  const block = model.newBlock("product", () => id(4)).blocks[0];
  assert.deepEqual(block, { id: id(4), type: "commerce.product", version: 1, attrs: { product_id: "" } });
  assert.equal(model.productReferenceProblem(block), true);
  block.attrs.product_id = id(5);
  assert.equal(model.productReferenceProblem(block), false);
  for (
    const mutation of [
      (b) => b.attrs.price = "9",
      (b) => b.attrs.version = 3,
      (b) => b.children = [{}],
      (b) => b.attrs.product_id = "abcdef00-0000-4000-8000-000000000005".toUpperCase(),
    ]
  ) {
    const changed = structuredClone(block);
    mutation(changed);
    assert.equal(model.productReferenceProblem(changed), true);
  }
});
test("closed bounded summary pages accept empty filtered continuations and reject private or version fields", () => {
  assert.deepEqual(model.readProductTargets({ items: [], next_cursor: "opaque" }), {
    items: [],
    next_cursor: "opaque",
  });
  const page = { items: [{ record_id: id(5), label: "Approved SKU" }] };
  assert.deepEqual(model.readProductTargets(page), page);
  for (
    const invalid of [
      { ...page, version: 2 },
      { items: [{ ...page.items[0], private_data: { cost: 9 } }] },
      { items: [{ ...page.items[0], price: "9" }] },
      { items: [...page.items, ...page.items] },
      { items: [{ ...page.items[0], label: "x".repeat(257) }] },
      { items: [], next_cursor: "x".repeat(1025) },
    ]
  ) assert.throws(() => model.readProductTargets(invalid));
});
test("all shipped desk catalogs contain native product picker and insertion messages", async () => {
  const locales = JSON.parse(await readFile(new URL("../src/desk-locales.json", import.meta.url), "utf8"));
  for (const locale of locales) {
    const catalog = JSON.parse(await readFile(new URL("../src/locales/" + locale + ".json", import.meta.url), "utf8"));
    assert.equal(Object.keys(catalog["product-reference-picker"]).length, 8, locale);
    assert.ok(catalog["features/editor/blocks/block-editor-messages"]["Product reference"], locale);
    assert.ok(catalog["features/editor/blocks/block-editor-messages"]["Select an approved product offer."], locale);
    assert.ok(
      catalog["block-messages"]["Choose a product for each reference block or remove the empty block."],
      locale,
    );
  }
});
