import {useId} from "react";

// A fieldset with one row per language: the language, then a label and a slug field. Used where a
// record is named in several languages at once, as when adding a term with its translations.
// Product-neutral: an extraction candidate for @rcooler/react-admin.

export interface LocaleLabel {
  label: string;
  slug: string;
}

export interface LocaleLabelFieldsProps {
  legend: string;
  help?: string;
  locales: readonly {locale: string; name: string}[];
  values: Readonly<Record<string, LocaleLabel>>;
  onChange: (locale: string, value: LocaleLabel) => void;
  /** Accessible names of the two fields of a row. */
  labelFor: (name: string) => string;
  slugFor: (name: string) => string;
  /** The slug a row gets when its slug field stays empty. */
  slugPlaceholder?: (label: string) => string;
  disabled?: boolean;
}

export function LocaleLabelFields({legend, help, locales, values, onChange, labelFor, slugFor, slugPlaceholder, disabled}: LocaleLabelFieldsProps) {
  const id = useId();
  if (!locales.length) return null;
  return <fieldset className="ps-locale-labels" disabled={disabled} aria-describedby={help ? `${id}-help` : undefined}>
    <legend>{legend}</legend>
    {help && <p className="ps-locale-labels-help" id={`${id}-help`}>{help}</p>}
    {locales.map(({locale, name}) => {
      const value = values[locale] ?? {label: "", slug: ""};
      return <div className="ps-locale-labels-row" key={locale}>
        <span className="ps-locale-labels-language"><span lang={locale}>{name}</span> <bdi>{locale}</bdi></span>
        <input className="rc-input" lang={locale} aria-label={labelFor(name)} value={value.label}
          onChange={event => onChange(locale, {...value, label: event.target.value})}/>
        <input className="rc-input" aria-label={slugFor(name)} value={value.slug}
          placeholder={slugPlaceholder?.(value.label) || undefined}
          onChange={event => onChange(locale, {...value, slug: event.target.value})}/>
      </div>;
    })}
  </fieldset>;
}
