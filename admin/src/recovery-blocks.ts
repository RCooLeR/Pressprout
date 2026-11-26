import {parseJSON, writeJSON} from "./api";
import type {Article} from "./api";
import type {RecoveryEdits} from "./draft-recovery-store";
import type {RecoveryConflict} from "./recovery-conflicts";
import {recoverValues} from "./recovery-values";

type Block = Record<string, unknown> & {id: string; type: string};

function readBlocks(raw: string) {
  const doc = parseJSON(raw) as Record<string, unknown> | null;
  if (doc?.format !== "pressprout.blocks" || doc.version !== 1 || !Array.isArray(doc.blocks)) return;
  const byID = new Map<string, Block>();
  for (const block of doc.blocks) {
    if (!block || typeof block.id !== "string" || !block.id || typeof block.type !== "string" || byID.has(block.id)) return;
    byID.set(block.id, block);
  }
  // Keep ordering and document-level metadata together. Imported lists, for
  // example, can have a registration outside the block that contains the rows.
  const shape = writeJSON({...doc, blocks:[...byID.keys()]});
  return {doc, byID, shape};
}

// Reconcile independently edited native block occurrences without parsing
// extension payloads. Competing structural edits fall back to whole-body review.
function recoverBlocks(original: string, saved: string, recovered: string, serverFields?: Set<string>) {
  try {
    const base = readBlocks(original), server = readBlocks(saved), local = readBlocks(recovered);
    if (!base || !server || !local) return;
    if (server.shape !== local.shape && server.shape !== base.shape && local.shape !== base.shape) return;
    const structure = local.shape !== base.shape ? local : server;
    // An edit to a block removed on the other side needs an explicit choice
    // about its presence and placement. Preserve both documents for review.
    for (const [id, previous] of base.byID) {
      if (structure.byID.has(id)) continue;
      const survivor = local.byID.get(id) ?? server.byID.get(id);
      if (survivor && writeJSON(survivor) !== writeJSON(previous)) return;
    }
    const blocks: Block[] = [], conflicts: RecoveryConflict[] = [];
    for (const [id, block] of structure.byID) {
      const savedBlock = server.byID.get(id), recoveredBlock = local.byID.get(id);
      if (!savedBlock || !recoveredBlock) {
        blocks.push(block);
        continue;
      }
      const previous = base.byID.get(id), old = previous && writeJSON(previous);
      const savedValue = writeJSON(savedBlock), recoveredValue = writeJSON(recoveredBlock);
      if (savedValue === recoveredValue || recoveredValue === old) {
        blocks.push(savedBlock);
      } else if (savedValue === old) {
        blocks.push(recoveredBlock);
      } else {
        const key = "block:" + id;
        conflicts.push({key, label:`Block ${blocks.length + 1} (${block.type})`, previous:previous ? writeJSON(previous, true) : "",
          server:writeJSON(savedBlock, true), local:writeJSON(recoveredBlock, true)});
        blocks.push(serverFields?.has(key) ? savedBlock : recoveredBlock);
      }
    }
    return {body: writeJSON({...structure.doc, blocks}, true), conflicts};
  } catch {
    // The JSON editor can leave a partial document in an offline copy.
    return;
  }
}

const labels: Record<keyof RecoveryEdits, string> = {
  title: "Title", slug: "Slug", locale: "Locale", body: "Article body", values: "Custom fields",
  termIDs: "Categories and tags", layoutKey: "Layout", featuredImage: "Featured image",
};

// Both an open editor and a recovered tab have a known base revision. Keep
// their merge identical so reconnecting or reloading cannot change the result.
export function mergeDraftEdits(original: Required<RecoveryEdits>, saved: Required<RecoveryEdits>, localEdits: RecoveryEdits,
  previousOverrides: Article["module_overrides"], savedOverrides: Article["module_overrides"], localOverrides: Record<string, string>,
  serverFields?: Set<string>) {
  const edits = {...localEdits}, overrides = {...localOverrides};
  const conflicts: RecoveryConflict[] = [];
  for (const key of Object.keys(edits) as (keyof RecoveryEdits)[]) {
    const local = edits[key]!;
    if (local === original[key] || local === saved[key]) {
      delete edits[key];
      continue;
    }
    if (saved[key] === original[key]) continue;
    if (key === "body") {
      const merged = recoverBlocks(original.body, saved.body, local, serverFields);
      if (merged) {
        edits.body = merged.body;
        conflicts.push(...merged.conflicts);
        continue;
      }
    }
    if (key === "values") {
      const merged = recoverValues(original.values, saved.values, local, serverFields);
      if (merged) {
        edits.values = merged.values;
        conflicts.push(...merged.conflicts);
        continue;
      }
    }
    conflicts.push({key, label:labels[key], previous:original[key], server:saved[key], local});
    if (serverFields?.has(key)) delete edits[key];
  }
  for (const [id, local] of Object.entries(overrides)) {
    const previous = String(previousOverrides?.[id] ?? ""), server = String(savedOverrides?.[id] ?? "");
    const key = "override:" + id;
    if (local === previous || local === server) delete overrides[id];
    else if (previous !== server) {
      conflicts.push({key, label:"Module field " + id, previous, server, local});
      if (serverFields?.has(key)) delete overrides[id];
    }
  }
  return {edits, overrides, conflicts};
}
