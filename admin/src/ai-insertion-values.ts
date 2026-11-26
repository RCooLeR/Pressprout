// Saved-draft insertions retain an explicit local boundary and all existing data.
import {canonicalJSON, parseJSON, writeJSON} from "./api";
import {readCompositionBlocks} from "./ai-composition-values";
import type {CompositionBlock} from "./ai-composition-values";

export interface InsertionProposal {revision: number; blocks: CompositionBlock[];}
export interface InsertionBody {doc: Record<string, unknown>; blocks: unknown[]; ids: Set<string>; order: string;}
export interface InsertionBoundary {position: string; order: string; left: string; right: string;}
const encoder = new TextEncoder();
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i;
const object = (value: unknown): Record<string, unknown> | undefined =>
  value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;

export function readInsertionProposal(payload: unknown, revision: number): InsertionProposal {
  const proposal = object(payload);
  if (!proposal || String(proposal.revision) !== String(revision) ||
      Object.keys(proposal).some(key => !["revision", "blocks"].includes(key))) {
    throw new Error("This insertion proposal does not match the saved revision. Request it again.");
  }
  return {revision, blocks: readCompositionBlocks(proposal.blocks)};
}

/** Parse once per body change; selection/review operations reuse this snapshot. */
export function prepareInsertionBody(body: string): InsertionBody {
  const oversizedSource = encoder.encode(body).length > 2 * 1024 * 1024;
  const doc = object(parseJSON(body));
  if (doc?.format !== "pressprout.blocks" || doc.version !== 1 ||
      !Array.isArray(doc.blocks) || doc.blocks.length > 1000) {
    throw new Error("Use a valid native block document before inserting text. Historical content is kept unchanged.");
  }
  if (oversizedSource && encoder.encode(writeJSON(doc)).length > 2 * 1024 * 1024) {
    throw new Error("The current body exceeds 2 MiB. Shorten it before inserting text.");
  }
  const ids = new Set<string>();
  const rootIDs: string[] = [];
  for (const raw of doc.blocks) {
    const block = object(raw);
    const id = typeof block?.id === "string" ? block.id.toLowerCase() : "";
    if (!uuid.test(id) || ids.has(id)) {
      throw new Error("Fix missing or duplicate root block identities before inserting text.");
    }
    ids.add(id);
    rootIDs.push(id);
  }
  // Reserve nested identities without interpreting or rewriting opaque data.
  const pending: unknown[] = [doc];
  while (pending.length) {
    const value = pending.pop();
    if (Array.isArray(value)) {
      for (const child of value) {
        if (child !== null && typeof child === "object") pending.push(child);
      }
      continue;
    }
    const record = object(value);
    if (!record) continue;
    for (const [key, child] of Object.entries(record)) {
      if (key === "id" && typeof child === "string" && uuid.test(child)) ids.add(child.toLowerCase());
      if (child !== null && typeof child === "object") pending.push(child);
    }
  }
  return {doc, blocks: doc.blocks, ids, order: rootIDs.join("|")};
}

function insertionIndex(body: InsertionBody, position: string): number {
  if (position === "beginning") return 0;
  if (position === "end") return body.blocks.length;
  if (!position.startsWith("after:")) {
    throw new Error("Choose an insertion point before requesting text.");
  }
  const id = position.slice(6);
  const index = body.blocks.findIndex(raw => String(object(raw)?.id).toLowerCase() === id);
  if (!uuid.test(id) || index < 0) {
    throw new Error("The insertion anchor was removed. Choose a new point and request text again.");
  }
  return index + 1;
}

export function captureInsertionBoundary(body: InsertionBody, position: string): InsertionBoundary {
  const index = insertionIndex(body, position);
  return {
    position,
    order: body.order,
    left: index ? canonicalJSON(body.blocks[index - 1]) : "",
    right: index < body.blocks.length ? canonicalJSON(body.blocks[index]) : "",
  };
}

export function insertionBoundaryProblem(body: InsertionBody, boundary: InsertionBoundary): string {
  try {
    const current = captureInsertionBoundary(body, boundary.position);
    // Structural edits can move the intended position; adjacent edits change its context.
    if (current.order !== boundary.order || current.left !== boundary.left || current.right !== boundary.right) {
      return "The insertion boundary changed. Your edits are kept. Choose a point and request a new proposal.";
    }
    return "";
  } catch (error) {
    return error instanceof Error ? error.message : "The insertion point changed.";
  }
}

export function applyInsertions(body: InsertionBody, boundary: InsertionBoundary, proposal: InsertionProposal,
  selection: number[], createID: () => string): string {
  const problem = insertionBoundaryProblem(body, boundary);
  if (problem) throw new Error(problem);
  const selected = new Set(selection);
  if (!selected.size || selected.size !== selection.length ||
      selection.some(index => !Number.isInteger(index) || !proposal.blocks[index])) {
    throw new Error("Select valid proposed blocks to insert.");
  }
  if (body.blocks.length + selected.size > 1000) {
    throw new Error("An article can have at most 1000 blocks. Select fewer blocks or remove existing blocks first.");
  }
  const ids = new Set(body.ids);
  const additions = proposal.blocks.filter((_block, index) => selected.has(index)).map(block => {
    let id = "";
    for (let attempt = 0; attempt < 32; attempt++) {
      const candidate = createID().toLowerCase();
      if (uuid.test(candidate) && !ids.has(candidate)) {
        id = candidate;
        break;
      }
    }
    if (!id) throw new Error("Could not create a fresh block identity. Try again.");
    ids.add(id);
    return {
      id,
      type: `core.${block.kind}`,
      version: 1,
      attrs: block.kind === "heading" ? {text: block.text, level: 2} : {text: block.text},
    };
  });
  const index = insertionIndex(body, boundary.position);
  const next = {...body.doc, blocks: [...body.blocks.slice(0, index), ...additions, ...body.blocks.slice(index)]};
  if (encoder.encode(writeJSON(next)).length > 2 * 1024 * 1024) {
    throw new Error("Inserting this text would exceed the 2 MiB body limit. Select fewer blocks or shorten the body.");
  }
  return writeJSON(next, true);
}
