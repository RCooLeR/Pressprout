// Media suggestions stage one immutable image without replacing working content.
import {parseJSON, writeJSON} from "./api";

export type MediaPlacement = "featured" | "inline";
export interface MediaProposal {revision:number; placement:MediaPlacement; image?:{version_id:string; name:string; description?:string};}
export const mediaDescriptionLimit = 1024;
export interface MediaDraft {body:string; featuredImage:string;}
export interface InlineDescription {alt:string; caption:string; decorative:boolean;}
export interface InlineBodyBudget {bytes:number; blocks:number; problem:string;}
const object=(value:unknown):Record<string,unknown> | undefined => value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string,unknown> : undefined;
const uuid=/^(?!00000000-0000-0000-0000-000000000000$)[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const encoder=new TextEncoder();
const invalidUnicode=/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u;

export function readMediaProposal(payload:unknown, revision:number, placement:MediaPlacement, includeDescription=false):MediaProposal {
  const proposal=object(payload);
  if (String(proposal?.revision) !== String(revision) || proposal?.placement !== placement) throw new Error("The image suggestion does not match this saved draft and placement. Request it again.");
  if (proposal.image === undefined) return {revision,placement};
  const image=object(proposal.image);
  if (!image || typeof image.version_id !== "string" || !uuid.test(image.version_id) || typeof image.name !== "string" ||
    !image.name || encoder.encode(image.name).length>255 || /[\p{Cc}/\\]/u.test(image.name) || invalidUnicode.test(image.name)) {
    throw new Error("The service returned an invalid image suggestion.");
  }
  const description=image.description;
  if (includeDescription && (typeof description !== "string" || !description.trim() ||
    encoder.encode(description).length > mediaDescriptionLimit || invalidUnicode.test(description))) {
    throw new Error("The service returned an invalid media description.");
  }
  return {revision,placement,image:{version_id:image.version_id,name:image.name,
    ...(includeDescription && typeof description === "string" ? {description} : {})}};
}

function imageBlock(id:string, imageID:string, description:InlineDescription) {
  if (!uuid.test(imageID)) throw new Error("Choose a valid immutable image version.");
  if (!description.decorative && !description.alt.trim()) throw new Error("Describe the image in alt text, or explicitly mark it decorative.");
  for (const [label,text,limit] of [["Alt text",description.decorative ? "" : description.alt,2048],["Caption",description.caption,8192]] as const) {
    if (encoder.encode(text).length > limit || invalidUnicode.test(text) || [...text].some(character=>/\p{Cc}/u.test(character) && !"\t\r\n".includes(character))) {
      throw new Error(`${label} must be plain text within ${limit} UTF-8 bytes.`);
    }
  }
  return {id,type:"core.image",version:1,attrs:{version_id:imageID,alt:description.decorative ? "" : description.alt,
    caption:description.caption,...(description.decorative ? {decorative:true} : {})}};
}

function inlineDocument(body:string) {
  const doc=object(parseJSON(body));
  if (doc?.format !== "pressprout.blocks" || doc.version !== 1 || !Array.isArray(doc.blocks)) throw new Error("Use a valid native block document before adding an inline image.");
  if (doc.blocks.length >= 1000) throw new Error("The body already has 1000 blocks. Remove a block before adding an inline image.");
  const ids=new Set<string>();
  for (const raw of doc.blocks) {
    const block=object(raw);
    if (typeof block?.id !== "string" || !uuid.test(block.id) || ids.has(block.id.toLowerCase())) throw new Error("Fix the current block identities before adding an image.");
    ids.add(block.id.toLowerCase());
  }
  return {doc,blocks:doc.blocks,ids};
}

export function inspectInlineBody(body:string):InlineBodyBudget {
  try {
    const {doc,blocks}=inlineDocument(body);
    return {bytes:encoder.encode(writeJSON(doc)).length,blocks:blocks.length,problem:""};
  } catch (error) {
    return {bytes:0,blocks:0,problem:error instanceof Error ? error.message : "Fix the current body before adding an image."};
  }
}

export function imagePlacementOptions(body:string):InlineBodyBudget & {ids:string[]} {
  try {
    const {doc,ids}=inlineDocument(body);
    const bytes=encoder.encode(writeJSON(doc)).length;
    if (bytes >= 2*1024*1024) {
      throw new Error("The body is at the 2 MiB limit. Shorten it before adding an inline image.");
    }
    return {ids:[...ids],bytes,blocks:ids.size,problem:""};
  } catch (error) {
    return {ids:[],bytes:0,blocks:0,problem:error instanceof Error ? error.message : "Fix the current body before adding an image."};
  }
}

function imagePlacementIndex(ids:readonly string[], position:string):number {
  if (position === "beginning") return 0;
  if (position === "end") return ids.length;
  if (!position.startsWith("after:")) throw new Error("Choose a valid position for the inline image.");
  const anchor=position.slice(6).toLowerCase();
  const index=uuid.test(anchor) ? ids.indexOf(anchor) : -1;
  if (index < 0) throw new Error("The inline image anchor is missing or invalid. Choose a new position.");
  return index+1;
}

export function imagePlacementWitness(ids:readonly string[], position:string):string {
  const index=imagePlacementIndex(ids,position);
  return `${ids[index-1] ?? ""}|${ids[index] ?? ""}`;
}

function inlineBody(draft:MediaDraft, imageID:string, description:InlineDescription, createID:()=>string, position:string) {
  const {doc,blocks,ids}=inlineDocument(draft.body);
  const index=imagePlacementIndex([...ids],position);
  // Keep opaque nested blocks intact and reserve their identities for ID allocation.
  const pending:object[]=[doc];
  while (pending.length) {
    const value=pending.pop()!;
    for (const [key,child] of Object.entries(value)) {
      if (key === "id" && typeof child === "string" && uuid.test(child)) ids.add(child.toLowerCase());
      if (child !== null && typeof child === "object") pending.push(child);
    }
  }
  let id="";
  for (let attempt=0;attempt<32;attempt++) {
    const candidate=createID().toLowerCase();
    if (uuid.test(candidate) && !ids.has(candidate)) {id=candidate;break;}
  }
  if (!id) throw new Error("Could not create a fresh image block identity. Try again.");
  const next={...doc,blocks:[...blocks.slice(0,index),imageBlock(id,imageID,description),...blocks.slice(index)]};
  if (encoder.encode(writeJSON(next)).length > 2*1024*1024) throw new Error("Adding this image would exceed the 2 MiB body limit. Shorten the body first.");
  return writeJSON(next,true);
}

export function applyMediaProposal(draft:MediaDraft, proposal:MediaProposal, requestedCover:string, description:InlineDescription, createID:()=>string, position="end"):MediaDraft {
  if (!proposal.image) throw new Error("There is no proposed image to add.");
  if (proposal.placement === "featured") {
    if (draft.featuredImage !== requestedCover) throw new Error("The featured image changed while this suggestion was being reviewed. Your current selection is kept.");
    return {...draft,featuredImage:proposal.image.version_id};
  }
  return {...draft,body:inlineBody(draft,proposal.image.version_id,description,createID,position)};
}

export function inlineMediaProblem(draft:MediaDraft, proposal:MediaProposal, description:InlineDescription, budget=inspectInlineBody(draft.body)):string {
  try {
    if (!proposal.image) return "";
    const block=imageBlock("ffffffff-ffff-4fff-8fff-000000000000",proposal.image.version_id,description);
    if (budget.problem) return budget.problem;
    // Inserting adds one block plus its comma; only the small new text changes while typing.
    if (budget.bytes+encoder.encode(writeJSON(block)).length+(budget.blocks ? 1 : 0)>2*1024*1024) {
      return "Adding this image would exceed the 2 MiB body limit. Shorten the body first.";
    }
    return "";
  } catch (error) {return error instanceof Error ? error.message : "Fix the image description or body before adding it.";}
}
