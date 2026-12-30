import {plainHeadingDocument} from "../../../rich-document";
import type {RichTextRun} from "../../../rich-document";
import type {BlockEditorMessage} from "./block-editor-messages";

// The block canvas's pure model on the pressprout.blocks v1 format: a flat list of blocks (no
// children), so a "pattern" is a ready-made run of blocks and a transform replaces one block
// with blocks of another kind. Lists and flexible rows count only when the document registers
// their IDs (list_blocks, field_row_blocks); the caller keeps those registrations.

export type ObjectValue = Record<string, unknown>;

export function object(value: unknown): ObjectValue | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as ObjectValue : undefined;
}
const str = (value: unknown) => typeof value === "string" ? value : "";

/** What a block is on the canvas. "extension" covers every block the desk only preserves. */
export type BlockKind = "paragraph" | "rich-text" | "quote" | "heading" | "list" | "image" | "resource" | "product" | "section" |
  "field-row" | "source" | "extension";

/** Blocks the inserter offers. */
export type InsertableBlock = "paragraph" | "heading" | "quote" | "rich-text" | "bulleted-list" | "numbered-list" | "image" |
  "resource" | "product" | "section" | "field-row";

export type TransformTarget = "paragraph" | "heading" | "quote" | "bulleted-list" | "numbered-list";

export interface ListItem {id: string; content: unknown[]; list?: ListValue}
export interface ListValue {ordered: boolean; start?: number | string; reversed?: boolean; type?: string; items: ListItem[]}

export const kindLabels: Record<BlockKind, BlockEditorMessage> = {
  "paragraph": "Paragraph", "rich-text": "Rich text", "quote": "Quotation", "heading": "Heading", "list": "List",
  "image": "Image", "resource": "Resource summary", "product": "Product reference", "section": "Reusable block", "field-row": "Flexible row",
  "source": "WordPress source", "extension": "Extension block",
};

export function listLabel(list: ListValue | undefined): BlockEditorMessage {
  return list ? list.ordered ? "Numbered list" : "Bulleted list" : "List";
}

export const targetLabels: Record<TransformTarget, BlockEditorMessage> = {
  "paragraph": "Paragraph", "heading": "Heading", "quote": "Quotation", "bulleted-list": "Bulleted list", "numbered-list": "Numbered list",
};

export interface InserterItem {
  key: InsertableBlock;
  label: BlockEditorMessage;
  description: BlockEditorMessage;
  category: "text" | "media" | "content";
  /** English search words; the translated label and description are searched too. */
  keywords: string[];
}

export const inserterItems: readonly InserterItem[] = [
  {key: "paragraph", label: "Paragraph", description: "Start with the basic building block of all text.", category: "text", keywords: ["text", "p", "body"]},
  {key: "heading", label: "Heading", description: "Introduce a new section and organize the article.", category: "text", keywords: ["title", "subheading", "h2", "h3"]},
  {key: "bulleted-list", label: "Bulleted list", description: "A list of points in no particular order.", category: "text", keywords: ["list", "ul", "bullets", "unordered"]},
  {key: "numbered-list", label: "Numbered list", description: "A list of steps or points in order.", category: "text", keywords: ["list", "ol", "steps", "ordered"]},
  {key: "quote", label: "Quotation", description: "Set off words someone said or wrote.", category: "text", keywords: ["quote", "blockquote", "cite", "citation"]},
  {key: "rich-text", label: "Rich text", description: "Several paragraphs with formatting in one block.", category: "text", keywords: ["text", "formatted", "paragraphs"]},
  {key: "image", label: "Image", description: "Insert an image from the media library.", category: "media", keywords: ["picture", "photo", "media", "img"]},
  {key: "resource", label: "Resource summary", description: "Link a published resource with its summary.", category: "content", keywords: ["resource", "download", "link", "card"]},
  {key: "product", label: "Product reference", description: "Select an approved product offer.", category: "content", keywords: ["product", "commerce", "offer", "sku"]},
  {key: "section", label: "Reusable block", description: "Show a saved revision of a reusable block.", category: "content", keywords: ["block", "section", "pattern", "synced", "reusable"]},
  {key: "field-row", label: "Flexible row", description: "Place a flexible content row from the custom fields.", category: "content", keywords: ["row", "field", "layout", "flexible"]},
];

/** Lowercase, without accents: "Цитата" and "cytat" match regardless of case and marks. */
export function searchText(value: string): string {
  // "ł" has no decomposition; Polish readers type "l" for it.
  return value.normalize("NFD").replace(/\p{M}/gu, "").toLocaleLowerCase().replace(/ł/g, "l");
}

/** True when every word of the query appears in one of the texts. */
export function matchesSearch(query: string, texts: readonly string[]): boolean {
  const words = searchText(query).split(/\s+/).filter(Boolean);
  const haystack = texts.map(searchText);
  return words.every(word => haystack.some(text => text.includes(word)));
}

// --- Creating blocks -------------------------------------------------------------------------

const emptyRichDocument = () => ({type: "doc", content: [{type: "paragraph"}]});
const newListValue = (ordered: boolean, items: ListItem[]): ListValue => ({ordered, items});

export interface NewBlocks {
  blocks: ObjectValue[];
  /** IDs of new list blocks, for list_blocks. */
  lists: string[];
  /** IDs of new flexible row blocks, for field_row_blocks. */
  fieldRows: string[];
}

export function newBlock(kind: InsertableBlock, makeID: () => string, row?: {field_id: string; row_id: string}): NewBlocks {
  const id = makeID();
  const single = (block: ObjectValue, extra: Partial<NewBlocks> = {}): NewBlocks => ({blocks: [block], lists: [], fieldRows: [], ...extra});
  switch (kind) {
    case "paragraph": return single({id, type: "core.paragraph", version: 1, attrs: {text: ""}});
    case "heading": return single({id, type: "core.heading", version: 2, attrs: {level: 2, document: plainHeadingDocument("")}});
    case "quote": return single({id, type: "core.rich-text", version: 1, attrs: {document: emptyRichDocument(), blockquote: true}});
    case "rich-text": return single({id, type: "core.rich-text", version: 1, attrs: {document: emptyRichDocument()}});
    case "bulleted-list":
    case "numbered-list":
      return single({id, type: "core.list", version: 1, attrs: newListValue(kind === "numbered-list", [{id: makeID(), content: []}])}, {lists: [id]});
    case "image": return single({id, type: "core.image", version: 1, attrs: {version_id: "", alt: "", caption: ""}});
    case "product": return single({id, type: "commerce.product", version: 1, attrs: {product_id: ""}});
    case "resource": return single({id, type: "library.resource-summary", version: 1, attrs: {content_id: ""}});
    case "section": return single({id, type: "core.section", version: 1, attrs: {}});
    case "field-row": return single({id, type: "core.field-row", version: 1, attrs: {...row}}, {fieldRows: [id]});
  }
}

export interface BlockPattern {
  key: string;
  title: BlockEditorMessage;
  description: BlockEditorMessage;
  keywords: string[];
  parts: InsertableBlock[];
}

/** Ready-made runs of native blocks. Their text starts empty; the author fills it in. */
export const blockPatterns: readonly BlockPattern[] = [
  {key: "heading-paragraph", title: "Heading and paragraph", description: "A section title with its first paragraph.",
    keywords: ["section", "title", "text"], parts: ["heading", "paragraph"]},
  {key: "introduction-list", title: "Introduction and list", description: "A paragraph that introduces a bulleted list.",
    keywords: ["list", "points", "summary"], parts: ["paragraph", "bulleted-list"]},
  {key: "numbered-steps", title: "Numbered steps", description: "A heading followed by steps in order.",
    keywords: ["how to", "steps", "instructions", "list"], parts: ["heading", "numbered-list"]},
  {key: "quotation-source", title: "Quotation with source", description: "A quotation and a line that names its source.",
    keywords: ["quote", "citation", "testimonial"], parts: ["quote", "paragraph"]},
  {key: "image-text", title: "Image and text", description: "An image followed by a paragraph about it.",
    keywords: ["picture", "photo", "media", "caption"], parts: ["image", "paragraph"]},
];

export function patternBlocks(pattern: BlockPattern, makeID: () => string): NewBlocks {
  const result: NewBlocks = {blocks: [], lists: [], fieldRows: []};
  for (const part of pattern.parts) {
    const created = newBlock(part, makeID);
    if (part === "numbered-list" || part === "bulleted-list") {
      const attrs = created.blocks[0].attrs as ListValue;
      attrs.items = [attrs.items[0], {id: makeID(), content: []}, {id: makeID(), content: []}];
    }
    result.blocks.push(...created.blocks);
    result.lists.push(...created.lists);
  }
  return result;
}

// --- Duplicating ----------------------------------------------------------------------------

function renumberList(list: ListValue, makeID: () => string): ListValue {
  return {...list, items: list.items.map(item => ({...item, id: makeID(), ...(item.list ? {list: renumberList(item.list, makeID)} : {})}))};
}

/** A copy with new IDs, or undefined for blocks a copy could break (rows, imports, extensions). */
export function duplicateBlock(block: ObjectValue, kind: BlockKind, makeID: () => string): NewBlocks | undefined {
  if (kind === "field-row" || kind === "source" || kind === "extension") return;
  const copy = structuredClone(block);
  copy.id = makeID();
  if (kind === "list") {
    copy.attrs = renumberList(copy.attrs as ListValue, makeID);
    return {blocks: [copy], lists: [String(copy.id)], fieldRows: []};
  }
  return {blocks: [copy], lists: [], fieldRows: []};
}

/** Every list item ID inside a list, for the document's item budget. */
export function listItemCount(list: ListValue): number {
  return list.items.reduce((count, item) => count + 1 + (item.list ? listItemCount(item.list) : 0), 0);
}

// --- Text of a block ------------------------------------------------------------------------

type Runs = RichTextRun[];

const runsOf = (paragraph: unknown): Runs | undefined => {
  const node = object(paragraph);
  if (node?.type !== "paragraph") return;
  const content = node.content ?? [];
  return Array.isArray(content) ? content as Runs : undefined;
};

function documentParagraphs(document: unknown): Runs[] | undefined {
  const doc = object(document);
  if (doc?.type !== "doc" || !Array.isArray(doc.content)) return;
  const paragraphs: Runs[] = [];
  for (const paragraph of doc.content) {
    const runs = runsOf(paragraph);
    if (!runs) return;
    paragraphs.push(runs);
  }
  return paragraphs;
}

const plainRuns = (text: string): Runs => plainHeadingDocument(text).content[0].content ?? [];

/** The block's text as paragraphs of runs: one for a paragraph or heading, one per item of a flat list. */
export function blockParagraphs(block: ObjectValue, kind: BlockKind, list?: ListValue): Runs[] | undefined {
  const attrs = object(block.attrs);
  if (kind === "paragraph") return typeof attrs?.text === "string" ? [plainRuns(attrs.text)] : undefined;
  if (kind === "heading") {
    if (block.version === 1) return typeof attrs?.text === "string" ? [plainRuns(attrs.text)] : undefined;
    const paragraphs = documentParagraphs(attrs?.document);
    return paragraphs?.length === 1 ? paragraphs : undefined;
  }
  if (kind === "rich-text" || kind === "quote") return documentParagraphs(attrs?.document);
  if (kind === "list" && list && list.items.every(item => !item.list && Array.isArray(item.content))) return list.items.map(item => item.content as Runs);
}

function runsText(runs: Runs): string {
  return runs.map(run => run.type === "hardBreak" ? "\n" : typeof run.text === "string" ? run.text : "").join("");
}

/** Plain text when the runs carry no formatting, else undefined. */
function plainText(runs: Runs): string | undefined {
  return runs.every(run => run.type === "hardBreak" || (run.type === "text" && !run.marks?.length)) ? runsText(runs) : undefined;
}

function nestedListText(list: ListValue): string[] {
  return list.items.flatMap(item => [Array.isArray(item.content) ? runsText(item.content as Runs) : "", ...(item.list ? nestedListText(item.list) : [])]);
}

/** The words after "/" when a paragraph (or one-paragraph rich text) holds only "/words": the "/" menu's search. */
export function slashQuery(block: ObjectValue, kind: BlockKind): string | undefined {
  if (kind !== "paragraph" && kind !== "rich-text") return;
  const paragraphs = blockParagraphs(block, kind);
  const text = paragraphs?.length === 1 ? plainText(paragraphs[0]) : undefined;
  return text === undefined ? undefined : /^\/([^\s/]{0,40})$/u.exec(text)?.[1];
}

/** Readable text for the list view, the outline and the counts. */
export function blockText(block: ObjectValue, kind: BlockKind, list?: ListValue): string {
  if (kind === "list" && list) return nestedListText(list).join("\n");
  const attrs = object(block.attrs);
  if (kind === "image") return str(attrs?.caption) || str(attrs?.alt);
  if (kind === "resource") return str(attrs?.label);
  if (kind === "product") return str(attrs?.product_id);
  const paragraphs = blockParagraphs(block, kind, list);
  return paragraphs ? paragraphs.map(runsText).join("\n") : "";
}

// --- Transforms -----------------------------------------------------------------------------

export interface TransformResult extends NewBlocks {
  /** True when the first new block keeps the original block's ID. */
  keepsID: boolean;
}

function paragraphBlock(id: string, runs: Runs): ObjectValue {
  const text = plainText(runs);
  return text !== undefined
    ? {id, type: "core.paragraph", version: 1, attrs: {text}}
    : {id, type: "core.rich-text", version: 1, attrs: {document: {type: "doc", content: [runs.length ? {type: "paragraph", content: runs} : {type: "paragraph"}]}}};
}

const paragraphNode = (runs: Runs) => runs.length ? {type: "paragraph", content: runs} : {type: "paragraph"};

/** The block in another kind's shape, or undefined when the format cannot hold it as that kind. */
export function transformBlock(block: ObjectValue, kind: BlockKind, target: TransformTarget, makeID: () => string, list?: ListValue): TransformResult | undefined {
  const id = str(block.id);
  const result = (blocks: ObjectValue[], lists: string[] = []): TransformResult => ({blocks, lists, fieldRows: [], keepsID: true});
  if (kind === "list" && list && (target === "bulleted-list" || target === "numbered-list")) {
    const ordered = target === "numbered-list";
    if (ordered === list.ordered) return;
    return result([{...block, attrs: ordered ? {...list, ordered} : {ordered, items: list.items}}], [id]);
  }
  const paragraphs = blockParagraphs(block, kind, list);
  if (!paragraphs || !["paragraph", "rich-text", "quote", "heading", "list"].includes(kind)) return;
  const level = kind === "heading" && typeof object(block.attrs)?.level === "number" ? object(block.attrs)?.level : 2;
  switch (target) {
    case "paragraph": {
      if (kind === "paragraph" || (kind === "rich-text" && paragraphs.length === 1 && plainText(paragraphs[0]) === undefined)) return;
      const source = paragraphs.length ? paragraphs : [[]];
      return result(source.map((runs, index) => paragraphBlock(index ? makeID() : id, runs)));
    }
    case "heading":
      if (kind === "heading" || paragraphs.length !== 1 || paragraphs[0].some(run => run.type === "hardBreak")) return;
      return result([{id, type: "core.heading", version: 2, attrs: {level, document: {type: "doc", content: [paragraphNode(paragraphs[0])]}}}]);
    case "quote":
      if (kind === "quote") return;
      return result([{id, type: "core.rich-text", version: 1, attrs: {document: {type: "doc", content: (paragraphs.length ? paragraphs : [[]]).map(paragraphNode)}, blockquote: true}}]);
    case "bulleted-list":
    case "numbered-list": {
      if (kind === "list") return;
      const items = (paragraphs.length ? paragraphs : [[]]).flatMap(runs => {
        // A plain paragraph's lines become items; formatted runs stay one item each.
        const text = plainText(runs);
        return text === undefined ? [runs] : (text.split("\n").filter(line => line.trim()).map(plainRuns) as Runs[]).concat(text.trim() ? [] : [[]]);
      });
      return result([{id, type: "core.list", version: 1, attrs: newListValue(target === "numbered-list", items.map(content => ({id: makeID(), content})))}], [id]);
    }
  }
}

/** Kinds the block can become, in menu order. */
export function transformTargets(block: ObjectValue, kind: BlockKind, list?: ListValue): TransformTarget[] {
  const probe = () => "00000000-0000-4000-8000-000000000000";
  return (["paragraph", "heading", "quote", "bulleted-list", "numbered-list"] as const)
    .filter(target => !!transformBlock(block, kind, target, probe, list));
}

// --- Outline and counts ---------------------------------------------------------------------

export interface OutlineHeading {id: string; level: number; text: string; skipped: boolean}
export interface DocumentOutline {words: number; characters: number; minutes: number; headings: OutlineHeading[]}

const wordPattern = /[\p{L}\p{N}]+(?:['’][\p{L}\p{N}]+)*/gu;

export function documentOutline(entries: readonly {block: ObjectValue; kind: BlockKind; list?: ListValue}[]): DocumentOutline {
  let words = 0, characters = 0;
  const headings: OutlineHeading[] = [];
  let previous = 1;
  for (const {block, kind, list} of entries) {
    const text = blockText(block, kind, list);
    words += text.match(wordPattern)?.length ?? 0;
    characters += Array.from(text.replace(/\s+/g, "")).length;
    if (kind === "heading") {
      const level = Number(object(block.attrs)?.level) || 2;
      headings.push({id: str(block.id), level, text: text.replace(/\s+/g, " ").trim(), skipped: level > previous + 1});
      previous = level;
    }
  }
  return {words, characters, minutes: words ? Math.max(1, Math.round(words / 200)) : 0, headings};
}

/** A one-line excerpt for the list view. */
export function excerpt(text: string, limit = 48): string {
  const line = text.replace(/\s+/g, " ").trim();
  const chars = Array.from(line);
  return chars.length > limit ? chars.slice(0, limit - 1).join("") + "…" : line;
}
