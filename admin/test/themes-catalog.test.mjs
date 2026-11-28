import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Appearance → Themes: releases grouped into themes, version order, names without screenshots,
// and the Site design model (block order overrides, change detection, contrast).
const load = async file => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL(file, import.meta.url))], bundle:true, platform:"node", format:"esm", write:false});
  return import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
};
const catalog = await load("../src/features/themes/themes-catalog.ts");
const model = await load("../src/features/themes/site-design-model.ts");

const release = (id, version, digit) => ({id, version, digest:digit.repeat(64)});

test("groups releases per theme, newest version first, with the active theme leading", () => {
  const archive10 = release("pressprout.archive", "1.10.0", "a");
  const archive2 = release("pressprout.archive", "1.2.0", "b");
  const layout = release("pressprout.layout", "2.0.0", "c");
  const starter = release("pressprout.starter", "1.0.0", "d");
  const missing = release("pressprout.removed", "3.0.0", "e");
  const entries = catalog.groupThemes([archive2, archive10, layout, starter], {generation:"4", active:layout, previous:archive2});
  assert.deepEqual(entries.map(entry => entry.id), ["pressprout.layout", "pressprout.archive", "pressprout.starter"]);
  assert.deepEqual(entries[1].releases.map(item => item.version), ["1.10.0", "1.2.0"]);
  assert.equal(entries[1].current, archive10);
  assert.equal(entries[1].previous, archive2);
  assert.equal(entries[0].active, layout);
  // An active release that is no longer installed stays visible.
  const orphan = catalog.groupThemes([starter], {generation:"1", active:missing, previous:null});
  assert.deepEqual(orphan.map(entry => entry.id), ["pressprout.removed", "pressprout.starter"]);
  assert.equal(orphan[0].current, missing);
});

test("orders versions numerically and recognises the site's generated designs", () => {
  assert.deepEqual(["1.2.0", "1.10.0", "0.9.9", "1.2.10"].sort(catalog.compareVersions), ["1.10.0", "1.2.10", "1.2.0", "0.9.9"]);
  const site = "10000000-0000-4000-8000-000000000010";
  assert.equal(catalog.visualThemeID(site), "pressprout-visual.s1000000000004000.s8000000000000010");
  assert.equal(catalog.visualThemeID(undefined), "");
  assert.equal(catalog.isVisualTheme(catalog.visualThemeID(site)), true);
  assert.equal(catalog.isVisualTheme("pressprout.starter"), false);
  assert.equal(catalog.groupThemes([release(catalog.visualThemeID(site), "1.2.3", "f")])[0].visual, true);
});

test("names themes without screenshots and splits template owners", () => {
  assert.equal(catalog.monogram("pressprout.archive-demo"), "AD");
  assert.equal(catalog.monogram("Starter"), "S");
  assert.equal(catalog.monogram("Field Notes Child"), "FN");
  assert.deepEqual(catalog.splitPackage("studio.fieldnotes@1.2.0"), {id:"studio.fieldnotes", version:"1.2.0"});
  assert.equal(catalog.matchesSearch(" notes ", "Field Notes", "studio.fieldnotes"), true);
  assert.equal(catalog.matchesSearch("archive", "Field Notes", undefined), false);
  assert.equal(catalog.matchesSearch("", "anything"), true);
});

test("site design keeps built-in block order as no override and detects changes", () => {
  const defaults = {accent:"#596b48", surface:"#faf8f2", text:"#262920", width:"reading", font:"sans", header:"title-tagline"};
  const moved = model.withOrder(defaults, "header", ["navigation", "identity"]);
  assert.deepEqual(moved.templates, {header:["navigation", "identity"]});
  assert.equal(model.designChanged(moved, defaults), true);
  const restored = model.withOrder(moved, "header", ["identity", "navigation"]);
  assert.equal("templates" in restored, false);
  assert.equal(model.designChanged(restored, defaults), false);
  assert.equal(model.designChanged({...defaults, parts:{header_copy:{en:"  "}}}, defaults), false);
  assert.equal(model.designChanged({...defaults, parts:{header_copy:{en:"News"}}}, defaults), true);
  assert.deepEqual(model.blockOrder(defaults, "archive"), ["title", "translations", "search", "results", "pagination"]);
});

test("contrast follows WCAG 2 relative luminance", () => {
  assert.equal(model.contrastRatio("#000000", "#ffffff").toFixed(1), "21.0");
  assert.equal(model.contrastRatio("#ffffff", "#ffffff").toFixed(1), "1.0");
  assert.equal(model.contrastRatio("#767676", "#ffffff").toFixed(2), "4.54");
});
