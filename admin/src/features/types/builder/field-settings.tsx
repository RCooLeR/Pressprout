// The setting controls of one field in the field group builder that ACF has and the original
// schema editor lacked: the field type catalogue, choices, conditional logic and editor tabs,
// plus the edit roles control moved here from the schema editor.
import {useEffect, useId, useMemo, useState} from "react";
import type {Field} from "../../../api";
import {ConditionGroupsEditor, defaultPredicate, scopeControllers} from "../../../conditional-field-defaults";
import {useMessages} from "../../../desk-language";
import {schemaMessages} from "../../../schema-messages";
import {typesMessages} from "../types-messages";
import {availableFieldTypes, fieldTypeCategories, formatChoices, parseChoices} from "./field-types";
import type {FieldTypeID} from "./field-types";

export function FieldTypeSelect({value, insideFlexible, references, fixed, disabled, onChange}: {
  value: FieldTypeID; insideFlexible: boolean; references: boolean; fixed: boolean; disabled: boolean; onChange: (type: FieldTypeID) => void;
}) {
  const t = useMessages(typesMessages);
  const types = availableFieldTypes({insideFlexible, references});
  const label = t("Field type");
  // The builder names the row beside the control, so the label text is for assistive technology.
  return <label><span className="visually-hidden">{label}</span><select aria-label={label} value={value} disabled={disabled || fixed} onChange={event => onChange(event.target.value as FieldTypeID)}>
    {fixed || !types.some(type => type.id === value)
      ? <option value={value}>{t(labelOf(value))}</option>
      : fieldTypeCategories.map(category => {
        const members = types.filter(type => type.category === category);
        return members.length ? <optgroup key={category} label={t(category)}>
          {members.map(type => <option key={type.id} value={type.id}>{t(type.label as keyof typeof typesMessages)}</option>)}
        </optgroup> : null;
      })}
  </select></label>;
}

const typeLabels: Record<FieldTypeID, keyof typeof typesMessages> = {
  text: "Text", textarea: "Text area", number: "Number", integer: "Integer", price: "Price", wysiwyg: "Rich text", code: "Code",
  image: "Image", gallery: "Gallery", file: "File", select: "Select", checkbox: "Checkbox", true_false: "True / False",
  post_object: "Post object", relationship: "Relationship", date_picker: "Date picker", date_time_picker: "Date and time picker",
  color_picker: "Color picker", group: "Group", repeater: "Repeater", flexible_content: "Flexible content", layout: "Layout",
  json: "JSON", reference_id: "Reference ID", container: "Container",
  range: "Range", email: "Email", url: "URL", radio: "Radio button", button_group: "Button group", link: "Link",
  time_picker: "Time picker", message: "Message",
};

export function labelOf(type: FieldTypeID): keyof typeof typesMessages {
  return typeLabels[type];
}

/** Choices as ACF writes them: one per line, "value : label". Kept as typed until it parses. */
export function ChoicesEditor({field, disabled, update}: {field: Field; disabled: boolean; update: (choices: Field["choices"]) => void}) {
  const t = useMessages(typesMessages);
  const saved = formatChoices(field.choices);
  const [text, setText] = useState(saved);
  // A change from elsewhere (a merge with a newer schema) replaces the text; typing keeps its spacing.
  useEffect(() => {
    const parsed = parseChoices(text);
    if (parsed.problem || formatChoices(parsed.choices) !== saved) setText(saved);
  }, [saved]);
  const problem = parseChoices(text).problem;
  const id = useId();
  return <div className="ps-fg-wide">
    <label htmlFor={id} className="visually-hidden">{t("Choices")}</label>
    <textarea id={id} className="ps-code" rows={Math.min(10, Math.max(3, text.split("\n").length + 1))} value={text} disabled={disabled}
      aria-invalid={problem !== ""} aria-describedby={`${id}-hint`} ref={control => control?.setCustomValidity(problem ? t(problem) : "")}
      onChange={event => {
        setText(event.target.value);
        const parsed = parseChoices(event.target.value);
        if (!parsed.problem) update(parsed.choices.length ? parsed.choices : undefined);
      }}/>
    <small className="ps-muted" id={`${id}-hint`}>{problem ? t(problem) : t("One choice per line: a value, or a value and a label separated by \" : \".")}</small>
  </div>;
}

/** ACF conditional logic: show the field when any group of conditions matches. */
export function ConditionsEditor({field, definitions, disabled, update}: {
  field: Field; definitions: ReadonlyMap<string, Field>; disabled: boolean; update: (conditions: Field["conditions"]) => void;
}) {
  const t = useMessages(typesMessages);
  const controllers = useMemo(() => scopeControllers(field, definitions), [definitions, field]);
  const groups = field.conditions ?? [];
  const enabled = groups.length > 0;
  return <div className="ps-fg-conditions">
    <label className="ps-checkbox"><input type="checkbox" checked={enabled} disabled={disabled || (!enabled && !controllers.length)}
      onChange={event => update(event.target.checked ? [[defaultPredicate(controllers[0])]] : undefined)}/>{t("Show this field only when")}</label>
    {!controllers.length && !enabled && <p className="ps-muted">{t("Add a text, true / false or checkbox field in this row or an enclosing row to use as a condition.")}</p>}
    {enabled && <>
      <ConditionGroupsEditor groups={groups} controllers={controllers} disabled={disabled} update={next => update(next.length ? next : undefined)}/>
      <p className="ps-muted">{t("Hidden fields keep their saved values. A required field is required only while it is shown.")}</p>
    </>}
  </div>;
}

/** The field's editor tab: a label shared by the fields of one tab, and the tab set's placement. */
export function EditorTabEditor({field, disabled, assign}: {
  field: Field; disabled: boolean; assign: (label: string, placement: "top" | "left") => void;
}) {
  const t = useMessages(typesMessages);
  const [label, setLabel] = useState(field.editor_tab?.label ?? "");
  useEffect(() => setLabel(field.editor_tab?.label ?? ""), [field.editor_tab?.label]);
  const placement = field.editor_tab?.placement ?? "top";
  const id = useId();
  return <>
    <span className="ps-fg-labelled">
      <label htmlFor={id}>{t("Editor tab")}</label>
      <input id={id} value={label} maxLength={160} disabled={disabled} aria-describedby={`${id}-hint`}
        onChange={event => setLabel(event.target.value)} onBlur={() => { if (label !== (field.editor_tab?.label ?? "")) assign(label.trim(), placement); }}/>
      <small className="ps-muted" id={`${id}-hint`}>{t("Leave empty to show the field outside tabs. Neighbouring fields with tabs form one tab set.")}</small>
    </span>
    {field.editor_tab && <label>{t("Tab placement")}<select aria-label={t("Tab placement")} value={placement} disabled={disabled}
      onChange={event => assign(field.editor_tab!.label, event.target.value === "left" ? "left" : "top")}>
      <option value="top">{t("Top")}</option><option value="left">{t("Left")}</option>
    </select></label>}
  </>;
}

export function FieldEditRoles({field, disabled, update}: {
  field: Field; disabled: boolean; update: (changes: Partial<Field>) => void;
}) {
  const t = useMessages(schemaMessages);
  const [input, setInput] = useState<string>();
  return <>
    <label>{t("Field edit roles")}
      <input value={input ?? field.edit_roles?.join(", ") ?? ""} disabled={disabled} onBlur={() => setInput(undefined)}
        onChange={event => {
          const value = event.target.value;
          const roles = value.split(",").map(role => role.trim()).filter(Boolean);
          setInput(value);
          update({edit_roles: roles.length ? roles : undefined, hide_when_restricted: roles.length ? field.hide_when_restricted : undefined});
        }}/>
    </label>
    <p className="ps-muted">{t("Enter role IDs separated by commas, such as editor, translator, custom:copy-editor. Leave blank to inherit. Administrators can always edit.")}</p>
    {!!field.edit_roles?.length && <label className="ps-checkbox">
      <input type="checkbox" checked={!!field.hide_when_restricted} disabled={disabled}
        onChange={event => update({hide_when_restricted: event.target.checked || undefined})}/>
      {t("Hide from roles that cannot edit")}
    </label>}
  </>;
}
