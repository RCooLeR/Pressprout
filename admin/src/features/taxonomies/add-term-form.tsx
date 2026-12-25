import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {suggestTermSlug} from "../../taxonomy-values";
import {addTranslation, saveTerm, termProblem} from "./term-api";
import type {Term} from "./term-api";
import {parentChoices} from "./term-tree";
import {languageName} from "./taxonomies";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {LocaleLabelFields} from "./ui/locale-label-fields";
import type {LocaleLabel} from "./ui/locale-label-fields";
import {TreeSelect} from "./ui/tree-select";
import {problemMessage} from "./term-problems";

interface Draft {label: string; slug: string; parent: string; description: string}
const blank: Draft = {label: "", slug: "", parent: "", description: ""};

// The left pane of a taxonomy screen: a new term in the shown language, with its parent and
// description, and optionally its names in the site's other languages.
export function AddTermForm({taxonomy, locale, otherLocales, terms, gardenID, onAdded, onDirty, onBusy}: {
  taxonomy: TaxonomyDescriptor;
  locale: string;
  otherLocales: readonly string[];
  /** The shown language's terms, for the parent choice. */
  terms: readonly Term[];
  gardenID?: string;
  /** A created term, and the languages whose translation the API refused. */
  onAdded: (term: Term, failed: string[]) => void;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(taxonomiesMessages);
  const texts = taxonomyTexts[taxonomy.key];
  const id = useId();
  const [draft, setDraft] = useState<Draft>(blank);
  const [translations, setTranslations] = useState<Record<string, LocaleLabel>>({});
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState("");
  const dirty = Object.values(draft).some(Boolean) || Object.values(translations).some(entry => entry.label || entry.slug);
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  const language = languageName(locale);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || !draft.label.trim()) return;
    setSaving(true);
    onBusy(true);
    setProblem("");
    try {
      const created = await saveTerm({gardenID, kind: taxonomy.key, locale, label: draft.label, slug: draft.slug,
        description: draft.description || undefined, parentID: draft.parent || undefined});
      const failed: string[] = [];
      for (const other of otherLocales) {
        const entry = translations[other];
        if (!entry?.label.trim()) continue;
        try {
          await addTranslation(created.term_id, {locale: other, label: entry.label, slug: entry.slug});
        } catch {
          failed.push(languageName(other));
        }
      }
      setDraft(blank);
      setTranslations({});
      onAdded(created, failed);
    } catch (error) {
      setProblem(problemMessage(t, termProblem(error)));
    } finally {
      setSaving(false);
      onBusy(false);
    }
  }

  const choices = parentChoices(terms, locale).map(row => ({value: row.term.term_id, label: row.term.label, depth: row.depth}));
  return <section className="ps-terms-add" aria-labelledby={`${id}-title`}>
    <h2 id={`${id}-title`}>{t(texts.addNew)}</h2>
    {problem && <Notice tone="error" inline>{problem}</Notice>}
    <form onSubmit={event => void submit(event)}>
      <fieldset className="ps-term-fieldset" disabled={saving}>
        <div className="ps-term-field">
          <label htmlFor={`${id}-name`}>{t("Name")}</label>
          <input id={`${id}-name`} className="rc-input" required lang={locale} value={draft.label} aria-describedby={`${id}-name-help`}
            onChange={event => setDraft({...draft, label: event.target.value})}/>
          <p className="ps-term-help" id={`${id}-name-help`}>{t("The name readers see in {language}.", {language})}</p>
        </div>
        <div className="ps-term-field">
          <label htmlFor={`${id}-slug`}>{t("Slug")}</label>
          <input id={`${id}-slug`} className="rc-input" value={draft.slug} placeholder={suggestTermSlug(draft.label) || undefined}
            aria-describedby={`${id}-slug-help`} onChange={event => setDraft({...draft, slug: event.target.value})}/>
          <p className="ps-term-help" id={`${id}-slug-help`}>{t("The last part of the archive address. Leave it empty to derive it from the name.")}</p>
        </div>
        {taxonomy.hierarchical && <div className="ps-term-field">
          <label htmlFor={`${id}-parent`}>{t("Parent category")}</label>
          <TreeSelect id={`${id}-parent`} value={draft.parent} options={choices} noneLabel={t("None")} aria-describedby={`${id}-parent-help`}
            onChange={parent => setDraft({...draft, parent})}/>
          <p className="ps-term-help" id={`${id}-parent-help`}>{t("Categories can form a hierarchy, like Soil › Compost. Tags cannot.")}</p>
        </div>}
        <div className="ps-term-field">
          <label htmlFor={`${id}-description`}>{t("Description")}</label>
          <textarea id={`${id}-description`} className="rc-input" rows={4} lang={locale} value={draft.description} maxLength={4000}
            aria-describedby={`${id}-description-help`} onChange={event => setDraft({...draft, description: event.target.value})}/>
          <p className="ps-term-help" id={`${id}-description-help`}>{t("Shown by themes that display it.")}</p>
        </div>
        <LocaleLabelFields legend={t("Other languages")} help={t("Optional. A language left empty can be added later.")}
          locales={otherLocales.map(other => ({locale: other, name: languageName(other)}))} values={translations}
          onChange={(other, value) => setTranslations(previous => ({...previous, [other]: value}))}
          labelFor={name => t("Name in {language}", {language: name})} slugFor={name => t("Slug in {language}", {language: name})}
          slugPlaceholder={suggestTermSlug}/>
        <button type="submit" className="rc-button rc-button-primary" disabled={!draft.label.trim()}>{saving ? t("Saving…") : t(texts.addNew)}</button>
      </fieldset>
    </form>
  </section>;
}
