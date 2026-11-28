import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The import stream reader and the byte and time formatting of the Tools screens, without a browser.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export {readImportLines} from './features/settings/import-api';
      export {formatBytes, formatRelative} from './features/settings/ui/parts';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"tsx",
  }, jsx:"automatic"});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("import lines are read as they arrive, including a line split across chunks", async () => {
  const {readImportLines} = await load();
  const first = '{"type":"progress","items":0}\n{"type":"progress","items":12}\n{"type":"rep';
  const one = readImportLines(first, 0);
  assert.deepEqual(one.lines, [{type:"progress", items:0}, {type:"progress", items:12}]);
  const rest = first + 'ort","items":20,"report":{"source_key":"k","outcomes":{"created":20},"published":0,"details":[],"omitted_details":0,"complete":true}}\n';
  const two = readImportLines(rest, one.offset);
  assert.equal(two.lines.length, 1);
  assert.equal(two.lines[0].type, "report");
  assert.equal(two.lines[0].report.outcomes.created, 20);
  assert.equal(two.offset, rest.length);
  assert.deepEqual(readImportLines(rest, two.offset).lines, []);
  assert.deepEqual(readImportLines("\n\r\n", 0).lines, []);
  assert.throws(() => readImportLines('{"type":"other","items":1}\n', 0), /unexpected import line/);
  assert.throws(() => readImportLines('{"type":"progress"}\n', 0), /unexpected import line/);
});

test("sizes and times read in the reader's language", async () => {
  const {formatBytes, formatRelative} = await load();
  assert.equal(formatBytes(950, "en"), "950 byte");
  assert.equal(formatBytes(18_400_000, "en"), "18.4 MB");
  assert.equal(formatBytes(1_200_000_000, "en"), "1.2 GB");
  assert.match(formatBytes(18_400_000, "uk"), /^18,4\sМБ$/);
  const now = new Date("2026-11-28T15:00:00Z");
  assert.equal(formatRelative(new Date("2026-11-28T02:00:00Z"), now, "en"), "13 hours ago");
  assert.equal(formatRelative(new Date("2026-11-27T15:00:00Z"), now, "en"), "yesterday");
  assert.equal(formatRelative(new Date("2026-11-28T14:59:30Z"), now, "en"), "30 seconds ago");
});
