// Small pieces of the article editor's field form: the line with a field's name and its clear
// button, and the rules that decide how much room a field takes and how its rows are laid out.
import type {ReactNode} from "react";
import type {Field} from "../../../api";

const clearPath = "M6 6l12 12M18 6L6 18";

/** A quiet × that empties an optional field; the field then has no value. */
export function ClearButton({label, onClick}: {label: string; onClick: () => void}) {
  return <button type="button" className="ps-cf-clear" aria-label={label} title={label} onClick={onClick}>
    <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <path d={clearPath}/>
    </svg>
  </button>;
}

/** The field's name above its control, the required mark, and the clear button at the end of the line. */
export function FieldHead({label, htmlFor, required, clear}: {
  label: string; htmlFor?: string; required?: boolean; clear?: ReactNode;
}) {
  // The mark sits beside the label, so the label's text stays exactly the field's name.
  const mark = required && <span className="ps-cf-required" aria-hidden="true">*</span>;
  return <div className="ps-cf-head">
    {htmlFor ? <label htmlFor={htmlFor}>{label}</label> : <span className="ps-cf-label">{label}</span>}{mark}
    {clear}
  </div>;
}

/** Image, video and file pickers are tiles: on a wide form several share a line. */
export function isTileField(field: Field) {
  return field.kind === "reference" && (field.reference_editor === "image" || field.reference_editor === "video" || field.reference_editor === "file") &&
    (!field.reference_list || field.max_rows === 1);
}

/** A control that fits on one line beside others in a table row of a repeater. */
function simpleSubField(field: Field) {
  return field.kind !== "container" && !field.reference_list && !field.reference_editor && !field.conditions?.length &&
    field.text_editor !== "html_source" && field.text_editor !== "code" && field.presentation?.format !== "link" &&
    field.presentation?.control !== "message" && field.presentation?.control !== "range" && field.kind !== "instant";
}

/**
 * Whether a repeater's rows are table lines rather than blocks that open and close. The field
 * author decides with the row layout; without a choice, a repeater of up to three simple fields,
 * such as paragraphs or label and address pairs, is drawn as lines.
 */
export function inlineRows(field: Field, subFields: readonly Field[]) {
  const layout = field.presentation?.row_layout;
  if (layout === "table") return true;
  if (layout) return false;
  return field.layout === "repeater" && subFields.length > 0 && subFields.length <= 3 && subFields.every(simpleSubField);
}

/** Plain text of a value for a row's title: markup removed, spaces collapsed, at most 120 characters. */
export function summaryText(raw: string | undefined) {
  return raw?.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim().slice(0, 120) || undefined;
}
