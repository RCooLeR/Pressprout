import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

test("bundled Desk languages resolve region tags and use locale plural rules", async () => {
  const {outputFiles} = await build({bundle:true, format:"esm", write:false, stdin:{
    contents:`export {pickDeskLocale, deskPlural, fillDeskMessage} from './desk-language-packs';
      export {displayedArticleCount} from './workspace-messages';
      export {fieldCount} from './custom-field-messages';`,
    resolveDir:fileURLToPath(new URL("../src/",import.meta.url)),
  }});
  const {pickDeskLocale,deskPlural,fillDeskMessage,displayedArticleCount,fieldCount} = await import(
    "data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
  assert.equal(pickDeskLocale(["invalid_tag","fr-CA","PL-pl"]),"pl");
  assert.equal(pickDeskLocale(["uk-UA","pl-PL"]),"uk");
  assert.equal(pickDeskLocale(["en-GB"]),"en");
  assert.equal(pickDeskLocale(["fr-CA"]),undefined);
  assert.equal(displayedArticleCount("pl",1),"Wyświetlono 1 artykuł");
  assert.equal(displayedArticleCount("pl",2),"Wyświetlono 2 artykuły");
  assert.equal(displayedArticleCount("pl",5),"Wyświetlono 5 artykułów");
  assert.equal(displayedArticleCount("pl",22),"Wyświetlono 22 artykuły");
  assert.equal(displayedArticleCount("uk",21),"Показано 21 статтю");
  assert.equal(fieldCount("pl",5,"row"),"5 wierszy");
  assert.equal(deskPlural("pl",{en:{one:"{count} draft",other:"{count} drafts"}},21),"21 drafts");
  assert.equal(fillDeskMessage("{name} {count}",{name:"$& {count}",count:5}),"$& {count} 5");
});
