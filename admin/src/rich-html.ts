import {readRichTextLink, richMarksConflict, type RichTextDocument, type RichTextLink, type RichTextRun} from "./rich-document";

type TextRun = Extract<RichTextRun, {type: "text"}>;
type RichMark = NonNullable<TextRun["marks"]>[number];
type MarkType = RichMark["type"];
type Paragraph = RichTextDocument["content"][number];
type HeadingLevel = 1 | 2 | 3 | 4 | 5 | 6;
type HeadingTag = `h${HeadingLevel}`;
type ListItem = {type: "listItem"; attrs: {wrapLabel: boolean}; content: [Paragraph, ...FlowBlock[]]};
type FlowBlock =
  | Paragraph
  | {type: "heading"; attrs: {level: HeadingLevel; id?: string}; content?: RichTextRun[]}
  | {type: "blockquote"; content: FlowBlock[]}
  | {type: "bulletList"; content: ListItem[]}
  | {type: "orderedList"; attrs: {start: number}; content: ListItem[]};

/**
 * An image between the text blocks of an article body: one library version with the article's own
 * alt text and caption (a core.image block). Only the classic editor's body accepts it; rich HTML
 * fields never do. Source form: <figure><img data-version-id="…" alt="…"><figcaption>…</figcaption></figure>,
 * with role="presentation" (and empty alt text) on a decorative image.
 */
export interface RichHTMLImage {
  type: "image";
  attrs: {versionID: string; alt: string; caption: string; decorative: boolean};
}
type RichHTMLBlock = FlowBlock | RichHTMLImage;

export interface RichHTMLDocument {
  type: "doc";
  content: RichHTMLBlock[];
}

/** What a source may contain besides the rich HTML field vocabulary. */
export interface RichHTMLOptions {
  /** Accept top-level images (the classic editor's body). */
  images?: boolean;
}

/** The byte limits of a core.image block's texts. */
export const richHTMLImageLimits = {alt: 2048, caption: 8192} as const;
const versionPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** True when the image's attributes fit a core.image block. */
export function validRichHTMLImage(attrs: RichHTMLImage["attrs"]): boolean {
  return typeof attrs.versionID === "string" && versionPattern.test(attrs.versionID) && typeof attrs.alt === "string" &&
    typeof attrs.caption === "string" && typeof attrs.decorative === "boolean" && !attrs.alt.includes("\0") && !attrs.caption.includes("\0") &&
    !(attrs.decorative && attrs.alt !== "") && encoder.encode(attrs.alt).length <= richHTMLImageLimits.alt &&
    encoder.encode(attrs.caption).length <= richHTMLImageLimits.caption;
}

type FlowFrame = {
  kind: "flow";
  tag: "doc" | "blockquote" | "li";
  blocks: RichHTMLBlock[];
  implicit: boolean;
  wrapLabel?: boolean;
};
type Frame =
  | FlowFrame
  | {kind: "text"; tag: "p" | HeadingTag; id?: string}
  | {kind: "list"; tag: "ul" | "ol"; start: number; items: ListItem[]};

const headingAnchorPattern = /^[a-z][a-z0-9-]{0,63}$/;

/** Matches Go's content.ValidDesignAnchor: lowercase letter + up to 63 letters/digits/hyphens, never a UUID. */
export function validHeadingID(value: string): boolean {
  return headingAnchorPattern.test(value) && !versionPattern.test(value);
}

export const richHTMLLimits = {maxSourceBytes: 2 * 1024 * 1024, maxNodes: 20000, maxDepth: 32} as const;
const {maxSourceBytes, maxNodes, maxDepth} = richHTMLLimits;
const encoder = new TextEncoder();
const markTags = new Map<string, Exclude<MarkType, "link">>([
  ["b", "bold"], ["strong", "bold"],
  ["i", "italic"], ["em", "italic"],
  ["s", "strike"], ["strike", "strike"], ["del", "strike"],
  ["code", "code"], ["sup", "superscript"], ["sub", "subscript"],
]);
const outputTags = {bold: "strong", italic: "em", strike: "s", code: "code", superscript: "sup", subscript: "sub"};
// Make the link the outermost mark so changes in emphasis do not split it.
const markOrder: MarkType[] = ["link", "bold", "italic", "strike", "code", "superscript", "subscript"];
const htmlSpace = /^[\t\n\f ]*$/;
const htmlSpaceCharacter = /[\t\n\f ]/;
const shortcodeStart = /\[\/?[a-z0-9_][\w-]*(?=[\s/\]])/i;
const headingTag = (tag: string): tag is HeadingTag => /^h[1-6]$/.test(tag);
const flow = (tag: FlowFrame["tag"]): FlowFrame => ({kind: "flow", tag, blocks: [], implicit: false});

function trimHTMLSpace(value: string): string {
  let start = 0;
  let end = value.length;
  while (start < end && htmlSpaceCharacter.test(value[start])) start++;
  while (end > start && htmlSpaceCharacter.test(value[end - 1])) end--;
  return value.slice(start, end);
}

function sameMark(mark: RichMark, next: RichMark): boolean {
  return mark.type === next.type && (mark.type !== "link" || (next.type === "link" &&
    mark.attrs.href === next.attrs.href && mark.attrs.target === next.attrs.target && mark.attrs.rel === next.attrs.rel));
}

function sameMarks(left: RichMark[] = [], right: RichMark[] = []): boolean {
  return left.length === right.length && left.every((mark, index) => sameMark(mark, right[index]));
}

// The image source form, matched after "<figure>": one image and an optional plain-text caption.
const figurePattern = /[\t\n\f ]*<img((?:[\t\n\f ]+[a-z][a-z-]*[\t\n\f ]*=[\t\n\f ]*(?:"[^"<]*"|'[^'<]*')){1,3})[\t\n\f ]*\/?>[\t\n\f ]*(?:<figcaption>([^<]*)<\/figcaption>[\t\n\f ]*)?<\/figure>/iy;
const imageAttributePattern = /[\t\n\f ]+([a-z][a-z-]*)[\t\n\f ]*=[\t\n\f ]*(?:"([^"<]*)"|'([^'<]*)')/gi;

export function parseRichHTML(source: string, options: RichHTMLOptions = {}): RichHTMLDocument | undefined {
  if (source.length > maxSourceBytes || encoder.encode(source).length > maxSourceBytes || source.includes("\0")) return;
  if (source.includes("]") && shortcodeStart.test(source)) return;

  const text = trimHTMLSpace(source.replace(/\r\n?/g, "\n"));
  const root = flow("doc");
  const frames: Frame[] = [root];
  const stack: {tag: string; mark: RichMark}[] = [];
  let runs: RichTextRun[] = [];
  let followsBreakTag = false;
  let anchorHasText = false;
  let nodes = 0;
  let entities: HTMLTextAreaElement | undefined;
  let attributes: HTMLTemplateElement | undefined;

  function readText(value: string): string {
    if (!value.includes("&")) return value;
    // The browser supplies the HTML entity table. Escaping every '<' keeps
    // this input inside the detached textarea's text context.
    entities ??= document.createElement("textarea");
    entities.innerHTML = value.replace(/</g, "&lt;");
    return entities.textContent ?? "";
  }

  function readAttribute(value: string): string {
    if (!value.includes("&")) return value;
    // A fixed inert element decodes references using HTML's attribute rules.
    attributes ??= document.createElement("template");
    attributes.innerHTML = '<i data-value="' + value.replace(/[<">]/g, char => escapeCharacter(char)) + '"></i>';
    return attributes.content.firstElementChild?.getAttribute("data-value") ?? "";
  }

  function addText(value: string): void {
    const decoded = readText(value);
    if (!decoded) return;
    anchorHasText ||= !htmlSpace.test(decoded);
    const marks = stack.map(entry => entry.mark);
    const last = runs.at(-1);
    if (last?.type === "text" && sameMarks(last.marks, marks)) {
      last.text += decoded;
      return;
    }
    runs.push(marks.length ? {type: "text", text: decoded, marks} : {type: "text", text: decoded});
    nodes++;
  }

  function addBreak(): void {
    runs.push({type: "hardBreak"});
    nodes++;
  }

  function paragraph(): Paragraph {
    const node: Paragraph = runs.length ? {type: "paragraph", content: runs} : {type: "paragraph"};
    runs = [];
    nodes++;
    return node;
  }

  function startInline(frame: Frame): boolean {
    if (frame.kind === "text") return true;
    if (frame.kind !== "flow") return false;
    frame.implicit = true;
    return true;
  }

  function addSourceText(value: string, atFlowBoundary = false): boolean {
    const frame = frames[frames.length - 1];
    if (frame.kind !== "text" && (frame.kind !== "flow" || (!frame.implicit && !stack.length))) {
      if (htmlSpace.test(value)) return true;
    }
    if (!startInline(frame)) return false;
    if (frame.kind === "flow" && !stack.length) {
      // Indentation next to block markup is structural. Keep spaces between
      // inline tags in the same paragraph.
      if (!runs.length || atFlowBoundary) {
        let start = 0;
        let end = value.length;
        if (!runs.length) while (start < end && htmlSpaceCharacter.test(value[start])) start++;
        if (atFlowBoundary) {
          while (end > start && htmlSpaceCharacter.test(value[end - 1])) end--;
          if (!value.slice(end).includes("\n")) end = value.length;
        }
        value = value.slice(start, end);
      }
    }
    if (followsBreakTag && value.startsWith("\n")) {
      // wpautop leaves the formatting newline immediately after a break tag.
      if (/^\n[\t\f ]*\n/.test(value)) return false;
      value = value.slice(1);
    }
    if (!value.includes("\n")) {
      addText(value);
      return true;
    }
    if (stack.some(entry => entry.mark.type === "link")) return false;
    // WordPress splits bare prose into paragraphs at blank lines. In an
    // explicit text block or mark that split can change markup.
    if ((frame.kind !== "flow" || stack.length) &&
        (/^[\t\f ]*\n|\n[\t\f ]*$|\n[\t\f ]*\n/.test(value))) return false;
    const parts = value.split(/(\n(?:[\t\f ]*\n)+|\n)/);
    for (const [index, part] of parts.entries()) {
      if (index % 2 === 0) addText(part);
      else if (part === "\n") addBreak();
      else if (frame.kind === "flow") frame.blocks.push(paragraph());
      if (nodes > maxNodes) return false;
    }
    return true;
  }

  const tagPattern = /<(\/?)([a-z][a-z0-9]*)((?:[\t\n\f ]+[a-z]+[\t\n\f ]*=[\t\n\f ]*(?:"[^"<]*"|'[^'<]*'|[^\t\n\f "'=/<>]+)){0,3})[\t\n\f ]*(\/?)>/iy;
  const attributePattern = /[\t\n\f ]+([a-z]+)[\t\n\f ]*=[\t\n\f ]*(?:"([^"<]*)"|'([^'<]*)'|([^\t\n\f "'=/<>]+))/gi;
  let cursor = 0;
  while (cursor < text.length) {
    const nextTag = text.indexOf("<", cursor);
    if (nextTag < 0) {
      if (!addSourceText(text.slice(cursor))) return;
      break;
    }
    tagPattern.lastIndex = nextTag;
    const token = tagPattern.exec(text);
    if (!token) return;
    const [, closing, rawTag, attrSource, selfClosing] = token;
    const tag = rawTag.toLowerCase();
    const hasAttrs = !!attrSource;
    const structural = tag === "p" || headingTag(tag) || tag === "blockquote" || tag === "li" || tag === "ul" || tag === "ol";
    const precedingText = text.slice(cursor, nextTag);
    const followsBareBreak = followsBreakTag && htmlSpace.test(precedingText);
    if (!addSourceText(precedingText, structural || tag === "figure")) return;
    cursor = tagPattern.lastIndex;
    followsBreakTag = tag === "br";

    const parent = frames[frames.length - 1];
    if (tag === "figure") {
      // An image is a block of its own between the article's text blocks: never inside a quote,
      // a list or formatting.
      if (!options.images || closing || hasAttrs || selfClosing || stack.length || frames.length !== 1 || parent.kind !== "flow") return;
      if (parent.implicit) {
        parent.blocks.push(paragraph());
        parent.implicit = false;
      }
      figurePattern.lastIndex = cursor;
      const figure = figurePattern.exec(text);
      if (!figure) return;
      cursor = figurePattern.lastIndex;
      followsBreakTag = false;
      const authored: Record<string, string> = {};
      for (const [, name, doubleQuoted, singleQuoted] of figure[1].matchAll(imageAttributePattern)) {
        const key = name.toLowerCase();
        if (Object.hasOwn(authored, key)) return;
        authored[key] = readAttribute(doubleQuoted ?? singleQuoted);
      }
      const {"data-version-id": versionID, alt, role, ...extra} = authored;
      if (Object.keys(extra).length || versionID === undefined || alt === undefined || (role !== undefined && role !== "presentation")) return;
      const attrs = {versionID: versionID.toLowerCase(), alt, caption: figure[2] === undefined ? "" : readText(figure[2]), decorative: role === "presentation"};
      if (!validRichHTMLImage(attrs)) return;
      parent.blocks.push({type: "image", attrs});
      if (++nodes > maxNodes) return;
      continue;
    }
    if (!closing && tag !== "br" && frames.length - 1 + stack.length >= maxDepth) return;
    if (structural) {
      if (stack.length || selfClosing) return;
      if (closing) {
        if (hasAttrs || parent.tag !== tag) return;
        frames.pop();
        const destination = frames[frames.length - 1];
        if (parent.kind === "flow") {
          if (!parent.blocks.length || parent.implicit) parent.blocks.push(paragraph());
          if (parent.tag === "li") {
            const [first, ...rest] = parent.blocks;
            if (destination.kind !== "list" || first.type !== "paragraph") return;
            destination.items.push({type: "listItem", attrs: {wrapLabel: parent.wrapLabel ?? false}, content: [first, ...rest as FlowBlock[]]});
          } else {
            if (destination.kind !== "flow") return;
            // Images only join the document itself, never a quote or a list item.
            destination.blocks.push({type: "blockquote", content: parent.blocks as FlowBlock[]});
          }
          nodes++;
        } else if (destination.kind === "flow") {
          if (parent.kind === "list") {
            if (!parent.items.length) return;
            destination.blocks.push(parent.tag === "ul"
              ? {type: "bulletList", content: parent.items}
              : {type: "orderedList", attrs: {start: parent.start}, content: parent.items});
            nodes++;
          } else if (parent.tag === "p") {
            if (destination.tag === "li" && !destination.blocks.length) destination.wrapLabel = true;
            destination.blocks.push(paragraph());
          } else {
            const level = Number(parent.tag.slice(1)) as HeadingLevel;
            const attrs: {level: HeadingLevel; id?: string} = parent.id ? {level, id: parent.id} : {level};
            destination.blocks.push(runs.length ? {type: "heading", attrs, content: runs} : {type: "heading", attrs});
            runs = [];
            nodes++;
          }
        } else return;
      } else if (tag === "li") {
        if (hasAttrs || parent.kind !== "list") return;
        frames.push(flow(tag));
      } else {
        if (parent.kind !== "flow") return;
        if (parent.implicit) {
          if (parent.tag === "li" && (tag === "ul" || tag === "ol") &&
              followsBareBreak && runs.at(-1)?.type === "hardBreak") {
            // wpautop removes a break immediately before a nested list.
            runs.pop();
            nodes--;
          }
          parent.blocks.push(paragraph());
          parent.implicit = false;
        }
        if (parent.tag === "li" && !parent.blocks.length && tag !== "p") return;
        if (tag === "ul" || tag === "ol") {
          let start = 1;
          if (hasAttrs) {
            const [[, attr, doubleQuoted, singleQuoted, unquoted], extra] = attrSource.matchAll(attributePattern);
            if (tag !== "ol" || attr.toLowerCase() !== "start" || extra) return;
            const value = trimHTMLSpace(readAttribute(doubleQuoted ?? singleQuoted ?? unquoted));
            if (!/^[+-]?[0-9]+$/.test(value)) return;
            start = Number(value);
            if (!Number.isInteger(start) || start < -2147483648 || start > 2147483647) return;
          }
          frames.push({kind: "list", tag, start: start || 0, items: []});
        } else {
          if (hasAttrs) {
            if (!headingTag(tag) || tag === "h1") return;
            const [[, attr, doubleQuoted, singleQuoted, unquoted], extra] = attrSource.matchAll(attributePattern);
            if (attr.toLowerCase() !== "id" || extra) return;
            const id = readAttribute(doubleQuoted ?? singleQuoted ?? unquoted);
            if (!validHeadingID(id)) return;
            frames.push({kind: "text", tag, id});
          } else if (tag === "blockquote") frames.push(flow(tag));
          else if (tag === "p" || headingTag(tag)) frames.push({kind: "text", tag});
        }
      }
    } else {
      if (!startInline(parent)) return;
      if (tag === "br") {
        // A break cannot carry a link mark, so keep the original single
        // clickable anchor in source mode.
        if (closing || hasAttrs || stack.some(entry => entry.mark.type === "link")) return;
        addBreak();
      } else if (closing) {
        if (hasAttrs || selfClosing || stack.pop()?.tag !== tag) return;
        if (tag === "a" && !anchorHasText) return;
      } else if (tag === "a") {
        if (selfClosing || stack.some(entry => entry.mark.type === "link")) return;
        const authored: Record<string, string> = {};
        for (const [, name, doubleQuoted, singleQuoted, unquoted] of attrSource.matchAll(attributePattern)) {
          const key = name.toLowerCase();
          if (Object.hasOwn(authored, key) || unquoted !== undefined) return;
          authored[key] = readAttribute(doubleQuoted ?? singleQuoted);
        }
        const attrs = readRichTextLink(authored);
        if (!attrs) return;
        const mark = {type:"link", attrs} as const;
        // Identical neighboring anchors would become one editor focus target.
        const previous = runs.at(-1);
        if (previous?.type === "text" &&
            previous.marks?.some(existing => sameMark(existing, mark))) return;
        anchorHasText = false;
        stack.push({tag, mark});
      } else {
        const type = markTags.get(tag);
        if (!type || hasAttrs || selfClosing || stack.some(entry => richMarksConflict(entry.mark.type, type))) return;
        stack.push({tag, mark: {type}});
      }
    }
    if (nodes > maxNodes) return;
  }
  if (stack.length || frames.length !== 1) return;
  if (!root.blocks.length || root.implicit) root.blocks.push(paragraph());
  return nodes <= maxNodes ? {type: "doc", content: root.blocks} : undefined;
}

const escaped: Record<string, string> = {
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "[": "&#91;", "]": "&#93;",
  "\r": "&#13;", "\n": "&#10;",
};
const escapeCharacter = (char: string) => escaped[char];
const escapeHTML = (value: string) => value.replace(/[&<>"\[\]\r\n]/g, escapeCharacter);

function formatLink({href, target, rel}: RichTextLink): string {
  return '<a href="' + escapeHTML(href) + '"' +
    (target ? ' target="' + escapeHTML(target) + '"' : "") +
    (rel ? ' rel="' + escapeHTML(rel) + '"' : "") + ">";
}

function formatRuns(runs: RichTextRun[] = []): string {
    const html: string[] = [];
    let marks: RichMark[] = [];
    function transition(next: RichMark[]) {
      let shared = 0;
      while (shared < marks.length && shared < next.length && sameMark(marks[shared], next[shared])) shared++;
      for (let index = marks.length - 1; index >= shared; index--) {
        const mark = marks[index];
        html.push(mark.type === "link" ? "</a>" : "</" + outputTags[mark.type] + ">");
      }
      for (const mark of next.slice(shared)) {
        html.push(mark.type === "link" ? formatLink(mark.attrs) : "<" + outputTags[mark.type] + ">");
      }
      marks = next;
    }

    for (const run of runs) {
      if (run.type === "hardBreak") {
        transition([]);
        html.push("<br>");
        continue;
      }
      if (!run.text) continue;
      const next = (run.marks ?? [])
        .flatMap((mark): RichMark[] => {
          if (mark.type !== "link") return [mark];
          const attrs = readRichTextLink(mark.attrs, true);
          return attrs ? [{type:"link", attrs}] : [];
        })
        .sort((left, right) => markOrder.indexOf(left.type) - markOrder.indexOf(right.type));
      transition(next);
      html.push(escapeHTML(run.text));
    }
    transition([]);
    return html.join("");
}

export function wrapListLabel(explicit: boolean, hasLabelContent: boolean, hasRest: boolean): boolean {
  // An empty label needs a paragraph when another block follows it.
  return explicit || (!hasLabelContent && hasRest);
}

function formatBlocks(blocks: RichHTMLBlock[]): string {
  return blocks.map(node => {
    switch (node.type) {
      case "image": {
        const {versionID, alt, caption, decorative} = node.attrs;
        return '<figure><img data-version-id="' + escapeHTML(versionID) + '" alt="' + escapeHTML(decorative ? "" : alt) + '"' +
          (decorative ? ' role="presentation"' : "") + ">" + (caption ? "<figcaption>" + escapeHTML(caption) + "</figcaption>" : "") + "</figure>";
      }
      case "paragraph":
        return "<p>" + formatRuns(node.content) + "</p>";
      case "heading": {
        const tag: HeadingTag = "h" + node.attrs.level as HeadingTag;
        const id = node.attrs.level >= 2 && node.attrs.id && validHeadingID(node.attrs.id) ? ' id="' + node.attrs.id + '"' : "";
        return "<" + tag + id + ">" + formatRuns(node.content) + "</" + tag + ">";
      }
      case "blockquote":
        return "<blockquote>" + formatBlocks(node.content) + "</blockquote>";
      case "bulletList":
      case "orderedList": {
        const tag = node.type === "bulletList" ? "ul" : "ol";
        const start = node.type === "orderedList" && node.attrs.start !== 1 ? ' start="' + node.attrs.start + '"' : "";
        const items = node.content.map(({attrs, content: [label, ...rest]}) => {
          const wrapped = wrapListLabel(attrs.wrapLabel, !!label.content?.length, rest.length > 0);
          const body = (wrapped ? formatBlocks([label]) : formatRuns(label.content)) + formatBlocks(rest);
          return "<li>" + body + "</li>";
        });
        return "<" + tag + start + ">" + items.join("") + "</" + tag + ">";
      }
    }
  }).join("");
}

export function formatRichHTML(doc: RichHTMLDocument): string {
  const [first] = doc.content;
  if (doc.content.length === 1 && first.type === "paragraph" && !first.content?.length) return "";
  return formatBlocks(doc.content);
}
