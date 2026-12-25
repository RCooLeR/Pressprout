import {useCallback, useEffect, useMemo, useState} from "react";
import type {ReactNode} from "react";
import {ListTable, Notice, ScreenHeader, ScreenOptions, useListSelection} from "@rcooler/react-admin";
import type {ListColumn, RowAction} from "@rcooler/react-admin";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {navigate} from "../../desk/router";
import type {DeskLocation} from "../../desk/router";
import {AddTermForm} from "./add-term-form";
import {deleteTerm, termProblem} from "./term-api";
import {chosenUsage, deletionQuestion, deletionSummary} from "./term-delete";
import type {Term} from "./term-api";
import {filterTerms, orderTerms, pageOf, parseTermOrder} from "./term-tree";
import type {TermRow} from "./term-tree";
import {TermQuickEdit} from "./term-quick-edit";
import {archivePath, languageName, termArticlesHref, termEditHref, termListHref} from "./taxonomies";
import type {TaxonomyDescriptor} from "./taxonomies";
import {taxonomiesMessages, taxonomyTexts} from "./taxonomies-messages";
import {gardensMessages} from "../settings/gardens-messages";
import {LanguageTabs, ScreenNotices} from "./taxonomy-screen-parts";
import type {ScreenNotice} from "./taxonomy-screen-parts";
import type {TermLibrary} from "./use-term-library";
import {useStoredNumber, useStoredSet} from "./ui/use-stored-state";

const optionalColumns = ["description", "slug", "languages", "count"] as const;

// The taxonomy screen in the familiar two-pane layout: the add form on the left, the terms of
// the shown language on the right with search, sorting, pages, bulk delete, quick edit and row
// actions. Search, sorting and the page live in the address.
export function TermListView({taxonomy, locale, siteLocales, library, location, notices, onNotices, onDirty, onBusy, publicOrigin, gardenID, gardenName}: {
  taxonomy: TaxonomyDescriptor;
  locale: string;
  siteLocales: readonly string[];
  library: TermLibrary;
  location: DeskLocation;
  notices: readonly ScreenNotice[];
  onNotices: (notices: ScreenNotice[]) => void;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  publicOrigin: string;
  gardenID?: string;
  gardenName?: string;
}) {
  const t = useMessages(taxonomiesMessages);
  const tg = useMessages(gardensMessages);
  const labels = useAdminPatternLabels();
  const texts = taxonomyTexts[taxonomy.key];
  const language = languageName(locale);
  const search = location.query.get("s") ?? "";
  const order = parseTermOrder(location.query.get("orderby"), location.query.get("order"));
  const [perPage, setPerPage] = useStoredNumber("pressprout.desk.terms.per-page", 20, 1, 999);
  const [hidden, setHidden] = useStoredSet("pressprout.desk.terms.hidden-columns");
  const [searchDraft, setSearchDraft] = useState(search);
  useEffect(() => setSearchDraft(search), [search]);
  const [quick, setQuick] = useState<string>();
  const [addDirty, setAddDirty] = useState(false);
  const [quickDirty, setQuickDirty] = useState(false);
  const [working, setWorking] = useState(false);
  const [childBusy, setChildBusy] = useState(false);
  useEffect(() => { onDirty(addDirty || quickDirty); }, [addDirty, quickDirty, onDirty]);
  useEffect(() => { onBusy(working || childBusy); }, [working, childBusy, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);
  useEffect(() => setQuick(undefined), [locale]);

  const terms = library.terms(locale);
  const byID = useMemo(() => new Map(library.all.map(term => [term.term_id, term])), [library.all]);
  const rows = useMemo(() => orderTerms(filterTerms(terms ?? [], search, locale), order, locale, taxonomy.hierarchical && !search),
    [terms, search, locale, order.key, order.direction, taxonomy.hierarchical]);
  const page = pageOf(rows, Number(location.query.get("paged") ?? "1"), perPage);
  const selection = useListSelection(page.rows.map(row => row.term.term_id));
  const href = (changes: Record<string, string | number | undefined>) => termListHref(taxonomy, {locale, s: search || undefined,
    orderby: order.key === "name" ? undefined : order.key, order: order.direction === "asc" ? undefined : order.direction, ...changes});
  const others = siteLocales.filter(other => other !== locale);
  const showLanguages = siteLocales.length > 1;
  const localized = useMemo(() => new Map(siteLocales.map(other => [other, new Map((library.terms(other) ?? []).map(term => [term.term_id, term]))])),
    [siteLocales, library.terms]);

  const deleteProblem = useCallback((term: Term, error: unknown): ReactNode => {
    const problem = termProblem(error);
    if (problem.kind === "changed") return <>{t("Review the current term")} <bdi>{problem.current.label}</bdi></>;
    if (problem.kind === "in-use") return <>{t("“{name}” stays: some articles could not get a revision without it (articles: {articles}). Edit them, then delete it again.",
      {name: term.label, articles: problem.articles})} <a href={termArticlesHref(term.term_id, locale)}>{t("Show these articles")}</a></>;
    return <>{t("Could not delete “{name}”.", {name: term.label})} {problem.kind === "other" && <span lang="en">{problem.message}</span>}</>;
  }, [t, locale]);

  async function remove(chosen: readonly Term[]) {
    if (working || !chosen.length) return;
    setWorking(true);
    // The confirmation counts the articles and menu items that change.
    if (!window.confirm(deletionQuestion(t, chosen, language, await chosenUsage(chosen, locale)))) {
      setWorking(false);
      return;
    }
    let deleted = 0;
    const changed = {articles: 0, menu_items: 0, schedules: 0};
    const problems: ReactNode[] = [];
    for (const term of chosen) {
      try {
        const result = await deleteTerm(term.term_id, locale, term);
        deleted += 1;
        changed.articles += result.articles;
        changed.menu_items += result.menu_items;
        changed.schedules += result.schedules;
      } catch (error) {
        problems.push(deleteProblem(term, error));
      }
    }
    selection.clear();
    if (quick && chosen.some(term => term.term_id === quick)) setQuick(undefined);
    const next: ScreenNotice[] = [];
    if (deleted) next.push({tone: "success", at: location.href,
      text: [chosen.length === 1 ? t(texts.deleted) : t("Terms deleted: {count}.", {count: deleted}), deletionSummary(t, changed)].filter(Boolean).join(" ")});
    for (const problem of problems) next.push({tone: "error", text: problem, at: location.href});
    onNotices(next);
    setWorking(false);
    library.reload();
  }

  const name = (row: TermRow<Term>) => {
    const {term, depth} = row;
    if (quick === term.term_id) return <TermQuickEdit taxonomy={taxonomy} term={term} onCancel={() => setQuick(undefined)} onDirty={setQuickDirty} onBusy={setChildBusy}
      onSaved={saved => { setQuick(undefined); onNotices([{tone: "success", text: t(texts.updated), at: location.href}]); library.reload(); void saved; }}/>;
    const parent = term.parent_id ? byID.get(term.parent_id) : undefined;
    return <>
      {depth > 0 && <span className="ps-term-depth" aria-hidden="true">{"— ".repeat(depth)}</span>}
      <a className="ps-term-name" href={termEditHref(taxonomy, term.term_id, locale)} lang={locale}>{term.label}</a>
      {depth > 0 && parent && <span className="rc-visually-hidden"> ({t("Subcategory of {name}", {name: parent.label})})</span>}
    </>;
  };
  const columns: ListColumn<TermRow<Term>>[] = [
    {key: "name", header: t("Name"), primary: true, sortable: true, render: name},
    {key: "description", header: t("Description"), render: ({term}) => term.description
      ? <span className="ps-term-description" lang={locale}>{term.description}</span> : <span className="ps-term-none" aria-hidden="true">—</span>},
    {key: "slug", header: t("Slug"), sortable: true, render: ({term}) => <bdi className="ps-term-slug">{term.slug}</bdi>},
    ...(showLanguages ? [{key: "languages", header: t("Languages"), render: ({term}: TermRow<Term>) => <span className="ps-term-languages">
      {siteLocales.map(other => {
        const translation = localized.get(other)?.get(term.term_id);
        if (other === locale) return <span key={other} className="ps-term-language is-current" title={languageName(other)}>{other}</span>;
        return <a key={other} className={translation ? "ps-term-language" : "ps-term-language is-missing"} href={termEditHref(taxonomy, term.term_id, other)}
          aria-label={translation ? t("Edit the {language} translation: {name}", {language: languageName(other), name: translation.label})
            : t("Add the {language} translation", {language: languageName(other)})}>{translation ? other : `+ ${other}`}</a>;
      })}
    </span>}] : []),
    {key: "count", header: t("Count"), sortable: true, className: "ps-term-count", render: ({term}) => term.count
      ? <a href={termArticlesHref(term.term_id, locale, {published: true})} aria-label={t("Published articles with {name}: {count}", {name: term.label, count: term.count})}>{term.count}</a>
      : <span className="ps-term-none">0</span>},
  ];
  const actions = ({term}: TermRow<Term>): RowAction[] => quick === term.term_id ? [] : [
    {key: "edit", label: t("Edit"), href: termEditHref(taxonomy, term.term_id, locale), ariaLabel: t("Edit {name}", {name: term.label})},
    {key: "quick", label: t("Quick edit"), ariaLabel: t("Quick edit {name}", {name: term.label}), disabled: working || !!quick,
      onSelect: () => setQuick(term.term_id)},
    {key: "delete", label: t("Delete"), tone: "danger", ariaLabel: t("Delete {name}", {name: term.label}), disabled: working,
      onSelect: () => void remove([term])},
    {key: "view", label: t("View"), href: new URL(archivePath(locale, taxonomy.key, term.slug), publicOrigin || window.location.origin).href,
      ariaLabel: t("View the archive of {name}", {name: term.label})},
  ];
  const columnChoices = columns.filter(column => (optionalColumns as readonly string[]).includes(column.key))
    .map(column => ({key: column.key, label: String(column.header), checked: !hidden.has(column.key)}));

  return <main className="ps-main ps-terms" id="main" data-taxonomy={taxonomy.key}>
    <ScreenHeader title={t(texts.plural)} meta={<ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
      columns={{legend: labels.columns, items: columnChoices, onToggle: (key, checked) => {
        const next = new Set(hidden);
        if (checked) next.delete(key); else next.add(key);
        setHidden(next);
      }}}
      perPage={{label: labels.perPage, legend: labels.pagination, value: perPage, min: 1, max: 999, onApply: value => {
        setPerPage(value);
        if (page.page > 1) navigate(href({paged: undefined}), {replace: true});
      }}}/>}>
      <LanguageTabs label={t("Term language")} locales={siteLocales.includes(locale) ? siteLocales : [...siteLocales, locale]} current={locale}
        hrefFor={other => termListHref(taxonomy, {locale: other})}/>
      {gardenName && <Notice tone="info"><p>{tg("Viewing categories and tags for garden: {name}", {name: gardenName})}</p></Notice>}
      <ScreenNotices notices={notices} location={location} dismissLabel={labels.dismiss} onDismiss={notice => onNotices(notices.filter(item => item !== notice))}/>
      {library.problem && <Notice tone="error">
        <p>{t("Could not load the terms.")} <span lang="en">{library.problem}</span></p>
        <button type="button" className="rc-button" onClick={library.reload}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    <div className="ps-terms-layout">
      <AddTermForm key={`${gardenID ?? ""}:${locale}`} gardenID={gardenID} taxonomy={taxonomy} locale={locale} otherLocales={others} terms={terms ?? []} onDirty={setAddDirty} onBusy={setChildBusy}
        onAdded={(_term, failed) => {
          const next: ScreenNotice[] = [{tone: "success", text: t(texts.added), at: location.href}];
          if (failed.length) next.push({tone: "warning", text: t("Some translations were not added: {languages}.", {languages: failed.join(", ")}), at: location.href});
          onNotices(next);
          library.reload();
        }}/>
      <section className="ps-terms-list" aria-label={t(texts.caption, {language})}>
        <ListTable label={t(texts.caption, {language})} rows={page.rows} rowKey={row => row.term.term_id} rowLabel={row => row.term.label}
          columns={columns} hiddenColumns={hidden} rowActions={actions}
          rowClassName={row => [row.depth ? `ps-term-depth-${Math.min(row.depth, 6)}` : "", quick === row.term.term_id ? "is-quick-editing" : ""].join(" ").trim() || undefined}
          selection={selection} sort={order} sortHref={sort => href({orderby: sort.key === "name" ? undefined : sort.key,
            order: sort.direction === "asc" ? undefined : sort.direction, paged: undefined})}
          search={{label: t(texts.search), value: searchDraft, onChange: setSearchDraft,
            onSubmit: value => navigate(href({s: value || undefined, paged: undefined}))}}
          bulkActions={{actions: [{value: "delete", label: t("Delete")}], label: labels.bulkActions, applyLabel: labels.apply, disabled: working,
            onApply: () => void remove(page.rows.filter(row => selection.selected.has(row.term.term_id)).map(row => row.term))}}
          pagination={{page: page.page, pageCount: page.pageCount, total: page.total, labels: labels.paginationLabels,
            hrefFor: target => href({paged: target > 1 ? target : undefined})}}
          loading={library.pending && !terms} empty={t(texts.empty)} labels={labels.listTable}/>
        <p className="ps-terms-note">{t("Deleting a term removes it from the articles and menus that use it in this language: each article gets a new revision, and published articles change on the site. Earlier revisions keep the term.")}
          {taxonomy.hierarchical && <> {t("Subcategories move up to the deleted category’s parent.")}</>}</p>
      </section>
    </div>
  </main>;
}
