// The field table of the field group builder: the fields of one parent as sortable rows (drag a
// handle or press Alt+Arrow keys on it), each opening to its settings. Groups and repeaters show
// their sub-fields in a nested table inside their settings; flexible content shows its layouts,
// each with its own table. The schema stays a flat, parent-linked field list.
import {createContext, useContext, useEffect, useState} from "react";
import type {ReactNode} from "react";
import {SortableList} from "@rcooler/react-admin";
import type {ContentType, Field, FieldPresentation, LayoutThumbnail} from "../../../api";
import {layoutThumbnails} from "../../../api";
import {newID} from "../../../blocks";
import {useMessages} from "../../../desk-language";
import {schemaMessages} from "../../../schema-messages";
import {typesMessages} from "../types-messages";
import type {TypesMessage} from "../types-messages";
import {FieldEditor} from "./field-editor";
import {LayoutDrawing} from "./field-icons";
import type {FieldTypeID} from "./field-types";
import {nilID, parentOf, placeEditorTabs, removeEditorTab, renameEditorTab, startEditorTab, tabStartingAt} from "./schema-model";

/** What every row of the builder needs: the schema, its state and the edits it can make. */
export interface Builder {
  fields: readonly Field[];
  types: readonly ContentType[];
  dirty: boolean;
  byID: ReadonlyMap<string, Field>;
  containers: readonly Field[];
  savedFields: ReadonlyMap<string, Field>;
  registering: boolean;
  pendingTypes: ReadonlyMap<string, FieldTypeID>;
  privateFields: boolean;
  locked: boolean;
  canAdd: boolean;
  /** Search results are filtered: rows cannot move then. */
  filtered: boolean;
  isOpen: (field: Field) => boolean;
  toggle: (field: Field) => void;
  patch: (id: string, changes: Partial<Field>) => void;
  setType: (id: string, type: FieldTypeID) => void;
  assignTab: (id: string, label: string, placement: "top" | "left") => void;
  /** Adds a field under a parent, after a sibling when given, and opens it. */
  addField: (parent: string, after?: Field) => void;
  /** Adds a layout to a flexible content field. */
  addLayout: (flexible: Field) => void;
  duplicate: (field: Field) => void;
  copyGroup: (field: Field) => void;
  remove: (field: Field) => void;
  /** Guided single-step deletion for a saved content-type field (retires + unexposes + deletes). */
  deleteSaved?: (field: Field) => void;
  /** The desk address of the articles whose draft has no value for a saved field. */
  articlesWithout?: (field: Field) => string;
  /** Puts siblings in a new order. */
  reorder: (siblings: readonly Field[]) => void;
  /** On a paged top level, the move of a page's first or last field onto the neighbouring page,
   * or undefined when there is no field to swap with. */
  pageMove?: (field: Field, offset: -1 | 1) => (() => void) | undefined;
  /** Replaces the fields after a change to several of them, such as a tab. */
  replace: (fields: Field[]) => void;
  /** The field group select of a top-level field in a type with several groups. */
  groupControl: (field: Field) => ReactNode;
}

const BuilderContext = createContext<Builder | null>(null);
export const BuilderProvider = BuilderContext.Provider;

export function useBuilder(): Builder {
  const builder = useContext(BuilderContext);
  if (!builder) throw new Error("field table outside the builder");
  return builder;
}

/** The direct children of a parent, in schema order. */
export function childrenOf(fields: readonly Field[], parent: string) {
  return fields.filter(field => parentOf(field) === parent);
}

/** The flat schema with one parent's children put in a new order; every subtree follows its parent. */
export function reorderSiblings(fields: readonly Field[], ordered: readonly Field[]): Field[] {
  if (!ordered.length) return [...fields];
  const parent = parentOf(ordered[0]);
  const moved = new Set(ordered.map(field => field.id));
  const children = new Map<string, Field[]>();
  for (const field of fields) {
    const list = children.get(parentOf(field)) ?? [];
    list.push(field);
    children.set(parentOf(field), list);
  }
  let next = 0;
  children.set(parent, (children.get(parent) ?? []).map(field => moved.has(field.id) ? ordered[next++] : field));
  const out: Field[] = [];
  const seen = new Set<string>();
  const visit = (id: string, depth: number) => {
    for (const field of children.get(id) ?? []) {
      if (seen.has(field.id) || depth > 64) continue;
      seen.add(field.id);
      out.push(field);
      visit(field.id, depth + 1);
    }
  };
  visit(nilID, 0);
  // A field whose parent is missing stays where it was, at the end; validation names it.
  for (const field of fields) if (!seen.has(field.id)) out.push(field);
  return out;
}

export function FieldTable({rows, parent, depth, label, addLabel, children}: {
  rows: readonly Field[]; parent: string; depth: number; label: string; addLabel?: string; children?: ReactNode;
}) {
  const builder = useBuilder();
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  return <div className={`ps-fg-table${depth ? " is-nested" : ""}`}>
    {rows.length > 0 && <div className="ps-fg-head" aria-hidden="true">
      <span/><span>#</span><span>{t("Label")}</span><span>{tt("Key")}</span><span>{tt("Field type")}</span>
    </div>}
    <SortableList label={label} items={rows} itemKey={field => field.id} itemName={field => field.label || field.key || t("New field")}
      disabled={builder.locked || builder.filtered} onMove={next => builder.reorder(next)}
      labels={{handle: name => tt("Move {name}", {name}), moved: (name, position, count) => tt("{name} moved to position {position} of {count}.", {name, position, count})}}
      empty={<p className="ps-fg-empty ps-muted">{depth ? tt("No sub-fields yet.") : t("This type has no custom fields.")}</p>}
      renderItem={(field, row) => {
        const tab = tabStartingAt(rows, row.index);
        return <>
          {tab && <TabRow tab={tab} siblings={rows} index={row.index}/>}
          <FieldEditor field={field} order={row.index + 1} handle={row.handle} depth={depth}
            moveUp={row.moveUp ?? (parent === nilID && row.index === 0 ? builder.pageMove?.(field, -1) : undefined)}
            moveDown={row.moveDown ?? (parent === nilID && row.index === rows.length - 1 ? builder.pageMove?.(field, 1) : undefined)}
            startTab={!tab && !builder.byID.get(parent)?.one_layout ? () => builder.replace(startEditorTab(builder.fields, rows, row.index, tt("New tab"), newID)) : undefined}/>
        </>;
      }}/>
    {children}
    {addLabel !== undefined && <div className={depth ? "ps-fg-nested-foot" : "ps-fg-drop"}>
      <button type="button" className="ps-primary-outline btn btn-outline-primary btn-sm" disabled={builder.locked || !builder.canAdd}
        onClick={() => builder.addField(parent)}>{addLabel || tt("Add field")}</button>
    </div>}
  </div>;
}

/** A Tab row, as in ACF: it names the tab the following fields belong to, until the next Tab row. */
function TabRow({tab, siblings, index}: {tab: NonNullable<Field["editor_tab"]>; siblings: readonly Field[]; index: number}) {
  const builder = useBuilder();
  const tt = useMessages(typesMessages);
  const [label, setLabel] = useState(tab.label);
  useEffect(() => setLabel(tab.label), [tab.label]);
  return <div className="ps-fg-tab-row" role="group" aria-label={tt("Tab {label}", {label: tab.label})}>
    <svg className="ps-fg-icon" width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false"><path d="M3 8h7l2-3h9v14H3zM3 8v11"/></svg>
    <span className="ps-fg-tab-kind">{tt("Tab")}</span>
    <input className="form-control form-control-sm" value={label} maxLength={160} required disabled={builder.locked} aria-label={tt("Tab label")}
      onChange={event => {
        setLabel(event.target.value);
        // A tab keeps a name: an empty box leaves the last one in place.
        if (event.target.value.trim()) builder.replace(renameEditorTab(builder.fields, tab.id, event.target.value));
      }}/>
    <select className="form-select form-select-sm" value={tab.placement} disabled={builder.locked} aria-label={tt("Tab placement")}
      onChange={event => builder.replace(placeEditorTabs(builder.fields, tab.group_id, event.target.value as "top" | "left"))}>
      <option value="top">{tt("Tabs on top")}</option>
      <option value="left">{tt("Tabs on the left")}</option>
    </select>
    <button type="button" className="ps-link ps-danger" disabled={builder.locked}
      onClick={() => builder.replace(removeEditorTab(builder.fields, siblings, index))}>{tt("Remove tab")}</button>
  </div>;
}

/** The layouts of a flexible content field: each a module editors can add, with its own fields. */
export function LayoutsEditor({flexible, depth}: {flexible: Field; depth: number}) {
  const builder = useBuilder();
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  const layouts = childrenOf(builder.fields, flexible.id);
  const setPresentation = (layout: Field, changes: Partial<FieldPresentation>) => {
    const presentation: FieldPresentation = {...layout.presentation, ...changes};
    for (const key of Object.keys(presentation) as (keyof FieldPresentation)[]) if (presentation[key] === undefined || presentation[key] === "") delete presentation[key];
    builder.patch(layout.id, {presentation: Object.keys(presentation).length ? presentation : undefined});
  };
  return <div className="ps-fg-modules">
    <SortableList label={tt("Layouts of {label}", {label: flexible.label || flexible.key})} items={layouts} itemKey={layout => layout.id}
      itemName={layout => layout.label || layout.key} disabled={builder.locked || builder.filtered} onMove={next => builder.reorder(next)}
      labels={{handle: name => tt("Move {name}", {name}), moved: (name, position, count) => tt("{name} moved to position {position} of {count}.", {name, position, count})}}
      empty={<p className="ps-muted">{tt("Add a layout for each kind of module.")}</p>}
      renderItem={(layout, row) => {
        const existing = builder.savedFields.has(layout.id);
        const children = childrenOf(builder.fields, layout.id);
        const presentation = layout.presentation ?? {};
        return <section className="ps-fg-module" aria-label={layout.label || layout.key}>
          <div className="ps-fg-module-head">
            <span className="ps-m-handle">{row.handle}</span>
            <span className="ps-fg-module-drawing"><LayoutDrawing thumbnail={presentation.thumbnail}/></span>
            <label className="ps-m-label">{t("Label")}<input value={layout.label ?? ""} maxLength={160} disabled={builder.locked}
              onChange={event => builder.patch(layout.id, {label: event.target.value || undefined})}/></label>
            <label className="ps-m-name">{tt("Name")}<input className="ps-fg-mono" value={layout.key} required maxLength={128} disabled={builder.locked}
              onChange={event => builder.patch(layout.id, {key: event.target.value})}/></label>
            <label className="ps-m-thumb">{tt("Drawing")}<select value={presentation.thumbnail ?? ""} disabled={builder.locked}
              onChange={event => setPresentation(layout, {thumbnail: (event.target.value || undefined) as LayoutThumbnail | undefined})}>
              <option value="">{tt("Plain text")}</option>
              {layoutThumbnails.filter(name => name !== "text").map(name => <option key={name} value={name}>{tt(thumbnailNames[name])}</option>)}
            </select></label>
            <label className="ps-m-display">{tt("Display")}<select value={presentation.row_layout ?? "block"} disabled={builder.locked}
              onChange={event => setPresentation(layout, {row_layout: event.target.value === "block" ? undefined : event.target.value as "table" | "row"})}>
              <option value="block">{tt("Block")}</option><option value="table">{tt("Table")}</option><option value="row">{tt("Row")}</option>
            </select></label>
            <span className="ps-fg-module-actions">
              <button type="button" className="ps-link" disabled={builder.locked || !builder.canAdd} onClick={() => builder.duplicate(layout)}>{tt("Duplicate")}</button>
              {!existing && <button type="button" className="ps-link ps-danger" disabled={builder.locked} onClick={() => builder.remove(layout)}>{tt("Delete")}</button>}
            </span>
          </div>
          <label className="ps-fg-module-description">{tt("Description in the module picker")}
            <input value={presentation.description ?? ""} maxLength={280} disabled={builder.locked}
              onChange={event => setPresentation(layout, {description: event.target.value || undefined})}/></label>
          <FieldTable rows={children} parent={layout.id} depth={depth + 1} label={tt("Fields of {label}", {label: layout.label || layout.key})}
            addLabel={tt("Add field to {label}", {label: layout.label || layout.key})}/>
        </section>;
      }}/>
    <button type="button" className="rc-button" disabled={builder.locked || !builder.canAdd} onClick={() => builder.addLayout(flexible)}>{tt("Add layout")}</button>
  </div>;
}

export const thumbnailNames: Record<LayoutThumbnail, TypesMessage> = {
  hero: "Hero", cards: "Cards", accordion: "Accordion", benefits: "Benefits", cta: "Call to action", slider: "Slider", stats: "Stats",
  tabs: "Tabs", "text-image": "Text and image", quote: "Quote", list: "List", form: "Form", gallery: "Gallery", text: "Plain text",
};
