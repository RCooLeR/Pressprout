// The field type catalogue of the field group builder, in the ACF vocabulary editors know
// ("Gallery", "Repeater", "True / False"), mapped onto Pressprout's stored field shape: a kind,
// an optional text or reference editor, choices, and container layouts. A type is a view of
// those stored properties, so an existing field's type follows from what was saved.
import type {Field} from "../../../api";

export type FieldTypeID =
  | "text" | "textarea" | "number" | "integer" | "price"
  | "wysiwyg" | "code" | "image" | "gallery" | "file"
  | "select" | "checkbox" | "true_false"
  | "post_object" | "relationship"
  | "date_picker" | "date_time_picker" | "color_picker"
  | "group" | "repeater" | "flexible_content" | "layout"
  | "json" | "reference_id" | "container";

export type FieldTypeCategory = "Basic" | "Content" | "Choice" | "Relational" | "Pickers" | "Layout" | "Advanced";

export interface FieldTypeDefinition {
  id: FieldTypeID;
  label: string;
  category: FieldTypeCategory;
  /** The stored properties this type sets; everything type-specific not listed is cleared. */
  shape: Partial<Field>;
  /** Containers hold sub-fields (or layouts, for flexible content). */
  container?: boolean;
  /** Private field groups (options pages, terms, profiles) take no references. */
  reference?: boolean;
}

export const fieldTypeCategories: readonly FieldTypeCategory[] = ["Basic", "Content", "Choice", "Relational", "Pickers", "Layout", "Advanced"];

export const fieldTypes: readonly FieldTypeDefinition[] = [
  {id: "text", label: "Text", category: "Basic", shape: {kind: "text"}},
  {id: "textarea", label: "Text area", category: "Basic", shape: {kind: "text", text_editor: "textarea"}},
  {id: "number", label: "Number", category: "Basic", shape: {kind: "decimal"}},
  {id: "integer", label: "Integer", category: "Basic", shape: {kind: "integer"}},
  {id: "price", label: "Price", category: "Basic", shape: {kind: "price"}},
  {id: "wysiwyg", label: "Rich text", category: "Content", shape: {kind: "text", text_editor: "html_source"}},
  {id: "code", label: "Code", category: "Content", shape: {kind: "text", text_editor: "code"}},
  {id: "image", label: "Image", category: "Content", shape: {kind: "reference", reference_editor: "image"}, reference: true},
  {id: "gallery", label: "Gallery", category: "Content", shape: {kind: "reference", reference_editor: "image", reference_list: true}, reference: true},
  {id: "file", label: "File", category: "Content", shape: {kind: "reference", reference_editor: "file"}, reference: true},
  {id: "select", label: "Select", category: "Choice", shape: {kind: "text", choices: []}},
  {id: "checkbox", label: "Checkbox", category: "Choice", shape: {kind: "json", choice_list: true, choices: []}},
  {id: "true_false", label: "True / False", category: "Choice", shape: {kind: "boolean"}},
  {id: "post_object", label: "Post object", category: "Relational", shape: {kind: "reference", reference_editor: "article"}, reference: true},
  {id: "relationship", label: "Relationship", category: "Relational", shape: {kind: "reference", reference_editor: "article", reference_list: true}, reference: true},
  {id: "date_picker", label: "Date picker", category: "Pickers", shape: {kind: "date"}},
  {id: "date_time_picker", label: "Date and time picker", category: "Pickers", shape: {kind: "instant"}},
  {id: "color_picker", label: "Color picker", category: "Pickers", shape: {kind: "text", text_editor: "color"}},
  {id: "group", label: "Group", category: "Layout", shape: {kind: "container", layout: "group"}, container: true},
  {id: "repeater", label: "Repeater", category: "Layout", shape: {kind: "container", layout: "repeater"}, container: true},
  {id: "flexible_content", label: "Flexible content", category: "Layout", shape: {kind: "container", layout: "flexible", one_layout: true}, container: true},
  {id: "layout", label: "Layout", category: "Layout", shape: {kind: "container", layout: "layout"}, container: true},
  {id: "json", label: "JSON", category: "Advanced", shape: {kind: "json"}},
  {id: "reference_id", label: "Reference ID", category: "Advanced", shape: {kind: "reference"}, reference: true},
  {id: "container", label: "Container", category: "Advanced", shape: {kind: "container"}, container: true},
];

const byID = new Map(fieldTypes.map(type => [type.id, type]));

export function fieldTypeDefinition(id: FieldTypeID): FieldTypeDefinition {
  return byID.get(id)!;
}

/** Every property a field type controls; changing the type resets them. */
const typedProperties = ["kind", "text_editor", "reference_editor", "reference_list", "choices", "choice_list", "layout", "one_layout",
  "min_rows", "max_rows", "layout_min_rows", "layout_max_rows", "max_length", "editor_default", "conditional_defaults", "searchable"] as const;

/** The type a stored field shows as. `pending` keeps a new field's chosen type while it has no choices yet. */
export function fieldTypeOf(field: Field, pending?: FieldTypeID): FieldTypeID {
  if (pending && pending !== "container" && matchesPending(field, pending)) return pending;
  switch (field.kind) {
    case "text":
      if (field.choices?.length) return "select";
      if (field.text_editor === "textarea") return "textarea";
      if (field.text_editor === "html_source") return "wysiwyg";
      if (field.text_editor === "code") return "code";
      if (field.text_editor === "color") return "color_picker";
      return "text";
    case "decimal": return "number";
    case "integer": return "integer";
    case "price": return "price";
    case "boolean": return "true_false";
    case "date": return "date_picker";
    case "instant": return "date_time_picker";
    case "json": return field.choice_list ? "checkbox" : "json";
    case "reference":
      if (field.reference_editor === "image") return field.reference_list ? "gallery" : "image";
      if (field.reference_editor === "article") return field.reference_list ? "relationship" : "post_object";
      if (field.reference_editor === "file") return "file";
      return "reference_id";
    case "container":
      if (field.one_layout) return "flexible_content";
      if (field.layout === "group") return "group";
      if (field.layout === "repeater") return "repeater";
      if (field.layout === "layout") return "layout";
      return "container";
  }
  return "json";
}

function matchesPending(field: Field, pending: FieldTypeID) {
  const shape = fieldTypeDefinition(pending).shape;
  return shape.kind === field.kind && (shape.text_editor ?? undefined) === (field.text_editor ?? undefined) &&
    !!shape.choice_list === !!field.choice_list && (shape.reference_editor ?? undefined) === (field.reference_editor ?? undefined) &&
    !!shape.reference_list === !!field.reference_list && !!shape.one_layout === !!field.one_layout &&
    (shape.layout ?? undefined) === (field.layout ?? undefined);
}

/** The field with a new type: type-specific properties are cleared, the type's shape applied. */
export function withFieldType(field: Field, id: FieldTypeID): Field {
  const next: Field = {...field};
  for (const property of typedProperties) delete next[property];
  Object.assign(next, fieldTypeDefinition(id).shape);
  if (id === "select" || id === "checkbox") next.choices = field.choices?.length ? field.choices : undefined;
  // References are never public on their own; galleries and lists opt in.
  if (next.kind === "reference" && !next.reference_list) delete next.public;
  return next;
}

/** The types a field may take in this place: layouts only inside flexible content, no references in private groups. */
export function availableFieldTypes(options: {insideFlexible: boolean; references: boolean}): FieldTypeDefinition[] {
  return fieldTypes.filter(type => {
    if (type.id === "container") return false;
    if (options.insideFlexible) return type.id === "layout";
    if (type.id === "layout") return false;
    return options.references || !type.reference;
  });
}

// Choices are edited as ACF does: one choice per line, "value : label", or a bare value that is
// also its label.
export function formatChoices(choices: readonly {value: string; label: string}[] | undefined): string {
  return (choices ?? []).map(choice => choice.label === choice.value ? choice.value : `${choice.value} : ${choice.label}`).join("\n");
}

export type ChoicesProblem = "" | "Use distinct choice values." | "Use at most 1,024 choices.";

export function parseChoices(text: string): {choices: {value: string; label: string}[]; problem: ChoicesProblem} {
  const choices: {value: string; label: string}[] = [];
  const seen = new Set<string>();
  let problem: ChoicesProblem = "";
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const separator = line.indexOf(" : ");
    const value = (separator < 0 ? line : line.slice(0, separator)).trim();
    const label = separator < 0 ? value : line.slice(separator + 3).trim();
    if (seen.has(value)) problem = "Use distinct choice values.";
    seen.add(value);
    choices.push({value, label});
  }
  if (choices.length > 1024) problem = "Use at most 1,024 choices.";
  return {choices, problem};
}
