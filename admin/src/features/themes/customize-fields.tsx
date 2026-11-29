// One form field per design token, typed by the token: a colour picker with its hex value, a length,
// a font stack with suggestions, or the options of a choice. Each field can return to the theme's
// own value.
import {useId} from "react";
import {useMessages} from "../../desk-language";
import {fontSuggestions, normalizeTokenValue, validTokenValue} from "./customize-model";
import type {ThemeToken} from "./themes-api";
import {themesMessages} from "./themes-messages";
import {SegmentedButtons} from "./ui/segmented-buttons";

export interface TokenFieldProps {
  token: ThemeToken;
  /** The base theme's value. */
  initial: string;
  value: string;
  onChange: (value: string) => void;
}

export function TokenField({token, initial, value, onChange}: TokenFieldProps) {
  const t = useMessages(themesMessages);
  const id = useId();
  const normalized = normalizeTokenValue(token, value);
  const valid = validTokenValue(token, normalized);
  const changed = normalized !== initial;
  const hint = `${id}-hint`;
  const describedBy = valid ? hint : `${hint} ${id}-problem`;
  const segmented = token.type === "choice" && (token.options?.length ?? 0) <= 4;
  return <div className={changed ? "ps-token-field is-changed" : "ps-token-field"} data-token={token.key}>
    {segmented ? <span className="ps-token-label">{token.label}</span> : <label htmlFor={id}>{token.label}</label>}
    <div className="ps-token-control">
      {token.type === "color" && <>
        <input type="color" aria-label={t("{label} colour picker", {label: token.label})} value={valid ? normalized : initial}
          onChange={event => onChange(event.target.value)}/>
        <input id={id} type="text" inputMode="text" spellCheck={false} maxLength={7} value={value} aria-invalid={!valid}
          aria-describedby={describedBy} onChange={event => onChange(event.target.value)}/>
      </>}
      {token.type === "length" && <input id={id} type="text" spellCheck={false} maxLength={12} value={value} aria-invalid={!valid}
        aria-describedby={describedBy} onChange={event => onChange(event.target.value)}/>}
      {token.type === "font" && <>
        <input id={id} type="text" spellCheck={false} maxLength={200} list={`${id}-fonts`} value={value} aria-invalid={!valid}
          aria-describedby={describedBy} onChange={event => onChange(event.target.value)}/>
        <datalist id={`${id}-fonts`}>{fontSuggestions.map(stack => <option key={stack} value={stack}/>)}</datalist>
      </>}
      {segmented
        ? <SegmentedButtons label={token.label} value={value} onChange={onChange}
          options={(token.options ?? []).map(option => ({value: option, label: option}))}/>
        : token.type === "choice" && <select id={id} value={value} aria-describedby={describedBy} onChange={event => onChange(event.target.value)}>
          {(token.options ?? []).map(option => <option key={option} value={option}>{option}</option>)}
        </select>}
      {changed && <button type="button" className="ps-token-reset"
        aria-label={t("Reset {label} to the theme's value", {label: token.label})} onClick={() => onChange(initial)}>{t("Reset")}</button>}
    </div>
    <p id={hint} className="ps-theme-muted"><code>--theme-{token.key}</code>{changed && <> · {t("Theme value: {value}", {value: initial})}</>}</p>
    {!valid && <p id={`${id}-problem`} className="ps-site-design-problem">{t(problemFor(token.type))}</p>}
  </div>;
}

function problemFor(type: ThemeToken["type"]) {
  switch (type) {
  case "color": return "Enter a colour as #rrggbb.";
  case "length": return "Enter a number with px, rem, em, ch, ex, vw, vh or %.";
  case "font": return "Enter font families separated by commas; quote names with spaces.";
  default: return "Choose one of the options.";
  }
}
