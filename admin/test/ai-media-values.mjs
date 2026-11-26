import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

const {outputFiles}=await build({entryPoints:[fileURLToPath(new URL("../src/ai-media-values.ts",import.meta.url))],bundle:true,platform:"node",format:"esm",write:false});
const {applyMediaProposal,imagePlacementOptions,imagePlacementWitness,inlineMediaProblem,inspectInlineBody,readMediaProposal}=await import(`data:text/javascript;base64,${Buffer.from(outputFiles[0].text).toString("base64")}`);
const id=number=>`10000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
const draft={featuredImage:id(1),body:JSON.stringify({format:"pressprout.blocks",version:1,seo:{title:"Local metadata"},
  blocks:[{id:id(2),type:"core.paragraph",version:1,attrs:{text:"My local paragraph"}}]})};
const proposal={revision:3,placement:"inline",image:{version_id:id(3),name:"Flower.jpg"}};
const description={alt:"An observed red flower",caption:"",decorative:false};

test("media replies bind saved revision and intended placement without inventing a match",()=> {
  assert.deepEqual(readMediaProposal({revision:3,placement:"inline"},3,"inline"),{revision:3,placement:"inline"});
  assert.deepEqual(readMediaProposal(proposal,3,"inline"),proposal);
  assert.equal(readMediaProposal({...proposal,image:{...proposal.image,name:"   "}},3,"inline").image.name,"   ");
  for (const value of [{...proposal,revision:2},{...proposal,placement:"featured"},{...proposal,image:{version_id:"bad",name:"x"}}]) {
    assert.throws(()=>readMediaProposal(value,3,"inline"));
  }
});

test("featured placement preserves the current body and rejects a concurrently changed cover",()=> {
  const featured={...proposal,placement:"featured"};
  assert.deepEqual(applyMediaProposal(draft,featured,draft.featuredImage,description,()=>id(4)),{...draft,featuredImage:id(3)});
  assert.throws(()=>applyMediaProposal({...draft,featuredImage:id(5)},featured,draft.featuredImage,description,()=>id(4)),/featured image changed/);
});

test("inline placement appends a fresh native image without replacing local text, cover or exact metadata",()=> {
  const local={...draft,body:draft.body.replace('"title":"Local metadata"','"title":"Local metadata","max_snippet":9223372036854775807')};
  let count=0;
  const next=applyMediaProposal(local,proposal,draft.featuredImage,description,()=>count++===0 ? id(2) : id(4));
  assert.equal(next.featuredImage,draft.featuredImage);assert.match(next.body,/9223372036854775807/);
  const doc=JSON.parse(next.body);
  assert.equal(doc.blocks[0].attrs.text,"My local paragraph");
  assert.deepEqual(doc.blocks[1],{id:id(4),type:"core.image",version:1,attrs:{version_id:id(3),alt:description.alt,caption:""}});
  assert.equal(inlineMediaProblem(draft,proposal,{...description,alt:""}).includes("alt text"),true);
  const decorative=applyMediaProposal(draft,proposal,draft.featuredImage,{alt:"",caption:"Visible caption",decorative:true},()=>id(4));
  assert.deepEqual(JSON.parse(decorative.body).blocks[1].attrs,{version_id:id(3),alt:"",caption:"Visible caption",decorative:true});
});

test("inline placement uses the current roots and preserves only the chosen boundary across edits",()=> {
  const doc=JSON.parse(draft.body);
  const [first]=doc.blocks;
  const secondID="10000000-0000-4000-8000-00000000000A";
  const second={...first,id:secondID,attrs:{text:"Another paragraph",nested:[{id:id(5),opaque:true}]}};
  doc.blocks=[first,second,{...first,id:id(3)}];
  const body=JSON.stringify(doc);
  const {ids,problem}=imagePlacementOptions(body);
  assert.equal(problem,"");
  assert.deepEqual(ids,[id(2),secondID.toLowerCase(),id(3)]);
  const position=`after:${id(2)}`;
  const witness=imagePlacementWitness(ids,position);
  const edited={...doc,blocks:[{...first,id:id(6)},{...first,attrs:{text:"Edited"}},second]};
  assert.equal(imagePlacementWitness(imagePlacementOptions(JSON.stringify(edited)).ids,position),witness);
  assert.notEqual(imagePlacementWitness([id(2),id(6),...ids.slice(1)],position),witness);
  assert.throws(()=>imagePlacementWitness(ids,`after:${id(5)}`),/anchor/);
  assert.throws(()=>imagePlacementWitness(ids,"middle"),/valid position/);
  assert.equal(imagePlacementWitness([],"beginning"),imagePlacementWitness([],"end"));

  let count=0;
  const applied=applyMediaProposal({...draft,body},proposal,draft.featuredImage,description,()=>count++ ? id(4) : id(5),position);
  const [previous,image,following,last]=JSON.parse(applied.body).blocks;
  assert.deepEqual([previous,following,last],doc.blocks);
  assert.equal(image.id,id(4));
  const prepended=applyMediaProposal({...draft,body},proposal,draft.featuredImage,description,()=>id(4),"beginning");
  assert.equal(JSON.parse(prepended.body).blocks[0].id,id(4));
  assert.throws(()=>applyMediaProposal({...draft,body},proposal,draft.featuredImage,description,()=>id(4),`after:${id(5)}`),/anchor/);
});

test("invalid, full or oversized bodies and invalid image descriptions cannot be staged",()=> {
  assert.ok(inlineMediaProblem({...draft,body:"[]"},proposal,description));
  assert.ok(imagePlacementOptions("[]").problem);
  const empty='{"format":"pressprout.blocks","version":1,"blocks":[]}';
  assert.deepEqual(imagePlacementOptions(empty),{ids:[],bytes:Buffer.byteLength(empty),blocks:0,problem:""});
  for (const bad of [{...description,alt:"г".repeat(1025)},{...description,caption:"a\u0085b"},{...description,alt:"\ud800"}]) {
    assert.throws(()=>applyMediaProposal(draft,proposal,draft.featuredImage,bad,()=>id(4)));
  }
  const doc=JSON.parse(draft.body);
  doc.blocks=Array.from({length:1000},(_,index)=>({id:id(index+10),type:"core.paragraph",version:1,attrs:{text:"Local"}}));
  assert.match(inlineMediaProblem({...draft,body:JSON.stringify(doc)},proposal,description),/1000 blocks/);
  assert.match(imagePlacementOptions(JSON.stringify(doc)).problem,/1000 blocks/);
  doc.blocks=[{id:id(2),type:"core.paragraph",version:1,attrs:{text:"x".repeat(2*1024*1024)}}];
  assert.match(inlineMediaProblem({...draft,body:JSON.stringify(doc)},proposal,description),/2 MiB/);
});

test("cached body budgets avoid re-reading the body while typing and match the exact compact byte boundary",()=> {
  const budget=inspectInlineBody(draft.body);
  const cached={featuredImage:draft.featuredImage,get body(){throw Error("Do not re-read the body for a description edit");}};
  assert.equal(inlineMediaProblem(cached,proposal,description,budget),"");
  assert.match(inlineMediaProblem(cached,proposal,{...description,alt:""},budget),/alt text/);
  const current=JSON.parse(draft.body);current.blocks[0].attrs.text="";
  const base=JSON.stringify(current);
  const applied=applyMediaProposal({...draft,body:base},proposal,draft.featuredImage,description,()=>id(4));
  const addition=Buffer.byteLength(JSON.stringify(JSON.parse(applied.body)))-Buffer.byteLength(base);
  current.blocks[0].attrs.text="x".repeat(2*1024*1024-Buffer.byteLength(base)-addition);
  const boundary={...draft,body:JSON.stringify(current)};
  assert.equal(inlineMediaProblem(boundary,proposal,description),"");
  const accepted=applyMediaProposal(boundary,proposal,draft.featuredImage,description,()=>id(4));
  assert.equal(Buffer.byteLength(JSON.stringify(JSON.parse(accepted.body))),2*1024*1024);
  current.blocks[0].attrs.text+="x";
  const overflow={...draft,body:JSON.stringify(current)};
  assert.match(inlineMediaProblem(overflow,proposal,description),/2 MiB/);
  assert.throws(()=>applyMediaProposal(overflow,proposal,draft.featuredImage,description,()=>id(4)),/2 MiB/);
});
