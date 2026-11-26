import type {JSONContent} from "@tiptap/core";

type RichTextMark =
  | {type: "bold" | "italic" | "strike" | "code" | "superscript" | "subscript"}
  | {type: "link"; attrs: RichTextLink};

export interface RichTextLink {href: string; target?: "_blank" | "_self"; rel?: string;}

export type RichTextRun =
  | {type: "text"; text: string; marks?: RichTextMark[]}
  | {type: "hardBreak"};

export interface RichTextDocument {
  type: "doc";
  content: {type: "paragraph"; content?: RichTextRun[]}[];
}

const encoder = new TextEncoder();
const richTextRelation = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;

// Use HTML's ASCII whitespace and preserve first-seen token order.
export function normalizeRichTextRel(value: string): string | undefined {
  if (value.length > 256) return;
  const tokens = new Set<string>();
  for (const token of value.split(/[\t\n\f\r ]+/)) {
    if (!token) continue;
    if (!richTextRelation.test(token)) return;
    const normalized = token.toLowerCase();
    if (normalized === "opener") return;
    tokens.add(normalized);
  }
  return [...tokens].join(" ");
}

// Keep the editor's URL policy aligned with content.AllowedRichTextLink.
export function allowedRichTextLink(href: string): boolean {
  if (!href || encoder.encode(href).length > 2048 || /[\\\p{Cc}\p{White_Space}]/u.test(href)) return false;

  const fragment = href.indexOf("#");
  const beforeFragment = fragment < 0 ? href : href.slice(0, fragment);
  const query = beforeFragment.indexOf("?");
  const path = query < 0 ? beforeFragment : beforeFragment.slice(0, query);
  if (/%(?![\da-f]{2})/i.test(path) || (fragment >= 0 && /%(?![\da-f]{2})/i.test(href.slice(fragment + 1)))) return false;

  if (/^[^/]*:/.test(path)) {
    if (!/^https:\/\/[^/]/i.test(path)) return false;
    const authority = path.slice("https://".length).split("/", 1)[0];
    if (authority.includes("@") || /%[0-7][\da-f]/i.test(authority)) return false;
    try {
      return !!new URL(href).hostname;
    } catch {
      return false;
    }
  }

  // Go checks the decoded path, so an encoded authority or backslash fails too.
  const decoded = path.replace(/%([\da-f]{2})/gi, (_, hex) => String.fromCharCode(parseInt(hex, 16)));
  return !decoded.startsWith("//") && !decoded.includes("\\");
}

function object(value: unknown, keys: readonly string[]): Record<string, unknown> | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return;
  const record = value as Record<string, unknown>;
  if (Object.keys(record).every(key => keys.includes(key))) return record;
}

export function readRichTextLink(value: unknown, editorDefaults = false): RichTextLink | undefined {
  const attrs = object(value, ["href", "target", "rel"]);
  if (typeof attrs?.href !== "string" || !allowedRichTextLink(attrs.href)) return;
  const rawTarget = editorDefaults && attrs.target === null ? undefined : attrs.target;
  if (typeof rawTarget === "string" && /[^\x00-\x7f]/.test(rawTarget)) return;
  const target = typeof rawTarget === "string" ? rawTarget.toLowerCase() : rawTarget;
  const rel = editorDefaults && attrs.rel === null ? undefined : attrs.rel;
  if (target !== undefined && target !== "" && target !== "_self" && target !== "_blank") return;
  if (rel !== undefined && typeof rel !== "string") return;
  const normalized = typeof rel === "string" ? normalizeRichTextRel(rel) : "";
  if (normalized === undefined) return;
  return {href:attrs.href, ...(target ? {target} : {}), ...(normalized ? {rel:normalized} : {})};
}

export function renderedRichTextLink(value: unknown): RichTextLink | undefined {
  const link = readRichTextLink(value, true);
  if (link?.target === "_blank" && !link.rel?.split(" ").includes("noopener")) {
    return {...link, rel:link.rel ? link.rel + " noopener" : "noopener"};
  }
  return link;
}

function readMark(value: unknown, editorDefaults = false): RichTextMark | undefined {
  const mark = object(value, ["type", "attrs"]);
  switch (mark?.type) {
    case "bold":
    case "italic":
    case "strike":
    case "code":
    case "superscript":
    case "subscript":
      if (mark.attrs === undefined) return {type: mark.type};
      break;
    case "link": {
      const attrs = readRichTextLink(mark.attrs, editorDefaults);
      if (attrs) return {type: "link", attrs};
      break;
    }
  }
}

export function richMarksConflict(left: RichTextMark["type"], right: RichTextMark["type"]): boolean {
  return left === right || left === "superscript" && right === "subscript" || left === "subscript" && right === "superscript";
}

function readRuns(value: unknown): RichTextRun[] | undefined {
  if (!Array.isArray(value)) return;
  const runs: RichTextRun[] = [];
  for (const raw of value) {
    const run = object(raw, ["type", "text", "marks"]);
    if (!run || (run.marks != null && !Array.isArray(run.marks))) return;
    const rawMarks = run.marks ?? [];
    if (run.type === "hardBreak" && run.text == null && !rawMarks.length) {
      runs.push({type: "hardBreak"});
      continue;
    }
    if (run.type !== "text" || typeof run.text !== "string" || !run.text || rawMarks.length > 6) return;
    const marks: RichTextMark[] = [];
    for (const rawMark of rawMarks) {
      const mark = readMark(rawMark);
      if (!mark || marks.some(existing => richMarksConflict(existing.type, mark.type))) return;
      marks.push(mark);
    }
    runs.push(marks.length ? {type: "text", text: run.text, marks} : {type: "text", text: run.text});
  }
  return runs;
}

function paragraph(runs: RichTextRun[]): RichTextDocument["content"][number] {
  return runs.length ? {type: "paragraph", content: runs} : {type: "paragraph"};
}

export function toEditorDocument(value: unknown): JSONContent | undefined {
  const doc = object(value, ["type", "content"]);
  if (doc?.type !== "doc" || !Array.isArray(doc.content)) return;
  const content: RichTextDocument["content"] = [];
  for (const raw of doc.content) {
    const node = object(raw, ["type", "content"]);
    if (node?.type !== "paragraph") return;
    const runs = readRuns(node.content ?? []);
    if (!runs) return;
    content.push(paragraph(runs));
  }
  return {type: "doc", content: content.length ? content : [paragraph([])]};
}

export function toEditorRuns(value: unknown): JSONContent | undefined {
  const runs = readRuns(value);
  if (runs) return {type: "doc", content: [paragraph(runs)]};
}

export function headingLevel(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 2 && value <= 6;
}

export function toEditorHeading(value: unknown): JSONContent | undefined {
  const attrs = object(value, ["level", "document"]);
  if (!attrs || !headingLevel(attrs.level)) return;
  const doc = object(attrs.document, ["type", "content"]);
  if (Array.isArray(doc?.content) && doc.content.length === 1) return toEditorDocument(doc);
}

export function plainHeadingDocument(value: string): RichTextDocument {
  const runs = value.split(/\r\n?|\n/).flatMap((line, index): RichTextRun[] => [
    ...(index ? [{type: "hardBreak"} as const] : []),
    ...(line ? [{type: "text", text: line} as const] : []),
  ]);
  return {type: "doc", content: [paragraph(runs)]};
}

function serializeRuns(nodes: JSONContent[] = []): RichTextRun[] {
  return nodes.flatMap((node): RichTextRun[] => {
    // ProseMirror can inherit text marks on inline nodes during editing.
    if (node.type === "hardBreak") return [{type: "hardBreak"}];
    if (node.type !== "text" || !node.text) return [];
    const marks = (node.marks ?? []).map(mark => readMark(mark, true)).filter(mark => mark !== undefined);
    return [marks.length ? {type: "text", text: node.text, marks} : {type: "text", text: node.text}];
  });
}

export function fromEditorDocument(value: JSONContent): RichTextDocument {
  return {type: "doc", content: (value.content ?? []).map(node => paragraph(serializeRuns(node.content)))};
}

export function fromEditorRuns(value: JSONContent): RichTextRun[] {
  return serializeRuns(value.content?.[0]?.content);
}
