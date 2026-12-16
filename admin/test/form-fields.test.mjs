import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({
  entryPoints: [fileURLToPath(new URL("../src/features/settings/form-fields.ts", import.meta.url))],
  bundle: true, platform: "node", format: "esm", write: false,
});
const {loadFormFields} = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

test("loads writable roots and static lists from the type definition after a retry", async t => {
  const fields = [
    {id: "text", kind: "text", parent_id: "00000000-0000-0000-0000-000000000000"},
    {id: "list", kind: "json", choice_list: true, choices: [{value: "one", label: "One"}]},
    {id: "nested", kind: "text", parent_id: "group"},
    {id: "dynamic", kind: "json", choice_list: true},
    {id: "raw", kind: "json"},
  ];
  let failed = false;
  t.mock.method(globalThis, "fetch", async path => {
    assert.equal(path, "/api/v1/types/example");
    if (failed) return Response.json({definition: {fields}});
    failed = true;
    return Response.json({title: "Unavailable"}, {status: 503});
  });
  await assert.rejects(loadFormFields("example"), /Unavailable/);
  assert.deepEqual(await loadFormFields("example"), fields.slice(0, 2));
});
