import assert from "node:assert/strict";
import test from "node:test";
import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import { node, packedConsumer } from "./admin-sdk-consumer.mjs";

test(
  "independent tarball consumer typechecks and owns its complete React desk closure",
  { timeout: 180000 },
  async (t) => {
    const { dir, metadata } = await packedConsumer(t);
    assert.ok(metadata.files.every((file) => !file.path.startsWith("src/")), "tarball leaked sibling source");
    assert.ok(metadata.files.some((file) => file.path === "types/sdk-public.d.ts"));
    const manifest = JSON.parse(await readFile(join(dir, "web/admin-bundle.json"), "utf8"));
    assert.ok(manifest.files.some((file) => file.path === "admin.js"));
    assert.ok(manifest.files.some((file) => file.path.startsWith("chunks/workspace-")));
    assert.ok(
      manifest.files.every((file) =>
        !file.path.startsWith("chunks/") || /-[A-Z0-9]{8}\.js(?:\.LEGAL\.txt)?$/.test(file.path)
      ),
    );
    assert.deepEqual(manifest.owners, [{ ID: "commerce.catalog", Version: "0.1.0", Digest: "a".repeat(64) }]);
    assert.ok(manifest.spa_prefixes.includes("remote-mcp"), "direct OAuth consent links must open the Desk");
    assert.ok(manifest.spa_prefixes.includes("agents"), "direct agent and approval inbox links must open the Desk");
    assert.ok(manifest.spa_prefixes.includes("extensions/commerce/catalog/product-inspector"));
    const tree = JSON.parse(
      node([
        "--input-type=module",
        "-e",
        'import {createRequire} from "node:module";const require=createRequire(import.meta.url);const sdk=createRequire(import.meta.resolve("pressprout-admin/sdk"));console.log(JSON.stringify([require.resolve("react"),sdk.resolve("react")]));',
      ], dir),
    );
    assert.equal(tree[0], tree[1], "SDK resolved another React instance");
    const first = await readFile(join(dir, "web/admin.js"));
    assert.throws(() => node([join(dir, "build.mjs")], dir), /Command failed/);
    assert.deepEqual(await readFile(join(dir, "web/admin.js")), first, "second build overwrote deployment output");
  },
);
