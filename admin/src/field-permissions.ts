import {canonicalJSON, parseJSON} from "./api";
import type {Field, TypeSchema} from "./api";

export const fieldRoot = "00000000-0000-0000-0000-000000000000";

export interface FieldValue {
  field_id: string; value_id: string; kind: string; state: string;
  parent_value_id?: string; row_id?: string; ordinal?: number; layout?: string;
  [name: string]: unknown;
}

export function parseFieldValues(document: string): FieldValue[] | null {
  try {
    const values = parseJSON(document);
    if (Array.isArray(values) && values.every(value => value && typeof value === "object" && typeof value.value_id === "string")) return values;
  } catch { /* Leave incomplete JSON with the raw editor. */ }
  return null;
}

export function restrictedFields(fields: Field[], role: string) {
  const restricted = new Set<string>();
  if (role === "admin") return restricted;
  const byID = new Map(fields.map(field => [field.id, field]));
  for (const field of fields) {
    let ancestor: Field | undefined = field;
    while (ancestor) {
      if (ancestor.edit_roles && !ancestor.edit_roles.includes(role)) {
        restricted.add(field.id);
        break;
      }
      ancestor = byID.get(ancestor.parent_id ?? fieldRoot);
    }
  }
  return restricted;
}

export function fieldPermissions(schema: TypeSchema | undefined, role: string) {
  const fields = schema?.definition.fields ?? [];
  return {
    fields,
    restricted: restrictedFields(fields, role),
    restrictedStructure: new Set(schema?.field_access?.restricted_structure ?? []),
    hidden: schema?.field_access?.hidden === true,
  };
}

export function protectedValues(values: FieldValue[], restricted: ReadonlySet<string>) {
  const byID = new Map(values.map(value => [value.value_id, value]));
  const protectedIDs = new Set<string>();
  for (const value of values) {
    if (!restricted.has(value.field_id)) continue;
    let ancestor: FieldValue | undefined = value;
    while (ancestor && !protectedIDs.has(ancestor.value_id)) {
      protectedIDs.add(ancestor.value_id);
      ancestor = byID.get(ancestor.parent_value_id ?? fieldRoot);
    }
  }
  return protectedIDs;
}

export function changesProtectedValues(before: string, after: string, permissions: ReturnType<typeof fieldPermissions>) {
  const {fields, hidden, restricted, restrictedStructure} = permissions;
  if ((!hidden && !restricted.size && !restrictedStructure.size) || before === after) return false;
  const prior = parseFieldValues(before);
  const next = parseFieldValues(after);
  if (!prior || !next) return true;
  if (hidden) {
    const visibleFields = new Set(fields.map(field => field.id));
    if (next.some(value => !visibleFields.has(value.field_id))) return true;
  }
  const structuralIDs = new Set(prior.filter(value => restrictedStructure.has(value.field_id)).map(value => value.value_id));
  const protectedState = (values: FieldValue[]) => {
    const protectedIDs = protectedValues(values, restricted);
    return Object.fromEntries(values.filter(value => protectedIDs.has(value.value_id) || structuralIDs.has(value.value_id)).map(value => [
      value.value_id,
      restricted.has(value.field_id) ? value : {
        field_id: value.field_id, state: value.state, kind: value.kind, parent_value_id: value.parent_value_id,
        row_id: value.row_id, layout: value.layout,
      },
    ]));
  };
  return canonicalJSON(protectedState(prior)) !== canonicalJSON(protectedState(next));
}
