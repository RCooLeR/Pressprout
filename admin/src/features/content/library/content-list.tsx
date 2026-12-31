import {useEffect, useMemo, useRef, useState} from "react";
import type {ReactNode} from "react";
import {Notice, ScreenHeader, ScreenOptions, useListSelection} from "@rcooler/react-admin";
import type {ListView} from "@rcooler/react-admin";
import {errorText, can, canTrash} from "../../../api";
import type {ContentType, Session} from "../../../api";
import {useDeskLanguage, useDocumentTitle, useMessages} from "../../../desk-language";
import {DeskIcon} from "../../../desk-icons";
import {useAdminPatternLabels} from "../../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../../desk/router";
import type {DeskLocation} from "../../../desk/router";
import {resolveActiveGarden} from "../../../desk/garden-switcher";
import {GardenMoveDialog} from "../../settings/garden-move-dialog";
import {gardensMessages} from "../../settings/gardens-messages";
import {siteLanguagesForGarden} from "../../settings/permalinks";
import {displayedArticleCount, workspaceMessages} from "../../../workspace-messages";
import {fieldMessages} from "../../../custom-field-messages";
import {useAnalyticsRowAction} from "../../analytics/row-action";
import {EditableListTable} from "../ui/editable-list-table";
import type {TableRowAction} from "../ui/editable-list-table";
import {useStoredPreference} from "../ui/use-stored-preference";
import {unpreparedPicturesMessages} from "../../editor/unprepared-pictures-messages";
import {conflictMessage, duplicateArticle, formatStatusOutcome, lastPathTakenMessage, ownershipMessages, transferOwnership, pendingMessage, purgeArticles, skippedMessage, restoreArticles, retagDrafts, setArticleStatus, termLimitMessage, trashArticles} from "./library-actions";
import type {ActionResult, StatusOptions, StatusTarget} from "./library-actions";
import {libraryState, loadLibraryFilters, loadLibraryPage, noLibraryFilters, publicArticleURL} from "./library-api";
import type {LibraryFilters, LibraryItem} from "./library-api";
import {articleTitle, libraryColumns, optionalLibraryColumns} from "./library-columns";
import {libraryMessages, libraryViewMessages} from "./library-messages";
import type {LibraryMessage} from "./library-messages";
import {changeLibraryQuery, emptyLibraryQuery, filtersRequest, lastLibraryPage, libraryFiltered, libraryHref, libraryRequest, librarySort, readLibraryQuery} from "./library-query";
import type {LibraryQuery, LibraryStatus} from "./library-query";
import {TransferOwner} from "./transfer-owner";
import {BulkEdit} from "./bulk-edit";
import {FindReplacePanel} from "./find-replace";
import {QuickEdit} from "./quick-edit";
import {PurgeDialog} from "../purge-dialog";
import {trashMessages} from "../trash-messages";
import {useTypeLabels} from "../../types/type-labels";
import {resolveTypeQuery, typeDisambiguatedLabel, typeQueryValue} from "../../types/type-ref";

// The article list in the WordPress list-table layout: status views with counts, search,
// filters, sortable columns, row actions, quick edit, bulk actions and numbered pages, all kept
// in the address. One component serves Articles and Trash (mode "trash"): Trash is the same list
// with the trash status, restore actions, permanent deletion for site operators and no search.

export interface ContentListProps {
  mode: "articles" | "trash";
  session: Session;
  types: ContentType[];
  typesLoaded?: boolean;
  location: DeskLocation;
  /** False while another view covers the list (the editor); it then ignores address changes. */
  active: boolean;
  /** Increases when articles change elsewhere; the list reloads when it is next on screen. */
  revision: number;
  articleHref: (id: string) => string;
  /** The article open in the editor. */
  currentID?: string;
  /** Called on returning to the list: true keeps the list as it was if nothing changed. */
  quietReturn?: () => boolean;
  onNew?: (typeID?: string) => void;
  onReturn?: () => void;
  /** Articles moved to or from Trash. */
  onChanged: () => void;
  onOpen: (id: string) => void;
  /** Notices from elsewhere, shown under the title. */
  notice?: ReactNode;
}

type Outcome = ActionResult & {action: "trash" | "restore" | "purge" | "status" | "tags" | "transfer" | "quick" | "duplicate"; title?: string; duplicatedID?: string; savedRevision?: number; menuItems?: number};
type FilterDraft = Pick<LibraryQuery, "type" | "lang" | "category" | "author" | "month">;

const perPageKey = "pressprout.desk.articles.per-page";
const hiddenKey = "pressprout.desk.articles.hidden-columns";
const parsePerPage = (raw: string | null) => {
  const value = Number.parseInt(raw ?? "", 10);
  return Number.isSafeInteger(value) && value >= 1 && value <= 100 ? value : 20;
};
const parseHidden = (raw: string | null): ReadonlySet<string> => {
  try {
    const value: unknown = JSON.parse(raw ?? "[]");
    return new Set(Array.isArray(value) ? value.filter((key): key is string => optionalLibraryColumns.some(column => column === key)) : []);
  } catch { return new Set(); }
};
const serializeHidden = (value: ReadonlySet<string>) => JSON.stringify([...value]);
const filterDraft = (query: LibraryQuery): FilterDraft =>
  ({type: query.type, lang: query.lang, category: query.category, author: query.author, month: query.month});

export function ContentList(props: ContentListProps) {
  const {mode, session, types, typesLoaded = true, location, active, revision} = props;
  const trash = mode === "trash";
  const t = useMessages(libraryMessages);
  const tg = useMessages(gardensMessages);
  const tv = useMessages(libraryViewMessages);
  const tt = useMessages(trashMessages);
  const workspace = useMessages(workspaceMessages);
  const field = useMessages(fieldMessages);
  const pictures = useMessages(unpreparedPicturesMessages);
  const {locale} = useDeskLanguage();
  const typeLabels = useTypeLabels();
  const labels = useAdminPatternLabels();
  const statsAction = useAnalyticsRowAction(session);
  const addressQuery = useMemo(() => readLibraryQuery(location.query, trash), [location.href, trash]);
  const [shown, setShown] = useState(addressQuery);
  // While the editor covers the list, the address is the editor's: keep the list's own query.
  const query = active ? addressQuery : shown;
  const resolvedType = useMemo(() => resolveTypeQuery(query.type, types), [query.type, types]);
  const waitingForTypes = !!query.type && !typesLoaded;
  const ambiguousType = !waitingForTypes && resolvedType.status === "ambiguous" ? resolvedType : undefined;
  const matchedType = !waitingForTypes && resolvedType.status === "matched" ? resolvedType.type : undefined;
  const resolvedTypeID = matchedType?.type_id;
  const [perPage, setPerPage] = useStoredPreference(perPageKey, parsePerPage, String);
  const lastPage = lastLibraryPage(perPage, session.max_library_offset);
  const [hidden, setHidden] = useStoredPreference(hiddenKey, parseHidden, serializeHidden);
  const [items, setItems] = useState<LibraryItem[]>([]);
  const [total, setTotal] = useState(0);
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [filters, setFilters] = useState<LibraryFilters>(noLibraryFilters);
  const [loadingMore, setLoadingMore] = useState(false);
  const [filterProblem, setFilterProblem] = useState("");
  const moreFilters = useRef<AbortController | null>(null);
  const filterBarRef = useRef<HTMLDivElement>(null);
  const [searchText, setSearchText] = useState(query.s);
  const [draft, setDraft] = useState<FilterDraft>(() => filterDraft(query));
  const [editing, setEditing] = useState<string>();
  const [bulkEditing, setBulkEditing] = useState<false | "transfer" | "edit" | "add-tag" | "remove-tag" | "add-category" | "remove-category">(false);
  const [findReplacing, setFindReplacing] = useState(false);
  const [purging, setPurging] = useState<LibraryItem[]>();
  const [movingItems, setMovingItems] = useState<LibraryItem[]>();
  const [moveNotice, setMoveNotice] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>();
  const [reload, setReload] = useState(0);
  const selection = useListSelection(items.map(item => item.content_id));
  const read = useRef<AbortController | null>(null);
  const loaded = useRef<{request: string; revision: number; reload: number} | null>(null);
  const filtersLoaded = useRef<string | null>(null);
  const focusAfter = useRef<string | undefined>(undefined);
  const href = (change: Partial<LibraryQuery>) => libraryHref(changeLibraryQuery(query, change), deskHref);

  // Every visit reads the page again, except a return from the editor with nothing changed.
  useEffect(() => {
    if (!active) return;
    if (query.paged > lastPage) {
      read.current?.abort();
      navigate(href({paged: lastPage}), {replace: true, force: true});
      return;
    }
    if (waitingForTypes) {
      read.current?.abort();
      setShown(query);
      setSearchText(query.s);
      setDraft(filterDraft(query));
      setPending(true);
      setProblem("");
      return;
    }
    if (ambiguousType) {
      read.current?.abort();
      setShown(query);
      setSearchText(query.s);
      setDraft(filterDraft(query));
      setEditing(undefined);
      setBulkEditing(false);
      setItems([]);
      setTotal(0);
      setProblem("");
      setPending(false);
      loaded.current = null;
      return;
    }
    const request = `${mode}?${libraryRequest(query, perPage, resolvedTypeID)}`;
    const quiet = props.quietReturn?.() ?? false;
    const previous = loaded.current;
    if (quiet && previous && previous.request === request && previous.revision === revision && previous.reload === reload) return;
    read.current?.abort();
    const controller = new AbortController();
    read.current = controller;
    setShown(query);
    setSearchText(query.s);
    setDraft(filterDraft(query));
    setEditing(undefined);
    setBulkEditing(false);
    setPending(true);
    setProblem("");
    loadLibraryPage(query, perPage, controller.signal, resolvedTypeID).then(page => {
      if (controller.signal.aborted) return;
      const last = Math.max(1, Math.ceil(page.total / perPage));
      if (!page.items.length && query.paged > last) {
        // The page emptied (articles moved away): show the last page that has rows.
        navigate(href({paged: last}), {replace: true, force: true});
        return;
      }
      setItems(page.items);
      setTotal(page.total);
      loaded.current = {request, revision, reload};
      setPending(false);
    }, error => {
      if (controller.signal.aborted) return;
      setItems([]);
      setTotal(0);
      setProblem(errorText(error));
      setPending(false);
    });
  }, [active, location.key, perPage, lastPage, revision, reload, mode, waitingForTypes, resolvedTypeID, ambiguousType?.key]);
  useEffect(() => () => read.current?.abort(), []);

  // Counts and filter choices follow the type and language filters and every change.
  const filterScope = `${filtersRequest(query, resolvedTypeID)}|${revision}|${reload}|${waitingForTypes ? "wait" : ambiguousType ? "ambig" : "ok"}`;
  useEffect(() => {
    setLoadingMore(false);
    setFilterProblem("");
    return () => moreFilters.current?.abort();
  }, [active, filterScope]);
  const loadMore = async () => {
    if (loadingMore || filtersLoaded.current !== filterScope) return;
    const controller = new AbortController();
    moreFilters.current = controller;
    setLoadingMore(true);
    setFilterProblem("");
    try {
      const result = await loadLibraryFilters(query, controller.signal, filters, resolvedTypeID);
      if (!controller.signal.aborted) setFilters(result);
    } catch (error) {
      if (!controller.signal.aborted) setFilterProblem(errorText(error));
    } finally {
      if (!controller.signal.aborted) setLoadingMore(false);
    }
  };
  useEffect(() => {
    if (!active || waitingForTypes || filtersLoaded.current === filterScope) return;
    if (ambiguousType) {
      filtersLoaded.current = null;
      setFilters(noLibraryFilters);
      return;
    }
    filtersLoaded.current = null;
    setFilters(noLibraryFilters);
    const controller = new AbortController();
    loadLibraryFilters(query, controller.signal, noLibraryFilters, resolvedTypeID).then(result => {
      if (controller.signal.aborted) return;
      setFilters(result);
      filtersLoaded.current = filterScope;
    }, () => { if (!controller.signal.aborted) setFilters(noLibraryFilters); });
    return () => controller.abort();
  }, [active, filterScope]);

  // Closing quick edit or bulk edit returns focus to the article's title.
  useEffect(() => {
    const id = focusAfter.current;
    if (!id || editing) return;
    const target = document.querySelector<HTMLElement>(`[data-content-id="${CSS.escape(id)}"]`);
    if (target) {
      target.focus();
      focusAfter.current = undefined;
    }
  }, [editing, items]);

  const run = async (action: Outcome["action"], work: () => Promise<ActionResult & {menuItems?: number}>) => {
    if (busy) return;
    setBusy(true);
    setOutcome(undefined);
    const result = await work();
    setBusy(false);
    selection.clear();
    setBulkEditing(false);
    setOutcome({...result, action});
    if (result.done.length && (action === "trash" || action === "restore" || action === "purge")) props.onChanged();
    else if (result.done.length || result.failed.some(failure => [conflictMessage, pendingMessage, skippedMessage].includes(failure.reason))) setReload(value => value + 1);
  };
  const selectedItems = items.filter(item => selection.selected.has(item.content_id));
  const confirmTrash = (chosen: LibraryItem[]) => {
    if (!chosen.some(item => libraryState(item) !== "draft")) return true;
    return window.confirm(chosen.length === 1 ?
      t("Move “{title}” to Trash? This withdraws its publication and cancels any schedule. You can restore it as a draft.", {title: articleTitle(chosen[0], t)}) :
      t("Move the selected articles to Trash? Their publications are withdrawn and schedules canceled. You can restore them as drafts."));
  };
  const trashSome = (chosen: LibraryItem[]) => {
    if (chosen.length && confirmTrash(chosen)) void run("trash", () => trashArticles(chosen));
  };
  const applyBulk = (action: string) => {
    if (action === "restore") void run("restore", () => restoreArticles(selectedItems));
    else if (action === "purge") { if (selectedItems.length) setPurging(selectedItems); }
    else if (action === "trash") trashSome(selectedItems);
    else if (action === "move-garden") { if (selectedItems.length) { setEditing(undefined); setBulkEditing(false); setMovingItems(selectedItems); } }
    else if (action === "transfer" || action === "edit" || action === "add-tag" || action === "remove-tag" || action === "add-category" || action === "remove-category") { setEditing(undefined); setBulkEditing(action); }
  };
  const paths = {types, timeZone: session.site_dates?.time_zone, defaultLocale: session.site_languages?.default ?? "en"};
  const applyStatus = (target: StatusTarget, options?: StatusOptions) => void run("status", () => setArticleStatus(selectedItems, target, paths, options));
  // The dialog stays open, showing progress, until every chosen article is done.
  const confirmPurge = () => {
    const chosen = purging ?? [];
    void run("purge", () => purgeArticles(chosen,
      tt("A retained revision still embeds this section, or a worker is delivering its events."))).then(() => setPurging(undefined));
  };

  const gardenState = resolveActiveGarden(session, location.query);
  const canPurge = Boolean(session.can_purge || can(session, "settings"));
  const showGardenColumn = gardenState.multiGarden && !gardenState.activeGarden;
  const columns = libraryColumns({t, locale, types, typeName: type => typeLabels(type).singular,
    gardens: session.gardens, gardenHeader: tg("Garden"), showGardenColumn,
    trash, currentID: props.currentID, locales: filters.locales,
    articleHref: props.articleHref, filterHref: change => libraryHref({...emptyLibraryQuery, garden: query.garden, type: query.type, ...change}, deskHref)});
  const rowActions = (item: LibraryItem): TableRowAction[] => {
    const title = articleTitle(item, t);
    if (trash) {
      const restore: TableRowAction[] = canTrash(session) ? [{key: "restore", label: t("Restore as draft"), ariaLabel: t("Restore {title} as draft", {title}),
        onSelect: () => void run("restore", () => restoreArticles([item])), disabled: busy}] : [];
      return canPurge ? [...restore, {key: "purge", label: tt("Delete permanently"), ariaLabel: tt("Delete “{title}” permanently", {title}),
        tone: "danger", disabled: busy, onSelect: () => { setOutcome(undefined); setPurging([item]); }}] : restore;
    }
    const actions: TableRowAction[] = [{key: "edit", label: t(can(session, "content") ? "Edit" : "View draft"), href: props.articleHref(item.content_id),
      ariaLabel: can(session, "content") ? t("Edit “{title}”", {title}) : undefined}];
    if (can(session, "content")) actions.push({key: "quick", label: t("Quick edit"), ariaLabel: t("Quick edit “{title}”", {title}), disabled: busy,
      onSelect: () => { setBulkEditing(false); setOutcome(undefined); setEditing(item.content_id); }});
    if (can(session, "content") || can(session, "own_content")) actions.push({key: "duplicate", label: t("Duplicate"), ariaLabel: t("Duplicate “{title}”", {title}), disabled: busy,
      onSelect: () => {
        setBulkEditing(false);
        setEditing(undefined);
        setBusy(true);
        setOutcome(undefined);
        void duplicateArticle(item.content_id).then(copy => {
          setOutcome({action: "duplicate", title: copy.title || title, duplicatedID: copy.content_id, done: [item], failed: []});
          setReload(value => value + 1);
          props.onChanged();
        }, error => {
          setOutcome({action: "duplicate", done: [], failed: [{item, reason: errorText(error)}]});
        }).finally(() => setBusy(false));
      }});
    if (gardenState.multiGarden && can(session, "content") && item.translation_group_id) actions.push({
      key: "move-garden", label: tg("Move to garden"), disabled: busy,
      onSelect: () => { setBulkEditing(false); setEditing(undefined); setMovingItems([item]); },
    });
    if (canTrash(session)) actions.push({key: "trash", label: t("Move to Trash"), ariaLabel: t("Move “{title}” to Trash", {title}),
      tone: "danger", disabled: busy, onSelect: () => trashSome([item])});
    const live = publicArticleURL(item, session.public_origin, siteLanguagesForGarden(session, item.garden_id));
    if (live) actions.push({key: "view", label: t("View"), href: live, external: true, ariaLabel: t("View “{title}” on the site", {title})});
    const stats = statsAction(item.content_id, title);
    if (stats) actions.push(stats);
    return actions;
  };

  const counts = filters.counts;
  const view = (status: LibraryStatus, label: string, count: number | undefined): ListView => ({key: status || "all", label, count,
    current: query.status === status, href: libraryHref({...emptyLibraryQuery, garden: query.garden, type: query.type, lang: query.lang, status}, deskHref)});
  const shownView = (status: LibraryStatus, count: number | undefined) => query.status === status || (count ?? 0) > 0;
  const views: ListView[] = [view("", tv("All"), counts?.all)];
  if (counts && session.user_id && shownView("mine", counts.mine) && counts.mine !== counts.all) views.push(view("mine", tv("Mine"), counts.mine));
  for (const [status, label, count] of [["published", tv("Published"), counts?.published], ["drafts", tv("Drafts"), counts?.drafts],
    ["scheduled", tv("Scheduled"), counts?.scheduled], ["private", tv("Private"), counts?.private]] as const) {
    if (shownView(status, count)) views.push(view(status, label, count));
  }
  if (canTrash(session) && (!counts || counts.trash === undefined || shownView("trash", counts.trash))) views.push(view("trash", tv("Trash"), counts?.trash));

  const select = (name: keyof FilterDraft, label: string, all: string, options: [string, string][]) =>
    <select key={name} className="rc-input" aria-label={label} value={draft[name]} disabled={busy}
      onChange={event => setDraft(previous => ({...previous, [name]: event.target.value}))}>
      <option value="">{all}</option>
      {draft[name] && !options.some(([value]) => value === draft[name]) && <option value={draft[name]}>{draft[name]}</option>}
      {options.map(([value, text]) => <option key={value} value={value}>{text}</option>)}
    </select>;
  const categoryLabel = (labelsByLocale: Record<string, string>) =>
    labelsByLocale[locale] ?? labelsByLocale[query.lang] ?? Object.values(labelsByLocale)[0] ?? "—";
  const monthLabel = (month: string) =>
    new Intl.DateTimeFormat(locale, {month: "long", year: "numeric", timeZone: "UTC"}).format(new Date(`${month}-01T00:00:00Z`));
  // Owner, category and date choices come from active articles, so Trash offers type and language only.
  const filterControls = [
    (types.length > 1 || draft.type) && select("type", t("Filter by type"), t("All types"),
      types.map(type => [typeQueryValue(type, types), typeDisambiguatedLabel(typeLabels(type).plural, type, types)])),
    (filters.locales.length > 1 || draft.lang) && select("lang", t("Filter by language"), t("All languages"), filters.locales.map(value => [value, value])),
    !trash && (filters.categories.length > 0 || draft.category) && select("category", t("Filter by category"), t("All categories"),
      filters.categories.map(term => [term.term_id, categoryLabel(term.labels)])),
    !trash && (filters.authors.length > 1 || draft.author) && select("author", t("Filter by owner"), t("All owners"),
      filters.authors.map(author => [author.user_id, author.username || t("Unknown owner")])),
    !trash && (filters.months.length > 0 || draft.month) && select("month", t("Filter by date"), t("All dates"), filters.months.map(month => [month, monthLabel(month)])),
  ].filter(Boolean);
  const filterBar = filterControls.length ? <div ref={filterBarRef} className="ps-list-filters" role="group" aria-label={t("Filter articles")}>
    {filterControls}
    {!trash && filters.next && <button type="button" className="rc-button" disabled={busy || loadingMore} onClick={() => void loadMore()}>{workspace("Load more")}</button>}
    {filterProblem && <span role="alert" lang="en">{filterProblem}</span>}
    <button type="button" className="rc-button" disabled={busy} onClick={() => navigate(href(draft))}>{t("Filter")}</button>
  </div> : undefined;

  const bulkActions = trash ?
    [...(canTrash(session) ? [{value: "restore", label: t("Restore as drafts")}] : []),
      ...(canPurge ? [{value: "purge", label: tt("Delete permanently")}] : [])] :
    [...(can(session, "publish") ? [{value: "edit", label: t("Edit status")}] : []),
      ...(canTrash(session) ? [{value: "trash", label: t("Move to Trash")}] : []),
      ...(can(session, "users") ? [{value: "transfer", label: t("Transfer ownership")}] : []),
      ...(gardenState.multiGarden && can(session, "content") ? [{value: "move-garden", label: tg("Move to garden")}] : []),
      ...(can(session, "content") ? [
        {value: "add-category", label: t("Add category to drafts")},
        {value: "remove-category", label: t("Remove category from drafts")},
        {value: "add-tag", label: t("Add tag to drafts")},
        {value: "remove-tag", label: t("Remove tag from drafts")},
      ] : [])];
  const filtered = libraryFiltered(query) || (!trash && query.status !== "");
  const activeType = !trash ? matchedType : undefined;
  const emptyMessage = trash ? t(filtered ? "No matching articles in Trash." : "Trash is empty.") :
    filtered ? t("No articles found.") : t("No articles yet.");
  const empty = <div className="ps-list-empty">
    <DeskIcon name={trash ? "trash" : "articles"} size={28}/>
    <p>{emptyMessage}</p>
    {!trash && !filtered && <p className="ps-muted">{t(props.onNew ? "Use New article to write your first draft." : "No articles are available with your access.")}</p>}
    <div className="ps-actions">
      {!trash && props.onNew && (!filtered || Boolean(activeType)) && <button type="button" className="ps-primary btn btn-primary" onClick={() => props.onNew?.(activeType?.type_id)}>
        {activeType ? t("New {type}", {type: activeType.label}) : t("New article")}
      </button>}
      {filtered && libraryFiltered(query) && <a className="rc-button" href={libraryHref({...emptyLibraryQuery, status: query.status}, deskHref)}>{t("Clear filters")}</a>}
    </div>
  </div>;
  const failureText = (reason: string, item: LibraryItem) => reason === termLimitMessage && session.max_terms_per_revision !== undefined ?
    field("{label} allows at most {count}.", {label: workspace("Categories and tags"), count: session.max_terms_per_revision}) :
    reason === lastPathTakenMessage ? t("Its previous address {path} is now used by another page. Open Edit to choose a new path.", {path: item.last_path ?? ""}) :
    [conflictMessage, pendingMessage, skippedMessage, ...ownershipMessages].includes(reason) ? t(reason as LibraryMessage) : <span lang="en">{reason}</span>;
  const successText = (current: Outcome) => {
    if (current.action === "status") return formatStatusOutcome(current, t);
    const count = current.done.length;
    switch (current.action) {
    case "trash": return count === 1 ? t("Article moved to Trash.") : t("{count} articles moved to Trash.", {count});
    case "restore": return count === 1 ? t("Article restored as an unpublished draft.") : t("{count} articles restored as unpublished drafts.", {count});
    case "purge": return [count === 1 ? tt("Article deleted permanently.") : tt("{count} articles deleted permanently.", {count}),
      current.menuItems ? tt("Menu items removed: {count}.", {count: current.menuItems}) : ""].filter(Boolean).join(" ");
    case "quick": return t("“{title}” updated.", {title: current.title ?? articleTitle(current.done[0], t)});
    case "duplicate": return t("Draft copy “{title}” created.", {title: current.title ?? ""});
    default: return count === 1 ? t("“{title}” updated.", {title: articleTitle(current.done[0], t)}) : t("{count} articles updated.", {count});
    }
  };
  const editingItem = editing ? items.find(item => item.content_id === editing) : undefined;
  const screenTitle = trash ? t("Trash") : activeType ? typeLabels(activeType).plural : t("Articles");
  useDocumentTitle(activeType && !trash ? screenTitle : undefined);

  return <section className={trash ? "ps-content-list ps-trash-list" : "ps-content-list ps-article-library"} aria-label={screenTitle}>
    <ScreenHeader title={screenTitle}
      action={!trash && props.onNew && !ambiguousType ? {label: activeType ? typeLabels(activeType).addNew : t("New article"), onSelect: () => props.onNew?.(activeType?.type_id)} : undefined}
      actions={<>
        {!trash && can(session, "content") && !ambiguousType && <button type="button" className="rc-button" disabled={busy}
          onClick={() => { setEditing(undefined); setBulkEditing(false); setFindReplacing(open => !open); }}>{t("Find & replace")}</button>}
        {props.onReturn && <button type="button" className="rc-button" onClick={props.onReturn}>{t("Return to editor")}</button>}
        {query.s && <span className="ps-list-subtitle">{t("Search results for “{query}”", {query: query.s})}{" "}
          <a href={href({s: ""})}>{t("Clear search")}</a></span>}
      </>}
      meta={<ScreenOptions label={labels.screenOptions} applyLabel={labels.apply}
        columns={{legend: labels.columns, onToggle: (key, checked) => {
          const next = new Set(hidden);
          if (checked) next.delete(key); else next.add(key);
          setHidden(next);
        }, items: optionalLibraryColumns.map(key => ({key, checked: !hidden.has(key),
          label: t(({author: "Owner", type: "Type", categories: "Categories", languages: "Languages", date: "Date"} as const)[key])}))}}
        perPage={{label: labels.perPage, legend: labels.pagination, value: perPage, min: 1, max: 100, onApply: value => {
          setPerPage(value);
          if (query.paged > 1) navigate(href({paged: 1}), {replace: true});
        }}}/>}>
      {props.notice}
      {moveNotice && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setMoveNotice("")}><p>{moveNotice}</p></Notice>}
      {!pending && total > lastPage * perPage && <Notice tone="warning">
        <p>{displayedArticleCount(locale, lastPage * perPage)} / {new Intl.NumberFormat(locale).format(total)}</p>
        {filterBar && <button type="button" className="rc-button" onClick={() => filterBarRef.current?.querySelector("select")?.focus()}>{t("Filter articles")}</button>}
      </Notice>}
      {outcome && (outcome.done.length > 0 || (outcome.unchanged?.length ?? 0) > 0) &&
        <Notice tone={outcome.done.length > 0 ? "success" : "info"} onDismiss={() => setOutcome({...outcome, done: [], unchanged: []})} dismissLabel={labels.dismiss}>
        <p>{successText(outcome)}</p>
        {outcome.action === "trash" && canTrash(session) && <button type="button" className="rc-button" disabled={busy}
          onClick={() => void run("restore", () => restoreArticles(outcome.done))}>{t(outcome.done.length === 1 ? "Restore as draft" : "Restore as drafts")}</button>}
        {outcome.action === "restore" && outcome.done.length === 1 && <button type="button" className="rc-button"
          onClick={() => props.onOpen(outcome.done[0].content_id)}>{t("Open restored draft")}</button>}
        {outcome.action === "duplicate" && outcome.duplicatedID && <button type="button" className="rc-button"
          onClick={() => props.onOpen(outcome.duplicatedID!)}>{t("Open copy")}</button>}
      </Notice>}
      {query.without && <Notice tone="info"><p>{t("Only articles without a value for one field are shown.")}</p></Notice>}
      {outcome && !!outcome.missingPictures?.length && <Notice tone="warning" dismissLabel={labels.dismiss} onDismiss={() => setOutcome({...outcome, missingPictures: []})}>
        <p>{pictures("Visitors do not see all pictures of these articles yet: {titles}. Open an article to prepare them.",
          {titles: outcome.missingPictures.map(item => articleTitle(item, t)).join(", ")})}</p>
      </Notice>}
      {outcome && outcome.failed.length > 0 && <Notice tone="error">
        <p>{outcome.savedRevision ? t("Draft revision {revision} saved. Could not change the status.", {revision: outcome.savedRevision}) :
          outcome.failed.length === 1 && !outcome.done.length ?
          t("Could not update “{title}”.", {title: articleTitle(outcome.failed[0].item, t)}) :
          t("Could not update {count} articles:", {count: outcome.failed.length})}</p>
        <ul>{outcome.failed.map(failure => <li key={failure.item.content_id}>
          <span lang={failure.item.title ? failure.item.locale : undefined}>{articleTitle(failure.item, t)}</span> — {failureText(failure.reason, failure.item)}
        </li>)}</ul>
      </Notice>}
    </ScreenHeader>
    <p className="rc-visually-hidden" role="status">{pending || problem || ambiguousType ? "" : items.length > 0 ? displayedArticleCount(locale, items.length) :
      emptyMessage}</p>
    {ambiguousType ? <Notice tone="warning">
      <p>{t("More than one content type uses “{key}”. Choose a type to view its articles.", {key: ambiguousType.key})}</p>
      <div className="ps-actions">
        {ambiguousType.matches.map(match => <a key={match.type_id} className="rc-button"
          href={href({type: typeQueryValue(match, types)})}>
          {typeDisambiguatedLabel(typeLabels(match).plural, match, types)}
        </a>)}
      </div>
    </Notice> : <EditableListTable label={trash ? t("Trash") : t("Articles")} rows={items} rowKey={item => item.content_id}
      rowLabel={item => articleTitle(item, t)} columns={columns} hiddenColumns={hidden} rowActions={rowActions}
      selection={bulkActions.length ? selection : undefined}
      sort={librarySort(query)} sortHref={sort => href({orderby: sort.key as LibraryQuery["orderby"], order: sort.direction})}
      loading={pending} empty={empty}
      problem={problem ? <Notice tone="error">
        <p>{t(trash ? "Could not load Trash." : "Could not load articles.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setReload(value => value + 1)}>{t("Retry")}</button>
      </Notice> : undefined}
      labels={{...labels.listTable, loading: t(trash ? "Loading Trash…" : "Loading articles…")}}
      views={{label: tv("Filter articles by status"), views}}
      search={trash ? undefined : {label: t("Search articles"), buttonLabel: t("Search"), value: searchText, onChange: setSearchText,
        disabled: busy, onSubmit: value => navigate(href({s: value}))}}
      bulkActions={bulkActions.length ? {actions: bulkActions, label: labels.bulkActions, applyLabel: labels.apply, disabled: busy || pending,
        selectedLabel: count => t("{count} selected", {count}), onApply: applyBulk} : undefined}
      filters={filterBar}
      pagination={{page: Math.min(query.paged, lastPage), pageCount: Math.min(lastPage, Math.max(1, Math.ceil(total / perPage))), total, labels: labels.paginationLabels,
        hrefFor: page => href({paged: page}), disabled: busy}}
      editing={editingItem ? {key: editingItem.content_id, render: item => <QuickEdit item={item} paths={paths} canPublish={can(session, "publish")}
        onCancel={() => { focusAfter.current = item.content_id; setEditing(undefined); }}
        onSaved={(title, partial, missesPictures) => {
          focusAfter.current = item.content_id;
          setEditing(undefined);
          setOutcome(partial ? {action: "quick", savedRevision: partial.revision, done: [], failed: [{item: {...item, title}, reason: partial.reason}]} :
            {action: "quick", title, done: [item], failed: [], missingPictures: missesPictures ? [{...item, title}] : []});
          setReload(value => value + 1);
        }}/>} : undefined}
      panel={findReplacing && !trash ? <FindReplacePanel garden={query.garden || undefined} typeID={resolvedTypeID} locale={query.lang || undefined}
        onApplied={() => { setReload(value => value + 1); props.onChanged(); }}
        onCancel={() => setFindReplacing(false)}/> :
        bulkEditing === "transfer" && selectedItems.length > 0 ? <TransferOwner count={selectedItems.length} busy={busy}
        cancel={() => setBulkEditing(false)} transfer={owner => void run("transfer", () => transferOwnership(selectedItems, owner))}/> :
        bulkEditing && bulkEditing !== "transfer" && selectedItems.length > 0 ? <BulkEdit key={bulkEditing + selectedItems[0].locale} action={bulkEditing}
        onTag={tag => void run("tags", () => retagDrafts(selectedItems, tag, bulkEditing === "add-tag" || bulkEditing === "add-category", session.max_terms_per_revision))} items={selectedItems} types={types} busy={busy}
        onRemove={id => { const next = new Set(selection.selected); next.delete(id); selection.onChange(next); }}
        onCancel={() => setBulkEditing(false)} onApply={applyStatus}/> : undefined}/>}
    {purging && <PurgeDialog items={purging} busy={busy} onConfirm={confirmPurge} onCancel={() => setPurging(undefined)}/>}
    {movingItems && movingItems.length > 0 && (
      <GardenMoveDialog
        session={session}
        mode="articles"
        groupIDs={movingItems.map(item => item.translation_group_id).filter((id): id is string => Boolean(id))}
        sourceGardenID={new Set(movingItems.map(i => i.garden_id).filter(Boolean)).size === 1 ? movingItems[0].garden_id : undefined}
        onCancel={() => setMovingItems(undefined)}
        onMoved={({movedGroups, movedItems, targetGarden}) => {
          setMovingItems(undefined);
          selection.clear();
          setMoveNotice(tg("Moved {groups} article group(s) ({items} edition(s)) to {garden}.", {
            groups: movedGroups, items: movedItems, garden: targetGarden.name,
          }));
          setReload(value => value + 1);
          props.onChanged();
        }}
      />
    )}
  </section>;
}
