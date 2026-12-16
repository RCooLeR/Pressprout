import type {ReactNode} from "react";
import {useDeskLanguage} from "./desk-language";
import {useSiteLocales} from "./hooks/use-site-locales";

/** A language's name in the desk language with its tag, such as "англійська (en)". */
export function languageLabel(tag: string, deskLocale: string): string {
  try {
    const name = new Intl.DisplayNames([deskLocale], {type: "language"}).of(tag);
    return name && name.toLowerCase() !== tag.toLowerCase() ? `${name} (${tag})` : tag;
  } catch {
    return tag;
  }
}

/**
 * Chooses one of the site's reader languages (Settings › Reading) by name instead of a typed tag.
 * `anyLabel` adds a first choice with the empty value, such as "All languages". A current value the
 * site no longer lists stays selectable, so saving never drops it. Until the site's languages are
 * known (or when the reader may not list them) it falls back to a text field for the tag.
 */
export function SiteLanguageSelect({value, onChange, anyLabel, excluded, id, className, required, disabled, label, describedBy, form, children}: {
  value: string;
  onChange: (tag: string) => void;
  anyLabel?: string;
  excluded?: ReadonlySet<string>;
  id?: string;
  className?: string;
  required?: boolean;
  disabled?: boolean;
  /** The accessible name when no <label> names the control. */
  label?: string;
  describedBy?: string;
  /** The id of the form the control belongs to, when it sits outside it. */
  form?: string;
  /** Extra options after the languages. */
  children?: ReactNode;
}) {
  const {locale} = useDeskLanguage();
  const siteLocales = useSiteLocales();
  if (!siteLocales.length) {
    return <input id={id} form={form} className={className ?? "form-control"} value={value} required={required} disabled={disabled}
      aria-label={label} aria-describedby={describedBy} maxLength={35} lang="en" autoCapitalize="none" spellCheck={false}
      onChange={event => onChange(event.target.value)}/>;
  }
  const tags = (!value || siteLocales.includes(value) ? siteLocales : [...siteLocales, value])
    .filter(tag => !excluded?.has(tag.toLowerCase()));
  return <select id={id} form={form} className={className ?? "form-select"} value={value} required={required} disabled={disabled}
    aria-label={label} aria-describedby={describedBy} onChange={event => onChange(event.target.value)}>
    {anyLabel !== undefined && <option value="">{anyLabel}</option>}
    {tags.map(tag => <option key={tag} value={tag}>{languageLabel(tag, locale)}</option>)}
    {children}
  </select>;
}
