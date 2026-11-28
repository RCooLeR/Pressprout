import {useId} from "react";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const hexColor = /^#[0-9a-fA-F]{6}$/;
export const validHexColor = (value:string) => value.length === 7 && hexColor.test(value);
export const colorIssue = "Enter a six-digit hex color, such as #336699.";
export const colorMessages = defineMessages({
  [colorIssue]:"Введіть шістнадцятковий колір із шести цифр, наприклад #336699.",
  "Choose color for {label}":"Вибрати колір для поля «{label}»",
} as const, {pl: {
  [colorIssue]: "Wpisz sześciocyfrowy kolor szesnastkowy, np. #336699.",
  "Choose color for {label}": "Wybierz kolor pola „{label}”",
}});

export function ColorField({label,value,required,disabled,update}: {
  label:string; value:string; required:boolean; disabled:boolean; update:(value:string)=>void;
}) {
  const t = useMessages(colorMessages);
  const messageID = useId();
  const valid = validHexColor(value);
  const invalid = !valid && (required || value !== "");
  return <div className="ps-custom-field ps-color-field">
    <label>{label}<input type="text" value={value} autoCapitalize="off" spellCheck={false} disabled={disabled}
      required={required} pattern="#[0-9a-fA-F]{6}" placeholder="#336699" aria-invalid={invalid}
      aria-describedby={messageID} onChange={event=>update(event.target.value)}/></label>
    <input type="color" aria-label={t("Choose color for {label}",{label})} disabled={disabled}
      value={valid ? value.toLowerCase() : "#000000"} onChange={event=>update(event.target.value)}/>
    <p id={messageID} className="ps-muted">{t(colorIssue)}</p>
  </div>;
}
