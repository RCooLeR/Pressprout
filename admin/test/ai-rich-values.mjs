import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles}=await build({stdin:{contents:'export * from "./src/ai-suggestion-values";export * from "./src/ai-rich-values";',
  resolveDir:fileURLToPath(new URL("..",import.meta.url)),loader:"ts"},bundle:true,platform:"node",format:"esm",write:false});
const {suggestionFields,applySuggestion,readSuggestionChanges,matchingSuggestionField,rebaseRichReview}=await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id="10000000-0000-4000-8000-000000000001";
const block={id,type:"core.rich-text",version:1,attrs:{document:{type:"doc",content:[{type:"paragraph",content:[
  {type:"text",text:" Leading ",marks:[{type:"bold"}]},{type:"hardBreak"},
  {type:"text",text:"Linked text",marks:[{type:"link",attrs:{href:"/guide?x=1#part",target:"_blank",rel:"xfn.internal"}},{type:"italic"}]},
  {type:"text",text:"Repeated",marks:[{type:"bold"}]},{type:"text",text:"Neighbor"},{type:"text",text:"Repeated",marks:[{type:"bold"}]},
  {type:"text",text:"   "},
]},{type:"paragraph",content:[{type:"text",text:"Last paragraph"}]}]}}};
const body={format:"pressprout.blocks",version:1,blocks:[block],seo:{title:"Keep metadata"}};
const draft={title:"Keep title",body:JSON.stringify(body)};
const offered=()=>suggestionFields(draft).filter(field=>field.rich);
const changed=mutate=>{const doc=structuredClone(body);mutate(doc.blocks[0]);return {...draft,body:JSON.stringify(doc)};};

test("rich fields use raw coordinates including breaks and preserve exact marks, URLs and neighbors",()=> {
  const fields=offered();
  assert.deepEqual(fields.map(field=>field.field),[0,2,3,4,5].map(run=>`block:${id}:rich:0:${run}`).concat(`block:${id}:rich:1:0`));
  assert.equal(fields[1].label,"Rich text 1, paragraph 1, text 3");
  const next=applySuggestion(draft,fields[1],"Revised linked words");
  const expected=structuredClone(body);expected.blocks[0].attrs.document.content[0].content[2].text="Revised linked words";
  assert.deepEqual(JSON.parse(next.body),expected);assert.equal(next.title,draft.title);
});

test("known accepted substitutions rebase remaining independent fields without allowing manual retargets",()=> {
  const fields=offered(),first=fields[0],second=fields[1];
  const next=applySuggestion(draft,first," Improved ");
  assert.equal(matchingSuggestionField(next,second),false);
  const rebased=rebaseRichReview(fields,first," Improved ");
  assert.equal(matchingSuggestionField(next,rebased[1]),true);
  const final=applySuggestion(next,rebased[1],"Updated link");
  assert.equal(JSON.parse(final.body).blocks[0].attrs.document.content[0].content[0].text," Improved ");
  for(const mutate of [
    block=>block.attrs.document.content[0].content[2].marks[0].attrs.href="/different",
    block=>block.attrs.document.content[0].content.splice(1,1),
    block=>block.attrs.document.content.reverse(),
    block=>{const nodes=block.attrs.document.content[0].content;[nodes[4],nodes[5]]=[nodes[5],nodes[4]];},
    block=>block.attrs.document.content[0].content[0].text="Manual neighbor edit",
  ]) assert.equal(matchingSuggestionField(changed(mutate),fields[2]),false);
});

test("object key ordering does not conflict while mark, link and paragraph array changes do",()=> {
  const reorder=value=>Array.isArray(value) ? value.map(reorder) : value && typeof value==="object" ?
    Object.fromEntries(Object.entries(value).reverse().map(([key,child])=>[key,reorder(child)])) : value;
  const current={...draft,body:JSON.stringify(reorder(body))};
  const selected=offered()[1];
  assert.equal(matchingSuggestionField(current,selected),true);
  const next=applySuggestion(current,selected,"Updated linked text");
  const expected=reorder(body);expected.blocks[0].attrs.document.content[0].content[2].text="Updated linked text";
  assert.deepEqual(JSON.parse(next.body),expected);
  const moved={...body,blocks:[{id:"10000000-0000-4000-8000-000000000002",type:"core.paragraph",version:1,attrs:{text:"Unrelated root block"}},block]};
  assert.equal(matchingSuggestionField({...draft,body:JSON.stringify(moved)},selected),true);
  for(const mutate of [
    block=>block.attrs.document.content[0].content[2].marks.reverse(),
    block=>block.attrs.document.content[0].content[2].marks[0].attrs.href="/changed",
    block=>block.attrs.document.content[0].content[2].marks[0].attrs.target="_self",
    block=>block.attrs.document.content[0].content[2].marks[0].attrs.rel="attachment",
    block=>block.attrs.document.content.reverse(),
  ]) assert.equal(matchingSuggestionField(changed(mutate),selected),false);
});

test("a wording change preserves a quotation and requires a fresh review if its format changes",()=> {
  const quoted=changed(block=>{block.attrs.blockquote=true;});
  const field=suggestionFields(quoted).find(field=>field.rich);
  assert.ok(field.label.startsWith("Quotation "));
  assert.equal(matchingSuggestionField(draft,field),false);
  assert.equal(JSON.parse(applySuggestion(quoted,field," Revised ").body).blocks[0].attrs.blockquote,true);
});

test("formatted headings offer individual rich runs and guard the heading level", () => {
  const heading = changed(block => {
    block.type = "core.heading";
    block.version = 2;
    block.attrs.level = 4;
    block.attrs.document.content.pop();
  });
  const fields = suggestionFields(heading).filter(field => field.field.startsWith(`block:${id}`));
  assert.deepEqual(fields.map(field => field.field), [0, 2, 3, 4, 5].map(run => `block:${id}:rich:0:${run}`));
  assert.equal(fields[1].label, "Heading 1, text 3");
  const expected = JSON.parse(heading.body);
  expected.blocks[0].attrs.document.content[0].content[2].text = "Updated heading link";
  assert.deepEqual(JSON.parse(applySuggestion(heading, fields[1], "Updated heading link").body), expected);
  const changedLevel = JSON.parse(heading.body);
  changedLevel.blocks[0].attrs.level = 5;
  assert.equal(matchingSuggestionField({...heading, body:JSON.stringify(changedLevel)}, fields[0]), false);
});

test("invalid rich shapes, duplicate block identities and non-text nodes are not offered",()=> {
  for(const mutate of [
    block=>block.attrs.document.content[0].content[0].marks.push({type:"bold"}),
    block=>block.attrs.document.content[0].content[2].marks[0].attrs.href="javascript:bad",
    block=>block.attrs.document.content[0].content[0].type="image",
  ]) assert.equal(suggestionFields(changed(mutate)).some(field=>field.rich),false);
  const duplicate={...body,blocks:[block,block]};
  assert.equal(suggestionFields({...draft,body:JSON.stringify(duplicate)}).some(field=>field.rich),false);
});

test("rich replies preserve Unicode boundary whitespace and refuse blank, multiline and oversized replacements",()=> {
  const field=offered()[0];
  for(const value of ["Trimmed", " Extra\nline "," Extra\rline "," Extra\u2028line ","   ",` ${"г".repeat(4096)} `]) {
    assert.throws(()=>readSuggestionChanges({revision:3,changes:[{field:field.field,value}]},3,[field]));
  }
  assert.deepEqual(readSuggestionChanges({revision:3,changes:[{field:field.field,value:" Revised "}]},3,[field]),[{field:field.field,value:" Revised "}]);
  const spaced=changed(block=>block.attrs.document.content[0].content[0].text="\u2002Original\t");
  const source=suggestionFields(spaced).find(field=>field.rich);
  assert.doesNotThrow(()=>applySuggestion(spaced,source,"\u2002New\t"));
  assert.throws(()=>applySuggestion(spaced,source,"New"));
});

test("the native ten-thousand-node budget includes paragraphs and shares one linear occurrence guard",()=> {
  const doc=structuredClone(body);doc.blocks[0].attrs.document.content=[{type:"paragraph",content:Array.from({length:9999},(_,index)=>({type:"text",text:`Segment ${index}`}))}];
  const many=suggestionFields({...draft,body:JSON.stringify(doc)}).filter(field=>field.rich);
  assert.equal(many.length,9999);assert.equal(new Set(many.map(field=>field.rich.block)).size,1);
  assert.equal(many.at(-1).field,`block:${id}:rich:0:9998`);
  doc.blocks[0].attrs.document.content[0].content.push({type:"text",text:"Over budget"});
  assert.equal(suggestionFields({...draft,body:JSON.stringify(doc)}).some(field=>field.rich),false);
});
