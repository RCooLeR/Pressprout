import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/menu-tree.ts", import.meta.url))], bundle:true, platform:"node", format:"esm", write:false});
const {moveMenuEntry} = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const node = (id, children = []) => ({id, label:id, children});
test("reorders using stable IDs and preserves nested payload", () => {
  const items = [node("a", [node("child")]), node("b"), node("c")];
  assert.deepEqual(moveMenuEntry(items,"a","c","after").map(item => item.id), ["b","c","a"]);
  assert.equal(items[0].children[0].label,"child");
  assert.deepEqual(moveMenuEntry(items,"a","b","inside")[0].children.map(item => item.id),["a"]);
});
test("rejects cycles, self drops and moves exceeding depth limit", () => {
  const items = [node("a", [node("b", [node("c", [node("d")])])]), node("e", [node("f")])];
  for (const args of [["a","c","inside"],["a","a","after"],["e","c","inside"],["missing","a","before"]]) assert.equal(moveMenuEntry(items,...args),items);
});
test("promotes a nested item beside a root and keeps the remaining tree", () => {
 const result = moveMenuEntry([node("a",[node("b"),node("c")]),node("d")],"b","d","before");
 assert.deepEqual(result.map(item => item.id),["a","b","d"]);
 assert.deepEqual(result[0].children.map(item => item.id),["c"]);
});
