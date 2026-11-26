import {headingLevel, toEditorDocument, toEditorHeading, toEditorRuns} from "./rich-document";
import type {JSONContent} from "@tiptap/core";

const uuid = /^[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$/i;
const id = (value: unknown) => typeof value === "string" && uuid.test(value) && value !== "00000000-0000-0000-0000-000000000000" ? value.toLowerCase() : "";
const object = (value: unknown) => value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const string = (value: unknown) => typeof value === "string" ? value : "";
const only = (value: object, keys: string[]) => Object.keys(value).every(key => keys.includes(key));
const runsText = (node: JSONContent) => node.content?.map(run => run.type === "hardBreak" ? " " : run.text ?? "").join("") ?? "";

export interface FocusDocument {
  titleOverride: string;
  descriptionOverride: string;
  headings: string[];
  body: string[];
  passages: AuthoredPassage[];
}

export type AuthoredPassage = {kind:"heading" | "paragraph"; text:string};

function listUnits(value: unknown, reserved: Set<string>, remaining: number) {
  const ids = new Set<string>();
  const units: string[] = [];
  function read(raw: unknown, depth: number): boolean {
    const list = object(raw);
    if (!list || depth > 8 || !only(list, ["ordered", "start", "reversed", "type", "items"]) ||
        typeof list.ordered !== "boolean" || !Array.isArray(list.items)) return false;
    if (list.start !== undefined && (!list.ordered || typeof list.start !== "number" || !Number.isInteger(list.start) ||
        list.start < -2147483648 || list.start > 2147483647)) return false;
    if (list.reversed !== undefined && (!list.ordered || typeof list.reversed !== "boolean")) return false;
    if (list.type !== undefined && (!list.ordered || !["1", "a", "A", "i", "I"].includes(string(list.type)))) return false;
    for (const rawItem of list.items) {
      const item = object(rawItem);
      const key = id(item?.id);
      if (!item || !key || ids.size >= remaining || ids.has(key) || reserved.has(key) ||
          !only(item, ["id", "content", "list"])) return false;
      const runs = toEditorRuns(item.content);
      if (!runs?.content?.[0]) return false;
      ids.add(key);
      units.push(runsText(runs.content[0]));
      if (item.list !== undefined && !read(item.list, depth + 1)) return false;
    }
    return true;
  }
  return read(value, 1) ? {ids, units} : undefined;
}

export function focusDocument(raw: string): FocusDocument | undefined {
  let value: unknown;
  try { value = JSON.parse(raw); }
  catch { return; }
  const result: FocusDocument = {titleOverride:"", descriptionOverride:"", headings:[], body:[], passages:[]};
  function addPassage(kind: AuthoredPassage["kind"], text: string) {
    (kind === "heading" ? result.headings : result.body).push(text);
    if (text.trim()) result.passages.push({kind,text});
  }
  if (Array.isArray(value)) {
    for (const rawBlock of value) {
      const block = object(rawBlock);
      if (block?.type === "heading" || block?.type === "paragraph") addPassage(block.type,string(block.text));
    }
    return result;
  }
  const document = object(value);
  if (document?.format !== "pressprout.blocks" || document.version !== 1 || !Array.isArray(document.blocks)) return;
  const metadata = object(document.seo);
  result.titleOverride = string(metadata?.title);
  result.descriptionOverride = string(metadata?.description);
  const blockIDs = new Set(document.blocks.map(block => id(object(block)?.id)).filter(Boolean));
  const listIDs = Array.isArray(document.list_blocks) ? document.list_blocks.map(id) : [];
  const selectedLists = new Set(listIDs);
  const listsValid = !selectedLists.has("") && selectedLists.size === listIDs.length &&
    listIDs.every(key => blockIDs.has(key));
  const seen = new Set<string>();
  let availableItems = 1000;
  for (const rawBlock of document.blocks) {
    const block = object(rawBlock);
    const key = id(block?.id);
    const richHeading = block?.type === "core.heading" && block.version === 2;
    if (!block || (block.version !== 1 && !richHeading) || !key || seen.has(key) || !only(block, ["id", "type", "version", "attrs", "children"]) ||
        (block.children != null && (!Array.isArray(block.children) || block.children.length))) continue;
    seen.add(key);
    const attrs = object(block.attrs);
    if (!attrs) continue;
    switch (block.type) {
      case "core.heading":
        if (richHeading) {
          const paragraph = toEditorHeading(attrs)?.content?.[0];
          if (paragraph) addPassage("heading",runsText(paragraph));
        } else if (headingLevel(attrs.level) && typeof attrs.text === "string" && only(attrs, ["text", "level"])) {
          addPassage("heading",attrs.text);
        }
        break;
      case "core.paragraph":
        if (only(attrs, ["text"])) addPassage("paragraph",string(attrs.text));
        break;
      case "core.rich-text":
        if (only(attrs, ["document", "blockquote"]) && (attrs.blockquote === undefined || typeof attrs.blockquote === "boolean")) {
          for (const paragraph of toEditorDocument(attrs.document)?.content ?? []) addPassage("paragraph",runsText(paragraph));
        }
        break;
      case "core.list":
        if (listsValid && selectedLists.has(key)) {
          const list = listUnits(attrs, blockIDs, availableItems);
          if (list) {
            list.ids.forEach(item => blockIDs.add(item));
            availableItems -= list.ids.size;
            result.body.push(...list.units);
          }
        }
        break;
      case "core.image":
        if (id(attrs.version_id) && typeof attrs.alt === "string" && only(attrs, ["version_id", "alt", "caption", "decorative"])) {
          result.body.push(string(attrs.caption));
        }
        break;
    }
  }
  return result;
}

export function wordTokenizer(locale: string) {
  let segmenter: Intl.Segmenter;
  try { segmenter = new Intl.Segmenter(locale, {granularity:"word"}); }
  catch { segmenter = new Intl.Segmenter(undefined, {granularity:"word"}); }
  const language = segmenter.resolvedOptions().locale;
  const normalize = (text: string) => text.normalize("NFC").replace(/[’‘ʼ]/gu, "'").toLocaleLowerCase(language).normalize("NFC");
  const words = (text: string) => {
    const words: string[] = [];
    for (const {segment, isWordLike} of segmenter.segment(normalize(text))) {
      if (isWordLike) words.push(segment);
    }
    return words;
  };
  return {words, phraseKey: (text: string) => normalize(text).replace(/\p{White_Space}+/gu, " ")};
}

// Assign each word at most once. At the same start prefer the longest explicit
// phrase, so duplicate spellings and overlapping variants cannot inflate a count.
export function focusCounter(phrases: string[], words: ReturnType<typeof wordTokenizer>["words"]) {
  const targets = phrases.map(words).filter(phrase => phrase.length).sort((left, right) => right.length - left.length);
  const count = (units: string[][]) => {
    if (!targets.length) return 0;
    let total = 0;
    for (const tokens of units) {
      for (let index = 0; index < tokens.length;) {
        const match = targets.find(phrase => phrase.every((word, offset) => word === tokens[index + offset]));
        if (match) total++;
        index += match?.length ?? 1;
      }
    }
    return total;
  };
  return {text: (units: string[]) => count(units.map(words)), tokens: count};
}
