// The field type catalogue of the field group builder, in the ACF vocabulary editors know
// ("Gallery", "Repeater", "True / False"), mapped onto Pressprout's stored field shape: a kind,
// an optional text or reference editor, choices, container layouts and the desk presentation
// (control and format). A type is a view of those stored properties, so an existing field's type
// follows from what was saved.
import type {Field, FieldPresentation} from "../../../api";

export type FieldTypeID =
  | "text" | "textarea" | "number" | "integer" | "price" | "range" | "email" | "url"
  | "wysiwyg" | "code" | "image" | "gallery" | "file" | "video"
  | "select" | "checkbox" | "radio" | "button_group" | "true_false"
  | "post_object" | "relationship" | "link"
  | "date_picker" | "date_time_picker" | "time_picker" | "color_picker"
  | "message" | "group" | "repeater" | "flexible_content" | "layout"
  | "json" | "reference_id" | "container";

export type FieldTypeCategory = "Basic" | "Content" | "Choice" | "Relational" | "Pickers" | "Layout" | "Advanced";

export interface FieldTypeDefinition {
  id: FieldTypeID;
  label: string;
  /** One line for the type picker. */
  description: string;
  category: FieldTypeCategory;
  /** The stored properties this type sets; everything type-specific not listed is cleared. */
  shape: Partial<Field>;
  /** Containers hold sub-fields (or layouts, for flexible content). */
  container?: boolean;
  /** Private field groups (options pages, terms, profiles) take no references. */
  reference?: boolean;
  /** Added with the redesigned builder; the picker marks it. */
  added?: boolean;
}

export const fieldTypeCategories: readonly FieldTypeCategory[] = ["Basic", "Content", "Choice", "Relational", "Pickers", "Layout", "Advanced"];

const range: FieldPresentation = {control: "range", range_min: "0", range_max: "100", range_step: "1"};

export const fieldTypes: readonly FieldTypeDefinition[] = [
  {id: "text", label: "Text", description: "A single line of text.", category: "Basic", shape: {kind: "text"}},
  {id: "textarea", label: "Text area", description: "Several lines of plain text.", category: "Basic", shape: {kind: "text", text_editor: "textarea"}},
  {id: "number", label: "Number", description: "A decimal number.", category: "Basic", shape: {kind: "decimal"}},
  {id: "integer", label: "Integer", description: "A whole number.", category: "Basic", shape: {kind: "integer"}},
  {id: "price", label: "Price", description: "An amount with a currency.", category: "Basic", shape: {kind: "price"}},
  {id: "range", label: "Range", description: "A number chosen with a slider between a minimum and a maximum.", category: "Basic", shape: {kind: "decimal", presentation: range}, added: true},
  {id: "email", label: "Email", description: "An email address, checked when saved.", category: "Basic", shape: {kind: "text", presentation: {format: "email"}}, added: true},
  {id: "url", label: "URL", description: "A web address or a path on this site, checked when saved.", category: "Basic", shape: {kind: "text", presentation: {format: "url"}}, added: true},
  {id: "wysiwyg", label: "Rich text", description: "Formatted text with the rich editor.", category: "Content", shape: {kind: "text", text_editor: "html_source"}},
  {id: "code", label: "Code", description: "Source code with syntax highlighting.", category: "Content", shape: {kind: "text", text_editor: "code"}},
  {id: "image", label: "Image", description: "One image version from the media library.", category: "Content", shape: {kind: "reference", reference_editor: "image"}, reference: true},
  {id: "gallery", label: "Gallery", description: "An ordered set of images.", category: "Content", shape: {kind: "reference", reference_editor: "image", reference_list: true}, reference: true},
  {id: "video", label: "Video", description: "One approved MP4 from the media library.", category: "Content", shape: {kind: "reference", reference_editor: "video"}, reference: true},
  {id: "file", label: "File", description: "One file version from the media library.", category: "Content", shape: {kind: "reference", reference_editor: "file"}, reference: true},
  {id: "select", label: "Select", description: "One choice from a dropdown.", category: "Choice", shape: {kind: "text", choices: []}},
  {id: "checkbox", label: "Checkbox", description: "Any number of choices.", category: "Choice", shape: {kind: "json", choice_list: true, choices: []}},
  {id: "radio", label: "Radio button", description: "One choice, every option visible.", category: "Choice", shape: {kind: "text", choices: [], presentation: {control: "radio"}}, added: true},
  {id: "button_group", label: "Button group", description: "One choice as a row of buttons.", category: "Choice", shape: {kind: "text", choices: [], presentation: {control: "button_group"}}, added: true},
  {id: "true_false", label: "True / False", description: "Yes or no, as a switch or a checkbox.", category: "Choice", shape: {kind: "boolean", presentation: {control: "switch"}}},
  {id: "post_object", label: "Post object", description: "One article or page.", category: "Relational", shape: {kind: "reference", reference_editor: "article"}, reference: true},
  {id: "relationship", label: "Relationship", description: "An ordered list of articles.", category: "Relational", shape: {kind: "reference", reference_editor: "article", reference_list: true}, reference: true},
  {id: "link", label: "Link", description: "An address with link text and an option to open it in a new tab.", category: "Relational", shape: {kind: "json", presentation: {format: "link"}}, added: true},
  {id: "date_picker", label: "Date picker", description: "A calendar date.", category: "Pickers", shape: {kind: "date"}},
  {id: "date_time_picker", label: "Date and time picker", description: "A moment in time.", category: "Pickers", shape: {kind: "instant"}},
  {id: "time_picker", label: "Time picker", description: "A time of day.", category: "Pickers", shape: {kind: "text", presentation: {format: "time"}}, added: true},
  {id: "color_picker", label: "Color picker", description: "A color value.", category: "Pickers", shape: {kind: "text", text_editor: "color"}},
  {id: "message", label: "Message", description: "Text for editors. It stores no value.", category: "Layout", shape: {kind: "text", presentation: {control: "message"}}, added: true},
  {id: "group", label: "Group", description: "Sub-fields shown together.", category: "Layout", shape: {kind: "container", layout: "group"}, container: true},
  {id: "repeater", label: "Repeater", description: "Rows of the same sub-fields.", category: "Layout", shape: {kind: "container", layout: "repeater"}, container: true},
  {id: "flexible_content", label: "Flexible content", description: "Rows chosen from several layouts: page modules.", category: "Layout", shape: {kind: "container", layout: "flexible", one_layout: true}, container: true},
  {id: "layout", label: "Layout", description: "One choice of a flexible content field.", category: "Layout", shape: {kind: "container", layout: "layout"}, container: true},
  {id: "json", label: "JSON", description: "Structured data for developers.", category: "Advanced", shape: {kind: "json"}},
  {id: "reference_id", label: "Reference ID", description: "A raw UUID reference.", category: "Advanced", shape: {kind: "reference"}, reference: true},
  {id: "container", label: "Container", description: "A container from an older schema.", category: "Advanced", shape: {kind: "container"}, container: true},
];

const byID = new Map(fieldTypes.map(type => [type.id, type]));

export function fieldTypeDefinition(id: FieldTypeID): FieldTypeDefinition {
  return byID.get(id)!;
}

/** Every property a field type controls; changing the type resets them. */
const typedProperties = ["kind", "text_editor", "reference_editor", "reference_list", "choices", "choice_list", "layout", "one_layout",
  "min_rows", "max_rows", "layout_min_rows", "layout_max_rows", "max_length", "editor_default", "conditional_defaults", "searchable"] as const;

/** The presentation settings that belong to a type; the width and tab-independent rest carry over. */
const typedPresentation = ["control", "format", "message", "range_min", "range_max", "range_step", "on_text", "off_text",
  "placeholder", "prepend", "append", "row_layout", "row_title", "button_label"] as const;

/** The type a stored field shows as. `pending` keeps a new field's chosen type while it has no choices yet. */
export function fieldTypeOf(field: Field, pending?: FieldTypeID): FieldTypeID {
  if (pending && pending !== "container" && matchesPending(field, pending)) return pending;
  const presentation = field.presentation ?? {};
  switch (field.kind) {
    case "text":
      if (presentation.control === "message") return "message";
      if (presentation.format === "email") return "email";
      if (presentation.format === "url") return "url";
      if (presentation.format === "time") return "time_picker";
      if (field.choices?.length || presentation.control === "radio" || presentation.control === "button_group") {
        if (presentation.control === "radio") return "radio";
        if (presentation.control === "button_group") return "button_group";
        return "select";
      }
      if (field.text_editor === "textarea") return "textarea";
      if (field.text_editor === "html_source") return "wysiwyg";
      if (field.text_editor === "code") return "code";
      if (field.text_editor === "color") return "color_picker";
      return "text";
    case "decimal": return presentation.control === "range" ? "range" : "number";
    case "integer": return presentation.control === "range" ? "range" : "integer";
    case "price": return "price";
    case "boolean": return "true_false";
    case "date": return "date_picker";
    case "instant": return "date_time_picker";
    case "json":
      if (presentation.format === "link") return "link";
      return field.choice_list ? "checkbox" : "json";
    case "reference":
      if (field.reference_editor === "image") return field.reference_list ? "gallery" : "image";
      if (field.reference_editor === "article") return field.reference_list ? "relationship" : "post_object";
      if (field.reference_editor === "video") return "video";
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
    (shape.layout ?? undefined) === (field.layout ?? undefined) &&
    (shape.presentation?.control ?? undefined) === (field.presentation?.control ?? undefined) &&
    (shape.presentation?.format ?? undefined) === (field.presentation?.format ?? undefined);
}

/** The field with a new type: type-specific properties are cleared, the type's shape applied. */
export function withFieldType(field: Field, id: FieldTypeID): Field {
  const next: Field = {...field};
  for (const property of typedProperties) delete next[property];
  const shape = fieldTypeDefinition(id).shape;
  const presentation: FieldPresentation = {...field.presentation};
  for (const property of typedPresentation) delete presentation[property];
  Object.assign(presentation, shape.presentation);
  Object.assign(next, shape);
  if (Object.keys(presentation).length) next.presentation = presentation;
  else delete next.presentation;
  if (id === "select" || id === "checkbox" || id === "radio" || id === "button_group") next.choices = field.choices?.length ? field.choices : undefined;
  // Only videos, galleries and article lists can opt into public rendering. Messages store nothing.
  if (next.kind === "reference" && !next.reference_list && next.reference_editor !== "video") {
    delete next.public;
    delete next.visibility;
  }
  if (id === "message") {
    for (const property of ["required", "required_to_publish", "public", "visibility", "filterable", "searchable", "translation_policy"] as const) delete next[property];
  }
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

/** Whether the type's values are typed into an input that takes a placeholder and decorations. */
export function decoratedInput(type: FieldTypeID) {
  return ["text", "number", "integer", "price", "email", "url"].includes(type);
}

/** Whether a field holds a value at all (messages and containers do not hold one value). */
export function holdsValue(type: FieldTypeID) {
  return type !== "message" && fieldTypeDefinition(type).container !== true;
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
