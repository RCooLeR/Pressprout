import test from "node:test";
import assert from "node:assert/strict";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";

async function loadDiffHelper() {
  const bundled = await build({
    bundle: true,
    format: "cjs",
    platform: "node",
    write: false,
    jsx: "automatic",
    stdin: {
      contents: `export {diffReadableFields} from "./history";`,
      resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
    },
  });
  const mod = {exports: {}};
  new Function("module", "exports", "require", bundled.outputFiles[0].text)(mod, mod.exports, () => ({}));
  return mod.exports.diffReadableFields;
}

test("diffReadableFields reports readable labels, container paths, and word-level diffs", async () => {
  const diffReadableFields = await loadDiffHelper();
  const fields = [
    {id: "f-hero", key: "hero", label: "Hero", kind: "container"},
    {id: "f-title", parent_id: "f-hero", key: "headline", label: "Headline", kind: "text"},
    {id: "f-rich", key: "summary", label: "Summary", kind: "text", text_editor: "html_source"},
    {id: "f-min", key: "minutes", label: "Reading minutes", kind: "integer"},
  ];
  const earlier = [
    {value_id: "v-hero", field_id: "f-hero", state: "container", kind: "container"},
    {value_id: "v-title", parent_value_id: "v-hero", field_id: "f-title", state: "scalar", kind: "text", text_value: "Over 5 million awarded grants"},
    {value_id: "v-rich", field_id: "f-rich", state: "scalar", kind: "text", text_value: "<p>Old <strong>summary</strong> text</p>"},
    {value_id: "v-min", field_id: "f-min", state: "scalar", kind: "integer", integer_value: 5},
  ];
  const other = [
    {value_id: "v-hero", field_id: "f-hero", state: "container", kind: "container"},
    {value_id: "v-title", parent_value_id: "v-hero", field_id: "f-title", state: "scalar", kind: "text", text_value: "Over 6 million awarded grants"},
    {value_id: "v-rich", field_id: "f-rich", state: "scalar", kind: "text", text_value: "<p>New <strong>summary</strong> text</p>"},
    {value_id: "v-min", field_id: "f-min", state: "scalar", kind: "integer", integer_value: 5},
  ];
  const changes = diffReadableFields(earlier, other, fields);
  assert.equal(changes.length, 2);
  assert.equal(changes[0].label, "Hero → Headline");
  assert.equal(changes[0].removed, "5");
  assert.equal(changes[0].added, "6");
  assert.equal(changes[1].label, "Summary");
  assert.equal(changes[1].removed, "Old");
  assert.equal(changes[1].added, "New");
});
