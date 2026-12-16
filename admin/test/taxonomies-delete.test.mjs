import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The WordPress-style term deletion texts: the confirmation counts the articles and menu items
// that change, and the notice says what changed. Also the permanent deletion's refusal reasons.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
  define:{"process.env.NODE_ENV":'"production"'}, stdin:{
    contents:`export {deskLocales, loadDeskLocale} from './desk-language-packs';
      export * from './features/taxonomies/term-delete';
      export {taxonomiesMessages} from './features/taxonomies/taxonomies-messages';
      export {trashMessages} from './features/content/trash-messages';
      export {purgeFailureReason, conflictMessage} from './features/content/library/library-actions';
      export {APIError} from './api';
      export {translateMessage} from './desk-language';
      export {catalogTranslation} from './desk-language-packs';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const lib = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
await Promise.all(lib.deskLocales.map(lib.loadDeskLocale));
const english = (key, values = {}) => key.replace(/\{(\w+)\}/g, (_, name) => String(values[name]));

test("the confirmation counts what changes, or says it in words without counts", () => {
  const one = [{label:"Seeds",kind:"category"}];
  const warning = " Saved custom fields and redirects from earlier archive addresses in this language will be deleted. Child categories move up one level only when the last translation of their parent is deleted.";
  assert.ok(lib.deletionQuestion(english, one, "English").endsWith(warning));
  assert.ok(lib.deletionQuestion(english, [{label:"Tea",kind:"tag"}], "English").endsWith("Saved custom fields and redirects from earlier archive addresses in this language will be deleted."));
  assert.equal(lib.deletionQuestion(english, one, "English", lib.noUsage),
    "Delete “Seeds” in English? No article or menu uses it in this language." + warning);
  assert.equal(lib.deletionQuestion(english, one, "English", {articles:3, published:1, menus:1, menu_items:2, schedules:0}),
    "Delete “Seeds” in English? Articles that get a new revision without it: 3 (live on the site: 1). Menu items removed: 2. Earlier revisions keep it." + warning);
  assert.equal(lib.deletionQuestion(english, one, "English", {articles:3, published:1, menus:1, menu_items:2, schedules:2}),
    "Delete “Seeds” in English? Articles that get a new revision without it: 3 (live on the site: 1). Menu items removed: 2. Earlier revisions keep it. " +
    "Scheduled publications that get a new version without it: 2." + warning);
  assert.match(lib.deletionQuestion(english, one, "English", {...lib.noUsage, schedules:1}), /Scheduled publications that get a new version without it: 1\./);
  assert.match(lib.deletionQuestion(english, one, "English", undefined), /removed from the articles and menus that use it/);
  const two = [...one, {label:"Soil",kind:"category"}];
  assert.ok(lib.deletionQuestion(english, two, "English").endsWith(warning));
  assert.equal(lib.deletionQuestion(english, two, "English", lib.totalUsage([{articles:2, published:2, menus:0, menu_items:0, schedules:1},
    {articles:1, published:0, menus:1, menu_items:1, schedules:2}])),
  "Delete the selected terms (2, English)? New article revisions without them: 3 (live on the site: 2). Menu items removed: 1. Earlier revisions keep them. Scheduled publications that get a new version without them: 3." + warning);
  assert.match(lib.deletionQuestion(english, two, "English", undefined), /removed from the articles and menus that use them/);
});

test("the notice adds what changed only when something did", () => {
  assert.equal(lib.deletionSummary(english, {articles:0, menu_items:0, schedules:0}), "");
  assert.equal(lib.deletionSummary(english, {articles:4, menu_items:1, schedules:0}), "Articles updated: 4. Menu items removed: 1.");
  assert.equal(lib.deletionSummary(english, {articles:4, menu_items:1, schedules:2}), "Articles updated: 4. Menu items removed: 1. Scheduled publications updated: 2.");
  assert.equal(lib.deletionSummary(english, {articles:0, menu_items:0, schedules:1}), "Scheduled publications updated: 1.");
});

test("every new deletion text has Ukrainian and Polish", () => {
  const keys = [...Object.keys(lib.trashMessages), ...Object.keys(lib.taxonomiesMessages).filter(key =>
    /revision|Menu items|stays:|Articles updated/.test(key))];
  assert.ok(keys.length >= 20);
  for (const key of keys) {
    assert.ok(lib.catalogTranslation("pl", key in lib.trashMessages ? lib.trashMessages : lib.taxonomiesMessages, key), `pl: ${key}`);
    const uk = (key in lib.trashMessages ? lib.trashMessages : lib.taxonomiesMessages)[key];
    for (const placeholder of key.match(/\{\w+\}/g) ?? []) assert.ok(uk.includes(placeholder), `uk keeps ${placeholder}: ${key}`);
  }
});

test("a blocked purge explains itself; other refusals read as conflicts", () => {
  const blocked = new lib.APIError(409, "Blocked", {type:"urn:pressprout:problem:content-purge-blocked", sections:1});
  assert.equal(lib.purgeFailureReason(blocked, "Try later"), "Try later");
  assert.equal(lib.purgeFailureReason(new lib.APIError(412, "stale"), "Try later"), lib.conflictMessage);
  assert.equal(lib.purgeFailureReason(new lib.APIError(403, "Operators only"), "Try later"), "Operators only");
});
