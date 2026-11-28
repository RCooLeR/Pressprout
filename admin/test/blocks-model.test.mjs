import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({
  stdin:{contents:`export * from "./src/features/editor/blocks/block-model.ts"; export * from "./src/features/editor/blocks/editor-mode.ts";`,
    resolveDir:fileURLToPath(new URL("../", import.meta.url)), loader:"ts"},
  bundle:true, platform:"node", format:"esm", write:false,
});
const model = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const {newBlock, patternBlocks, blockPatterns, duplicateBlock, transformBlock, transformTargets, documentOutline, blockText, matchesSearch,
  inserterItems, excerpt, rememberedMode, rememberMode, editorModeStorageKey} = model;

let counter = 0;
const makeID = () => `00000000-0000-4000-8000-${String(++counter).padStart(12, "0")}`;
const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const paragraph = (number, text) => ({id:id(number), type:"core.paragraph", version:1, attrs:{text}});
const heading = (number, text, level = 2) => ({id:id(number), type:"core.heading", version:1, attrs:{level, text}});
const runs = text => [{type:"text", text}];
const rich = (number, paragraphs, blockquote) => ({id:id(number), type:"core.rich-text", version:1,
  attrs:{document:{type:"doc", content:paragraphs.map(content => ({type:"paragraph", content}))}, ...(blockquote ? {blockquote:true} : {})}});
const list = (number, items, ordered = false) => ({id:id(number), type:"core.list", version:1,
  attrs:{ordered, items:items.map((text, index) => ({id:id(number * 100 + index), content:runs(text)}))}});

test("new blocks and patterns use native shapes and register their lists", () => {
  const created = newBlock("numbered-list", makeID);
  assert.equal(created.blocks[0].type, "core.list");
  assert.equal(created.blocks[0].attrs.ordered, true);
  assert.deepEqual(created.lists, [created.blocks[0].id]);
  assert.deepEqual(newBlock("heading", makeID).blocks[0].attrs, {level:2, document:{type:"doc", content:[{type:"paragraph"}]}});
  assert.deepEqual(newBlock("quote", makeID).blocks[0].attrs.blockquote, true);
  const row = newBlock("field-row", makeID, {field_id:id(1), row_id:id(2)});
  assert.deepEqual(row.fieldRows, [row.blocks[0].id]);
  for (const pattern of blockPatterns) {
    const blocks = patternBlocks(pattern, makeID);
    assert.equal(blocks.blocks.length, pattern.parts.length, pattern.key);
    assert.equal(new Set(blocks.blocks.map(block => block.id)).size, blocks.blocks.length);
    for (const listID of blocks.lists) assert.equal(blocks.blocks.find(block => block.id === listID).type, "core.list");
  }
  const steps = patternBlocks(blockPatterns.find(pattern => pattern.key === "numbered-steps"), makeID);
  assert.equal(steps.blocks[1].attrs.items.length, 3);
});

test("transforms keep the block ID and only offer what the format can hold", () => {
  const plain = paragraph(1, "Sow thinly\nThin later");
  assert.deepEqual(transformTargets(plain, "paragraph"), ["heading", "quote", "bulleted-list", "numbered-list"].filter(target => target !== "heading"),
    "a paragraph with a line break cannot become a heading");
  const single = paragraph(2, "Spacing");
  const asHeading = transformBlock(single, "paragraph", "heading", makeID);
  assert.deepEqual(asHeading.blocks, [{id:id(2), type:"core.heading", version:2, attrs:{level:2, document:{type:"doc", content:[{type:"paragraph", content:runs("Spacing")}]}}}]);
  const asList = transformBlock(plain, "paragraph", "bulleted-list", makeID);
  assert.equal(asList.blocks[0].id, id(1));
  assert.deepEqual(asList.blocks[0].attrs.items.map(item => item.content), [runs("Sow thinly"), runs("Thin later")]);
  assert.deepEqual(asList.lists, [id(1)]);
  const back = transformBlock(heading(3, "Depth", 4), "heading", "paragraph", makeID);
  assert.deepEqual(back.blocks, [{id:id(3), type:"core.paragraph", version:1, attrs:{text:"Depth"}}]);
  const quoted = transformBlock(heading(4, "Depth", 3), "heading", "quote", makeID);
  assert.equal(quoted.blocks[0].attrs.blockquote, true);

  const formatted = rich(5, [[{type:"text", text:"Bold", marks:[{type:"bold"}]}], runs("Plain")]);
  const split = transformBlock(formatted, "rich-text", "paragraph", makeID);
  assert.equal(split.blocks.length, 2, "each paragraph becomes a block");
  assert.equal(split.blocks[0].id, id(5));
  assert.equal(split.blocks[0].type, "core.rich-text", "formatting stays");
  assert.deepEqual(split.blocks[1].attrs, {text:"Plain"});
  assert.equal(transformTargets(formatted, "rich-text").includes("heading"), false, "two paragraphs cannot become one heading");

  const items = list(6, ["One", "Two"]);
  const toggled = transformBlock(items, "list", "numbered-list", makeID, items.attrs);
  assert.equal(toggled.blocks[0].attrs.ordered, true);
  assert.equal(toggled.blocks[0].attrs.items[0].id, items.attrs.items[0].id, "item IDs survive a style change");
  const unordered = {...items.attrs, ordered:true, start:3, type:"a", reversed:true};
  assert.deepEqual(Object.keys(transformBlock({...items, attrs:unordered}, "list", "bulleted-list", makeID, unordered).blocks[0].attrs).sort(), ["items", "ordered"]);
  const paragraphs = transformBlock(items, "list", "paragraph", makeID, items.attrs);
  assert.deepEqual(paragraphs.blocks.map(block => block.attrs.text), ["One", "Two"]);
  const nested = {ordered:false, items:[{id:id(700), content:runs("Parent"), list:{ordered:false, items:[{id:id(701), content:runs("Child")}]}}]};
  assert.deepEqual(transformTargets({...items, attrs:nested}, "list", nested), ["numbered-list"], "a nested list only changes style");
  assert.equal(transformBlock(single, "paragraph", "paragraph", makeID), undefined);
  assert.deepEqual(transformTargets({id:id(9), type:"core.image", version:1, attrs:{}}, "image"), []);
});

test("duplicates get new block and item IDs; rows, imports and extensions are not copied", () => {
  const items = list(7, ["One", "Two"]);
  const copy = duplicateBlock(items, "list", makeID);
  assert.notEqual(copy.blocks[0].id, items.id);
  assert.deepEqual(copy.lists, [copy.blocks[0].id]);
  assert.equal(new Set([...items.attrs.items, ...copy.blocks[0].attrs.items].map(item => item.id)).size, 4);
  assert.equal(items.attrs.items[0].id, id(700), "the original keeps its IDs");
  for (const kind of ["field-row", "source", "extension"]) assert.equal(duplicateBlock({id:id(8), type:"x.y", version:1, attrs:{}}, kind, makeID), undefined);
});

test("the outline counts words and flags skipped heading levels", () => {
  const items = list(10, ["Water daily", "Feed weekly"]);
  const outline = documentOutline([
    {block:paragraph(11, "A seed packet tells you when to sow."), kind:"paragraph"},
    {block:heading(12, "Spacing"), kind:"heading"},
    {block:heading(13, "Depth", 4), kind:"heading"},
    {block:items, kind:"list", list:items.attrs},
  ]);
  assert.equal(outline.words, 8 + 1 + 1 + 4);
  assert.equal(outline.minutes, 1);
  assert.deepEqual(outline.headings.map(entry => [entry.text, entry.level, entry.skipped]), [["Spacing", 2, false], ["Depth", 4, true]]);
  assert.equal(blockText({id:id(14), type:"core.image", version:1, attrs:{version_id:id(15), alt:"Packet", caption:"Spring"}}, "image"), "Spring");
  assert.equal(excerpt("word ".repeat(30)).length, 48);
});

test("the inserter search matches translated names, English names and keywords without accents", () => {
  const find = (query, translate = key => key) => inserterItems.filter(item => matchesSearch(query, [translate(item.label), item.label, ...item.keywords])).map(item => item.key);
  assert.deepEqual(find("photo"), ["image"]);
  assert.deepEqual(find("UL"), ["bulleted-list"]);
  assert.deepEqual(find("cytat", key => key === "Quotation" ? "Cytat" : key), ["quote"]);
  assert.deepEqual(find("zażółć"), []);
  assert.ok(matchesSearch("zazolc", ["Zażółć"]));
});

test("the editor choice is remembered per article in this browser", () => {
  const store = new Map();
  globalThis.localStorage = {getItem:key => store.get(key) ?? null, setItem:(key, value) => store.set(key, value)};
  assert.equal(rememberedMode(id(1)), undefined);
  rememberMode(id(1), "block");
  rememberMode(id(2), "classic");
  rememberMode("", "block");
  assert.equal(rememberedMode(id(1)), "block");
  assert.equal(rememberedMode(id(2)), "classic");
  store.set(editorModeStorageKey, "not json");
  assert.equal(rememberedMode(id(1)), undefined);
  delete globalThis.localStorage;
});
