import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The tree moves behind the menus screen's drag and drop and its keyboard move buttons.
const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/features/menus/ui/tree-moves.ts", import.meta.url))], bundle:true, platform:"node", format:"esm", write:false});
const moves = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const node = (id, children = []) => ({id, label:id, children});
const shape = nodes => nodes.map(item => item.children.length ? [item.id, shape(item.children)] : item.id);

test("flattens and rebuilds a tree without losing payload", () => {
  const tree = [node("a", [node("b", [node("c")])]), node("d")];
  const flat = moves.flattenTree(tree);
  assert.deepEqual(flat.map(item => [item.node.id, item.depth]), [["a", 0], ["b", 1], ["c", 2], ["d", 0]]);
  assert.deepEqual(shape(moves.buildTree(flat)), [["a", [["b", ["c"]]]], "d"]);
  assert.equal(moves.buildTree(flat)[0].label, "a");
  assert.equal(moves.treeHeight(tree[0]), 3);
  assert.equal(moves.countNodes(tree), 4);
});

test("offers the WordPress keyboard moves that fit", () => {
  const tree = [node("a", [node("b"), node("c")]), node("d")];
  assert.deepEqual([...moves.availableMoves(tree, "a", 4)].sort(), ["down"]);
  assert.deepEqual([...moves.availableMoves(tree, "b", 4)].sort(), ["down", "out", "top"]);
  assert.deepEqual([...moves.availableMoves(tree, "c", 4)].sort(), ["out", "top", "under", "up"]);
  assert.deepEqual([...moves.availableMoves(tree, "d", 4)].sort(), ["top", "under", "up"]);
  // Under the previous sibling only while the subtree still fits the depth limit.
  const deep = [node("a", [node("b", [node("c")])]), node("d", [node("e", [node("f")])])];
  assert.equal(moves.availableMoves(deep, "d", 3).has("under"), false);
  assert.equal(moves.availableMoves(deep, "d", 4).has("under"), true);
  assert.equal(moves.availableMoves(deep, "missing", 4).size, 0);
});

test("moves up, down, under, out from under and to the top", () => {
  const tree = [node("a", [node("b"), node("c")]), node("d")];
  assert.deepEqual(shape(moves.moveNode(tree, "c", "up", 4)), [["a", ["c", "b"]], "d"]);
  assert.deepEqual(shape(moves.moveNode(tree, "a", "down", 4)), ["d", ["a", ["b", "c"]]]);
  assert.deepEqual(shape(moves.moveNode(tree, "c", "under", 4)), [["a", [["b", ["c"]]]], "d"]);
  assert.deepEqual(shape(moves.moveNode(tree, "d", "under", 4)), [["a", ["b", "c", "d"]]]);
  assert.deepEqual(shape(moves.moveNode(tree, "b", "out", 4)), [["a", ["c"]], "b", "d"]);
  assert.deepEqual(shape(moves.moveNode(tree, "c", "top", 4)), ["c", ["a", ["b"]], "d"]);
  assert.equal(moves.moveNode(tree, "a", "up", 4), tree, "an impossible move returns the same tree");
  assert.deepEqual(shape(tree), [["a", ["b", "c"]], "d"], "the input is not changed");
});

test("plans drops: gaps, allowed depths and the subtree travelling along", () => {
  const tree = [node("a", [node("b")]), node("c"), node("d")];
  const plan = moves.planDrop(tree, "a");
  assert.deepEqual(plan.rest.map(item => item.node.id), ["c", "d"]);
  assert.deepEqual(plan.block.map(item => item.node.id), ["a", "b"]);
  assert.equal(plan.height, 2);
  assert.deepEqual(moves.dropDepths(plan, 0, 4), {min:0, max:0});
  assert.deepEqual(moves.dropDepths(plan, 1, 4), {min:0, max:1});
  assert.deepEqual(moves.dropDepths(plan, 2, 4), {min:0, max:1});
  assert.equal(moves.dropDepths(plan, 1, 1), undefined, "a two-level block does not fit one level");
  assert.deepEqual(shape(moves.applyDrop(plan, 2, 1)), ["c", ["d", [["a", ["b"]]]]]);
  assert.deepEqual(shape(moves.applyDrop(plan, 1, 0)), ["c", ["a", ["b"]], "d"]);
  // A gap between a parent and its first child cannot take a shallower item: the child would change parents.
  const nested = [node("p", [node("q")]), node("x")];
  const lift = moves.planDrop(nested, "x");
  assert.deepEqual(moves.dropDepths(lift, 1, 4), {min:1, max:1});
  assert.deepEqual(shape(moves.applyDrop(lift, 1, 1)), [["p", ["x", "q"]]]);
});

test("updates and removes nodes by id anywhere in the tree", () => {
  const tree = [node("a", [node("b")]), node("c")];
  assert.equal(moves.updateNode(tree, "b", item => ({...item, label:"B"}))[0].children[0].label, "B");
  assert.deepEqual(shape(moves.removeNode(tree, "b")), ["a", "c"]);
  assert.deepEqual(moves.findPath(tree, "b"), [0, 0]);
  assert.equal(moves.nodeAt(tree, [0, 0]).id, "b");
});
