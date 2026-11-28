import {useState} from "react";
import type {InputHTMLAttributes} from "react";

// A password input with a show/hide toggle and, for new passwords, a generate button. Generic:
// every text comes from the caller. Extraction candidate for @rcooler/react-ui.
export interface PasswordFieldLabels {show: string; hide: string; generate?: string;}

export function PasswordField({value, onChange, onGenerate, labels, className, ...input}: Omit<InputHTMLAttributes<HTMLInputElement>, "onChange" | "value" | "type"> & {
  value: string; onChange: (value: string) => void; onGenerate?: () => string; labels: PasswordFieldLabels;
}) {
  const [visible, setVisible] = useState(false);
  return <span className={["ps-password-field", className].filter(Boolean).join(" ")}>
    <input {...input} className="form-control" type={visible ? "text" : "password"} value={value} spellCheck={false}
      autoCapitalize="none" onChange={event => onChange(event.target.value)}/>
    <button type="button" className="rc-button" aria-pressed={visible} disabled={input.disabled} onClick={() => setVisible(!visible)}>
      {visible ? labels.hide : labels.show}
    </button>
    {onGenerate && labels.generate && <button type="button" className="rc-button" disabled={input.disabled} onClick={() => {
      onChange(onGenerate());
      setVisible(true);
    }}>{labels.generate}</button>}
  </span>;
}
