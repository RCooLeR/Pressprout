import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Ordering, filtering, parent choices and paging of a taxonomy screen, and its address helpers,
// without a browser.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"node", write:false, stdin:{
  contents:`export * from './features/taxonomies/term-tree';
    export {archivePath, canonicalLocale, isTermID, termArticlesHref, termEditHref, termListHref, taxonomyDescriptors} from './features/taxonomies/taxonomies';`,
  resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const tree = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const term = (term_id, label, extra = {}) => ({term_id, label, slug:label.toLowerCase(), ...extra});
const terms = [
  term("a", "Soil", {count:4}),
  term("b", "Compost", {parent_id:"a", count:2}),
  term("c", "Growing", {count:9}),
  term("d", "Seeds", {parent_id:"c", count:1}),
  term("e", "Tomatoes", {parent_id:"d", count:0, description:"Heirloom tomato notes"}),
  term("f", "orphan", {parent_id:"gone"}),
];
const names = rows => rows.map(row => `${"-".repeat(row.depth)}${row.term.label}`);

test("hierarchical name order nests children under parents and keeps orphans", () => {
  assert.deepEqual(names(tree.orderTerms(terms, tree.defaultTermOrder, "en", true)),
    ["Growing", "-Seeds", "--Tomatoes", "orphan", "Soil", "-Compost"]);
  assert.deepEqual(names(tree.orderTerms(terms, {key:"name", direction:"desc"}, "en", true)),
    ["Soil", "-Compost", "orphan", "Growing", "-Seeds", "--Tomatoes"]);
});

test("other orders, flat taxonomies and searches list terms flat", () => {
  assert.deepEqual(names(tree.orderTerms(terms, {key:"count", direction:"desc"}, "en", true)),
    ["Growing", "Soil", "Compost", "Seeds", "orphan", "Tomatoes"]);
  assert.deepEqual(names(tree.orderTerms(terms, tree.defaultTermOrder, "en", false)),
    ["Compost", "Growing", "orphan", "Seeds", "Soil", "Tomatoes"]);
  assert.deepEqual(tree.filterTerms(terms, "  HEIRLOOM ", "en").map(item => item.term_id), ["e"]);
  assert.deepEqual(tree.filterTerms(terms, "co", "en").map(item => item.term_id), ["b"]);
  assert.equal(tree.filterTerms(terms, "", "en").length, terms.length);
});

test("partial language tags stay usable while typing and clearing a locale", () => {
  for (const tag of ["u", "uk-", "", "-", "uk", "uk-UA"]) {
    assert.deepEqual(tree.orderTerms([], tree.defaultTermOrder, tag, true), []);
    assert.equal(tree.orderTerms(terms, tree.defaultTermOrder, tag, true).length, terms.length);
    assert.equal(tree.filterTerms(terms, "compost", tag).length, 1);
  }
});

test("deep trees and non-finite page sizes do not overflow", () => {
  const chain = Array.from({length: 20000}, (_, i) => term(String(i), "Child", {parent_id: String(i-1)}));
  const rows = tree.orderTerms(chain, tree.defaultTermOrder, "uk", true);
  assert.equal(rows.at(-1).depth, chain.length-1);
  assert.equal(tree.subtreeOf(chain, "0").size, chain.length);
  for (const size of [NaN, Infinity, 0, -1]) {
    const page = tree.pageOf(rows, Infinity, size);
    assert.equal(page.page, rows.length);
    assert.deepEqual(page.rows, [rows.at(-1)]);
  }
});

test("a cycle read across two saves still lists every term once", () => {
  const cyclic = [term("x", "X", {parent_id:"y"}), term("y", "Y", {parent_id:"x"}), term("z", "Z")];
  const rows = tree.orderTerms(cyclic, tree.defaultTermOrder, "en", true);
  assert.deepEqual(rows.map(row => row.term.term_id).sort(), ["x", "y", "z"]);
});

test("a term and its descendants are never parent choices", () => {
  assert.deepEqual([...tree.subtreeOf(terms, "c")].sort(), ["c", "d", "e"]);
  assert.deepEqual(names(tree.parentChoices(terms, "en", tree.subtreeOf(terms, "d"))), ["Growing", "orphan", "Soil", "-Compost"]);
});

test("sort keys come from the address with safe defaults", () => {
  assert.deepEqual(tree.parseTermOrder(null, null), {key:"name", direction:"asc"});
  assert.deepEqual(tree.parseTermOrder("count", "desc"), {key:"count", direction:"desc"});
  assert.deepEqual(tree.parseTermOrder("label;drop", "sideways"), {key:"name", direction:"asc"});
});

test("pages clamp to the available range", () => {
  const rows = Array.from({length:5}, (_, index) => index);
  assert.deepEqual(tree.pageOf(rows, 2, 2), {rows:[2, 3], page:2, pageCount:3, total:5});
  assert.deepEqual(tree.pageOf(rows, 9, 2).rows, [4]);
  assert.deepEqual(tree.pageOf(rows, Number.NaN, 2).page, 1);
  assert.deepEqual(tree.pageOf([], 1, 20), {rows:[], page:1, pageCount:1, total:0});
});

test("addresses keep the taxonomy, term and language", () => {
  const [category] = tree.taxonomyDescriptors;
  assert.equal(tree.termListHref(category, {locale:"uk", s:"", paged:undefined}), "/admin/taxonomies/category?locale=uk");
  assert.equal(tree.termEditHref(category, "00000000-0000-4000-8000-000000000001", "en"),
    "/admin/taxonomies/category/00000000-0000-4000-8000-000000000001?locale=en");
  assert.equal(tree.termArticlesHref("t", "uk"), "/admin/articles?category=t&lang=uk");
  assert.equal(tree.termArticlesHref("t", "uk", {published:true}), "/admin/articles?category=t&lang=uk&status=published");
  assert.equal(tree.archivePath("uk", "category", "кава"), "/_pressprout/terms/uk/category/%D0%BA%D0%B0%D0%B2%D0%B0");
  assert.equal(tree.canonicalLocale("EN-us"), "en-US");
  assert.equal(tree.canonicalLocale("not a locale"), undefined);
  assert.equal(tree.isTermID("00000000-0000-4000-8000-000000000001"), true);
  assert.equal(tree.isTermID("new"), false);
});
