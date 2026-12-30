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
