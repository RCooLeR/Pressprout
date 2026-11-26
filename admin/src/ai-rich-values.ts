// Raw rich-text coordinates are guarded by one shared topology and occurrence snapshot per block.
import {canonicalJSON} from "./api";
import {toEditorDocument, toEditorHeading} from "./rich-document";
import type {SuggestionField} from "./ai-suggestion-values";
import {writingFieldLabels} from "./ai-writing-messages";
import type {AIWritingTranslator} from "./ai-writing-messages";

type ObjectValue = Record<string, unknown>;

interface RichBlockGuard {
  topology: string;
  texts: readonly string[];
}

export interface RichTargetGuard {
  block: RichBlockGuard;
  paragraph: number;
  run: number;
  ordinal: number;
}

const comparisons = new WeakMap<RichBlockGuard, WeakMap<RichBlockGuard, boolean>>();
const boundaryStart = (text: string) => text.match(/^\p{White_Space}*/u)![0];
const boundaryEnd = (text: string) => text.match(/\p{White_Space}*$/u)![0];
const plainRun = (text: string) => /\P{White_Space}/u.test(text) && !/(?!\t)\p{Cc}|[\u2028\u2029]/u.test(text) &&
  !/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/u.test(text);

function object(value: unknown): ObjectValue | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? value as ObjectValue : undefined;
}

export function richSuggestionFields(block: ObjectValue, blockIndex: number, alternate?: AIWritingTranslator): SuggestionField[] {
  const attrs = object(block.attrs);
  const doc = object(attrs?.document);
  const heading = block.type === "core.heading";
  if (!attrs || !doc || (heading ? !toEditorHeading(attrs) :
    Object.keys(attrs).some(key => key !== "document" && key !== "blockquote") ||
      ("blockquote" in attrs && typeof attrs.blockquote !== "boolean") || !toEditorDocument(doc)) ||
    !Array.isArray(doc.content) || doc.content.length > 10000) return [];

  const leaves: {paragraph: number; run: number; ordinal: number; text: string}[] = [];
  const texts: string[] = [];
  const paragraphs = [];
  let nodes = doc.content.length;

  for (const [paragraph, raw] of doc.content.entries()) {
    const entry = object(raw)!;
    const content = Array.isArray(entry.content) ? entry.content : [];
    nodes += content.length;
    if (content.length > 10000 || nodes > 10000) return [];
    const topology = content.map((raw, run) => {
      const node = object(raw)!;
      if (node.type !== "text") return node;
      const text = node.text as string;
      const ordinal = texts.length;
      texts.push(text);
      if (plainRun(text)) leaves.push({paragraph, run, ordinal, text});
      return {...node, text: undefined};
    });
    paragraphs.push({...entry, ...(Array.isArray(entry.content) ? {content: topology} : {})});
  }
  const guard: RichBlockGuard = {
    topology: canonicalJSON({...block, attrs: {...attrs, document: {...doc, content: paragraphs}}}),
    texts,
  };
  const label = heading ? "Heading {number}, text {run}" : attrs.blockquote ?
    "Quotation {number}, paragraph {paragraph}, text {run}" : "Rich text {number}, paragraph {paragraph}, text {run}";
  return leaves.map(({paragraph, run, ordinal, text}) => ({
    field: `block:${String(block.id).toLowerCase()}:rich:${paragraph}:${run}`,
    ...writingFieldLabels(label, alternate, {number:blockIndex + 1, paragraph:paragraph + 1, run:run + 1}),
    value: text,
    rich: {block: guard, paragraph, run, ordinal},
  }));
}

export function sameRichTarget(current: RichTargetGuard | undefined, saved: RichTargetGuard | undefined): boolean {
  if (!current || !saved) return current === saved;
  if (current.paragraph !== saved.paragraph || current.run !== saved.run || current.ordinal !== saved.ordinal) return false;
  const currentBlock = current.block;
  const savedBlock = saved.block;
  if (currentBlock === savedBlock) return true;
  let cache = comparisons.get(currentBlock);
  const known = cache?.get(savedBlock);
  if (known !== undefined) return known;
  if (!cache) {
    cache = new WeakMap();
    comparisons.set(currentBlock, cache);
  }
  // Compare occurrence order exactly once for selected siblings, including repeated text.
  const matches = currentBlock.topology === savedBlock.topology && currentBlock.texts.length === savedBlock.texts.length &&
    currentBlock.texts.every((text, index) => text === savedBlock.texts[index]);
  cache.set(savedBlock, matches);
  return matches;
}

export function validRichReplacement(original: string, value: string): boolean {
  return plainRun(value) && boundaryStart(original) === boundaryStart(value) && boundaryEnd(original) === boundaryEnd(value);
}

export function replaceRichText(block: ObjectValue, guard: RichTargetGuard, value: string): ObjectValue {
  const attrs = object(block.attrs)!;
  const doc = object(attrs.document)!;
  const content = (doc.content as unknown[]).map((raw, paragraphIndex) => {
    if (paragraphIndex !== guard.paragraph) return raw;
    const paragraph = object(raw)!;
    return {
      ...paragraph,
      content: (paragraph.content as unknown[]).map((raw, runIndex) =>
        runIndex === guard.run ? {...object(raw), text: value} : raw),
    };
  });
  return {...block, attrs: {...attrs, document: {...doc, content}}};
}

export function rebaseRichReview(fields: SuggestionField[], accepted: SuggestionField, value: string): SuggestionField[] {
  if (!accepted.rich) return fields;
  const target = accepted.rich;
  const original = target.block;
  // Advance only the accepted substitution so later independent approvals remain valid.
  const next: RichBlockGuard = {
    topology: original.topology,
    texts: original.texts.map((text, index) => index === target.ordinal ? value : text),
  };
  return fields.map(field => field.rich?.block === original ? {
    ...field,
    value: field.field === accepted.field ? value : field.value,
    rich: {...field.rich, block: next},
  } : field);
}
