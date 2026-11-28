import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "./api";
import {useMessages} from "./desk-language";
import {TermFields} from "./site-options";
import {taxonomyMessages} from "./taxonomy-messages";
import {suggestTermSlug} from "./taxonomy-values";

type Kind = "category" | "tag";
interface Term {
  term_id: string;
  locale: string;
  kind: Kind;
  label: string;
  slug: string;
}
type TermDraft = Omit<Term, "locale">;
type Localization = Pick<Term, "label" | "slug">;
type TranslationDraft = Localization & {locale: string};
interface Page<T> {items: T[]; next?: string;}

const blankTerm: TermDraft = {term_id: "", kind: "category", label: "", slug: ""};
const termsEndpoint = "/taxonomy/terms";
const termKind = (kind: Kind) => kind === "category" ? "Category" : "Tag";
const archivePath = (locale: string, kind: Kind, slug: string) =>
  `/_pressprout/terms/${encodeURIComponent(locale)}/${kind}/${encodeURIComponent(slug)}`;
const messages = taxonomyMessages;

function useTaxonomyPage<T>(endpoint: string, locale?: string, search = "") {
  const [page, setPage] = useState<Page<T>>({items: []});
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const active = useRef<AbortController | null>(null);

  async function load(after = "") {
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setPending(true); setProblem("");
    if (!after) setPage({items: []});
    const query = new URLSearchParams({limit: "50"});
    if (locale !== undefined) query.set("locale", locale);
    if (after) query.set("after", after);
    try {
      let cursor = after;
      do {
        if (cursor) query.set("after", cursor); else query.delete("after");
        const result = await api<Page<T>>(`${endpoint}?${query}`, "GET", undefined, undefined, request.signal);
        if (request.signal.aborted) return;
        const append = !!cursor;
        setPage(previous => append ? {...result, items: [...previous.items, ...result.items]} : result);
        cursor = result.next ?? "";
      } while (search.trim() && cursor && !request.signal.aborted);
    } catch (error) {
      if (!request.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  }

  useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, [endpoint, locale, search]);
  return {page, pending, problem, refresh: () => void load(), more: () => void load(page.next)};
}

export function TaxonomyManagement({publicOrigin, onDirty, onBusy}: {
  publicOrigin: string;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(messages);
  const [locale, setLocale] = useState("en");
  const [queryLocale, setQueryLocale] = useState(locale);
  const [search, setSearch] = useState("");
  const [kindFilter, setKindFilter] = useState<Kind | "">("");
  const [saved, setSaved] = useState<Term>();
  const [latest, setLatest] = useState<Localization>();
  const [draft, setDraft] = useState<TermDraft>(blankTerm);
  const [translation, setTranslation] = useState<TranslationDraft>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [aliasBusy, setAliasBusy] = useState(false);
  const [fieldsDirty, setFieldsDirty] = useState(false);
  const [fieldsBusy, setFieldsBusy] = useState(false);
  const listing = useTaxonomyPage<Term>(termsEndpoint, locale, search);
  const visibleTerms = listing.page.items.filter(term => (!kindFilter || term.kind === kindFilter) &&
    `${term.label} ${term.slug}`.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  const baseline = saved ?? blankTerm;
  const dirty = draft.kind !== baseline.kind || draft.label !== baseline.label || draft.slug !== baseline.slug;
  const translationDirty = !!translation && !!(translation.locale || translation.label || translation.slug);
  const locked = busy || aliasBusy || fieldsBusy;
  useEffect(() => {onDirty(dirty || translationDirty || fieldsDirty); return () => onDirty(false);},
    [dirty, translationDirty, fieldsDirty, onDirty]);
  useEffect(() => {onBusy(locked); return () => onBusy(false);}, [locked, onBusy]);

  function open(term?: Term) {
    setSaved(term);
    setDraft(term ?? blankTerm);
    setTranslation(undefined);
    setLatest(undefined);
    setProblem(""); setMessage("");
  }

  function mayLeave() {
    return !locked && ((!dirty && !translationDirty && !fieldsDirty) || window.confirm(t("Discard unsaved changes to this term?")));
  }

  function openLocalization(term: Term) {
    setLocale(term.locale);
    setQueryLocale(term.locale);
    open(term);
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (locked || latest || translationDirty || !dirty) return;
    setBusy(true); setProblem(""); setMessage("");
    try {
      const updated = await api<Term>(termsEndpoint, "POST", {...draft, locale: saved?.locale ?? locale,
        term_id: draft.term_id || undefined, slug: encodeURIComponent(draft.slug.trim() || suggestTermSlug(draft.label)),
        expected: saved ? {label: saved.label, slug: saved.slug} : undefined});
      open(updated);
      setMessage(saved ? "Term updated." : "Term created.");
      listing.refresh();
    } catch (error) {
      const conflict = error instanceof APIError && error.status === 409
        ? error.payload as {type?: string; current?: Localization} | null : null;
      if (conflict?.type === "urn:pressprout:problem:taxonomy-localization-changed") setLatest(conflict.current);
      setProblem(errorText(error));
    }
    finally { setBusy(false); }
  }

  return <main className="ps-main ps-types ps-taxonomy" id="main">
    <div className="ps-page-heading"><div><h1>{t("Categories and tags")}</h1><p className="ps-muted">{t("Use categories for broad topics and tags for specific details. Each term has its own public archive.")}</p></div></div>
    <div className="ps-taxonomy-layout row g-4">
    <section className="ps-taxonomy-editor col-lg-4 card border-0 bg-transparent" aria-labelledby="taxonomy-edit">
      <h2 className="h5" id="taxonomy-edit">{saved ? saved.kind === "category" ? t("Edit category") : t("Edit tag") : t("New term")}</h2>
      {problem && <p className="ps-notice" role="alert">{problem}</p>}
      {message && <p className="ps-notice ps-success" role="status">{message}</p>}
      {latest && saved && <section className="ps-notice" aria-labelledby="taxonomy-conflict">
        <h3 id="taxonomy-conflict">Review the current term</h3>
        <dl><dt>Current label</dt><dd>{latest.label}</dd><dt>Current archive slug</dt><dd>{latest.slug}</dd></dl>
        <div className="ps-actions">
          <button type="button" onClick={() => {
            const edits = {label: draft.label === saved.label ? latest.label : draft.label,
              slug: draft.slug === saved.slug ? latest.slug : draft.slug};
            open({...saved, ...latest});
            setDraft({...saved, ...edits});
          }}>Keep my edits</button>
          <button type="button" onClick={() => open({...saved, ...latest})}>Use current term</button>
        </div>
      </section>}
      <form onSubmit={event => void save(event)}>
        <fieldset disabled={locked || !!latest || translationDirty}>
          <legend>{t("Term details")}</legend>
          <div className="ps-form-row">
            <label>{t("Type")}<select className="form-select" aria-label={t("Type")} value={draft.kind} disabled={!!saved} onChange={event => {
              const kind = event.target.value;
              if (kind === "category" || kind === "tag") setDraft({...draft, kind});
            }}><option value="category">{t("Category")}</option><option value="tag">{t("Tag")}</option></select></label>
            <label>{t("Label")}<input className="form-control" required value={draft.label} onChange={event => setDraft({...draft, label: event.target.value})} /></label>
            <label>{t("Archive slug")}<input className="form-control" required={!!saved} value={saved ? draft.slug : draft.slug || suggestTermSlug(draft.label)} onChange={event => setDraft({...draft, slug: event.target.value})}
              aria-describedby={saved ? "taxonomy-slug-hint" : undefined} /></label>
          </div>
          {saved && <p className="ps-muted" id="taxonomy-slug-hint">After a slug change, the previous address redirects to the current archive.</p>}
          <button className="ps-primary btn btn-primary" type="submit" disabled={!dirty}>{saved ? t("Save term") : t("Create term")}</button>
        </fieldset>
      </form>
      {saved && !latest && <TermAddresses key={`${saved.locale}/${saved.term_id}/${saved.slug}`} term={saved} publicOrigin={publicOrigin}
        disabled={dirty || translationDirty || busy} onBusy={setAliasBusy} />}
      {saved && !latest && <TermTranslations key={`${saved.term_id}/${saved.locale}`} term={saved} publicOrigin={publicOrigin}
        locked={locked} editingTerm={dirty || fieldsDirty} draft={translation} onDraft={setTranslation} onBusy={setBusy}
        onOpen={term => { if (mayLeave()) openLocalization(term); }}
        onCreated={term => { openLocalization(term); setMessage("Translation added."); }} />}
      {saved && <TermFields term={saved} disabled={busy || aliasBusy} onDirty={setFieldsDirty} onBusy={setFieldsBusy}/>}
    </section>
    <section className="ps-taxonomy-library col-lg-8 card border-0 bg-transparent" aria-labelledby="taxonomy-list">
      <div className="ps-taxonomy-heading"><h2 className="h5" id="taxonomy-list">{t("Term library")} <span className="ps-muted">· {locale}</span></h2><span className="ps-term-count badge rounded-pill">{listing.page.items.length}{listing.page.next ? "+" : ""}</span></div>
      <form onSubmit={event => {
        event.preventDefault();
        if (locked) return;
        if (queryLocale === locale) {listing.refresh(); return;}
        if (!mayLeave()) return;
        const requested = queryLocale.trim();
        if (requested) { open(); setLocale(requested); setQueryLocale(requested); }
      }}>
        <fieldset className="ps-taxonomy-locale d-flex align-items-end gap-2" disabled={locked}>
          <legend className="visually-hidden">{t("Term locale")}</legend>
          <label>{t("Locale")}<input className="form-control" required maxLength={35} value={queryLocale} onChange={event => setQueryLocale(event.target.value)} /></label>
          <button type="submit">{t("Load terms")}</button>
        </fieldset>
      </form>
      <div className="ps-taxonomy-filters d-flex gap-3">
        <label>{t("Find terms")}<input className="form-control" type="search" value={search} onChange={event => setSearch(event.target.value)} /></label>
        <label>{t("Type")}<select className="form-select" aria-label={t("Type")} value={kindFilter} onChange={event => setKindFilter(event.target.value as Kind | "")}>
          <option value="">{t("All terms")}</option><option value="category">{t("Categories")}</option><option value="tag">{t("Tags")}</option>
        </select></label>
      </div>
      {listing.pending && <p role="status">{t("Loading terms…")}</p>}
      {listing.problem && <p className="ps-notice" role="alert">{listing.problem}</p>}
      {!listing.pending && !listing.problem && !listing.page.items.length && <div className="ps-taxonomy-empty"><h3>{t("Start organizing your content")}</h3><p>{t("Create your first category or tag using the form. Terms are available to articles in the same locale.")}</p></div>}
      {!listing.pending && !listing.problem && !!listing.page.items.length && !visibleTerms.length && <p className="ps-taxonomy-empty">{t("No matching terms.")}</p>}
      {visibleTerms.length > 0 && <ul className="ps-term-list list-group list-group-flush">{visibleTerms.map(term => <li className="list-group-item" key={term.term_id}>
        <button type="button" disabled={locked} aria-label={`Edit ${term.label} (${termKind(term.kind)}) · ${term.slug}`} aria-current={saved?.term_id === term.term_id ? "true" : undefined}
          onClick={() => { if (mayLeave()) open(term); }}>
          <span><strong>{term.label}</strong><small>{term.slug}</small></span><span className="ps-term-kind badge rounded-pill">{t(termKind(term.kind))}</span>
        </button>
      </li>)}</ul>}
      <div className="ps-actions">
        {listing.problem
          ? <button type="button" disabled={listing.pending || locked} onClick={listing.more}>{t("Retry loading terms")}</button>
          : listing.page.next && <button type="button" disabled={listing.pending || locked} onClick={listing.more}>{t("Load more terms")}</button>}
        <button type="button" disabled={locked} onClick={() => { if (mayLeave()) open(); }}>{t("New term")}</button>
      </div>
    </section>
    </div>
  </main>;
}

function TermTranslations({term, publicOrigin, locked, editingTerm, draft, onDraft, onBusy, onOpen, onCreated}: {
  term: Term;
  publicOrigin: string;
  locked: boolean;
  editingTerm: boolean;
  draft?: TranslationDraft;
  onDraft: (draft?: TranslationDraft) => void;
  onBusy: (busy: boolean) => void;
  onOpen: (term: Term) => void;
  onCreated: (term: Term) => void;
}) {
  const [problem, setProblem] = useState("");
  const endpoint = `${termsEndpoint}/${encodeURIComponent(term.term_id)}/translations`;
  const translations = useTaxonomyPage<Term>(endpoint);

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!draft || locked || editingTerm || !draft.locale.trim()) return;
    onBusy(true); setProblem("");
    try {
      onCreated(await api<Term>(endpoint, "POST", {...draft, locale: draft.locale.trim(), slug: encodeURIComponent(draft.slug.trim() || suggestTermSlug(draft.label))}));
    } catch (error) {
      if (error instanceof APIError && error.status === 409) {
        const conflict = error.payload as {type?: string} | null;
        setProblem(conflict?.type === "urn:pressprout:problem:taxonomy-translation-exists"
          ? "This term already has a translation in that locale. Open it to edit the existing translation."
          : "That archive slug is already reserved in this locale. Enter a different slug and try again.");
        translations.refresh();
      } else setProblem(errorText(error));
    } finally {onBusy(false);}
  }

  return <section className="ps-term-details" aria-labelledby="taxonomy-translations">
    <h3 id="taxonomy-translations">Translations</h3>
    {translations.pending && <p role="status">Loading translations…</p>}
    {translations.problem && <p className="ps-notice" role="alert">{translations.problem}</p>}
    {translations.page.items.length > 0 && <ul>{translations.page.items.map(item => {
      const current = item.locale === term.locale;
      const selected = current ? term : item;
      const path = archivePath(selected.locale, selected.kind, selected.slug);
      return <li key={item.locale}>
        {selected.locale} · {selected.label}{" "}
        <a href={new URL(path, publicOrigin).href}>{path}</a>{" "}
        {current ? <span aria-current="true">Current localization</span> :
          <button type="button" disabled={locked} onClick={() => onOpen(item)}>Edit translation {item.locale}</button>}
      </li>;
    })}</ul>}
    <div className="ps-actions">
      {translations.problem
        ? <button type="button" disabled={translations.pending || locked} onClick={translations.more}>Retry loading translations</button>
        : translations.page.next && <button type="button" disabled={translations.pending || locked} onClick={translations.more}>Load more translations</button>}
      {!draft && <button type="button" disabled={locked || editingTerm}
        onClick={() => onDraft({locale: "", label: "", slug: ""})}>Add translation</button>}
    </div>
    {draft && <form onSubmit={event => void create(event)}>
      <fieldset disabled={locked || editingTerm}>
        <legend>New translation</legend>
        {problem && <p className="ps-notice" role="alert">{problem}</p>}
        <div className="ps-form-row">
          <label>Translation locale<input className="form-control" required maxLength={35} value={draft.locale}
            onChange={event => onDraft({...draft, locale: event.target.value})} /></label>
          <label>Translation label<input className="form-control" required value={draft.label}
            onChange={event => onDraft({...draft, label: event.target.value})} /></label>
          <label>Translation archive slug<input className="form-control" value={draft.slug || suggestTermSlug(draft.label)}
            onChange={event => onDraft({...draft, slug: event.target.value})} /></label>
        </div>
        <button type="submit" className="ps-primary btn btn-primary">Create translation</button>
        <button type="button" onClick={() => {setProblem(""); onDraft();}}>Cancel translation</button>
      </fieldset>
    </form>}
  </section>;
}

function TermAddresses({term, publicOrigin, disabled, onBusy}: {
  term: Term;
  publicOrigin: string;
  disabled: boolean;
  onBusy: (busy: boolean) => void;
}) {
  const [releasing, setReleasing] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const endpoint = `${termsEndpoint}/${encodeURIComponent(term.term_id)}/aliases`;
  const history = useTaxonomyPage<string>(endpoint, term.locale);
  const link = (slug: string) => archivePath(term.locale, term.kind, slug);

  async function release(slug: string) {
    if (disabled || releasing ||
      !window.confirm(`Release ${link(slug)}? It will stop redirecting to this archive and another term can use the address.`)) return;
    setReleasing(true); onBusy(true); setProblem(""); setMessage("");
    try {
      const query = new URLSearchParams({locale: term.locale, slug});
      await api(`${endpoint}?${query}`, "DELETE");
      setMessage("Archive address released.");
      history.refresh();
    } catch (error) { setProblem(errorText(error)); }
    finally {setReleasing(false); onBusy(false);}
  }

  return <section className="ps-term-details" aria-labelledby="taxonomy-addresses">
    <h3 id="taxonomy-addresses">Archive addresses</h3>
    <p>Current archive <a href={new URL(link(term.slug), publicOrigin).href}>{link(term.slug)}</a></p>
    <h4>Previous addresses</h4>
    {history.pending && <p role="status">Loading previous addresses…</p>}
    {(problem || history.problem) && <p className="ps-notice" role="alert">{problem || history.problem}</p>}
    {message && <p className="ps-notice ps-success" role="status">{message}</p>}
    {!history.pending && !history.problem && !history.page.items.length && <p>No previous addresses.</p>}
    {!!history.page.items.length && <ul>{history.page.items.map(slug => <li key={slug}>
      <a href={new URL(link(slug), publicOrigin).href}>{link(slug)}</a>{" "}
      <button type="button" className="ps-danger" disabled={disabled || releasing}
        aria-label={`Release ${link(slug)}`} onClick={() => void release(slug)}>Release address</button>
    </li>)}</ul>}
    {history.problem
      ? <button type="button" disabled={history.pending || releasing} onClick={history.more}>Retry loading previous addresses</button>
      : history.page.next && <button type="button" disabled={history.pending || releasing} onClick={history.more}>Load more previous addresses</button>}
  </section>;
}
