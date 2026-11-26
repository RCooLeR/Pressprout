import {useId} from "react";
import type {Field} from "./api";
import {move} from "./blocks";
import {translateMessage, useDeskLanguage, useMessages} from "./desk-language";
import type {DeskLocale} from "./desk-language";
import {ColorField, colorIssue, colorMessages, validHexColor} from "./color-field";

type EditorDefault = Field["editor_default"];
type Choice = NonNullable<Field["choices"]>[number];

const messages = {
  ...colorMessages,
  "Enter valid text without null characters.": "Введіть дійсний текст без нульових символів.",
  "Use at most {limit} characters.": "Максимальна кількість символів — {limit}.",
  "Choose an available value.": "Виберіть доступне значення.",
  "This value exceeds 4096 UTF-8 bytes.": "Це значення перевищує 4096 байтів UTF-8.",
  "Each default item must have a different value.": "Елементи за замовчуванням повинні мати різні значення.",
  "Unavailable value: {value}": "Недоступне значення: {value}",
  "(Empty)": "(Порожньо)",
  "Default item {index}": "Елемент за замовчуванням {index}",
  "Move default item {index} up": "Перемістити елемент {index} вгору",
  "Move default item {index} down": "Перемістити елемент {index} вниз",
  "Remove default item {index}": "Видалити елемент {index}",
  "Add default item": "Додати елемент за замовчуванням",
  "Use editor default": "Використовувати значення за замовчуванням",
  "Default value": "Значення за замовчуванням",
  "Unchecked": "Не позначено",
  "Checked": "Позначено",
};

export function translateEditorDefaultProblem(locale: DeskLocale, problem: string) {
  const limit = /^Use at most (.+) characters\.$/.exec(problem)?.[1];
  if (limit) return translateMessage(locale, messages, "Use at most {limit} characters.", {limit});
  return Object.hasOwn(messages, problem) ? translateMessage(locale, messages, problem as keyof typeof messages) : problem;
}

function textProblem(value: string, maxLength?: number) {
  if (/[\0\p{Cs}]/u.test(value)) return "Enter valid text without null characters.";
  if (maxLength && Array.from(value).length > maxLength) return `Use at most ${maxLength} characters.`;
  return "";
}

function choiceProblem(value: string, choices?: Choice[]) {
  return choices?.length && !choices.some(choice => choice.value === value) ? "Choose an available value." : "";
}

function listItemProblem(value: string, maxLength: number | undefined, duplicate: boolean) {
  return textProblem(value, maxLength) ||
    (new TextEncoder().encode(value).length > 4096 ? "This value exceeds 4096 UTF-8 bytes." : "") ||
    (duplicate ? "Each default item must have a different value." : "");
}

/** Validate defaults when their individual controls may be on another page. */
export function editorDefaultProblem(field: Field) {
  const value = field.editor_default;
  if (typeof value === "string") return (field.text_editor === "color" && !validHexColor(value) ? colorIssue : "") ||
    choiceProblem(value, field.choices) || textProblem(value, field.max_length);
  if (Array.isArray(value)) {
    const seen = new Set<string>();
    for (const item of value) {
      const problem = choiceProblem(item, field.choices) || listItemProblem(item, field.max_length, seen.has(item));
      if (problem) return problem;
      seen.add(item);
    }
  }
  return "";
}

function TokenInput({label, value, choices, disabled, used = [], problem, update, rows = 1}: {
  label: string; value: string; choices?: Choice[]; disabled: boolean; used?: string[];
  problem: string; update: (value: string) => void; rows?: number;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(messages);
  const messageID = useId();
  const choiceIndex = choices?.findIndex(choice => choice.value === value) ?? -1;
  const error = translateEditorDefaultProblem(locale, choiceProblem(value, choices) || problem);
  const validation = {"aria-invalid": !!error, "aria-describedby": error ? messageID : undefined};
  return <div>
    <label>{label}{choices?.length
      ? <select aria-label={label} value={choiceIndex < 0 ? "" : String(choiceIndex)} disabled={disabled} {...validation}
        ref={control => control?.setCustomValidity(error)} onChange={event => update(choices[Number(event.target.value)].value)}>
        {choiceIndex < 0 && <option value="" disabled>{t("Unavailable value: {value}", {value:value || t("(Empty)")})}</option>}
        {choices.map((choice, index) => <option key={choice.value} value={index}
          disabled={choice.value !== value && used.includes(choice.value)}>{choice.label || choice.value || t("(Empty)")}</option>)}
      </select>
      : <textarea aria-label={label} rows={rows} value={value} disabled={disabled} {...validation}
        ref={control => control?.setCustomValidity(error)} onChange={event => update(event.target.value)} />}</label>
    {error && <p id={messageID} className="ps-muted">{error}</p>}
  </div>;
}

function DefaultItems({field, items, disabled, update}: {
  field: Field; items: string[]; disabled: boolean; update: (items: string[]) => void;
}) {
  const t = useMessages(messages);
  const options = field.choices?.length ? field.choices : undefined;
  const available = options?.find(choice => !items.includes(choice.value));
  const counts = new Map<string, number>();
  for (const item of items) counts.set(item, (counts.get(item) ?? 0) + 1);
  return <>
    {items.map((item, index) => {
      const position = {index:index + 1};
      const label = t("Default item {index}", position);
      const problem = listItemProblem(item, field.max_length, (counts.get(item) ?? 0) > 1);
      return <div key={index} className="ps-form-row">
        <TokenInput label={label} value={item} disabled={disabled} choices={options} used={items} problem={problem}
          update={value => update(items.map((previous, offset) => offset === index ? value : previous))} />
        <div className="ps-actions">
          <button type="button" aria-label={t("Move default item {index} up", position)} disabled={disabled || index === 0}
            onClick={() => update(move(items, index, index - 1))}>↑</button>
          <button type="button" aria-label={t("Move default item {index} down", position)} disabled={disabled || index === items.length - 1}
            onClick={() => update(move(items, index, index + 1))}>↓</button>
          <button type="button" disabled={disabled} onClick={() => update(items.filter((_, offset) => offset !== index))}>
            {t("Remove default item {index}", position)}
          </button>
        </div>
      </div>;
    })}
    <button type="button" disabled={disabled || items.length >= 1024 || (!!options && !available)}
      onClick={() => update([...items, available?.value ?? ""])}>{t("Add default item")}</button>
  </>;
}

/** Starting value for a newly enabled static or conditional editor default. */
export function initialEditorDefault(field: Field): EditorDefault {
  if (field.kind === "json" && field.choice_list) return [];
  if (field.kind === "boolean") return false;
  if (field.text_editor === "color") return "#000000";
  if (field.kind === "text") return field.choices?.[0]?.value ?? "";
}

export function FieldDefaultEditor({field, disabled, explicit = false, update}: {
  field: Field; disabled: boolean; explicit?: boolean; update: (value: EditorDefault) => void;
}) {
  const t = useMessages(messages);
  const initial = initialEditorDefault(field);
  if (initial === undefined) return null;
  const value = field.editor_default;
  return <div className="ps-custom-field">
    {!explicit && <label className="ps-checkbox"><input type="checkbox" checked={value !== undefined} disabled={disabled}
      onChange={event => update(event.target.checked ? initial : undefined)} /> {t("Use editor default")}</label>}
    {Array.isArray(value) && <DefaultItems field={field} items={value} disabled={disabled} update={update} />}
    {typeof value === "boolean" && <label>{t("Default value")}<select aria-label={t("Default value")} value={String(value)} disabled={disabled}
      onChange={event => update(event.target.value === "true")}>
      <option value="false">{t("Unchecked")}</option><option value="true">{t("Checked")}</option>
    </select></label>}
    {typeof value === "string" && (field.text_editor === "color"
      ? <ColorField label={t("Default value")} value={value} required disabled={disabled} update={update}/>
      : <TokenInput label={t("Default value")} value={value} choices={field.choices} disabled={disabled}
        problem={textProblem(value, field.max_length)} rows={field.text_editor ? 3 : 1} update={update}/>)}
  </div>;
}
