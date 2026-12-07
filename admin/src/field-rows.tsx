// Rows of a repeater or flexible content field in the article editor: numbered rows that open and
// close, sort by dragging a handle or with Alt+Arrow keys, copy, and remove, with "Expand all" and
// "Collapse all". A repeater of a few simple fields draws its rows as table lines instead. A row is
// named by what it holds (its first text), not by its number. Flexible content adds modules from a
// picker of its layouts, between rows or at the end: each layout shows the theme's preview image and
// description when the theme ships them, else the drawing and description its field sets. The rows
// edit the editor's flat value tree through the parent, which owns it.
import {useRef, useState} from "react";
import type {ReactNode} from "react";
import {CardPicker, Popover, Repeater, useDisclosureSet} from "@rcooler/react-admin";
import type {Field} from "./api";
import {newID} from "./blocks";
import {useMessages} from "./desk-language";
import {fieldMessages, fillFieldMessage} from "./custom-field-messages";
import type {FieldValue as Value} from "./field-values";
import {LayoutDrawing} from "./features/types/builder/field-icons";
import {designSummary} from "./features/editor/fields/design-model";
import type {DesignCatalog, DesignControl} from "./features/editor/fields/design-model";

/** A row the parent has not made yet: a copy of another row, or a module of a layout. */
export type RowDraft = Value & {copyOf?: string; layoutID?: string};

export interface LayoutOption {field: Field; count: number; visible: boolean;}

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
  /** The text that names a row: its summary field, or its first text. */
  summary: (row: Value) => string | undefined;
  renderRow: (row: Value) => ReactNode;
  /** Rows as table lines under one line of column titles. */
  inline?: boolean;
  header?: ReactNode;
  /** The id the row's fields take, so a link elsewhere can focus them. */
  rowAnchor?: (row: Value) => string | undefined;
  /** Design settings of each module, when the theme offers a design scale: their summary shows in the header. */
  design?: DesignControl;
  /** The theme's design catalog: its layout previews and descriptions fill the module picker. */
  layoutCatalog?: DesignCatalog;
  /** Table lines that end in a Design button, which their column titles leave room for. */
  lineDesign?: boolean;
  /** Called with the rows in their new order, including drafts for new rows. */
  apply: (rows: RowDraft[]) => void;
  /** A new empty repeater row. */
  newRow: () => RowDraft;
}

export function ContainerRows({field, rows, disabled, minimum, layouts, layoutOf, summary, renderRow, inline, header, rowAnchor, design, layoutCatalog, lineDesign, apply, newRow}: ContainerRowsProps) {
  const t = useMessages(fieldMessages);
  const label = field.label || field.key;
  const flexible = !!layouts;
  const presentation = field.presentation ?? {};
  const keys = rows.map(row => row.value_id);
  // Closed rows open by themselves around an invalid control, and revealRow opens them around a field
  // another screen links to.
  const disclosure = useDisclosureSet(keys, {defaultOpen: rows.length <= 3});
  const nameOf = (_row: Value, index: number) => fillFieldMessage(t("{label} · Row {number}"), {label, number: String(index + 1)});
  const addLabel = presentation.button_label || fillFieldMessage(t(flexible ? "Add {label} module" : "Add {label} row"), {label});
  return <div className={`ps-rows${flexible ? " is-modules" : ""}${inline ? " is-lines" : ""}${inline && lineDesign ? " has-line-design" : ""}`}>
    <Repeater label={label} rows={rows} rowKey={row => row.value_id} rowName={nameOf} disabled={disabled} disclosure={disclosure}
      layout={inline ? "inline" : "block"} header={header} min={minimum} max={field.max_rows || undefined}
      rowTitle={(row, index) => {
        const layout = flexible ? layoutOf(row) : undefined;
        if (layout) return layout.label || layout.key;
        return summary(row) ?? fillFieldMessage(t("Row {number}"), {number: String(index + 1)});
      }}
      rowSummary={flexible ? row => summary(row) : undefined}
      rowMeta={design ? (row => {
        const text = row.row_id ? designSummary(design.of(row.row_id), design.catalog) : "";
        return text ? <span className="ps-design-chip" title={text}>{text}</span> : undefined;
      }) : undefined}
      onChange={next => apply(next as RowDraft[])}
      duplicateRow={row => ({...row, value_id: newID(), copyOf: row.value_id} as RowDraft)}
      createRow={flexible ? undefined : newRow}
      renderAdd={flexible ? (insert, position) => <AddModule layouts={layouts!} catalog={layoutCatalog} label={label} compact={position < rows.length}
        position={position} disabled={disabled} buttonLabel={addLabel}
        onPick={layout => insert({...newRow(), layoutID: layout.id} as RowDraft)}/> : undefined}
      insertBetween={!inline}
      labels={{add: addLabel, insert: position => fillFieldMessage(t("Add a row at position {position}"), {position: String(position)}),
        duplicate: name => fillFieldMessage(t("Duplicate {name}"), {name}), remove: name => fillFieldMessage(t("Remove {name}"), {name}),
        expandAll: t("Expand all"), collapseAll: t("Collapse all"), invalid: t("has errors"),
        handle: name => fillFieldMessage(t("Move {name}"), {name}),
        moved: (name, position, count) => fillFieldMessage(t("{name} moved to position {position} of {count}."), {name, position: String(position), count: String(count)})}}
      renderRow={(row, {index}) => {
        const anchor = rowAnchor?.(row);
        // Table lines are groups already; a block names the group around its fields.
        return inline ? renderRow(row)
          : <div className="ps-row-fields" role="group" aria-label={nameOf(row, index)} id={anchor} tabIndex={anchor ? -1 : undefined}>{renderRow(row)}</div>;
      }}
      empty={<p className="ps-muted ps-rows-empty">{flexible ? t("No modules yet.") : t("No rows yet.")}</p>}/>
  </div>;
}

/** "Add module": a picker of the flexible content's layouts with their drawings. */
function AddModule({layouts, catalog, label, compact, position, disabled, buttonLabel, onPick}: {
  layouts: readonly LayoutOption[]; catalog?: DesignCatalog; label: string; compact: boolean; position: number; disabled: boolean; buttonLabel: string;
  onPick: (layout: Field) => void;
}) {
  const t = useMessages(fieldMessages);
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const available = layouts.filter(option => option.visible);
  const options = available.map(option => {
    const theme = catalog?.layouts?.[option.field.key];
    return {
      value: option.field.id, label: option.field.label || option.field.key,
      description: atLayoutMaximum(option)
        ? fillFieldMessage(t("Limit reached ({count} of {maximum})"), {count: String(option.count), maximum: String(option.field.layout_max_rows)})
        : option.field.presentation?.description || theme?.description,
      preview: theme?.preview ? <img className="ps-layout-preview" src={theme.preview} alt="" loading="lazy" decoding="async"/>
        : <LayoutDrawing thumbnail={option.field.presentation?.thumbnail}/>,
      disabled: atLayoutMaximum(option),
    };
  });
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
