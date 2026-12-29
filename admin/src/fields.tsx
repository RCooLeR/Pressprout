import {useContext, useEffect, useId, useMemo, useRef, useState} from "react";
import type {ReactNode} from "react";
import {PresenceFieldset} from "./features/editor/presence/presence-ui";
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
import {articleMessages} from "./article-messages";
import {fieldCount, fieldMessages, fieldNoun, fillFieldMessage} from "./custom-field-messages";
import {fieldRoot as root, parseFieldValues} from "./field-values";
import {InputGroup, SegmentedControl, Switch} from "@rcooler/react-admin";
import {LinkField, RangeField} from "./field-controls";
import {ContainerRows} from "./field-rows";
import type {LayoutOption, RowDraft} from "./field-rows";
import type {FieldValue as Value} from "./field-values";
import {ClearButton, FieldHead, inlineRows, isTileField, summaryText} from "./features/editor/fields/field-parts";
import {designTarget} from "./features/editor/fields/design-model";
import type {DesignControl} from "./features/editor/fields/design-model";
import {DesignPanel} from "./features/editor/fields/design-panel";
import {DesignPopover} from "./features/editor/fields/design-popover";
import {DesignTabs} from "./features/editor/fields/design-tabs";
const maxFieldValues = 10000;
const maxOrdinal = (1n << 63n) - 1n;
/**
 * Where fields are drawn: under the root, or inside one row of a container. A row that does not
 * exist yet, such as an empty group, is pending: its first edited field creates it.
 */
interface FieldScope {field: string; instance?: string; outer?: FieldScope; public?: boolean; pending?: Value;}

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
  return !field.retired && !field.presentation?.hidden && (!field.conditions?.length || fieldConditionsMatch(field.conditions,scope,fields,children));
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

function groupFields(fields: readonly Field[]) {
  const grouped = new Map<string, Field[]>();
  for (const field of fields) {
    const parent = field.parent_id ?? root;
    const siblings = grouped.get(parent) ?? [];
    siblings.push(field);
    grouped.set(parent,siblings);
  }
  return grouped;
}

export interface FlexibleRowChoice {
  fieldID:string;
  rowID:string;
  fieldLabel:string;
  layoutLabel:string;
  position:number;
}

export function flexibleRowChoices(fields: Field[], values: Value[]): FlexibleRowChoice[] {
  const children = groupValues(values);
  const fieldsByID = new Map(fields.map(field => [field.id,field]));
  const rootScope = {field:root};
  const choices:FlexibleRowChoice[] = [];
  for (const field of fields) {
    const fieldID = referenceID(field.id);
    const fieldPublic = (field?: Field) => !!field && (field.visibility ? field.visibility !== "private" : !!field.public);
    if (!fieldID || (field.parent_id ?? root) !== root || field.kind !== "container" || !field.one_layout || !fieldPublic(field) ||
        !fieldVisible(field,rootScope,fieldsByID,children)) continue;
    const rows = (children.get(root) ?? []).filter(value => value.field_id === field.id);
    rows.forEach((row,index) => {
      const rowID = referenceID(row.row_id ?? "");
      if (!rowID || row.state !== "container") return;
      const containers = (children.get(row.value_id) ?? []).filter(value => value.state === "container");
      const layout = containers.length === 1 ? fieldsByID.get(containers[0].field_id) : undefined;
      if (!layout?.public || layout.parent_id !== field.id || layout.kind !== "container" ||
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

/** What an empty field's control shows before the field has a value: nothing chosen, nothing typed. */
function emptyValue(field: Field, id: string, parent?: string): Value {
  const v: Value = {field_id: field.id, value_id: id, kind: field.kind, state: "scalar", parent_value_id: parent};
  if (field.kind === "reference") return {...v, state: "null"};
  if (field.choice_list) return {...v, json_value: []};
  if (field.choices?.length) return v;
  const empty: Record<string, unknown> = {text: "", integer: "", decimal: "", price: "", boolean: false, date: "", instant: "", json: null};
  return {...v, [payloads[field.kind]]: empty[field.kind], ...(field.kind === "price" ? {currency: ""} : {})};
}

/**
 * Whether a field's value says nothing, so an optional field drops it and has no value again: empty
 * text, an unchecked box, no choice, no selection. A chosen option is never empty, even the empty one.
 */
function saysNothing(field: Field, value: Value) {
  if (value.state === "null") return true;
  const payload = value[payloads[field.kind]];
  if (field.choices?.length && !field.choice_list) return payload === undefined;
  if (field.kind === "boolean") return payload !== true;
  if (Array.isArray(payload)) return payload.length === 0;
  return payload === undefined || payload === null || payload === "";
}

/**
 * The values a new occurrence (article, row or module) starts with: each direct sub-field with a
 * plain editor default gets it, and a required yes/no field starts as "no". A field with
 * conditional defaults stays empty: its default depends on other fields, so it applies when the
 * editor asks for it, after filling those in.
 */
function defaultChildren(definitions: ReadonlyMap<string, Field[]>, parent: string, instance?: string): Value[] {
  const created: Value[] = [];
  for (const child of definitions.get(parent) ?? []) {
    if (child.kind === "container" || child.reference_list || child.kind === "reference" || child.presentation?.control === "message" ||
        child.conditional_defaults?.length) continue;
    if (child.editor_default === undefined && !(child.required && child.kind === "boolean")) continue;
    created.push(startingValue(child, created.length, instance));
  }
  return created;
}

/** The root values a new article starts with, from the editor defaults of its fields. */
export function initialFieldValues(fields: readonly Field[]): Value[] {
  return defaultChildren(groupFields(fields), root);
}

// An integer or JSON literal can be temporarily incomplete while typing.
// Keep its text locally, prevent submission while invalid, and send exact
// numbers through the same lossless codec as the rest of the editor.
function Literal({id, value, integer, optional, minValue, maxValue, locale, disabled, update}: {
  id: string; value: unknown; integer: boolean; optional: boolean; minValue?: string; maxValue?: string; locale?: string; disabled: boolean; update: (v: unknown) => void;
}) {
  const t = useMessages(fieldMessages);
  const problem = t(integer ? "Enter a signed 64-bit integer." : "Enter valid JSON.");
  const refreshProblem = (input: HTMLInputElement | HTMLTextAreaElement | null) => {
    if (input?.validity.customError && !input.validationMessage) input.setCustomValidity(problem);
  };
  const saved = value === "" ? "" : writeJSON(value, !integer);
  const [text, setText] = useState(saved);
  useEffect(() => setText(saved), [saved]);
  const change = (input: HTMLInputElement | HTMLTextAreaElement) => {
    setText(input.value);
    if (optional && input.value.trim() === "") { input.setCustomValidity(""); update(""); return; }
    try {
      if (integer) {
        if (!/^-?(0|[1-9]\d*)$/.test(input.value) || BigInt(input.value) < -(1n << 63n) || BigInt(input.value) >= 1n << 63n) {
          throw new Error(problem);
        }
        const n = BigInt(input.value);
        if (minValue && /^-?(0|[1-9]\d*)$/.test(minValue) && n < BigInt(minValue)) {
          input.setCustomValidity(fillFieldMessage(t("Value must be at least {min}."), {min: minValue}));
          return;
        }
        if (maxValue && /^-?(0|[1-9]\d*)$/.test(maxValue) && n > BigInt(maxValue)) {
          input.setCustomValidity(fillFieldMessage(t("Value must be at most {max}."), {max: maxValue}));
          return;
        }
      }
      const next = parseJSON(input.value);
      input.setCustomValidity("");
      update(next);
    } catch {
      input.setCustomValidity(problem);
    }
  };
  return integer
    ? <input id={id} ref={refreshProblem} inputMode="numeric" min={minValue} max={maxValue} value={text} disabled={disabled} required={!optional} onChange={e => change(e.target)} />
    : <textarea id={id} ref={refreshProblem} lang={locale || undefined} dir="ltr" className="ps-code" value={text} disabled={disabled} required={!optional} onChange={e => change(e.target)} />;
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
    if (option.visible && (populated > 0 || minimum > 0) && deficit > 0) {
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

/** A hidden control that keeps a form from saving while something is missing, and says what. */
function Missing({message}: {message: string}) {
  return <input className="visually-hidden" tabIndex={-1} aria-hidden="true" value="" required onChange={() => undefined}
    ref={control => control?.setCustomValidity(message)}/>;
}

export function FieldsEditor({fields, referenceScope, document, locale, disabled, update, renderRowPreview, focusAnchor, rowDesign, boxTitle, hiddenRichFields, session: givenSession}: {
  fields: Field[];
  /** The title of the box around these fields, so a field with the same name does not repeat it. */
  boxTitle?: string;
  referenceScope: string; document: string; locale?: string; disabled: boolean; update: (value: string) => void;
  renderRowPreview?: (rowID: string) => React.ReactNode;
  focusAnchor?: string;
  /** Design settings of flexible content modules, when the active theme offers a design scale. */
  rowDesign?: DesignControl;
  /** Value IDs of public rich text fields whose saved HTML is suppressed by PublicFieldHTML. */
  hiddenRichFields?: ReadonlySet<string>;
  /** Image, file and gallery fields use the media picker with a session; the article desk supplies it. */
  session?: Session;
}) {
  const deskSession = useContext(ArticleDeskContext)?.view.session;
  const session = givenSession ?? deskSession;
  const {locale: deskLocale} = useDeskLanguage();
  const t = useMessages(fieldMessages);
  const articleT = useMessages(articleMessages);
  const [newReferenceOccurrence, setNewReferenceOccurrence] = useState<{scope: string; id: string}>();
  const helpBase = useId();
  // An empty field keeps one identity while it is drawn, so its control keeps the focus when the
  // first keystroke gives it a value under that same identity.
  const placeholders = useRef(new Map<string, string>());
  const placeholderID = (scope: FieldScope, field: Field) => {
    const key = `${scope.instance ?? root}:${field.id}`;
    let id = placeholders.current.get(key);
    if (!id) { id = newID(); placeholders.current.set(key, id); }
    return id;
  };
  const values = useMemo(() => parseFieldValues(document), [document]);
  const children = useMemo(() => groupValues(values ?? []),[values]);
  const definitions = useMemo(() => groupFields(fields), [fields]);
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
  /** True while any enclosing group has not been created yet and is optional. */
  const inUnusedOptionalGroup = (scope: FieldScope): boolean => {
    for (let at: FieldScope | undefined = scope; at; at = at.outer) {
      if (!at.pending) continue;
      const group = fieldsByID.get(at.pending.field_id);
      if (group && !group.required && !(group.min_rows ?? 0)) return true;
    }
    return false;
  };
  /** Drops now-empty optional groups (and required groups inside an empty optional group), walking outwards. */
  const pruneEmptyOptionalGroups = (base: Value[], parentID?: string): Value[] => {
    let next = base;
    let current = parentID;
    while (current) {
      const container = next.find(v => v.value_id === current);
      if (!container || container.state !== "container") break;
      const def = fieldsByID.get(container.field_id);
      if (!def || def.layout !== "group") break;
      if (next.some(v => v.parent_value_id === current)) break;
      if (def.required || (def.min_rows ?? 0) > 0) {
        const chain: string[] = [current];
        let ancestor = container.parent_value_id;
        let foundOptional = false;
        while (ancestor) {
          const outer = next.find(v => v.value_id === ancestor);
          const outerDef = outer && fieldsByID.get(outer.field_id);
          if (!outer || outer.state !== "container" || !outerDef || outerDef.layout !== "group") break;
          if (next.some(v => v.parent_value_id === ancestor && !chain.includes(v.value_id))) break;
          chain.push(ancestor);
          if (!outerDef.required && !(outerDef.min_rows ?? 0)) {
            foundOptional = true;
            break;
          }
          ancestor = outer.parent_value_id;
        }
        if (!foundOptional) break;
        const drop = new Set(chain);
        const topParent = next.find(v => v.value_id === chain[chain.length - 1])?.parent_value_id;
        next = next.filter(v => !drop.has(v.value_id));
        current = topParent;
        continue;
      }
      next = next.filter(v => v.value_id !== current);
      current = container.parent_value_id;
    }
    return next;
  };
  /** True when removing this value leaves its enclosing optional group empty and removable. */
  const prunesOptionalGroup = (valueID: string | undefined, parentID?: string): boolean => {
    if (!valueID || !parentID) return false;
    const after = values.filter(v => v.value_id !== valueID);
    return pruneEmptyOptionalGroups(after, parentID).length < after.length;
  };
  const remove = (id: string) => {
    const target = values.find(v => v.value_id === id);
    const dropped = subtree(id);
    update(writeJSON(pruneEmptyOptionalGroups(values.filter(v => !dropped.has(v.value_id)), target?.parent_value_id), true));
  };
  /**
   * Creates any pending enclosing groups, outermost first, so the first edit inside an empty group
   * (typing, picking an image, clearing a list, or adding a row) creates its parent chain too.
   */
  const materializePending = (scope: FieldScope, base: Value[]): Value[] => {
    const pending: Value[] = [];
    for (let at: FieldScope | undefined = scope; at; at = at.outer) if (at.pending) pending.unshift(at.pending);
    if (!pending.length) return base;
    let next = base;
    for (const entry of pending) {
      const parent = entry.parent_value_id ?? root;
      const siblings = next.filter(other => (other.parent_value_id ?? root) === parent);
      const {ordered, ordinal} = appendPosition(next, siblings, siblings.filter(other => other.field_id === entry.field_id), siblings.at(-1));
      next = [...ordered, {...entry, ordinal}];
    }
    return next;
  };
  /**
   * Adds a value to the document, after its siblings. Pending rows around it are created first,
   * outermost first, so typing into an empty group creates the group and the field together.
   */
  const insert = (scope: FieldScope, value: Value) => {
    const base = materializePending(scope, values);
    const parent = value.parent_value_id ?? root;
    const siblings = base.filter(other => (other.parent_value_id ?? root) === parent);
    const {ordered, ordinal} = appendPosition(base, siblings, siblings.filter(other => other.field_id === value.field_id), siblings.at(-1));
    if (ordered.length + 1 > maxFieldValues) return;
    update(writeJSON([...ordered, {...value, ordinal}], true));
  };
  /**
   * How a scalar control writes. An empty field gets its value with the first change; an optional
   * field whose value says nothing again loses it, so themes see no value rather than an empty one.
   */
  const writer = (f: Field, scope: FieldScope, v: Value, exists: boolean) => (patch: Partial<Value>) => {
    const next = {...v, ...patch};
    if (saysNothing(f, next)) {
      if (!f.required) {
        if (exists) remove(v.value_id);
        return;
      }
      if (exists) {
        const dropped = subtree(v.value_id);
        const after = values.filter(entry => !dropped.has(entry.value_id));
        const pruned = pruneEmptyOptionalGroups(after, v.parent_value_id);
        if (pruned.length < after.length) {
          update(writeJSON(pruned, true));
          return;
        }
      } else if (inUnusedOptionalGroup(scope)) {
        return;
      }
    }
    if (exists) replace(v.value_id, patch);
    else insert(scope, next.state === "null" ? next : {...next, state: "scalar"});
  };
  const scalar = (f: Field, v: Value, disabled: boolean, write: (patch: Partial<Value>) => void, clear?: ReactNode, placeholder?: string) => {
    const key = payloads[f.kind], change = (next: unknown) => write({[key]:next});
    const label = f.label || f.key;
    const id = `${helpBase}-${v.value_id}`;
    const head = <FieldHead label={label} htmlFor={id} required={f.required} clear={clear}/>;
    // A control that draws its own name gets the clear button in the corner of its cell.
    const own = (control: ReactNode) => clear ? <div className="ps-cf-own">{control}<span className="ps-cf-corner">{clear}</span></div> : control;
    const empty = v.state === "null";
    if (f.kind === "reference" && f.reference_editor) {
      const value = !empty ? String(v.reference_value ?? "") : "";
      const target = referenceID(value);
      const entry = (f.reference_editor === "article" ? articleSummaries : mediaSummaries).lookup(target);
      const pick = (next?: string) => write({state: next ? "scalar" : "null", reference_value: next});
      if (session && f.reference_editor !== "article") {
        return <MediaField key={`${referenceScope}:${f.reference_editor}`} label={label} kind={f.reference_editor} value={target}
          summary={typeof entry === "object" ? entry : undefined} required={!!f.required} removable={prunesOptionalGroup(v.value_id, v.parent_value_id)}
          disabled={disabled} locale={locale} session={session}
          loading={!!target && entry === undefined} loadFailed={entry === "failed"} onChange={pick}/>;
      }
      return own(<ReferencePicker key={`${referenceScope}:${f.reference_editor}`} kind={f.reference_editor}
        label={label} value={value} summary={typeof entry === "object" ? entry : undefined}
        articleFilter={f.reference_editor === "article" && f.target_types?.length ? {typeKeys: f.target_types} : undefined}
        articleLocale={locale} fallbackDefaultLocale={!!f.fallback_default_locale}
        disabled={disabled} required={f.required} removable={prunesOptionalGroup(v.value_id, v.parent_value_id)}
        autoOpen={newReferenceOccurrence?.scope === referenceScope && newReferenceOccurrence.id === v.value_id}
        loading={!!target && entry === undefined} loadFailed={entry === "failed"} onChange={pick}/>);
    }
    const choices = f.choices;
    if (f.choice_list && choices?.length) {
      const selected = Array.isArray(v[key]) ? v[key] as unknown[] : [];
      return <fieldset className="ps-cf-choices"><legend>{label}{f.required && <span className="ps-cf-required" aria-hidden="true">*</span>}</legend>
        {choices.map(choice => <label className="ps-checkbox" key={choice.value}>
          <input type="checkbox" checked={selected.includes(choice.value)} disabled={disabled}
            onChange={event => change(event.target.checked ? [...selected, choice.value] : selected.filter(value => value !== choice.value))}/>
          {choice.label || choice.value || t("(Empty)")}
        </label>)}
        {clear && <div className="ps-cf-tools">{clear}</div>}
      </fieldset>;
    }
    const presentation = f.presentation ?? {};
    if (!f.choice_list && choices?.length && (presentation.control === "radio" || presentation.control === "button_group")) {
      const selected = empty ? -1 : choices.findIndex(choice => choice.value === v[key]);
      // Indices distinguish an explicit empty token from an unset value, as in the select.
      const choose = (index: string) => change(choices[Number(index)].value);
      const unset = f.required && selected < 0 && <Missing message={t("Choose an option")}/>;
      if (presentation.control === "button_group") return <div className="ps-cf-choice">
        <FieldHead label={label} required={f.required} clear={clear}/>
        <SegmentedControl label={label} value={selected < 0 ? undefined : String(selected)} disabled={disabled} onChange={choose}
          options={choices.map((choice, index) => ({value: String(index), label: choice.label || choice.value || t("(Empty)")}))}/>{unset}</div>;
      return own(<fieldset className="ps-cf-choices ps-field-radios"><legend>{label}{f.required && <span className="ps-cf-required" aria-hidden="true">*</span>}</legend>
        {choices.map((choice, index) => <label className="ps-checkbox" key={choice.value}>
          <input type="radio" name={`${f.id}-${v.value_id}`} checked={selected === index} disabled={disabled} onChange={() => choose(String(index))}/>
          {choice.label || choice.value || t("(Empty)")}
        </label>)}{unset}
      </fieldset>);
    }
    if (!f.choice_list && choices?.length) {
      const selected = empty ? -1 : choices.findIndex(choice => choice.value === v[key]);
      const stored = !empty && v[key] !== undefined && selected < 0;
      // DOM indices distinguish an explicit empty token from an unset value.
      return <>{head}<select id={id} value={selected < 0 ? "" : String(selected)} disabled={disabled} required={!!f.required}
        onChange={event => event.target.value === "" ? write({[key]: undefined}) : change(choices[Number(event.target.value)].value)}>
        <option value="" disabled={!!f.required}>{stored ? fillFieldMessage(t("Stored value: {value}"), {value:String(v[key])}) : t("Choose an option")}</option>
        {choices.map((choice, index) => <option key={choice.value} value={index}>{choice.label || choice.value || t("(Empty)")}</option>)}
      </select></>;
    }
    if ((f.kind === "integer" || f.kind === "decimal") && presentation.control === "range") return own(<RangeField label={label} presentation={presentation}
      value={f.kind === "integer" ? String(v.integer_value === "" || v.integer_value === undefined ? presentation.range_min ?? "0" : v.integer_value)
        : String(v.decimal_value === "" || v.decimal_value === undefined ? presentation.range_min ?? "0" : v.decimal_value)} disabled={disabled}
      update={next => f.kind === "integer" ? change(parseJSON(next)) : change(next)}/>);
    if (f.kind === "json" && presentation.format === "link") return <LinkField label={label} value={v.json_value} disabled={disabled} required={!!f.required} update={change}/>;
    if (f.kind === "json" || f.kind === "integer") return <>{head}<Literal id={id} value={v[key] ?? ""} integer={f.kind==="integer"} optional={!f.required}
      minValue={f.kind === "integer" ? f.min_value : undefined} maxValue={f.kind === "integer" ? f.max_value : undefined}
      locale={locale} disabled={disabled} update={change}/></>;
    if (f.kind === "text" && f.text_editor === "color") return <ColorField label={label} value={String(v.text_value ?? "")}
      required={!!f.required} disabled={disabled} update={change}/>;
    if (f.kind === "text" && f.text_editor === "html_source") return own(<>
      <RichHTMLField key={referenceScope} label={label} source={String(v[key] ?? "")} locale={locale} disabled={disabled} onChange={change} />
      {hiddenRichFields?.has(v.value_id) && <p className="ps-notice" role="alert">
        {articleT("Visitors will not see this text. It contains formatting that is not supported.")}
      </p>}
    </>);
    if (f.kind === "text" && f.text_editor === "code") return <>{head}
      <CodeField label={label} value={String(v[key] ?? "")} locale={locale} disabled={disabled} onChange={change}/></>;
    if (f.kind === "text" && f.text_editor) return <>{head}
      <textarea id={id} lang={locale || undefined} dir={f.text_editor === "textarea" ? "auto" : "ltr"} className={f.text_editor==="textarea" ? undefined : "ps-code"}
        rows={placeholder ? 2 : 3} disabled={disabled} required={!!f.required} placeholder={placeholder}
        value={String(v[key] ?? "")} onChange={event=>change(event.target.value)}/></>;
    // The field's label sits above the switch, as above every other control; the switch reads its state.
    if (f.kind === "boolean" && presentation.control === "switch") return <div className="ps-cf-choice">
      <FieldHead label={label} required={f.required} clear={clear}/>
      <Switch checked={v[key] === true} disabled={disabled} aria-label={label}
        onText={presentation.on_text || t("Yes")} offText={presentation.off_text || t("No")} onChange={checked => change(checked)}/>
    </div>;
    if (f.kind === "boolean") return <div className="ps-cf-check"><label className="ps-checkbox"><input type="checkbox" checked={v[key]===true}
      onChange={e=>change(e.target.checked)} disabled={disabled}/>{label}</label>{clear}</div>;
    if (f.kind === "instant") return own(<InstantField label={label} value={String(v[key] ?? "")} required={!!f.required} disabled={disabled} onChange={change}/>);
    const format = presentation.format;
    const input = <input id={id} dir={f.kind === "text" && !format ? "auto" : undefined} lang={f.kind === "text" && !format ? locale || undefined : undefined}
      type={f.kind==="date" ? "date" : format === "email" ? "email" : format === "time" ? "time" : format === "url" ? "url" : "text"}
      inputMode={f.kind === "decimal" || f.kind === "price" ? "decimal" : undefined}
      min={f.kind === "decimal" ? f.min_value : undefined} max={f.kind === "decimal" ? f.max_value : undefined}
      value={String(v[key]??"")} disabled={disabled} placeholder={presentation.placeholder ?? placeholder} required={!!f.required}
      onChange={e => {
        if (f.kind === "decimal" && (f.min_value || f.max_value)) {
          const raw = e.target.value.trim();
          const num = raw === "" ? NaN : Number(raw);
          if (raw !== "" && Number.isFinite(num)) {
            if (f.min_value && num < Number(f.min_value)) e.target.setCustomValidity(fillFieldMessage(t("Value must be at least {min}."), {min: f.min_value}));
            else if (f.max_value && num > Number(f.max_value)) e.target.setCustomValidity(fillFieldMessage(t("Value must be at most {max}."), {max: f.max_value}));
            else e.target.setCustomValidity("");
          } else {
            e.target.setCustomValidity("");
          }
        }
        change(e.target.value);
      }} />;
    return <>{head}{presentation.prepend || presentation.append
      ? <InputGroup prepend={presentation.prepend} append={presentation.append}>{input}</InputGroup> : input}
      {f.kind==="price" && <label className="ps-cf-currency">{t("Currency")}<input value={String(v.currency??"")} pattern="[A-Z]{3}" maxLength={3}
        required={!saysNothing(f, v)} disabled={disabled} onChange={e=>write({currency:e.target.value.toUpperCase()})}/></label>}</>;
  };
  const visible = (field: Field, scope: FieldScope) => fieldVisible(field,scope,fieldsByID,children);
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
  /** A new row of a container, with its chosen layout and the defaults of their fields. */
  const newRow = (f: Field, scope: FieldScope, ordinal: number, layout?: Field): Value[] => {
    const matched = f.conditional_defaults?.find(rule => fieldConditionsMatch(rule.when, scope, fieldsByID, children));
    const start = startingValue(f, ordinal, scope.instance, matched?.value ?? f.editor_default);
    if (start.state !== "container") return [start];
    const created = [start, ...defaultChildren(definitions, f.id, start.value_id)];
    // A flexible row is always born with its chosen layout. Moving the
    // row later carries the layout subtree and all of its stable IDs.
    if (layout) {
      const chosen = startingValue(layout, created.length - 1, start.value_id);
      created.push(chosen, ...defaultChildren(definitions, layout.id, chosen.value_id));
    }
    return created;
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
    const places = new Map<string, number>();
    const created: Value[] = [];
    next.forEach((row, index) => {
      const ordinal = parseJSON(String(slots[index])) as number;
      if (currentIDs.has(row.value_id)) places.set(row.value_id, ordinal);
      else if (row.copyOf) created.push(...copyRow(row.copyOf, ordinal));
      else created.push(...newRow(f, scope, ordinal, row.layoutID ? fieldsByID.get(row.layoutID) : undefined));
    });
    let base = created.length > 0 ? materializePending(scope, remaining) : remaining;
    if (next.length === 0) base = pruneEmptyOptionalGroups(base, scope.instance);
    if (base.length + created.length > maxFieldValues) return;
    update(writeJSON([...base.map(value => places.has(value.value_id) ? {...value, ordinal: places.get(value.value_id)} : value), ...created], true));
  };
  /**
   * The text that names a row: its summary sub-field, chosen per repeater or layout, or else the
   * first text the row holds, in the order of its fields.
   */
  const rowSummary = (f: Field, row: Value, layout?: Field) => {
    const owner = layout ?? f;
    const holder = layout ? children.get(row.value_id)?.find(value => value.field_id === layout.id)?.value_id : row.value_id;
    const entries = holder ? children.get(holder) ?? [] : [];
    const textOf = (value?: Value) => {
      if (value?.state !== "scalar") return undefined;
      return summaryText(typeof value.text_value === "string" ? value.text_value
        : value.decimal_value !== undefined ? String(value.decimal_value) : value.integer_value !== undefined ? String(value.integer_value) : undefined);
    };
    const titleID = owner.presentation?.row_title;
    if (titleID) return textOf(entries.find(entry => entry.field_id === titleID));
    for (const field of definitions.get(owner.id) ?? []) {
      if (field.kind !== "text" || field.choices?.length || field.text_editor === "code" || field.text_editor === "color") continue;
      const text = textOf(entries.find(entry => entry.field_id === field.id));
      if (text) return text;
    }
    return undefined;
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
    const minimum = inUnusedOptionalGroup(scope) ? 0 : Math.max(field.min_rows ?? 0, field.required ? 1 : 0);
    const needsSelections = selected.length < minimum;
    const atMaximum = !!field.max_rows && selected.length >= field.max_rows;
    const canAdd = !atMaximum && (values.length < maxFieldValues || !!empty);
    const missingMessage = fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, minimum, kind)});
    const helpID = field.instructions ? `${helpBase}-${field.id}-${scope.instance ?? "root"}` : undefined;
    const help = helpID && <p className="ps-field-instructions" id={helpID}>{field.instructions}</p>;
    /** The list without its explicit clear and with the given picks after the kept rows. */
    const withPicks = (keep: Value[], picks: string[]) => {
      const removed = new Set(rows.filter(row => !keep.includes(row)).map(row => row.value_id));
      let next = values.filter(value => !removed.has(value.value_id));
      if (picks.length > 0) next = materializePending(scope, next);
      else if (keep.length === 0) next = pruneEmptyOptionalGroups(next, scope.instance);
      let current = [...keep];
      const remainingSiblings = siblings.filter(sibling => !removed.has(sibling.value_id));
      for (const target of picks) {
        const {ordered, ordinal} = appendPosition(next, remainingSiblings.concat(current.filter(row => !remainingSiblings.includes(row))), current);
        const row: Value = {...startingValue(field, ordinal, scope.instance), state: "scalar", reference_value: target};
        next = [...ordered, row];
        current = [...current, row];
      }
      if (next.length > maxFieldValues) return;
      update(writeJSON(next, true));
    };
    // One image or article: a single picker, like an image field. Choosing replaces it; × removes it.
    if (field.max_rows === 1) {
      const row = selected[0];
      const id = targets[0] ?? "";
      const entry = summaries.lookup(id);
      const choose = (next?: string) => {
        const target = referenceID(next ?? "");
        if (!target) { withPicks([], []); return; }
        if (row) replace(row.value_id, {reference_value: target});
        else withPicks([], [target]);
      };
      if (session && kind === "image") return <div className="ps-cf-field is-tile" key={field.id} {...(helpID ? {role: "group", "aria-label": label, "aria-describedby": helpID} : {})}>
        <MediaField key={referenceScope} label={label} kind="image" value={id} required={minimum > 0} removable={prunesOptionalGroup(row?.value_id, scope.instance)}
          disabled={disabled} summary={typeof entry === "object" ? entry : undefined} loading={!!id && entry === undefined} loadFailed={entry === "failed"}
          locale={locale} session={session} onChange={choose}/>{help}
      </div>;
      return <div className="ps-cf-field" key={field.id} {...(helpID ? {role: "group", "aria-label": label, "aria-describedby": helpID} : {})}>
        <ReferencePicker key={referenceScope} kind={kind} label={label} value={String(row?.reference_value ?? "")}
          articleFilter={kind === "article" && field.target_types?.length ? {typeKeys: field.target_types} : undefined}
          summary={typeof entry === "object" ? entry : undefined} articleLocale={locale} fallbackDefaultLocale={!!field.fallback_default_locale}
          disabled={disabled} required={minimum > 0} removable={prunesOptionalGroup(row?.value_id, scope.instance)} autoOpen={false}
          loading={!!id && entry === undefined} loadFailed={entry === "failed"} missingMessage={missingMessage} onChange={choose}/>{help}
      </div>;
    }
    const append = (id?: string) => {
      const target = referenceID(id ?? "");
      if (!target || selectedIDs.has(target) || !canAdd) return;
      withPicks(selected, [target]);
    };
    // Several picks in one update; an explicit clear makes way for them.
    const appendAll = (ids: string[]) => {
      const picks = [...new Set(ids.map(referenceID).filter(target => target && !selectedIDs.has(target)))];
      if (picks.length && canAdd) withPicks(selected, picks);
    };
    const clearList = () => {
      const row = selected[0];
      if (!row) {
        const base = materializePending(scope, values);
        const {ordered, ordinal} = appendPosition(base, siblings, rows);
        if (ordered.length + 1 > maxFieldValues) return;
        update(writeJSON([...ordered, {...startingValue(field, ordinal, scope.instance), state: "null", reference_value: undefined}], true));
        return;
      }
      const removed = new Set(rows.map(value => value.value_id));
      update(writeJSON([...values.filter(value => !removed.has(value.value_id)), {...row, state: "null", reference_value: undefined}], true));
    };
    const move = (index: number, offset: number) => {
      const row = selected[index], other = selected[index + offset];
      update(writeJSON(values.map(value => value.value_id === row.value_id ? {...value, ordinal: other.ordinal ?? 0}
        : value.value_id === other.value_id ? {...value, ordinal: row.ordinal ?? 0} : value), true));
    };
    const tool = (name: string, path: string, action: () => void, off = false) => <button type="button" className="rc-icon-button" aria-label={name} title={name}
      disabled={off} onClick={action}><svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round"
      strokeLinejoin="round" aria-hidden="true"><path d={path}/></svg></button>;
    return <fieldset key={field.id} className={`ps-cf-field ps-cf-references${kind === "image" ? " is-gallery" : ""}`} aria-describedby={helpID}>
      <legend className="ps-cf-label">{label}{minimum > 0 && <span className="ps-cf-required" aria-hidden="true">*</span>}</legend>
      {empty && !selected.length && <p className="ps-muted">{t("Explicitly cleared")}</p>}
      {selected.length > 0 && <ol className="ps-cf-reference-items">
        {selected.map((row, index) => {
          const id = targets[index];
          const entry = summaries.lookup(id);
          const itemLabel = fillFieldMessage(t(kind === "image" ? "{label} image {number}" : "{label} article {number}"),
            {label, number:String(index + 1)});
          const others = new Set([...selectedIDs].filter(other => other !== id));
          const swap = (next?: string) => {
            const target = referenceID(next ?? "");
            if (target && (target === id || !selectedIDs.has(target))) replace(row.value_id, {reference_value: target});
          };
          return <li key={row.value_id}>
            {session && kind === "image" ? <MediaField key={referenceScope} label={itemLabel} kind="image" value={id} required disabled={disabled} compact
              summary={typeof entry === "object" ? entry : undefined} loading={!!id && entry === undefined} loadFailed={entry === "failed"}
              locale={locale} session={session} disabledIDs={others} onChange={swap}/>
              : <ReferencePicker key={referenceScope} kind={kind} label={itemLabel} value={String(row.reference_value ?? "")}
                articleFilter={kind === "article" && field.target_types?.length ? {typeKeys: field.target_types} : undefined}
                summary={typeof entry === "object" ? entry : undefined} articleLocale={locale} fallbackDefaultLocale={!!field.fallback_default_locale}
                disabled={disabled} required autoOpen={false}
                loading={!!id && entry === undefined} loadFailed={entry === "failed"} selectedIDs={selectedIDs} onChange={swap}/>}
            {!disabled && <div className="ps-cf-item-tools">
              {tool(fillFieldMessage(t("Move {item} up"), {item:itemLabel}), kind === "image" ? "M15 6l-6 6 6 6" : "M6 15l6-6 6 6", () => move(index, -1), index === 0)}
              {tool(fillFieldMessage(t("Move {item} down"), {item:itemLabel}), kind === "image" ? "M9 6l6 6-6 6" : "M6 9l6 6 6-6", () => move(index, 1), index === selected.length - 1)}
              {tool(fillFieldMessage(t("Remove {item}"), {item:itemLabel}), "M6 6l12 12M18 6L6 18", () => remove(row.value_id), selected.length <= minimum)}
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
          {needsSelections && <Missing message={missingMessage}/>}
        </> : <ReferencePicker key={referenceScope} kind={kind} label={addLabel} value=""
          articleFilter={kind === "article" && field.target_types?.length ? {typeKeys: field.target_types} : undefined}
          articleLocale={locale} fallbackDefaultLocale={!!field.fallback_default_locale}
          disabled={false} required={needsSelections} autoOpen={false} loading={false} loadFailed={false}
          chooseLabel={addLabel} missingMessage={missingMessage} selectedIDs={selectedIDs} onChange={append}/>)}
        {/* An explicit clear (null) tells themes the list is empty on purpose. */}
        {!minimum && (empty
          ? <button type="button" className="ps-link" onClick={() => remove(empty.value_id)}>{fillFieldMessage(t("Remove {label} clear"), {label})}</button>
          : <button type="button" className="ps-link" disabled={!rows.length && values.length >= maxFieldValues} onClick={clearList}>{fillFieldMessage(t("Clear {label}"), {label})}</button>)}
      </>}
      {help}
    </fieldset>;
  };
  const renderField = (f: Field, scope: FieldScope, selectedLayoutOnly: boolean, inline = false): React.ReactNode => {
    const siblings = children.get(scope.instance ?? root) ?? [];
    // Hiding controls never removes values from the draft document.
    if (!visible(f, scope)) return null;
    const isPublic = (field?: Field) => !!field && (field.visibility ? field.visibility !== "private" : !!field.public);
    const label = f.label || f.key;
    const publicField = scope.public !== false && isPublic(f);
    const rows = siblings.filter(v=>v.field_id===f.id);
    const fieldDisabled = disabled;
    // A message shows text to editors and holds no value.
    if (f.presentation?.control === "message") return <div className="ps-custom-field ps-field-message" key={f.id}>
      {f.label && <strong>{label}</strong>}<p>{f.presentation.message}</p>
    </div>;
    if (selectedLayoutOnly && rows.length === 0) return null;
    if (f.reference_list) return referenceList(f, rows, siblings, scope, fieldDisabled);
    const optionalPending = inUnusedOptionalGroup(scope);
    const populated = rows.filter(v => v.state === "container").length;
    const minimum = optionalPending ? 0 : Math.max(f.min_rows ?? 0, f.required ? 1 : 0);
    // Instructions (ACF's help text) show under the field and describe the field's group of controls.
    const helpID = f.instructions ? `${helpBase}-${f.id}-${scope.instance ?? "root"}` : undefined;
    const help = <>
      {helpID && <p className="ps-field-instructions" id={helpID}>{f.instructions}</p>}
      {f.required_to_publish && <p className="ps-field-instructions">{t("Needed before publishing.")}</p>}
    </>;
    // A single value: its control shows at once, empty until the editor fills it.
    if (f.kind !== "container" && rows.length <= 1) {
      const v = rows[0] ?? emptyValue(f, placeholderID(scope, f), scope.instance);
      const exists = rows.length > 0;
      const effectiveField = optionalPending ? {...f, required: false} : f;
      // A stored empty date or number is not a value the server accepts: it must be filled in or cleared.
      const stale = exists && v.state !== "null" && f.kind !== "text" && f.kind !== "boolean" && !f.choices?.length && saysNothing(f, v);
      const clearable = exists && !fieldDisabled && !f.required && (stale || !saysNothing(f, v)) && f.kind !== "boolean" && f.text_editor !== "color" &&
        !(f.kind === "json" && f.presentation?.format === "link") && !(f.kind === "reference" && session && f.reference_editor !== "article") &&
        !f.choice_list;
      const clear = clearable ? <ClearButton label={fillFieldMessage(t("Clear {label}"), {label})} onClick={() => remove(v.value_id)}/> : undefined;
      // An empty field with a default (conditional ones read the fields around it now) offers it.
      const matched = !exists ? f.conditional_defaults?.find(rule => fieldConditionsMatch(rule.when, scope, fieldsByID, children)) : undefined;
      const preset = exists ? undefined : matched?.value ?? f.editor_default;
      const useDefault = preset !== undefined && !fieldDisabled && f.kind !== "reference"
        ? <button type="button" className="ps-cf-default" aria-label={fillFieldMessage(t("Use default for {label}"), {label})}
          onClick={() => insert(scope, {...startingValue(f, 0, scope.instance, preset), value_id: v.value_id})}>{t("Use default")}</button> : undefined;
      const hint = inline ? label : typeof preset === "string" && preset ? preset : undefined;
      // With help text the field is a group named by its label, which the help describes.
      return <PresenceFieldset key={v.value_id} path={`value:${v.value_id.toLowerCase()}`} className={`ps-cf-field${isTileField(f) ? " is-tile" : ""}`}
        {...(helpID ? {"aria-label": label, "aria-describedby": helpID} : {})}>
        {scalar(stale ? {...effectiveField, required: true} : effectiveField, v, fieldDisabled, writer(f, scope, v, exists), clear ?? useDefault, hint)}
        {help}
      </PresenceFieldset>;
    }
    // A group: its fields in a panel. An empty group is created by its first edited field.
    if (f.kind === "container" && f.layout === "group" && !selectedLayoutOnly && rows.length <= 1 && rows.every(row => row.state === "container")) {
      const pending = rows[0] ? undefined : {...startingValue(f, 0, scope.instance), value_id: placeholderID(scope, f)};
      const instance = rows[0]?.value_id ?? pending!.value_id;
      const headID = `${helpBase}-${f.id}-${scope.instance ?? "root"}-group`;
      const groupRequired = !optionalPending && !!f.required;
      return <div className="ps-cf-group" key={f.id} role="group" aria-labelledby={headID} {...(helpID ? {"aria-describedby": helpID} : {})}>
        <div className="ps-cf-group-head" id={headID}>{label}{groupRequired && <span className="ps-cf-required" aria-hidden="true">*</span>}</div>
        {renderFields({field: f.id, instance, outer: scope, public: publicField, pending})}
        {pending && groupRequired && !fieldDisabled && <Missing message={fillFieldMessage(t("Fill in {label}."), {label})}/>}
        {help}
      </div>;
    }
    // Repeaters and flexible content: numbered rows that sort, copy, open and close.
    if (f.kind === "container" && (f.one_layout || f.layout === "repeater") && !selectedLayoutOnly && rows.every(v => v.state === "container")) {
      const layoutCounts = new Map<string, number>();
      const rowLayouts = new Map<string, Field>();
      if (f.one_layout) {
        for (const row of rows) {
          const layout = children.get(row.value_id)?.find(value => value.state === "container");
          const definition = layout && fieldsByID.get(layout.field_id);
          if (!definition) continue;
          rowLayouts.set(row.value_id, definition);
          layoutCounts.set(definition.id, (layoutCounts.get(definition.id) ?? 0) + 1);
        }
      }
      const layoutOptions = f.one_layout ? (definitions.get(f.id) ?? []).map(option => ({
        field: option, count: layoutCounts.get(option.id) ?? 0, visible: visible(option, {field:f.id, outer:scope}),
      })) : [];
      const subFields = definitions.get(f.id) ?? [];
      const inlineLayout = !f.one_layout && inlineRows(f, subFields);
      const rowTarget = (chosen?: Field) => !publicField || !rowDesign ? undefined
        : f.one_layout ? isPublic(chosen) ? designTarget(rowDesign.catalog, chosen!.key) : undefined
        : designTarget(rowDesign.catalog, f.key, "repeater");
      const designMedia = rowDesign?.media ?? (session ? {session, scope: referenceScope, locale} : undefined);
      const rowContent = (v: Value) => {
        const chosen = rowLayouts.get(v.value_id);
        const hideChoice = chosen && !visible(chosen, {field: f.id, instance: v.value_id, outer: scope});
        const body = <div className={`ps-row-body${f.one_layout ? " is-module" : ""}${chosen?.presentation?.row_layout === "row" || f.presentation?.row_layout === "row" ? " is-labels-left" : ""}`}>
          {renderFields({field:f.id, instance:v.value_id, outer:scope, public:publicField}, f.one_layout, inlineLayout)}
          {hideChoice && <p className="ps-muted">{fillFieldMessage(t("{label} layout is hidden by field conditions."), {label:chosen.label || chosen.key})}</p>}
          {publicField && isPublic(chosen) && v.row_id && renderRowPreview?.(v.row_id)}
        </div>;
        // A public module whose layout the theme styles, or a public repeater's row whose repeater it styles,
        // has a Design tab beside its fields.
        const target = rowTarget(chosen);
        if (!target || !rowDesign || !v.row_id) return body;
        const rowID = v.row_id;
        const name = chosen ? chosen.label || chosen.key : rowSummary(f, v) ?? label;
        // A table line, such as a card, opens its design in a popover at the end of the line.
        if (inlineLayout) return <div className="ps-row-line">{body}<DesignPopover name={name} catalog={rowDesign.catalog} target={target}
          value={rowDesign.of(rowID)} disabled={rowDesign.disabled || fieldDisabled} url={rowDesign.url} media={designMedia}
          onChange={next => rowDesign.change(rowID, next)}/></div>;
        return <DesignTabs label={name} content={body} design={<DesignPanel catalog={rowDesign.catalog}
          target={target} value={rowDesign.of(rowID)} disabled={rowDesign.disabled || fieldDisabled} url={rowDesign.url} media={designMedia}
          onChange={next => rowDesign.change(rowID, next)}/>}/>;
      };
      return <div className={`ps-custom-field ps-cf-rows-field${scope.instance ? " is-nested" : ""}`} key={f.id} role="group" aria-label={label} {...(helpID ? {"aria-describedby": helpID} : {})}>
        {/* A box that holds only this field already shows its name as the box title. */}
        <span className={label === boxTitle && !scope.instance ? "visually-hidden" : "ps-rows-label"}>{label}{minimum > 0 && <span className="ps-cf-required" aria-hidden="true">*</span>}</span>
        <ContainerRows field={f} rows={rows} disabled={fieldDisabled} minimum={f.one_layout ? 0 : minimum}
          layouts={f.one_layout ? layoutOptions : undefined} layoutOf={row => rowLayouts.get(row.value_id)} inline={inlineLayout}
          header={inlineLayout ? subFields.filter(field => field.presentation?.control !== "message").map(field => <span key={field.id}>{field.label || field.key}</span>) : undefined}
          summary={row => rowSummary(f, row, rowLayouts.get(row.value_id))} renderRow={rowContent}
          rowAnchor={row => focusAnchor && scope.field === root && f.one_layout && row.row_id
            ? `${focusAnchor}-${f.id.toLowerCase()}-${row.row_id.toLowerCase()}` : undefined}
          design={publicField && !inlineLayout ? rowDesign : undefined} layoutCatalog={rowDesign?.catalog}
          lineDesign={inlineLayout && !!rowTarget()}
          apply={next => applyRows(f, scope, siblings, rows, next)}
          newRow={() => startingValue(f, 0, scope.instance)}/>
        {f.one_layout ? <LayoutIssues field={f} options={layoutOptions} populated={populated} minimum={minimum}/>
          : !fieldDisabled && minimum > populated && <p className="ps-muted">
            {fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, minimum, "row", true)})}</p>}
        {help}
      </div>;
    }
    const canAdd = !rows.length || (f.kind === "container" && rows[0]?.state !== "null" && (!f.max_rows || populated < f.max_rows));
    const add = () => {
      const base = materializePending(scope, values);
      const {ordered,ordinal} = appendPosition(base,siblings,rows,siblings.at(-1));
      const created = newRow(f, scope, ordinal);
      if (ordered.length + created.length > maxFieldValues) return;
      if (f.kind === "reference" && f.reference_editor) {
        created[0].state = "null";
        delete created[0].reference_value;
        setNewReferenceOccurrence({scope: referenceScope, id: created[0].value_id});
      }
      update(writeJSON([...ordered,...created],true));
    };
    const addLabel = fillFieldMessage(t(f.kind === "container" ? "Add {label} row" : "Add {label}"), {label});
    // Other containers, and a flexible row's chosen layout: each occurrence with its fields.
    return <div className="ps-custom-field" key={f.id} {...(helpID ? {role: "group", "aria-label": label, "aria-describedby": helpID} : {})}>
      {rows.map((v,index) => {
        const move = (offset: number) => {
          const other = rows[index+offset];
          // Swap only the order. Child links and both persistent row IDs stay intact.
          update(writeJSON(values.map(x => x.value_id===v.value_id ? {...x,ordinal:other.ordinal??0}
            : x.value_id===other.value_id ? {...x,ordinal:v.ordinal??0} : x),true));
        };
        const exists = true;
        return <PresenceFieldset key={v.value_id} path={v.state === "container" ? undefined : `value:${v.value_id.toLowerCase()}`}
          className={selectedLayoutOnly ? "ps-cf-layout" : "ps-cf-group"}>
          {v.state==="container" ? <><legend>{selectedLayoutOnly ? label : fillFieldMessage(t("{label} · Row {number}"), {label, number:String(index + 1)})}</legend>
            {renderFields({field:f.id, instance:v.value_id, outer:scope, public:publicField}, f.one_layout)}</>
            : scalar(f, v, fieldDisabled, writer(f, scope, v, exists))}
          {!fieldDisabled && !selectedLayoutOnly && <div className="ps-actions">
            {v.state==="container" && rows.length > 1 && <><button type="button" disabled={index===0} onClick={()=>move(-1)}>{t("Move row up")}</button>
              <button type="button" disabled={index===rows.length-1} onClick={()=>move(1)}>{t("Move row down")}</button></>}
            {(f.kind === "container" ? v.state === "null" || populated > minimum : !f.required) &&
              <button type="button" onClick={()=>remove(v.value_id)}>{t(f.kind === "container" ? "Remove row" : "Remove value")}</button>}
          </div>}
        </PresenceFieldset>;
      })}
      {!fieldDisabled && !selectedLayoutOnly && (f.min_rows ?? 0) > populated &&
        <p className="ps-muted">{fillFieldMessage(t("{label} needs at least {count}."), {label, count:fieldCount(deskLocale, f.min_rows ?? 0, "row", true)})}</p>}
      {!fieldDisabled && !selectedLayoutOnly && canAdd && <button type="button" onClick={add}>
        {f.required && rows.length === 0 ? fillFieldMessage(t("{action} (required)"), {action:addLabel}) : addLabel}</button>}
      {help}
    </div>;
  };
  // A field narrower than the row shares it with its neighbours (ACF's wrapper width).
  const cell = (field: Field, node: React.ReactNode) => {
    const width = field.presentation?.width;
    return node && width && width < 100
      ? <div className="ps-cf-cell" key={field.id} style={{"--ps-cf-span": String(Math.max(1, Math.round(width * 12 / 100)))} as React.CSSProperties}>{node}</div> : node;
  };
  const renderFields = (scope: FieldScope, selectedLayoutOnly = false, inline = false): React.ReactNode =>
    <div className={`ps-cf-flow${inline ? " is-inline" : ""}`}>{fieldSections(definitions.get(scope.field) ?? []).map(section => {
      if ("field" in section) return cell(section.field, renderField(section.field, scope, selectedLayoutOnly, inline));
      return <FieldTabs key={section.tabs[0].fields[0].id} tabs={section.tabs.map(tab => ({
        ...tab, content: tab.fields.map(field => cell(field, renderField(field, scope, selectedLayoutOnly))),
      }))}/>;
    })}</div>;
  return <section className="ps-cf-form" lang={deskLocale} aria-label={t("Custom fields")} onInvalid={event => {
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
