import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
const {outputFiles}=await build({entryPoints:[fileURLToPath(new URL("../src/ai-insertion-values.ts",import.meta.url))],bundle:true,platform:"node",format:"esm",write:false});
const {prepareInsertionBody,captureInsertionBoundary,insertionBoundaryProblem,readInsertionProposal,applyInsertions}=await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id=n=>`10000000-0000-4000-8000-${String(n).padStart(12,"0")}`;
const block=n=>({id:id(n),type:"core.paragraph",version:1,attrs:{text:`Original${n}`}});
const doc={format:"pressprout.blocks",version:1,blocks:[block(1),block(2),{id:id(3),type:"vendor.opaque",version:7,attrs:{untouched:[1,2,3]}}],seo:{noindex:true}};
const proposal=readInsertionProposal({revision:4,blocks:[{kind:"paragraph",text:"First addition"},{kind:"heading",text:"Second addition"},{kind:"paragraph",text:"Declined"}]},4);

test("selected insertion preserves source order, opaque data, exact numbers and all existing IDs",()=>{
 const raw=JSON.stringify(doc).replace('"noindex":true','"noindex":true,"count":9223372036854775807');
 const body=prepareInsertionBody(raw),boundary=captureInsertionBoundary(body,`after:${id(1)}`);
 const edited=prepareInsertionBody(raw.replace('"untouched":[1,2,3]','"untouched":[1,2,3,4]'));
 let next=20;
 const result=applyInsertions(edited,boundary,proposal,[1,0],()=>id(next++));
 const actual=JSON.parse(result);
 assert.deepEqual(actual.blocks.map(b=>b.id),[id(1),id(20),id(21),id(2),id(3)]);
 assert.deepEqual(actual.blocks.slice(1,3).map(b=>b.attrs.text),["First addition","Second addition"]);
 assert.equal(actual.blocks[2].attrs.level,2);assert.deepEqual(actual.blocks[4].attrs.untouched,[1,2,3,4]);
 assert.match(result,/9223372036854775807/);assert.equal(actual.seo.noindex,true);
 assert.equal(body.blocks.length,3);
});

test("deleted, reordered or edited boundaries conflict, including additions at the end",()=>{
 for(const position of ["beginning","end",`after:${id(1)}`]){
  const boundary=captureInsertionBoundary(prepareInsertionBody(JSON.stringify(doc)),position);
  for(const mutate of [d=>d.blocks.reverse(),d=>d.blocks.push(block(9)),d=>d.blocks.shift()]){
   const changed=structuredClone(doc);mutate(changed);
   assert.ok(insertionBoundaryProblem(prepareInsertionBody(JSON.stringify(changed)),boundary));
  }
 }
 const body=prepareInsertionBody(JSON.stringify(doc)),boundary=captureInsertionBoundary(body,`after:${id(1)}`);
 for(const index of [0,1]){
  const changed=structuredClone(doc);changed.blocks[index].attrs.text="Manual adjacent edit";
  assert.match(insertionBoundaryProblem(prepareInsertionBody(JSON.stringify(changed)),boundary),/boundary changed/);
 }
});

test("beginning/end placement and nested identity collisions are handled without rewriting existing blocks",()=>{
 const nested=structuredClone(doc);nested.blocks[2].attrs.children=[{id:id(20),value:"Keep"}];
 const body=prepareInsertionBody(JSON.stringify(nested));let n=20;
 const result=JSON.parse(applyInsertions(body,captureInsertionBoundary(body,"beginning"),proposal,[0],()=>id(n++)));
 assert.equal(result.blocks[0].id,id(21));assert.deepEqual(result.blocks.slice(1),nested.blocks);
 const end=JSON.parse(applyInsertions(body,captureInsertionBoundary(body,"end"),proposal,[1],()=>id(99)));
 assert.equal(end.blocks.at(-1).attrs.level,2);
 assert.throws(()=>applyInsertions(body,captureInsertionBoundary(body,"end"),proposal,[0],()=>id(1)),/fresh block/);
 for(const selection of [[],[0,0],[-1],[99],[0.5]])assert.throws(()=>applyInsertions(body,captureInsertionBoundary(body,"end"),proposal,selection,()=>id(99)));
});

test("strict shared composition validation rejects scope mismatch, unknown shapes and excess text",()=>{
 for(const payload of [{revision:3,blocks:proposal.blocks},{revision:4,title:"No title",blocks:proposal.blocks},{revision:4,blocks:[]},{revision:4,blocks:[{type:"paragraph",text:"Wrong"}]},{revision:4,blocks:[{kind:"heading",text:"Wrong\nline"}]},{revision:4,blocks:[{kind:"paragraph",text:"x".repeat(8193)}]}])assert.throws(()=>readInsertionProposal(payload,4));
 for(const body of ["{","[]",JSON.stringify({...doc,blocks:[block(1),block(1)]})])assert.throws(()=>prepareInsertionBody(body));
});

test("large opaque documents and native size/block limits stay bounded",()=>{
 const large={...doc,blocks:Array.from({length:1000},(_,i)=>block(i+1)),opaque:Array(100000).fill(1)};
 const body=prepareInsertionBody(JSON.stringify(large));assert.equal(body.blocks.length,1000);
 assert.throws(()=>applyInsertions(body,captureInsertionBoundary(body,"end"),proposal,[0],()=>id(9999)),/1000 blocks/);
 const almost={...doc,padding:"x".repeat(2*1024*1024-JSON.stringify(doc).length-20)};
 const prepared=prepareInsertionBody(JSON.stringify(almost));let fresh=100;assert.throws(()=>applyInsertions(prepared,captureInsertionBoundary(prepared,"end"),proposal,[0,1],()=>id(fresh++)),/2 MiB/);
});


test("pretty editor whitespace does not consume the compact native body budget",()=>{
 const near={...doc,padding:""};
 near.padding="x".repeat(2*1024*1024-Buffer.byteLength(JSON.stringify(near))-64);
 const compact=JSON.stringify(near),pretty=JSON.stringify(near,null,2);
 assert.ok(Buffer.byteLength(compact)<2*1024*1024);
 assert.ok(Buffer.byteLength(pretty)>2*1024*1024);
 const prepared=prepareInsertionBody(pretty);
 assert.equal(prepared.blocks.length,3);
 assert.equal(prepared.doc.padding,near.padding);
 const invalid={...near,padding:near.padding+"x".repeat(100)};
 assert.throws(()=>prepareInsertionBody(JSON.stringify(invalid,null,2)),/2 MiB/);
});


test("boundary guards ignore object key order but retain semantic formatting and exact numbers",()=>{
 const rich={id:id(2),type:"core.rich-text",version:1,attrs:{document:{type:"doc",content:[{type:"paragraph",content:[{type:"text",text:"Kept",marks:[{type:"link",attrs:{href:"/guide"}},{type:"italic"}]}]}]},precision:0}};
 const source={...doc,blocks:[block(1),rich,block(3)]};
 const raw=JSON.stringify(source).replace('"precision":0','"precision":9223372036854775807');
 const prepared=prepareInsertionBody(raw),boundary=captureInsertionBoundary(prepared,`after:${id(1)}`);
 const reorder=value=>Array.isArray(value)?value.map(reorder):value&&typeof value==="object"?Object.fromEntries(Object.entries(value).reverse().map(([key,child])=>[key,reorder(child)])):value;
 const reordered=JSON.stringify(reorder(source)).replace('"precision":0','"precision":9223372036854775807');
 assert.equal(insertionBoundaryProblem(prepareInsertionBody(reordered),boundary),"");
 const inserted=applyInsertions(prepareInsertionBody(reordered),boundary,proposal,[0],()=>id(99));
 assert.match(inserted,/9223372036854775807/);
 for(const mutate of [
  value=>value.blocks[1].attrs.document.content[0].content[0].marks[0].attrs.href="/other",
  value=>value.blocks[1].attrs.document.content[0].content[0].marks.reverse(),
  value=>value.blocks[1].attrs.document.content[0].content.push({type:"hardBreak"}),
 ]){
  const changed=structuredClone(source);mutate(changed);
  const changedRaw=JSON.stringify(changed).replace('"precision":0','"precision":9223372036854775807');
  assert.match(insertionBoundaryProblem(prepareInsertionBody(changedRaw),boundary),/boundary changed/);
 }
 assert.match(insertionBoundaryProblem(prepareInsertionBody(reordered.replace("9223372036854775807","9223372036854775806")),boundary),/boundary changed/);
});
