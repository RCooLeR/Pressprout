import assert from "node:assert/strict";
import {test} from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

test("crawler readiness and corrected SEO copy cover every Desk locale", async () => {
  const namespace = "features/seo/crawler-readiness-messages";
  const source = await readFile(new URL("../src/features/seo/crawler-readiness-messages.ts", import.meta.url), "utf8");
  const keys = JSON.parse(source.split(`defineMessages("${namespace}", `)[1].split(", [seoMessages]")[0]);
  const locales = JSON.parse(await readFile(new URL("../src/desk-locales.json", import.meta.url), "utf8"));
  assert.equal(locales.length + 1, 30);
  for (const locale of locales) {
    const catalog = JSON.parse(await readFile(new URL(`../src/locales/${locale}.json`, import.meta.url), "utf8"));
    assert.deepEqual(Object.keys(catalog[namespace]), keys, locale);
    for (const key of keys) {
      assert.equal(typeof catalog[namespace][key], "string", `${locale}: ${key}`);
      assert.ok(catalog[namespace][key].trim(), `${locale}: ${key}`);
      assert.notEqual(catalog[namespace][key], key, `${locale}: silent English fallback`);
    }
    const seo = catalog["features/seo/seo-messages"];
    for (const key of ["Drafts requesting no indexing", "Empty uses the default robots rules. Sitemap lines are added after your rules."]) assert.ok(seo[key]?.trim(), `${locale}: ${key}`);
    assert.equal(Object.hasOwn(seo, "Hidden from search engines"), false);
    assert.equal(Object.hasOwn(seo, "Empty allows every crawler everything. Sitemap lines are added after your rules."), false);
  }
  const {outputFiles} = await build({bundle: true, format: "esm", write: false, jsx: "automatic", stdin: {
    contents: `export {seoFeature} from './features/seo';`,
    resolveDir: fileURLToPath(new URL("../src/", import.meta.url)),
  }});
  const {seoFeature} = await import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
  const screen = seoFeature.screens.find(screen => screen.id === "crawler-readiness");
  assert.ok(screen);
  assert.equal(screen.visible({capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]}), true);
  assert.equal(screen.visible({capabilities:["content"]}), false);
});
