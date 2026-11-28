import type {Field} from "../../api";

// Field groups shown as boxes under the editor, as ACF shows its groups. A type's schema is one
// list of fields today (an imported ACF group's fields are compiled into it), so a type has one
// group, titled "Custom fields". When schemas name their groups, each group becomes its own box
// here: its top-level fields with every field below them, so FieldsEditor renders it unchanged.

export interface FieldGroup {
  /** Stable within the type; the box ID is `fields:<key>`. */
  key: string;
  /** The group's own title; undefined uses "Custom fields". */
  title?: string;
  fields: Field[];
}

export const fieldGroupBoxID = (group: FieldGroup) => `fields:${group.key}`;

export function fieldGroups(fields: readonly Field[]): FieldGroup[] {
  return [{key: "fields", fields: [...fields]}];
}
