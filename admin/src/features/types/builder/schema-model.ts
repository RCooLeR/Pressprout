// Pure field-definition helpers of the field group builder: validation before saving, the merge
// of local edits onto a newer schema, search eligibility, duplicating and cloning fields with new
// identities, and editor tab assignment. The server validates again on save.
import {writeJSON} from "../../../api";
import type {Definition, Field, FieldConditions} from "../../../api";
import {conditionalDefaultProblem} from "../../../conditional-field-defaults";
import {editorDefaultProblem} from "../../../field-default";

export const nilID = "00000000-0000-0000-0000-000000000000";
export const hasTextEditor = (field: Field) => field.kind === "text" && !field.choice_list && !field.choices?.length;
export const parentOf = (field: Field) => field.parent_id && field.parent_id !== nilID ? field.parent_id : nilID;
export const fieldThemeVisible = (field: Field) => field.visibility ? field.visibility !== "private" : !!field.public;
export const fieldPublicAPIVisible = (field: Field) => field.visibility ? field.visibility === "public_api" : !!field.public;

export function canSearchField(field: Field, fields: ReadonlyMap<string, Field>) {
  if (!fieldThemeVisible(field) || field.kind !== "text" || field.text_editor && field.text_editor !== "textarea") return false;
  const seen = new Set([field.id]);
  let child = field;
  while (child.parent_id && child.parent_id !== nilID) {
    const parent = fields.get(child.parent_id);
    if (!parent || parent.kind !== "container" || seen.has(parent.id)) return false;
    if (!parent.parent_id || parent.parent_id === nilID) return !!parent.one_layout && child.layout === "layout";
    seen.add(parent.id);
    child = parent;
  }
  return false;
}

export function removeInvalidSearchOptIns(fields: Field[]) {
  const byID = new Map(fields.map(field => [field.id, field]));
  return fields.map(field => field.searchable && !canSearchField(field, byID) ? {...field, searchable: undefined} : field);
}

/** The first problem with a field before saving, as an English catalog key; "" when none. */
export function fieldProblem(field: Field, byID: ReadonlyMap<string, Field>): string {
  const length = (value: string) => new TextEncoder().encode(value).length;
  if (!field.key || length(field.key) > 128 || /[\0\p{Cs}]/u.test(field.key)) return "Enter a key of at most 128 UTF-8 bytes.";
  if (field.label && (Array.from(field.label).length > 160 || /[\p{Cc}\p{Cs}]/u.test(field.label))) return "Enter a label of at most 160 characters without control characters.";
  if (field.kind === "container" && (!field.layout || length(field.layout) > 64 || /[\0\p{Cs}]/u.test(field.layout))) return "Enter a layout of at most 64 UTF-8 bytes.";
  for (const rows of [field.min_rows, field.max_rows, field.layout_min_rows, field.layout_max_rows]) {
    if (rows !== undefined && (!Number.isInteger(rows) || rows < 0 || rows > 10000)) return "Use whole row limits from 0 to 10,000.";
  }
  if ((field.max_rows && (field.min_rows ?? 0) > field.max_rows) ||
      (field.layout_max_rows && (field.layout_min_rows ?? 0) > field.layout_max_rows)) return "The minimum rows exceed the maximum.";
  if (field.max_length !== undefined && (!Number.isInteger(field.max_length) || field.max_length < 0 || field.max_length > 2 * 1024 * 1024)) return "Use a whole, nonnegative maximum length up to 2,097,152.";
  if (field.choice_list && !field.choices?.length) return "Add at least one choice.";
  if (field.choices && new Set(field.choices.map(choice => choice.value)).size !== field.choices.length) return "Use distinct choice values.";
  if (field.one_layout && ![...byID.values()].some(child => child.parent_id === field.id)) return "Add at least one layout.";
  if (field.editor_tab && !field.editor_tab.label.trim()) return "Enter a tab label.";
  return editorDefaultProblem(field) || conditionalDefaultProblem(field, byID);
}

export function rebaseSchema(base: Definition, local: Definition, latest: Definition): Definition {
  // IDs anchor the merge so a rename or reorder cannot hide a concurrently added field.
  const prior = new Map((base.fields ?? []).map(field => [field.id, field]));
  const mine = new Map((local.fields ?? []).map(field => [field.id, field]));
  const theirs = new Map((latest.fields ?? []).map(field => [field.id, field]));
  const orderChanged = [...mine.keys()].filter(id => prior.has(id)).join() !== [...prior.keys()].filter(id => mine.has(id)).join();
  const order = orderChanged ? new Set([...mine.keys(), ...theirs.keys()]) : new Set([...theirs.keys(), ...mine.keys()]);
  const fields: Field[] = [];
  const kept = <K extends keyof Field>(key: K, old: Field, localField: Field, latestField: Field) =>
    writeJSON(localField[key]) === writeJSON(old[key]) ? latestField[key] : localField[key];
  for (const id of order) {
    const old = prior.get(id);
    const localField = mine.get(id);
    const latestField = theirs.get(id);
    if (old && localField && latestField) {
      fields.push({...latestField,
        key: localField.key === old.key ? latestField.key : localField.key,
        label: localField.label === old.label ? latestField.label : localField.label,
        instructions: localField.instructions === old.instructions ? latestField.instructions : localField.instructions,
        group: localField.group === old.group ? latestField.group : localField.group,
        filterable: localField.filterable === old.filterable ? latestField.filterable : localField.filterable,
        public: localField.public === old.public ? latestField.public : localField.public,
        visibility: localField.visibility === old.visibility ? latestField.visibility : localField.visibility,
        searchable: localField.searchable === old.searchable ? latestField.searchable : localField.searchable,
        text_editor: hasTextEditor(latestField) && localField.text_editor !== old.text_editor ? localField.text_editor : latestField.text_editor,
        translation_policy: localField.translation_policy === old.translation_policy ? latestField.translation_policy : localField.translation_policy,
        reference_editor: kept("reference_editor", old, localField, latestField),
        editor_default: kept("editor_default", old, localField, latestField),
        conditional_defaults: kept("conditional_defaults", old, localField, latestField),
        required: kept("required", old, localField, latestField),
        required_to_publish: kept("required_to_publish", old, localField, latestField),
        retired: kept("retired", old, localField, latestField),
        conditions: kept("conditions", old, localField, latestField),
        choices: kept("choices", old, localField, latestField),
        editor_tab: kept("editor_tab", old, localField, latestField),
        presentation: kept("presentation", old, localField, latestField),
      });
    } else if (!old && (latestField ?? localField)) {
      // A saved field that one side no longer has was deleted there.
      fields.push((latestField ?? localField)!);
    }
  }
  return {...latest, fields: removeInvalidSearchOptIns(fields)};
}

function childrenByParent(fields: readonly Field[]) {
  const children = new Map<string, Field[]>();
  for (const field of fields) {
    const parent = parentOf(field);
    children.set(parent, [...(children.get(parent) ?? []), field]);
  }
  return children;
}

/** The field and every field below it, in schema order. */
export function subtreeIDs(fields: readonly Field[], rootID: string): Set<string> {
  const children = childrenByParent(fields);
  const ids = new Set([rootID]);
  const pending = [rootID];
  while (pending.length) {
    for (const child of children.get(pending.pop()!) ?? []) {
      if (ids.has(child.id)) continue;
      ids.add(child.id);
      pending.push(child.id);
    }
  }
  return ids;
}

/** A key not used by the given siblings, derived from a base within the 128-byte key limit. */
export function uniqueKey(base: string, siblings: ReadonlySet<string>, suffix = "copy") {
  let stem = "";
  const utf8 = new TextEncoder();
  for (const character of base) {
    if (utf8.encode(stem + character).length > 110) break;
    stem += character;
  }
  let key = `${stem}_${suffix}`;
  for (let number = 2; siblings.has(key); number++) key = `${stem}_${suffix}_${number}`;
  return key;
}

function rewriteConditions(conditions: FieldConditions | undefined, ids: ReadonlyMap<string, string>) {
  return conditions?.map(alternatives => alternatives.map(rule => ({...rule, field_id: ids.get(rule.field_id) ?? rule.field_id})));
}

/**
 * Copies of `sources` (a parent-closed set of fields) with new identities under `parent`: parent
 * links, conditions and editor tabs follow the copy, top-level keys avoid the siblings there, and
 * required flags and minimums are dropped so existing content stays valid. Conditions that point
 * outside the copy are dropped, because they would cross into another scope.
 */
export function copyFields(sources: readonly Field[], options: {
  parent: string; siblingKeys: ReadonlySet<string>; newID: () => string; label?: (field: Field) => string | undefined; keySuffix?: string;
  /** Duplicates in the same schema keep conditions on enclosing fields; clones from another group drop them. */
  keepOuterConditions?: boolean;
}): Field[] {
  const ids = new Map(sources.map(field => [field.id, options.newID()]));
  const roots = sources.filter(field => !ids.has(parentOf(field)));
  const tabs = new Map<string, string>();
  const tabID = (id: string) => {
    if (!tabs.has(id)) tabs.set(id, options.newID());
    return tabs.get(id)!;
  };
  const keys = new Set(options.siblingKeys);
  return sources.map(field => {
    const root = roots.includes(field);
    let key = field.key;
    if (root && keys.has(key)) key = uniqueKey(field.key, keys, options.keySuffix);
    if (root) keys.add(key);
    const inside = (conditions: FieldConditions | undefined) => options.keepOuterConditions ||
      conditions?.every(group => group.every(rule => ids.has(rule.field_id))) ? rewriteConditions(conditions, ids) : undefined;
    const conditionalDefaults = field.conditional_defaults?.flatMap(rule => {
      const when = inside(rule.when);
      return when ? [{...rule, when}] : [];
    });
    const copy: Field = {
      ...field, id: ids.get(field.id)!, key,
      label: root ? options.label?.(field) ?? field.label : field.label,
      parent_id: root ? options.parent : ids.get(parentOf(field)),
      required: undefined, required_to_publish: undefined, min_rows: undefined, layout_min_rows: undefined,
      conditions: inside(field.conditions),
      conditional_defaults: conditionalDefaults?.length ? conditionalDefaults : undefined,
      editor_tab: field.editor_tab && {...field.editor_tab, id: tabID(field.editor_tab.id), group_id: tabID(field.editor_tab.group_id)},
    };
    if (copy.presentation?.hidden) copy.presentation = {...copy.presentation, hidden: undefined};
    if (copy.parent_id === nilID) delete copy.parent_id;
    return copy;
  });
}

/** Copies a field with everything below it beside the original, as "Copy of …". */
export function duplicateField(fields: readonly Field[], field: Field, newID: () => string, copyLabel: (label: string) => string): Field[] {
  const ids = subtreeIDs(fields, field.id);
  const siblings = new Set(fields.filter(other => parentOf(other) === parentOf(field)).map(other => other.key));
  return copyFields(fields.filter(other => ids.has(other.id)), {parent: parentOf(field), siblingKeys: siblings, newID, keepOuterConditions: true,
    label: source => source.id === field.id ? copyLabel([...(source.label || source.key)].slice(0, 145).join("")) : undefined});
}

/**
 * Assigns a field to an editor tab by label: a tab with that label in the same scope is reused,
 * otherwise a new tab joins the scope's tab group for that placement, or starts one. An empty
 * label removes the field from its tab.
 */
export function assignEditorTab(fields: readonly Field[], field: Field, label: string, placement: "top" | "left", newID: () => string): Field["editor_tab"] {
  if (!label.trim()) return undefined;
  const scope = fields.filter(other => other.id !== field.id && parentOf(other) === parentOf(field) && other.editor_tab);
  const same = scope.find(other => other.editor_tab!.label === label && other.editor_tab!.placement === placement);
  if (same) return {...same.editor_tab!};
  const group = scope.find(other => other.editor_tab!.placement === placement)?.editor_tab?.group_id ??
    (field.editor_tab?.placement === placement ? field.editor_tab.group_id : newID());
  const keepID = field.editor_tab && field.editor_tab.group_id === group && !scope.some(other => other.editor_tab!.id === field.editor_tab!.id);
  return {group_id: group, id: keepID ? field.editor_tab!.id : newID(), label, placement};
}

// Tabs in the builder, as ACF shows them: a Tab row starts a run of neighbouring sibling fields that
// share one editor tab. The schema keeps the tab on each field; these helpers edit whole runs.
type EditorTab = NonNullable<Field["editor_tab"]>;

/** The tab whose run the sibling at index starts, if it starts one. */
export function tabStartingAt(siblings: readonly Field[], index: number): EditorTab | undefined {
  const tab = siblings[index]?.editor_tab;
  return tab && siblings[index - 1]?.editor_tab?.id !== tab.id ? tab : undefined;
}

const runAt = (siblings: readonly Field[], index: number) => {
  const id = siblings[index].editor_tab?.id;
  let end = index + 1;
  while (end < siblings.length && siblings[end].editor_tab?.id === id) end++;
  return siblings.slice(index, end);
};

const withTabs = (fields: readonly Field[], tabs: ReadonlyMap<string, Field["editor_tab"]>) => fields.map(field => {
  if (!tabs.has(field.id)) return field;
  const tab = tabs.get(field.id);
  const next = {...field, editor_tab: tab};
  if (!tab) delete next.editor_tab;
  return next;
});

/** Renames a tab on every field it holds. */
export function renameEditorTab(fields: readonly Field[], tabID: string, label: string): Field[] {
  return fields.map(field => field.editor_tab?.id === tabID ? {...field, editor_tab: {...field.editor_tab, label}} : field);
}

/** Moves a whole tab set to the top or the left; its tabs share a placement. */
export function placeEditorTabs(fields: readonly Field[], groupID: string, placement: "top" | "left"): Field[] {
  return fields.map(field => field.editor_tab?.group_id === groupID ? {...field, editor_tab: {...field.editor_tab, placement}} : field);
}

/** Removes the tab starting at a sibling: its fields join the tab before it, as in ACF, or no tab. */
export function removeEditorTab(fields: readonly Field[], siblings: readonly Field[], index: number): Field[] {
  const previous = siblings[index - 1]?.editor_tab;
  return withTabs(fields, new Map(runAt(siblings, index).map(field => [field.id, previous ? {...previous} : undefined])));
}

/**
 * Starts a tab at a sibling. It covers the sibling and the rest of its run: the fields of the tab it
 * split, or the following fields without a tab. A tab next to a tab set joins that set.
 */
export function startEditorTab(fields: readonly Field[], siblings: readonly Field[], index: number, label: string, newID: () => string): Field[] {
  const current = siblings[index].editor_tab;
  const before = siblings[index - 1]?.editor_tab;
  const after = runAt(siblings, index).length + index < siblings.length ? siblings[runAt(siblings, index).length + index].editor_tab : undefined;
  const set = current ?? before ?? after;
  const tab: EditorTab = {group_id: set?.group_id ?? newID(), id: newID(), label, placement: set?.placement ?? "top"};
  return withTabs(fields, new Map(runAt(siblings, index).map(field => [field.id, tab])));
}
