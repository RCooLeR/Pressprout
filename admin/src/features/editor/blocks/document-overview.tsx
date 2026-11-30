import {useId, useLayoutEffect, useRef, useState} from "react";
import type {DragEvent, KeyboardEvent} from "react";
import {useMessages} from "../../../desk-language";
import {BlockIcon} from "./block-icons";
import type {IconName} from "./block-icons";
import {blockEditorMessages} from "./block-editor-messages";
import type {DocumentOutline} from "./block-model";
import {dropIndex, droppedAt} from "./drag-order";

// Document overview: the list view (every block, in order: arrow keys move, Enter opens the
// block, Alt+Shift+arrows move the block itself; rows can also be dragged) and the outline
// (headings with their levels, plus word, character and reading-time counts).

const rowDragType = "application/x-pressprout-overview-row";

export interface OverviewEntry {id: string; icon: IconName; label: string; excerpt: string}

export function DocumentOverview({entries, selected, outline, disabled, onOpen, onMove, onMoveTo, onClose}: {
  entries: readonly OverviewEntry[];
  selected: string;
  outline: DocumentOutline;
  disabled: boolean;
  /** Selects the block and moves focus into the canvas. */
  onOpen: (id: string) => void;
  onMove: (id: string, delta: -1 | 1) => void;
  /** Moves a block to a new index (dragging a row). */
  onMoveTo: (id: string, to: number) => void;
  onClose: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const [tab, setTab] = useState<"list" | "outline">("list");
  const id = useId();
  const list = useRef<HTMLOListElement>(null);
  const [active, setActive] = useState(selected);
  const focusAfterMove = useRef("");
  const [drag, setDrag] = useState<{id: string; gap?: number}>();
  const rows = () => Array.from(list.current?.querySelectorAll(":scope > li") ?? []);
  const dragOver = (event: DragEvent<HTMLOListElement>) => {
    if (!drag || !event.dataTransfer.types.includes(rowDragType)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    const gap = dropIndex(rows(), event.clientY);
    if (gap !== drag.gap) setDrag({...drag, gap});
  };
  const drop = (event: DragEvent<HTMLOListElement>) => {
    if (!drag) return;
    event.preventDefault();
    const from = entries.findIndex(entry => entry.id === drag.id);
    const to = from < 0 || drag.gap === undefined ? undefined : droppedAt(from, drag.gap);
    setDrag(undefined);
    if (to === undefined || disabled) return;
    focusAfterMove.current = drag.id;
    onMoveTo(drag.id, to);
  };
  const gapClass = (index: number) => drag?.gap === undefined || droppedAt(entries.findIndex(entry => entry.id === drag.id), drag.gap) === undefined ? ""
    : drag.gap === index ? "is-drop-before" : drag.gap === entries.length && index === entries.length - 1 ? "is-drop-after" : "";
  const current = entries.some(entry => entry.id === active) ? active : entries.some(entry => entry.id === selected) ? selected : entries[0]?.id;
  useLayoutEffect(() => {
    if (!focusAfterMove.current) return;
    list.current?.querySelector<HTMLElement>(`[data-overview-id="${CSS.escape(focusAfterMove.current)}"]`)?.focus();
    focusAfterMove.current = "";
  });
  const keyDown = (event: KeyboardEvent<HTMLLIElement>, index: number) => {
    const entry = entries[index];
    if (event.altKey && event.shiftKey && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
      event.preventDefault();
      if (disabled) return;
      focusAfterMove.current = entry.id;
      onMove(entry.id, event.key === "ArrowUp" ? -1 : 1);
      return;
    }
    const to = event.key === "ArrowDown" ? index + 1 : event.key === "ArrowUp" ? index - 1 : event.key === "Home" ? 0 : event.key === "End" ? entries.length - 1 : -2;
    if (to !== -2) {
      event.preventDefault();
      const target = entries[Math.max(0, Math.min(entries.length - 1, to))];
      setActive(target.id);
      list.current?.querySelector<HTMLElement>(`[data-overview-id="${CSS.escape(target.id)}"]`)?.focus();
    } else if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      onOpen(entry.id);
    }
  };
  return <section className="ps-document-overview" aria-labelledby={`${id}-title`}>
    <div className="ps-overview-head">
      <h3 id={`${id}-title`} className="visually-hidden">{t("Document overview")}</h3>
      <div role="tablist" aria-label={t("Document overview")} className="ps-overview-tabs" onKeyDown={event => {
        if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
        event.preventDefault();
        const next = tab === "list" ? "outline" : "list";
        setTab(next);
        requestAnimationFrame(() => document.getElementById(`${id}-tab-${next}`)?.focus());
      }}>
        {(["list", "outline"] as const).map(key => <button key={key} id={`${id}-tab-${key}`} type="button" role="tab" aria-selected={tab === key}
          aria-controls={`${id}-panel-${key}`} tabIndex={tab === key ? 0 : -1} onClick={() => setTab(key)}>{t(key === "list" ? "List view" : "Outline")}</button>)}
      </div>
      <button type="button" className="ps-icon-button" aria-label={t("Close document overview")} onClick={onClose}><BlockIcon name="close"/></button>
    </div>
    <div id={`${id}-panel-list`} role="tabpanel" aria-labelledby={`${id}-tab-list`} hidden={tab !== "list"}>
      {entries.length ? <ol ref={list} role="listbox" aria-label={t("Blocks")} className="ps-overview-list" onDragOver={dragOver} onDrop={drop}
        onDragLeave={event => { if (drag && !event.currentTarget.contains(event.relatedTarget as Node | null)) setDrag({id: drag.id}); }}>
        {entries.map((entry, index) => <li key={entry.id} role="option" aria-selected={entry.id === selected} tabIndex={entry.id === current ? 0 : -1}
          className={[drag?.id === entry.id ? "is-dragged" : "", gapClass(index)].filter(Boolean).join(" ") || undefined}
          draggable={!disabled && entries.length > 1} onDragStart={event => {
            event.dataTransfer.effectAllowed = "move";
            event.dataTransfer.setData(rowDragType, entry.id);
            setDrag({id: entry.id});
          }} onDragEnd={() => setDrag(undefined)}
          data-overview-id={entry.id} onClick={() => onOpen(entry.id)} onFocus={() => setActive(entry.id)} onKeyDown={event => keyDown(event, index)}>
          <BlockIcon name={entry.icon} size={16}/>
          <span className="ps-overview-label">{entry.label}</span>
          {entry.excerpt && <span className="ps-overview-excerpt">{entry.excerpt}</span>}
        </li>)}
      </ol> : <p className="ps-muted">{t("Blocks you add appear here.")}</p>}
      {entries.length > 1 && !disabled && <p className="ps-muted ps-overview-hint">{t("Alt+Shift+Up or Down moves the focused block.")}</p>}
    </div>
    <div id={`${id}-panel-outline`} role="tabpanel" aria-labelledby={`${id}-tab-outline`} hidden={tab !== "outline"}>
      <dl className="ps-overview-counts">
        <div><dt>{t("Words")}</dt><dd>{outline.words}</dd></div>
        <div><dt>{t("Characters")}</dt><dd>{outline.characters}</dd></div>
        <div><dt>{t("Time to read")}</dt><dd>{outline.minutes ? t("{count} min", {count: outline.minutes}) : "—"}</dd></div>
      </dl>
      {outline.headings.length ? <ul className="ps-overview-outline">
        {outline.headings.map(heading => <li key={heading.id} data-level={heading.level}>
          <button type="button" className="ps-link-button" onClick={() => onOpen(heading.id)}>
            <span className="ps-outline-level">H{heading.level}</span> {heading.text || <em>{t("(Empty heading)")}</em>}
          </button>
          {heading.skipped && <span className="ps-outline-warning">{t("Skips a heading level")}</span>}
        </li>)}
      </ul> : <p className="ps-muted">{t("Headings you add appear here.")}</p>}
    </div>
  </section>;
}
