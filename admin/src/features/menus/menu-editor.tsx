import {useCallback, useEffect, useId, useLayoutEffect, useRef, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import type {ContentType} from "../../api";
import {APIError, errorText, canonicalJSON} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {locationLabel, locationsPath, menuLabel} from "./menus-addresses";
import {articleHref, MenuItemRow} from "./menu-item-row";
import type {ItemTarget} from "./menu-item-row";
import {editableItems, invalidItems, itemCount, maxMenuDepth, maxMenuItems, nameProblem, savedEntries} from "./menu-items";
import type {MenuItem} from "./menu-items";
import {MenuSources} from "./menu-sources";
import {assignLocations, deleteMenu, loadArticleSummaries, loadMenu, loadMenuHistory, loadTerms, restoreMenuVersion, saveMenu} from "./menus-api";
import type {ArticleSummary, Menu, MenuEntry, MenuHistoryEntry, MenuLocations, TermChoice} from "./menus-api";
import {menusMessages} from "./menus-messages";
import {SortableTree} from "./ui/sortable-tree";
import {availableMoves, findPath, flattenTree, moveNode, nodeAt, updateNode} from "./ui/tree-moves";
import type {TreeMove} from "./ui/tree-moves";
import {useAnnouncer} from "./ui/use-announcer";

// The chosen menu: its name, the add-items column, the structure as a sortable tree, the
// display locations, Save and Delete. Saving sends the whole tree with the version read; a
// newer version on the server opens a review instead of overwriting it.

const indent = 30;

function parentOf(items: readonly MenuItem[], id: string): MenuItem | undefined {
  const path = findPath(items, id);
  return path && path.length > 1 ? nodeAt(items, path.slice(0, -1)) : undefined;
}

function previousSibling(items: readonly MenuItem[], id: string): MenuItem | undefined {
  const path = findPath(items, id);
  if (!path || path[path.length - 1] === 0) return undefined;
  return nodeAt(items, [...path.slice(0, -1), path[path.length - 1] - 1]);
}

function contentIDs(items: readonly MenuItem[]): string[] {
  return [...new Set(flattenTree(items).filter(entry => entry.node.kind === "article").map(entry => entry.node.contentID))];
}

/** The location keys that show this menu: own assignment to it, or falling back to it by key. */
function showingLocations(locations: MenuLocations, menuKey: string, saved: boolean): Set<string> {
  return new Set(locations.locations.filter(row => (!row.inherited && row.menu_key === menuKey) || (saved && !row.menu_key && row.location === menuKey)).map(row => row.location));
}

export function MenuEditor({garden = "", locale, menuKey, locations, initialLocations, onAssigned, types, maxItems = maxMenuItems, maxDepth = maxMenuDepth, onDirty, onBusy, onSaved, onDeleted}: {
  garden?: string;
  locale: string;
  menuKey: string;
  locations: MenuLocations;
  initialLocations: ReadonlySet<string> | undefined;
  onAssigned: (locations: MenuLocations) => void;
  types: readonly ContentType[];
  maxItems?: number;
  maxDepth?: number;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
  onSaved: (message: string) => void;
  onDeleted: (message: string) => void;
}) {
  const t = useMessages(menusMessages);
  const labels = useAdminPatternLabels();
  const id = useId();
  const {announce, region} = useAnnouncer();
  const [menu, setMenu] = useState<Menu>();
  const [items, setItems] = useState<MenuItem[]>([]);
  const [name, setName] = useState("");
  const [publicAPI, setPublicAPI] = useState(false);
  const [choices, setChoices] = useState<ReadonlyMap<string, boolean>>(() => new Map(Array.from(initialLocations ?? [], key => [key, true] as const)));
  const [assignmentError, setAssignmentError] = useState("");
  const [loadProblem, setLoadProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [showProblems, setShowProblems] = useState(false);
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set());
  const snapshots = useRef(new Map<string, MenuItem>());
  const [latest, setLatest] = useState<Menu>();
  const [review, setReview] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [historyError, setHistoryError] = useState("");
  const [historyItems, setHistoryItems] = useState<MenuHistoryEntry[]>([]);
  const [summaries, setSummaries] = useState<ReadonlyMap<string, ArticleSummary>>(() => new Map());
  const [summariesLoaded, setSummariesLoaded] = useState(false);
  const [terms, setTerms] = useState<ReadonlyMap<string, TermChoice>>();
  const pendingFocus = useRef<{id: string; selector: string}>(undefined);
  const tree = useRef<HTMLDivElement>(null);

  const saved = !!menu && menu.version > 0;
  const showing = showingLocations(locations, menuKey, saved);
  const changes = locations.locations.flatMap(({location, menu_key, inherited}) => {
    const want = choices.get(location);
    const ownKey = inherited ? "" : menu_key;
    return want === undefined || want === showing.has(location) ? [] : [{location, expected_menu_key: ownKey, menu_key: want ? menuKey : ""}];
  });
  const treeDirty = !!menu && (name !== menu.name || publicAPI !== !!menu.public || canonicalJSON(savedEntries(items)) !== canonicalJSON(menu.entries));
  const dirty = treeDirty || changes.length > 0;
  const needsItems = !items.length && changes.some(change => change.menu_key);
  const saveLabel = assignmentError && !treeDirty && dirty ? t("Retry display locations") : t("Save menu");
  const locked = busy || review;
  const total = itemCount(items);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => onBusy(busy), [busy, onBusy]);

  const accept = useCallback((loaded: Menu) => {
    const next = editableItems(loaded.entries);
    setMenu(loaded);
    setItems(next);
    setName(loaded.name);
    setPublicAPI(!!loaded.public);
    setOpen(new Set());
    snapshots.current.clear();
    return next;
  }, []);

  useEffect(() => {
    const request = new AbortController();
    setLoadProblem("");
    loadMenu(locale, menuKey, request.signal, garden).then(accept, error => { if (!request.signal.aborted) setLoadProblem(errorText(error)); });
    return () => request.abort();
  }, [locale, menuKey, garden, attempt, accept]);

  // Titles and types of linked articles, for the item types and "Original".
  const linked = contentIDs(items).join(",");
  useEffect(() => {
    const missing = linked ? linked.split(",").filter(contentID => !summaries.has(contentID)) : [];
    if (!missing.length) {
      setSummariesLoaded(true);
      return;
    }
    const request = new AbortController();
    setSummariesLoaded(false);
    loadArticleSummaries(missing, request.signal).then(found => {
      setSummaries(previous => new Map([...previous, ...found.map(summary => [summary.content_id, summary] as const)]));
      setSummariesLoaded(true);
    }, () => undefined);
    return () => request.abort();
  }, [linked]);

  const hasTerms = flattenTree(items).some(entry => entry.node.kind === "term");
  useEffect(() => {
    if (!hasTerms || terms) return;
    const request = new AbortController();
    Promise.all([loadTerms("category", locale, request.signal, garden), loadTerms("tag", locale, request.signal, garden)]).then(([categories, tags]) => {
      setTerms(new Map([...categories, ...tags].map(term => [term.term_id, term] as const)));
    }, () => undefined);
    return () => request.abort();
  }, [hasTerms, terms, locale, garden]);

  useLayoutEffect(() => {
    const focus = pendingFocus.current;
    if (!focus) return;
    pendingFocus.current = undefined;
    const row = tree.current?.querySelector(`[data-menu-item="${CSS.escape(focus.id)}"]`);
    const element = row?.querySelector<HTMLElement>(focus.selector) ?? row?.querySelector<HTMLElement>("[data-move]") ?? row?.querySelector<HTMLElement>("[data-menu-toggle]");
    element?.focus();
  });

  const typeLabel = (typeID: string) => types.find(type => type.type_id === typeID)?.label;
  const targetOf = (item: MenuItem): ItemTarget => {
    switch (item.kind) {
      case "article": {
        const summary = summaries.get(item.contentID);
        if (!summary) return {type: t("Article"), missing: summariesLoaded};
        return {type: typeLabel(summary.type_id) ?? t("Article"), original: summary.title || t("(no title)"), href: articleHref(item.contentID)};
      }
      case "term": {
        const term = terms?.get(item.termID);
        if (!term) return {type: t("Category or tag"), missing: !!terms};
        return {type: term.kind === "category" ? t("Category") : t("Tag"), original: term.label,
          href: deskHref(`taxonomies/${term.kind}/${term.term_id}`, {locale, ...(garden ? {garden} : {})})};
      }
      case "group": return {type: t("Group")};
      default: return {type: t("Custom link")};
    }
  };

  const toggle = (item: MenuItem) => setOpen(previous => {
    const next = new Set(previous);
    if (next.has(item.id)) next.delete(item.id);
    else {
      next.add(item.id);
      snapshots.current.set(item.id, item);
    }
    return next;
  });
  const change = (itemID: string, values: Partial<MenuItem>) => setItems(previous => updateNode(previous, itemID, item => ({...item, ...values})));
  const move = (item: MenuItem, direction: TreeMove) => {
    const label = item.label.trim() || t("(no label)");
    const before = {previous: previousSibling(items, item.id), parent: parentOf(items, item.id)};
    const next = moveNode(items, item.id, direction, maxDepth);
    if (next === items) return;
    setItems(next);
    pendingFocus.current = {id: item.id, selector: `[data-move="${direction}"]`};
    const parent = parentOf(next, item.id);
    const path = findPath(next, item.id) ?? [];
    const siblings = path.length > 1 ? nodeAt(next, path.slice(0, -1))?.children.length ?? 0 : next.length;
    const position = t("Position {position} of {count}.", {position: (path[path.length - 1] ?? 0) + 1, count: siblings});
    const text = direction === "under" ? t("{label} is now a sub item of {parent}.", {label, parent: before.previous?.label.trim() || t("(no label)")})
      : direction === "out" ? t("{label} moved out from under {parent}.", {label, parent: before.parent?.label.trim() || t("(no label)")})
        : direction === "top" ? t("{label} moved to the top.", {label})
          : direction === "up" ? t("{label} moved up one.", {label}) : t("{label} moved down one.", {label});
    announce(`${text} ${parent ? t("Sub item of {parent}.", {parent: parent.label.trim() || t("(no label)")}) : ""} ${position}`.replace(/\s+/g, " ").trim());
  };
  const remove = (item: MenuItem) => {
    // As in WordPress, sub items move up into the removed item's place.
    const flat = flattenTree(items);
    const index = flat.findIndex(entry => entry.node.id === item.id);
    if (index < 0) return;
    // Focus moves to the first sub item (now in its place), else the next item, else the previous one.
    const following = flat[index + 1] ?? flat[index - 1];
    const promote = (nodes: MenuItem[]): MenuItem[] => nodes.flatMap(node => node.id === item.id ? node.children : [{...node, children: promote(node.children)}]);
    setItems(promote(items));
    setOpen(previous => { const next = new Set(previous); next.delete(item.id); return next; });
    snapshots.current.delete(item.id);
    announce(t("{label} removed.", {label: item.label.trim() || t("(no label)")}));
    if (following) pendingFocus.current = {id: following.node.id, selector: "[data-menu-toggle]"};
    else requestAnimationFrame(() => document.getElementById(`${id}-structure`)?.focus());
  };
  const cancel = (item: MenuItem) => {
    const snapshot = snapshots.current.get(item.id);
    if (snapshot) change(item.id, {label: snapshot.label, url: snapshot.url, query: snapshot.query, title: snapshot.title, rel: snapshot.rel, className: snapshot.className, newTab: snapshot.newTab});
    setOpen(previous => { const next = new Set(previous); next.delete(item.id); return next; });
    pendingFocus.current = {id: item.id, selector: "[data-menu-toggle]"};
  };

  const save = async () => {
    if (!menu || locked || needsItems) return;
    setProblem("");
    const invalid = invalidItems(items);
    if (invalid.length || nameProblem(name)) {
      setShowProblems(true);
      setOpen(previous => new Set([...previous, ...invalid]));
      setProblem(t("Fix the marked fields before saving."));
      if (invalid.length) pendingFocus.current = {id: invalid[0], selector: "[aria-invalid=true]"};
      else document.getElementById(`${id}-name`)?.focus();
      return;
    }
    setBusy(true);
    try {
      const updated = treeDirty || !saved ? await saveMenu(locale, menuKey, menu.version, savedEntries(items), name.trim(), garden, publicAPI) : menu;
      accept(updated);
      setShowProblems(false);
      if (changes.length) {
        try {
          onAssigned(await assignLocations(locale, changes, garden));
        } catch (error) {
          setAssignmentError(errorText(error));
          return;
        }
      }
      setAssignmentError("");
      setChoices(new Map());
      onSaved(t("Menu “{name}” saved.", {name: updated.name || updated.key}));
    } catch (error) {
      if (error instanceof APIError && error.status === 412) {
        setReview(true);
        try { setLatest(await loadMenu(locale, menuKey, undefined, garden)); } catch (reload) { setProblem(errorText(reload)); }
      } else setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const toggleHistory = async () => {
    if (historyOpen) {
      setHistoryOpen(false);
      return;
    }
    setHistoryOpen(true);
    setHistoryLoading(true);
    setHistoryError("");
    try {
      setHistoryItems(await loadMenuHistory(locale, menuKey, undefined, garden));
    } catch (error) {
      setHistoryError(errorText(error));
    } finally {
      setHistoryLoading(false);
    }
  };

  const restoreHistoryVersion = async (targetVersion: number) => {
    if (!menu || busy) return;
    setBusy(true);
    setProblem("");
    try {
      const updated = await restoreMenuVersion(locale, menuKey, menu.version, targetVersion, garden);
      accept(updated);
      setHistoryOpen(false);
      onSaved(t("Menu restored to version {version}.", {version: targetVersion}));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const deleteMenuNow = async () => {
    if (!menu) return;
    setBusy(true);
    setProblem("");
    try {
      await deleteMenu(locale, menuKey, menu.version, garden);
      onDirty(false);
      onDeleted(t("Menu “{name}” deleted.", {name: menu.name || menu.key}));
    } catch (error) {
      setConfirmDelete(false);
      setProblem(error instanceof APIError && error.status === 412 ? t("This menu changed since you opened it. Reload it before deleting.") : errorText(error));
    } finally {
      setBusy(false);
    }
  };

  if (!menu) {
    return loadProblem
      ? <Notice tone="error"><p>{t("Could not load this menu.")} <span lang="en">{loadProblem}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(previous => previous + 1)}>{t("Retry")}</button></Notice>
      : <p role="status" className="ps-menus-loading">{labels.listTable.loading}</p>;
  }
  const nameError = nameProblem(name);
  const declared = locations.locations.filter(row => row.declared || row.menu_key === menuKey);
  return <div className="ps-menus-columns">
    <MenuSources garden={garden} locale={locale} types={types} disabled={locked} capacity={Math.max(0, maxItems - total)} maxItems={maxItems} onAdd={(added, articles) => {
      setItems(previous => [...previous, ...added]);
      if (articles.length) setSummaries(previous => new Map([...previous, ...articles.map(article => [article.content_id, article] as const)]));
      announce(added.length === 1 ? t("{label} added to the menu.", {label: added[0].label}) : t("Items added to the menu: {count}.", {count: added.length}));
    }}/>
    <form className="ps-menus-editor" aria-labelledby={`${id}-structure`} noValidate onSubmit={event => { event.preventDefault(); void save(); }}>
      <div className="ps-menus-editor-bar">
        <label htmlFor={`${id}-name`}>{t("Menu name")}</label>
        <input id={`${id}-name`} className="form-control ps-menus-name" value={name} disabled={locked} maxLength={160}
          aria-invalid={!!nameError} aria-describedby={nameError ? `${id}-name-error` : `${id}-key`} onChange={event => setName(event.target.value)}/>
        <span id={`${id}-key`} className="ps-menus-key">{t("Key")} <code>{menu.key}</code></span>
        <span className="ps-menus-grow"/>
        {saved && <button type="button" className="rc-button" disabled={locked} aria-expanded={historyOpen} onClick={() => void toggleHistory()}>{t("History")}</button>}
        <button type="submit" className="rc-button rc-button-primary" disabled={locked || !dirty || needsItems}>{saveLabel}</button>
        {nameError && <p id={`${id}-name-error`} className="ps-menus-error ps-menus-wide">{t(nameError)}</p>}
      </div>
      <div className="ps-menus-editor-body">
        {problem && <Notice tone="error" inline><p>{problem}</p></Notice>}
        {historyOpen && <section className="ps-menus-settings" aria-label={t("Menu history")}>
          <h3>{t("Menu history")}</h3>
          {historyLoading ? <p className="ps-menus-muted">{t("Loading history…")}</p>
            : historyError ? <Notice tone="error" inline><p>{t("Could not load menu history.")} <span lang="en">{historyError}</span></p></Notice>
              : historyItems.length === 0 ? <p className="ps-menus-muted">{t("No saved versions yet.")}</p>
                : <ol>{historyItems.map(entry => <li key={entry.version}>
                  <strong>{t("Version {version}", {version: entry.version})}</strong>{" "}
                  <span className="ps-menus-muted">· {entry.created_at} · {entry.entries.length}</span>{" "}
                  {entry.version !== menu.version && <button type="button" className="rc-button" disabled={busy}
                    onClick={() => void restoreHistoryVersion(entry.version)}>{t("Restore")}</button>}
                </li>)}</ol>}
        </section>}
        {assignmentError && dirty && <Notice tone="error" inline><p>{t("The menu was saved, but its display locations could not be updated.")} <span lang="en">{assignmentError}</span></p></Notice>}
        {review && <MenuConflict latest={latest} busy={busy}
          onKeep={() => { if (latest) { setMenu(latest); setReview(false); setLatest(undefined); } }}
          onUseLatest={() => { if (latest) { accept(latest); setChoices(new Map()); setAssignmentError(""); setReview(false); setLatest(undefined); } }}
          onRetry={() => { void loadMenu(locale, menuKey).then(setLatest, error => setProblem(errorText(error))); }}/>}
        <h2 id={`${id}-structure`} className="ps-menus-column-heading" tabIndex={-1}>{t("Menu structure")}</h2>
        <p className="ps-menus-help">{t("Drag the items into the order you prefer; drag right to make a sub item. Open an item to change its settings or to move it with the keyboard.")}</p>
        <div ref={tree}>
          {items.length === 0
            ? <p className="ps-menus-empty">{t("This menu has no items yet. Add pages, posts, terms or custom links from the column on the left.")}</p>
            : <SortableTree nodes={items} maxDepth={maxDepth} indent={indent} label={t("Menu structure")} disabled={locked}
              ghostLabel={item => item.label.trim() || t("(no label)")}
              onMove={(next, moved) => {
                setItems(next);
                const item = flattenTree(next).find(entry => entry.node.id === moved.id)?.node;
                const parent = parentOf(next, moved.id);
                if (item) announce(parent ? t("{label} is now a sub item of {parent}.", {label: item.label.trim() || t("(no label)"), parent: parent.label.trim() || t("(no label)")})
                  : t("{label} moved.", {label: item.label.trim() || t("(no label)")}));
              }}
              renderRow={({node, depth, dragged, dragHandle}) => <MenuItemRow item={node} depth={depth} open={open.has(node.id)} target={targetOf(node)}
                moves={availableMoves(items, node.id, maxDepth)} neighbours={{previous: previousSibling(items, node.id), parent: parentOf(items, node.id)}}
                dragHandle={dragHandle} dragged={dragged} locked={locked} showProblems={showProblems}
                onToggle={() => toggle(node)} onChange={values => change(node.id, values)} onMove={direction => move(node, direction)}
                onRemove={() => remove(node)} onCancel={() => cancel(node)}/>}/>}
        </div>
        <fieldset className="ps-menus-settings" disabled={locked}>
          <legend>{t("Menu settings")}</legend>
          <div className="ps-menus-settings-row">
            <label className="ps-menus-check">
              <input type="checkbox" className="form-check-input" checked={publicAPI} onChange={event => setPublicAPI(event.target.checked)}/>
              <span>{t("Expose in public navigation API")} <span className="ps-menus-muted">{t("Allow public clients to fetch this menu by key (?menu={key}).", {key: menu.key})}</span></span>
            </label>
          </div>
          {declared.length > 0 && <>
            {needsItems && <p className="ps-menus-help">{t("Add an item before assigning this menu to a display location.")}</p>}
            <div className="ps-menus-settings-row">
              <span className="ps-menus-settings-label" id={`${id}-display`}>{t("Display location")}</span>
              <div className="ps-menus-settings-options" role="group" aria-labelledby={`${id}-display`}>
                {declared.map(row => {
                  const byKey = saved && !row.menu_key && row.location === menuKey;
                  const other = row.menu_key && row.menu_key !== menuKey ? row.menu_key : "";
                  return <label key={row.location} className="ps-menus-check">
                    <input type="checkbox" className="form-check-input" checked={choices.get(row.location) ?? showing.has(row.location)} disabled={byKey}
                      onChange={event => {
                        setChoices(new Map(choices).set(row.location, event.target.checked));
                        setAssignmentError("");
                      }}/>
                    <span>{locationLabel(row, t("Primary menu")) ?? row.location}
                      {locationLabel(row, t("Primary menu")) && <>{" "}<code className="ps-menus-location-code">{row.location}</code></>}
                      {byKey && <span className="ps-menus-muted"> {t("(shown here because the keys match)")}</span>}
                      {other && <span className="ps-menus-muted"> {t("(currently set to: {menu})", {menu: other})}</span>}
                      {!row.declared && <span className="ps-menus-muted"> {t("(not used by the active theme)")}</span>}
                    </span>
                  </label>;
                })}
              </div>
              {saved && declared.some(row => row.location === menuKey && (!row.menu_key || row.menu_key === menuKey)) &&
                <p className="ps-menus-muted">{t("Without an assignment this location still shows the menu with the same key. Choose a replacement in Manage locations.")}{" "}
                  <a href={deskHref(locationsPath, {locale})}>{t("Manage locations")}</a></p>}
            </div>
          </>}
        </fieldset>
        {region}
      </div>
      <div className="ps-menus-editor-foot">
        {confirmDelete
          ? <div className="ps-menus-confirm" role="alert">
            <p>{t("Delete “{name}”? Locations that show it in this language stop showing it. This cannot be undone.", {name: menuLabel(menu)})}</p>
            <div className="ps-menus-confirm-actions">
              <button type="button" className="rc-button ps-menus-danger-button" disabled={busy} onClick={() => void deleteMenuNow()}>{t("Delete menu")}</button>
              <button type="button" className="rc-button" disabled={busy} onClick={() => setConfirmDelete(false)} autoFocus>{t("Keep it")}</button>
            </div>
          </div>
          : saved ? <button type="button" className="ps-menus-link ps-menus-danger" disabled={locked} onClick={() => setConfirmDelete(true)}>{t("Delete menu")}</button>
            : <span className="ps-menus-muted">{t("Not saved yet")}</span>}
        <span className="ps-menus-count">{t("Items: {count} of {max} · up to {depth} levels", {count: total, max: maxItems, depth: maxDepth})}</span>
        <span className="ps-menus-state" role="status">{dirty ? t("Unsaved changes") : saved ? t("Saved") : ""}</span>
        <button type="submit" className="rc-button rc-button-primary" disabled={locked || !dirty || needsItems}>{saveLabel}</button>
      </div>
    </form>
  </div>;
}

function MenuConflict({latest, busy, onKeep, onUseLatest, onRetry}: {
  latest: Menu | undefined;
  busy: boolean;
  onKeep: () => void;
  onUseLatest: () => void;
  onRetry: () => void;
}) {
  const t = useMessages(menusMessages);
  return <section className="ps-menus-conflict" aria-labelledby="ps-menus-conflict" role="alert">
    <h3 id="ps-menus-conflict">{t("This menu changed since you opened it.")}</h3>
    {latest ? <>
      <p>{t("Review the current menu. Keeping your edits replaces it when you save; using it drops your edits.")}</p>
      <details><summary>{t("Review the current menu")}</summary>
        <p>{t("Menu name")} <bdi>{latest.name || latest.key}</bdi></p>
        {latest.entries.length ? <SavedEntries entries={latest.entries}/> : <p>{t("The current menu has no items.")}</p>}
      </details>
      <div className="ps-menus-confirm-actions">
        <button type="button" className="rc-button" onClick={onKeep}>{t("Keep my edits")}</button>
        <button type="button" className="rc-button" onClick={onUseLatest}>{t("Use the current menu")}</button>
      </div>
    </> : <button type="button" className="rc-button" disabled={busy} onClick={onRetry}>{t("Retry")}</button>}
  </section>;
}

function SavedEntries({entries}: {entries: MenuEntry[]}) {
  const t = useMessages(menusMessages);
  return <ol>{entries.map((entry, index) => <li key={index}>
    {entry.label}{!entry.group && <span className="ps-menus-muted"> · {entry.url || entry.content_id || entry.term_id}
      {entry.title && <> · {entry.title}</>}{entry.rel && <> · {entry.rel}</>}{entry.new_tab && <> · {t("opens in a new tab")}</>}</span>}
    {entry.class && <> · {t("CSS classes (optional)")} <code>{entry.class}</code></>}
    {!!entry.children?.length && <SavedEntries entries={entry.children}/>}
  </li>)}</ol>;
}
