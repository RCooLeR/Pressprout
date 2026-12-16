import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// Document undo and redo, drop positions, the "/" query and saved pattern copies (block canvas, wave 7).
const {outputFiles} = await build({
  stdin:{contents:`export * from "./src/features/editor/blocks/document-history.ts"; export * from "./src/features/editor/blocks/drag-order.ts";
    export {slashQuery} from "./src/features/editor/blocks/block-model.ts";
    export {patternDocument, savedPatternBlocks} from "./src/features/editor/blocks/saved-patterns.ts";`,
    resolveDir:fileURLToPath(new URL("../", import.meta.url)), loader:"ts"},
  bundle:true, platform:"node", format:"esm", write:false, logLevel:"silent",
});
const model = await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const {historyStep, undoStep, redoStep, droppedAt, dropIndex, slashQuery, patternDocument, savedPatternBlocks} = model;

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const paragraph = (number, text) => ({id:id(number), type:"core.paragraph", version:1, attrs:{text}});
const list = (number, items) => ({id:id(number), type:"core.list", version:1,
  attrs:{ordered:false, items:items.map((text, index) => ({id:id(number * 100 + index), content:[{type:"text", text}]}))}});
const doc = (blocks, lists = [], rows = []) => ({blocks, lists, rows});
const texts = snapshot => snapshot.blocks.map(block => block.attrs.text ?? block.type);
const edit = (snapshot, number, text) => ({...snapshot, blocks:snapshot.blocks.map(block => block.id === id(number) ? {...block, attrs:{text}} : block)});

test("undoing a move restores the order and keeps text typed since", () => {
  const before = doc([paragraph(1, "A"), paragraph(2, "B"), paragraph(3, "C")]);
  const after = doc([before.blocks[1], before.blocks[0], before.blocks[2]]);
  const step = historyStep("move", before, after);
  assert.equal(step.changed.size, 0);
  const typed = edit(after, 3, "C edited");
  const undone = undoStep(step, typed);
  assert.deepEqual(texts(undone.document), ["A", "B", "C edited"]);
  const redone = redoStep(undone.step, undone.document);
  assert.deepEqual(texts(redone.document), ["B", "A", "C edited"]);
  assert.equal(historyStep("move", before, before), undefined, "no change, no step");
});

test("undoing an insert removes the new block, and redo brings it back with its text", () => {
  const before = doc([paragraph(1, "A"), paragraph(2, "B")]);
  const after = doc([before.blocks[0], paragraph(9, ""), before.blocks[1]]);
  const step = historyStep("insert", before, after);
  const typed = edit(edit(after, 9, "New text"), 2, "B edited");
  const undone = undoStep(step, typed);
  assert.deepEqual(texts(undone.document), ["A", "B edited"]);
  const redone = redoStep(undone.step, undone.document);
  assert.deepEqual(texts(redone.document), ["A", "New text", "B edited"]);
});

test("undoing a removal restores the block and its list registration", () => {
  const before = doc([paragraph(1, "A"), list(2, ["One", "Two"]), paragraph(3, "C")], [id(2)]);
  const after = doc([before.blocks[0], before.blocks[2]], []);
  const step = historyStep("remove", before, after);
  const undone = undoStep(step, after);
  assert.deepEqual(undone.document.blocks.map(block => block.id), [id(1), id(2), id(3)]);
  assert.deepEqual(undone.document.lists, [id(2)]);
  const redone = redoStep(undone.step, undone.document);
  assert.deepEqual(redone.document.blocks.map(block => block.id), [id(1), id(3)]);
  assert.deepEqual(redone.document.lists, []);
});

test("undoing a transform that kept the ID puts the original shape back", () => {
  const before = doc([paragraph(1, "One\nTwo")]);
  const transformed = {id:id(1), type:"core.list", version:1, attrs:{ordered:false, items:[{id:id(50), content:[{type:"text", text:"One"}]}]}};
  const after = doc([transformed], [id(1)]);
  const step = historyStep("transform", before, after);
  assert.deepEqual([...step.changed], [id(1)]);
  const undone = undoStep(step, after);
  assert.deepEqual(undone.document.blocks, [paragraph(1, "One\nTwo")]);
  assert.deepEqual(undone.document.lists, []);
  const redone = redoStep(undone.step, undone.document);
  assert.deepEqual(redone.document.blocks, [transformed]);
  assert.deepEqual(redone.document.lists, [id(1)]);
});

test("blocks that arrived from elsewhere after the step stay after their neighbour", () => {
  const before = doc([paragraph(1, "A"), paragraph(2, "B")]);
  const after = doc([before.blocks[0], paragraph(9, "Inserted"), before.blocks[1]]);
  const step = historyStep("insert", before, after);
  const later = doc([before.blocks[0], paragraph(7, "Assistant"), after.blocks[1], before.blocks[1]]);
  assert.deepEqual(texts(undoStep(step, later).document), ["A", "Assistant", "B"]);
});

test("drops land in the gap the pointer points at", () => {
  const box = (top, height) => ({getBoundingClientRect: () => ({top, height})});
  const items = [box(0, 40), box(40, 40), box(80, 40)];
  assert.equal(dropIndex(items, 10), 0);
  assert.equal(dropIndex(items, 70), 2);
  assert.equal(dropIndex(items, 200), 3);
  assert.equal(droppedAt(0, 2), 1, "a block moved down lands before the gap");
  assert.equal(droppedAt(2, 0), 0);
  assert.equal(droppedAt(1, 1), undefined, "dropping into its own gaps keeps it");
  assert.equal(droppedAt(1, 2), undefined);
});

test("the slash menu opens for a paragraph that holds only /words", () => {
  assert.equal(slashQuery(paragraph(1, "/"), "paragraph"), "");
  assert.equal(slashQuery(paragraph(1, "/head"), "paragraph"), "head");
  assert.equal(slashQuery(paragraph(1, "/two words"), "paragraph"), undefined);
  assert.equal(slashQuery(paragraph(1, "text /head"), "paragraph"), undefined);
  assert.equal(slashQuery(paragraph(1, "/head"), "heading"), undefined);
  const rich = {id:id(2), type:"core.rich-text", version:1, attrs:{document:{type:"doc", content:[{type:"paragraph", content:[{type:"text", text:"/list"}]}]}}};
  assert.equal(slashQuery(rich, "rich-text"), "list");
  const bold = {...rich, attrs:{document:{type:"doc", content:[{type:"paragraph", content:[{type:"text", text:"/list", marks:[{type:"bold"}]}]}]}}};
  assert.equal(slashQuery(bold, "rich-text"), undefined);
});

test("saved patterns keep registered lists and insert as copies with new IDs", () => {
  const saved = patternDocument([paragraph(1, "Intro"), list(2, ["One"])], [id(2), id(99)]);
  assert.deepEqual(saved, {format:"pressprout.blocks", version:1, blocks:[paragraph(1, "Intro"), list(2, ["One"])], list_blocks:[id(2)]});
  let counter = 0;
  const copy = savedPatternBlocks(saved, () => `00000000-0000-4000-8000-${String(++counter).padStart(12, "0")}`);
  assert.equal(copy.blocks.length, 2);
  assert.notEqual(copy.blocks[0].id, id(1));
  assert.notEqual(copy.blocks[1].attrs.items[0].id, id(200));
  assert.deepEqual(copy.lists, [copy.blocks[1].id]);
  assert.equal(copy.blocks[0].attrs.text, "Intro");
  assert.equal(savedPatternBlocks({format:"pressprout.blocks", version:1, blocks:[{id:id(3), type:"core.field-row", version:1, attrs:{}}]}, () => id(4)), undefined);
});

test("detaching after moving restores only the pin or its edited local copy and design", () => {
  const pin = {id:id(3), type:"core.section", attrs:{revision:1}};
  const original = {...doc([paragraph(1,"First"),pin]), design:{[id(3)]:{anchor:"pin"}}};
  const moved = {...original, blocks:[pin,original.blocks[0]]};
  const detached = {...doc([paragraph(4,"Hours"),list(5,["Sunday"]),original.blocks[0]],[id(5)]), design:{[id(4)]:{anchor:"hours"}}};
  const edited = {...edit(detached,4,"New hours"),design:{[id(4)]:{anchor:"edited"}}};
  const undoDetach = undoStep(historyStep("detach",moved,detached),edited);
  assert.deepEqual(undoDetach.document,moved);
  const undoMove = undoStep(historyStep("move",original,moved),undoDetach.document);
  assert.deepEqual(undoMove.document,original);
  const redoMove = redoStep(undoMove.step,undoMove.document);
  assert.deepEqual(redoStep(undoDetach.step,redoMove.document).document,edited);
});
