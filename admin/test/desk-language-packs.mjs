import assert from "node:assert/strict";
import test from "node:test";
import {readdir} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

test("bundled Desk languages resolve region tags and use locale plural rules", async () => {
  const {outputFiles} = await build({bundle:true, format:"esm", write:false, stdin:{
    contents:`export {pickDeskLocale, deskPlural, definePlural, fillDeskMessage, loadDeskLocale} from './desk-language-packs';
      export {displayedArticleCount} from './workspace-messages';
      export {fieldCount} from './custom-field-messages';`,
    resolveDir:fileURLToPath(new URL("../src/",import.meta.url)),
  }});
  const {pickDeskLocale,deskPlural,definePlural,fillDeskMessage,loadDeskLocale,displayedArticleCount,fieldCount} = await import(
    "data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
  await Promise.all(["pl", "uk"].map(loadDeskLocale));
  assert.equal(pickDeskLocale(["invalid_tag","sw-KE","PL-pl"]),"pl");
  assert.equal(pickDeskLocale(["uk-UA","pl-PL"]),"uk");
  assert.equal(pickDeskLocale(["en-GB"]),"en");
  assert.equal(pickDeskLocale(["sw-KE"]),undefined);
  assert.equal(displayedArticleCount("pl",1),"Wyświetlono 1 artykuł");
  assert.equal(displayedArticleCount("pl",2),"Wyświetlono 2 artykuły");
  assert.equal(displayedArticleCount("pl",5),"Wyświetlono 5 artykułów");
  assert.equal(displayedArticleCount("pl",22),"Wyświetlono 22 artykuły");
  assert.equal(displayedArticleCount("uk",21),"Показано 21 статтю");
  assert.equal(fieldCount("pl",5,"row"),"5 wierszy");
  // A counted message no catalog translates uses English forms with the language's number format.
  assert.equal(deskPlural("pl",definePlural("test/plural",{one:"{count} draft",other:"{count} drafts"}),21),"21 drafts");
  assert.equal(deskPlural("uk",definePlural("test/plural",{one:"{count} draft",other:"{count} drafts"}),1200),"1\u00a0200 drafts");
  assert.equal(fillDeskMessage("{name} {count}",{name:"$& {count}",count:5}),"$& {count} 5");
});

test("desk languages come from the catalog files and fall back from region to language to English", async () => {
  const {outputFiles} = await build({bundle:true, format:"esm", write:false, stdin:{
    contents:`export {deskLocales, deskFallbackChain, deskLocaleReady, loadDeskLocale, languageName, formatDeskNumber, pickDeskLocale} from './desk-language-packs';
      export {deskTitle} from './desk-language';`,
    resolveDir:fileURLToPath(new URL("../src/",import.meta.url)), loader:"tsx",
  }, jsx:"automatic"});
  const desk = await import("data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
  const files = (await readdir(new URL("../src/locales/", import.meta.url))).filter(name => name.endsWith(".json")).map(name => name.slice(0, -5)).sort();
  assert.deepEqual([...desk.deskLocales], ["en", ...files]);
  assert.deepEqual(desk.deskFallbackChain("uk"), ["uk", "en"]);
  assert.deepEqual(desk.deskFallbackChain("uk-UA"), ["uk", "en"]);
  assert.deepEqual(desk.deskFallbackChain("fr-CA"), ["fr", "en"]);
  assert.equal(desk.pickDeskLocale(["uk-Cyrl-UA"]), "uk");
  assert.equal(desk.pickDeskLocale(["zh-TW", "pl"]), "zh");
  assert.equal(desk.pickDeskLocale(["fr-CA"]), "fr");
  assert.equal(desk.pickDeskLocale(["ar-EG"]), "ar");
  assert.equal(desk.pickDeskLocale(["ru-RU", "es-MX"]), "es");
  assert.equal(desk.pickDeskLocale(["ru"]), undefined);
  assert.equal(desk.pickDeskLocale(["fa-IR"]), "fa");
  assert.equal(desk.pickDeskLocale(["he-IL"]), "he");
  assert.equal(desk.deskLocaleReady("en"), true);
  assert.equal(desk.deskLocaleReady("uk"), false);
  await desk.loadDeskLocale("uk");
  assert.equal(desk.deskLocaleReady("uk"), true);
  assert.equal(desk.deskTitle("uk"), "Панель керування Pressprout");
  assert.equal(desk.deskTitle("en"), "Pressprout Admin");
  assert.equal(desk.languageName("uk"), "Українська");
  assert.equal(desk.languageName("pl"), "Polski");
  assert.equal(desk.formatDeskNumber("uk", 20000), "20 000");
});
