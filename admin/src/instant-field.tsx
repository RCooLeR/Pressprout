import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const messages = defineMessages("instant-field", [
  "{label} (UTC)",
  "Exact timestamp",
]);

export function InstantField({label, value, required = true, disabled, onChange}: {
  label: string; value: string; required?: boolean; disabled: boolean; onChange: (value: string) => void;
}) {
  const t = useMessages(messages);
  const instant = new Date(value);
  const text = Number.isFinite(instant.getTime()) ? instant.toISOString().slice(0, 19) : "";
  // The native control edits whole UTC seconds. Keep the stored fractional
  // precision unless the author explicitly changes it in the exact value.
  const fraction = value.match(/T\d\d:\d\d:\d\d(\.\d+)/i)?.[1] ?? "";
  return <div className="ps-custom-field">
    <label>{t("{label} (UTC)", {label})}
      <input type="datetime-local" step="1" value={text} disabled={disabled} required={required}
        onChange={event => {
          const input = event.target;
          if (!input.value) { onChange(""); return; }
          const seconds = input.value.length === 16 ? input.value + ":00" : input.value;
          onChange(seconds + fraction + "Z");
        }}/>
    </label>
    <details><summary>{t("Exact timestamp")}</summary>
      <input aria-label={label} type="text" value={value} disabled={disabled}
        onChange={event => onChange(event.target.value)}/>
    </details>
  </div>;
}
