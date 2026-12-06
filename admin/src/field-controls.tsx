// Editing controls of the field types the redesigned builder added: a range slider with its number,
// and a link with an address, link text and a new-tab choice.
import {useEffect, useId, useState} from "react";
import type {FieldPresentation} from "./api";
import {useMessages} from "./desk-language";
import {fieldMessages} from "./custom-field-messages";

export function RangeField({label, presentation, value, disabled, update}: {
  label: string; presentation: FieldPresentation; value: string; disabled: boolean; update: (value: string) => void;
}) {
  const id = useId();
  const bounds = {min: presentation.range_min, max: presentation.range_max, step: presentation.range_step};
  return <div className="ps-field-range">
    <label htmlFor={id}>{label}</label>
    <div className="ps-range-row">
      <input id={id} type="range" {...bounds} value={value} disabled={disabled} onChange={event => update(event.target.value)}/>
      <input type="number" className="ps-range-number" aria-label={label} {...bounds} value={value} disabled={disabled} required
        onChange={event => { if (event.target.value !== "" && event.target.validity.valid) update(event.target.value); }}/>
      {presentation.append && <span className="ps-muted">{presentation.append}</span>}
    </div>
  </div>;
}

type Link = {url?: string; title?: string; target?: string};

/** A link stored as {url, title, target}; it is stored once it has an address, and null without one. */
export function LinkField({label, value, disabled, required, update}: {
  label: string; value: unknown; disabled: boolean; required: boolean; update: (value: unknown) => void;
}) {
  const t = useMessages(fieldMessages);
  const saved: Link = value && typeof value === "object" && !Array.isArray(value) ? value as Link : {};
  const [draft, setDraft] = useState<Link>(saved);
  useEffect(() => setDraft(saved), [saved.url, saved.title, saved.target]);
  const set = (changes: Link) => {
    const next = {...draft, ...changes};
    setDraft(next);
    if (!next.url) { update(null); return; }
    update({url: next.url, ...(next.title ? {title: next.title} : {}), ...(next.target === "_blank" ? {target: "_blank"} : {})});
  };
  return <fieldset className="ps-field ps-field-link"><legend>{label}</legend>
    <label>{t("Address")}<input inputMode="url" value={draft.url ?? ""} disabled={disabled} required={required}
      pattern="(https?://\S+|mailto:\S+|tel:\S+|/[^\/\s]\S*|/)" title={t("Enter a web address or a path on this site.")}
      onChange={event => set({url: event.target.value.trim() || undefined})}/></label>
    <label>{t("Link text")}<input value={draft.title ?? ""} maxLength={320} disabled={disabled}
      onChange={event => set({title: event.target.value || undefined})}/></label>
    <label className="ps-checkbox"><input type="checkbox" checked={draft.target === "_blank"} disabled={disabled}
      onChange={event => set({target: event.target.checked ? "_blank" : undefined})}/>{t("Open in a new tab")}</label>
  </fieldset>;
}
