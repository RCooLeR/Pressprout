import {useEffect, useId, useMemo, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {TermFields} from "../../site-options";
import {suggestTermSlug} from "../../taxonomy-values";
import {addTranslation, deleteTerm, loadTermUsage, rootParent, saveTerm, termProblem} from "./term-api";
import type {Term, TermDeletion, TermLocalization} from "./term-api";
import {chosenUsage, deletionQuestion, deletionSummary} from "./term-delete";
import {TermAddresses} from "./term-addresses";
import {TermLanguages} from "./term-languages";
import {problemMessage} from "./term-problems";
import {parentChoices, subtreeOf} from "./term-tree";
import {archivePath, languageName, termArticlesHref, termListHref} from "./taxonomies";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {LanguageTabs, ScreenNotices} from "./taxonomy-screen-parts";
import type {ScreenNotice} from "./taxonomy-screen-parts";
import {useTermTranslations} from "./use-term-library";
import type {TermLibrary} from "./use-term-library";
import {TreeSelect} from "./ui/tree-select";

interface EditViewProps {
  taxonomy: TaxonomyDescriptor;
  termID: string;
  locale: string;
  siteLocales: readonly string[];
  library: TermLibrary;
  location: DeskLocation;
  notices: readonly ScreenNotice[];
  onNotices: (notices: ScreenNotice[]) => void;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  publicOrigin: string;
}

// The edit screen of one term in one language: its name, slug, parent and description in the
// settings form table, then its languages, archive addresses and fields in boxes below. A
// language the term lacks opens a form that adds the translation.
export function TermEditView(props: EditViewProps) {
  const {taxonomy, termID, locale, siteLocales, library, location, notices, onNotices} = props;
  const t = useMessages(taxonomiesMessages);
  const labels = useAdminPatternLabels();
  const texts = taxonomyTexts[taxonomy.key];
  const titleID = useId();
  const [revision, setRevision] = useState(0);
  const {translations, missing, problem} = useTermTranslations(termID, revision);
  const terms = library.terms(locale);
  const term = terms?.find(item => item.term_id === termID);
  const locales = useMemo(() => [...siteLocales, ...(translations ?? []).map(item => item.locale).filter(other => !siteLocales.includes(other))],
    [siteLocales, translations]);
  const absent = useMemo(() => new Set(translations ? locales.filter(other => !translations.some(item => item.locale === other)) : []), [locales, translations]);
  const listHref = termListHref(taxonomy, {locale});
  const refresh = () => { setRevision(previous => previous + 1); library.reload(); };

  let body;
  if (problem || library.problem) {
    body = <Notice tone="error"><p>{t("Could not load the terms.")} <span lang="en">{problem || library.problem}</span></p>
      <button type="button" className="rc-button" onClick={refresh}>{t("Retry")}</button></Notice>;
  } else if (missing) {
    body = <Notice tone="error">{t("This term no longer exists.")}</Notice>;
  } else if (!term && (!translations || library.pending)) {
    body = <p role="status" className="ps-term-none">{labels.listTable.loading}</p>;
  } else if (!term) {
    const source = translations?.[0];
    body = source && <TermTranslationForm key={`${termID}/${locale}`} {...props} source={source} titleID={titleID}
      onAdded={() => { onNotices([{tone: "success", text: t("Translation added."), at: location.href}]); refresh(); }}/>;
  } else {
    body = <TermEditForm key={`${termID}/${locale}`} {...props} term={term} translations={translations ?? [term]} locales={locales} titleID={titleID}
      onSaved={() => { onNotices([{tone: "success", text: t(texts.updated), at: location.href}]); refresh(); }}
      onDeleted={(changed, merged) => {
        onNotices([{tone: "success", text: merged ? t("Tags merged.") : [t(texts.deleted), deletionSummary(t, changed)].filter(Boolean).join(" "), at: listHref}]);
        library.reload();
        navigate(listHref, {force: true});
      }}
      onTranslated={() => { onNotices([{tone: "success", text: t("Translation added."), at: location.href}]); refresh(); }}/>;
  }
  return <main className="ps-main ps-terms ps-term-edit" id="main" data-taxonomy={taxonomy.key}>
    <p className="ps-term-back"><a href={listHref}>← {t(texts.back)}</a></p>
    <ScreenHeader title={<span id={titleID}>{t(texts.edit)}</span>}
      action={term ? {label: t("View archive"), href: new URL(archivePath(locale, taxonomy.key, term.slug), props.publicOrigin || window.location.origin).href} : undefined}>
      <LanguageTabs label={t("Term language")} locales={locales.includes(locale) ? locales : [...locales, locale]} current={locale} missing={absent}
        hrefFor={other => `${location.href.split("?")[0]}?${new URLSearchParams({locale: other})}`}/>
      <ScreenNotices notices={notices} location={location} dismissLabel={labels.dismiss} onDismiss={notice => onNotices(notices.filter(item => item !== notice))}/>
    </ScreenHeader>
    {body}
  </main>;
}

interface Draft {label: string; slug: string; description: string; parent: string}
const draftOf = (term: Term): Draft => ({label: term.label, slug: term.slug, description: term.description ?? "", parent: term.parent_id ?? ""});

function TermEditForm({taxonomy, term, translations, locales, library, onDirty, onBusy, publicOrigin, titleID, onSaved, onDeleted, onTranslated}: EditViewProps & {
  term: Term; translations: readonly Term[]; locales: readonly string[]; titleID: string;
  onSaved: () => void; onDeleted: (changed: TermDeletion, merged: boolean) => void; onTranslated: () => void;
}) {
  const t = useMessages(taxonomiesMessages);
  const labels = useAdminPatternLabels();
  const id = useId();
  const [baseline, setBaseline] = useState<Draft>(() => draftOf(term));
  const [draft, setDraft] = useState<Draft>(baseline);
  const [latest, setLatest] = useState<TermLocalization>();
  const [destination, setDestination] = useState("");
  const otherTags = term.kind === "tag" ? (library.terms(term.locale) ?? []).filter(item => item.term_id !== term.term_id) : [];
  const target = otherTags.find(item => item.term_id === destination);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<ReactNode>("");
  const [childBusy, setChildBusy] = useState(false);
  const [fieldsDirty, setFieldsDirty] = useState(false);
  const [languagesDirty, setLanguagesDirty] = useState(false);
  const dirty = (Object.keys(draft) as (keyof Draft)[]).some(key => draft[key] !== baseline[key]);
  useEffect(() => { onDirty(dirty || fieldsDirty || languagesDirty); }, [dirty, fieldsDirty, languagesDirty, onDirty]);
  useEffect(() => { onBusy(saving || childBusy); }, [saving, childBusy, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  const locale = term.locale;
  const language = languageName(locale);
  const locked = saving || childBusy;

  // The parent is shared by every language. One that has no name here is still offered under
  // its name in another language, so saving this language never drops it.
  const excluded = useMemo(() => subtreeOf(library.all, term.term_id), [library.all, term.term_id]);
  const choices = parentChoices(library.terms(locale) ?? [], locale, excluded)
    .map(row => ({value: row.term.term_id, label: row.term.label, depth: row.depth}));
  if (draft.parent && !choices.some(choice => choice.value === draft.parent)) {
    const parent = library.all.find(item => item.term_id === draft.parent);
    choices.unshift({value: draft.parent, label: t("{name} (not translated)", {name: parent?.label ?? draft.parent}), depth: 0});
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (locked || latest || !dirty || !draft.label.trim()) return;
    setSaving(true);
    setProblem("");
    try {
      const saved = await saveTerm({termID: term.term_id, kind: term.kind, locale, label: draft.label, slug: draft.slug || suggestTermSlug(draft.label),
        description: draft.description, parentID: draft.parent !== baseline.parent ? draft.parent : undefined,
        expected: {label: baseline.label, slug: baseline.slug, description: baseline.description,
          parent_id: draft.parent !== baseline.parent ? baseline.parent || rootParent : undefined}});
      const next = {...draftOf(saved), parent: saved.parent_id ?? ""};
      setBaseline(next);
      setDraft(next);
      onSaved();
    } catch (error) {
      const refused = termProblem(error);
      if (refused.kind === "changed") setLatest(refused.current);
      setProblem(problemMessage(t, refused));
    } finally {
      setSaving(false);
    }
  }

  async function remove(merge?: Term) {
    if (locked) return;
    setSaving(true);
    setProblem("");
    try {
      const usage = merge ? await loadTermUsage(term.term_id, locale) : await chosenUsage([term], locale);
      if (merge && !usage?.revision) {
        setProblem(t("Could not load the terms."));
        setSaving(false);
        return;
      }
      const question = merge && usage
        ? t("Merge “{source}” into “{target}” in {language}? Articles: {articles}. Schedules: {schedules}. Menu links: {links}. This removes the source tag and its archive addresses.", {
          source: baseline.label, target: merge.label, language, articles: usage.articles, schedules: usage.schedules, links: usage.menu_items})
        : deletionQuestion(t, [{label: baseline.label, kind: term.kind}], language, usage);
      if (!window.confirm(question)) {
        setSaving(false);
        return;
      }
      const changed = await deleteTerm(term.term_id, locale, {...baseline, parent_id: baseline.parent || rootParent},
        merge && usage?.revision ? {target: merge, revision: usage.revision} : undefined);
      onDirty(false);
      onDeleted(changed, !!merge);
    } catch (error) {
      const refused = termProblem(error);
      if (refused.kind === "changed") setLatest(refused.current);
      if (merge) library.reload();
      setProblem(merge && refused.kind !== "changed" ? t("Could not merge tags. Review the current tags and their usage before retrying.") : refused.kind === "in-use"
        ? <>{t("“{name}” stays: some articles could not get a revision without it (articles: {articles}). Edit them, then delete it again.",
          {name: baseline.label, articles: refused.articles})} <a href={termArticlesHref(term.term_id, locale)}>{t("Show these articles")}</a></>
        : problemMessage(t, refused));
      setSaving(false);
    }
  }

  const current = latest && {label: latest.label, slug: latest.slug, description: latest.description ?? "",
    parent: latest.parent_id === rootParent ? "" : latest.parent_id ?? baseline.parent};
  return <>
    {problem && <Notice tone="error">{problem}</Notice>}
    {current && <section className="ps-term-review" aria-labelledby={`${id}-review`}>
      <h2 id={`${id}-review`}>{t("Review the current term")}</h2>
      <dl>
        <dt>{t("Current name")}</dt><dd lang={locale}>{current.label}</dd>
        <dt>{t("Current slug")}</dt><dd><bdi>{current.slug}</bdi></dd>
        {taxonomy.hierarchical && latest?.parent_id && <><dt>{t("Current parent")}</dt><dd>{current.parent
          ? choices.find(choice => choice.value === current.parent)?.label ?? library.all.find(item => item.term_id === current.parent)?.label ?? current.parent
          : t("None")}</dd></>}
        {current.description && <><dt>{t("Current description")}</dt><dd lang={locale}>{current.description}</dd></>}
      </dl>
      <div className="ps-term-review-actions">
        <button type="button" className="rc-button rc-button-primary" onClick={() => {
          // Fields this operator did not touch take the saved values.
          const merged: Draft = {...draft,
            parent: draft.parent === baseline.parent ? current.parent : draft.parent,
            label: draft.label === baseline.label ? current.label : draft.label,
            slug: draft.slug === baseline.slug ? current.slug : draft.slug,
            description: draft.description === baseline.description ? current.description : draft.description};
          setBaseline({...baseline, ...current});
          setDraft(merged);
          setLatest(undefined);
          setProblem("");
        }}>{t("Keep my edits")}</button>
        <button type="button" className="rc-button" onClick={() => {
          const next = {...baseline, ...current};
          setBaseline(next);
          setDraft(next);
          setLatest(undefined);
          setProblem("");
        }}>{t("Use current term")}</button>
      </div>
    </section>}
    <section className="ps-term-form" aria-labelledby={titleID}>
      <form onSubmit={event => void save(event)}>
        <fieldset className="ps-term-fieldset" disabled={locked || !!latest}>
          <FormTable>
            <FormTableRow label={t("Name")} description={t("The name readers see in {language}.", {language})}>
              {control => <input {...control} className="rc-input" required lang={locale} value={draft.label} onChange={event => setDraft({...draft, label: event.target.value})}/>}
            </FormTableRow>
            <FormTableRow label={t("Slug")} description={t("After a slug change, the previous address redirects to the current archive.")}>
              {control => <input {...control} className="rc-input" required value={draft.slug} onChange={event => setDraft({...draft, slug: event.target.value})}/>}
            </FormTableRow>
            {taxonomy.hierarchical && <FormTableRow label={t("Parent category")} description={t("Shared by every language. This category and its subcategories cannot be chosen.")}>
              {control => <TreeSelect {...control} value={draft.parent} options={choices} noneLabel={t("None")} onChange={parent => setDraft({...draft, parent})}/>}
            </FormTableRow>}
            <FormTableRow label={t("Description")} description={t("Shown by themes that display it.")}>
              {control => <textarea {...control} className="rc-input" rows={5} maxLength={4000} lang={locale} value={draft.description}
                onChange={event => setDraft({...draft, description: event.target.value})}/>}
            </FormTableRow>
          </FormTable>
          <FormActions>
            <button type="submit" className="rc-button rc-button-primary" disabled={!dirty || !draft.label.trim()}>{saving ? t("Saving…") : t("Update")}</button>
            <button type="button" className="rc-button ps-term-delete" onClick={() => void remove()}>{t("Delete")}</button>
          </FormActions>
          {otherTags.length > 0 && <FormActions>
            <label>{t("Merge into")} <select className="rc-input" value={destination} onChange={e => setDestination(e.target.value)}>
              <option value="">{t("None")}</option>
              {otherTags.map(item => <option key={item.term_id} value={item.term_id}>{item.label} ({item.slug})</option>)}
            </select></label>
            <button type="button" className="rc-button" disabled={!target || dirty || fieldsDirty || languagesDirty}
              onClick={() => void remove(target)}>{t("Merge tags")}</button>
          </FormActions>}
        </fieldset>
      </form>
    </section>
    <div className="ps-term-boxes">
      <PostBox title={t("Languages")} labels={labels.postBox}>
        <TermLanguages taxonomy={taxonomy} termID={term.term_id} locale={locale} locales={locales} translations={translations}
          publicOrigin={publicOrigin} disabled={locked || dirty} onAdded={onTranslated} onDirty={setLanguagesDirty} onBusy={setChildBusy}/>
      </PostBox>
      <PostBox title={t("Archive addresses")} labels={labels.postBox}>
        <TermAddresses key={`${term.term_id}/${locale}/${baseline.slug}`} term={{...term, slug: baseline.slug}} publicOrigin={publicOrigin}
          disabled={locked || dirty} onBusy={setChildBusy} dismissLabel={labels.dismiss}/>
      </PostBox>
      <PostBox title={t("Term fields")} labels={labels.postBox}>
        <TermFields term={{term_id: term.term_id, kind: taxonomy.key, locale}} disabled={locked} onDirty={setFieldsDirty} onBusy={setChildBusy}/>
      </PostBox>
    </div>
  </>;
}

/** The edit screen of a language the term does not have yet: name, slug and description. */
function TermTranslationForm({termID, locale, source, titleID, onAdded, onDirty, onBusy}: EditViewProps & {
  source: Term; titleID: string; onAdded: () => void;
}) {
  const t = useMessages(taxonomiesMessages);
  const [draft, setDraft] = useState({label: "", slug: "", description: ""});
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState("");
  const dirty = Object.values(draft).some(Boolean);
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  const language = languageName(locale);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || !draft.label.trim()) return;
    setSaving(true);
    setProblem("");
    try {
      await addTranslation(termID, {locale, ...draft});
      onDirty(false);
      onAdded();
    } catch (error) {
      setProblem(problemMessage(t, termProblem(error)));
      setSaving(false);
    }
  }

  return <section className="ps-term-form" aria-labelledby={titleID}>
    <Notice tone="info">{t("“{name}” has no {language} translation yet.", {name: source.label, language})}</Notice>
    {problem && <Notice tone="error">{problem}</Notice>}
    <form onSubmit={event => void submit(event)}>
      <fieldset className="ps-term-fieldset" disabled={saving}>
        <FormTable>
          <FormTableRow label={t("Name")} description={t("The name readers see in {language}.", {language})}>
            {control => <input {...control} className="rc-input" required lang={locale} value={draft.label} onChange={event => setDraft({...draft, label: event.target.value})}/>}
          </FormTableRow>
          <FormTableRow label={t("Slug")} description={t("The last part of the archive address. Leave it empty to derive it from the name.")}>
            {control => <input {...control} className="rc-input" value={draft.slug} placeholder={suggestTermSlug(draft.label) || undefined}
              onChange={event => setDraft({...draft, slug: event.target.value})}/>}
          </FormTableRow>
          <FormTableRow label={t("Description")} description={t("Shown by themes that display it.")}>
            {control => <textarea {...control} className="rc-input" rows={5} maxLength={4000} lang={locale} value={draft.description}
              onChange={event => setDraft({...draft, description: event.target.value})}/>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="submit" className="rc-button rc-button-primary" disabled={!draft.label.trim()}>{saving ? t("Saving…") : t("Add translation")}</button>
        </FormActions>
      </fieldset>
    </form>
  </section>;
}
