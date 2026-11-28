import {useLayoutEffect, useRef, useState} from "react";
import type {KeyboardEvent, ReactNode} from "react";
import {createPortal} from "react-dom";
import {useDeskLanguage, useMessages} from "../../../desk-language";
import {BlockIcon} from "./block-icons";
import type {IconName} from "./block-icons";
import {BlockInserter} from "./block-inserter";
import {blockEditorMessages} from "./block-editor-messages";
import type {BlockEditorMessage} from "./block-editor-messages";
import type {BlockKind, BlockPattern, DocumentOutline, InserterItem, InsertableBlock, TransformTarget} from "./block-model";
import {BlockToolbar} from "./block-toolbar";
import {DocumentOverview} from "./document-overview";
import {RovingToolbar, focusToolbar} from "./ui/roving-toolbar";

// The block canvas: blocks as they read, one selected at a time with its toolbar above it and
// its settings in the inspector (the edit screen's sidebar, or under the canvas without one).
// Keyboard: Escape (outside a text editor) or Shift+Tab selects the block itself; then arrow
// keys move between blocks, Enter edits, Delete removes. Anywhere in a block: Alt+F10 opens the
// toolbar, Alt+Shift+Up/Down moves it, Ctrl+Shift+D duplicates, Shift+Alt+Z removes.

export interface CanvasBlock {
  id: string;
  /** The stored type, shown in the inspector's Advanced section. */
  type: string;
  kind: BlockKind;
  icon: IconName;
  /** The translated block name ("Heading", "Numbered list"). */
  label: string;
  content: ReactNode;
  settings?: ReactNode;
  tools?: ReactNode;
  transforms: {target: TransformTarget; label: string}[];
  canDuplicate: boolean;
  writing: boolean;
  excerpt: string;
}

export interface CanvasInserter {
  items: readonly InserterItem[];
  patterns: readonly BlockPattern[];
  /** Inserts at the position and returns the first new block's ID. */
  insert: (key: InsertableBlock, at: number) => string | undefined;
  insertPattern: (pattern: BlockPattern, at: number) => string | undefined;
}

const descriptions: Record<BlockKind, BlockEditorMessage> = {
  "paragraph": "Start with the basic building block of all text.",
  "rich-text": "Several paragraphs with formatting in one block.",
  "quote": "Set off words someone said or wrote.",
  "heading": "Introduce a new section and organize the article.",
  "list": "A list of points, in order or not.",
  "image": "Insert an image from the media library.",
  "resource": "Link a published resource with its summary.",
  "section": "Show a saved revision of a reusable section.",
  "field-row": "Place a flexible content row from the custom fields.",
  "source": "HTML kept from the WordPress import for review.",
  "extension": "A block from a module or an import. The desk keeps its data as it is.",
};

type FocusTarget = "wrapper" | "content" | "up" | "down";
type InserterAnchor = {at: number; anchor: string; position: string};

function focusContent(wrapper: HTMLElement, attempts = 12) {
  const target = wrapper.querySelector<HTMLElement>(
    '.ps-block-content :is([contenteditable="true"], textarea:not(:disabled), input:not(:disabled), select:not(:disabled), button:not(:disabled))');
  if (target) { target.focus(); return; }
  // A text editor loads after the block appears: try again on the next frames.
  if (attempts) requestAnimationFrame(() => focusContent(wrapper, attempts - 1));
  if (attempts === 12) wrapper.focus();
}

export function BlockCanvas({blocks, disabled, selected, onSelect, onMove, onRemove, onDuplicate, onTransform, inserter, outline,
  inspectorHost, inspectorLabel, tools, onSettings}: {
  blocks: readonly CanvasBlock[];
  disabled: boolean;
  selected: string;
  onSelect: (id: string) => void;
  onMove: (id: string, delta: -1 | 1) => void;
  onRemove: (id: string) => void;
  /** Returns the copy's ID. */
  onDuplicate: (id: string) => string | undefined;
  /** Returns the ID of the block that takes the original's place. */
  onTransform: (id: string, target: TransformTarget) => string | undefined;
  inserter?: CanvasInserter;
  outline: DocumentOutline;
  /** The sidebar element that shows the inspector; undefined shows it under the canvas. */
  inspectorHost?: HTMLElement | null;
  inspectorLabel?: string;
  /** More document tools, after Add block and Document overview (each carries data-toolbar-item). */
  tools?: ReactNode;
  /** Asks the edit screen to show the block settings. */
  onSettings?: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const [overview, setOverview] = useState(false);
  const [adding, setAdding] = useState<InserterAnchor>();
  const canvas = useRef<HTMLDivElement>(null);
  const pending = useRef<{id: string; target: FocusTarget}>(undefined);
  const returnFocus = useRef<HTMLElement | null>(null);
  // A pointer selects on click, after the press: selecting on the press would show the toolbar and
  // move the content under the pointer before the click lands. Keyboard focus selects at once.
  const pointer = useRef(false);
  const pressed = () => {
    pointer.current = true;
    window.addEventListener("pointerup", () => setTimeout(() => { pointer.current = false; }), {once: true});
  };
  const wrapper = (id: string) => canvas.current?.querySelector<HTMLElement>(`.ps-block[data-block-id="${CSS.escape(id)}"]`) ?? null;
  // Restore focus after an edit re-renders the canvas (a moved block loses focus with its place).
  useLayoutEffect(() => {
    const request = pending.current;
    if (!request) return;
    pending.current = undefined;
    const element = wrapper(request.id);
    if (!element) return;
    if (request.target === "content") focusContent(element);
    else if (request.target === "wrapper") element.focus();
    else {
      const mover = element.querySelector<HTMLButtonElement>(`[data-mover="${request.target}"]`);
      const other = element.querySelector<HTMLButtonElement>(`[data-mover="${request.target === "up" ? "down" : "up"}"]`);
      (mover && !mover.disabled ? mover : other && !other.disabled ? other : element).focus();
    }
  });
  const index = (id: string) => blocks.findIndex(block => block.id === id);
  const select = (id: string, target: FocusTarget) => {
    onSelect(id);
    pending.current = {id, target};
  };
  const move = (id: string, delta: -1 | 1, target: FocusTarget) => {
    const from = index(id), to = from + delta;
    if (disabled || from < 0 || to < 0 || to >= blocks.length) return;
    pending.current = {id, target};
    onMove(id, delta);
  };
  const remove = (id: string) => {
    if (disabled) return;
    const at = index(id);
    const neighbour = blocks[at - 1] ?? blocks[at + 1];
    onRemove(id);
    if (neighbour) select(neighbour.id, "wrapper");
    else { onSelect(""); requestAnimationFrame(() => canvas.current?.querySelector<HTMLElement>(".ps-block-appender button")?.focus()); }
  };
  const duplicate = (id: string) => {
    if (disabled) return;
    const copy = onDuplicate(id);
    if (copy) select(copy, "wrapper");
  };
  const openInserter = (at: number, anchor: string) => {
    returnFocus.current = document.activeElement as HTMLElement | null;
    const before = blocks[at - 1];
    setAdding({at, anchor, position: before ? t("After block {number}: {type}", {number: at, type: before.label}) : t("At the start of the article")});
  };
  const closeInserter = (restore = true) => {
    setAdding(undefined);
    if (restore) returnFocus.current?.focus();
  };
  const inserted = (id: string | undefined) => {
    closeInserter(!id);
    if (id) select(id, "content");
  };
  const panel = (anchor: string) => inserter && adding?.anchor === anchor && <BlockInserter items={inserter.items} patterns={inserter.patterns}
    position={adding.position} onClose={() => closeInserter()}
    onInsert={key => inserted(inserter.insert(key, adding.at))} onPattern={pattern => inserted(inserter.insertPattern(pattern, adding.at))}/>;
  const keyDown = (event: KeyboardEvent<HTMLDivElement>, at: number) => {
    if (event.defaultPrevented || event.nativeEvent.isComposing) return;
    const block = blocks[at], self = event.target === event.currentTarget, key = event.key, modifier = event.ctrlKey || event.metaKey;
    const handled = () => { event.preventDefault(); event.stopPropagation(); };
    if (event.altKey && event.shiftKey && !modifier && (key === "ArrowUp" || key === "ArrowDown")) {
      handled();
      move(block.id, key === "ArrowUp" ? -1 : 1, self ? "wrapper" : "content");
    } else if (event.altKey && key === "F10") {
      handled();
      focusToolbar(event.currentTarget.querySelector<HTMLElement>(".ps-block-toolbar"));
    } else if (modifier && event.shiftKey && !event.altKey && key.toLowerCase() === "d" && block.canDuplicate) {
      handled();
      duplicate(block.id);
    } else if (event.altKey && event.shiftKey && !modifier && key.toLowerCase() === "z") {
      handled();
      remove(block.id);
    } else if (!self) {
      if (key === "Escape") { handled(); event.currentTarget.focus(); }
    } else if (key === "ArrowUp" || key === "ArrowLeft" || key === "ArrowDown" || key === "ArrowRight" || key === "Home" || key === "End") {
      const to = key === "Home" ? 0 : key === "End" ? blocks.length - 1 : at + (key === "ArrowUp" || key === "ArrowLeft" ? -1 : 1);
      const target = blocks[to];
      if (!target) return;
      handled();
      select(target.id, "wrapper");
      wrapper(target.id)?.focus();
    } else if (key === "Enter") {
      handled();
      focusContent(event.currentTarget);
    } else if ((key === "Delete" || key === "Backspace") && !disabled) {
      handled();
      remove(block.id);
    }
  };
  const current = blocks.find(block => block.id === selected);
  const inspector = current ? <>
    <div className="ps-inspector-card">
      <BlockIcon name={current.icon} size={24}/>
      <div><h3>{current.label}</h3><p className="ps-muted">{t(descriptions[current.kind])}</p></div>
    </div>
    {current.settings && <div className="ps-inspector-settings">{current.settings}</div>}
    <details className="ps-inspector-advanced">
      <summary>{t("Advanced")}</summary>
      <dl><div><dt>{t("Block type")}</dt><dd><code>{current.type}</code></dd></div><div><dt>{t("Block ID")}</dt><dd><code>{current.id}</code></dd></div></dl>
    </details>
  </> : <div className="ps-inspector-empty">
    <p>{t("No block selected. Select a block to see its settings.")}</p>
    <p className="ps-muted">{t("{words} words · {count} blocks", {words: outline.words, count: blocks.length})}</p>
  </div>;
  // The inspector renders outside the draft form: keep its forms (searches) from saving the draft.
  const inspectorPanel = <div className="ps-block-inspector" lang={deskLocale} onSubmit={event => event.stopPropagation()}>{inspector}</div>;
  return <div className={overview ? "ps-block-workspace ps-with-overview" : "ps-block-workspace"} lang={deskLocale}>
    {!disabled && <div className="ps-block-header">
      <RovingToolbar label={t("Document tools")} className="ps-document-tools">
        {inserter && <button type="button" className="ps-tool-button ps-add-block" data-toolbar-item="" aria-expanded={adding?.anchor === "header"}
          onClick={() => adding?.anchor === "header" ? closeInserter() : openInserter(current ? index(current.id) + 1 : blocks.length, "header")}>
          <BlockIcon name="plus"/><span>{t("Add block")}</span>
        </button>}
        <button type="button" className="ps-tool-button" data-toolbar-item="" aria-pressed={overview} onClick={() => setOverview(!overview)}>
          <BlockIcon name="list-view"/><span>{t("Document overview")}</span>
        </button>
        {tools}
      </RovingToolbar>
      {panel("header")}
    </div>}
    {overview && <DocumentOverview disabled={disabled} selected={selected} outline={outline} onClose={() => setOverview(false)}
      entries={blocks.map(block => ({id: block.id, icon: block.icon, label: block.label, excerpt: block.excerpt}))}
      onOpen={id => { select(id, "content"); }} onMove={(id, delta) => { if (!disabled) onMove(id, delta); }}/>}
    <div ref={canvas} className="ps-block-canvas">
      {blocks.map((block, at) => {
        const isSelected = block.id === selected;
        return <div key={block.id} className={["ps-block", `ps-block-${block.kind}`, block.writing ? "ps-writing-block" : "", isSelected ? "is-selected" : ""].filter(Boolean).join(" ")}
          data-block-id={block.id} data-block-type={block.type} role="group" aria-label={t("Block {number}: {type}", {number: at + 1, type: block.label})}
          tabIndex={isSelected ? 0 : -1} onPointerDownCapture={pressed} onFocus={() => { if (!isSelected && !pointer.current) onSelect(block.id); }}
          onClick={() => { if (!isSelected) onSelect(block.id); }} onKeyDown={event => keyDown(event, at)}>
          {isSelected && !disabled && <BlockToolbar number={at + 1} count={blocks.length} icon={block.icon} label={block.label}
            transforms={block.transforms} tools={block.tools} canDuplicate={block.canDuplicate}
            onTransform={target => { const id = onTransform(block.id, target); if (id) select(id, "content"); }}
            onMove={delta => move(block.id, delta, delta < 0 ? "up" : "down")}
            onInsert={where => openInserter(where === "before" ? at : at + 1, block.id)}
            onDuplicate={() => duplicate(block.id)} onSettings={() => onSettings?.()} onRemove={() => remove(block.id)}/>}
          {panel(block.id)}
          <div className="ps-block-content">{block.content}</div>
        </div>;
      })}
      {inserter && !disabled && <div className="ps-block-appender">
        <button type="button" aria-expanded={adding?.anchor === "end"} onClick={() => adding?.anchor === "end" ? closeInserter() : openInserter(blocks.length, "end")}>
          <BlockIcon name="plus"/><span>{t("Add block at the end")}</span>
        </button>
        {panel("end")}
      </div>}
    </div>
    {inspectorHost ? createPortal(inspectorPanel, inspectorHost)
      : inspectorHost === undefined && !disabled && <aside className="ps-block-inspector-inline" aria-label={inspectorLabel ?? t("Block settings")}>{inspectorPanel}</aside>}
  </div>;
}
