import {Extension} from "@tiptap/core";
import type {Node as ProseMirrorNode} from "@tiptap/pm/model";
import {Plugin} from "@tiptap/pm/state";
import {formatRichHTML, richHTMLLimits, wrapListLabel, type RichHTMLDocument} from "./rich-html";
import {classicBlockLimit, classicItemLimit} from "./classic-document";
import {blockProblem, itemProblem, sizeProblem, nodesProblem, depthProblem, type RichHTMLLimitProblem} from "./rich-editor-messages";

const {maxSourceBytes, maxNodes, maxDepth} = richHTMLLimits;
const encoder = new TextEncoder();
const needsEscapingOrUTF8 = /[&<>"\[\]\r\n\u0080-\uFFFF]/;
export function richHTMLLimitProblem(doc: ProseMirrorNode, classic = false): RichHTMLLimitProblem | "" {
  if (classic && doc.childCount > classicBlockLimit) return blockProblem;
  let items = 0;
  let nodes = 0;
  let minimumBytes = 0;
  let maximumBytes = 0;
  let problem: RichHTMLLimitProblem | "" = "";
  let previousHref = "";

  function visit(node: ProseMirrorNode, parentDepth: number, wrap: boolean) {
    if (++nodes > maxNodes) {
      problem = nodesProblem;
      return;
    }
    if (node.isText) {
      if (parentDepth + node.marks.length > maxDepth) {
        problem = depthProblem;
        return;
      }
      const text = node.text ?? "";
      const {length} = text;
      minimumBytes += length;
      // Every serialized UTF-16 code unit costs at most six bytes, including
      // HTML escapes. Each mark's opening and closing tags cost at most 32.
      maximumBytes += needsEscapingOrUTF8.test(text) ? length * 6 : length;
      let href = "";
      for (const mark of node.marks) {
        if (mark.type.name === "link") href = typeof mark.attrs.href === "string" ? mark.attrs.href : "";
        else maximumBytes += 32;
      }
      // A continuous href shares one anchor even across emphasis transitions.
      // Its unescaped length also bounds the amount exact formatting can allocate.
      if (href && href !== previousHref) {
        minimumBytes += href.length;
        maximumBytes += 32 + href.length * 6;
      }
      previousHref = href;
      if (minimumBytes > maxSourceBytes) problem = sizeProblem;
      return;
    }
    if (node.type.name === "hardBreak") {
      previousHref = "";
      maximumBytes += 4;
      return;
    }
    if (node.type.name === "image") {
      // The figure, image and caption tags cost at most 96 bytes; every attribute character at most six.
      const text = String(node.attrs.versionID) + String(node.attrs.alt) + String(node.attrs.caption);
      minimumBytes += text.length;
      maximumBytes += 96 + text.length * 6;
      if (minimumBytes > maxSourceBytes) problem = sizeProblem;
      return;
    }
    const depth = parentDepth + Number(wrap);
    if (depth > maxDepth) {
      problem = depthProblem;
      return;
    }
    if (wrap) maximumBytes += 32; // Opening and closing tags, even for a signed list start.
    if (node.isTextblock) previousHref = "";
    const listItem = node.type.name === "listItem";
    if (classic && listItem && ++items > classicItemLimit) {
      problem = itemProblem;
      return;
    }
    for (let index = 0; index < node.childCount && !problem; index++) {
      const child = node.child(index);
      const wrapChild = !listItem || index !== 0 || wrapListLabel(node.attrs.wrapLabel, child.content.size > 0, node.childCount > 1);
      visit(child, depth, wrapChild);
    }
  }

  for (let index = 0; index < doc.childCount && !problem; index++) visit(doc.child(index), 0, true);
  if (problem) return problem;
  // The normal typing path only walks the editor tree. Near the byte limit,
  // measure canonical HTML to account for entities, Unicode, and reused tags.
  if (maximumBytes <= maxSourceBytes) return "";
  const source = formatRichHTML(doc.toJSON() as RichHTMLDocument);
  return source.length > maxSourceBytes || encoder.encode(source).length > maxSourceBytes ? sizeProblem : "";
}

export const RichHTMLLimit = Extension.create<{classic:boolean; reject: (message: RichHTMLLimitProblem) => void}>({
  name: "richHTMLLimit",
  addOptions: () => ({classic:false, reject: () => undefined}),
  addProseMirrorPlugins() {
    const {reject, classic} = this.options;
    return [new Plugin<ProseMirrorNode>({
      state: {
        init: (_config, state) => state.doc,
        apply: (_transaction, original) => original,
      },
      filterTransaction(transaction, state) {
        if (!transaction.docChanged) return true;
        const problem = richHTMLLimitProblem(transaction.doc, classic);
        // A source value can be below the limit before canonical escaping.
        // Undo may return to that original document and restore its source.
        if (!problem || transaction.doc.eq(this.getState(state)!)) return true;
        reject(problem);
        return false;
      },
    })];
  },
});
