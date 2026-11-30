import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The classic editor holds core.image blocks as image nodes between its text blocks (wave 7).
const {outputFiles} = await build({
  stdin:{contents:`export {readClassicDocument, writeClassicDocument, canWriteClassicDocument} from "./src/classic-document.ts";`,
    resolveDir:fileURLToPath(new URL("../", import.meta.url)), loader:"ts"},
  bundle:true, platform:"node", format:"esm", write:false, logLevel:"silent", external:["@tiptap/*"],
});
const {readClassicDocument, writeClassicDocument, canWriteClassicDocument} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const paragraph = (number, text) => ({id:id(number), type:"core.paragraph", version:1, attrs:{text}});
const image = (number, attrs) => ({id:id(number), type:"core.image", version:1, attrs:{version_id:id(900 + number), alt:"", caption:"", ...attrs}});
let counter = 0;
const makeID = () => `00000000-0000-4000-8000-${String(++counter).padStart(12, "0")}`;

test("an image block opens in the classic editor as an image node and stays verbatim when untouched", () => {
  const blocks = [paragraph(1, "Intro"), image(2, {alt:"Seed packet", caption:"Spring"}), paragraph(3, "Tail")];
  const model = readClassicDocument(blocks);
  assert.ok(model);
  assert.deepEqual(model.document.content[1], {type:"image", attrs:{versionID:id(902), alt:"Seed packet", caption:"Spring", decorative:false}});
  const same = writeClassicDocument(structuredClone(model.document), model, makeID);
  assert.deepEqual(same.blocks, blocks);
});

test("edited, inserted and decorative images write core.image blocks", () => {
  const blocks = [paragraph(1, "Intro"), image(2, {alt:"Old", caption:""})];
  const model = readClassicDocument(blocks);
  const next = structuredClone(model.document);
  next.content[1].attrs.alt = "New alt";
  next.content.push({type:"image", attrs:{versionID:id(950), alt:"Ignored", caption:"Banner", decorative:true}});
  const written = writeClassicDocument(next, model, makeID);
  assert.deepEqual(written.blocks[0], blocks[0]);
  assert.deepEqual(written.blocks[1], {id:id(2), type:"core.image", version:1, attrs:{version_id:id(902), alt:"New alt", caption:""}});
  assert.equal(written.blocks[2].type, "core.image");
  assert.deepEqual(written.blocks[2].attrs, {version_id:id(950), alt:"", caption:"Banner", decorative:true});
  assert.ok(canWriteClassicDocument(next));
});

test("images the classic editor cannot hold keep the block editor", () => {
  for (const block of [
    image(2, {version_id:""}),
    image(2, {alt:"Text", decorative:true}),
    image(2, {extra:"data"}),
    {...image(2, {}), children:[]},
    {...image(2, {}), version:2},
    image(2, {alt:"a".repeat(2049)}),
  ]) assert.equal(readClassicDocument([paragraph(1, "Intro"), block]), undefined, JSON.stringify(block).slice(0, 120));
  assert.equal(canWriteClassicDocument({type:"doc", content:[{type:"image", attrs:{versionID:"nope", alt:"", caption:"", decorative:false}}]}), false);
});
