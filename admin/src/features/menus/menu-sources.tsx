import {useEffect, useId, useMemo, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import type {ContentType} from "../../api";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {labelProblem, newMenuItem, urlProblem} from "./menu-items";
import type {MenuItem} from "./menu-items";
import {loadArticles, loadTerms} from "./menus-api";
import type {ArticleChoice, ArticleOrder, ArticleSummary, TermChoice} from "./menus-api";
import {menusMessages} from "./menus-messages";
import {Accordion} from "./ui/accordion";
import {PanelTabs} from "./ui/panel-tabs";

// The add-items column: one section per content type (Pages, Posts, custom types), Categories,
// Tags and Custom links. Article sections offer Most recent, View all and Search; term sections
// Most used, View all and Search. Checked choices join the end of the menu.

export interface SourcesProps {
  /** The menu's garden when it is not the main one: its categories and tags are offered. */
  garden?: string;
  locale: string;
  types: readonly ContentType[];
  disabled: boolean;
  /** How many more items the menu holds. */
  capacity: number;
  /** Maximum entries allowed per menu (configured in Settings > Limits). */
  maxItems?: number;
  onAdd: (items: MenuItem[], articles: ArticleSummary[]) => void;
}

export function MenuSources({garden, locale, types, disabled, capacity, maxItems = 300, onAdd}: SourcesProps) {
  const t = useMessages(menusMessages);
  const [open, setOpen] = useState(() => types[0] ? `type:${types[0].key}` : "category");
  const sections = [
    ...types.map(type => ({key: `type:${type.key}`, title: type.label,
      content: <ArticleSource type={type} garden={garden} locale={locale} disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={onAdd}/>})),
    {key: "category", title: t("Categories"), content: <TermSource kind="category" garden={garden} locale={locale} disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={onAdd}/>},
    {key: "tag", title: t("Tags"), content: <TermSource kind="tag" garden={garden} locale={locale} disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={onAdd}/>},
    {key: "custom", title: t("Custom links"), content: <CustomLinkSource disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={onAdd}/>},
  ];
  return <section className={`ps-menus-sources${disabled ? " is-disabled" : ""}`} aria-labelledby="ps-menus-sources-heading">
    <h2 id="ps-menus-sources-heading" className="ps-menus-column-heading">{t("Add menu items")}</h2>
    <Accordion label={t("Add menu items")} sections={sections} open={open} onOpen={setOpen} disabled={disabled}/>
  </section>;
}

interface Choice {
  id: string;
  label: string;
  depth?: number;
  note?: ReactNode;
}

/** A checklist of choices with "Select all" and "Add to menu" under it. */
function ChoiceList({label, choices, empty, disabled, capacity, maxItems = 300, onAdd}: {
  label: string;
  choices: readonly Choice[];
  empty: string;
  disabled: boolean;
  capacity: number;
  maxItems?: number;
  onAdd: (ids: string[]) => void;
}) {
  const t = useMessages(menusMessages);
  const patterns = useAdminPatternLabels();
  const [checked, setChecked] = useState<ReadonlySet<string>>(() => new Set());
  const visible = choices.filter(choice => checked.has(choice.id)).map(choice => choice.id);
  const all = choices.length > 0 && visible.length === choices.length;
  const tooMany = visible.length > capacity;
  return <div className="ps-menus-choices">
    {choices.length
      ? <ul className="ps-menus-checklist" aria-label={label}>{choices.map(choice => <li key={choice.id} style={choice.depth ? {paddingInlineStart: `${choice.depth * 1.25}rem`} : undefined}>
        <label>
          <input type="checkbox" className="form-check-input" disabled={disabled} checked={checked.has(choice.id)} onChange={event => setChecked(previous => {
            const next = new Set(previous);
            if (event.target.checked) next.add(choice.id); else next.delete(choice.id);
            return next;
          })}/>
          <span>{choice.label}</span>
        </label>
        {choice.note}
      </li>)}</ul>
      : <p className="ps-menus-empty-choices">{empty}</p>}
    {tooMany && <p className="ps-menus-error">{t("A menu holds up to {limit} items.", {limit: maxItems})}</p>}
    <div className="ps-menus-choices-foot">
      <label className="ps-menus-check">
        <input type="checkbox" className="form-check-input" disabled={disabled || !choices.length} checked={all}
          onChange={event => setChecked(event.target.checked ? new Set(choices.map(choice => choice.id)) : new Set())}/>
        <span>{patterns.listTable.selectAll}</span>
      </label>
      <button type="button" className="rc-button" disabled={disabled || !visible.length || tooMany} onClick={() => {
        onAdd(visible);
        setChecked(new Set());
      }}>{t("Add to menu")}</button>
    </div>
  </div>;
}

function ArticleSource({type, garden, locale, disabled, capacity, maxItems, onAdd}: {type: ContentType} & Omit<SourcesProps, "types">) {
  const t = useMessages(menusMessages);
  const patterns = useAdminPatternLabels();
  const id = useId();
  const [order, setOrder] = useState<ArticleOrder>("recent");
  const [page, setPage] = useState(1);
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const [result, setResult] = useState<{items: ArticleChoice[]; total: number; perPage: number; maxPage?: number}>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (order === "search" && !search) {
      setResult(undefined);
      return;
    }
    const request = new AbortController();
    setProblem("");
    setResult(undefined);
    loadArticles(type.type_id, locale, order, page, search, request.signal, garden).then(setResult,
      error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [type.type_id, garden, locale, order, page, search, attempt]);
  const pages = result?.maxPage ?? (result ? Math.max(1, Math.ceil(result.total / result.perPage)) : 1);
  const untitled = t("(no title)");
  const choices = (result?.items ?? []).map(article => ({id: article.content_id, label: article.title || untitled,
    note: article.published ? undefined : <span className="ps-menus-draft">{t("Draft")}</span>}));
  const add = (ids: string[]) => {
    const picked = (result?.items ?? []).filter(article => ids.includes(article.content_id));
    onAdd(picked.map(article => newMenuItem({kind: "article", label: article.title || untitled, contentID: article.content_id})),
      picked.map(article => ({content_id: article.content_id, title: article.title, type_id: article.type_id})));
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setPage(1);
    setSearch(query.trim());
  };
  return <PanelTabs label={type.label} current={order} onSelect={key => { setOrder(key as ArticleOrder); setPage(1); }} tabs={[
    {key: "recent", label: t("Most recent")}, {key: "all", label: t("View all")}, {key: "search", label: t("Search")},
  ]}>
    {order === "search" && <form role="search" className="ps-menus-source-search" onSubmit={submit}>
      <label htmlFor={`${id}-search`} className="visually-hidden">{t("Search {type}", {type: type.label})}</label>
      <input id={`${id}-search`} type="search" className="form-control" value={query} disabled={disabled} onChange={event => setQuery(event.target.value)}/>
      <button type="submit" className="rc-button" disabled={disabled}>{t("Search")}</button>
    </form>}
    {problem
      ? <div className="ps-menus-source-problem" role="alert"><p>{t("Could not load these articles.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry")}</button></div>
      : order === "search" && !search ? <p className="ps-menus-empty-choices">{t("Type words from the title, then search.")}</p>
        : !result ? <p role="status" className="ps-menus-empty-choices">{patterns.listTable.loading}</p>
          : <ChoiceList key={`${order}/${page}/${search}`} label={type.label} choices={choices} disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={add}
            empty={order === "search" ? t("No results.") : t("No items of this type in this language yet.")}/>}
    {order === "all" && pages > 1 && <nav className="ps-menus-source-pages" aria-label={t("{type} pages", {type: type.label})}>
      <button type="button" className="rc-button" disabled={page <= 1} onClick={() => setPage(previous => previous - 1)}>{patterns.paginationLabels.previous}</button>
      <span>{t("Page {page} of {pages}", {page, pages})}</span>
      <button type="button" className="rc-button" disabled={page >= pages} onClick={() => setPage(previous => previous + 1)}>{patterns.paginationLabels.next}</button>
    </nav>}
  </PanelTabs>;
}

type TermView = "used" | "all" | "search";

function TermSource({kind, garden, locale, disabled, capacity, maxItems, onAdd}: {kind: "category" | "tag"} & Omit<SourcesProps, "types">) {
  const t = useMessages(menusMessages);
  const patterns = useAdminPatternLabels();
  const id = useId();
  const [terms, setTerms] = useState<TermChoice[]>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [view, setView] = useState<TermView>("used");
  const [query, setQuery] = useState("");
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    setTerms(undefined);
    loadTerms(kind, locale, request.signal, garden).then(setTerms, error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [kind, garden, locale, attempt]);
  const title = kind === "category" ? t("Categories") : t("Tags");
  const choices = useMemo((): Choice[] => {
    if (!terms) return [];
    const collator = new Intl.Collator(locale);
    if (view === "used") {
      return terms.filter(term => (term.count ?? 0) > 0).sort((a, b) => (b.count ?? 0) - (a.count ?? 0) || collator.compare(a.label, b.label))
        .slice(0, 10).map(term => ({id: term.term_id, label: term.label}));
    }
    if (view === "search") {
      const needle = query.trim().toLocaleLowerCase(locale);
      return needle ? terms.filter(term => term.label.toLocaleLowerCase(locale).includes(needle))
        .sort((a, b) => collator.compare(a.label, b.label)).map(term => ({id: term.term_id, label: term.label})) : [];
    }
    // View all: categories as a tree, parents first; tags alphabetically.
    const byParent = new Map<string, TermChoice[]>();
    const ids = new Set(terms.map(term => term.term_id));
    for (const term of terms) {
      const parent = term.parent_id && ids.has(term.parent_id) ? term.parent_id : "";
      byParent.set(parent, [...(byParent.get(parent) ?? []), term]);
    }
    const walk = (parent: string, depth: number): Choice[] => (byParent.get(parent) ?? []).sort((a, b) => collator.compare(a.label, b.label))
      .flatMap(term => [{id: term.term_id, label: term.label, depth}, ...walk(term.term_id, depth + 1)]);
    return walk("", 0);
  }, [terms, view, query, locale]);
  const add = (picked: string[]) => {
    const chosen = (terms ?? []).filter(term => picked.includes(term.term_id));
    onAdd(chosen.map(term => newMenuItem({kind: "term", label: term.label, termID: term.term_id})), []);
  };
  return <PanelTabs label={title} current={view} onSelect={key => setView(key as TermView)} tabs={[
    {key: "used", label: t("Most used")}, {key: "all", label: t("View all")}, {key: "search", label: t("Search")},
  ]}>
    {view === "search" && <div role="search" className="ps-menus-source-search">
      <label htmlFor={`${id}-search`} className="visually-hidden">{t("Search {type}", {type: title})}</label>
      <input id={`${id}-search`} type="search" className="form-control" value={query} disabled={disabled} onChange={event => setQuery(event.target.value)}/>
    </div>}
    {problem
      ? <div className="ps-menus-source-problem" role="alert"><p>{t("Could not load these terms.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry")}</button></div>
      : !terms ? <p role="status" className="ps-menus-empty-choices">{patterns.listTable.loading}</p>
        : <ChoiceList key={view} label={title} choices={choices} disabled={disabled} capacity={capacity} maxItems={maxItems} onAdd={add}
          empty={view === "search" ? (query.trim() ? t("No results.") : t("Type part of a name.")) : view === "used" && terms.length
            ? t("No published articles use these terms yet. Try View all.") : t("No terms of this kind in this language yet.")}/>}
  </PanelTabs>;
}

function CustomLinkSource({disabled, capacity, maxItems = 300, onAdd}: Pick<SourcesProps, "disabled" | "capacity" | "maxItems" | "onAdd">) {
  const t = useMessages(menusMessages);
  const id = useId();
  const [url, setURL] = useState("https://");
  const [label, setLabel] = useState("");
  const [group, setGroup] = useState(false);
  const [tried, setTried] = useState(false);
  const urlError = group ? "" : urlProblem(url);
  const labelError = labelProblem(label);
  const add = (event: FormEvent) => {
    event.preventDefault();
    setTried(true);
    if (urlError || labelError) {
      document.getElementById(urlError ? `${id}-url` : `${id}-label`)?.focus();
      return;
    }
    onAdd([newMenuItem(group ? {kind: "group", label} : {kind: "url", label, url})], []);
    setURL("https://");
    setLabel("");
    setGroup(false);
    setTried(false);
  };
  return <form className="ps-menus-custom" onSubmit={add} noValidate>
    <div className="ps-menus-field">
      <label htmlFor={`${id}-url`}>{t("URL")}</label>
      <input id={`${id}-url`} className="form-control" value={group ? "" : url} disabled={disabled || group} inputMode="url" spellCheck={false}
        placeholder={group ? t("No link") : undefined} aria-invalid={tried && !!urlError} aria-describedby={tried && urlError ? `${id}-url-error` : undefined}
        onChange={event => setURL(event.target.value)}/>
      {tried && urlError && <p id={`${id}-url-error`} className="ps-menus-error">{t(urlError)}</p>}
    </div>
    <div className="ps-menus-field">
      <label htmlFor={`${id}-label`}>{t("Link text")}</label>
      <input id={`${id}-label`} className="form-control" value={label} disabled={disabled}
        aria-invalid={tried && !!labelError} aria-describedby={tried && labelError ? `${id}-label-error` : undefined}
        onChange={event => setLabel(event.target.value)}/>
      {tried && labelError && <p id={`${id}-label-error`} className="ps-menus-error">{t(labelError)}</p>}
    </div>
    <label className="ps-menus-check">
      <input type="checkbox" className="form-check-input" checked={group} disabled={disabled} onChange={event => setGroup(event.target.checked)}/>
      <span>{t("A group heading without a link (it needs sub items)")}</span>
    </label>
    {capacity < 1 && !disabled && <p className="ps-menus-error">{t("A menu holds up to {limit} items.", {limit: maxItems})}</p>}
    <div className="ps-menus-choices-foot">
      <span/>
      <button type="submit" className="rc-button" disabled={disabled || capacity < 1}>{t("Add to menu")}</button>
    </div>
  </form>;
}
