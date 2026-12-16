import {useId, useLayoutEffect, useRef, useState} from "react";
import {Editor, Extension, getMarkRange, type JSONContent} from "@tiptap/core";
import {history, redo, redoDepth, undo, undoDepth} from "@tiptap/pm/history";
import {EditorState, Plugin, TextSelection, type Transaction} from "@tiptap/pm/state";
import {allowedRichTextLink, normalizeRichTextRel, readRichTextLink, type RichTextLink} from "./rich-document";
import {classicBodyExtensions, inlineTextExtensions, richHTMLFieldExtensions, richTextExtensions} from "./rich-extensions";
import {classicImageNode} from "./classic-image-node";
import type {ClassicImageViews} from "./classic-image-views";
import {RichEditorStructure} from "./rich-editor-structure";
import {RichHTMLLimit} from "./rich-html-limit";
import {useDeskLanguage, useMessages} from "./desk-language";
import {richEditorMessages, richHTMLLimitMessage, richHTMLLimitMessages, type RichHTMLLimitProblem} from "./rich-editor-messages";

export interface RichEditorSurfaceProps {
  document: JSONContent;
  onChange: (value: JSONContent, transaction: Transaction) => void;
  label: string;
  locale?: string;
  mode: "block" | "inline" | "heading" | "html";
  point?: {left: number; top: number};
  close: () => void;
  autofocus?: boolean;
  compactStructure?: boolean;
  /** The classic editor's body: images between the text blocks, shown through these views. */
  imageViews?: ClassicImageViews;
}

const formatting = [
  ["bold", "Bold"],
  ["italic", "Italic"],
  ["strike", "Strikethrough"],
  ["code", "Code"],
  ["superscript", "Superscript"],
  ["subscript", "Subscript"],
] as const;

function insertHardBreak(editor: Editor): boolean {
  const {state, dispatch} = editor.view;
  const hardBreak = state.schema.nodes.hardBreak.create();
  dispatch(state.tr.replaceSelectionWith(hardBreak, false).setStoredMarks([]).scrollIntoView());
  return true;
}

const controls = Extension.create<{inline: boolean}>({
  name: "richEditorControls",
  priority: 110,
  addOptions() {
    return {inline: false};
  },
  addProseMirrorPlugins() {
    return [history(), new Plugin({
      appendTransaction(transactions, _oldState, state) {
        if (!transactions.some(transaction => transaction.docChanged)) return;
        const transaction = state.tr;
        state.doc.descendants((node, position) => {
          // The wire format allows formatting on text only.
          if (node.type.name === "hardBreak" && node.marks.length) {
            transaction.removeMark(position, position + node.nodeSize);
          }
        });
        if (transaction.docChanged) return transaction;
      },
    })];
  },
  addKeyboardShortcuts() {
    const editor = this.editor;
    return {
      "Mod-b": () => editor.commands.toggleMark("bold"),
      "Mod-i": () => editor.commands.toggleMark("italic"),
      "Mod-z": () => undo(editor.state, editor.view.dispatch),
      "Shift-Mod-z": () => redo(editor.state, editor.view.dispatch),
      "Mod-y": () => redo(editor.state, editor.view.dispatch),
      "Shift-Enter": () => insertHardBreak(editor),
      ...(this.options.inline ? {Enter: () => insertHardBreak(editor)} : {}),
    };
  },
});

interface LinkForm {
  from: number;
  to: number;
  href: string;
  target: RichTextLink["target"] | "";
  rel: string;
  removable: boolean;
  invalid?: "href" | "rel";
}

export function RichEditorSurface(props: RichEditorSurfaceProps) {
  const {document, label, locale, mode, close} = props;
  const t = useMessages(richEditorMessages);
  const translateLimit = useMessages(richHTMLLimitMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const host = useRef<HTMLDivElement>(null);
  const instance = useRef<Editor>(null);
  const latest = useRef(props);
  const synchronizedDocument = useRef<JSONContent>(undefined);
  const linkInput = useRef<HTMLInputElement>(null);
  const relInput = useRef<HTMLInputElement>(null);
  const limitStatusID = useId();
  const [editor, setEditor] = useState<Editor>();
  const [, setRevision] = useState(0);
  const [link, setLink] = useState<LinkForm>();
  const [strippedLink, setStrippedLink] = useState(false);
  const [limitProblem, setLimitProblem] = useState<RichHTMLLimitProblem | "">("");

  useLayoutEffect(() => {
    latest.current = props;
  });

  useLayoutEffect(() => {
    if (!host.current) return;
    const initial = latest.current;
    const inline = mode === "inline" || mode === "heading";
    const editor = new Editor({
      element: host.current,
      extensions: [
        ...(mode === "html" ? initial.imageViews ? classicBodyExtensions([classicImageNode(initial.imageViews)]) : richHTMLFieldExtensions
          : inline ? inlineTextExtensions : richTextExtensions),
        controls.configure({inline}),
        ...(mode === "html" ? [RichHTMLLimit.configure({reject: setLimitProblem, classic: !!initial.imageViews})] : []),
      ],
      content: initial.document,
      injectCSS: false,
      editorProps: {
        attributes: {
          role: "textbox",
          dir: "auto",
          "data-placeholder": t("Enter text"),
          "aria-multiline": "true",
          "aria-label": initial.label,
          ...(initial.locale ? {lang: initial.locale} : {}),
          ...(mode === "html" ? {"aria-describedby": limitStatusID} : {}),
          class: mode === "html" ? "rich-editor-input rich-editor-structure" : "rich-editor-input",
        },
        transformPastedHTML(html) {
          const template = window.document.createElement("template");
          template.innerHTML = html;
          setStrippedLink(Array.from(template.content.querySelectorAll("a[href]")).some(element =>
            !readRichTextLink({href:element.getAttribute("href"), target:element.getAttribute("target"), rel:element.getAttribute("rel")}, true)));
          return html;
        },
        handleDOMEvents: {
          click: (_view, event) => {
            if (event.target instanceof Element && event.target.closest("a")) event.preventDefault();
            return false;
          },
        },
      },
      onTransaction: () => setRevision(revision => revision + 1),
      onUpdate: ({editor, transaction}) => {
        setLink(undefined);
        if (!transaction.getMeta("paste")) setStrippedLink(false);
        setLimitProblem("");
        const next = editor.getJSON();
        synchronizedDocument.current = next;
        latest.current.onChange(next, transaction);
      },
    });
    instance.current = editor;
    synchronizedDocument.current = initial.document;
    setEditor(editor);
    const position = initial.point && editor.view.posAtCoords(initial.point)?.pos;
    if (position !== undefined) {
      editor.view.dispatch(editor.state.tr.setSelection(TextSelection.near(editor.state.doc.resolve(position))));
    }
    // Focus only the surviving mount when React replays layout effects in development.
    queueMicrotask(() => {
      if (instance.current === editor && initial.autofocus !== false) editor.view.focus();
    });
    return () => {
      instance.current = null;
      synchronizedDocument.current = undefined;
      editor.destroy();
    };
  }, [mode, limitStatusID]);

  useLayoutEffect(() => {
    const element = instance.current?.view.dom;
    element?.setAttribute("aria-label", label);
    element?.setAttribute("data-placeholder", t("Enter text"));
    if (locale) element?.setAttribute("lang", locale);
    else element?.removeAttribute("lang");
  }, [label, locale, mode]);

  useLayoutEffect(() => {
    const editor = instance.current;
    if (!editor) return;
    // A field returns the same document object after accepting the edit. Only
    // rebuild the ProseMirror tree for an independently supplied document.
    if (synchronizedDocument.current === document) return;
    synchronizedDocument.current = document;
    const state = editor.state;
    const next = state.schema.nodeFromJSON(document);
    if (state.doc.eq(next)) return;
    const resolve = (position: number) => next.resolve(Math.min(position, next.content.size));
    const selection = TextSelection.between(resolve(state.selection.anchor), resolve(state.selection.head));
    editor.view.updateState(EditorState.create({doc: next, plugins: state.plugins, selection}));
    setLimitProblem("");
    if (link) {
      setLink(undefined);
      editor.view.focus();
    }
    setRevision(revision => revision + 1);
  }, [document, link]);

  function openLink() {
    if (!editor) return;
    if (link) {
      linkInput.current?.focus();
      return;
    }
    const {selection, schema} = editor.state;
    const range = getMarkRange(selection.$from, schema.marks.link);
    const existing = !!range && range.from <= selection.from && selection.to <= range.to;
    // When editing a link from any point inside it, update the entire link.
    const from = existing ? range.from : selection.from;
    const to = existing ? range.to : selection.to;
    const attrs = existing && readRichTextLink(editor.state.doc.resolve(from).nodeAfter?.marks.find(mark => mark.type === schema.marks.link)?.attrs, true);
    const removable = existing || editor.state.doc.rangeHasMark(from, to, schema.marks.link);
    setLink({from, to, href:attrs ? attrs.href : "", target:attrs ? attrs.target ?? "" : "", rel:attrs ? attrs.rel ?? "" : "", removable});
  }

  function finishLink(remove = false) {
    if (!editor || !link) return;
    const change = editor.chain().setTextSelection({from: link.from, to: link.to});
    if (remove) change.unsetMark("link").run();
    else {
      const rel = normalizeRichTextRel(link.rel);
      const invalid = !allowedRichTextLink(link.href) ? "href" : rel === undefined ? "rel" : undefined;
      if (invalid) {
        setLink({...link, invalid});
        (invalid === "href" ? linkInput : relInput).current?.focus();
        return;
      }
      change.setMark("link", {href:link.href, target:link.target || null, rel:rel || null}).run();
    }
    setLink(undefined);
    editor.view.focus();
  }

  function cancelLink() {
    setLink(undefined);
    editor?.view.focus();
  }

  return <div onKeyDown={event => {
    if (event.key !== "Escape" || event.nativeEvent.isComposing) return;
    event.preventDefault();
    event.stopPropagation();
    if (link) cancelLink();
    else close();
  }}>
    <div ref={host} />
    {strippedLink && <div role="status" className="ps-muted">{t("Some pasted links were removed because their destinations or attributes are unsupported.")}</div>}
    {mode === "html" && <div id={limitStatusID} className="ps-muted" role="status">
      {limitProblem && <>{(limit => translateLimit(limit.key, limit.values))(richHTMLLimitMessage(deskLocale, limitProblem))} {t("Try a smaller edit or switch to HTML source.")}</>}
    </div>}
    <div className="rich-editor-toolbar btn-toolbar" role="group" aria-label={t("{label} formatting").replace("{label}", () => label)}>
      {formatting.map(([mark, name]) => <button
        key={mark}
        type="button"
        className="btn btn-sm btn-light ps-format-button"
        aria-label={t(name)} title={t(name)} data-mark={mark}
        aria-pressed={editor?.isActive(mark) ?? false}
        disabled={!editor}
        onMouseDown={event => event.preventDefault()}
        onClick={() => {
          if (!editor) return;
          editor.commands.toggleMark(mark);
          editor.view.focus();
        }}
      ><span aria-hidden="true">{{bold:"B",italic:"I",strike:"S",code:"</>",superscript:"x²",subscript:"x₂"}[mark]}</span></button>)}
      <button className="btn btn-sm btn-light ps-format-button" aria-label={t("Link")} title={t("Link")} type="button" aria-expanded={!!link} aria-pressed={editor?.isActive("link") ?? false}
        disabled={!editor} onMouseDown={event => event.preventDefault()} onClick={openLink}><span aria-hidden="true">↗</span></button>
      <button className="btn btn-sm btn-light ps-format-button" aria-label={t("Hard break")} title={t("Hard break")} type="button" disabled={!editor} onMouseDown={event => event.preventDefault()} onClick={() => {
        if (!editor) return;
        insertHardBreak(editor);
        editor.view.focus();
      }}><span aria-hidden="true">↵</span></button>
      <button className="btn btn-sm btn-light ps-format-button" aria-label={t("Undo")} title={t("Undo")} type="button" disabled={!editor || !undoDepth(editor.state)} onMouseDown={event => event.preventDefault()} onClick={() => {
        if (!editor) return;
        undo(editor.state, editor.view.dispatch);
        editor.view.focus();
      }}><span aria-hidden="true">↶</span></button>
      <button className="btn btn-sm btn-light ps-format-button" aria-label={t("Redo")} title={t("Redo")} type="button" disabled={!editor || !redoDepth(editor.state)} onMouseDown={event => event.preventDefault()} onClick={() => {
        if (!editor) return;
        redo(editor.state, editor.view.dispatch);
        editor.view.focus();
      }}><span aria-hidden="true">↷</span></button>
    </div>
    {mode === "html" && editor && <RichEditorStructure editor={editor} label={label} compact={props.compactStructure} />}
    {link && <div className="rich-editor-link" role="group" aria-label={t("Edit link")}>
      <label>{t("Link URL")}
        <input type="text" inputMode="url" autoFocus ref={linkInput} value={link.href}
          aria-invalid={link.invalid === "href" || undefined} onChange={event => setLink({...link, href:event.target.value, invalid:undefined})}
          onKeyDown={event => {
            if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
            event.preventDefault();
            finishLink();
          }} />
      </label>
      <label>{t("Open link in")}
        <select value={link.target} onChange={event => setLink({...link, target:event.target.value as LinkForm["target"]})}>
          <option value="">{t("Browser default")}</option>
          <option value="_self">{t("Current tab")}</option>
          <option value="_blank">{t("New tab")}</option>
        </select>
      </label>
      <label>{t("Link relationship")}
        <input type="text" ref={relInput} value={link.rel} aria-invalid={link.invalid === "rel" || undefined}
          onChange={event => setLink({...link, rel:event.target.value, invalid:undefined})}
          onKeyDown={event => {
            if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
            event.preventDefault();
            finishLink();
          }}/>
      </label>
      <button type="button" onClick={() => finishLink()}>{t("Apply link")}</button>
      {link.removable && <button type="button" onClick={() => finishLink(true)}>{t("Remove link")}</button>}
      <button type="button" onClick={cancelLink}>{t("Cancel")}</button>
      {link.invalid && <span role="alert">{t(link.invalid === "href" ? "Enter a safe link URL." :
        "Separate relationship names with spaces. Start each name with an ASCII letter or digit. Use only ASCII letters, digits, dots, underscores, or hyphens. Remove opener.")}</span>}
    </div>}
  </div>;
}
