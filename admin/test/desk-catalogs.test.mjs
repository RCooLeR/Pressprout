import assert from "node:assert/strict";
import {readFile, readdir} from "node:fs/promises";
import test from "node:test";
import {sourceMessages, verify} from "../scripts/convert-catalogs.mjs";

// Desk texts stay English in code; translations live in src/locales and must name real messages.
// After merging a branch that adds strings the old way, run node scripts/convert-catalogs.mjs.
test("desk catalogs are converted and every translation names a catalog message", () => {
  assert.deepEqual(verify(), []);
});

// A built-in public language must cover the desk too. Sites can add their own partial packs.
test("shipped desk languages cover the English messages, variables and plural categories", async () => {
  const publicCatalogs = new URL("../../internal/i18n/locales/", import.meta.url);
  const locales = (await readdir(publicCatalogs)).filter(name => name.endsWith(".json") && name !== "en.json");
  const {defined} = sourceMessages();
  const variables = message => (message.match(/\{\w+\}/g) ?? []).sort();
  for (const file of locales) {
    const catalog = JSON.parse(await readFile(new URL("../src/locales/" + file, import.meta.url), "utf8"));
    const forms = new Intl.PluralRules(file.slice(0, -5)).resolvedOptions().pluralCategories;
    for (const [namespace, entries] of defined) {
      for (const [key, source] of entries) {
        const context = file + " / " + namespace + " / " + key;
        const value = catalog[namespace]?.[key];
        const check = (text, english) => {
          assert.ok(typeof text === "string" && text.trim(), context);
          assert.deepEqual(variables(text), variables(english), context);
        };
        if (typeof source === "string") check(value, source);
        else for (const form of forms) check(value?.[form], source[form] ?? source.other);
      }
    }
  }
});
