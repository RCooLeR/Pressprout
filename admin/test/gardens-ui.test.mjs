import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({
  entryPoints: [fileURLToPath(new URL("../src/features/settings/permalinks.ts", import.meta.url))],
  bundle: true, platform: "node", format: "esm", write: false,
});
const permalinks = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

test("publicPathDisplay formats multi-garden paths in all styles with language codes and trailing slash", () => {
  const {publicPathDisplay, siteLanguagesForGarden} = permalinks;

  // Style 1 (language inside): /patents/ja/guide/
  const patents = {
    default: "en",
    locales: ["en", "ja", "zh-Hant-TW"],
    codes: {"zh-Hant-TW": "zh"},
    trailing_slash: true,
    garden: {full_address: "/patents", segments_before_language: 1},
  };
  assert.equal(publicPathDisplay("/", patents), "/patents/");
  assert.equal(publicPathDisplay("/guide", patents), "/patents/guide/");
  assert.equal(publicPathDisplay("/ja/guide", patents), "/patents/ja/guide/");
  assert.equal(publicPathDisplay("/zh-Hant-TW/guide", patents), "/patents/zh/guide/");

  // Style 0 (language first): /ja/spring/promo/
  const spring = {
    default: "en",
    locales: ["en", "ja"],
    trailing_slash: true,
    garden: {full_address: "/spring", segments_before_language: 0},
  };
  assert.equal(publicPathDisplay("/promo", spring), "/spring/promo/");
  assert.equal(publicPathDisplay("/ja/promo", spring), "/ja/spring/promo/");

  // Nested garden style 1 (language after parent): /patents/ja/awards/winner/
  const awards = {
    default: "en",
    locales: ["en", "ja"],
    trailing_slash: false,
    garden: {full_address: "/patents/awards", segments_before_language: 1},
  };
  assert.equal(publicPathDisplay("/", awards), "/patents/awards");
  assert.equal(publicPathDisplay("/ja/winner", awards), "/patents/ja/awards/winner");

  // siteLanguagesForGarden selects the matching garden's own languages and prefix
  const session = {
    site_languages: {default: "en", locales: ["en"], trailing_slash: true},
    gardens: [
      {garden_id: "g-main", full_address: "/", segments_before_language: 0, languages: {default: "en", locales: ["en"]}},
      {garden_id: "g-patents", full_address: "/patents", segments_before_language: 1, languages: {default: "en", locales: ["en", "ja"]}},
    ],
  };
  assert.equal(publicPathDisplay("/ja/doc", siteLanguagesForGarden(session, "g-patents")), "/patents/ja/doc/");
  assert.equal(publicPathDisplay("/about", siteLanguagesForGarden(session, "g-main")), "/about/");
});
