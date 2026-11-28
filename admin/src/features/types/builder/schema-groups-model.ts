// Field groups of a content type's schema, as the builder edits them: each group is one box on
// the edit screen (ACF Pro field groups with ACF Extended's display options). A top-level field
// names its group; a field without one belongs to the first group, and sub-fields follow their
// parent. These helpers are pure so the builder and its tests share them.
import type {Field, SchemaFieldGroup} from "../../../api";
import {nilID, parentOf} from "./schema-model";

export const groupKeyPattern = /^[a-z][a-z0-9_-]{0,63}$/;
export const maxSchemaGroups = 64;
/** The key the desk gives the first group when a schema without groups gets its second one. */
export const firstGroupKey = "fields";

/** The group key a field shows in: its top-level ancestor's group, else the first group. */
export function groupOfField(field: Field, byID: ReadonlyMap<string, Field>, groups: readonly SchemaFieldGroup[]): string {
  if (!groups.length) return "";
  let top = field;
  for (let steps = 0; parentOf(top) !== nilID && steps < 64; steps++) {
    const parent = byID.get(parentOf(top));
    if (!parent) break;
    top = parent;
  }
  return top.group && groups.some(group => group.key === top.group) ? top.group : groups[0].key;
}

/** Fields in each group, in the schema's order; the groups keep their declared order. */
export function fieldsByGroup(fields: readonly Field[], groups: readonly SchemaFieldGroup[]) {
  const byID = new Map(fields.map(field => [field.id, field]));
  const sections = new Map(groups.map(group => [group.key, [] as Field[]]));
  for (const field of fields) sections.get(groupOfField(field, byID, groups))?.push(field);
  return sections;
}

function nextKey(groups: readonly SchemaFieldGroup[]) {
  const used = new Set(groups.map(group => group.key));
  for (let number = groups.length + 1; ; number++) {
    const key = `group-${number}`;
    if (!used.has(key)) return key;
  }
}

/** Adds a group at the end. A schema without groups first gets its implicit group as the first one. */
export function addSchemaGroup(groups: readonly SchemaFieldGroup[], title: string): SchemaFieldGroup[] {
  const current = groups.length ? [...groups] : [{key: firstGroupKey}];
  if (current.length >= maxSchemaGroups) return current;
  return [...current, {key: nextKey(current), title}];
}

/**
 * Removes a group. Its top-level fields move to the first remaining group; with one group left
 * the schema goes back to a single box (no groups).
 */
export function removeSchemaGroup(groups: readonly SchemaFieldGroup[], fields: readonly Field[], key: string) {
  const remaining = groups.filter(group => group.key !== key);
  const first = remaining[0]?.key;
  const keep = remaining.length > 1;
  const nextFields = fields.map(field => {
    if (field.group === undefined) return field;
    if (keep && field.group !== key && field.group !== first) return field;
    const {group: _removed, ...rest} = field;
    return rest as Field;
  });
  return {groups: keep ? remaining : [], fields: nextFields};
}

/** Moves a group in the declared order, which breaks ties and decides the first group. */
export function moveSchemaGroup(groups: readonly SchemaFieldGroup[], fields: readonly Field[], key: string, offset: number) {
  const from = groups.findIndex(group => group.key === key);
  const to = from + offset;
  if (from < 0 || to < 0 || to >= groups.length) return {groups: [...groups], fields: [...fields]};
  const oldFirst = groups[0].key;
  const next = [...groups];
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  // Keep every field in the box it was in: fields without a group followed the old first group.
  const newFirst = next[0].key;
  const nextFields = oldFirst === newFirst ? [...fields] : fields.map(field => {
    if (parentOf(field) !== nilID) return field;
    const group = field.group && groups.some(candidate => candidate.key === field.group) ? field.group : oldFirst;
    if (group === newFirst) {
      const {group: _first, ...rest} = field;
      return rest as Field;
    }
    return {...field, group};
  });
  return {groups: next, fields: nextFields};
}

/** Puts a top-level field in a group; the first group needs no name. */
export function assignFieldGroup(field: Field, key: string, groups: readonly SchemaFieldGroup[]): Field {
  const {group: _old, ...rest} = field;
  return key && groups.length && key !== groups[0].key ? {...rest, group: key} : rest as Field;
}

/** The first problem with the groups, as a builder message key, or "". */
export function schemaGroupsProblem(groups: readonly SchemaFieldGroup[]): "" | "Enter a group key of lowercase letters, digits, hyphens and underscores." | "Each field group needs its own key." {
  const keys = new Set<string>();
  for (const group of groups) {
    if (!groupKeyPattern.test(group.key)) return "Enter a group key of lowercase letters, digits, hyphens and underscores.";
    if (keys.has(group.key)) return "Each field group needs its own key.";
    keys.add(group.key);
  }
  return "";
}

/** Drops empty optional settings so an unchanged group saves as the server stores it. */
export function cleanSchemaGroups(groups: readonly SchemaFieldGroup[]): SchemaFieldGroup[] {
  return groups.map(group => {
    const clean: SchemaFieldGroup = {key: group.key};
    const title = group.title?.trim();
    if (title) clean.title = title;
    if (group.description?.trim()) clean.description = group.description;
    if (group.position && group.position !== "normal") clean.position = group.position;
    if (group.order) clean.order = group.order;
    if (group.collapsed) clean.collapsed = true;
    if (group.style === "seamless") clean.style = "seamless";
    if (group.label_placement === "left") clean.label_placement = "left";
    return clean;
  });
}
