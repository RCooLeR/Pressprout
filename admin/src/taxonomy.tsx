import {useEffect, useId, useLayoutEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import {api, errorText} from "./api";
import {useMessages} from "./desk-language";
import {useItemGarden} from "./hooks/use-item-garden";
import {taxonomyMessages} from "./taxonomy-messages";
import {fieldMessages} from "./custom-field-messages";
import {workspaceMessages} from "./workspace-messages";
import {normalizedTerm as normalized, planTags, suggestTermSlug} from "./taxonomy-values";
import {defaultTermOrder, orderTerms} from "./features/taxonomies/term-tree";
import {TreeSelect} from "./features/taxonomies/ui/tree-select";

type Kind = "category" | "tag";
interface Term {term_id: string; kind: Kind; label: string; slug?: string; parent_id?: string;}
interface TermPage {items: Term[]; next?: string;}
interface SelectorProps {
  locale: string; value: string; disabled: boolean; change: (value: string) => void; kind?: Kind; canCreate?: boolean;
  limit?: number; onBusy?: (busy: boolean) => void;
}

/** A single-term picker for one taxonomy (WordPress import mappings). */
export function TaxonomySelector(props: SelectorProps & {kind: Kind}) {
  const garden = useItemGarden();
  return <MappingSelector key={`${garden}/${props.locale}/${props.kind}`} {...props}/>;
}

/** The article's Categories box: the category tree as checkboxes, and a new category with its parent. */
export function CategoryBox(props: SelectorProps) {
  const garden = useItemGarden();
  return <CategorySelector key={`${garden}/${props.locale}/category`} {...props}/>;
}

/** The article's Tags box: names separated by commas, assigned tags as removable chips. */
export function TagBox(props: SelectorProps) {
  const garden = useItemGarden();
  return <TagSelector key={`${garden}/${props.locale}/tag`} {...props}/>;
}

function useTerms({locale, value, disabled, change, kind, canCreate = false, single = false, limit, onBusy}: SelectorProps & {kind: Kind; single?: boolean}) {
  const t = useMessages(taxonomyMessages);
  const fields = useMessages(fieldMessages);
  const workspace = useMessages(workspaceMessages);
  const garden = useItemGarden();
  const [expanded, setExpanded] = useState(!single);
  const [page, setPage] = useState<TermPage>({items: []});
  const [loading, setLoading] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [problem, setProblem] = useState("");
  const [search, setSearch] = useState("");
  const [creating, setCreating] = useState(false);
  const [label, setLabel] = useState("");
  const [slug, setSlug] = useState("");
  const [parent, setParent] = useState("");
  const [adding, setAdding] = useState(false);
  const request = useRef<AbortController | null>(null);
  const currentLocale = useRef<string | null>(locale);
  useLayoutEffect(() => {
    currentLocale.current = locale;
    return () => { currentLocale.current = null; };
  }, [locale]);
  const currentValue = useRef(value);
  currentValue.current = value;
  const source = `/taxonomy/terms?locale=${encodeURIComponent(locale)}&kind=${kind}${garden ? `&garden_id=${encodeURIComponent(garden)}` : ""}`;
  const selected = new Set(value.split(",").filter(Boolean));
  const full = limit !== undefined && selected.size >= limit;
  const labelText = workspace("Categories and tags");
  const limitText = limit === undefined ? "" : fields("{label} allows at most {count}.", {label: labelText, count: limit});
  const usage = limit === undefined ? "" : `${labelText} · ${selected.size} / ${limit}`;
  const known = page.items.filter(term => term.kind === kind);
  const assigned = known.filter(term => selected.has(term.term_id));
  const isTags = kind === "tag" && !single;
  const query = normalized(isTags ? label : search);
  const matches = known.filter(term => normalized(term.label).includes(query));

  // A category tree needs every category: a parent may be on a later page.
  const tree = kind === "category" && !single;
  const resolveAll = !!query || isTags && selected.size > 0 || tree;
  const resolveAllRef = useRef(resolveAll);
  resolveAllRef.current = resolveAll;

  async function load(after = loaded ? page.next ?? "" : "", all = resolveAll): Promise<Term[]> {
    if (loaded && !after) return page.items;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true); setProblem("");
    const found: Term[] = [];
    try {
      let cursor = after;
      const cursors = new Set<string>();
      do {
        if (cursors.has(cursor)) throw new Error("Repeated term cursor.");
        cursors.add(cursor);
        const result = await api<TermPage>(`${source}${cursor ? `&after=${encodeURIComponent(cursor)}` : ""}`, "GET", undefined, undefined, controller.signal);
        if (controller.signal.aborted) return [];
        found.push(...result.items);
        setPage(previous => ({...result,items:[...new Map([...previous.items,...result.items].map(term => [term.term_id,term])).values()]}));
        setLoaded(true);
        cursor = result.next ?? "";
      } while (all && resolveAllRef.current && cursor && !controller.signal.aborted);
      return found;
    } catch (error) {if (!controller.signal.aborted) setProblem(errorText(error)); throw error;}
    finally {if (!controller.signal.aborted) setLoading(false);}
  }

  // Garden/locale/kind changes remount this panel. Searches filter the cached terms;
  // only an incomplete vocabulary needs another cursor request.
  useEffect(() => {
    if (expanded && locale && !loading && !problem && (!loaded || resolveAll && page.next)) {
      void load().catch(() => {});
    }
  }, [expanded,locale,loading,problem,loaded,resolveAll,page.next]);
  useEffect(() => {
    if (!expanded) {request.current?.abort();setLoading(false);}
  }, [expanded]);
  useEffect(() => () => request.current?.abort(), []);

  function toggle(id: string, checked: boolean) {
    if (checked && single) {change(id); return;}
    const next = new Set(currentValue.current.split(",").filter(Boolean));
    if (checked && limit !== undefined && next.size >= limit) return;
    if (checked) next.add(id); else next.delete(id);
    currentValue.current = [...next].sort().join(",");
    change(currentValue.current);
  }

  async function create() {
    if (disabled || adding || full || !canCreate || !label.trim()) return;
    onBusy?.(true);
    setAdding(true); setProblem("");
    try {
      const term = await api<Term>("/taxonomy/terms", "POST", {locale, kind, label:label.trim(), slug:encodeURIComponent(slug.trim() || suggestTermSlug(label)),
        ...(garden ? {garden_id:garden} : {}), ...(tree && parent ? {parent_id:parent} : {})});
      if (currentLocale.current !== locale) return;
      const created = {...term, parent_id:term.parent_id ?? (tree && parent ? parent : undefined)};
      setPage(previous => ({...previous, items:[...previous.items.filter(item => item.term_id !== created.term_id),created]}));
      toggle(created.term_id,true);
      setCreating(false); setLabel(""); setSlug(""); setParent(""); setSearch("");
    } catch (error) {if (currentLocale.current === locale) setProblem(errorText(error));}
    finally {setAdding(false); onBusy?.(false);}
  }

  function remember(term: Term) {
    setPage(previous => ({...previous,items:[...previous.items.filter(item => item.term_id !== term.term_id),term]}));
  }

  return {t,kind,locale,currentLocale,disabled,canCreate,single,tree,full,usage,limitText,expanded,setExpanded,page,loading,problem,search,setSearch,
    creating,setCreating,label,setLabel,slug,setSlug,parent,setParent,adding,known,assigned,query,matches,selected,toggle,create,remember,load};
}

type TermController = ReturnType<typeof useTerms>;

function CategorySelector(props: SelectorProps) {
  const terms = useTerms({...props,kind:"category"});
  return <TaxonomyPanel terms={terms} title={terms.t("Categories")} bare>
    <CategoryChecklist terms={terms}/>
    <TermCreation terms={terms}/>
  </TaxonomyPanel>;
}

function TagSelector(props: SelectorProps) {
  const terms = useTerms({...props,kind:"tag"});
  const garden = useItemGarden();
  const {t,label,setLabel,disabled,loading,assigned,toggle,query,matches,selected,known,page,remember} = terms;
  const [adding,setAdding] = useState(false);
  const [batchProblem,setBatchProblem] = useState("");
  const submitting = useRef(false);
  const {currentLocale} = terms;
  const helpID = useId();
  const available = new Map<string, Term | null>();
  for (const term of known) {
    const key = normalized(term.label);
    available.set(key, available.has(key) ? null : term);
  }
  const display = (term: Term) => available.get(normalized(term.label)) === null
    ? `${term.label} (${term.slug ?? term.term_id})` : term.label;
  const [remaining, setRemaining] = useState("");

  const {names, count} = planTags(label, selected, available);
  const overLimit = props.limit !== undefined && count > props.limit;

  async function addTag() {
    if (submitting.current || disabled || loading || terms.problem || page.next || !label.trim()) return;
    if (!names.length || overLimit) return;
    props.onBusy?.(true);
    submitting.current = true;
    setAdding(true); setBatchProblem("");
    setRemaining("");
    let index = 0;
    try {
      for (; index < names.length; index++) {
        let term = available.get(normalized(names[index]));
        if (term === null) {
          setLabel(names[index]);
          setRemaining(names.slice(index + 1).join(", "));
          setBatchProblem(t("Choose an existing tag from the matching results."));
          return;
        }
        if (!term) {
          if (!props.canCreate) throw new Error(t("Choose an existing tag from the matching results."));
          term = await api<Term>("/taxonomy/terms","POST",{locale:props.locale,kind:"tag",label:names[index],slug:encodeURIComponent(suggestTermSlug(names[index])),
            ...(garden ? {garden_id:garden} : {})});
          if (currentLocale.current !== props.locale) return;
          available.set(normalized(term.label),term);
          remember(term);
        }
        if (currentLocale.current !== props.locale) return;
        toggle(term.term_id,true);
      }
      setLabel("");
    } catch (error) {
      if (currentLocale.current === props.locale) {
        setLabel(names.slice(index).join(", "));
        setBatchProblem(errorText(error));
      }
    } finally {submitting.current = false;setAdding(false);props.onBusy?.(false);}
  }
  return <TaxonomyPanel terms={terms} title={t("Tags")} bare>
    <div className="ps-tag-entry">
      <label><span className="visually-hidden">{t("Tag name")}</span><input className="form-control" value={label} aria-describedby={helpID} disabled={disabled || adding}
        onChange={event => {setLabel(event.target.value);setBatchProblem("");setRemaining("");}} onKeyDown={event => {if (event.key === "Enter" && !event.nativeEvent.isComposing) {event.preventDefault(); void addTag();}}}/></label>
      <button type="button" disabled={disabled || adding || loading || !!terms.problem || !!page.next || overLimit || !names.length} onClick={() => void addTag()}>{adding ? t("Creating…") : t("Add tag")}</button>
    </div>
    <p className="ps-muted" id={helpID}>{t("Separate tags with commas.")}</p>
    {overLimit && !loading && !page.next && <p role="alert">{terms.limitText}</p>}
    {batchProblem && <p className="ps-notice" role="alert">{batchProblem}</p>}
    {assigned.length > 0 && <div className="ps-term-chips" aria-label={t("Assigned tags")}>
      {assigned.map(term => <button type="button" key={term.term_id} disabled={disabled || adding} onClick={() => toggle(term.term_id,false)} aria-label={`${t("Remove tag")}: ${display(term)}`}>
        <span aria-hidden="true">×</span>{display(term)}
      </button>)}
    </div>}
    {!terms.full && query && matches.some(term => !selected.has(term.term_id)) && <ul className="ps-tag-suggestions" aria-label={t("Matching tags")}>
      {matches.filter(term => !selected.has(term.term_id)).map(term => <li key={term.term_id}><button type="button" disabled={disabled || adding} onClick={() => {toggle(term.term_id,true); setLabel(remaining); setRemaining(""); setBatchProblem("");}}>{display(term)}</button></li>)}
    </ul>}
  </TaxonomyPanel>;
}

function MappingSelector(props: SelectorProps & {kind: Kind}) {
  const terms = useTerms({...props,single:true});
  return <TaxonomyPanel terms={terms} title={terms.t(props.kind === "category" ? "Choose category" : "Choose tag")}>
    <CategoryChecklist terms={terms}/>
    <TermCreation terms={terms}/>
  </TaxonomyPanel>;
}

function CategoryChecklist({terms}: {terms: TermController}) {
  const {t,kind,locale,tree,search,setSearch,disabled,adding,matches,query,selected,toggle} = terms;
  // The tree reads as in the familiar category box: children under their parent. A search lists matches flat.
  const rows = tree && !query ? orderTerms(matches.map(term => ({...term, slug:term.slug ?? ""})), defaultTermOrder, locale, true)
    : matches.map(term => ({term, depth:0}));
  return <>
    <label>{t("Find terms")}<input className="form-control" type="search" value={search} onChange={event => setSearch(event.target.value)}/></label>
    <fieldset disabled={disabled || adding}>
      <legend className="visually-hidden">{kind === "category" ? t("Categories") : t("Tags")}</legend>
      <div className={tree ? "ps-taxonomy-options ps-category-tree" : "ps-taxonomy-options"}>{rows.map(({term, depth}) =>
        <label className="ps-checkbox" key={term.term_id} data-depth={depth || undefined}
          style={depth ? {paddingInlineStart:`${depth * 1.25}rem`} : undefined}>
          <input type="checkbox" checked={selected.has(term.term_id)} disabled={terms.full && !selected.has(term.term_id)}
            onChange={event => toggle(term.term_id,event.target.checked)}/>{term.label}
        </label>)}</div>
    </fieldset>
  </>;
}

function TermCreation({terms}: {terms: TermController}) {
  const {t,kind,locale,tree,known,canCreate,creating,setCreating,disabled,adding,label,setLabel,slug,setSlug,parent,setParent,create} = terms;
  if (!canCreate) return null;
  if (!creating) return <button type="button" className="ps-add-category" disabled={disabled || adding || terms.full} onClick={() => setCreating(true)}>{t(kind === "category" ? "Add new category" : "Add new term")}</button>;
  return <fieldset disabled={disabled || adding} className="ps-term-create">
    <legend>{t(kind === "category" ? "New category" : "New term")}</legend>
    <label>{t("Label")}<input className="form-control" value={label} onChange={event => setLabel(event.target.value)}/></label>
    <label>{t("Archive slug")}<input className="form-control" value={slug || suggestTermSlug(label)} onChange={event => setSlug(event.target.value)}/></label>
    {tree && <label>{t("Parent category")}<TreeSelect className="form-select" aria-label={t("Parent category")} value={parent} noneLabel={t("None (top level)")} onChange={setParent}
      options={orderTerms(known.map(term => ({...term, slug:term.slug ?? ""})), defaultTermOrder, locale, true)
        .map(({term, depth}) => ({value:term.term_id, label:term.label, depth}))}/></label>}
    <div className="ps-actions"><button type="button" className="ps-primary" disabled={terms.full || !label.trim()} onClick={() => void create()}>{adding ? t("Creating…") : t("Create and select")}</button>
      <button type="button" onClick={() => setCreating(false)}>{t("Cancel")}</button></div>
  </fieldset>;
}

function TaxonomyPanel({terms,title,children,bare = false}: {terms: TermController;title: string;children: ReactNode;
  /** Inside a postbox, which carries the title and the collapse control. */
  bare?: boolean}) {
  const {t,kind,locale,expanded,setExpanded,problem,loading,known,matches,query,page,load} = terms;
  const content = <>
    {expanded && !locale && <p>{t("Choose the article locale to see its terms.")}</p>}
    {expanded && locale && <div className="ps-taxonomy-picker">
      {terms.usage && <p className="ps-muted">{terms.usage}</p>}
      {children}
      {problem && <p className="ps-notice" role="alert">{problem}</p>}
      {loading && <p role="status">{t("Loading terms…")}</p>}
      {!loading && !problem && !known.length && <p className="ps-muted">{t("No terms available in this locale.")}</p>}
      {!loading && !problem && !!known.length && !matches.length && query && <p className="ps-muted">{t("No matching terms.")}</p>}
      {problem && <button type="button" disabled={loading} onClick={() => void load().catch(() => {})}>{t("Retry loading terms")}</button>}
      {page.next && <button type="button" disabled={loading} onClick={() => void load(page.next).catch(() => {})}>{t("Load more terms")}</button>}
    </div>}
  </>;
  if (bare) return <div className={`ps-taxonomy-selector ps-taxonomy-${kind}`}>{content}</div>;
  return <details open={expanded} className={`ps-taxonomy-selector ps-taxonomy-${kind}`} onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>{title}</summary>
    {content}
  </details>;
}
