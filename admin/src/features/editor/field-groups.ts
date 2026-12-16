import type {Field, SchemaFieldGroup} from "../../api";

// Field groups shown as boxes on the edit screen, as ACF Pro shows its field groups as metaboxes.
// A type's schema may name its groups (title, position, order, collapsed, seamless style, label
// placement); a top-level field names its group and every field below it follows, so each box
// renders its fields with FieldsEditor unchanged. A schema without groups keeps one "Custom
// fields" box with the key "fields", the box the desk always had.

export type FieldGroupPosition = "normal" | "after_title" | "side";

export interface FieldGroup {
  /** Stable within the type; the box ID is `fields:<key>`. */
  key: string;
  /** The group's own title; undefined uses "Custom fields". */
  title?: string;
  position: FieldGroupPosition;
  collapsed: boolean;
  seamless: boolean;
  labelsLeft: boolean;
  fields: Field[];
}

export const defaultFieldGroupKey = "fields";
export const fieldGroupBoxID = (group: Pick<FieldGroup, "key">) => `fields:${group.key}`;

const root = "00000000-0000-0000-0000-000000000000";
const parentOf = (field: Field) => field.parent_id ?? root;

function fieldRoots(fields: readonly Field[]) {
  const byID = new Map(fields.map(field => [field.id, field]));
  return (field: Field) => {
    let current = field;
    for (let steps = 0; parentOf(current) !== root && steps < fields.length; steps++) {
      const parent = byID.get(parentOf(current));
      if (!parent) break;
      current = parent;
    }
    return current;
  };
}

/** Translation creation accepts only independently translated trees. */
export function translatedFields(fields: Field[]) {
  const rootOf = fieldRoots(fields);
  return fields.filter(field => (rootOf(field).translation_policy || "translated") === "translated");
}

/** The groups that have fields, ordered by position, then order, then the schema's order. */
export function fieldGroups(fields: readonly Field[], groups?: readonly SchemaFieldGroup[]): FieldGroup[] {
  if (!groups?.length) {
    return fields.length ? [{key: defaultFieldGroupKey, position: "normal", collapsed: false, seamless: false, labelsLeft: false, fields: [...fields]}] : [];
  }
  const rootOf = fieldRoots(fields);
  const known = new Set(groups.map(group => group.key));
  // A top-level field without a group, or naming a group that is gone, belongs to the first group.
  const topGroup = (field: Field) => field.group && known.has(field.group) ? field.group : groups[0].key;
  const members = new Map<string, Field[]>();
  for (const field of fields) {
    const key = topGroup(rootOf(field));
    members.set(key, [...(members.get(key) ?? []), field]);
  }
  const positions: FieldGroupPosition[] = ["after_title", "normal", "side"];
  return groups.map((group, index) => ({group, index}))
    .filter(({group}) => members.has(group.key))
    .sort((a, b) => positions.indexOf(a.group.position ?? "normal") - positions.indexOf(b.group.position ?? "normal") ||
      (a.group.order ?? 0) - (b.group.order ?? 0) || a.index - b.index)
    .map(({group}) => ({
      key: group.key, title: group.title || undefined, position: group.position ?? "normal", collapsed: !!group.collapsed,
      seamless: group.style === "seamless", labelsLeft: group.label_placement === "left", fields: members.get(group.key) ?? [],
    }));
}
