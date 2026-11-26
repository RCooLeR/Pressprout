import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/recovery-values.ts", import.meta.url))],
  bundle:true, platform:"node", format:"esm", write:false});
const {recoverValues} = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id = number => `10000000-0000-0000-0000-${String(number).padStart(12,"0")}`;
const row = (number, ordinal) => ({value_id:id(number), field_id:id(70), row_id:id(number + 30), ordinal, state:"container", kind:"container", layout:"repeater"});
const child = (number, parent, text) => ({value_id:id(number), field_id:id(71), parent_value_id:id(parent), state:"scalar", kind:"text", text_value:text});
const base = [row(1,0), child(11,1,"First"), row(2,1), child(12,2,"Second"), row(3,2), child(13,3,"Third")];
const change = (values, number, fields) => values.map(value => value.value_id === id(number) ? {...value, ...fields} : value);
const merge = (server, local, choices) => recoverValues(JSON.stringify(base), JSON.stringify(server), JSON.stringify(local), choices);

test("independent row payload edits merge with a shared explicit occurrence choice", () => {
  const server = change(change(base, 12, {text_value:"Second saved"}), 13, {text_value:"Third saved"}).reverse();
  const local = change(change(base, 11, {text_value:"First local"}), 12, {text_value:"Second local"});
  const choice = `value:${id(12)}`;
  const result = merge(server, local, new Set([choice]));
  assert.deepEqual(result.conflicts.map(conflict => conflict.key), [choice]);
  const values = JSON.parse(result.values);
  assert.equal(values.find(value => value.value_id === id(11)).text_value, "First local");
  assert.equal(values.find(value => value.value_id === id(12)).text_value, "Second saved");
  assert.equal(values.find(value => value.value_id === id(13)).text_value, "Third saved");
});

test("a single change in sibling order keeps another editor's row payload", () => {
  const moved = change(change(base, 1, {ordinal:1}), 2, {ordinal:0});
  const result = merge(moved, change(base, 11, {text_value:"Moved row payload"}));
  assert.deepEqual(result.conflicts, []);
  const values = JSON.parse(result.values);
  assert.equal(values.find(value => value.value_id === id(1)).ordinal, 1);
  assert.equal(values.find(value => value.value_id === id(11)).text_value, "Moved row payload");
});

test("different moves, edits to deleted rows and malformed topology fall back", () => {
  const swapFirst = change(change(base, 1, {ordinal:1}), 2, {ordinal:0});
  const swapLast = change(change(base, 2, {ordinal:2}), 3, {ordinal:1});
  const removed = base.slice(2);
  const edited = change(base, 11, {text_value:"Edited"});
  const duplicatePosition = change(base, 1, {ordinal:1});
  const recycledID = change(base, 1, {row_id:id(98)});
  const dangling = change(base, 11, {parent_value_id:id(98)});
  for (const [saved, local] of [[swapFirst,swapLast],[removed,edited],[duplicatePosition,edited],[recycledID,edited],[dangling,edited]]) {
    assert.equal(merge(saved, local), undefined);
  }
});

test("exact numbers and opaque members are retained", () => {
  const original = JSON.stringify(base).replace('"text_value":"First"', '"text_value":"First","opaque":{"int":9223372036854775807,"decimal":0.1234567890123456789}');
  const saved = original.replace('"text_value":"Second"','"text_value":"Saved"');
  const local = original.replace('"text_value":"Third"','"text_value":"Local"');
  const merged = recoverValues(original, saved, local);
  assert.match(merged.values, /"int": 9223372036854775807/);
  assert.match(merged.values, /"decimal": 0\.1234567890123456789/);
  assert.match(merged.values, /"text_value": "Saved"/);
  assert.match(merged.values, /"text_value": "Local"/);
});
