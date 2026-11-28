// One field of the field group builder: an ACF-style row (order, label, key, type) that opens to
// its settings in sections: General, Validation, Presentation, Conditional logic and
// Permissions. Every control keeps the name it had in the schema editor.
import type {ReactNode} from "react";
import type {Field} from "../../../api";
import {ConditionalDefaultEditor} from "../../../conditional-field-defaults";
import {useMessages} from "../../../desk-language";
import {FieldDefaultEditor} from "../../../field-default";
import {schemaMessages} from "../../../schema-messages";
import type {SchemaMessage} from "../../../schema-messages";
import {typesMessages} from "../types-messages";
import {ChoicesEditor, ConditionsEditor, EditorTabEditor, FieldEditRoles, FieldTypeSelect, labelOf} from "./field-settings";
import type {FieldTypeID} from "./field-types";
import {canSearchField, hasTextEditor, nilID} from "./schema-model";

const kinds = ["text", "integer", "decimal", "price", "boolean", "date", "instant", "reference", "json", "container"] as const;
const textEditors = [
  ["", "Single line"],
  ["textarea", "Multiline"],
  ["html_source", "Rich text (WYSIWYG)"],
  ["code", "Code"],
  ["color", "Color picker"],
] as const;

export const fieldElementID = (field: Field) => `schema-field-${field.id}`;

export interface FieldEditorProps {
  field: Field;
  index: number;
  count: number;
  type: FieldTypeID;
  existing: boolean;
  locked: boolean;
  /** Search results are filtered: moving would reorder fields the reader cannot see. */
  filtered: boolean;
  open: boolean;
  privateFields: boolean;
  byID: ReadonlyMap<string, Field>;
  containers: Field[];
  depth: number;
  canAdd: boolean;
  /** Within a field group's section: whether the field can move up or down there. */
  canMoveUp?: boolean;
  canMoveDown?: boolean;
  /** The "Field group" select of a top-level field in a content type with several groups. */
  groupControl?: ReactNode;
  onToggle: () => void;
  patch: (changes: Partial<Field>) => void;
  setType: (type: FieldTypeID) => void;
  assignTab: (label: string, placement: "top" | "left") => void;
  move: (offset: number) => void;
  remove: () => void;
  duplicate: () => void;
  copyGroup: () => void;
  addChild: () => void;
}

export function FieldEditor(props: FieldEditorProps) {
  const {field, index, count, type, existing, locked, filtered, open, privateFields, byID, containers, depth, canAdd} = props;
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  const knownMessage = (detail: string) => Object.hasOwn(schemaMessages, detail) ? t(detail as SchemaMessage) : undefined;
  const fixed = locked || existing;
  const parentID = field.parent_id || nilID;
  const parent = byID.get(parentID);
  const insideFlexible = !!parent?.one_layout;
  const layoutChoice = field.kind === "container" && insideFlexible;
  const minimum = !field.reference_list ? "Minimum rows" : field.reference_editor === "image" ? "Minimum images" : "Minimum articles";
  const maximum = !field.reference_list ? "Maximum rows" : field.reference_editor === "image" ? "Maximum images" : "Maximum articles";
  const referenceMode = field.reference_list ? `${field.reference_editor}_list` : field.reference_editor ?? "";
  const name = field.label || field.key || t("New field");
  const keyName = field.key || t("field");
  const choiceType = type === "select" || type === "checkbox" || !!field.choices?.length;
  const childLabel = field.one_layout ? tt("Add layout") : tt("Add sub-field");
  return <fieldset className={`ps-field ps-fg-field${open ? " is-open" : ""}`} id={fieldElementID(field)} tabIndex={-1}
    style={{"--ps-fg-depth": depth} as React.CSSProperties}>
    <legend className="visually-hidden">{name}</legend>
    <div className="ps-fg-row">
      <span className="ps-fg-order" aria-hidden="true">{index + 1}</span>
      <div className="ps-fg-name">
        <button type="button" className="ps-fg-toggle" aria-expanded={open} onClick={props.onToggle}>
          <span className="ps-fg-label">{name}</span>
          <span className="visually-hidden"> · {tt(open ? "Close field" : "Edit field")}</span>
        </button>
        {field.required && <span className="ps-fg-required">{t("Required")}</span>}
      </div>
      <code className="ps-fg-key">{field.key || "—"}</code>
      <span className="ps-fg-type">{tt(labelOf(type))}</span>
    </div>
    <div className="ps-fg-settings" hidden={!open}>
      <section className="ps-fg-section" aria-label={tt("General")}>
        <h4>{tt("General")}</h4>
        <div className="ps-form-row">
          <FieldTypeSelect value={type} insideFlexible={insideFlexible} references={!privateFields} fixed={fixed} disabled={locked} onChange={props.setType}/>
          <label>{t("Label")}<input value={field.label ?? ""} disabled={locked} maxLength={320} onChange={event => props.patch({label: event.target.value || undefined})}/></label>
          <label>{t("Key")}<input value={field.key} required disabled={locked} maxLength={128} onChange={event => props.patch({key: event.target.value})}/></label>
        </div>
        <label className="ps-fg-instructions">{tt("Instructions")}<textarea rows={2} maxLength={2000} value={field.instructions ?? ""} disabled={locked}
          aria-describedby={`${fieldElementID(field)}-instructions-help`}
          onChange={event => props.patch({instructions: event.target.value.trim() ? event.target.value : undefined})}/></label>
        <p className="ps-muted" id={`${fieldElementID(field)}-instructions-help`}>{tt("Shown under the field for authors and editors.")}</p>
        <div className="ps-fg-stored" role="group" aria-label={tt("Stored as")}>
          <span className="ps-fg-caption" aria-hidden="true">{tt("Stored as")}</span>
          <div className="ps-form-row">
          <label>{t("Kind")}<select aria-label={t("Kind")} value={field.kind} disabled={fixed} onChange={event => props.patch({kind: event.target.value, layout: undefined,
            min_rows: undefined, max_rows: undefined, layout_min_rows: undefined, layout_max_rows: undefined, max_length: undefined, text_editor: undefined,
            editor_default: undefined, conditional_defaults: undefined, reference_editor: undefined, reference_list: undefined, choices: undefined,
            choice_list: undefined, one_layout: undefined, public: event.target.value === "reference" ? undefined : field.public})}>
            {fixed ? <option value={field.kind}>{knownMessage(field.kind) ?? field.kind}</option>
              : kinds.filter(kind => !privateFields || kind !== "reference").map(kind => <option key={kind} value={kind}>{t(kind)}</option>)}
          </select></label>
          {hasTextEditor(field) && <label>{t("Text editor")}<select aria-label={t("Text editor")} value={field.text_editor ?? ""} disabled={locked} onChange={event => {
            const selection = textEditors.find(([value]) => value === event.target.value);
            if (selection) props.patch({text_editor: selection[0] || undefined});
          }}>
            {textEditors.map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
          </select></label>}
          {field.kind === "reference" && <label>{t("Reference editor")}<select aria-label={t("Reference editor")} value={referenceMode} disabled={locked || (existing && field.reference_list)}
            onChange={event => {
              const mode = event.target.value;
              if (mode === "article_list" || mode === "image_list") {
                props.patch({reference_editor: mode === "image_list" ? "image" : "article", reference_list: true, public: undefined});
              } else {
                props.patch({reference_editor: mode === "article" || mode === "image" || mode === "file" ? mode : undefined,
                  reference_list: undefined, min_rows: undefined, max_rows: undefined, public: undefined});
              }
            }}>
            <option value="">{t("UUID")}</option><option value="article">{t("Article picker")}</option>
            {(!existing || field.reference_list) && <option value="article_list">{t("Ordered article list")}</option>}
            {(!existing || field.reference_list) && <option value="image_list">{t("Ordered image gallery")}</option>}
            <option value="image">{t("Image version picker")}</option><option value="file">{t("File version picker")}</option>
          </select></label>}
          {field.kind === "container" && <label>{t("Layout")}<input value={field.layout ?? ""} required disabled={locked || existing} onChange={event => props.patch({layout: event.target.value})}/></label>}
          </div>
        </div>
        {choiceType && (field.kind === "text" || field.choice_list) &&
          <ChoicesEditor field={field} disabled={locked} update={choices => props.patch({choices, editor_default: undefined, conditional_defaults: undefined})}/>}
        <FieldDefaultEditor field={field} disabled={locked} update={value => props.patch({editor_default: value})}/>
        <ConditionalDefaultEditor field={field} definitions={byID} disabled={locked} update={rules => props.patch({conditional_defaults: rules})}/>
      </section>
      <section className="ps-fg-section" aria-label={tt("Validation")}>
        <h4>{tt("Validation")}</h4>
        <div className="ps-form-row">
          <label className="ps-checkbox"><input type="checkbox" checked={!!field.required} disabled={fixed || insideFlexible}
            onChange={event => props.patch({required: event.target.checked || undefined})}/>{tt("Required")}</label>
          {field.kind === "text" && <label>{t("Max length")}<input type="number" min={0} value={field.max_length || ""} disabled={locked || existing} onChange={event => props.patch({max_length: Number(event.target.value) || undefined})}/></label>}
          {(field.kind === "container" || field.reference_list) && <>
            {(!field.reference_list || existing) && <label>{t(minimum)}<input type="number" min={0} max={10000} value={field.min_rows || ""} disabled={locked || existing} onChange={event => props.patch({min_rows: Number(event.target.value) || undefined})}/></label>}
            <label>{t(maximum)}<input type="number" min={0} max={10000} value={field.max_rows || ""} disabled={locked || existing} onChange={event => props.patch({max_rows: Number(event.target.value) || undefined})}/></label>
          </>}
          {layoutChoice && <>
            <label>{t("Minimum rows of this layout")}<input type="number" min={0} max={field.layout_max_rows || 10000} value={field.layout_min_rows || ""}
              disabled={locked || existing} onChange={event => props.patch({layout_min_rows: Number(event.target.value) || undefined})}/></label>
            <label>{t("Maximum rows of this layout")}<input type="number" min={field.layout_min_rows || 0} max={10000} value={field.layout_max_rows || ""}
              disabled={locked || existing} onChange={event => props.patch({layout_max_rows: Number(event.target.value) || undefined})}/></label>
          </>}
        </div>
        {existing && <p className="ps-muted">{tt("Required can change only while the field is new.")}</p>}
      </section>
      <section className="ps-fg-section" aria-label={tt("Presentation")}>
        <h4>{tt("Presentation")}</h4>
        <div className="ps-form-row">
          <label>{t("Parent")}<select aria-label={t("Parent")} value={parentID} disabled={fixed} onChange={event => {
            const next = event.target.value;
            const flexible = byID.get(next)?.one_layout;
            props.patch({parent_id: next, layout_min_rows: flexible ? field.layout_min_rows : undefined,
              layout_max_rows: flexible ? field.layout_max_rows : undefined, editor_tab: undefined, group: undefined});
          }}>
            {fixed ? <option value={parentID}>{parentID === nilID ? t("Top level") : parent?.label || parent?.key || parentID}</option> : <>
              <option value={nilID}>{t("Top level")}</option>
              {containers.map(other => other.id !== field.id && <option key={other.id} value={other.id}>{other.label || other.key || other.id}</option>)}
            </>}
          </select></label>
          {props.groupControl}
          {!insideFlexible && <EditorTabEditor field={field} disabled={locked} assign={props.assignTab}/>}
        </div>
        <div className="ps-actions">
          {!privateFields && <label className="ps-checkbox"><input type="checkbox" checked={!!field.filterable} disabled={locked} onChange={event => props.patch({filterable: event.target.checked})}/> {t("Filterable")}</label>}
          {!privateFields && (field.kind !== "reference" || field.reference_list) && <label className="ps-checkbox"><input type="checkbox" checked={!!field.public} disabled={locked} onChange={event => props.patch({public: event.target.checked})}/> {t("Public in themes")}</label>}
          {!privateFields && canSearchField(field, byID) && <label className="ps-checkbox">
            <input type="checkbox" checked={!!field.searchable} disabled={locked} onChange={event => props.patch({searchable: event.target.checked || undefined})}/>
            {t("Include in reader search when placed in the article body")}
          </label>}
          {field.searchable && <p className="ps-muted">{t("Only published row blocks with public, unrestricted text are searchable.")}</p>}
          {field.reference_list && field.reference_editor === "image" && field.public &&
            <p className="ps-muted">{t("Prepare public inline images for this gallery.")}{parent && <> {t("Its parent fields must also be public in themes.")}</>}</p>}
          {!privateFields && parentID === nilID && <label>{t("Translation policy")}
            <select value={field.translation_policy || "translated"} disabled={locked} onChange={event => props.patch({translation_policy: event.target.value})}>
              <option value="translated">{t("Translate independently")}</option><option value="copy_once">{t("Copy once")}</option>
              <option value="shared">{t("Share by edition")}</option>{!field.required && !field.min_rows && <option value="excluded">{t("Source locale only")}</option>}
            </select>
          </label>}
        </div>
      </section>
      <section className="ps-fg-section" aria-label={tt("Conditional logic")}>
        <h4>{tt("Conditional logic")}</h4>
        <ConditionsEditor field={field} definitions={byID} disabled={locked} update={conditions => props.patch({conditions})}/>
      </section>
      {!privateFields && <section className="ps-fg-section" aria-label={tt("Permissions")}>
        <h4>{tt("Permissions")}</h4>
        <FieldEditRoles field={field} disabled={locked} update={props.patch}/>
      </section>}
      <div className="ps-actions ps-fg-actions">
        <button type="button" aria-label={t("Move {key} up", {key: keyName})} disabled={locked || filtered || !(props.canMoveUp ?? index > 0)} onClick={() => props.move(-1)}>↑</button>
        <button type="button" aria-label={t("Move {key} down", {key: keyName})} disabled={locked || filtered || !(props.canMoveDown ?? index < count - 1)} onClick={() => props.move(1)}>↓</button>
        {field.kind === "container" && <button type="button" disabled={locked || !canAdd} onClick={props.addChild}>{childLabel}</button>}
        {field.kind === "container" && field.layout === "group" && !insideFlexible && !!field.key
          ? <button type="button" disabled={locked || !canAdd} onClick={props.copyGroup}>{t("Copy as optional group")}</button>
          : <button type="button" aria-label={tt("Duplicate {key}", {key: keyName})} disabled={locked || !canAdd || !field.key} onClick={props.duplicate}>{tt("Duplicate")}</button>}
        {!existing && <button type="button" className="ps-quiet" disabled={locked} onClick={props.remove}>{t("Remove")}</button>}
      </div>
    </div>
  </fieldset>;
}
