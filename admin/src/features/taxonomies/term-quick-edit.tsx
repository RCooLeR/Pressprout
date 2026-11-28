import {useEffect, useId, useState} from "react";
import type {FormEvent, KeyboardEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {saveTerm, termProblem} from "./term-api";
import type {Term} from "./term-api";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {problemMessage} from "./term-problems";

// Quick edit: the name and slug of one row, edited in place. Escape or Cancel closes it.
export function TermQuickEdit({taxonomy, term, onCancel, onSaved, onDirty, onBusy}: {
  taxonomy: TaxonomyDescriptor;
  term: Term;
  onCancel: () => void;
  onSaved: (term: Term) => void;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(taxonomiesMessages);
  const id = useId();
  const [label, setLabel] = useState(term.label);
  const [slug, setSlug] = useState(term.slug);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState("");
  const dirty = label !== term.label || slug !== term.slug;
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || !label.trim()) return;
    if (!dirty) { onCancel(); return; }
    setSaving(true);
    onBusy(true);
    setProblem("");
    try {
      onSaved(await saveTerm({termID: term.term_id, kind: term.kind, locale: term.locale, label, slug,
        expected: {label: term.label, slug: term.slug}}));
    } catch (error) {
      setProblem(problemMessage(t, termProblem(error)));
    } finally {
      setSaving(false);
      onBusy(false);
    }
  }

  const escape = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key === "Escape" && !saving) { event.preventDefault(); onCancel(); }
  };
  return <form className="ps-term-quick-edit" aria-labelledby={`${id}-legend`} onSubmit={event => void submit(event)} onKeyDown={escape}>
    <fieldset className="ps-term-fieldset" disabled={saving}>
      <legend id={`${id}-legend`}>{t("Quick edit {name}", {name: term.label})}</legend>
      <div className="ps-term-quick-fields">
        <label>{t("Name")}<input className="rc-input" required autoFocus lang={term.locale} value={label} onChange={event => setLabel(event.target.value)}/></label>
        <label>{t("Slug")}<input className="rc-input" required value={slug} onChange={event => setSlug(event.target.value)}/></label>
      </div>
      {problem && <Notice tone="error" inline>{problem}</Notice>}
      <div className="ps-term-quick-actions">
        <button type="submit" className="rc-button rc-button-primary">{saving ? t("Saving…") : t(taxonomyTexts[taxonomy.key].quickUpdate)}</button>
        <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
      </div>
    </fieldset>
  </form>;
}
