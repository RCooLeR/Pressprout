import type {Transaction} from "@tiptap/pm/state";
import type {JSONContent} from "@tiptap/core";
import {plainHeadingDocument, toEditorDocument, toEditorHeading, toEditorRuns, fromEditorDocument, fromEditorRuns} from "./rich-document";
import {formatRichHTML, richHTMLLimits, validRichHTMLImage, type RichHTMLDocument, type RichHTMLImage} from "./rich-html";

export const classicBlockLimit = 1000, classicItemLimit = 1000;

type Block = Record<string, unknown>;
interface Entry {block:Block; nodes:JSONContent[];}
export interface ClassicDocument {document:RichHTMLDocument; entries:Entry[];}
const object = (value:unknown):Block|undefined => value && typeof value === "object" && !Array.isArray(value) ? value as Block : undefined;
const keys = (value:Block, allowed:string[]) => Object.keys(value).every(key=>allowed.includes(key));
const signature = (value:unknown) => JSON.stringify(value);

function readList(value:unknown, depth=0, budget={items:0}):JSONContent|undefined {
  const list = object(value);
  if (!list || depth > 7 || !keys(list,["ordered","start","items"]) || typeof list.ordered !== "boolean" || !Array.isArray(list.items)) return;
  budget.items += list.items.length;
  if (budget.items > classicItemLimit) return;
  const items:JSONContent[] = [];
  for (const raw of list.items) {
    const item = object(raw), label = item && toEditorRuns(item.content)?.content?.[0];
    if (!item || !label || !keys(item,["id","content","list"])) return;
    const nested = item.list ? readList(item.list,depth+1,budget) : undefined;
    if (item.list && !nested) return;
    items.push({type:"listItem",attrs:{wrapLabel:false},content:[label,...(nested ? [nested] : [])]});
  }
  if (list.ordered && list.start !== undefined && (!Number.isInteger(list.start) || Number(list.start)<-2147483648 || Number(list.start)>2147483647)) return;
  return {type:list.ordered ? "orderedList" : "bulletList",...(list.ordered ? {attrs:{start:list.start ?? 1}} : {}),content:items};
}

export function readClassicDocument(blocks:unknown[], listIDs:string[]=[]):ClassicDocument|undefined {
  if (blocks.length > classicBlockLimit) return;
  const entries:Entry[] = [];
  let nodeCount = 0;
  const listBudget = {items:0};
  for (const raw of blocks) {
    const block = object(raw), attrs = object(block?.attrs);
    if (!block || !attrs || !keys(block,["id","type","version","attrs"]) || typeof block.id !== "string") return;
    let nodes:JSONContent[]|undefined;
    if (block.type === "core.paragraph" && block.version === 1 && keys(attrs,["text"]) && typeof attrs.text === "string") {
      nodes = plainHeadingDocument(attrs.text).content;
    } else if (block.type === "core.heading") {
      const paragraph = block.version === 1 && keys(attrs,["level","text"]) && typeof attrs.text === "string"
        ? plainHeadingDocument(attrs.text).content[0]
        : block.version === 2 ? toEditorHeading(attrs)?.content?.[0] : undefined;
      if (!paragraph || !Number.isInteger(attrs.level) || Number(attrs.level)<2 || Number(attrs.level)>6) return;
      nodes = [{type:"heading",attrs:{level:attrs.level},...(paragraph.content ? {content:paragraph.content} : {})}];
    } else if (block.type === "core.rich-text" && block.version === 1 && keys(attrs,["document","blockquote"]) &&
        (attrs.blockquote === undefined || typeof attrs.blockquote === "boolean")) {
      nodes = toEditorDocument(attrs.document)?.content;
      if (nodes && attrs.blockquote) nodes = [{type:"blockquote",content:nodes}];
    } else if (block.type === "core.list" && block.version === 1 && listIDs.includes(block.id)) {
      const list = readList(attrs,0,listBudget);
      if (list) nodes = [list];
    } else if (block.type === "core.image" && block.version === 1 && keys(attrs,["version_id","alt","caption","decorative"]) &&
        (attrs.decorative === undefined || typeof attrs.decorative === "boolean")) {
      // The attribute order matches the editor node's, so an untouched image keeps its block verbatim.
      const image:RichHTMLImage["attrs"] = {versionID:String(attrs.version_id),alt:attrs.alt as string,caption:attrs.caption as string,decorative:attrs.decorative === true};
      if (typeof attrs.version_id === "string" && attrs.version_id === attrs.version_id.toLowerCase() && validRichHTMLImage(image)) nodes = [{type:"image",attrs:image}];
    }
    if (!nodes) return;
    entries.push({block,nodes});
    nodeCount += nodes.length;
    if (nodeCount > richHTMLLimits.maxNodes) return;
  }
  const document:RichHTMLDocument = {type:"doc",content:entries.flatMap(entry=>entry.nodes) as RichHTMLDocument["content"]};
  const count = (node:JSONContent):number => 1+(node.content ?? []).reduce((total,child)=>total+count(child),0);
  if (count(document)-1>richHTMLLimits.maxNodes || new TextEncoder().encode(formatRichHTML(document)).length>richHTMLLimits.maxSourceBytes) return;
  return {document,entries};
}

function plainText(node:JSONContent):string|undefined {
  let text = "";
  for (const run of node.content ?? []) {
    if (run.marks?.length) return;
    if (run.type === "hardBreak") text += "\n";
    else if (run.type === "text") text += run.text ?? "";
    else return;
  }
  return text;
}

function writeList(node:JSONContent, makeID:()=>string, previous?:unknown, depth=0):Block|undefined {
  if (depth>7) return;
  const old = object(previous), oldItems = Array.isArray(old?.items) ? old.items : [];
  const oldNodes = old ? readList(old)?.content ?? [] : [];
  const matched = new Map<number,Block>(), used = new Set<number>();
  for (const [index,item] of (node.content ?? []).entries()) {
    const oldIndex = oldNodes.findIndex((candidate,position)=>!used.has(position) && signature(candidate)===signature(item));
    const oldItem = oldIndex>=0 ? object(oldItems[oldIndex]) : undefined;
    if (oldItem) {matched.set(index,oldItem);used.add(oldIndex);}
  }
  const available = oldItems.filter((_item,index)=>!used.has(index));
  const items:Block[] = [];
  for (const [index,item] of (node.content ?? []).entries()) {
    if (item.type !== "listItem" || item.content?.[0]?.type !== "paragraph" || item.content.length > 2) return;
    const nested = item.content[1];
    if (nested && nested.type !== "orderedList" && nested.type !== "bulletList") return;
    const oldItem = matched.get(index) ?? object(available.shift());
    const list = nested ? writeList(nested,makeID,oldItem?.list,depth+1) : undefined;
    if (nested && !list) return;
    items.push({id:typeof oldItem?.id === "string" ? oldItem.id : makeID(),content:fromEditorRuns({type:"doc",content:[item.content[0]]}),...(list ? {list} : {})});
  }
  const start = Number(node.attrs?.start ?? 1);
  if (!Number.isInteger(start) || start<-2147483648 || start>2147483647) return;
  return {ordered:node.type === "orderedList",...(node.type === "orderedList" && start !== 1 ? {start} : {}),items};
}

function writeNode(node:JSONContent, previous:Block|undefined, makeID:()=>string):Block|undefined {
  const id = previous?.id ?? makeID();
  if (node.type === "paragraph") {
    const text = plainText(node);
    if (text !== undefined && previous?.type !== "core.rich-text") return {id,type:"core.paragraph",version:1,attrs:{text}};
    return {id,type:"core.rich-text",version:1,attrs:{document:fromEditorDocument({type:"doc",content:[node]})}};
  }
  if (node.type === "heading" && Number(node.attrs?.level)>=2 && Number(node.attrs?.level)<=6) {
    const paragraph = {type:"paragraph",...(node.content ? {content:node.content} : {})};
    const text = plainText(paragraph);
    if (previous?.type === "core.heading" && previous.version === 1 && text !== undefined) return {id,type:"core.heading",version:1,attrs:{level:node.attrs?.level,text}};
    return {id,type:"core.heading",version:2,attrs:{level:node.attrs?.level,document:fromEditorDocument({type:"doc",content:[paragraph]})}};
  }
  if (node.type === "blockquote" && node.content?.every(child=>child.type === "paragraph")) return {
    id,type:"core.rich-text",version:1,attrs:{document:fromEditorDocument({type:"doc",content:node.content}),blockquote:true},
  };
  if (node.type === "orderedList" || node.type === "bulletList") {
    const attrs = writeList(node,makeID,previous?.attrs);
    if (attrs) return {id,type:"core.list",version:1,attrs};
  }
  if (node.type === "image") {
    const attrs = node.attrs as RichHTMLImage["attrs"] | undefined;
    // A decorative image has no alt text.
    const image = attrs && {...attrs, alt:attrs.decorative === true ? "" : attrs.alt};
    if (!image || !validRichHTMLImage(image)) return;
    return {id,type:"core.image",version:1,attrs:{version_id:image.versionID.toLowerCase(),alt:image.alt,caption:image.caption,
      ...(image.decorative ? {decorative:true} : {})}};
  }
}

// Toolbar command simulations use the same native serialization rules as actual edits.
export function canWriteClassicDocument(document:JSONContent):boolean {
  return document.type === "doc" && Array.isArray(document.content) &&
    document.content.every(node=>!!writeNode(node,undefined,()=>"validation"));
}

// Reuse untouched native blocks verbatim, including their IDs and original text spelling.
export function writeClassicDocument(next:RichHTMLDocument, original:ClassicDocument, makeID:()=>string, transaction?:Transaction):{blocks:Block[]; listIDs:string[]; ambiguousIDs?:string[]}|undefined {
  const nodes = next.content as JSONContent[], reserved = new Map<number,Entry>(), used = new Set<Entry>();
  // Native rich text may span several editor paragraphs. Track each block's first node.
  const starts = new Map<number,Entry>();
  let offset = 0;
  for (const entry of original.entries) {
    starts.set(offset,entry);
    offset += entry.nodes.length;
  }
  const edited = new Map<number,Entry>(), occupied = new Set<number>();
  const reserve = (index:number,entry:Entry) => {
    reserved.set(index,entry);
    entry.nodes.forEach((_,i)=>occupied.add(index+i));
    used.add(entry);
  };
  const matches = (index:number,entry:Entry) => signature(nodes.slice(index,index+entry.nodes.length))===signature(entry.nodes);
  if (transaction) {
    transaction.before.forEach((_node,pos,index)=>{
      const entry = starts.get(index);
      if (!entry) return;
      const mapped = transaction.mapping.mapResult(pos,1);
      if (mapped.deleted) return;
      const target = transaction.doc.resolve(mapped.pos).index();
      if (target>=nodes.length || occupied.has(target)) return;
      if (matches(target,entry)) reserve(target,entry);
      else {
        edited.set(target,entry);
        occupied.add(target);
        used.add(entry);
      }
    });
  } else if (offset===nodes.length) {
    // Code has no position map. Keep exact matches at their old positions before looking for moves.
    for (const [index,entry] of starts) {
      if (!matches(index,entry)) continue;
      reserve(index,entry);
    }
  }
  const candidates = new Map<string,Entry[]>();
  for (const entry of original.entries) {
    if (used.has(entry)) continue;
    const key=signature(entry.nodes[0]), choices=candidates.get(key) ?? [];
    choices.push(entry);
    candidates.set(key,choices);
  }
  for (let index=0;index<nodes.length;index++) {
    if (occupied.has(index)) continue;
    const choices=candidates.get(signature(nodes[index]));
    const position=choices?.findIndex(entry=>matches(index,entry) &&
      entry.nodes.every((_,i)=>!occupied.has(index+i))) ?? -1;
    if (choices && position>=0) {
      const entry=choices.splice(position,1)[0];
      reserve(index,entry);
    }
  }
  const available = original.entries.filter(entry=>!used.has(entry));
  const ambiguousIDs:string[] = [];
  if (!transaction) {
    // Code has no position map. Match by kind before assigning identities
    // so an inserted paragraph cannot take a renamed heading's anchor.
    const kind = (node:JSONContent) => node.type === "orderedList" ? "bulletList" : node.type;
    const positions = new Map<string | undefined,number[]>();
    nodes.forEach((node,index)=>{
      if (occupied.has(index)) return;
      const key = kind(node);
      const slots = positions.get(key) ?? [];
      slots.push(index);
      positions.set(key,slots);
    });
    for (const [key,slots] of positions) {
      const prior = available.filter(entry=>kind(entry.nodes[0])===key);
      if (slots.length !== 1 || prior.length !== 1) ambiguousIDs.push(...prior.map(entry=>String(entry.block.id)));
      slots.forEach((index,i)=>{ if (prior[i]) edited.set(index,prior[i]); });
    }
  }
  const blocks:Block[] = [];
  for (let index=0;index<nodes.length;index++) {
    const unchanged = reserved.get(index);
    if (unchanged) {blocks.push(unchanged.block);index+=unchanged.nodes.length-1;continue;}
    const block = writeNode(nodes[index],(edited.get(index) ?? (transaction ? available.shift() : undefined))?.block,makeID);
    if (!block) return;
    blocks.push(block);
  }
  const listIDs = blocks.filter(block=>block.type === "core.list").map(block=>String(block.id));
  if (readClassicDocument(blocks,listIDs)) return {blocks,listIDs,...(ambiguousIDs.length ? {ambiguousIDs} : {})};
}
