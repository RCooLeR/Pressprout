import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {suggestTermSlug} from "../../taxonomy-values";
import {addTranslation, termProblem} from "./term-api";
import type {Term} from "./term-api";
import {archivePath, languageName, termEditHref} from "./taxonomies";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages} from "./taxonomies-messages";
import {problemMessage} from "./term-problems";
import type {LocaleLabel} from "./ui/locale-label-fields";

// Every language of one term: its name, slug and archive, a link to edit it, and for a site
// language without a translation a row that adds one.
export function TermLanguages({taxonomy, termID, locale, locales, translations, publicOrigin, disabled, onAdded, onDirty, onBusy}: {
  taxonomy: TaxonomyDescriptor;
  termID: string;
  /** The language being edited. */
  locale: string;
  /** Every language to list: the site's and those the term has. */
  locales: readonly string[];
  translations: readonly Term[];
  publicOrigin: string;
  disabled: boolean;
  onAdded: (term: Term) => void;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(taxonomiesMessages);
  const [drafts, setDrafts] = useState<Record<string, LocaleLabel>>({});
  const [adding, setAdding] = useState("");
  const [problem, setProblem] = useState("");
  const byLocale = new Map(translations.map(term => [term.locale, term]));
  const dirty = Object.values(drafts).some(entry => entry.label || entry.slug);
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  async function add(target: string) {
    const draft = drafts[target];
    if (!draft?.label.trim() || adding) return;
    setAdding(target);
    onBusy(true);
    setProblem("");
    try {
      const created = await addTranslation(termID, {locale: target, label: draft.label, slug: draft.slug});
      setDrafts(previous => { const next = {...previous}; delete next[target]; return next; });
      onAdded(created);
    } catch (error) {
      setProblem(problemMessage(t, termProblem(error)));
    } finally {
      setAdding("");
      onBusy(false);
    }
  }

  return <div className="ps-term-translations">
    {problem && <Notice tone="error" inline>{problem}</Notice>}
    <div className="ps-term-table-scroll">
      <table className="ps-term-translation-table">
        <thead><tr>
          <th scope="col">{t("Language")}</th><th scope="col">{t("Name")}</th><th scope="col">{t("Slug")}</th>
          <th scope="col">{t("Archive")}</th><th scope="col"><span className="rc-visually-hidden">{t("Actions")}</span></th>
        </tr></thead>
        <tbody>{locales.map(other => {
          const term = byLocale.get(other);
          const name = languageName(other);
          if (term) {
            const path = archivePath(term.locale, term.kind, term.slug);
            return <tr key={other} className={other === locale ? "is-current" : undefined}>
              <th scope="row"><span lang={other}>{name}</span> <bdi className="ps-term-locale-code">{other}</bdi></th>
              <td lang={other}>{term.label}</td>
              <td><bdi>{term.slug}</bdi></td>
              <td><a href={new URL(path, publicOrigin || window.location.origin).href}>{path}</a></td>
              <td>{other === locale ? <span aria-current="true" className="ps-term-none">{t("Editing")}</span>
                : <a className="rc-button" href={termEditHref(taxonomy, termID, other)}
                  aria-label={t("Edit the {language} translation: {name}", {language: name, name: term.label})}>{t("Edit")}</a>}</td>
            </tr>;
          }
          const draft = drafts[other] ?? {label: "", slug: ""};
          const change = (value: LocaleLabel) => setDrafts(previous => ({...previous, [other]: value}));
          return <tr key={other} className="is-missing">
            <th scope="row"><span lang={other}>{name}</span> <bdi className="ps-term-locale-code">{other}</bdi></th>
            <td><input className="rc-input" lang={other} aria-label={t("Name in {language}", {language: name})} value={draft.label}
              disabled={disabled || !!adding} onChange={event => change({...draft, label: event.target.value})}/></td>
            <td><input className="rc-input" aria-label={t("Slug in {language}", {language: name})} value={draft.slug}
              placeholder={suggestTermSlug(draft.label) || undefined} disabled={disabled || !!adding}
              onChange={event => change({...draft, slug: event.target.value})}/></td>
            <td><span className="ps-term-none">{t("Not translated")}</span></td>
            <td><button type="button" className="rc-button" disabled={disabled || !!adding || !draft.label.trim()}
              aria-label={t("Add the {language} translation", {language: name})} onClick={() => void add(other)}>
              {adding === other ? t("Saving…") : t("Add translation")}</button></td>
          </tr>;
        })}</tbody>
      </table>
    </div>
  </div>;
}
