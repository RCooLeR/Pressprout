import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/ai-composition-values.ts", import.meta.url))],
  bundle:true, platform:"node", format:"esm", write:false});
const {applyComposition, compositionBodyProblem, readCompositionProposal} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id = "10000000-0000-4000-8000-000000000001";
const scope = {draft_id:id, type_id:"10000000-0000-4000-8000-000000000002", locale:"en-us"};
const payload = {...scope, requested_locale:scope.locale, locale:"en-US", title:"Proposed title",
  blocks:[{kind:"paragraph", text:"First paragraph\nwith a second line"}, {kind:"heading", text:"Second heading"}]};
const proposal = readCompositionProposal(payload, scope);
const document = {format:"pressprout.blocks", version:1, blocks:[{id, type:"core.paragraph", version:1, attrs:{text:"Local paragraph"}}],
  seo:{title:"Local metadata", noindex:true}};
const draft = {title:"", body:JSON.stringify(document)};
const nextID = number => `20000000-0000-4000-8000-${String(number).padStart(12,"0")}`;

test("composition binds the exact raw locale and form while accepting the server's canonical locale", () => {
  assert.equal(proposal.requested_locale, "en-us"); assert.equal(proposal.locale, "en-US");
  const privateScope = {...scope, locale:"x-editor"};
  assert.equal(readCompositionProposal({...payload, requested_locale:"x-editor", locale:"x-editor"}, privateScope).locale, "x-editor");
  for (const changed of [{draft_id:nextID(1)}, {type_id:nextID(1)}, {requested_locale:"en-US"}, {locale:""}, {locale:"en_US"}, {locale:"123"},
    {title:"Title\u2028line"}, {title:"г".repeat(513)}, {blocks:[]}, {blocks:Array(9).fill(payload.blocks[0])},
    {blocks:[{kind:"heading", text:"Line\nline"}]}, {blocks:[{kind:"heading", text:"Line\u2029line"}]},
    {blocks:[{kind:"paragraph", text:"Control\u0085text"}]}, {blocks:[{kind:"paragraph", text:"a".repeat(8193)}]},
    {blocks:[{kind:["paragraph"], text:"Coerced kind"}]}, {blocks:[{kind:"paragraph", text:"a", id}]},
    {blocks:Array(4).fill({kind:"paragraph", text:"a".repeat(8192)})}]) {
    assert.throws(() => readCompositionProposal({...payload, ...changed}, scope));
  }
});

test("selected blocks append in proposal order with fresh identities and retain exact unrelated data", () => {
  let count = 0;
  const local = {...draft, body:draft.body.replace('"noindex":true', '"noindex":true,"max_snippet":9223372036854775807')};
  const result = applyComposition(local, proposal, {title:true, blocks:[1,0]}, "", () => count++ === 0 ? id : nextID(count));
  assert.equal(result.draft.title, proposal.title);
  const body = JSON.parse(result.draft.body);
  assert.equal(body.blocks[0].attrs.text, "Local paragraph");
  assert.deepEqual(body.blocks.slice(1).map(block => block.type), ["core.paragraph", "core.heading"]);
  assert.equal(body.blocks[2].attrs.level, 2);
  assert.equal(new Set(body.blocks.map(block => block.id)).size, 3);
  assert.match(result.draft.body, /9223372036854775807/);
  assert.equal(body.seo.title, "Local metadata");
});

test("conflicting local title is preserved and title-only acceptance leaves body bytes unchanged", () => {
  const local = {...draft, title:"My local title"};
  const result = applyComposition(local, proposal, {title:true, blocks:[0]}, "", () => nextID(1));
  assert.equal(result.titleConflict, true); assert.equal(result.draft.title, local.title);
  const onlyTitle = applyComposition(draft, proposal, {title:true, blocks:[]}, "", () => {throw Error("No block identity needed");});
  assert.equal(onlyTitle.draft.body, draft.body);
  assert.throws(() => applyComposition(draft, proposal, {title:false, blocks:[0,0]}, "", () => nextID(1)));
});

test("invalid and full bodies reject append and keep the existing form intact", () => {
  for (const body of ["{", "[]", '{"format":"pressprout.blocks","version":1,"blocks":[{}]}']) {
    assert.ok(compositionBodyProblem(body, [proposal.blocks[0]]));
    assert.throws(() => applyComposition({...draft, body}, proposal, {title:true, blocks:[0]}, "", () => nextID(1)));
  }
  const full = {...document, blocks:Array.from({length:1000}, (_entry, index) =>
    ({id:nextID(index), type:"core.paragraph", version:1, attrs:{text:"Local"}}))};
  assert.match(compositionBodyProblem(JSON.stringify(full), [proposal.blocks[0]]), /1000 blocks/);
});

test("the compact 2 MiB boundary blocks append while allowing title-only acceptance", () => {
  const doc = structuredClone(document);
  doc.blocks[0].attrs.text = "";
  const overhead = Buffer.byteLength(JSON.stringify(doc));
  doc.blocks[0].attrs.text = "x".repeat(2 * 1024 * 1024 - overhead);
  const body = JSON.stringify(doc);
  assert.equal(Buffer.byteLength(body), 2 * 1024 * 1024);
  assert.match(compositionBodyProblem(body, [proposal.blocks[0]]), /2 MiB/);
  assert.throws(() => applyComposition({...draft, body}, proposal, {title:true, blocks:[0]}, "", () => nextID(1)), /2 MiB/);
  const result = applyComposition({...draft, body}, proposal, {title:true, blocks:[]}, "", () => nextID(1));
  assert.equal(result.draft.body, body); assert.equal(result.draft.title, proposal.title);
  doc.blocks[0].attrs.text = doc.blocks[0].attrs.text.slice(500);
  assert.equal(compositionBodyProblem(JSON.stringify(doc), [proposal.blocks[0]]), "");
});
