import {useContext, useEffect, useId, useMemo, useState} from "react";
import {parseJSON, writeJSON} from "./api";
import type {Field, FieldPredicate, Session} from "./api";
import {ArticleDeskContext} from "./features/content/article-desk";
import {GalleryAdd, MediaField} from "./media-field";
import {ReferencePicker, referenceID, useReferenceSummaries} from "./reference-picker";
import {newID} from "./blocks";
import {fieldSections, FieldTabs, isFirstInvalidControl} from "./field-tabs";
import {RichHTMLField} from "./rich-html-field";
import {CodeField} from "./code-field";
import {ColorField} from "./color-field";
import {InstantField} from "./instant-field";
import {useDeskLanguage, useMessages} from "./desk-language";
import {fieldCount, fieldMessages, fieldNoun, fillFieldMessage} from "./custom-field-messages";
import {fieldRoot as root, parseFieldValues, protectedValues} from "./field-permissions";
import {InputGroup, SegmentedControl, Switch} from "@rcooler/react-admin";
import {LinkField, RangeField} from "./field-controls";
import {ContainerRows} from "./field-rows";
import type {LayoutOption, RowDraft} from "./field-rows";
import type {FieldValue as Value} from "./field-permissions";
const maxFieldValues = 10000;
const maxOrdinal = (1n << 63n) - 1n;
interface FieldScope {field: string; instance?: string; outer?: FieldScope; public?: boolean;}

function ordinalOf(value: Value): bigint {
  const ordinal = String(value.ordinal ?? 0);
  return /^\d+$/.test(ordinal) ? BigInt(ordinal) : 0n;
}

function compareOrdinals(a: bigint, b: bigint) {
  return a < b ? -1 : a > b ? 1 : 0;
}

function appendPosition(values:Value[], siblings:Value[], rows:Value[], previous = rows.at(-1)) {
  const used = new Set(siblings.map(ordinalOf));
  let slot = previous ? ordinalOf(previous)+1n : 0n;
  while (used.has(slot)) slot++;
  let ordered = values;
  if (slot > maxOrdinal) {
    // Open a slot without changing the order or ordinal of other fields.
    slot = 0n;
    while (used.has(slot)) slot++;
    const slots = [...rows.map(ordinalOf),slot].sort(compareOrdinals);
    slot = slots[slots.length-1];
    const byID = new Map(rows.map((value,index)=>[value.value_id,slots[index]]));
    ordered = values.map(value=>{
      const position = byID.get(value.value_id);
      return position === undefined ? value : {...value,ordinal:parseJSON(String(position)) as number};
    });
  }
  return {ordered, ordinal:parseJSON(String(slot)) as number};
}

function matchesCondition(value: Value | undefined, rule: FieldPredicate) {
  if (rule.operator === "==empty") {
    return !value || value.state === "null" || (value.state === "scalar" && value.text_value === "");
  }
  if (rule.operator === "unchecked") {
    return !value || value.state === "null" || (value.state === "scalar" && value.boolean_value === false);
  }
  if (value?.state !== "scalar") return false;
  let tokens: string[];
  if (typeof value.boolean_value === "boolean") tokens = [value.boolean_value ? "1" : "0"];
  else if (typeof value.text_value === "string") tokens = [value.text_value];
  else if (Array.isArray(value.json_value) && value.json_value.every(token => typeof token === "string")) tokens = value.json_value;
  else return false;
  if (rule.operator === "!=empty") return tokens.some(token => token !== "");
  const contains = tokens.includes(rule.value ?? "");
  return rule.operator === "==" ? contains : !contains;
}

function fieldConditionsMatch(conditions: NonNullable<Field["conditions"]>, scope: FieldScope,
  fields: ReadonlyMap<string,Field>, children: ReadonlyMap<string,Value[]>) {
  return conditions.some(group => group.length > 0 && group.every(rule => {
    const controller = fields.get(rule.field_id);
    if (!controller) return false;
    const wanted = controller.parent_id ?? root;
    let selected: FieldScope | undefined = scope;
    // Read the controller from the actual enclosing row.
    while (selected && selected.field !== wanted) selected = selected.outer;
    if (!selected || (!selected.instance && selected.field !== root)) return false;
    return matchesCondition(children.get(selected.instance ?? root)?.find(value => value.field_id === rule.field_id), rule);
  }));
}

function fieldVisible(field: Field, scope: FieldScope, fields: ReadonlyMap<string,Field>, children: ReadonlyMap<string,Value[]>) {
  return !field.conditions?.length || fieldConditionsMatch(field.conditions,scope,fields,children);
}

function groupValues(values: Value[]) {
  const grouped = new Map<string,Value[]>();
  for (const value of values) {
    const parent = value.parent_value_id ?? root;
    const siblings = grouped.get(parent) ?? [];
    siblings.push(value);
    grouped.set(parent,siblings);
  }
  for (const rows of grouped.values()) rows.sort((a,b) => compareOrdinals(ordinalOf(a),ordinalOf(b)));
  return grouped;
}

export interface FlexibleRowChoice {
  fieldID:string;
  rowID:string;
  fieldLabel:string;
  layoutLabel:string;
  position:number;
}

export function flexibleRowChoices(fields: Field[], values: Value[], restricted: ReadonlySet<string>,
  restrictedStructure: ReadonlySet<string>): FlexibleRowChoice[] {
  const children = groupValues(values);
  const fieldsByID = new Map(fields.map(field => [field.id,field]));
  const protectedIDs = protectedValues(values,restricted);
  const rootScope = {field:root};
  const choices:FlexibleRowChoice[] = [];
  for (const field of fields) {
    const fieldID = referenceID(field.id);
    if (!fieldID || (field.parent_id ?? root) !== root || field.kind !== "container" || !field.one_layout || !field.public ||
        restricted.has(field.id) || restrictedStructure.has(field.id) || !fieldVisible(field,rootScope,fieldsByID,children)) continue;
    const rows = (children.get(root) ?? []).filter(value => value.field_id === field.id);
    rows.forEach((row,index) => {
      const rowID = referenceID(row.row_id ?? "");
      if (!rowID || row.state !== "container" || protectedIDs.has(row.value_id)) return;
      const containers = (children.get(row.value_id) ?? []).filter(value => value.state === "container");
      const layout = containers.length === 1 ? fieldsByID.get(containers[0].field_id) : undefined;
      if (!layout?.public || layout.parent_id !== field.id || layout.kind !== "container" || restricted.has(layout.id) ||
          !fieldVisible(layout,{field:field.id,instance:row.value_id,outer:rootScope},fieldsByID,children)) return;
      choices.push({fieldID,rowID,fieldLabel:field.label || field.key,layoutLabel:layout.label || layout.key,position:index+1});
    });
  }
  return choices;
}
const payloads: Record<string, string> = {
  text: "text_value", integer: "integer_value", decimal: "decimal_value", price: "decimal_value",
  boolean: "boolean_value", date: "date_value", instant: "instant_value", reference: "reference_value", json: "json_value",
};

function startingValue(field: Field, ordinal: number, parent?: string, editorDefault = field.editor_default): Value {
  const v: Value = {field_id: field.id, value_id: newID(), kind: field.kind,
    state: "scalar", ordinal, parent_value_id: parent};
  if (field.kind === "container") return {...v, state: "container", row_id: newID(), layout: field.layout};
  const defaults: Record<string, unknown> = {text: "", integer: 0, decimal: "0", price: "0", boolean: false,
    date: new Date().toISOString().slice(0, 10), instant: new Date().toISOString(), reference: "", json: null};
  // Defaults belong to newly added occurrences, never draft hydration.
  if (field.choice_list) v.json_value = Array.isArray(editorDefault) ? [...editorDefault] : [];
  else if (field.kind === "text" && typeof editorDefault === "string") v.text_value = editorDefault;
  else if (field.kind === "boolean" && typeof editorDefault === "boolean") v.boolean_value = editorDefault;
  else if (!field.choices?.length) v[payloads[field.kind]] = defaults[field.kind];
  if (field.kind === "price") v.currency = "";
  return v;
}

// An integer or JSON literal can be temporarily incomplete while typing.
// Keep its text locally, prevent submission while invalid, and send exact
// numbers through the same lossless codec as the rest of the editor.
function Literal({label, value, integer, locale, disabled, update}: {
  label: string; value: unknown; integer: boolean; locale?: string; disabled: boolean; update: (v: unknown) => void;
}) {
  const t = useMessages(fieldMessages);
  const problem = t(integer ? "Enter a signed 64-bit integer." : "Enter valid JSON.");
  const refreshProblem = (input: HTMLInputElement | HTMLTextAreaElement | null) => {
    if (input?.validity.customError) input.setCustomValidity(problem);
  };
  const saved = writeJSON(value, !integer);
  const [text, setText] = useState(saved);
  useEffect(() => setText(saved), [saved]);
  const change = (input: HTMLInputElement | HTMLTextAreaElement) => {
    setText(input.value);
    try {
      if (integer && (!/^-?(0|[1-9]\d*)$/.test(input.value) || BigInt(input.value) < -(1n << 63n) || BigInt(input.value) >= 1n << 63n)) {
        throw new Error(problem);
      }
      const next = parseJSON(input.value);
      input.setCustomValidity("");
      update(next);
    } catch {
      input.setCustomValidity(problem);
    }
  };
  return <label>{label}{integer
    ? <input ref={refreshProblem} value={text} disabled={disabled} onChange={e => change(e.target)} />
    : <textarea ref={refreshProblem} lang={locale || undefined} dir="ltr" className="ps-code" value={text} disabled={disabled} onChange={e => change(e.target)} />}</label>;
}

/** The limits of a flexible content field and its layouts, read out and kept from saving while broken. */
function LayoutIssues({field, options, populated, minimum}: {
  field: Field; options: readonly LayoutOption[]; populated: number; minimum: number;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(fieldMessages);
  const label = field.label || field.key;
  const issues: string[] = [];
  const messageCounts = (name: string, count: number) => ({label:name, count:fieldCount(locale, count, "row")});
  if (populated < minimum) issues.push(fillFieldMessage(t("{label} needs at least {count}."), messageCounts(label, minimum)));
  if (field.max_rows && populated > field.max_rows) issues.push(fillFieldMessage(t("{label} allows at most {count}."), {...messageCounts(label, field.max_rows),
    count:fieldCount(locale, field.max_rows, "row", true)}));
  for (const option of options) {
    const layout = option.field;
    const layoutLabel = layout.label || layout.key;
    const deficit = (layout.layout_min_rows ?? 0) - option.count;
    if (option.visible && option.editable && (populated > 0 || minimum > 0) && deficit > 0) {
      issues.push(fillFieldMessage(t("Add {count} more {label} {rows} to reach the minimum of {minimum}."), {
        count:String(deficit), quantity:fieldCount(locale, deficit, "row"), label:layoutLabel, rows:fieldNoun(locale, deficit, "row"),
        minimum:String(layout.layout_min_rows),
      }));
    }
    if (layout.layout_max_rows && option.count > layout.layout_max_rows) {
      issues.push(fillFieldMessage(t("{label} allows at most {count}."), {label:layoutLabel,
        count:fieldCount(locale, layout.layout_max_rows, "row", true)}));
    }
  }
  const full = !!field.max_rows && populated === field.max_rows;
  if (!issues.length && !full) return null;
  return <div role="status">
    {/* Keeps a broken limit from saving; the messages explain why. */}
    <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value={issues.length ? "" : "ok"} required onChange={() => undefined}
      ref={control => control?.setCustomValidity(issues[0] ?? "")}/>
    {issues.map(issue => <p className="ps-muted" key={issue}>{issue}</p>)}
    {full && <p className="ps-muted">{fillFieldMessage(t("Remove a row to add another layout. {label} has reached its maximum of {maximum}."),
      {label, maximum:String(field.max_rows)})}</p>}
  </div>;
}

export function FieldsEditor({fields, restricted, restrictedStructure, referenceScope, document, locale, disabled, update, renderRowPreview, focusAnchor, session: givenSession}: {
  fields: Field[]; restricted: ReadonlySet<string>; restrictedStructure: ReadonlySet<string>;
  referenceScope: string; document: string; locale?: string; disabled: boolean; update: (value: string) => void;
  renderRowPreview?: (rowID: string) => React.ReactNode;
  focusAnchor?: string;
  /** Image, file and gallery fields use the media picker with a session; the article desk supplies it. */
  session?: Session;
}) {
  const deskSession = useContext(ArticleDeskContext)?.view.session;
  const session = givenSession ?? deskSession;
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(fieldMessages);
  const [newReferenceOccurrence, setNewReferenceOccurrence] = useState<{scope: string; id: string}>();
  const helpBase = useId();
  const values = useMemo(() => parseFieldValues(document), [document]);
  const protectedIDs = useMemo(() => protectedValues(values ?? [], restricted), [values, restricted]);
  const children = useMemo(() => groupValues(values ?? []),[values]);
  const definitions = useMemo(() => {
    const grouped = new Map<string, Field[]>();
    for (const field of fields) {
      const parent = field.parent_id ?? root;
      const siblings = grouped.get(parent) ?? [];
      siblings.push(field);
      grouped.set(parent,siblings);
    }
    return grouped;
  }, [fields]);
  const fieldsByID = useMemo(() => new Map(fields.map(field => [field.id, field])), [fields]);
  const referenceIDs = useMemo(() => {
    const articles: string[] = [], media: string[] = [];
    for (const value of values ?? []) {
      if (value.state !== "scalar" || typeof value.reference_value !== "string") continue;
      const field = fieldsByID.get(value.field_id);
      if (field?.kind !== "reference" || !field.reference_editor) continue;
      (field.reference_editor === "article" ? articles : media).push(value.reference_value);
    }
    return {articles, media};
  }, [values, fieldsByID]);
  const articleSummaries = useReferenceSummaries("article", referenceScope, referenceIDs.articles);
  const mediaSummaries = useReferenceSummaries("media", referenceScope, referenceIDs.media);
  if (!values || !fields.length) return null;
  const replace = (id: string, patch: Partial<Value>) => update(writeJSON(values.map(v => v.value_id === id ? {...v,...patch} : v),true));
  const remove = (id: string) => {
    const deleted = new Set<string>();
    const pending = [id];
    while (pending.length) {
      const row = pending.pop()!;
      if (deleted.has(row)) continue;
      deleted.add(row);
      for (const child of children.get(row) ?? []) pending.push(child.value_id);
    }
    update(writeJSON(values.filter(v => !deleted.has(v.value_id)),true));
  };
  const scalar = (f: Field, v: Value, disabled: boolean) => {
    const key = payloads[f.kind], change = (next: unknown) => replace(v.value_id,{[key]:next});
    const label = f.label || f.key;
    if (f.kind === "reference" && f.reference_editor) {
      const value = v.state === "scalar" ? String(v.reference_value ?? "") : "";
      const id = referenceID(value);
      const entry = (f.reference_editor === "article" ? articleSummaries : mediaSummaries).lookup(id);
      if (session && f.reference_editor !== "article") {
        return <MediaField key={`${referenceScope}:${f.reference_editor}`} label={label} kind={f.reference_editor} value={id}
          summary={typeof entry === "object" ? entry : undefined} required={!!f.required} disabled={disabled} locale={locale} session={session}
          loading={!!id && entry === undefined} loadFailed={entry === "failed"}
          onChange={next => replace(v.value_id, {state: next ? "scalar" : "null", reference_value: next})}/>;
      }
      return <ReferencePicker key={`${referenceScope}:${f.reference_editor}`} kind={f.reference_editor}
        label={label} value={value} summary={typeof entry === "object" ? entry : undefined}
        disabled={disabled} required={f.required}
        autoOpen={newReferenceOccurrence?.scope === referenceScope && newReferenceOccurrence.id === v.value_id}
        loading={!!id && entry === undefined} loadFailed={entry === "failed"}
        onChange={next => replace(v.value_id, {state: next ? "scalar" : "null", reference_value: next})}/>;
    }
    if (v.state === "null") return <p>{label} · {t("Null")}</p>;
    const choices = f.choices;
    if (f.choice_list && choices?.length && Array.isArray(v[key])) {
      const selected = v[key] as unknown[];
      return <fieldset className="ps-field"><legend>{label}</legend>
        {choices.map(choice => <label className="ps-checkbox" key={choice.value}>
          <input type="checkbox" checked={selected.includes(choice.value)} disabled={disabled}
            onChange={event => change(event.target.checked ? [...selected, choice.value] : selected.filter(value => value !== choice.value))}/>
          {choice.label || choice.value || t("(Empty)")}
        </label>)}
      </fieldset>;
    }
    const presentation = f.presentation ?? {};
    if (!f.choice_list && choices?.length && (presentation.control === "radio" || presentation.control === "button_group")) {
      const selected = choices.findIndex(choice => choice.value === v[key]);
      // Indices distinguish an explicit empty token from an unset value, as in the select.
      const choose = (index: string) => change(choices[Number(index)].value);
      const unset = <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value={selected < 0 ? "" : "ok"} required onChange={() => undefined}
        ref={control => control?.setCustomValidity(selected < 0 ? t("Choose an option") : "")}/>;
      if (presentation.control === "button_group") return <div className="ps-field-choice"><span className="ps-field-label">{label}</span>
        <SegmentedControl label={label} value={selected < 0 ? undefined : String(selected)} disabled={disabled} onChange={choose}
          options={choices.map((choice, index) => ({value: String(index), label: choice.label || choice.value || t("(Empty)")}))}/>{unset}</div>;
      return <fieldset className="ps-field ps-field-radios"><legend>{label}</legend>
        {choices.map((choice, index) => <label className="ps-checkbox" key={choice.value}>
          <input type="radio" name={`${f.id}-${v.value_id}`} checked={selected === index} disabled={disabled} onChange={() => choose(String(index))}/>
          {choice.label || choice.value || t("(Empty)")}
        </label>)}{unset}
      </fieldset>;
    }
    if (!f.choice_list && choices?.length) {
      const selected = choices.findIndex(choice => choice.value === v[key]);
      // DOM indices distinguish an explicit empty token from an unset value.
      return <label>{label}<select value={selected < 0 ? "" : String(selected)} disabled={disabled} required
        onChange={event => change(choices[Number(event.target.value)].value)}>
        <option value="" disabled>{v[key] === undefined ? t("Choose an option") : fillFieldMessage(t("Stored value: {value}"), {value:String(v[key])})}</option>
        {choices.map((choice, index) => <option key={choice.value} value={index}>{choice.label || choice.value || t("(Empty)")}</option>)}
      </select></label>;
    }
    if ((f.kind === "integer" || f.kind === "decimal") && presentation.control === "range") return <RangeField label={label} presentation={presentation}
      value={f.kind === "integer" ? String(v.integer_value ?? presentation.range_min ?? "0") : String(v.decimal_value ?? presentation.range_min ?? "0")} disabled={disabled}
      update={next => f.kind === "integer" ? change(parseJSON(next)) : change(next)}/>;
    if (f.kind === "json" && presentation.format === "link") return <LinkField label={label} value={v.json_value} disabled={disabled} required={!!f.required} update={change}/>;
    if (f.kind === "json" || f.kind === "integer") return <Literal label={label} value={v[key]} integer={f.kind==="integer"} locale={locale} disabled={disabled} update={change}/>;
    if (f.kind === "text" && f.text_editor === "color") return <ColorField label={label} value={String(v.text_value ?? "")}
      required={!!f.required} disabled={disabled} update={change}/>;
    if (f.kind === "text" && f.text_editor === "html_source") return <RichHTMLField key={referenceScope}
      label={label} source={String(v[key] ?? "")} locale={locale} disabled={disabled} onChange={change} />;
    if (f.kind === "text" && f.text_editor === "code") return <label>{label}
      <CodeField label={label} value={String(v[key] ?? "")} locale={locale} disabled={disabled} onChange={change}/></label>;
    if (f.kind === "text" && f.text_editor) return <label>{label}
      <textarea lang={locale || undefined} dir={f.text_editor === "textarea" ? "auto" : "ltr"} className={f.text_editor==="textarea" ? undefined : "ps-code"} rows={5} disabled={disabled}
        value={String(v[key] ?? "")} onChange={event=>change(event.target.value)}/></label>;
    // The field's label sits above the switch, as above every other control; the switch reads its state.
    if (f.kind === "boolean" && presentation.control === "switch") return <div className="ps-field-choice">
      <span className="ps-field-label" aria-hidden="true">{label}</span>
      <Switch checked={v[key] === true} disabled={disabled} aria-label={label}
        onText={presentation.on_text || t("Yes")} offText={presentation.off_text || t("No")} onChange={checked => change(checked)}/>
    </div>;
    if (f.kind === "boolean") return <label className="ps-checkbox"><input type="checkbox" checked={v[key]===true} onChange={e=>change(e.target.checked)} disabled={disabled}/>{label}</label>;
    if (f.kind === "instant") return <InstantField label={label} value={String(v[key] ?? "")} disabled={disabled} onChange={change}/>;
    const format = presentation.format;
    const input = <input dir={f.kind === "text" && !format ? "auto" : undefined} lang={f.kind === "text" && !format ? locale || undefined : undefined}
      type={f.kind==="date" ? "date" : format === "email" ? "email" : format === "time" ? "time" : format === "url" ? "url" : "text"}
      value={String(v[key]??"")} disabled={disabled} placeholder={presentation.placeholder} required={f.kind!=="text" || (!!format && !!f.required)}
      onChange={e=>change(e.target.value)} />;
    return <><label>{label}{presentation.prepend || presentation.append
      ? <InputGroup prepend={presentation.prepend} append={presentation.append}>{input}</InputGroup> : input}</label>
      {f.kind==="price" && <label>{t("Currency")}<input value={String(v.currency??"")} pattern="[A-Z]{3}" maxLength={3} required disabled={disabled}
        onChange={e=>replace(v.value_id,{currency:e.target.value.toUpperCase()})}/></label>}</>;
  };
  const visible = (field: Field, scope: FieldScope) => fieldVisible(field,scope,fieldsByID,children);
  /** A row's value and everything below it. */
  const subtree = (id: string, into = new Set<string>()) => {
    const pending = [id];
    while (pending.length) {
      const next = pending.pop()!;
      if (into.has(next)) continue;
      into.add(next);
      for (const child of children.get(next) ?? []) pending.push(child.value_id);
    }
    return into;
  };
  /** A copy of a row and its values under new identities; the copy takes the given place. */
  const copyRow = (rootID: string, ordinal: number): Value[] => {
    const copies: Value[] = [];
    const visit = (value: Value, parent: string | undefined, top: boolean) => {
      const id = newID();
      copies.push({...value, value_id: id, parent_value_id: parent, ...(value.row_id ? {row_id: newID()} : {}), ...(top ? {ordinal} : {})});
      for (const child of children.get(value.value_id) ?? []) visit(child, id, false);
    };
    const root = (values ?? []).find(value => value.value_id === rootID);
    if (root) visit(root, root.parent_value_id, true);
    return copies;
  };
  /**
   * Applies the rows of one repeater or flexible field in their new order: kept rows trade their
   * places, removed rows leave with their values, and new rows (copies, modules, empty rows) take
   * places after every sibling. Other fields of the same parent keep their places.
   */
  const applyRows = (f: Field, scope: FieldScope, siblings: Value[], current: Value[], next: RowDraft[]) => {
    if (!values) return;
    const currentIDs = new Set(current.map(row => row.value_id));
    const kept = new Set(next.filter(row => currentIDs.has(row.value_id)).map(row => row.value_id));
    const deleted = new Set<string>();
    for (const row of current) if (!kept.has(row.value_id)) subtree(row.value_id, deleted);
    const remaining = values.filter(value => !deleted.has(value.value_id));
    let top = -1n;
    for (const sibling of siblings) if (!deleted.has(sibling.value_id) && ordinalOf(sibling) > top) top = ordinalOf(sibling);
    const slots = current.filter(row => kept.has(row.value_id)).map(ordinalOf);
    for (let index = slots.length; index < next.length; index++) slots.push(++top);
    if (top > maxOrdinal) return;
    slots.sort(compareOrdinals);
    const matched = f.conditional_defaults?.find(rule => fieldConditionsMatch(rule.when, scope, fieldsByID, children));
    const places = new Map<string, number>();
    const created: Value[] = [];
    next.forEach((row, index) => {
      const ordinal = parseJSON(String(slots[index])) as number;
      if (currentIDs.has(row.value_id)) places.set(row.value_id, ordinal);
      else if (row.copyOf) created.push(...copyRow(row.copyOf, ordinal));
      else {
        const start = startingValue(f, ordinal, scope.instance, matched?.value ?? f.editor_default);
        created.push(start);
        const layout = row.layoutID ? fieldsByID.get(row.layoutID) : undefined;
        // A flexible row is always born with its chosen layout.
        if (layout) created.push(startingValue(layout, 0, start.value_id));
      }
    });
    if (remaining.length + created.length > maxFieldValues) return;
    update(writeJSON([...remaining.map(value => places.has(value.value_id) ? {...value, ordinal: places.get(value.value_id)} : value), ...created], true));
  };
  /** The text a closed row shows: its summary sub-field, chosen per repeater or layout. */
  const rowSummary = (f: Field, row: Value, layout?: Field) => {
    const titleID = (layout ?? f).presentation?.row_title;
    if (!titleID) return undefined;
    const holder = layout ? children.get(row.value_id)?.find(value => value.field_id === layout.id)?.value_id : row.value_id;
    const value = holder ? children.get(holder)?.find(entry => entry.field_id === titleID) : undefined;
    if (value?.state !== "scalar") return undefined;
    const raw = typeof value.text_value === "string" ? value.text_value.replace(/<[^>]*>/g, " ")
      : value.decimal_value !== undefined ? String(value.decimal_value) : value.integer_value !== undefined ? String(value.integer_value) : undefined;
    return raw?.replace(/\s+/g, " ").trim().slice(0, 120) || undefined;
  };
  const referenceList = (field: Field, rows: Value[], siblings: Value[], scope: FieldScope, disabled: boolean) => {
    const label = field.label || field.key;
    const kind = field.reference_editor === "image" ? "image" : "article";
    const summaries = kind === "image" ? mediaSummaries : articleSummaries;
    const addLabel = fillFieldMessage(t(kind === "image" ? "Add image to {label}" : "Add article to {label}"), {label});
    const selected = rows.filter(row => row.state === "scalar");
    const targets = selected.map(row => referenceID(String(row.reference_value ?? "")));
    const selectedIDs = new Set(targets);
    const empty = rows.find(row => row.state === "null");
    const minimum = Math.max(field.min_rows ?? 0, field.required ? 1 : 0);
    const needsSelections = selected.length < minimum;
    const atMaximum = !!field.max_rows && selected.length >= field.max_rows;
    const canAdd = !atMaximum && (values.length < maxFieldValues || !!empty);
    const missingMessage = fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, minimum, kind)});
    const create = (target?: string) => {
      const {ordered,ordinal} = appendPosition(values,siblings,rows);
      const row = startingValue(field,ordinal,scope.instance);
      update(writeJSON([...ordered, {...row, state: target ? "scalar" : "null",
        reference_value: target}], true));
    };
    const append = (id?: string) => {
      const target = referenceID(id ?? "");
      if (!target || selectedIDs.has(target) || !canAdd) return;
      if (empty) {
        replace(empty.value_id, {state: "scalar", reference_value: target});
      } else {
        create(target);
      }
    };
    // Several picks in one update: the explicit clear, if any, takes the first.
    const appendAll = (ids: string[]) => {
      const targets = [...new Set(ids.map(referenceID).filter(target => target && !selectedIDs.has(target)))];
      if (!targets.length || !canAdd) return;
      let next = values;
      let rest = targets;
      if (empty) {
        next = values.map(value => value.value_id === empty.value_id ? {...value, state: "scalar", reference_value: targets[0]} : value);
        rest = targets.slice(1);
      }
      let current = rows.map(row => next.find(value => value.value_id === row.value_id) ?? row);
      for (const target of rest) {
        const {ordered, ordinal} = appendPosition(next, siblings, current);
        const row: Value = {...startingValue(field, ordinal, scope.instance), state: "scalar", reference_value: target};
        next = [...ordered, row];
        current = [...current, row];
      }
      update(writeJSON(next, true));
    };
    const clear = () => {
      const row = selected[0];
      if (!row) {create(); return;}
      const removed = new Set(rows.map(value => value.value_id));
      update(writeJSON([...values.filter(value => !removed.has(value.value_id)),
        {...row, state: "null", reference_value: undefined}], true));
    };
    const helpID = field.instructions ? `${helpBase}-${field.id}-${scope.instance ?? "root"}` : undefined;
    return <fieldset key={field.id} className="ps-field" aria-describedby={helpID}>
      <legend>{label}</legend>
      {restricted.has(field.id) && <p className="ps-muted">{t("Read-only for your role.")}</p>}
      {empty && <p>{label} · {t("Explicitly cleared")}</p>}
      {selected.length > 0 && <ol>
        {selected.map((row, index) => {
          const id = targets[index];
          const entry = summaries.lookup(id);
          const itemLabel = fillFieldMessage(t(kind === "image" ? "{label} image {number}" : "{label} article {number}"),
            {label, number:String(index + 1)});
          const move = (offset: number) => {
            const other = selected[index + offset];
            update(writeJSON(values.map(value => value.value_id === row.value_id ? {...value, ordinal: other.ordinal ?? 0}
              : value.value_id === other.value_id ? {...value, ordinal: row.ordinal ?? 0} : value), true));
          };
          return <li key={row.value_id}>
            {session && kind === "image" ? <MediaField key={referenceScope} label={itemLabel} kind="image" value={id} required disabled={disabled}
              summary={typeof entry === "object" ? entry : undefined} loading={!!id && entry === undefined} loadFailed={entry === "failed"}
              locale={locale} session={session} disabledIDs={new Set([...selectedIDs].filter(other => other !== id))}
              onChange={next => {
                const target = referenceID(next ?? "");
                if (target && (target === id || !selectedIDs.has(target))) replace(row.value_id, {reference_value: target});
              }}/> : <ReferencePicker key={referenceScope} kind={kind} label={itemLabel} value={String(row.reference_value ?? "")}
              summary={typeof entry === "object" ? entry : undefined} disabled={disabled} required autoOpen={false}
              loading={!!id && entry === undefined} loadFailed={entry === "failed"} selectedIDs={selectedIDs}
              onChange={next => {
                const target = referenceID(next ?? "");
                if (target && (target === id || !selectedIDs.has(target))) replace(row.value_id, {reference_value: target});
              }}/>}
            {!disabled && <div className="ps-actions">
              <button type="button" aria-label={fillFieldMessage(t("Move {item} up"), {item:itemLabel})} disabled={index === 0} onClick={() => move(-1)}>{t("Move up")}</button>
              <button type="button" aria-label={fillFieldMessage(t("Move {item} down"), {item:itemLabel})} disabled={index === selected.length - 1} onClick={() => move(1)}>{t("Move down")}</button>
              <button type="button" aria-label={fillFieldMessage(t("Remove {item}"), {item:itemLabel})} disabled={selected.length <= minimum}
                onClick={() => remove(row.value_id)}>{t("Remove")}</button>
            </div>}
          </li>;
        })}
      </ol>}
      {!disabled && <>
        {needsSelections && <p className="ps-muted">{missingMessage}</p>}
        {atMaximum && <p className="ps-muted">{fillFieldMessage(t("{label} allows at most {count}."), {label, count:fieldCount(deskLocale, field.max_rows ?? 0, kind)})}</p>}
        {canAdd && (session && kind === "image" ? <>
          <GalleryAdd label={label} selected={selectedIDs} locale={locale} session={session} onAdd={appendAll}
            room={Math.min(field.max_rows ? field.max_rows - selected.length : Infinity, maxFieldValues - values.length + (empty ? 1 : 0))}/>
          {/* Keeps a gallery below its minimum from saving; the add button explains why. */}
          <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value={needsSelections ? "" : "ok"} required onChange={() => undefined}
            ref={control => control?.setCustomValidity(needsSelections ? missingMessage : "")}/>
        </> : <ReferencePicker key={referenceScope} kind={kind} label={addLabel} value=""
          disabled={false} required={needsSelections} autoOpen={false} loading={false} loadFailed={false}
          chooseLabel={addLabel} missingMessage={missingMessage} selectedIDs={selectedIDs} onChange={append}/>)}
        {!minimum && (empty
          ? <button type="button" onClick={() => remove(empty.value_id)}>{fillFieldMessage(t("Remove {label} clear"), {label})}</button>
          : <button type="button" disabled={!rows.length && values.length >= maxFieldValues} onClick={clear}>{fillFieldMessage(t("Clear {label}"), {label})}</button>)}
      </>}
      {helpID && <p className="ps-field-instructions" id={helpID}>{field.instructions}</p>}
    </fieldset>;
  };
  const renderField = (f: Field, scope: FieldScope, selectedLayoutOnly: boolean): React.ReactNode => {
    const siblings = children.get(scope.instance ?? root) ?? [];
    // Hiding controls never removes values from the draft document.
    if (!visible(f, scope)) return null;
    const label = f.label || f.key;
    const publicField = scope.public !== false && !!f.public;
    const rows = siblings.filter(v=>v.field_id===f.id);
    const readOnly = restricted.has(f.id);
    const fieldDisabled = disabled || readOnly;
    // A message shows text to editors and holds no value.
    if (f.presentation?.control === "message") return <div className="ps-custom-field ps-field-message" key={f.id}>
      {f.label && <strong>{label}</strong>}<p>{f.presentation.message}</p>
    </div>;
    if (selectedLayoutOnly && rows.length === 0) return null;
    if (f.reference_list) return referenceList(f, rows, siblings, scope, fieldDisabled);
    const populated = rows.filter(v => v.state === "container").length;
    const minimum = Math.max(f.min_rows ?? 0, f.required ? 1 : 0);
    const canAdd = !rows.length || (f.kind === "container" && rows[0]?.state !== "null" && (!f.max_rows || populated < f.max_rows));
    const layoutCounts = new Map<string, number>();
    const rowLayouts = new Map<string, Field>();
    if (f.one_layout) {
      for (const row of rows) {
        const layout = children.get(row.value_id)?.find(value => value.state === "container");
        const definition = layout && fieldsByID.get(layout.field_id);
        if (!definition || row.state !== "container") continue;
        rowLayouts.set(row.value_id, definition);
        layoutCounts.set(definition.id, (layoutCounts.get(definition.id) ?? 0) + 1);
      }
    }
    const layoutOptions = f.one_layout ? (definitions.get(f.id) ?? []).map(option => ({
      field: option, count: layoutCounts.get(option.id) ?? 0, visible: visible(option, {field:f.id, outer:scope}),
      editable: !restricted.has(option.id),
    })) : [];
    const add = (layout?: Field) => {
      const matched = f.conditional_defaults?.find(rule=>fieldConditionsMatch(rule.when,scope,fieldsByID,children));
      const movable = restrictedStructure.has(f.id) || rows.some(value=>protectedIDs.has(value.value_id)) ? [] : rows;
      const {ordered,ordinal} = appendPosition(values,siblings,movable,siblings.at(-1));
      const row = startingValue(f,ordinal,scope.instance,matched?.value ?? f.editor_default);
      if (f.kind === "reference" && f.reference_editor) {
        row.state = "null";
        delete row.reference_value;
        setNewReferenceOccurrence({scope: referenceScope, id: row.value_id});
      }
      // A flexible row is always born with its chosen layout. Moving the
      // row later carries the layout subtree and all of its stable IDs.
      const created = layout ? [row,startingValue(layout,0,row.value_id)] : [row];
      update(writeJSON([...ordered,...created],true));
    };
    const addLabel = fillFieldMessage(t(f.kind === "container" ? "Add {label} row" : "Add {label}"), {label});
    // Instructions (ACF's help text) show under the field and describe the field's group of controls.
    const helpID = f.instructions ? `${helpBase}-${f.id}-${scope.instance ?? "root"}` : undefined;
    // Repeaters and flexible content: numbered rows that sort, copy, open and close.
    if (f.kind === "container" && (f.one_layout || f.layout === "repeater") && !selectedLayoutOnly && rows.every(v => v.state === "container")) {
      const rowContent = (v: Value) => {
        const chosen = rowLayouts.get(v.value_id);
        const hideChoice = chosen && !visible(chosen, {field: f.id, instance: v.value_id, outer: scope});
        return <div className={`ps-row-body${f.one_layout ? " is-module" : ""}${chosen?.presentation?.row_layout === "row" || f.presentation?.row_layout === "row" ? " is-labels-left" : ""}`}>
          {renderFields({field:f.id, instance:v.value_id, outer:scope, public:publicField}, f.one_layout)}
          {hideChoice && <p className="ps-muted">{fillFieldMessage(t("{label} layout is hidden by field conditions."), {label:chosen.label || chosen.key})}</p>}
          {publicField && chosen?.public && v.row_id && renderRowPreview?.(v.row_id)}
        </div>;
      };
      return <div className="ps-custom-field" key={f.id} role="group" aria-label={label} {...(helpID ? {"aria-describedby": helpID} : {})}>
        <span className="ps-rows-label">{label}</span>
        {readOnly && <p className="ps-muted">{t("{label} is read-only for your role.", {label})}</p>}
        <ContainerRows field={f} rows={rows} disabled={fieldDisabled} minimum={f.one_layout ? 0 : minimum}
          layouts={f.one_layout ? layoutOptions : undefined} layoutOf={row => rowLayouts.get(row.value_id)}
          summary={row => rowSummary(f, row, rowLayouts.get(row.value_id))} renderRow={rowContent}
          rowAnchor={row => focusAnchor && scope.field === root && f.one_layout && row.row_id
            ? `${focusAnchor}-${f.id.toLowerCase()}-${row.row_id.toLowerCase()}` : undefined}
          locked={row => protectedIDs.has(row.value_id) || restrictedStructure.has(f.id)}
          apply={next => applyRows(f, scope, siblings, rows, next)}
          newRow={() => startingValue(f, 0, scope.instance)}/>
        {f.one_layout ? <LayoutIssues field={f} options={layoutOptions} populated={populated} minimum={minimum}/>
          : !fieldDisabled && minimum > populated && <p className="ps-muted">
            {fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, minimum, "row", true)})}</p>}
        {helpID && <p className="ps-field-instructions" id={helpID}>{f.instructions}</p>}
      </div>;
    }
    return <div className="ps-custom-field" key={f.id} {...(helpID ? {role: "group", "aria-label": label, "aria-describedby": helpID} : {})}>
      {readOnly && <p className="ps-muted">{t("{label} is read-only for your role.", {label})}</p>}
      {rows.map((v,index) => {
        const chosen = rowLayouts.get(v.value_id);
        const hideChoice = chosen && !visible(chosen, {field: f.id, instance: v.value_id, outer: scope});
        const cannotRemove = protectedIDs.has(v.value_id) || restrictedStructure.has(f.id);
        const move = (offset: number) => {
          const other = rows[index+offset];
          // Swap only the order. Child links and both persistent row IDs stay intact.
          update(writeJSON(values.map(x => x.value_id===v.value_id ? {...x,ordinal:other.ordinal??0}
            : x.value_id===other.value_id ? {...x,ordinal:v.ordinal??0} : x),true));
        };
        const focusID = focusAnchor && scope.field === root && f.one_layout && v.row_id
          ? `${focusAnchor}-${f.id.toLowerCase()}-${v.row_id.toLowerCase()}` : undefined;
        return <fieldset key={v.value_id} className="ps-field" id={focusID} tabIndex={focusID ? -1 : undefined}>
          {v.state==="container" ? <><legend>{selectedLayoutOnly ? label : fillFieldMessage(t("{label} · Row {number}"), {label, number:String(index + 1)})}</legend>{renderFields({field:f.id, instance:v.value_id, outer:scope, public:publicField}, f.one_layout)}</>
            : <>{f.kind === "text" && f.text_editor === "html_source" && <legend>{label}</legend>}{scalar(f, v, fieldDisabled)}</>}
          {hideChoice && <p className="ps-muted">{fillFieldMessage(t("{label} layout is hidden by field conditions."), {label:chosen.label || chosen.key})}</p>}
          {publicField && chosen?.public && v.row_id && renderRowPreview?.(v.row_id)}
          {!fieldDisabled && !selectedLayoutOnly && <div className="ps-actions">
            {v.state==="container" && <><button type="button" disabled={index===0} onClick={()=>move(-1)}>{t("Move row up")}</button>
              <button type="button" disabled={index===rows.length-1} onClick={()=>move(1)}>{t("Move row down")}</button></>}
            {(f.kind === "container" ? f.one_layout || v.state === "null" || populated > minimum : !f.required) &&
              <button type="button" disabled={cannotRemove} onClick={()=>remove(v.value_id)}>{t(f.kind === "container" ? "Remove row" : "Remove value")}</button>}
          </div>}
          {!fieldDisabled && !selectedLayoutOnly && cannotRemove &&
            <p className="ps-muted">{t("Your role cannot remove this row because it may contain restricted fields.")}</p>}
        </fieldset>;
      })}
      {!fieldDisabled && !selectedLayoutOnly && !f.one_layout && (f.min_rows ?? 0) > populated &&
        <p className="ps-muted">{fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, f.min_rows ?? 0, "row", true)})}</p>}
      {!fieldDisabled && !selectedLayoutOnly && (f.one_layout
        ? <LayoutIssues field={f} options={layoutOptions} populated={populated} minimum={minimum}/>
        : canAdd && <button type="button" onClick={()=>add()}>{f.required && rows.length === 0 ? fillFieldMessage(t("{action} (required)"), {action:addLabel}) : addLabel}</button>)}
      {helpID && <p className="ps-field-instructions" id={helpID}>{f.instructions}</p>}
    </div>;
  };
  // A field narrower than the row shares it with its neighbours (ACF's wrapper width).
  const cell = (field: Field, node: React.ReactNode) => {
    const width = field.presentation?.width;
    return node && width && width < 100
      ? <div className="ps-cf-cell" key={field.id} style={{"--ps-cf-width": `${width}%`} as React.CSSProperties}>{node}</div> : node;
  };
  const renderFields = (scope: FieldScope, selectedLayoutOnly = false): React.ReactNode =>
    <div className="ps-cf-flow">{fieldSections(definitions.get(scope.field) ?? []).map(section => {
      if ("field" in section) return cell(section.field, renderField(section.field, scope, selectedLayoutOnly));
      return <FieldTabs key={section.tabs[0].fields[0].id} tabs={section.tabs.map(tab => ({
        ...tab, content: tab.fields.map(field => cell(field, renderField(field, scope, selectedLayoutOnly))),
      }))}/>;
    })}</div>;
  return <section lang={deskLocale} aria-label={t("Custom fields")} onInvalid={event => {
    const control = event.target;
    if (!isFirstInvalidControl(control) || !control.closest('[role="tabpanel"][hidden]')) return;
    // Each enclosing tab handles selection before the section reports the error.
    event.preventDefault();
    requestAnimationFrame(() => {
      if (!control.isConnected || control.closest('[role="tabpanel"][hidden]')) return;
      control.focus();
      control.reportValidity();
    });
  }}><h3 id={focusAnchor} tabIndex={focusAnchor ? -1 : undefined}>{t("Custom fields")}</h3>
    {articleSummaries.failed && <button type="button" onClick={articleSummaries.retry}>{t("Retry article details")}</button>}
    {mediaSummaries.failed && <button type="button" onClick={mediaSummaries.retry}>{t("Retry media details")}</button>}
    {renderFields({field:root})}</section>;
}
