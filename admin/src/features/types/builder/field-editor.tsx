// One field of the field group builder: an ACF-style row (handle, order, label with its row
// actions, name, type) that opens to its settings in tabs: General, Validation, Presentation
// and Conditional logic. Containers show their sub-fields or layouts inside General.
import {useRef, useState} from "react";
import type {ReactNode} from "react";
import {Popover, SegmentedControl, Switch, TabPanels} from "@rcooler/react-admin";
import type {Field, FieldPresentation} from "../../../api";
import {ConditionalDefaultEditor} from "../../../conditional-field-defaults";
import {useMessages} from "../../../desk-language";
import {FieldDefaultEditor} from "../../../field-default";
import {schemaMessages} from "../../../schema-messages";
import type {SchemaMessage} from "../../../schema-messages";
import {isReusableSectionType} from "../../../sections";
import {typesMessages} from "../types-messages";
import {ChoicesEditor, ConditionsEditor, EditorTabEditor, FieldTypeSelect, labelOf} from "./field-settings";
import {FieldTypeIcon} from "./field-icons";
import {childrenOf, FieldTable, LayoutsEditor, useBuilder} from "./field-table";
import {decoratedInput, fieldTypeOf, holdsValue} from "./field-types";
import {canSearchField, fieldPublicAPIVisible, fieldThemeVisible, hasTextEditor, nilID} from "./schema-model";
import {TypePicker} from "./type-picker";

const kinds = ["text", "integer", "decimal", "price", "boolean", "date", "instant", "reference", "json", "container"] as const;
const textEditors = [
  ["", "Single line"],
  ["textarea", "Multiline"],
  ["html_source", "Rich text (WYSIWYG)"],
  ["code", "Code"],
  ["color", "Color picker"],
] as const;
const widths = ["25", "33", "50", "66", "75", "100"] as const;

export const fieldElementID = (field: Field) => `schema-field-${field.id}`;

/** A key from a label, as ACF writes one: lower case, words joined with underscores. */
export function slugKey(label: string) {
  return label.normalize("NFKD").replace(/[̀-ͯ]/g, "").toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .trim().replace(/[\s-]+/g, "_").slice(0, 64);
}

function cleanPresentation(presentation: FieldPresentation): FieldPresentation | undefined {
  const next = {...presentation};
  for (const key of Object.keys(next) as (keyof FieldPresentation)[]) if (next[key] === undefined || next[key] === "") delete next[key];
  return Object.keys(next).length ? next : undefined;
}

export interface FieldEditorProps {
  field: Field;
  order: number;
  handle: ReactNode;
  depth: number;
  moveUp?: () => void;
  moveDown?: () => void;
  /** Starts a Tab row at this field, for the field and the rest of its run. */
  startTab?: () => void;
}

export function FieldEditor({field, order, handle, depth, moveUp, moveDown, startTab}: FieldEditorProps) {
  const builder = useBuilder();
  const t = useMessages(schemaMessages);
  const tt = useMessages(typesMessages);
  const [tab, setTab] = useState("general");
  const [picking, setPicking] = useState(false);
  const [moving, setMoving] = useState(false);
  const [keyTouched, setKeyTouched] = useState(!!field.key);
  const moveButton = useRef<HTMLButtonElement>(null);
  const knownMessage = (detail: string) => Object.hasOwn(schemaMessages, detail) ? t(detail as SchemaMessage) : undefined;
  const {byID, containers, locked, privateFields} = builder;
  const saved = builder.savedFields.get(field.id);
  const existing = !!saved;
  const registered = !privateFields && !builder.registering;
  const canRequire = registered ? saved && !saved.required && field.conditions?.length : !existing;
  const type = fieldTypeOf(field, builder.pendingTypes.get(field.id));
  const fixed = locked || existing;
  const open = builder.isOpen(field);
  const parentID = field.parent_id || nilID;
  const parent = byID.get(parentID);
  const insideFlexible = !!parent?.one_layout;
  const layoutChoice = field.kind === "container" && insideFlexible;
  const presentation = field.presentation ?? {};
  const setPresentation = (changes: Partial<FieldPresentation>) => builder.patch(field.id, {presentation: cleanPresentation({...presentation, ...changes})});
  const patch = (changes: Partial<Field>) => builder.patch(field.id, changes);
  const name = field.label || field.key || t("New field");
  const keyName = field.key || t("field");
  const message = type === "message";
  const choiceType = type === "select" || type === "checkbox" || type === "radio" || type === "button_group" || !!field.choices?.length;
  const singleChoice = type === "select" || type === "radio" || type === "button_group";
  const minimum = !field.reference_list ? "Minimum rows" : field.reference_editor === "image" ? "Minimum images" : "Minimum articles";
  const maximum = !field.reference_list ? "Maximum rows" : field.reference_editor === "image" ? "Maximum images" : "Maximum articles";
  const referenceMode = field.reference_list ? `${field.reference_editor}_list` : field.reference_editor ?? "";
  const valueChildren = childrenOf(builder.fields, field.id).filter(child => child.kind !== "container" && child.presentation?.control !== "message");

  const general = <div className="ps-fg-rows">
    <SettingRow label={tt("Field type")} hint={existing ? tt("A saved field keeps how its values are stored.") : undefined}>
      <div className="ps-fg-inline">
        <FieldTypeSelect value={type} insideFlexible={insideFlexible} references={!privateFields} fixed={fixed} disabled={locked}
          onChange={next => builder.setType(field.id, next)}/>
        {!fixed && <button type="button" className="rc-button" onClick={() => setPicking(true)}>
          <FieldTypeIcon type="flexible_content" size={16}/> {tt("Browse fields")}</button>}
      </div>
      <TypePicker open={picking} value={type} insideFlexible={insideFlexible} references={!privateFields}
        onPick={next => { if (next !== type) builder.setType(field.id, next); }} onClose={() => setPicking(false)}/>
    </SettingRow>
    <SettingRow label={tt("Field label")} hint={tt("Shown on the edit screen.")}>
      <input value={field.label ?? ""} disabled={locked} maxLength={160} aria-label={tt("Field label")}
        onChange={event => {
          const label = event.target.value;
          patch(!existing && !keyTouched ? {label: label || undefined, key: slugKey(label)} : {label: label || undefined});
        }}/>
    </SettingRow>
    <SettingRow label={tt("Field name")} hint={existing ? tt("Themes and the API use this name.") : tt("Used by themes and the API. It follows the label until you change it.")}>
      <input className="ps-fg-mono" value={field.key} required disabled={locked} maxLength={128} aria-label={tt("Field name")}
        onChange={event => { setKeyTouched(true); patch({key: event.target.value}); }}/>
    </SettingRow>
    {!message && <SettingRow label={tt("Instructions")} hint={tt("Shown under the field for authors and editors.")}>
      <textarea rows={2} maxLength={2000} value={field.instructions ?? ""} disabled={locked} aria-label={tt("Instructions")}
        onChange={event => patch({instructions: event.target.value.trim() ? event.target.value : undefined})}/>
    </SettingRow>}
    {message && <SettingRow label={tt("Message")} hint={tt("Editors see this text in place of a field. It stores no value.")}>
      <textarea rows={3} maxLength={4000} value={presentation.message ?? ""} disabled={locked} aria-label={tt("Message")}
        onChange={event => setPresentation({message: event.target.value || undefined})}/>
    </SettingRow>}
    {choiceType && (field.kind === "text" || field.choice_list) && <SettingRow label={tt("Choices")}>
      <ChoicesEditor field={field} disabled={locked} update={choices => patch({choices, editor_default: undefined, conditional_defaults: undefined})}/>
    </SettingRow>}
    {type === "range" && <SettingRow label={tt("Range")} hint={existing ? tt("A saved range can only grow.") : undefined}>
      <div className="ps-fg-inline">
        {(["range_min", "range_max", "range_step"] as const).map(bound => <label key={bound}>{tt(bound === "range_min" ? "Minimum" : bound === "range_max" ? "Maximum" : "Step")}
          <input inputMode="decimal" value={presentation[bound] ?? ""} disabled={locked} size={8}
            onChange={event => setPresentation({[bound]: event.target.value.trim() || undefined})}/></label>)}
      </div>
    </SettingRow>}
    {(type === "group" || type === "repeater" || type === "container") && <SettingRow label={tt("Sub fields")} wide>
      <FieldTable rows={childrenOf(builder.fields, field.id)} parent={field.id} depth={depth + 1}
        label={tt("Sub-fields of {label}", {label: name})} addLabel={tt("Add sub-field")}/>
    </SettingRow>}
    {type === "flexible_content" && <SettingRow label={tt("Layouts")} wide hint={tt("Each layout is a module editors can add. Its drawing and description appear in the module picker.")}>
      <LayoutsEditor flexible={field} depth={depth}/>
    </SettingRow>}
    {holdsValue(type) && <SettingRow label={tt("Default value")}>
      <FieldDefaultEditor field={field} disabled={locked || !!presentation.hidden} update={value => patch({editor_default: value})}/>
      <ConditionalDefaultEditor field={field} definitions={byID} disabled={locked || !!presentation.hidden} update={rules => patch({conditional_defaults: rules})}/>
    </SettingRow>}
    {!privateFields && parentID === nilID && !message && <SettingRow label={tt("Translations")} hint={tt(translationHints[(field.translation_policy || "translated") as keyof typeof translationHints] ?? translationHints.translated)}>
      <SegmentedControl label={tt("Translations")} size="small" disabled={locked} value={field.translation_policy || "translated"}
        onChange={value => patch({translation_policy: value === "translated" ? undefined : value})}
        options={[{value: "translated", label: t("Translate independently")}, {value: "copy_once", label: t("Copy once")},
          {value: "shared", label: t("Share by edition")},
          ...(!field.required && !field.required_to_publish && !field.min_rows ? [{value: "excluded", label: t("Source locale only")}] : [])]}/>
    </SettingRow>}
    <SettingRow label={tt("Advanced")}>
      <details className="ps-fg-advanced">
        <summary>{tt("Stored as")}</summary>
        <div className="ps-fg-inline">
          <label>{t("Kind")}<select aria-label={t("Kind")} value={field.kind} disabled={fixed} onChange={event => patch({kind: event.target.value, layout: undefined,
            min_rows: undefined, max_rows: undefined, layout_min_rows: undefined, layout_max_rows: undefined, max_length: undefined, text_editor: undefined,
            editor_default: undefined, conditional_defaults: undefined, reference_editor: undefined, reference_list: undefined, fallback_default_locale: undefined, target_types: undefined, min_value: undefined, max_value: undefined, choices: undefined,
            choice_list: undefined, one_layout: undefined, presentation: presentation.width ? {width: presentation.width} : undefined,
            public: event.target.value === "reference" ? undefined : field.public,
            visibility: event.target.value === "reference" ? undefined : field.visibility})}>
            {fixed ? <option value={field.kind}>{knownMessage(field.kind) ?? field.kind}</option>
              : kinds.filter(kind => !privateFields || kind !== "reference").map(kind => <option key={kind} value={kind}>{t(kind)}</option>)}
          </select></label>
          {hasTextEditor(field) && !presentation.format && !message && <label>{t("Text editor")}<select aria-label={t("Text editor")} value={field.text_editor ?? ""} disabled={locked}
            onChange={event => {
              const selection = textEditors.find(([value]) => value === event.target.value);
              if (selection) patch({text_editor: selection[0] || undefined});
            }}>
            {textEditors.map(([value, label]) => <option value={value} key={value}>{t(label)}</option>)}
          </select></label>}
          {field.kind === "reference" && <label>{t("Reference editor")}<select aria-label={t("Reference editor")} value={referenceMode} disabled={locked || (existing && field.reference_list)}
            onChange={event => {
              const mode = event.target.value;
              if (mode === "article_list" || mode === "image_list") {
                patch({reference_editor: mode === "image_list" ? "image" : "article", reference_list: true, fallback_default_locale: mode === "article_list" ? field.fallback_default_locale : undefined, target_types: mode === "article_list" ? field.target_types : undefined, public: undefined, visibility: undefined});
              } else {
                patch({reference_editor: mode === "article" || mode === "image" || mode === "file" || mode === "video" ? mode : undefined,
                  reference_list: undefined, fallback_default_locale: mode === "article" ? field.fallback_default_locale : undefined, target_types: mode === "article" ? field.target_types : undefined, min_rows: undefined, max_rows: undefined, public: undefined, visibility: undefined});
              }
            }}>
            <option value="">{t("UUID")}</option><option value="article">{t("Article picker")}</option>
            {(!existing || field.reference_list) && <option value="article_list">{t("Ordered article list")}</option>}
            {(!existing || field.reference_list) && <option value="image_list">{t("Ordered image gallery")}</option>}
            <option value="image">{t("Image version picker")}</option><option value="file">{t("File version picker")}</option>
            <option value="video">{t("Video picker (MP4)")}</option>
          </select></label>}
          {field.kind === "container" && <label>{t("Layout")}<input value={field.layout ?? ""} required disabled={locked || existing} onChange={event => patch({layout: event.target.value})}/></label>}
        </div>
      </details>
    </SettingRow>
  </div>;

  const canDelete = !!saved?.retired && !fieldThemeVisible(saved) && !saved.filterable && !saved.searchable;
  const deleteBlockedByDirty = builder.dirty && !canDelete;
  const deleteSavedAction = () => {
    if (builder.dirty) {
      if (canDelete && window.confirm(tt("Delete the field “{name}” from this type? Articles lose it with their next version. Earlier versions keep its values. This cannot be undone.", {name}))) {
        builder.remove(field);
      }
      return;
    }
    builder.deleteSaved?.(field);
  };
  const canHide = !field.required && !field.required_to_publish && !field.min_rows && !field.editor_default && !field.conditional_defaults?.length &&
    !builder.fields.some(other => other.conditions?.some(group => group.some(rule => rule.field_id === field.id)) ||
      other.conditional_defaults?.some(item => item.when.some(group => group.some(rule => rule.field_id === field.id))));
  const validation = <div className="ps-fg-rows">
    {holdsValue(type) && <SettingRow label={tt("Required")} hint={registered && !saved
      ? tt("New fields on a registered type must be optional.")
      : registered && !saved?.required ? tt("A saved optional field can become required only with conditional logic.") : undefined}>
      <Switch checked={!!field.required} disabled={locked || !canRequire || insideFlexible || !!presentation.hidden} aria-label={tt("Required")} onText={tt("Yes")} offText={tt("No")}
        onChange={checked => patch({required: checked || undefined, required_to_publish: undefined})}/>
    </SettingRow>}
    {!privateFields && holdsValue(type) && !field.required && <SettingRow label={tt("Needed to publish")}
      hint={tt("Drafts save without it. Live pages stay online; their next version needs a value.")}>
      <div className="ps-fg-inline">
        <Switch checked={!!field.required_to_publish} disabled={locked || !!presentation.hidden || field.translation_policy === "excluded"} aria-label={tt("Needed to publish")}
          onText={tt("Yes")} offText={tt("No")} onChange={checked => patch({required_to_publish: checked || undefined})}/>
        {registered && existing && builder.articlesWithout && <a href={builder.articlesWithout(field)}>{tt("Articles without a value")}</a>}
      </div>
    </SettingRow>}
    {field.kind === "text" && !message && <SettingRow label={t("Max length")}>
      <input type="number" min={0} value={field.max_length || ""} disabled={locked || existing} aria-label={t("Max length")}
        onChange={event => patch({max_length: Number(event.target.value) || undefined})}/>
    </SettingRow>}
    {(field.kind === "integer" || field.kind === "decimal") && presentation.control !== "range" && <SettingRow label={tt("Numeric bounds")} hint={existing ? tt("Saved bounds can only be widened or cleared.") : undefined}>
      <div className="ps-fg-inline">
        <label>{tt("Minimum")}<input inputMode="decimal" value={field.min_value ?? ""} disabled={locked} size={8}
          onChange={event => patch({min_value: event.target.value.trim() || undefined})}/></label>
        <label>{tt("Maximum")}<input inputMode="decimal" value={field.max_value ?? ""} disabled={locked} size={8}
          onChange={event => patch({max_value: event.target.value.trim() || undefined})}/></label>
      </div>
    </SettingRow>}
    {field.kind === "reference" && field.reference_editor === "article" && <SettingRow label={tt("Target content types")} hint={tt("Restrict picks to these content types. Leave all unchecked to allow any type.")}>
      <div className="ps-fg-checks">
        {(() => {
          const selectable = builder.types.filter(item => !isReusableSectionType(item));
          const knownKeys = new Set(selectable.map(item => item.key));
          const selected = new Set(field.target_types ?? []);
          const extras = (field.target_types ?? []).filter(key => !knownKeys.has(key));
          const toggleTarget = (key: string, checked: boolean) => {
            const next = new Set(selected);
            if (checked) next.add(key); else next.delete(key);
            const ordered = [...selectable.map(item => item.key).filter(k => next.has(k)), ...extras.filter(k => next.has(k))];
            patch({target_types: ordered.length ? ordered : undefined});
          };
          return <>
            {selectable.map(item => <label className="ps-checkbox" key={item.type_id}>
              <input type="checkbox" checked={selected.has(item.key)} disabled={locked}
                onChange={event => toggleTarget(item.key, event.target.checked)}/>
              {" "}{item.settings?.singular_label || item.label} <code>({item.key})</code>
            </label>)}
            {extras.map(key => <label className="ps-checkbox" key={`extra:${key}`}>
              <input type="checkbox" checked disabled={locked}
                onChange={event => toggleTarget(key, event.target.checked)}/>
              {" "}<code>{key}</code>
            </label>)}
          </>;
        })()}
      </div>
    </SettingRow>}
    {(field.kind === "container" || field.reference_list) && <SettingRow label={tt("Rows")}>
      <div className="ps-fg-inline">
        {(!field.reference_list || existing) && <label>{t(minimum)}<input type="number" min={0} max={10000} value={field.min_rows || ""} disabled={fixed || registered}
          onChange={event => patch({min_rows: Number(event.target.value) || undefined})}/></label>}
        <label>{t(maximum)}<input type="number" min={0} max={10000} value={field.max_rows || ""} disabled={locked || existing}
          onChange={event => patch({max_rows: Number(event.target.value) || undefined})}/></label>
      </div>
    </SettingRow>}
    {layoutChoice && <SettingRow label={tt("Rows of this layout")}>
      <div className="ps-fg-inline">
        <label>{t("Minimum rows of this layout")}<input type="number" min={0} max={field.layout_max_rows || 10000} value={field.layout_min_rows || ""}
          disabled={fixed || registered} onChange={event => patch({layout_min_rows: Number(event.target.value) || undefined})}/></label>
        <label>{t("Maximum rows of this layout")}<input type="number" min={field.layout_min_rows || 0} max={10000} value={field.layout_max_rows || ""}
          disabled={locked || existing} onChange={event => patch({layout_max_rows: Number(event.target.value) || undefined})}/></label>
      </div>
    </SettingRow>}
    {!holdsValue(type) && field.kind !== "container" && <p className="ps-muted">{tt("Messages store no value, so they have nothing to validate.")}</p>}
  </div>;

  const presentationTab = <div className="ps-fg-rows">
    {registered && existing && !parent && field.kind !== "container" && !message && <SettingRow label={tt("Hide from editor")}
      hint={tt("Values stay available to themes and the API. Only optional fields without defaults or dependent rules can be hidden.")}>
      <Switch checked={!!presentation.hidden} disabled={locked || (!presentation.hidden && !canHide)} aria-label={tt("Hide from editor")}
        onText={tt("Yes")} offText={tt("No")} onChange={checked => setPresentation({hidden: checked || undefined})}/>
    </SettingRow>}
    {registered && existing && <SettingRow label={tt("Retire field")}
      hint={tt("Hide this field from new edit forms and AI summaries while keeping values in past revisions.")}>
      <Switch checked={!!field.retired} disabled={locked} aria-label={tt("Retire field")}
        onText={tt("Yes")} offText={tt("No")} onChange={checked => patch({retired: checked || undefined})}/>
    </SettingRow>}
    {registered && existing && <SettingRow label={tt("Delete field")} hint={deleteBlockedByDirty
      ? tt("Save your other schema changes before deleting this field.")
      : tt("Removes this field from themes, filters, search, and future article revisions. Earlier revisions keep its values.")}>
      <button type="button" className="rc-button ps-danger" disabled={locked || deleteBlockedByDirty} onClick={deleteSavedAction}>{tt("Delete field")}</button>
    </SettingRow>}
    <SettingRow label={tt("Width")} hint={tt("Fields share a row while their widths add up to 100%.")}>
      <SegmentedControl label={tt("Width")} size="small" disabled={locked} value={String(presentation.width ?? 100)}
        options={widths.map(width => ({value: width, label: `${width}%`}))}
        onChange={value => setPresentation({width: value === "100" ? undefined : Number(value)})}/>
    </SettingRow>
    {singleChoice && <SettingRow label={tt("Show choices as")}>
      <SegmentedControl label={tt("Show choices as")} size="small" disabled={locked} value={type}
        options={[{value: "select", label: tt("Select")}, {value: "radio", label: tt("Radio buttons")}, {value: "button_group", label: tt("Button group")}]}
        onChange={value => setPresentation({control: value === "select" ? undefined : value})}/>
    </SettingRow>}
    {type === "true_false" && <>
      <SettingRow label={tt("Show as")}>
        <SegmentedControl label={tt("Show as")} size="small" disabled={locked} value={presentation.control === "switch" ? "switch" : "checkbox"}
          options={[{value: "switch", label: tt("Switch")}, {value: "checkbox", label: tt("Checkbox")}]}
          onChange={value => setPresentation(value === "switch" ? {control: "switch"} : {control: undefined, on_text: undefined, off_text: undefined})}/>
      </SettingRow>
      {presentation.control === "switch" && <SettingRow label={tt("On and off text")}>
        <div className="ps-fg-inline">
          <label>{tt("On text")}<input value={presentation.on_text ?? ""} maxLength={32} disabled={locked} placeholder={tt("Yes")}
            onChange={event => setPresentation({on_text: event.target.value || undefined})}/></label>
          <label>{tt("Off text")}<input value={presentation.off_text ?? ""} maxLength={32} disabled={locked} placeholder={tt("No")}
            onChange={event => setPresentation({off_text: event.target.value || undefined})}/></label>
        </div>
      </SettingRow>}
    </>}
    {decoratedInput(type) && <>
      <SettingRow label={tt("Placeholder")}>
        <input value={presentation.placeholder ?? ""} maxLength={128} disabled={locked} aria-label={tt("Placeholder")}
          onChange={event => setPresentation({placeholder: event.target.value || undefined})}/>
      </SettingRow>
      <SettingRow label={tt("Prepend and append")} hint={tt("Short text joined to the input, such as a currency or a unit.")}>
        <div className="ps-fg-inline">
          <label>{tt("Prepend")}<input value={presentation.prepend ?? ""} maxLength={32} disabled={locked} size={10}
            onChange={event => setPresentation({prepend: event.target.value || undefined})}/></label>
          <label>{tt("Append")}<input value={presentation.append ?? ""} maxLength={32} disabled={locked} size={10}
            onChange={event => setPresentation({append: event.target.value || undefined})}/></label>
        </div>
      </SettingRow>
    </>}
    {field.kind === "container" && !field.one_layout && <SettingRow label={tt("Row display")}>
      <SegmentedControl label={tt("Row display")} size="small" disabled={locked} value={presentation.row_layout ?? "block"}
        options={[{value: "block", label: tt("Block")}, {value: "table", label: tt("Table")}, {value: "row", label: tt("Row")}]}
        onChange={value => setPresentation({row_layout: value === "block" ? undefined : value})}/>
    </SettingRow>}
    {field.kind === "container" && !field.one_layout && valueChildren.length > 0 && <SettingRow label={tt("Row summary")} hint={tt("The sub-field shown on a closed row.")}>
      <select value={presentation.row_title ?? ""} disabled={locked} aria-label={tt("Row summary")}
        onChange={event => setPresentation({row_title: event.target.value || undefined})}>
        <option value="">{tt("Row number only")}</option>
        {valueChildren.map(child => <option key={child.id} value={child.id}>{child.label || child.key}</option>)}
      </select>
    </SettingRow>}
    {(type === "repeater" || type === "flexible_content") && <SettingRow label={tt("Button label")}>
      <input value={presentation.button_label ?? ""} maxLength={64} disabled={locked} aria-label={tt("Button label")}
        placeholder={tt(type === "repeater" ? "Add row" : "Add module")} onChange={event => setPresentation({button_label: event.target.value || undefined})}/>
    </SettingRow>}
    {!insideFlexible && <SettingRow label={tt("Tab")}>
      <EditorTabEditor field={field} disabled={locked} assign={(label, placement) => builder.assignTab(field.id, label, placement)}/>
    </SettingRow>}
    {(builder.groupControl(field) || (!fixed && containers.length > 0)) && <SettingRow label={tt("Place")}>
      <div className="ps-fg-inline">
        {builder.groupControl(field)}
        {!fixed && <label>{t("Parent")}<select aria-label={t("Parent")} value={parentID} disabled={fixed} onChange={event => {
          const next = event.target.value;
          const flexible = byID.get(next)?.one_layout;
          patch({parent_id: next, layout_min_rows: flexible ? field.layout_min_rows : undefined,
            layout_max_rows: flexible ? field.layout_max_rows : undefined, editor_tab: undefined, group: undefined});
        }}>
          <option value={nilID}>{t("Top level")}</option>
          {containers.map(other => other.id !== field.id && <option key={other.id} value={other.id}>{other.label || other.key || other.id}</option>)}
        </select></label>}
      </div>
    </SettingRow>}
    {!privateFields && holdsValue(type) || field.kind === "container" && !privateFields ? <SettingRow label={tt("In themes")}>
      <div className="ps-fg-checks">
        <label className="ps-checkbox"><input type="checkbox" checked={!!field.filterable} disabled={locked} onChange={event => patch({filterable: event.target.checked})}/> {t("Filterable")}</label>
        {(field.kind !== "reference" || field.reference_list || field.reference_editor === "video") && <>
          <label className="ps-checkbox"><input type="checkbox" checked={fieldThemeVisible(field)} disabled={locked} onChange={event => patch(event.target.checked ? {public: true, visibility: undefined} : {public: false, visibility: undefined})}/> {t("Public in themes")}</label>
          {fieldThemeVisible(field) && <label className="ps-checkbox"><input type="checkbox" checked={fieldPublicAPIVisible(field)} disabled={locked} onChange={event => patch({public: true, visibility: event.target.checked ? "public_api" : "theme_only"})}/> {t("Expose in public API and feeds")}</label>}
          {field.kind === "reference" && field.reference_editor === "article" && field.reference_list && fieldThemeVisible(field) && <label className="ps-checkbox"><input type="checkbox" checked={!!field.fallback_default_locale} disabled={locked} onChange={event => patch({fallback_default_locale: event.target.checked || undefined})}/> {t("Fall back to default language when untranslated")}</label>}
        </>}
        {canSearchField(field, byID) && <label className="ps-checkbox">
          <input type="checkbox" checked={!!field.searchable} disabled={locked} onChange={event => patch({searchable: event.target.checked || undefined})}/>
          {t("Include in reader search when placed in the article body")}
        </label>}
        {field.searchable && <p className="ps-muted">{t("Only published row blocks with public, unrestricted text are searchable.")}</p>}
        {field.reference_editor === "video" && fieldThemeVisible(field) &&
          <p className="ps-muted">{t("Public pages can play approved MP4 files from this field.")}{parent && <> {t("Its parent fields must also be public in themes.")}</>}</p>}
        {field.reference_list && field.reference_editor === "image" && fieldThemeVisible(field) &&
          <p className="ps-muted">{t("Prepare public inline images for this gallery.")}{parent && <> {t("Its parent fields must also be public in themes.")}</>}</p>}
      </div>
    </SettingRow> : null}
  </div>;

  const tabs = [
    {key: "general", label: tt("General"), content: general},
    {key: "validation", label: tt("Validation"), content: validation},
    {key: "presentation", label: tt("Presentation"), content: presentationTab},
    {key: "conditions", label: tt("Conditional logic"), content: <div className="ps-fg-rows ps-fg-pad">
      <ConditionsEditor field={field} definitions={byID} disabled={locked} update={conditions => patch(!conditions && registered && !saved?.required ? {conditions, required: undefined} : {conditions})}/></div>},
  ];

  return <div className={`ps-fg-field${open ? " is-open" : ""}`} id={fieldElementID(field)} tabIndex={-1} data-depth={depth} role="group" aria-label={name}>
    <div className="ps-fg-row">
      <span className="ps-fg-handle">{handle}</span>
      <span className="ps-fg-order" aria-hidden="true">{order}</span>
      <div className="ps-fg-name">
        <button type="button" className="ps-fg-toggle" aria-expanded={open} onClick={() => builder.toggle(field)}>
          <span className="ps-fg-label">{name}</span>
          {field.required && !field.retired && <span className="ps-fg-required" aria-label={t("Required")}> *</span>}
          {field.retired && <span className="ps-muted"> ({tt("Retired")})</span>}
          <span className="visually-hidden"> · {tt(open ? "Close field" : "Edit field")}</span>
        </button>
        <span className="ps-fg-row-actions">
          <button type="button" className="ps-link" onClick={() => builder.toggle(field)}>{tt(open ? "Close" : "Edit")}</button>
          {field.kind === "container" && field.layout === "group" && !insideFlexible && !!field.key
            ? <button type="button" className="ps-link" disabled={locked || !builder.canAdd} onClick={() => builder.copyGroup(field)}>{t("Copy as optional group")}</button>
            : <button type="button" className="ps-link" aria-label={tt("Duplicate {key}", {key: keyName})} disabled={locked || !builder.canAdd || !field.key}
              onClick={() => builder.duplicate(field)}>{tt("Duplicate")}</button>}
          <button type="button" className="ps-link" ref={moveButton} aria-expanded={moving} disabled={locked || builder.filtered}
            onClick={() => setMoving(!moving)}>{tt("Move")}</button>
          {!existing && <button type="button" className="ps-link ps-danger" disabled={locked} onClick={() => builder.remove(field)}>{tt("Delete")}</button>}
          {registered && existing && <button type="button" className="ps-link ps-danger" disabled={locked || deleteBlockedByDirty} onClick={deleteSavedAction}>{tt("Delete")}</button>}
        </span>
        <Popover open={moving} anchorRef={moveButton} label={tt("Move {key}", {key: keyName})} onClose={() => setMoving(false)}>
          <div className="ps-fg-move">
            <button type="button" className="rc-button" disabled={!moveUp} onClick={() => { moveUp?.(); setMoving(false); }}>{t("Move {key} up", {key: keyName})}</button>
            <button type="button" className="rc-button" disabled={!moveDown} onClick={() => { moveDown?.(); setMoving(false); }}>{t("Move {key} down", {key: keyName})}</button>
            {startTab && <button type="button" className="rc-button" disabled={locked} onClick={() => { startTab(); setMoving(false); }}>{tt("Start a tab here")}</button>}
            {builder.groupControl(field)}
            {!fixed && <p className="ps-muted">{tt("To move it into a group, repeater or layout, open the field and choose a parent under Presentation.")}</p>}
          </div>
        </Popover>
      </div>
      <code className="ps-fg-key">{field.key || "—"}</code>
      <span className="ps-fg-type"><FieldTypeIcon type={type}/>{tt(labelOf(type))}</span>
    </div>
    {open && <div className="ps-fg-panel">
      <TabPanels label={tt("Settings of {name}", {name})} tabs={tabs} current={tab} onSelect={setTab} keepMounted/>
      <div className="ps-fg-panel-foot">
        <button type="button" className="rc-button" onClick={() => builder.toggle(field)}>{tt("Close field")}</button>
        <button type="button" className="ps-primary-outline btn btn-outline-primary btn-sm" disabled={locked || !builder.canAdd}
          onClick={() => { builder.toggle(field); builder.addField(parentID, field); }}>{tt("Close and add field")}</button>
      </div>
    </div>}
  </div>;
}

/** A setting: its label beside the control, or above it for a nested table ("wide"), so that each
 * nesting level costs padding rather than another label column. */
function SettingRow({label, hint, wide, children}: {label: string; hint?: string; wide?: boolean; children: ReactNode}) {
  return <div className={wide ? "ps-fg-setting is-wide" : "ps-fg-setting"}>
    <div className="ps-fg-setting-label"><span>{label}</span>{hint && <small className="ps-muted">{hint}</small>}</div>
    <div className="ps-fg-setting-control">{children}</div>
  </div>;
}

const translationHints = {
  translated: "Each language has its own value.",
  copy_once: "A new translation starts with this value, then each language keeps its own.",
  shared: "One value shared by every language of the edition.",
  excluded: "Only the source language has this field.",
} as const;
