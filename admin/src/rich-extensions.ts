import {Extension, Mark, Node, type Extensions} from "@tiptap/core";
import {Fragment, Slice, type Node as ProseMirrorNode} from "@tiptap/pm/model";
import {liftListItem, sinkListItem, splitListItem} from "@tiptap/pm/schema-list";
import {Plugin} from "@tiptap/pm/state";
import {readRichTextLink, renderedRichTextLink} from "./rich-document";
import {validHeadingID} from "./rich-html";

const Paragraph = Node.create({
  name: "paragraph",
  group: "block",
  content: "inline*",
  parseHTML: () => [{tag: "p"}, {tag: "div"}],
  renderHTML: () => ["p", 0],
});

const Text = Node.create({name: "text", group: "inline"});

const HardBreak = Node.create({
  name: "hardBreak",
  group: "inline",
  inline: true,
  selectable: false,
  linebreakReplacement: true,
  parseHTML: () => [{tag: "br"}],
  renderHTML: () => ["br"],
  renderText: () => "\n",
});

const Bold = Mark.create({
  name: "bold",
  parseHTML: () => [
    {tag: "strong"},
    {tag: "b", getAttrs: element => (element as HTMLElement).style.fontWeight !== "normal" && null},
    {style: "font-weight", getAttrs: value => /^(bold(er)?|[5-9]00)$/.test(value) && null},
  ],
  renderHTML: () => ["strong", 0],
});

const Italic = Mark.create({
  name: "italic",
  parseHTML: () => [{tag: "em"}, {tag: "i"}, {style: "font-style=italic"}],
  renderHTML: () => ["em", 0],
});

const Strike = Mark.create({
  name: "strike",
  parseHTML: () => [
    {tag: "s"}, {tag: "strike"}, {tag: "del"},
    {style: "text-decoration", getAttrs: value => value.includes("line-through") && null},
  ],
  renderHTML: () => ["s", 0],
});

const Code = Mark.create({
  name: "code",
  // Code can coexist with the other wire-format marks.
  parseHTML: () => [{tag: "code"}],
  renderHTML: () => ["code", 0],
});

const Superscript = Mark.create({
  name: "superscript",
  excludes: "superscript subscript",
  parseHTML: () => [{tag:"sup"}],
  renderHTML: () => ["sup", 0],
});

const Subscript = Mark.create({
  name: "subscript",
  excludes: "superscript subscript",
  parseHTML: () => [{tag:"sub"}],
  renderHTML: () => ["sub", 0],
});

const Link = Mark.create({
  name: "link",
  inclusive: false,
  addAttributes: () => ({
    href: {default: null, parseHTML: () => null},
    target: {default: null, parseHTML: () => null},
    rel: {default: null, parseHTML: () => null},
  }),
  parseHTML: () => [{
    tag: "a[href]",
    getAttrs: element => {
      return readRichTextLink({
        href:element.getAttribute("href"), target:element.getAttribute("target"), rel:element.getAttribute("rel"),
      }, true) ?? false;
    },
  }],
  renderHTML: ({mark}) => ["a", renderedRichTextLink(mark.attrs) ?? {}, 0],
});

const documentNode = (content: string) => Node.create({name: "doc", topNode: true, content});
const inlineExtensions = [Paragraph, Text, HardBreak, Bold, Italic, Strike, Code, Link, Superscript, Subscript];
export const headingLevels = [1, 2, 3, 4, 5, 6] as const;

export function listStart(value: string): number | undefined {
  const number = Number(value);
  if (/^[+-]?\d+$/.test(value) && number >= -2147483648 && number <= 2147483647) return number;
}

const Heading = Node.create({
  name: "heading",
  group: "block",
  content: "inline*",
  defining: true,
  addAttributes: () => ({
    level: {default: 1, rendered: false},
    id: {
      default: undefined,
      parseHTML: element => {
        if (element.tagName === "H1") return undefined;
        const value = element.getAttribute("id") ?? "";
        return validHeadingID(value) ? value : undefined;
      },
      renderHTML: ({level, id}) => level >= 2 && typeof id === "string" && validHeadingID(id) ? {id} : {},
    },
  }),
  parseHTML: () => headingLevels.map(level => ({tag: `h${level}`, attrs: {level}})),
  renderHTML: ({node, HTMLAttributes}) => [`h${node.attrs.level}`, HTMLAttributes, 0],
});

const BlockQuote = Node.create({
  name: "blockquote",
  group: "block",
  content: "block+",
  defining: true,
  parseHTML: () => [{tag: "blockquote"}],
  renderHTML: () => ["blockquote", 0],
});

const BulletList = Node.create({
  name: "bulletList",
  group: "block",
  content: "listItem+",
  parseHTML: () => [{tag: "ul"}],
  renderHTML: () => ["ul", 0],
});

const OrderedList = Node.create({
  name: "orderedList",
  group: "block",
  content: "listItem+",
  addAttributes: () => ({
    start: {
      default: 1,
      parseHTML: element => listStart(element.getAttribute("start") ?? "") ?? 1,
      renderHTML: ({start}) => start === 1 ? {} : {start},
    },
  }),
  parseHTML: () => [{tag: "ol"}],
  renderHTML: ({HTMLAttributes}) => ["ol", HTMLAttributes, 0],
});

const ListItem = Node.create({
  name: "listItem",
  priority: 105,
  content: "paragraph block*",
  defining: true,
  addAttributes: () => ({
    wrapLabel: {
      default: false,
      parseHTML: element => {
        const copied = element.getAttribute("data-ps-wrap-label");
        if (copied === "true" || copied === "false") return copied === "true";
        const first = Array.from(element.childNodes).find(node => node.nodeType === node.ELEMENT_NODE ||
          (node.nodeType === node.TEXT_NODE && /[^\t\n\r\f ]/.test(node.textContent ?? "")));
        return first?.nodeName === "P";
      },
      // The editor always needs a paragraph around the label. Preserve the
      // source form in clipboard HTML. The ACF serializer emits no marker.
      renderHTML: ({wrapLabel}) => ({"data-ps-wrap-label": String(wrapLabel)}),
    },
  }),
  parseHTML: () => [{tag: "li"}],
  renderHTML: ({HTMLAttributes}) => ["li", HTMLAttributes, 0],
  addKeyboardShortcuts() {
    const editor = this.editor;
    const item = editor.schema.nodes.listItem;
    return {
      Enter: () => splitListItem(item, {wrapLabel: false})(editor.state, editor.view.dispatch),
      Tab: () => sinkListItem(item)(editor.state, editor.view.dispatch),
      "Shift-Tab": () => liftListItem(item)(editor.state, editor.view.dispatch),
    };
  },
});

const Paste = Extension.create<{inline: boolean}>({
  name: "richTextPaste",
  addOptions: () => ({inline: false}),
  addProseMirrorPlugins() {
    const {inline} = this.options;
    return [new Plugin({
      props: {
        clipboardTextParser(text, context, _plainText, view) {
          const {schema} = view.state;
          const marks = context.marks();
          const lines = text.split(/\r\n?|\n/);
          const paragraphs = lines.map(line =>
            schema.nodes.paragraph.create(null, line ? schema.text(line, marks) : undefined),
          );
          return Slice.maxOpen(Fragment.fromArray(paragraphs));
        },
        transformPasted(slice, view) {
          if (!inline) return slice;
          const nodes: ProseMirrorNode[] = [];
          slice.content.forEach((node, _offset, index) => {
            if (index > 0 && node.isBlock) nodes.push(view.state.schema.nodes.hardBreak.create());
            if (node.isInline) nodes.push(node);
            else node.forEach(child => nodes.push(child));
          });
          return new Slice(Fragment.fromArray(nodes), 0, 0);
        },
      },
    })];
  },
});

export const richTextExtensions: Extensions = [documentNode("paragraph+"), ...inlineExtensions, Paste];
export const inlineTextExtensions: Extensions = [documentNode("paragraph"), ...inlineExtensions, Paste.configure({inline: true})];
export const richHTMLFieldExtensions: Extensions = [
  documentNode("block+"), ...inlineExtensions, Heading, BlockQuote, BulletList, OrderedList, ListItem, Paste,
];

/** The classic editor's body: the rich HTML vocabulary plus top-level "figure" nodes (images) it supplies. */
export function classicBodyExtensions(figures: Extensions): Extensions {
  return [documentNode("(block | figure)+"), ...inlineExtensions, Heading, BlockQuote, BulletList, OrderedList, ListItem, Paste, ...figures];
}
