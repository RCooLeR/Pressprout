// Composition proposals contain plain text; native block identities belong to the editor.
import {parseJSON, writeJSON} from "./api";
import {headingLevel, toEditorHeading} from "./rich-document";

export interface CompositionScope {draft_id: string; type_id: string; locale: string;}
export interface CompositionBlock {kind: "paragraph" | "heading"; text: string;}
export interface CompositionProposal extends CompositionScope {requested_locale: string; title: string; blocks: CompositionBlock[];}
export interface CompositionDraft {title: string; body: string;}
export interface CompositionSelection {title: boolean; blocks: number[];}
const encoder = new TextEncoder();
const object = (value: unknown): Record<string, unknown> | undefined =>
  value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const invalidUnicode = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u;
const textFits = (value:unknown, limit:number, multiline = false): value is string => typeof value === "string" &&
  !!value.trim() && encoder.encode(value).length <= limit && !invalidUnicode.test(value) &&
  (multiline || !/[\u2028\u2029]/u.test(value)) &&
  ![...value].some(character => /\p{Cc}/u.test(character) && (!multiline || !"\t\r\n".includes(character)));

export function readCompositionProposal(payload: unknown, scope: CompositionScope): CompositionProposal {
  const proposal = object(payload);
  if (!proposal || proposal.draft_id !== scope.draft_id || proposal.type_id !== scope.type_id ||
    proposal.requested_locale !== scope.locale || typeof proposal.locale !== "string" || proposal.locale.length > 35 ||
    !/^[a-z]{1,8}(?:-[a-z0-9]{1,8})*$/i.test(proposal.locale) ||
    Object.keys(proposal).some(key => !["draft_id", "type_id", "requested_locale", "locale", "title", "blocks"].includes(key)) ||
    !textFits(proposal.title, 1024) || !Array.isArray(proposal.blocks) || proposal.blocks.length < 1 || proposal.blocks.length > 8) {
    throw new Error("This proposal does not match the new article form or exceeds its limits. Request a new proposal.");
  }
  const blocks=readCompositionBlocks(proposal.blocks);
  return {...scope, requested_locale:scope.locale, locale:proposal.locale, title:proposal.title, blocks};
}

export function readCompositionBlocks(payload:unknown):CompositionBlock[] {
  if (!Array.isArray(payload) || payload.length<1 || payload.length>8) throw new Error("A proposal must contain one to eight text blocks.");
  let bytes = 0;
  const blocks = payload.map(raw => {
    const block = object(raw);
    if (!block || (block.kind !== "paragraph" && block.kind !== "heading") || !textFits(block.text, 8192, block.kind === "paragraph") ||
      Object.keys(block).some(key => !["kind", "text"].includes(key))) throw new Error("The proposal contains an invalid text block.");
    bytes += encoder.encode(block.text).length;
    return {kind:block.kind as CompositionBlock["kind"], text:block.text};
  });
  if (bytes > 24 * 1024) throw new Error("The proposal exceeds 24 KiB of block text.");
  return blocks;
}

function nativeBody(body: string) {
  const doc = object(parseJSON(body));
  if (!doc || doc.format !== "pressprout.blocks" || doc.version !== 1 || !Array.isArray(doc.blocks)) {
    throw new Error("Use a valid native block document before adding proposed blocks.");
  }
  const ids = new Set<string>();
  for (const raw of doc.blocks) {
    const block = object(raw), attrs = object(block?.attrs);
    const id = typeof block?.id === "string" ? block.id.toLowerCase() : "";
    if (!uuid.test(id) || ids.has(id) || !attrs || typeof block?.type !== "string" ||
      typeof block.version !== "number" || !Number.isInteger(block.version) || block.version < 1 ||
      (block.type === "core.paragraph" && typeof attrs.text !== "string") ||
      (block.type === "core.heading" && (block.version === 2 ? !toEditorHeading(attrs) :
        typeof attrs.text !== "string" || !headingLevel(attrs.level)))) {
      throw new Error("Fix the current block document before adding proposed blocks.");
    }
    ids.add(id);
  }
  return {doc, ids, blocks:doc.blocks};
}

function appendedBody(body: string, additions: CompositionBlock[], createID?: () => string) {
  const {doc, ids, blocks} = nativeBody(body);
  if (blocks.length + additions.length > 1000) throw new Error("An article can have at most 1000 blocks. Remove blocks or select fewer proposed blocks.");
  const appended = additions.map(block => {
    let id = "10000000-0000-4000-8000-000000000000";
    if (createID) {
      id = "";
      for (let attempt = 0; attempt < 32; attempt++) {
        const candidate = createID().toLowerCase();
        if (uuid.test(candidate) && !ids.has(candidate)) {id = candidate; break;}
      }
      if (!id) throw new Error("Could not create a fresh block identity. Try again.");
      ids.add(id);
    }
    return {id, type:`core.${block.kind}`, version:1, attrs:block.kind === "heading" ? {text:block.text, level:2} : {text:block.text}};
  });
  const next = {...doc, blocks:[...blocks, ...appended]};
  if (encoder.encode(writeJSON(next)).length > 2 * 1024 * 1024) {
    throw new Error("The article body would exceed 2 MiB. Shorten it, select fewer blocks, or accept only the proposed title.");
  }
  return next;
}

export function compositionBodyProblem(body: string, additions: CompositionBlock[]): string {
  try { appendedBody(body, additions); return ""; }
  catch (error) { return error instanceof Error ? error.message : "Fix the article body before adding blocks."; }
}

export function applyComposition(draft: CompositionDraft, proposal: CompositionProposal, selection: CompositionSelection,
  originalTitle: string, createID: () => string): {draft: CompositionDraft; titleConflict: boolean} {
  const selected = new Set(selection.blocks);
  if (selected.size !== selection.blocks.length || selection.blocks.some(index => !Number.isInteger(index) || !proposal.blocks[index])) {
    throw new Error("Select valid proposed blocks.");
  }
  const titleConflict = selection.title && draft.title !== originalTitle;
  let body = draft.body;
  if (selected.size) {
    const additions = proposal.blocks.filter((_block, index) => selected.has(index));
    body = writeJSON(appendedBody(body, additions, createID), true);
  }
  return {draft:{...draft, title:selection.title && !titleConflict ? proposal.title : draft.title, body}, titleConflict};
}
