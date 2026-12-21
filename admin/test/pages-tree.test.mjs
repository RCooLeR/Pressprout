import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The page tree screen's model without a browser: nesting, placement after a move, language
// states, the section chain and the values a section's pages inherit.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"node", write:false, stdin:{
  contents:`export * from './features/pages/page-tree-model';
    export {moveNode} from './features/menus/ui/tree-moves';`,
  resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const model = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const node = (id, parent, items = []) => ({translation_group_id:id, parent_group_id:parent, ordinal:0, type_id:"page", items});
const flat = [node("home"), node("hcr", "home"), node("faq", "hcr"), node("method", "hcr"), node("about")];
const names = nodes => nodes.map(item => `${item.id}(${names(item.children)})`).join(" ");

test("the flat API list nests and a move reports its parent and position", () => {
  const tree = model.buildPageTree(flat);
  assert.equal(names(tree), "home(hcr(faq() method())) about()");
  const moved = model.moveNode(tree, "method", "up", model.maxPageTreeDepth);
  assert.deepEqual(model.placementOf(moved, "method"), {parent:"hcr", position:0});
  const out = model.moveNode(tree, "faq", "out", model.maxPageTreeDepth);
  assert.deepEqual(model.placementOf(out, "faq"), {parent:"home", position:1});
  assert.deepEqual(model.placementOf(tree, "about"), {parent:undefined, position:1});
  assert.equal(model.placementOf(tree, "gone"), undefined);
});

test("parent choices show the path and leave room for the new item", () => {
  const branch = Array.from({length:model.maxPageTreeDepth}, (_, index) => node(String(index + 1), index ? String(index) : undefined));
  const choices = model.placementParents(model.buildPageTree([...branch, node("other")]), data => data.translation_group_id);
  assert.deepEqual(choices.map(choice => choice.id), ["1", "2", "3", "4", "5", "6", "7", "other"]);
  assert.equal(choices[2].label, "1 › 2 › 3");
  assert.equal(choices.at(-1).label, "other");
});

test("each language has one state and pages are named in the chosen language", () => {
  assert.equal(model.languageState(undefined), "missing");
  assert.equal(model.languageState({draft_revision:2, published_revision:2}), "published");
  assert.equal(model.languageState({draft_revision:3, published_revision:2}), "changed");
  assert.equal(model.languageState({draft_revision:1}), "draft");
  assert.equal(model.languageState({draft_revision:1, scheduled:true}), "scheduled");
  assert.equal(model.languageState({draft_revision:1, published_revision:1, trashed:true}), "trash");
  const data = node("x", undefined, [{locale:"en", title:"Home"}, {locale:"uk", title:"Головна"}]);
  assert.equal(model.displayItem(data, "uk", "en").title, "Головна");
  assert.equal(model.displayItem(data, "de", "en").title, "Home");
});

test("pages inherit each section value from the nearest section that sets it", () => {
  const theme = {section_layouts:[{key:"campaign", label:"Campaign", token_set:"bold"}], token_sets:[{key:"bold", label:"Bold", values:{}}, {key:"dark", label:"Dark", values:{}}], tokens:[]};
  const sections = [
    {key:"hcr", root_group_id:"hcr", layout:"campaign", navigation:"menu", menu_key:"hcr-nav", type_ids:[], version:1},
    {key:"methods", root_group_id:"method", token_set:"dark", type_ids:[], version:1},
  ];
  const parents = model.parentMap(flat);
  const chain = model.sectionChain("method", parents, sections);
  assert.deepEqual(chain.map(section => section.key), ["methods", "hcr"]);
  const nested = model.effectiveSection(chain, theme);
  assert.deepEqual(nested.layout, {value:"campaign", source:{kind:"section", key:"hcr"}});
  assert.deepEqual(nested.tokenSet, {value:"dark", source:{kind:"section", key:"methods"}});
  assert.deepEqual(nested.navigation, {value:"menu", menuKey:"hcr-nav", source:{kind:"section", key:"hcr"}});
  const faq = model.effectiveSection(model.sectionChain("faq", parents, sections), theme);
  assert.deepEqual(faq.tokenSet, {value:"bold", source:{kind:"layout", key:"campaign"}});
  const outside = model.effectiveSection(model.sectionChain("about", parents, sections), theme);
  assert.deepEqual(outside.layout, {value:"", source:{kind:"theme"}});
  assert.equal(outside.navigation.value, "tree");
  const retired = model.effectiveSection([{key:"old", root_group_id:"about", layout:"retired", token_set:"gone", type_ids:[], version:1}], theme);
  assert.deepEqual([retired.layout.value, retired.tokenSet.value], ["", ""]);
});

test("section keys follow the server rule and suggestions are valid", () => {
  assert.equal(model.suggestSectionKey("Highly Cited Researchers 2024"), "highly-cited-researchers-2024");
  assert.equal(model.suggestSectionKey("Café — Ünïcode"), "cafe-unicode");
  assert.equal(model.suggestSectionKey("2024 report"), "section-2024-report");
  assert.equal(model.suggestSectionKey("Найцитованіші"), "");
  for (const key of ["hcr", "a-b-2", "x".repeat(48)]) assert.ok(model.validSectionKey(key), key);
  for (const key of ["", "Hcr", "-a", "a--b", "a-", "1a", "x".repeat(49)]) assert.ok(!model.validSectionKey(key), key);
});
