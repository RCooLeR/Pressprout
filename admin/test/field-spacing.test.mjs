import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The article editor's spacing choices (kept in the body's "spacing" map) and the rules that lay
// out its fields: which repeaters are table lines, which fields are tiles, how a row is named, and
// which values a new article starts with.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
  define:{"process.env.NODE_ENV":'"production"'}, stdin:{
    contents:`export {readSpacing, writeSpacing, pruneSpacing, themeSpacingSteps} from './features/editor/fields/spacing';
      export {inlineRows, isTileField, summaryText} from './features/editor/fields/field-parts';
      export {initialFieldValues} from './fields';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const m = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const block = "019AC000-0000-7000-8000-000000000051";
const row = "019ac000-0000-7000-8000-000000000077";
const body = spacing => JSON.stringify({format:"pressprout.blocks", version:1, blocks:[{id:block, type:"core.paragraph", version:1, attrs:{text:"One"}}],
  seo:{title:"Kept"}, ...(spacing ? {spacing} : {})});

test("the theme's steps come in scale order with none first, or not at all", () => {
  assert.deepEqual(m.themeSpacingSteps(["xl", "s", "m"]), ["none", "s", "m", "xl"]);
  assert.deepEqual(m.themeSpacingSteps(["none"]), []);
  assert.deepEqual(m.themeSpacingSteps(undefined), []);
  assert.deepEqual(m.themeSpacingSteps("m"), []);
});

test("spacing choices are read by lowercase ID and written without touching the rest of the body", () => {
  const saved = body({[block]:{top:"l"}, [row]:{bottom:"none", left:"m"}, bad:{top:"huge"}});
  assert.deepEqual(m.readSpacing(saved), {[block.toLowerCase()]:{top:"l"}, [row]:{bottom:"none"}});
  const written = JSON.parse(m.writeSpacing(body(), row, {top:"m"}));
  assert.deepEqual(written.spacing, {[row]:{top:"m"}});
  assert.deepEqual(written.seo, {title:"Kept"});
  // Clearing the last choice removes the map.
  assert.equal("spacing" in JSON.parse(m.writeSpacing(m.writeSpacing(body(), row, {top:"m"}), row, undefined)), false);
  assert.equal(m.writeSpacing("{not json", row, {top:"m"}), "{not json");
});

test("saving drops the spacing of blocks and rows that are gone", () => {
  const document = JSON.parse(body({[block.toLowerCase()]:{top:"l"}, [row]:{top:"m"}, "019ac000-0000-7000-8000-000000000099":{top:"s"}}));
  const pruned = m.pruneSpacing(document, new Set([row.toUpperCase()]));
  assert.deepEqual(Object.keys(pruned.spacing).sort(), [block.toLowerCase(), row]);
  const none = m.pruneSpacing(JSON.parse(body({"019ac000-0000-7000-8000-000000000099":{top:"s"}})), new Set());
  assert.equal("spacing" in none, false);
  const untouched = JSON.parse(body());
  assert.equal(m.pruneSpacing(untouched, new Set()), untouched);
});

test("a repeater of up to three simple fields is drawn as table lines unless its author chose a layout", () => {
  const repeater = (presentation) => ({id:"r", key:"r", kind:"container", layout:"repeater", ...(presentation ? {presentation} : {})});
  const text = {id:"t", key:"t", kind:"text"}, area = {id:"a", key:"a", kind:"text", text_editor:"textarea"};
  assert.equal(m.inlineRows(repeater(), [area]), true);
  assert.equal(m.inlineRows(repeater(), [text, text, text]), true);
  assert.equal(m.inlineRows(repeater(), [text, text, text, text]), false);
  assert.equal(m.inlineRows(repeater(), [text, {id:"i", key:"i", kind:"reference", reference_editor:"image"}]), false);
  assert.equal(m.inlineRows(repeater(), [{id:"h", key:"h", kind:"text", text_editor:"html_source"}]), false);
  assert.equal(m.inlineRows(repeater(), [{...text, conditions:[[{field_id:"x", operator:"==empty"}]]}]), false);
  assert.equal(m.inlineRows(repeater({row_layout:"block"}), [text]), false);
  assert.equal(m.inlineRows(repeater({row_layout:"table"}), [text, text, text, text]), true);
  assert.equal(m.inlineRows({id:"g", key:"g", kind:"container", layout:"group"}, [text]), false);
});

test("image fields are tiles and a row's summary is plain text", () => {
  assert.equal(m.isTileField({kind:"reference", reference_editor:"image"}), true);
  assert.equal(m.isTileField({kind:"reference", reference_editor:"image", reference_list:true, max_rows:1}), true);
  assert.equal(m.isTileField({kind:"reference", reference_editor:"image", reference_list:true}), false);
  assert.equal(m.isTileField({kind:"reference", reference_editor:"article"}), false);
  assert.equal(m.summaryText("  <p>Look <b>at</b>\n the   animals</p> "), "Look at the animals");
  assert.equal(m.summaryText("   "), undefined);
  assert.equal(m.summaryText("x".repeat(200)).length, 120);
});

test("a new article starts with the editor defaults of its root fields, and nothing else", () => {
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const values = m.initialFieldValues([
    {id:id(1), key:"title", kind:"text", editor_default:"Hello"},
    {id:id(2), key:"plain", kind:"text"},
    {id:id(3), key:"flag", kind:"boolean", required:true},
    {id:id(4), key:"tags", kind:"json", choice_list:true, choices:[{value:"a", label:"A"}], editor_default:["a"]},
    {id:id(5), key:"rows", kind:"container", layout:"repeater"},
    {id:id(6), key:"inner", kind:"text", parent_id:id(5), editor_default:"Nested"},
  ]);
  assert.deepEqual(values.map(value => [value.field_id, value.text_value ?? value.boolean_value ?? value.json_value]),
    [[id(1), "Hello"], [id(3), false], [id(4), ["a"]]]);
  assert.ok(values.every(value => value.state === "scalar" && value.parent_value_id === undefined));
});
