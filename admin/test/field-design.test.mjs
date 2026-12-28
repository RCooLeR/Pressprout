import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The article editor's design settings (kept in the body's "design" map, offered by the theme's design
// catalog) and the rules that lay out its fields: which repeaters are table lines, which fields are
// tiles, how a row is named, and which values a new article starts with.
const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, jsx:"automatic",
  define:{"process.env.NODE_ENV":'"production"'}, stdin:{
    contents:`export {readCatalog, designTarget, targetPresets, mergeDesign, readDesign, writeDesign, pruneDesign, cleanDesign, designSummary} from './features/editor/fields/design-model';
      export {inlineRows, isTileField, summaryText} from './features/editor/fields/field-parts';
      export {initialFieldValues} from './fields';
      export {withoutBlocks} from './blocks';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"ts"}});
const m = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const block = "019AC000-0000-7000-8000-000000000051";
const row = "019ac000-0000-7000-8000-000000000077";
const body = design => JSON.stringify({format:"pressprout.blocks", version:1, blocks:[{id:block, type:"core.paragraph", version:1, attrs:{text:"One"}}],
  seo:{title:"Kept"}, ...(design ? {design} : {})});
const catalog = {palette:[{key:"forest", label:"Forest", value:"#1f4d38"}], spacing:["m", "l"], font_sizes:["l"], responsive:true,
  blocks:{supports:["background", "padding", "shadow"]}, layouts:{banner:{supports:["elements"], elements:[{key:"title", label:"Title"}]}, "*":{supports:["padding"]}},
  repeaters:{page_sections:{supports:["background", "margin"]}, "*":{supports:["anchor"]}}};

test("the catalog keeps known settings and targets fall back to the layout wildcard", () => {
  const read = m.readCatalog(catalog);
  assert.deepEqual(read.blocks.supports, ["background", "padding"]);
  assert.equal(m.readCatalog(undefined), undefined);
  assert.deepEqual(m.designTarget(read).supports, ["background", "padding"]);
  assert.deepEqual(m.designTarget(read, "banner").elements, [{key:"title", label:"Title"}]);
  assert.deepEqual(m.designTarget(read, "quote").supports, ["padding"]);
  assert.equal(m.designTarget({layouts:{}}, "quote"), undefined);
  assert.equal(m.designTarget(undefined), undefined);
  // Repeaters are keyed by their field key and fall back to their own "*".
  assert.deepEqual(m.designTarget(read, "page_sections", "repeater").supports, ["background", "margin"]);
  assert.deepEqual(m.designTarget(read, "links", "repeater").supports, ["anchor"]);
  assert.equal(m.designTarget({repeaters:{}}, "links", "repeater"), undefined);
  assert.equal(m.designTarget(read, "banner", "repeater").supports[0], "anchor");
});

test("design settings are read by lowercase ID and written without touching the rest of the body", () => {
  const saved = body({[block]:{width:"wide"}, [row]:{padding:{top:"l"}}, bad:"no"});
  assert.deepEqual(m.readDesign(saved), {[block.toLowerCase()]:{width:"wide"}, [row]:{padding:{top:"l"}}});
  const written = JSON.parse(m.writeDesign(body(), row, {background:{color:"forest"}, padding:{top:"l", bottom:undefined}, text:{}}));
  assert.deepEqual(written.design, {[row]:{background:{color:"forest"}, padding:{top:"l"}}});
  assert.deepEqual(written.seo, {title:"Kept"});
  // Clearing the last choice removes the entry and then the map.
  assert.equal("design" in JSON.parse(m.writeDesign(m.writeDesign(body(), row, {width:"wide"}), row, {width:undefined})), false);
  assert.equal(m.writeDesign("{not json", row, {width:"wide"}), "{not json");
  assert.equal(m.cleanDesign({mobile:{padding:{}}, elements:{title:{}}}), undefined);
});

test("saving drops the design of blocks and rows that are gone", () => {
  const document = JSON.parse(body({[block.toLowerCase()]:{width:"wide"}, [row]:{width:"full"}, "019ac000-0000-7000-8000-000000000099":{width:"wide"}}));
  const pruned = m.pruneDesign(document, new Set([row.toUpperCase()]));
  assert.deepEqual(Object.keys(pruned.design).sort(), [block.toLowerCase(), row]);
  assert.equal("design" in m.pruneDesign(JSON.parse(body({"019ac000-0000-7000-8000-000000000099":{width:"wide"}})), new Set()), false);
  const untouched = JSON.parse(body());
  assert.equal(m.pruneDesign(untouched, new Set()), untouched);
});

test("a body without blocks keeps its excerpt, SEO fields and row design", () => {
  const list = "019ac000-0000-7000-8000-000000000052", fieldRow = "019ac000-0000-7000-8000-000000000053";
  const document = {...JSON.parse(body({[block.toLowerCase()]:{width:"wide"}, [row]:{width:"full"}})),
    list_blocks:[list], field_row_blocks:[fieldRow], excerpt:"Short", sticky:true};
  const emptied = JSON.parse(m.withoutBlocks(JSON.stringify(document)));
  // The blocks go with the lists that name some of them, which the server refuses without their blocks.
  assert.deepEqual(emptied, {format:"pressprout.blocks", version:1, blocks:[], seo:{title:"Kept"}, excerpt:"Short", sticky:true, design:document.design});
  assert.deepEqual(m.pruneDesign(emptied, new Set([row])).design, {[row]:{width:"full"}});
  // A body in another format holds none of these.
  assert.deepEqual(JSON.parse(m.withoutBlocks("[]")), {format:"pressprout.blocks", version:1, blocks:[]});
});

test("a closed module summarises its background, vertical padding and anchor", () => {
  assert.equal(m.designSummary({background:{color:"forest"}, padding:{top:"xl", bottom:"none"}, anchor:"adopt"}, catalog), "Forest · ↑XL ↓0 · #adopt");
  assert.equal(m.designSummary({padding:{bottom:"m"}}, catalog), "↓M");
  assert.equal(m.designSummary(undefined, catalog), "");
  const themed = m.readCatalog({...catalog, gradients:[{key:"sunrise", label:"Sunrise", value:"linear-gradient(90deg, #000000, #ffffff)"}],
    presets:{dark:{label:"Dark band", design:{background:{color:"forest"}}}}});
  assert.equal(m.designSummary({preset:"dark", background:{gradient:"sunrise", image:{version_id:"019ac000-0000-7000-8000-000000000078"}}}, themed),
    "Dark band · Sunrise · ▣");
});

test("presets, gradients and layout presentation come from the catalog, and a preset applies under the editor's settings", () => {
  const read = m.readCatalog({...catalog,
    gradients:[{key:"sunrise", label:"Sunrise", value:"linear-gradient(90deg, #000000, #ffffff)"}, {label:"No key"}],
    presets:{dark:{label:"Dark band", description:"Light on ink.", design:{background:{color:"ink"}, padding:{top:"l", bottom:"l"},
      elements:{title:{color:"mint", weight:700}}, mobile:{padding:{top:"m"}}}}, broken:{design:{}}},
    layouts:{banner:{supports:["background", "image", "elements"], elements:[{key:"title", label:"Title"}], presets:["dark", "missing"],
      description:"A wide band.", preview:"/api/v1/layouts/banner/preview?v=0123456789abcdef"}}});
  assert.deepEqual(read.gradients.map(gradient => gradient.key), ["sunrise"]);
  assert.deepEqual(Object.keys(read.presets), ["dark"]);
  const banner = m.designTarget(read, "banner");
  assert.deepEqual(banner.supports, ["background", "image", "elements"]);
  assert.equal(banner.description, "A wide band.");
  assert.equal(banner.preview, "/api/v1/layouts/banner/preview?v=0123456789abcdef");
  assert.deepEqual(m.targetPresets(read, banner).map(([key]) => key), ["dark"]);
  const image = {version_id:"019ac000-0000-7000-8000-000000000078"};
  const merged = m.mergeDesign(read.presets.dark.design, {preset:"dark", background:{image}, padding:{top:"xl"},
    elements:{title:{size:"2xl"}}, anchor:"adopt", mobile:{padding:{bottom:"none"}}});
  assert.deepEqual(m.cleanDesign(merged), {preset:"dark", background:{color:"ink", image}, padding:{top:"xl", bottom:"l"},
    elements:{title:{color:"mint", size:"2xl", weight:700}}, anchor:"adopt", mobile:{padding:{top:"m", bottom:"none"}}});
  assert.deepEqual(m.cleanDesign(m.mergeDesign(undefined, {width:"wide"})), {width:"wide"});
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

test("a new article starts with the plain editor defaults of its root fields, and nothing else", () => {
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const values = m.initialFieldValues([
    {id:id(1), key:"title", kind:"text", editor_default:"Hello"},
    {id:id(2), key:"plain", kind:"text"},
    {id:id(3), key:"flag", kind:"boolean", required:true},
    {id:id(4), key:"tags", kind:"json", choice_list:true, choices:[{value:"a", label:"A"}], editor_default:["a"]},
    {id:id(5), key:"rows", kind:"container", layout:"repeater"},
    {id:id(6), key:"inner", kind:"text", parent_id:id(5), editor_default:"Nested"},
    {id:id(7), key:"conditional", kind:"text", editor_default:"Later", conditional_defaults:[{when:[[{field_id:id(2), operator:"!=empty"}]], value:"Now"}]},
  ]);
  assert.deepEqual(values.map(value => [value.field_id, value.text_value ?? value.boolean_value ?? value.json_value]),
    [[id(1), "Hello"], [id(3), false], [id(4), ["a"]]]);
  assert.ok(values.every(value => value.state === "scalar" && value.parent_value_id === undefined));
});
