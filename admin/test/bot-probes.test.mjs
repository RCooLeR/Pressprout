import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

async function load(entry) {
  const {outputFiles} = await build({
    bundle: true,
    format: "esm",
    write: false,
    entryPoints: [fileURLToPath(new URL(entry, import.meta.url))],
  });
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("isBotProbePath flags scanner paths and keeps legitimate missing routes", async () => {
  const {isBotProbePath} = await load("../src/features/settings/bot-probes.ts");
  for (const probe of ["/wp-admin/install.php", "/wp-login.php", "/xmlrpc.php", "/.env", "/.git/config", "/backup.sql", "/archive.zip", "/wlwmanifest.xml",
    "/blog/wp-includes/wlwmanifest.xml", "/wordpress/wp-admin/setup-config.php", "/sitemap_index.xml", "/wp-json/wp/v2/users"]) {
    assert.equal(isBotProbePath(probe), true, `expected bot probe: ${probe}`);
  }
  for (const real of ["/privacy", "/en/docs/install", "/about-us", "/favicon.ico", "/blog/2026-update", "/sitemap.xml", "/docs/wp-migration"]) {
    assert.equal(isBotProbePath(real), false, `expected real route: ${real}`);
  }
});

test("extractCustomFieldText extracts readable copy from text custom fields and skips URLs and keys", async () => {
  const {extractCustomFieldText} = await load("../src/features/editor/seo-checks.ts");
  const values = JSON.stringify([
    {field_id: "1", value_id: "a", kind: "text", state: "scalar", text_value: "<h1>A familiar desk.</h1><p>Publishing tools built in.</p>"},
    {field_id: "2", value_id: "b", kind: "text", state: "scalar", text_value: "https://pressprout.org/docs"},
    {field_id: "3", value_id: "c", kind: "text", state: "scalar", text_value: "hero_primary"},
    {field_id: "4", value_id: "d", kind: "boolean", state: "scalar", boolean_value: true},
  ]);
  assert.deepEqual(extractCustomFieldText(values), ["A familiar desk. Publishing tools built in."]);
});
