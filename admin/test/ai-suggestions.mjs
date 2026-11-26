import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/ai-suggestion-values.ts", import.meta.url))],
  bundle:true, platform:"node", format:"esm", write:false});
const {applySuggestion, matchingSuggestionField, readSuggestionChanges, suggestionFields, suggestionSourceTooLong} =
  await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id = "10000000-0000-4000-8000-000000000001";
const body = {format:"pressprout.blocks", version:1, blocks:[
  {id, type:"core.heading", version:1, attrs:{text:"Saved heading", level:2}},
  {id:"10000000-0000-4000-8000-000000000002", type:"wordpress.source", version:1, attrs:{html:"Private retained source"}},
  {id:"10000000-0000-4000-8000-000000000003", type:"core.rich-text", version:1, attrs:{document:{secret:"Rich text"}}},
], seo:{title:"Search title", noindex:true}, opaque:{number:1}};
const draft = {title:"Saved title", body:JSON.stringify(body)};

test("disclosure lists only plain native root fields and explicit SEO overrides", () => {
  const fields = suggestionFields(draft);
  assert.deepEqual(fields.map(field => field.field), ["title", "seo_title", "seo_description", "social_title", "social_description", "twitter_title", "twitter_description", `block:${id}`]);
  assert.equal(fields[2].value, "");
  assert.ok(!JSON.stringify(fields).includes("Private retained source"));
  assert.deepEqual(suggestionFields({title:"Historical", body:'[]'}), [{field:"title", label:"Title", value:"Historical"}]);
  assert.deepEqual(suggestionFields({title:"Broken", body:'{' }).map(field => field.field), ["title"]);
  const nested = structuredClone(body);
  nested.blocks[0].children = [nested.blocks[1]];
  assert.ok(!suggestionFields({...draft, body:JSON.stringify(nested)}).some(field => field.field.startsWith("block:")));
});

test("individual application preserves exact numbers and unrelated edits", () => {
  const field = suggestionFields(draft).find(field => field.field === `block:${id}`);
  const local = {...draft, title:"Local title", body:draft.body.replace('"number":1', '"number":9223372036854775807')};
  const next = applySuggestion(local, field, "Proposed heading");
  assert.equal(next.title, "Local title");
  assert.match(next.body, /9223372036854775807/);
  assert.equal(JSON.parse(next.body).blocks[0].attrs.text, "Proposed heading");
  assert.equal(JSON.parse(next.body).blocks[0].attrs.level, 2);
  const metadata = applySuggestion(next, suggestionFields(draft)[2], "New search description");
  assert.deepEqual(JSON.parse(metadata.body).seo, {title:"Search title", noindex:true, description:"New search description"});
});

test("plain and image guards ignore object key order while preserving semantic identity",()=> {
  const reorder=value=>Array.isArray(value) ? value.map(reorder) : value && typeof value==="object" ?
    Object.fromEntries(Object.entries(value).reverse().map(([key,child])=>[key,reorder(child)])) : value;
  const source=structuredClone(body);
  source.blocks.push({id:"10000000-0000-4000-8000-000000000004",type:"core.image",version:1,
    attrs:{version_id:"10000000-0000-4000-8000-000000000005",alt:"Image alt",caption:"Caption",decorative:false}});
  const saved={...draft,body:JSON.stringify(source)};
  const current={...draft,body:JSON.stringify(reorder(source))};
  const fields=suggestionFields(saved).filter(field=>field.field===`block:${id}` || field.field.endsWith(":alt"));
  for(const field of fields) assert.equal(matchingSuggestionField(current,field),true);
  const changed=structuredClone(source);changed.blocks[0].attrs.level=3;
  assert.equal(matchingSuggestionField({...draft,body:JSON.stringify(changed)},fields[0]),false);
  changed.blocks[3].attrs.version_id=id;
  assert.equal(matchingSuggestionField({...draft,body:JSON.stringify(changed)},fields[1]),false);
});

test("saved image text is independently reviewed and bound to immutable pixels and decorative status",()=> {
  const imageID="10000000-0000-4000-8000-000000000004";
  const versionID="10000000-0000-4000-8000-000000000005";
  const doc={...body,blocks:[{id:imageID,type:"core.image",version:1,attrs:{version_id:versionID,alt:"Saved alt",caption:"Saved caption"}}]};
  const saved={...draft,body:JSON.stringify(doc)};
  const fields=suggestionFields(saved);
  const alt=fields.find(field=>field.field===`block:${imageID}:alt`),caption=fields.find(field=>field.field===`block:${imageID}:caption`);
  assert.equal(alt.value,"Saved alt");assert.equal(caption.value,"Saved caption");
  const withAlt=applySuggestion(saved,alt,"Observed flower petals");
  const next=applySuggestion(withAlt,caption,"A close view");
  assert.deepEqual(JSON.parse(next.body).blocks[0].attrs,{version_id:versionID,alt:"Observed flower petals",caption:"A close view"});
  for (const mutate of [attrs=>attrs.version_id=id,attrs=>{attrs.decorative=true;attrs.alt="";}]) {
    const changed=structuredClone(doc);mutate(changed.blocks[0].attrs);
    assert.throws(()=>applySuggestion({...saved,body:JSON.stringify(changed)},caption,"Stale caption"),/field changed/);
  }
  const decorative=structuredClone(doc);decorative.blocks[0].attrs={version_id:versionID,alt:"",caption:"Caption",decorative:true};
  const offered=suggestionFields({...saved,body:JSON.stringify(decorative)});
  assert.equal(offered.some(field=>field.field.endsWith(":alt")),false);
  assert.equal(offered.some(field=>field.field.endsWith(":caption")),true);
  for (const [field,value] of [[alt,"г".repeat(1025)],[caption,"Bad\u0085control"],[caption,""]]) {
    assert.throws(()=>readSuggestionChanges({revision:3,changes:[{field:field.field,value}]},3,[field]));
  }
});

test("a full 1000-block document offers eligible roots and flags oversized source text", () => {
  const doc = structuredClone(body);
  doc.blocks = Array.from({length:1000}, (_, index) => ({id:`10000000-0000-4000-8000-${String(index).padStart(12,"0")}`,
    type:"core.paragraph", version:1, attrs:{text:index === 0 ? "г".repeat(4097) : "Small paragraph"}}));
  const fields = suggestionFields({...draft, body:JSON.stringify(doc)});
  assert.equal(fields.length, 1007);
  assert.equal(suggestionSourceTooLong(fields[7]), true);
  assert.equal(suggestionSourceTooLong(fields[8]), false);
  for (const level of [1, 7, "2", null]) {
    doc.blocks[0] = {...doc.blocks[0], type:"core.heading", attrs:{text:"Heading", level}};
    assert.equal(suggestionFields({...draft, body:JSON.stringify(doc)}).length, 1006);
  }
});

test("edited, deleted, recycled or duplicated fields reject stale suggestions", () => {
  const field = suggestionFields(draft).find(field => field.field === `block:${id}`);
  for (const mutate of [
    doc => doc.blocks[0].attrs.text = "Local edit",
    doc => doc.blocks[0].attrs.level = 3,
    doc => doc.blocks.shift(),
    doc => doc.blocks.push(structuredClone(doc.blocks[0])),
    doc => doc.blocks[0].type = "core.paragraph",
  ]) {
    const doc = structuredClone(body); mutate(doc);
    const local = {...draft, body:JSON.stringify(doc)};
    assert.equal(matchingSuggestionField(local, field), false);
    assert.throws(() => applySuggestion(local, field, "Overwrite"), /field changed/);
  }
});

test("response revision, selected field, duplicate and UTF-8 limits are checked", () => {
  const fields = suggestionFields(draft);
  const change = {field:"title", value:"Suggestion"};
  assert.deepEqual(readSuggestionChanges({revision:3, changes:[change]}, 3, fields), [change]);
  for (const payload of [
    {revision:2, changes:[change]}, {revision:3, changes:[{field:"body", value:"no"}]},
    {revision:3, changes:[change, change]}, {revision:3, changes:[{field:"seo_title", value:"г".repeat(129)}]},
    {revision:3, changes:[{field:`block:${id}`, value:"a".repeat(8193)}]},
    {revision:3, changes:[{field:"title", value:""}]}, {revision:3, changes:[{field:"title", value:"a\u0000"}]},
    {revision:3, changes:[{field:"seo_title", value:"Line\nbreak"}]},
    {revision:3, changes:[{field:"seo_description", value:"C1\u0085control"}]},
    {revision:3, changes:[{field:"seo_description", value:"Invalid\ud800surrogate"}]},
  ]) assert.throws(() => readSuggestionChanges(payload, 3, fields));
  assert.deepEqual(readSuggestionChanges({revision:3, changes:[{field:"seo_title", value:"Valid 🪴 title"}]}, 3, fields),
    [{field:"seo_title", value:"Valid 🪴 title"}]);
});


test("platform overrides disclose no fallback and apply independently without metadata loss", () => {
  const platform = ["social_title", "social_description", "twitter_title", "twitter_description"];
  const source = structuredClone(body);
  source.seo = {...source.seo, description:"Private search description", social_title:"Explicit social", twitter_description:"Explicit Twitter", nofollow:true, max_snippet:20};
  source.opaque = {number:1, extra:"Retain me"};
  const draft = {title:"Private title", body:JSON.stringify(source).replace('"number":1', '"number":9223372036854775807')};
  const fields = suggestionFields(draft).filter(field => platform.includes(field.field));
  assert.deepEqual(fields.map(({field,value}) => ({field,value})), [
    {field:"social_title",value:"Explicit social"},{field:"social_description",value:""},
    {field:"twitter_title",value:""},{field:"twitter_description",value:"Explicit Twitter"},
  ]);
  let working = draft;
  for (const field of fields) {
    const before = JSON.parse(working.body);
    working = applySuggestion(working,field,`Proposed ${field.field}`);
    const after = JSON.parse(working.body);
    assert.deepEqual(after.seo,{...before.seo,[field.field]:`Proposed ${field.field}`});
    assert.deepEqual(after.blocks,before.blocks);
    assert.deepEqual(after.opaque,before.opaque);
    assert.match(working.body,/9223372036854775807/);
    assert.equal(working.title,draft.title);
  }
  for (const field of fields) {
    const limit = field.field.endsWith("description") ? 512 : 256;
    assert.equal(suggestionSourceTooLong({...field,value:"x".repeat(limit)}),false);
    assert.equal(suggestionSourceTooLong({...field,value:"x".repeat(limit+1)}),true);
    for (const value of ["x".repeat(limit+1),"bad\nline","bad\tline","C1\u0085control","Invalid\ud800surrogate"]) {
      assert.throws(()=>readSuggestionChanges({revision:3,changes:[{field:field.field,value}]},3,[field]));
    }
    assert.throws(()=>readSuggestionChanges({revision:3,changes:[{field:"seo_title",value:"Other"}]},3,[field]));
  }
  const missing = {title:"Private title",body:JSON.stringify({format:"pressprout.blocks",version:1,blocks:[]})};
  assert.ok(suggestionFields(missing).filter(field=>platform.includes(field.field)).every(field=>field.value===""));
  const applied = applySuggestion(missing,suggestionFields(missing).find(field=>field.field==="twitter_title"),"Twitter only");
  assert.deepEqual(JSON.parse(applied.body).seo,{twitter_title:"Twitter only"});
});
