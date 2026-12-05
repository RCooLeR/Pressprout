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
