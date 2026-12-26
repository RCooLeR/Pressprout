import test from "node:test";
import assert from "node:assert/strict";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";

async function loadSuggestSlug() {
  const bundled = await build({
    bundle: true,
    format: "cjs",
    platform: "node",
    write: false,
    jsx: "automatic",
    stdin: {
      contents: `export {suggestSlugFromTitle} from "./article";`,
      resolveDir: fileURLToPath(new URL("../src", import.meta.url)),
    },
  });
  const mod = {exports: {}};
  new Function("module", "exports", "require", bundled.outputFiles[0].text)(mod, mod.exports, () => ({}));
  return mod.exports.suggestSlugFromTitle;
}

test("suggestSlugFromTitle preserves letters across Latin, Cyrillic, Japanese, Korean, and Arabic scripts", async () => {
  const suggestSlugFromTitle = await loadSuggestSlug();
  assert.equal(suggestSlugFromTitle("Hello, World! 2026"), "hello-world-2026");
  assert.equal(suggestSlugFromTitle("Привіт, Світ — 2026!"), "привіт-світ-2026");
  assert.equal(suggestSlugFromTitle("特許レポート 2026年"), "特許レポート-2026年");
  assert.equal(suggestSlugFromTitle("한국어 제목 테스트"), "한국어-제목-테스트");
  assert.equal(suggestSlugFromTitle("   ---   "), "");
});
