import {Fragment, useEffect, useLayoutEffect, useRef, useState, type ComponentType, type MouseEvent, type ReactNode} from "react";
import type {JSONContent} from "@tiptap/core";
import {fromEditorDocument, fromEditorRuns, toEditorDocument, toEditorHeading, toEditorRuns, type RichTextDocument, type RichTextRun} from "./rich-document";
import type {RichEditorSurfaceProps} from "./rich-editor-surface";
import type {ClassicImageViews} from "./classic-image-views";
import {wrapListLabel, type RichHTMLDocument} from "./rich-html";
import {useDeskLanguage, useMessages} from "./desk-language";
import {richEditorMessages} from "./rich-editor-messages";

interface RichTextEditorProps {
  value: unknown;
  onChange: (value: RichTextDocument | RichTextRun[]) => void;
  label: "Quotation text" | "Rich text" | "Item text" | "Heading text" | "Paragraph text";
  locale?: string;
  mode?: "block" | "inline" | "heading";
  readOnly?: boolean;
  persistent?: boolean;
}

function previewRun(run: JSONContent): ReactNode {
  if (run.type === "hardBreak") return <br />;
  let content: ReactNode = run.text;
  for (const mark of run.marks ?? []) {
    switch (mark.type) {
      case "bold": content = <strong>{content}</strong>; break;
      case "italic": content = <em>{content}</em>; break;
      case "strike": content = <s>{content}</s>; break;
      case "code": content = <code>{content}</code>; break;
      case "superscript": content = <sup>{content}</sup>; break;
      case "subscript": content = <sub>{content}</sub>; break;
      case "link": content = <span className="rich-editor-preview-link">{content}</span>; break;
    }
  }
  return content;
}

function previewBlock(block: JSONContent): ReactNode {
  if (block.type === "text" || block.type === "hardBreak") return previewRun(block);
  const children = block.content?.map((child, index) => {
    // ProseMirror requires a first paragraph in every list item. WordPress
    // also stores bare labels, whose text is a direct child of the public li.
    const bareLabel = block.type === "listItem" && index === 0 && child.type === "paragraph" &&
      !wrapListLabel(!!block.attrs?.wrapLabel, !!child.content?.length, (block.content?.length ?? 0) > 1);
    return <Fragment key={index}>{bareLabel ? child.content?.map((run, i) =>
      <Fragment key={i}>{previewRun(run)}</Fragment>) : previewBlock(child)}</Fragment>;
  });
  switch (block.type) {
    case "paragraph": return <p>{children?.length ? children : <br />}</p>;
    case "heading": {
      const Heading = `h${block.attrs?.level}` as "h1" | "h2" | "h3" | "h4" | "h5" | "h6";
      return <Heading>{children}</Heading>;
    }
    case "blockquote": return <blockquote>{children}</blockquote>;
    case "bulletList": return <ul>{children}</ul>;
    case "orderedList": return <ol start={block.attrs?.start}>{children}</ol>;
    case "listItem": return <li>{children}</li>;
    // The editor shows the image itself once it loads; until then, its caption or alt text.
    case "image": return <figure className="rich-editor-preview-image">{String(block.attrs?.caption || block.attrs?.alt || "")}</figure>;
  }
}

export function RichTextEditor({value, onChange, label, locale, mode = "block", readOnly = false, persistent = false}: RichTextEditorProps) {
  const t = useMessages(richEditorMessages);
  const document = mode === "heading" ? toEditorHeading(value) : mode === "inline" ? toEditorRuns(value) : toEditorDocument(value);
  return <EditorPreview document={document} label={t(label)} locale={locale} mode={mode} readOnly={readOnly} persistent={persistent}
    onChange={next => onChange(mode === "inline" ? fromEditorRuns(next) : fromEditorDocument(next))} />;
}

export function RichHTMLVisualEditor({value, label, locale, onChange, persistent = false, readOnly = false, compactStructure = false, imageViews}: {
  value: RichHTMLDocument;
  persistent?: boolean;
  compactStructure?: boolean;
  readOnly?: boolean;
  label: string;
  locale?: string;
  onChange: (value: RichHTMLDocument, transaction: import("@tiptap/pm/state").Transaction) => void;
  /** The classic editor's body: images between the text blocks. */
  imageViews?: ClassicImageViews;
}) {
  // The structured field's editor schema and HTML codec use the same document model.
  return <EditorPreview document={value} label={label} locale={locale} mode="html" persistent={persistent} compactStructure={compactStructure}
    readOnly={readOnly} imageViews={imageViews} onChange={(next, transaction) => onChange(next as RichHTMLDocument, transaction)} />;
}

function isDeskLanguageControl(target: EventTarget | null) {
  return target instanceof Element && !!target.closest("[data-desk-language-control]");
}

function EditorPreview({document, onChange, label, locale, mode, readOnly = false, persistent = false, compactStructure = false, imageViews}: {
  document: JSONContent | undefined;
  onChange: RichEditorSurfaceProps["onChange"];
  label: string;
  locale?: string;
  mode: RichEditorSurfaceProps["mode"];
  readOnly?: boolean;
  persistent?: boolean;
  compactStructure?: boolean;
  imageViews?: ClassicImageViews;
}) {
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(richEditorMessages);
  const [open, setOpen] = useState(persistent);
  const [Surface, setSurface] = useState<ComponentType<RichEditorSurfaceProps>>();
  const [loadFailed, setLoadFailed] = useState(false);
  const container = useRef<HTMLDivElement>(null);
  const pointerDown = useRef(false);
  const point = useRef<{left: number; top: number}>(undefined);
  const restoreFocus = useRef(false);
  useLayoutEffect(() => {
    if (readOnly || !document) setOpen(false);
  }, [readOnly, !!document]);

  useEffect(() => {
    if (!persistent || readOnly || !document) return;
    setOpen(true);
    void import("./rich-editor-surface").then(({RichEditorSurface}) => setSurface(() => RichEditorSurface), () => {setLoadFailed(true); setOpen(false);});
  }, [persistent, readOnly, !!document]);

  useEffect(() => {
    if (persistent || !open || !container.current) return;
    const owner = container.current.ownerDocument;
    function startPointer() { pointerDown.current = true; }
    function endPointer() { pointerDown.current = false; }
    function outsideClick(event: Event) {
      if (event.target instanceof Node && !container.current?.contains(event.target) && !isDeskLanguageControl(event.target)) {
        setOpen(false);
      }
    }
    // Keep the clicked control in place through mouseup when focus leaves the editor.
    owner.addEventListener("pointerdown", startPointer, true);
    owner.addEventListener("pointerup", endPointer, true);
    owner.addEventListener("pointercancel", endPointer, true);
    owner.addEventListener("click", outsideClick, true);
    return () => {
      owner.removeEventListener("pointerdown", startPointer, true);
      owner.removeEventListener("pointerup", endPointer, true);
      owner.removeEventListener("pointercancel", endPointer, true);
      owner.removeEventListener("click", outsideClick, true);
      endPointer();
    };
  }, [open, persistent]);

  if (!document) return <p className="ps-muted" lang={deskLocale}>
    {t(readOnly ? "This text uses formatting that the visual editor does not display." : "This text uses formatting that the visual editor cannot edit. Use Edit JSON to inspect or update it.")}
  </p>;

  const structured = mode === "html";
  const empty = !document.content?.some(block => block.type !== "paragraph" || block.content?.length);
  // A long structured field has thousands of preview elements. Build them only
  // while the preview is visible, including while the editor module loads.
  const preview = open && Surface && !readOnly ? null
    : empty ? <span className="rich-editor-placeholder">{t(readOnly ? "Empty" : "Enter text")}</span>
    : structured ? <div lang={locale || undefined} dir="auto">{document.content?.map((block, index) =>
      <Fragment key={index}>{previewBlock(block)}</Fragment>)}</div>
    : document.content?.map((paragraph, index) =>
      <span className="rich-editor-preview-line" key={index} lang={locale || undefined} dir="auto">
        {paragraph.content?.map((run, runIndex) => <span key={runIndex}>{previewRun(run)}</span>)}
      </span>);

  function activate(event: MouseEvent<HTMLButtonElement>) {
    point.current = event.detail ? {left: event.clientX, top: event.clientY} : undefined;
    setLoadFailed(false);
    setOpen(true);
    if (!Surface) {
      void import("./rich-editor-surface").then(({RichEditorSurface}) => setSurface(() => RichEditorSurface), () => {
        setLoadFailed(true);
        setOpen(false);
      });
    }
  }

  function close() {
    restoreFocus.current = true;
    setOpen(false);
  }

  const trigger = <button type="button" className={structured ? "rich-editor-structured-trigger" : "rich-editor-preview"}
    aria-label={label} aria-busy={open || undefined} onClick={activate}
    ref={node => {
      if (node && restoreFocus.current) {
        restoreFocus.current = false;
        node.focus();
      }
    }}>{structured ? undefined : preview}</button>;

  if (readOnly) return <div className="rich-editor-preview" lang={deskLocale} aria-label={label} role="group">{preview}</div>;

  return <div className="rich-editor" lang={deskLocale} ref={container} onBlur={event => {
    // Changing the desk language must keep this editor and its selection live.
    if (!persistent && !pointerDown.current && event.relatedTarget && !event.currentTarget.contains(event.relatedTarget) &&
      !isDeskLanguageControl(event.relatedTarget)) setOpen(false);
  }}>
    {open && Surface
      ? <Surface document={document} onChange={onChange} label={label} locale={locale} mode={mode} compactStructure={compactStructure} imageViews={imageViews} point={point.current} autofocus={!persistent} close={persistent ? () => {} : close} />
      : structured ? <div className="rich-editor-preview rich-editor-structured-preview rich-editor-structure">{preview}{trigger}</div>
        : trigger}
    {open && !Surface && !loadFailed && <p role="status">{t("Loading text editor…")}</p>}
    {loadFailed && <p role="alert">{t(structured
      ? "The text editor could not load. Use HTML source to continue editing, or save your changes and reload the desk."
      : "The text editor could not load. Use Edit JSON to continue editing, or save your changes and reload the desk.")}</p>}
  </div>;
}
