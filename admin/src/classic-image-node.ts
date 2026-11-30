import {Node} from "@tiptap/core";
import type {Editor} from "@tiptap/core";
import {Fragment} from "@tiptap/pm/model";
import type {Node as ProseMirrorNode} from "@tiptap/pm/model";
import {gapCursor} from "@tiptap/pm/gapcursor";
import {NodeSelection} from "@tiptap/pm/state";
import type {ClassicImageViews, ImageAttrs, ImageCommands} from "./classic-image-views";

// The classic editor's image node: an atom block between the top-level text blocks (group
// "figure", which only the body's document accepts, so never inside a quote or list). Its view is
// an empty element the classic body fills through a portal; ProseMirror ignores events from the
// tools inside it. A gap cursor lets the author type before or after an image at the edges.

function imageCommands(editor: Editor, positions: Map<number, () => number | undefined>, placed: () => boolean): ImageCommands {
  const at = (key: number) => {
    const position = positions.get(key)?.();
    const node = position === undefined ? undefined : editor.state.doc.nodeAt(position);
    return node?.type.name === "image" ? {position: position!, node} : undefined;
  };
  return {
    insert(images) {
      const {state, view} = editor;
      const type = state.schema.nodes.image;
      if (!images.length || !type) return false;
      const nodes = images.map(attrs => type.create(attrs));
      const {$from} = state.selection;
      let transaction = state.tr;
      let insertAt: number;
      const last = state.doc.lastChild;
      // Before the author has placed the caret, images go at the end (in place of a trailing empty paragraph).
      if (!placed()) {
        insertAt = state.doc.content.size;
        if (last?.isTextblock && !last.content.size && state.doc.childCount > 1) {
          insertAt -= last.nodeSize;
          transaction = transaction.delete(insertAt, state.doc.content.size);
        }
      } else if ($from.depth === 0) insertAt = state.selection instanceof NodeSelection ? state.selection.to : $from.pos;
      else {
        const top = $from.node(1), start = $from.before(1), end = $from.after(1);
        if (top.isTextblock && !top.content.size) {
          transaction = transaction.delete(start, end);
          insertAt = start;
        } else if (top.isTextblock && $from.depth === 1 && $from.parentOffset > 0 && $from.parentOffset < top.content.size) {
          transaction = transaction.split($from.pos);
          insertAt = $from.pos + 1;
        } else if (top.isTextblock && $from.depth === 1 && $from.parentOffset === 0) insertAt = start;
        else insertAt = end;
      }
      transaction = transaction.insert(insertAt, Fragment.fromArray(nodes));
      const selected = insertAt + nodes.slice(0, -1).reduce((size, node) => size + node.nodeSize, 0);
      transaction.setSelection(NodeSelection.create(transaction.doc, selected)).scrollIntoView();
      view.dispatch(transaction);
      return true;
    },
    update(key, attrs) {
      const found = at(key);
      if (!found) return;
      editor.view.dispatch(editor.state.tr.setNodeMarkup(found.position, undefined, {...found.node.attrs, ...attrs}));
    },
    remove(key) {
      const found = at(key);
      if (!found) return;
      const {state} = editor;
      const range = {from: found.position, to: found.position + found.node.nodeSize};
      // The body always keeps a block: the last image gives way to an empty paragraph.
      editor.view.dispatch(state.doc.childCount === 1
        ? state.tr.replaceWith(range.from, range.to, state.schema.nodes.paragraph.create())
        : state.tr.delete(range.from, range.to));
      editor.view.focus();
    },
    select(key) {
      const found = at(key);
      if (!found) return;
      editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, found.position)));
      editor.view.focus();
    },
  };
}

export function classicImageNode(views: ClassicImageViews) {
  const positions = new Map<number, () => number | undefined>();
  let next = 0;
  // Whether the author has put the caret in this editor yet.
  let placed = false;
  return Node.create({
    name: "image",
    group: "figure",
    atom: true,
    selectable: true,
    draggable: false,
    // The attribute order matches classic-document.ts, so an untouched image keeps its block verbatim.
    addAttributes: () => ({
      versionID: {default: ""},
      alt: {default: ""},
      caption: {default: ""},
      decorative: {default: false},
    }),
    // Copy and paste inside the desk carry the image's own texts.
    parseHTML: () => [{tag: "figure[data-ps-image]", getAttrs: element => ({
      versionID: element.getAttribute("data-version-id") ?? "",
      alt: element.getAttribute("data-alt") ?? "",
      caption: element.getAttribute("data-caption") ?? "",
      decorative: element.getAttribute("data-decorative") === "true",
    })}],
    renderHTML: ({node}) => ["figure", {"data-ps-image": "", "data-version-id": node.attrs.versionID, "data-alt": node.attrs.alt,
      "data-caption": node.attrs.caption, "data-decorative": String(node.attrs.decorative)}],
    addNodeView: () => ({node, getPos}) => {
      const key = ++next;
      let current: ProseMirrorNode = node;
      const dom = document.createElement("div");
      dom.className = "ps-classic-image";
      dom.contentEditable = "false";
      dom.dataset.imageKey = String(key);
      positions.set(key, () => typeof getPos === "function" ? getPos() : undefined);
      views.set({key, element: dom, attrs: {...current.attrs} as ImageAttrs, selected: false});
      return {
        dom,
        update(updated) {
          if (updated.type !== current.type) return false;
          current = updated;
          views.patch(key, {attrs: {...updated.attrs} as ImageAttrs});
          return true;
        },
        selectNode() {
          dom.classList.add("is-selected");
          views.patch(key, {selected: true});
        },
        deselectNode() {
          dom.classList.remove("is-selected");
          views.patch(key, {selected: false});
        },
        // The image's own buttons handle their events; a press elsewhere on the image selects it.
        stopEvent: event => event.target instanceof Element && event.target !== dom &&
          !!event.target.closest("button, input, textarea, select, a, label"),
        ignoreMutation: () => true,
        destroy() {
          positions.delete(key);
          views.delete(key);
        },
      };
    },
    addKeyboardShortcuts() {
      return {
        Enter: () => {
          const {selection} = this.editor.state;
          if (!(selection instanceof NodeSelection) || selection.node.type.name !== "image") return false;
          const element = this.editor.view.nodeDOM(selection.from);
          const key = element instanceof HTMLElement ? Number(element.dataset.imageKey) : 0;
          if (!key || !views.openDetails) return false;
          views.openDetails(key);
          return true;
        },
      };
    },
    addProseMirrorPlugins: () => [gapCursor()],
    onCreate() {
      placed = this.editor.isFocused;
      views.commands = imageCommands(this.editor, positions, () => placed);
    },
    onFocus() {
      placed = true;
    },
    onDestroy() {
      views.commands = undefined;
    },
  });
}
