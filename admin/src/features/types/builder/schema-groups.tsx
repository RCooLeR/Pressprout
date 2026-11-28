// The "Field groups" box of a content type's builder: every group is one box on the edit screen,
// with ACF's settings (title, position, order, style, label placement) and ACF Extended's
// collapsed state and note. Groups are part of the schema and save with its fields.
import {useState} from "react";
import type {Field, SchemaFieldGroup} from "../../../api";
import {useMessages} from "../../../desk-language";
import {typesMessages} from "../types-messages";
import {addSchemaGroup, fieldsByGroup, groupKeyPattern, maxSchemaGroups, moveSchemaGroup, removeSchemaGroup} from "./schema-groups-model";

export interface SchemaGroupsProps {
  groups: readonly SchemaFieldGroup[];
  fields: readonly Field[];
  /** Keys of groups the saved schema has: their keys are fixed, since layouts remember them. */
  savedKeys: ReadonlySet<string>;
  disabled: boolean;
  onChange: (groups: SchemaFieldGroup[], fields?: Field[]) => void;
}

export const groupElementID = (key: string) => `schema-group-${key}`;

export function SchemaGroups({groups, fields, savedKeys, disabled, onChange}: SchemaGroupsProps) {
  const t = useMessages(typesMessages);
  const [open, setOpen] = useState<string>();
  const counts = fieldsByGroup(fields, groups);
  const patch = (key: string, change: Partial<SchemaFieldGroup>) =>
    onChange(groups.map(group => group.key === key ? {...group, ...change} : group));
  const add = () => {
    const next = addSchemaGroup(groups, t("Field group {number}", {number: Math.max(2, groups.length + 1)}));
    onChange(next);
    setOpen(next[next.length - 1].key);
  };
  return <section className="ps-fg-box ps-fg-groups" aria-labelledby="schema-groups-heading">
    <div className="ps-fg-box-head">
      <h2 id="schema-groups-heading">{t("Field groups")}</h2>
      <span className="ps-muted">{groups.length ? t("{count} boxes", {count: groups.length}) : t("One box")}</span>
    </div>
    <p className="ps-muted ps-fg-groups-help">{t("Each field group is its own box on the edit screen. A top-level field picks its group under Presentation; fields without one go to the first group.")}</p>
    {groups.length === 0 ? <p className="ps-fg-empty">{t("All fields show in one Custom fields box.")}</p> : <ol className="ps-fg-group-list">
      {groups.map((group, index) => {
        const name = group.title || (index === 0 ? t("Custom fields") : group.key);
        const expanded = open === group.key;
        const fixedKey = savedKeys.has(group.key);
        return <li key={index} className={`ps-fg-group${expanded ? " is-open" : ""}`} id={groupElementID(group.key)}>
          <div className="ps-fg-group-row">
            <button type="button" className="ps-fg-toggle" aria-expanded={expanded} onClick={() => setOpen(expanded ? undefined : group.key)}>
              <span className="ps-fg-label">{name}</span>
              <span className="visually-hidden"> · {t(expanded ? "Close group settings" : "Edit group settings")}</span>
            </button>
            <code className="ps-fg-key">{group.key}</code>
            <span className="ps-fg-type">{t(group.position === "side" ? "Side" : group.position === "after_title" ? "High (after title)" : "Normal (after content)")}</span>
            <span className="ps-muted">{counts.get(group.key)?.length === 1 ? t("1 field") : t("{count} fields", {count: counts.get(group.key)?.length ?? 0})}</span>
          </div>
          <div className="ps-fg-settings" hidden={!expanded}>
            <div className="ps-form-row">
              <label>{t("Group title")}<input value={group.title ?? ""} maxLength={160} disabled={disabled} placeholder={index === 0 ? t("Custom fields") : undefined}
                onChange={event => patch(group.key, {title: event.target.value || undefined})}/></label>
              <label>{t("Group key")}<input value={group.key} maxLength={64} disabled={disabled || fixedKey} aria-invalid={!groupKeyPattern.test(group.key)}
                onChange={event => {
                  const key = event.target.value;
                  // A new group's fields follow its key.
                  onChange(groups.map(other => other.key === group.key ? {...other, key} : other),
                    fields.map(field => field.group === group.key ? {...field, group: key} : field));
                  setOpen(key);
                }}/></label>
            </div>
            {fixedKey && <p className="ps-muted">{t("A saved group keeps its key: readers' box layouts remember it.")}</p>}
            <div className="ps-form-row">
              <label>{t("Position")}<select aria-label={t("Position")} value={group.position ?? "normal"} disabled={disabled}
                onChange={event => patch(group.key, {position: event.target.value as SchemaFieldGroup["position"]})}>
                <option value="after_title">{t("High (after title)")}</option>
                <option value="normal">{t("Normal (after content)")}</option>
                <option value="side">{t("Side")}</option>
              </select></label>
              <label>{t("Order No.")}<input type="number" min={-10000} max={10000} step={1} value={group.order ?? 0} disabled={disabled}
                onChange={event => patch(group.key, {order: Math.trunc(Number(event.target.value)) || undefined})}/></label>
              <label>{t("Style")}<select aria-label={t("Style")} value={group.style ?? "boxed"} disabled={disabled}
                onChange={event => patch(group.key, {style: event.target.value === "seamless" ? "seamless" : undefined})}>
                <option value="boxed">{t("Standard (box)")}</option>
                <option value="seamless">{t("Seamless (no box)")}</option>
              </select></label>
              <label>{t("Label placement")}<select aria-label={t("Label placement")} value={group.label_placement ?? "top"} disabled={disabled}
                onChange={event => patch(group.key, {label_placement: event.target.value === "left" ? "left" : undefined})}>
                <option value="top">{t("Top aligned")}</option>
                <option value="left">{t("Left aligned")}</option>
              </select></label>
            </div>
            <label className="ps-checkbox"><input type="checkbox" checked={!!group.collapsed} disabled={disabled || group.style === "seamless"}
              onChange={event => patch(group.key, {collapsed: event.target.checked || undefined})}/> {t("Start collapsed")}</label>
            <label>{t("Description")}<textarea rows={2} maxLength={1000} value={group.description ?? ""} disabled={disabled}
              onChange={event => patch(group.key, {description: event.target.value || undefined})}/></label>
            <p className="ps-muted">{t("Shown here only, as a note for other administrators.")}</p>
            <div className="ps-actions ps-fg-actions">
              <button type="button" aria-label={t("Move group {name} up", {name})} disabled={disabled || index === 0}
                onClick={() => { const next = moveSchemaGroup(groups, fields, group.key, -1); onChange(next.groups, next.fields); }}>↑</button>
              <button type="button" aria-label={t("Move group {name} down", {name})} disabled={disabled || index === groups.length - 1}
                onClick={() => { const next = moveSchemaGroup(groups, fields, group.key, 1); onChange(next.groups, next.fields); }}>↓</button>
              <button type="button" className="ps-quiet" disabled={disabled} onClick={() => {
                const next = removeSchemaGroup(groups, fields, group.key);
                onChange(next.groups, next.fields);
              }}>{t("Remove group")}</button>
            </div>
            {(counts.get(group.key)?.length ?? 0) > 0 && <p className="ps-muted">{t("Removing a group moves its fields to the first group.")}</p>}
          </div>
        </li>;
      })}
    </ol>}
    <div className="ps-actions ps-fg-foot">
      <button type="button" className="ps-primary-outline" disabled={disabled || groups.length >= maxSchemaGroups} onClick={add}>{t("Add field group")}</button>
    </div>
  </section>;
}

/** The Presentation row that puts a top-level field in a group. */
export function FieldGroupSelect({field, groups, disabled, onChange}: {
  field: Field; groups: readonly SchemaFieldGroup[]; disabled: boolean; onChange: (key: string) => void;
}) {
  const t = useMessages(typesMessages);
  const current = field.group && groups.some(group => group.key === field.group) ? field.group : groups[0]?.key ?? "";
  return <label>{t("Field group")}<select aria-label={t("Field group")} value={current} disabled={disabled} onChange={event => onChange(event.target.value)}>
    {groups.map((group, index) => <option key={group.key} value={group.key}>{group.title || (index === 0 ? t("Custom fields") : group.key)}</option>)}
  </select></label>;
}
