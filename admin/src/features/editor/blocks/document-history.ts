import {useCallback, useRef, useState} from "react";
import type {ObjectValue} from "./block-model";

// Document undo and redo for the block canvas's structural edits: moving, inserting, transforming,
// duplicating and removing blocks. Text editors keep their own undo, so a step does not replay the
// whole document: it restores the block order and the blocks the step itself added, removed or
// rewrote, and keeps every other block as it is now (text typed since stays). Blocks that arrived
// later from elsewhere (an assistant's insertion) stay after their neighbour.

export interface BodySnapshot {
  blocks: readonly ObjectValue[];
  /** list_blocks: the registered native lists. */
  lists: readonly string[];
  /** field_row_blocks: the registered flexible rows. */
  rows: readonly string[];
  design?: ObjectValue;
}

export type HistoryAction = "move" | "detach" | "insert" | "transform" | "duplicate" | "remove" | "pattern";

export interface HistoryStep {
  action: HistoryAction;
  before: BodySnapshot;
  after: BodySnapshot;
  /** Blocks the step rewrote in place (a transform keeps the block's ID). */
  changed: ReadonlySet<string>;
}

const key = (block: ObjectValue) => typeof block.id === "string" ? block.id.toLowerCase() : "";
const same = (left: ObjectValue, right: ObjectValue) => JSON.stringify(left) === JSON.stringify(right);
const historyLimit = 100;

/** A step from the document before and after a structural edit, or undefined when nothing changed. */
export function historyStep(action: HistoryAction, before: BodySnapshot, after: BodySnapshot): HistoryStep | undefined {
  const previous = new Map(before.blocks.map(block => [key(block), block]));
  const changed = new Set(after.blocks.filter(block => previous.has(key(block)) && !same(previous.get(key(block))!, block)).map(key));
  const unchanged = before.blocks.length === after.blocks.length && before.blocks.every((block, index) => key(block) === key(after.blocks[index])) &&
    !changed.size && sameIDs(before.lists, after.lists) && sameIDs(before.rows, after.rows);
  return unchanged ? undefined : {action, before, after, changed};
}

function sameIDs(left: readonly string[], right: readonly string[]) {
  const set = new Set(left.map(id => id.toLowerCase()));
  return left.length === right.length && right.every(id => set.has(id.toLowerCase()));
}

/** The snapshot's blocks with their current content, where they still exist. */
function refresh(snapshot: BodySnapshot, current: BodySnapshot): BodySnapshot {
  const now = new Map(current.blocks.map(block => [key(block), block]));
  return {...snapshot, design:current.design, blocks: snapshot.blocks.map(block => now.get(key(block)) ?? block)};
}

/** Registrations after moving from `source` to `target`, applied to the current ones. */
function registrations(current: readonly string[], target: readonly string[], source: readonly string[],
  blocks: readonly ObjectValue[], type: string): string[] {
  const lower = (ids: readonly string[]) => new Set(ids.map(id => id.toLowerCase()));
  const inTarget = lower(target), inSource = lower(source);
  const removed = new Set([...inSource].filter(id => !inTarget.has(id)));
  const present = new Set(blocks.filter(block => block.type === type).map(key));
  const result: string[] = [];
  const seen = new Set<string>();
  for (const id of [...current, ...target.filter(id => !inSource.has(id.toLowerCase()))]) {
    const lowered = id.toLowerCase();
    if (removed.has(lowered) || seen.has(lowered) || !present.has(lowered)) continue;
    seen.add(lowered);
    result.push(id);
  }
  return result;
}

/**
 * Brings the current document back to `target` for one step from `source` to `target`: the target's
 * block order, the target's version of blocks the step rewrote, the target's blocks the step had
 * removed, and the current version of every other block. Blocks only the source has go away;
 * blocks neither knows stay after the block they follow now.
 */
export function restoreSnapshot(target: BodySnapshot, source: BodySnapshot, current: BodySnapshot, changed: ReadonlySet<string>): BodySnapshot {
  const targetIDs = new Set(target.blocks.map(key));
  const dropped = new Set(source.blocks.map(key).filter(id => !targetIDs.has(id)));
  const now = new Map(current.blocks.map(block => [key(block), block]));
  const blocks: ObjectValue[] = target.blocks.map(block => changed.has(key(block)) ? block : now.get(key(block)) ?? block);
  let anchor: string | undefined;
  for (const block of current.blocks) {
    const id = key(block);
    if (targetIDs.has(id)) { anchor = id; continue; }
    if (dropped.has(id)) continue;
    const at = anchor === undefined ? 0 : blocks.findIndex(entry => key(entry) === anchor) + 1;
    blocks.splice(at, 0, block);
    anchor = id;
  }
  // Only swap settings for blocks introduced or removed by this step.
  // Keep unrelated block and field row settings as the editor left them.
  const sourceIDs = new Set(source.blocks.map(key));
  const design = {...current.design};
  for (const id of Object.keys(design)) if (dropped.has(id.toLowerCase())) delete design[id];
  for (const [id, settings] of Object.entries(target.design ?? {})) {
    if (targetIDs.has(id.toLowerCase()) && !sourceIDs.has(id.toLowerCase())) design[id] = settings;
  }
  return {blocks, ...(Object.keys(design).length ? {design} : {}), lists: registrations(current.lists, target.lists, source.lists, blocks, "core.list"),
    rows: registrations(current.rows, target.rows, source.rows, blocks, "core.field-row")};
}

/** Undoes a step: the document to show and the step with the content to redo it with. */
export function undoStep(step: HistoryStep, current: BodySnapshot): {document: BodySnapshot; step: HistoryStep} {
  const kept = {...step, after: refresh(step.after, current)};
  return {document: restoreSnapshot(kept.before, kept.after, current, kept.changed), step: kept};
}

/** Redoes a step: the document to show and the step with the content to undo it with. */
export function redoStep(step: HistoryStep, current: BodySnapshot): {document: BodySnapshot; step: HistoryStep} {
  const kept = {...step, before: refresh(step.before, current)};
  return {document: restoreSnapshot(kept.after, kept.before, current, kept.changed), step: kept};
}

/** The undo and redo stacks of one editor. A new step clears redo; at most 100 steps are kept. */
export function useDocumentHistory() {
  const stacks = useRef<{undo: HistoryStep[]; redo: HistoryStep[]}>({undo: [], redo: []});
  const [, setRevision] = useState(0);
  const changed = () => setRevision(revision => revision + 1);
  const record = useCallback((action: HistoryAction, before: BodySnapshot, after: BodySnapshot) => {
    const step = historyStep(action, before, after);
    if (!step) return;
    stacks.current = {undo: [...stacks.current.undo, step].slice(-historyLimit), redo: []};
    changed();
  }, []);
  const undo = useCallback((current: BodySnapshot) => {
    const step = stacks.current.undo.at(-1);
    if (!step) return;
    const result = undoStep(step, current);
    stacks.current = {undo: stacks.current.undo.slice(0, -1), redo: [...stacks.current.redo, result.step]};
    changed();
    return {document: result.document, action: step.action};
  }, []);
  const redo = useCallback((current: BodySnapshot) => {
    const step = stacks.current.redo.at(-1);
    if (!step) return;
    const result = redoStep(step, current);
    stacks.current = {undo: [...stacks.current.undo, result.step], redo: stacks.current.redo.slice(0, -1)};
    changed();
    return {document: result.document, action: step.action};
  }, []);
  const clear = useCallback(() => {
    if (!stacks.current.undo.length && !stacks.current.redo.length) return;
    stacks.current = {undo: [], redo: []};
    changed();
  }, []);
  return {record, undo, redo, clear, canUndo: stacks.current.undo.length > 0, canRedo: stacks.current.redo.length > 0};
}
