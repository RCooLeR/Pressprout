// Rows of a repeater or flexible content field in the article editor: numbered rows that open and
// close, sort by dragging a handle or with Alt+Arrow keys, copy, and remove, with "Expand all" and
// "Collapse all". Flexible content adds modules from a picker of its layouts, between rows or at
// the end. The rows edit the editor's flat value tree through the parent, which owns it.
import {useEffect, useRef, useState} from "react";
import {flushSync} from "react-dom";
import type {ReactNode} from "react";
import {CardPicker, Popover, Repeater, useDisclosureSet} from "@rcooler/react-admin";
import type {Field} from "./api";
import {newID} from "./blocks";
import {useMessages} from "./desk-language";
import {fieldMessages, fillFieldMessage} from "./custom-field-messages";
import type {FieldValue as Value} from "./field-permissions";
import {LayoutDrawing} from "./features/types/builder/field-icons";
import {isFirstInvalidControl} from "./field-tabs";

/** A row the parent has not made yet: a copy of another row, or a module of a layout. */
export type RowDraft = Value & {copyOf?: string; layoutID?: string};

export interface LayoutOption {field: Field; count: number; visible: boolean; editable: boolean;}

const revealEvent = "ps-reveal-field";

/** Opens every closed row around the element, so it can take the focus. */
export function revealField(element: Element) {
  element.dispatchEvent(new Event(revealEvent, {bubbles: true}));
}

export const atLayoutMaximum = (option: LayoutOption) => !!option.field.layout_max_rows && option.count >= option.field.layout_max_rows;

export interface ContainerRowsProps {
  field: Field;
  rows: readonly Value[];
  disabled: boolean;
  minimum: number;
  /** The layouts a flexible content field offers; absent for a repeater. */
  layouts?: readonly LayoutOption[];
  /** The layout a flexible row holds. */
  layoutOf: (row: Value) => Field | undefined;
  /** The text of the row's summary field, for a closed row. */
  summary: (row: Value) => string | undefined;
  renderRow: (row: Value) => ReactNode;
  /** Whether the reader's role keeps the row from being removed. */
  locked: (row: Value) => boolean;
  /** The id the row's fields take, so a link elsewhere can focus them. */
  rowAnchor?: (row: Value) => string | undefined;
  /** Called with the rows in their new order, including drafts for new rows. */
  apply: (rows: RowDraft[]) => void;
  /** A new empty repeater row. */
  newRow: () => RowDraft;
}

export function ContainerRows({field, rows, disabled, minimum, layouts, layoutOf, summary, renderRow, rowAnchor, locked, apply, newRow}: ContainerRowsProps) {
  const t = useMessages(fieldMessages);
  const label = field.label || field.key;
  const flexible = !!layouts;
  const presentation = field.presentation ?? {};
  const keys = rows.map(row => row.value_id);
  const disclosure = useDisclosureSet(keys, {defaultOpen: rows.length <= 3});
  const [refused, setRefused] = useState(false);
  const container = useRef<HTMLDivElement>(null);
  const opened = useRef(disclosure);
  opened.current = disclosure;
  // A closed row opens around a control the browser finds invalid, so its message can show, and
  // around a field another screen links to. The listeners capture: "invalid" does not bubble, and
  // an outer row must open before an inner one.
  useEffect(() => {
    const element = container.current;
    if (!element) return;
    const open = (target: EventTarget | null) => {
      if (!(target instanceof Element)) return false;
      const items = element.querySelector(":scope > .rc-repeater > .rc-sortable > .rc-sortable-list")?.children ?? [];
      const index = Array.from(items).findIndex(item => item.contains(target));
      const body = index < 0 ? null : items[index].querySelector(":scope > div > .rc-collapse > .rc-collapse-body");
      const key = keysRef.current[index];
      if (!(body instanceof HTMLElement) || !body.hidden || key === undefined) return false;
      flushSync(() => opened.current.setOpen(key, true));
      return true;
    };
    const invalid = (event: Event) => {
      const control = event.target;
      if (!control || !open(control) || !isFirstInvalidControl(control)) return;
      event.preventDefault();
      requestAnimationFrame(() => { if (control.isConnected) { control.focus(); control.reportValidity(); } });
    };
    const reveal = (event: Event) => { open(event.target); };
    element.addEventListener("invalid", invalid, true);
    element.addEventListener(revealEvent, reveal, true);
    return () => { element.removeEventListener("invalid", invalid, true); element.removeEventListener(revealEvent, reveal, true); };
  }, []);
  const keysRef = useRef(keys);
  keysRef.current = keys;
  const nameOf = (_row: Value, index: number) => fillFieldMessage(t("{label} · Row {number}"), {label, number: String(index + 1)});
  const addLabel = presentation.button_label || fillFieldMessage(t(flexible ? "Add {label} module" : "Add {label} row"), {label});
  return <div className={`ps-rows${flexible ? " is-modules" : ""}`} ref={container}>
    {refused && <p className="ps-notice" role="alert">{t("Your role cannot remove this row because it may contain restricted fields.")}</p>}
    <Repeater label={label} rows={rows} rowKey={row => row.value_id} rowName={nameOf} disabled={disabled} disclosure={disclosure}
      layout={presentation.row_layout === "table" ? "inline" : "block"} min={minimum} max={field.max_rows || undefined}
      rowTitle={(row, index) => {
        const layout = flexible ? layoutOf(row) : undefined;
        return layout ? layout.label || layout.key : fillFieldMessage(t("{label} · Row {number}"), {label, number: String(index + 1)});
      }}
      rowSummary={row => summary(row)}
      onChange={next => {
        const kept = new Set(next.map(row => row.value_id));
        if (rows.some(row => !kept.has(row.value_id) && locked(row))) { setRefused(true); return; }
        setRefused(false);
        apply(next as RowDraft[]);
      }}
      duplicateRow={row => ({...row, value_id: newID(), copyOf: row.value_id} as RowDraft)}
      createRow={flexible ? undefined : newRow}
      renderAdd={flexible ? (insert, position) => <AddModule layouts={layouts!} label={label} compact={position < rows.length}
        position={position} disabled={disabled} buttonLabel={addLabel}
        onPick={layout => insert({...newRow(), layoutID: layout.id} as RowDraft)}/> : undefined}
      insertBetween
      labels={{add: addLabel, insert: position => fillFieldMessage(t("Add a row at position {position}"), {position: String(position)}),
        duplicate: name => fillFieldMessage(t("Duplicate {name}"), {name}), remove: name => fillFieldMessage(t("Remove {name}"), {name}),
        expandAll: t("Expand all"), collapseAll: t("Collapse all"), invalid: t("has errors"),
        handle: name => fillFieldMessage(t("Move {name}"), {name}),
        moved: (name, position, count) => fillFieldMessage(t("{name} moved to position {position} of {count}."), {name, position: String(position), count: String(count)})}}
      renderRow={(row, {index}) => {
        const anchor = rowAnchor?.(row);
        return <div className="ps-row-fields" role="group" aria-label={nameOf(row, index)} id={anchor} tabIndex={anchor ? -1 : undefined}>{renderRow(row)}</div>;
      }}
      empty={<p className="ps-muted ps-rows-empty">{flexible ? t("No modules yet.") : t("No rows yet.")}</p>}/>
  </div>;
}

/** "Add module": a picker of the flexible content's layouts with their drawings. */
function AddModule({layouts, label, compact, position, disabled, buttonLabel, onPick}: {
  layouts: readonly LayoutOption[]; label: string; compact: boolean; position: number; disabled: boolean; buttonLabel: string;
  onPick: (layout: Field) => void;
}) {
  const t = useMessages(fieldMessages);
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const available = layouts.filter(option => option.visible && option.editable);
  const options = available.map(option => ({
    value: option.field.id, label: option.field.label || option.field.key,
    description: atLayoutMaximum(option)
      ? fillFieldMessage(t("Limit reached ({count} of {maximum})"), {count: String(option.count), maximum: String(option.field.layout_max_rows)})
      : option.field.presentation?.description,
    preview: <LayoutDrawing thumbnail={option.field.presentation?.thumbnail}/>, disabled: atLayoutMaximum(option),
  }));
  const name = compact ? fillFieldMessage(t("Add a module at position {position}"), {position: String(position + 1)}) : buttonLabel;
  return <>
    <button type="button" ref={anchor} className={compact ? "rc-repeater-insert-button" : "ps-primary-outline btn btn-outline-primary btn-sm"}
      aria-label={compact ? name : undefined} aria-expanded={open} disabled={disabled || !available.length} onClick={() => setOpen(!open)}>
      {compact ? <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg> : name}
    </button>
    <Popover open={open} anchorRef={anchor} className="ps-module-picker" label={fillFieldMessage(t("Layouts of {label}"), {label})} onClose={() => setOpen(false)}>
      <div>
        <CardPicker label={fillFieldMessage(t("Layouts of {label}"), {label})} options={options} searchLabel={t("Search layouts")} autoFocus
          empty={<p className="ps-muted">{t("No layout matches.")}</p>}
          onSelect={value => {
            const layout = available.find(option => option.field.id === value);
            if (layout && !atLayoutMaximum(layout)) { setOpen(false); onPick(layout.field); }
          }}/>
      </div>
    </Popover>
  </>;
}
