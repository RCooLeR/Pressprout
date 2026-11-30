import {useCallback, useEffect, useRef, useState} from "react";
import {api, errorText} from "../../../api";
import {duplicateBlock, object} from "./block-model";
import type {NewBlocks, ObjectValue} from "./block-model";

// Patterns people save from their own blocks (WordPress "My patterns"): site-wide, listed in the
// inserter beside the built-in ones. Inserting copies the blocks with new IDs, so an article never
// shares a block with the pattern or with another article. Whoever saved a pattern, or an operator,
// may rename or delete it; deleting never touches the articles that used it.

export interface SavedPatternSummary {
  id: string;
  title: string;
  /** The stored block types in order, for the preview icons. */
  block_types: string[];
  /** True when this account may rename or delete the pattern. */
  can_manage: boolean;
  created_at: string;
  updated_at: string;
  version: number;
}

export interface SavedPatternDocument {
  format: "pressprout.blocks";
  version: 1;
  blocks: ObjectValue[];
  list_blocks?: string[];
}

export interface SavedPattern extends SavedPatternSummary {
  document: SavedPatternDocument;
}

/** Block kinds a pattern can hold: native text, lists, images with a chosen version, pinned sections. */
export const patternBlockTypes = ["core.paragraph", "core.heading", "core.rich-text", "core.list", "core.image", "core.section"];
/** The most blocks one pattern holds (the server's limit). */
export const patternBlockLimit = 100;
export const patternTitleLimit = 200;

/** The document to save: copies of the chosen blocks in document order, with their list registrations. */
export function patternDocument(blocks: readonly ObjectValue[], lists: readonly string[]): SavedPatternDocument {
  const listed = new Set(lists.map(id => id.toLowerCase()));
  const copies = blocks.map(block => structuredClone(block));
  const registered = copies.filter(block => block.type === "core.list" && listed.has(String(block.id).toLowerCase())).map(block => String(block.id));
  return {format: "pressprout.blocks", version: 1, blocks: copies, ...(registered.length ? {list_blocks: registered} : {})};
}

/** A saved pattern's blocks as new blocks for an article: new block and list item IDs, lists registered. */
export function savedPatternBlocks(document: unknown, makeID: () => string): NewBlocks | undefined {
  const doc = object(document);
  if (!doc || !Array.isArray(doc.blocks)) return;
  const listed = new Set((Array.isArray(doc.list_blocks) ? doc.list_blocks : []).filter((id): id is string => typeof id === "string").map(id => id.toLowerCase()));
  const result: NewBlocks = {blocks: [], lists: [], fieldRows: []};
  for (const entry of doc.blocks) {
    const block = object(entry);
    if (!block || typeof block.type !== "string" || !patternBlockTypes.includes(block.type)) return;
    const list = block.type === "core.list" && listed.has(String(block.id).toLowerCase());
    // Only the list kind changes how a copy is made (its items get new IDs too).
    const copy = duplicateBlock(block, list ? "list" : "paragraph", makeID);
    if (!copy) return;
    result.blocks.push(...copy.blocks);
    result.lists.push(...copy.lists);
  }
  return result.blocks.length ? result : undefined;
}

export const savedPatternsAPI = {
  list: (signal?: AbortSignal) => api<{items: SavedPatternSummary[]}>("/block-patterns", "GET", undefined, undefined, signal),
  read: (id: string, signal?: AbortSignal) => api<SavedPattern>(`/block-patterns/${encodeURIComponent(id)}`, "GET", undefined, undefined, signal),
  create: (title: string, document: SavedPatternDocument) => api<SavedPattern>("/block-patterns", "POST", {title, document}),
  rename: (pattern: SavedPatternSummary, title: string) =>
    api<SavedPatternSummary>(`/block-patterns/${encodeURIComponent(pattern.id)}`, "PATCH", {title}, pattern.version),
  remove: (pattern: SavedPatternSummary) => api<null>(`/block-patterns/${encodeURIComponent(pattern.id)}`, "DELETE", undefined, pattern.version),
};

/** What the inserter needs from the saved patterns: the list, loaded on first use, and its actions. */
export interface SavedPatternsControl {
  state: "idle" | "loading" | "ready" | "failed";
  items: readonly SavedPatternSummary[];
  /** Loads the list when it has not loaded yet (or failed). */
  load: () => void;
  /** Inserts the pattern's blocks at the position and returns the first new block's ID. */
  insert: (pattern: SavedPatternSummary, at: number) => Promise<string | undefined>;
  /** Returns a problem to show, or "" when renamed. */
  rename: (pattern: SavedPatternSummary, title: string) => Promise<string>;
  /** Returns a problem to show, or "" when deleted. */
  remove: (pattern: SavedPatternSummary) => Promise<string>;
  /** Adds a pattern created here to the list. */
  created: (pattern: SavedPatternSummary) => void;
}

/** The saved patterns of the site for one editor. `place` copies a pattern's document into the article. */
export function useSavedPatterns(enabled: boolean, place: (document: SavedPatternDocument, at: number) => string | undefined): SavedPatternsControl | undefined {
  const [state, setState] = useState<SavedPatternsControl["state"]>("idle");
  const [items, setItems] = useState<SavedPatternSummary[]>([]);
  const request = useRef<AbortController | null>(null);
  const placeRef = useRef(place);
  placeRef.current = place;
  useEffect(() => () => request.current?.abort(), []);
  const load = useCallback(() => {
    if (!enabled || state === "loading" || state === "ready") return;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setState("loading");
    savedPatternsAPI.list(controller.signal).then(page => {
      if (controller.signal.aborted) return;
      setItems(page.items);
      setState("ready");
    }, () => { if (!controller.signal.aborted) setState("failed"); });
  }, [enabled, state]);
  const sorted = (list: SavedPatternSummary[]) => [...list].sort((left, right) => left.title.localeCompare(right.title));
  if (!enabled) return undefined;
  return {
    state, items, load,
    insert: async (pattern, at) => {
      try {
        const saved = await savedPatternsAPI.read(pattern.id);
        return placeRef.current(saved.document, at);
      } catch {
        return undefined;
      }
    },
    rename: async (pattern, title) => {
      try {
        const renamed = await savedPatternsAPI.rename(pattern, title);
        setItems(list => sorted(list.map(item => item.id === pattern.id ? {...item, ...renamed} : item)));
        return "";
      } catch (error) {
        return errorText(error);
      }
    },
    remove: async pattern => {
      try {
        await savedPatternsAPI.remove(pattern);
        setItems(list => list.filter(item => item.id !== pattern.id));
        return "";
      } catch (error) {
        return errorText(error);
      }
    },
    created: pattern => setItems(list => sorted([...list.filter(item => item.id !== pattern.id), pattern])),
  };
}
