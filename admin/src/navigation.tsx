import {useEffect, useRef, useState} from "react";
import type {FormEvent, ReactNode} from "react";
import {api, APIError, errorText, writeJSON} from "./api";
import type {ArticleSummary} from "./api";
import {move, newID} from "./blocks";
import {useMessages} from "./desk-language";
import {menuMessages} from "./menu-messages";
import {moveMenuEntry} from "./menu-tree";

interface Entry {
  label: string; content_id?: string; term_id?: string; url?: string; group?: boolean;
  new_tab?: boolean; rel?: string; title?: string; children?: Entry[];
}
interface Menu {locale: string; key: string; version: number; entries: Entry[];}
interface MenuAddress {locale: string; key: string;}
interface SavedMenu {key: string; version: number;}
interface LinkTerm {term_id: string; kind: "category" | "tag"; label: string; slug: string;}
interface EditableEntry {
  id: string; label: string; kind: "article" | "term" | "url" | "group"; contentID: string; termID: string; url: string;
  newTab: boolean; rel: string; title: string; children: EditableEntry[];
}

const maxEntries = 100;
const maxDepth = 4;
const emptyEntry = (): EditableEntry => ({
  id: newID(), label: "", kind: "url", contentID: "", termID: "", url: "", newTab: false, rel: "", title: "", children: [],
});
const editable = (entries: Entry[]): EditableEntry[] => entries.map(entry => ({
  id: newID(), label: entry.label, kind: entry.group ? "group" : entry.content_id ? "article" : entry.term_id ? "term" : "url",
  contentID: entry.content_id ?? "", termID: entry.term_id ?? "", url: entry.url ?? "", newTab: entry.new_tab ?? false,
  rel: entry.rel ?? "", title: entry.title ?? "", children: editable(entry.children ?? []),
}));
const serialize = (items: EditableEntry[]): Entry[] => items.map(item => {
  const entry: Entry = {label: item.label};
  if (item.kind === "group") entry.group = true;
  else {
    if (item.kind === "article") entry.content_id = item.contentID;
    else if (item.kind === "term") entry.term_id = item.termID;
    else entry.url = item.url;
    if (item.newTab) entry.new_tab = true;
    if (item.rel) entry.rel = item.rel;
    if (item.title) entry.title = item.title;
  }
  if (item.children.length) entry.children = serialize(item.children);
  return entry;
});
const entryCount = (items: EditableEntry[]): number => items.reduce((total, entry) => total + 1 + entryCount(entry.children), 0);
const treeDepth = (items: EditableEntry[]): number => items.length ? 1 + Math.max(...items.map(entry => treeDepth(entry.children))) : 0;

function linkLabelError(label: string) {
  if (!label.trim()) return "Enter a label.";
  if (Array.from(label).length > 160) return "Use 160 characters or fewer.";
  return "";
}

function linkURLError(url: string) {
  if (!/^https:\/\//i.test(url) && !/^#\S*$/.test(url) && (!url.startsWith("/") || url.startsWith("//"))) {
    return "Use a site path, a section link such as #details, or an absolute HTTPS URL.";
  }
  if (new TextEncoder().encode(url).length > 2048) return "Use a URL of 2048 bytes or fewer.";
  return "";
}

function linkTitleError(title: string) {
  if (title && (!title.trim() || /\p{Cc}/u.test(title))) return "Enter a plain-text title or leave it blank.";
  if (Array.from(title).length > 160) return "Use 160 characters or fewer.";
  return "";
}

function updateSiblings(items: EditableEntry[], parent: number[], change: (siblings: EditableEntry[]) => EditableEntry[]): EditableEntry[] {
  if (!parent.length) return change(items);
  const [index, ...outer] = parent;
  return items.map((item, offset) => offset === index ? {...item, children: updateSiblings(item.children, outer, change)} : item);
}

export function Navigation({onDirty}: {onDirty: (dirty: boolean) => void}) {
  const t = useMessages(menuMessages);
  const [locale, setLocale] = useState("en");
  const [key, setKey] = useState("primary");
  const [address, setAddress] = useState<MenuAddress>({locale, key});
  const [listedLocale, setListedLocale] = useState(locale);
  const [listRevisions, setListRevisions] = useState(() => new Map<string, number>());
  const [dirty, setDirty] = useState(false);
  const localeInput = useRef<HTMLInputElement>(null);
  const keyInput = useRef<HTMLInputElement>(null);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  const openMenu = (destination: MenuAddress) => {
    const changing = destination.locale !== address.locale || destination.key !== address.key;
    if (changing && dirty && !window.confirm("Leave this menu without saving your changes?")) return;
    setLocale(destination.locale); setKey(destination.key); setListedLocale(destination.locale);
    if (changing) {
      setDirty(false);
      setAddress(destination);
    }
  };
  const refreshLists = (...locales: string[]) => setListRevisions(previous => {
    const updated = new Map(previous);
    for (const selected of locales) updated.set(selected, (previous.get(selected) ?? 0) + 1);
    return updated;
  });
  return <main className="ps-main ps-types ps-navigation" id="main">
    <div className="ps-page-heading"><h1>{t("Menus")}</h1></div>
    <section className="ps-menu-selection" aria-label={t("Select or create a menu")}>
    <form className="ps-menu-toolbar d-flex flex-wrap align-items-end gap-3" onSubmit={event => {event.preventDefault(); openMenu({locale, key});}}>
      <div className="ps-form-row d-flex gap-3">
        <label>{t("Locale")}<input className="form-control" required ref={localeInput} value={locale} maxLength={35} onChange={event => setLocale(event.target.value)} /></label>
        <label>{t("Menu key")}<input className="form-control" required ref={keyInput} value={key} maxLength={48} pattern="[a-z][a-z0-9]*(?:-[a-z0-9]+)*" onChange={event => setKey(event.target.value)} /></label>
      </div>
      <div className="ps-actions">
        <button type="submit">{t("Load menu")}</button>
        <button type="button" onClick={() => {
          if (localeInput.current?.reportValidity()) {setListedLocale(locale); refreshLists(locale);}
        }}>{t("Show saved menus")}</button>
        <button type="button" className="ps-menu-create" onClick={() => {setKey(""); keyInput.current?.focus();}}>{t("Create a new menu")}</button>
      </div>
    </form>
    <SavedMenus key={listedLocale} locale={listedLocale} revision={listRevisions.get(listedLocale) ?? 0}
      currentKey={address.locale === listedLocale ? address.key : ""} onOpen={menuKey => openMenu({locale: listedLocale, key: menuKey})} />
    <p className="ps-muted ps-menu-selection-help">{t("Load a saved menu, or enter a new menu key to start one. Changes are applied only when you save.")}</p>
    </section>
    <MenuEditor key={`${address.locale}/${address.key}`} address={address} onDirty={setDirty} onCreated={refreshLists} />
  </main>;
}

function SavedMenus({locale, revision, currentKey, onOpen}: {
  locale: string; revision: number; currentKey: string; onOpen: (key: string) => void;
}) {
  const t = useMessages(menuMessages);
  const [items, setItems] = useState<SavedMenu[]>([]);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const active = useRef<AbortController | null>(null);
  async function load(after = "") {
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setPending(true); setProblem("");
    if (!after) setNext("");
    const query = new URLSearchParams({limit: "50"});
    if (after) query.set("after", after);
    try {
      const page = await api<{items: SavedMenu[]; next?: string}>(`/navigation/${encodeURIComponent(locale)}?${query}`,
        "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      const entries = page.items ?? [];
      setItems(previous => after ? [...previous, ...entries.filter(item => !previous.some(menu => menu.key === item.key))] : entries);
      setNext(page.next ?? "");
    } catch (error) { if (!request.signal.aborted) setProblem(errorText(error)); }
    finally { if (!request.signal.aborted) setPending(false); }
  }
  useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, [locale, revision]);

  return <section className="ps-saved-menus d-flex flex-wrap align-items-center gap-3" aria-labelledby="saved-menus-heading">
    <h2 className="h6 mb-0" id="saved-menus-heading">{t("Saved menus")}</h2>
    <span className="ps-muted small">{locale}</span>
    {pending && <p role="status">{t("Loading saved menus…")}</p>}
    {problem && <p className="ps-notice" role="alert">{problem}</p>}
    {!pending && !problem && !items.length && <p>{t("No saved menus for this locale.")}</p>}
    {items.length > 0 && <ul>{items.map(item => <li key={item.key}>
      <button type="button" aria-current={item.key === currentKey ? "true" : undefined} onClick={() => onOpen(item.key)}>{t("Open menu")} {item.key}</button>
    </li>)}</ul>}
    {problem
      ? <button type="button" onClick={() => void load(next)}>{t("Retry loading saved menus")}</button>
      : next && <button type="button" disabled={pending} onClick={() => void load(next)}>{t("More menus")}</button>}
  </section>;
}

function useArticleOptions(locale?: string) {
  const [articles, setArticles] = useState<ArticleSummary[]>([]);
  const [filter, setFilter] = useState("");
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const active = useRef<AbortController | null>(null);
  async function load(after = "", search = filter) {
    if (!locale) return;
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setPending(true); setProblem("");
    if (!after) {
      setArticles([]);
      setNext("");
    }
    const query = new URLSearchParams({locale});
    if (after) query.set("after", after);
    if (search) query.set("q", search);
    try {
      const page = await api<{items?: ArticleSummary[]; next?: string}>(`/content?${query}`, "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      const entries = page.items ?? [];
      setArticles(previous => after ? [...previous, ...entries.filter(entry => !previous.some(article => article.content_id === entry.content_id))] : entries);
      setNext(page.next ?? "");
    } catch (error) {
      if (!request.signal.aborted) setProblem(errorText(error));
    } finally { if (!request.signal.aborted) setPending(false); }
  }
  useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, [locale]);
  return {articles, next, pending, problem, filter, more: () => void load(next),
    search: (value: string) => {
      const search = value.trim();
      setFilter(search);
      void load("", search);
    }};
}

function useTermOptions(locale?: string) {
  const [terms, setTerms] = useState<LinkTerm[]>([]);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState("");
  const active = useRef<AbortController | null>(null);
  async function load(after = "") {
    if (!locale) return;
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setPending(true); setProblem("");
    const query = new URLSearchParams({locale, limit: "50"});
    if (after) query.set("after", after);
    try {
      const page = await api<{items: LinkTerm[]; next?: string}>(`/taxonomy/terms?${query}`,
        "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      setTerms(previous => after ? [...previous, ...page.items] : page.items);
      setNext(page.next ?? "");
    } catch (error) { if (!request.signal.aborted) setProblem(errorText(error)); }
    finally { if (!request.signal.aborted) setPending(false); }
  }
  useEffect(() => {
    setTerms([]); setNext(""); setProblem(""); setPending(false);
    void load();
    return () => active.current?.abort();
  }, [locale]);
  return {terms, next, pending, problem, more: () => void load(next)};
}

function MenuEditor({address, onDirty, onCreated}: {
  address: MenuAddress; onDirty: (dirty: boolean) => void; onCreated: (requestedLocale: string, canonicalLocale: string) => void;
}) {
  const t = useMessages(menuMessages);
  const [termsRequested, setTermsRequested] = useState(false);
  const [menu, setMenu] = useState<Menu>();
  const [baseline, setBaseline] = useState("");
  const [items, setItems] = useState<EditableEntry[]>([]);
  const [attempt, setAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [review, setReview] = useState(false);
  const [latest, setLatest] = useState<Menu>();
  const [articleSearch, setArticleSearch] = useState("");
  const [dragged, setDragged] = useState("");
  const dragSource = useRef("");
  const [selectedArticles, setSelectedArticles] = useState<string[]>([]);
  const [selectedTerms, setSelectedTerms] = useState<string[]>([]);
  const [customLabel, setCustomLabel] = useState("");
  const [customURL, setCustomURL] = useState("");
  const endpoint = `/navigation/${encodeURIComponent(address.locale)}/${encodeURIComponent(address.key)}`;
  const dirty = !!menu && writeJSON(serialize(items)) !== baseline;
  const locked = busy || review;
  const total = entryCount(items);
  const options = useArticleOptions(menu?.locale);
  const hasTerms = (entries: EditableEntry[]): boolean => entries.some(entry => entry.kind === "term" || hasTerms(entry.children));
  const termsEnabled = termsRequested || hasTerms(items);
  const termOptions = useTermOptions(termsEnabled ? menu?.locale : undefined);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);

  const accept = (updated: Menu) => {
    const next = editable(updated.entries);
    setMenu(updated); setItems(next); setBaseline(writeJSON(serialize(next)));
  };
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    api<Menu>(endpoint, "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) accept(result);
    }, error => {if (!request.signal.aborted) setProblem(errorText(error));});
    return () => request.abort();
  }, [endpoint, attempt]);
  const refreshConflict = async () => {
    setBusy(true); setProblem("");
    try { setLatest(await api<Menu>(endpoint)); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!menu || locked || !dirty) return;
    setBusy(true); setProblem(""); setMessage("");
    try {
      const updated = await api<Menu>(endpoint, "PUT", {entries: serialize(items)}, menu.version);
      accept(updated);
      if (menu.version === 0) onCreated(address.locale, updated.locale);
      setMessage("Navigation menu saved.");
    } catch (error) {
      if (error instanceof APIError && error.status === 412) {
        setReview(true);
        await refreshConflict();
      } else setProblem(errorText(error));
    } finally { setBusy(false); }
  };

  const changeAt = (parent: number[], change: (siblings: EditableEntry[]) => EditableEntry[]) =>
    setItems(previous => updateSiblings(previous, parent, change));
  const renderEntries = (siblings: EditableEntry[], parent: number[]) => siblings.map((item, index) => {
    const path = [...parent, index];
    const number = path.map(part => part + 1).join(".");
    const depth = path.length;
    const groupHelp = `group-help-${item.id}`;
    const groupError = item.kind === "group" && item.children.length === 0 ? "Add a submenu item before saving this group." : "";
    const hasOpener = item.newTab && item.rel.toLowerCase().split(/\s+/).includes("opener");
    const patch = (values: Partial<EditableEntry>) =>
      changeAt(parent, entries => entries.map((entry, offset) => offset === index ? {...entry, ...values} : entry));
    const indent = () => changeAt(parent, entries => entries.flatMap((entry, offset) => {
      if (offset === index) return [];
      return offset === index - 1 ? [{...entry, children: [...entry.children, entries[index]]}] : [entry];
    }));
    const outdent = () => changeAt(parent.slice(0, -1), entries => entries.flatMap((entry, offset) => {
      if (offset !== parent.at(-1)) return [entry];
      return [{...entry, children: entry.children.filter((_, child) => child !== index)}, entry.children[index]];
    }));
    return <div className="ps-menu-branch" key={item.id}>
      <div className="ps-menu-drop" aria-hidden="true" onDragOver={event => {if (!locked && dragSource.current) event.preventDefault();}}
        onDrop={event => {event.preventDefault(); event.stopPropagation(); const source = dragSource.current; if (!locked) setItems(previous => moveMenuEntry(previous, source, item.id, "before")); setDragged(""); dragSource.current = "";}} />
      <fieldset className={`ps-field ps-menu-item${dragged === item.id ? " ps-menu-dragging" : ""}`} disabled={locked}>
      <legend>Menu item {number}</legend>
      <MenuItemDetails initiallyOpen={!item.label}>
      <summary className="ps-menu-item-heading">
        <button type="button" className="ps-menu-handle" aria-label={t("Drag menu item")} draggable={!locked} title={t("Drag to reorder")}
          onDragStart={event => {dragSource.current = item.id; setDragged(item.id); event.dataTransfer.effectAllowed = "move"; event.dataTransfer.setData("text/plain", item.id);}}
          onDragEnd={() => {setDragged(""); dragSource.current = "";}}>::</button>
        <strong>{item.label || t("New menu item")}</strong><span className="ps-menu-kind">{item.kind === "url" ? t("Custom link") : item.kind === "term" ? t("Category / tag") : item.kind === "group" ? t("Group") : t("Article")}</span>
        <span className="ps-menu-edit">{t("Edit")}</span>
      </summary>
      <div className="ps-menu-item-fields">
      <div className="ps-menu-item-primary">
        <label className="ps-menu-item-name">{item.kind === "group" ? t("Group label") : t("Link label")}<input className="form-control" required value={item.label} onChange={event => patch({label: event.target.value})}
          ref={control => control?.setCustomValidity(linkLabelError(item.label))} /></label>
        <div className="ps-menu-destination-fields">
        <label className="ps-menu-link-type">{t("Link type")}<select className="form-select" aria-label={t("Link type")} value={item.kind} aria-describedby={groupError ? groupHelp : undefined}
          ref={control => control?.setCustomValidity(groupError)}
          onChange={event => {
            const kind = event.target.value;
            if (kind === "article" || kind === "term" || kind === "url" || kind === "group") {
              patch({kind, contentID: "", termID: "", url: ""});
            }
          }}>
          <option value="url">URL</option><option value="article">{t("Article")}</option>
          <option value="term">{t("Category or tag")}</option>
          <option value="group" disabled={depth >= maxDepth}>{t("Group")}</option>
        </select></label>
        {item.kind === "url" && <label className="ps-menu-link-destination">{t("Link URL")}<input className="form-control" required maxLength={2048} value={item.url} placeholder="/about or https://example.com"
          onChange={event => patch({url: event.target.value})} ref={control => control?.setCustomValidity(linkURLError(item.url))} /></label>}
        {item.kind === "article" && <label className="ps-menu-link-destination">{t("Article")}<select className="form-select" aria-label={t("Article")} required value={item.contentID} onChange={event => patch({contentID: event.target.value})}>
            <option value="">{t("Select an article")}</option>
            {item.contentID && !options.articles.some(article => article.content_id === item.contentID) &&
              <option value={item.contentID}>Current article ({item.contentID})</option>}
            {options.articles.map(article => <option key={article.content_id} value={article.content_id}>{article.title || "Untitled article"}</option>)}
          </select></label>}
        {item.kind === "term" && <label className="ps-menu-link-destination">{t("Category or tag")}<select className="form-select" aria-label={t("Category or tag")} required value={item.termID} onChange={event => patch({termID: event.target.value})}>
          <option value="">{t("Select a category or tag")}</option>
          {item.termID && !termOptions.terms.some(term => term.term_id === item.termID) &&
              <option value={item.termID}>Current term ({item.termID})</option>}
          {termOptions.terms.map(term => <option key={term.term_id} value={term.term_id}>
            {term.label} ({term.kind}) · {term.slug}
          </option>)}
        </select></label>}
        {item.kind === "term" && termOptions.problem && <p className="ps-menu-destination-error" role="alert">{termOptions.problem}{" "}
          <button type="button" disabled={termOptions.pending} onClick={termOptions.more}>Retry loading categories and tags</button>
        </p>}
        </div>
        {item.kind !== "group" && <fieldset className="ps-menu-link-options">
          <legend>{t("Link options (optional)")}</legend>
          <div className="ps-menu-option-fields">
          <label>{t("Link title")}<input className="form-control" value={item.title} onChange={event => patch({title: event.target.value})}
            ref={control => control?.setCustomValidity(linkTitleError(item.title))} /></label>
          <label>{t("Link relation")}<input className="form-control" value={item.rel} onChange={event => patch({rel: event.target.value})}
            ref={control => control?.setCustomValidity(hasOpener ? "Remove opener to open this link in a new tab." : "")} /></label>
          <label className="ps-checkbox"><input className="form-check-input" type="checkbox" checked={item.newTab} onChange={event => patch({newTab: event.target.checked})} />
            {t("Open in new tab")}</label>
          </div>
        </fieldset>}
      </div>
      {groupError && <p className="ps-muted" id={groupHelp}>{groupError}</p>}
      <div className="ps-actions ps-menu-item-actions">
        <div className="ps-menu-move-actions" role="group" aria-label={t("Move menu item")}>
        <button type="button" disabled={index === 0} onClick={() => changeAt(parent, entries => move(entries, index, index - 1))}>{t("Move item up")}</button>
        <button type="button" disabled={index === siblings.length - 1} onClick={() => changeAt(parent, entries => move(entries, index, index + 1))}>{t("Move item down")}</button>
        <button type="button" disabled={index === 0 || depth + treeDepth([item]) > maxDepth} onClick={indent}>{t("Indent item")}</button>
        {depth > 1 && <button type="button" onClick={outdent}>{t("Outdent item")}</button>}
        <button type="button" disabled={depth >= maxDepth || total >= maxEntries}
          onClick={() => changeAt(path, entries => [...entries, emptyEntry()])}>{t("Add submenu item")}</button>
        </div>
        <div className="ps-menu-end-actions">
        <button type="button" className="ps-danger" onClick={() => changeAt(parent, entries => entries.filter((_, offset) => offset !== index))}>{t("Remove item")}</button>
        <button type="button" onClick={event => {
          const details = event.currentTarget.closest("details");
          if (details) {details.open = false; details.querySelector("summary")?.focus();}
        }}>{t("Close item")}</button>
        </div>
      </div>
      </div></MenuItemDetails>
    </fieldset>
      <div className="ps-menu-drop ps-menu-drop-inside" aria-hidden="true" onDragOver={event => {if (!locked && dragSource.current) event.preventDefault();}}
        onDrop={event => {event.preventDefault(); event.stopPropagation(); const source = dragSource.current; if (!locked) setItems(previous => moveMenuEntry(previous, source, item.id, "inside")); setDragged(""); dragSource.current = "";}}>{t("Drop here to make a submenu")}</div>
      {renderEntries(item.children, path)}
    </div>;
  });

  return <section className="ps-menu-editor" aria-label="Menu editor">
    {problem && <p className="ps-notice" role="alert">{problem}</p>}
    {message && <p className="ps-notice ps-success" role="status">{message}</p>}
    {!menu && (problem
      ? <button type="button" onClick={() => setAttempt(previous => previous + 1)}>Retry loading menu</button>
      : <p role="status">Loading navigation menu…</p>)}
    {review && <section className="ps-notice" aria-labelledby="menu-conflict">
      <h2 id="menu-conflict">A newer menu is available</h2>
      {latest ? <>
        <p>Review the current menu before choosing whether to keep your edits. Saving your edits will replace this version.</p>
        <details><summary>Current saved menu</summary>
          {latest.entries.length ? <SavedEntries entries={latest.entries} /> : <p>This menu is empty.</p>}
        </details>
        <div className="ps-actions">
          <button type="button" onClick={() => {
            setMenu(latest); setBaseline(writeJSON(serialize(editable(latest.entries))));
            setReview(false); setLatest(undefined);
          }}>Keep my edits</button>
          <button type="button" onClick={() => {accept(latest); setReview(false); setLatest(undefined);}}>Use latest menu</button>
        </div>
      </> : <button type="button" disabled={busy} onClick={() => void refreshConflict()}>Retry loading latest menu</button>}
    </section>}
    {menu && <form onSubmit={event => void save(event)}>
      <nav className="ps-menu-jumps" aria-label={t("Menu editor sections")}><a href="#menu-structure">{t("Menu structure")}</a><a href="#menu-sources">{t("Add menu items")}</a></nav>
      <div className="ps-menu-layout d-flex flex-wrap gap-4"><aside id="menu-sources" className="ps-menu-sources card" aria-label="Add menu items">
      <h3 className="h6">{t("Add menu items")}</h3>
      <details open><summary>{t("Articles")}</summary>
      <div role="search" aria-label="Article links">
        <label>{t("Search link targets")}<input className="form-control" type="search" value={articleSearch} onChange={event => setArticleSearch(event.target.value)}
          onKeyDown={event => {
            if (event.key === "Enter" && !event.nativeEvent.isComposing) {
              event.preventDefault();
              options.search(articleSearch);
            }
          }} /></label>
        <div className="ps-actions">
          <button type="button" onClick={() => options.search(articleSearch)}>{t("Find articles")}</button>
          <button type="button" disabled={!articleSearch && !options.filter}
            onClick={() => { setArticleSearch(""); options.search(""); }}>{t("Clear article search")}</button>
        </div>
      </div>
      {options.pending && <p role="status">Loading articles…</p>}
      {options.problem && <p className="ps-notice" role="alert">Could not load articles. {options.problem}</p>}
      {options.filter && !options.pending && !options.problem && !options.articles.length && <p role="status">No matching articles.</p>}
      <div className="ps-menu-targets">{options.articles.map(article => <label className="ps-checkbox" key={article.content_id}>
        <input className="form-check-input" type="checkbox" disabled={locked} checked={selectedArticles.includes(article.content_id)} onChange={event => setSelectedArticles(previous => event.target.checked ? [...previous, article.content_id] : previous.filter(id => id !== article.content_id))} />{article.title || "Untitled article"}
      </label>)}</div>
      <button type="button" disabled={locked || !selectedArticles.length || total + selectedArticles.length > maxEntries} onClick={() => {
        setItems(previous => [...previous, ...options.articles.filter(article => selectedArticles.includes(article.content_id)).map(article => ({...emptyEntry(), kind: "article" as const, label: article.title || "Untitled article", contentID: article.content_id}))]); setSelectedArticles([]);
      }}>{t("Add articles to menu")}</button>
      {options.problem && <button type="button" disabled={options.pending} onClick={options.more}>Retry loading articles</button>}
      {options.next && !options.problem && <button type="button" disabled={options.pending} onClick={options.more}>Load more articles</button>}
      </details>
      <details onToggle={event => {if (event.currentTarget.open) setTermsRequested(true);}}><summary>{t("Categories and tags")}</summary>
        {termOptions.pending && <p role="status">Loading categories and tags...</p>}
        {termOptions.problem && <p role="alert">{termOptions.problem}</p>}
        <div className="ps-menu-targets">{termOptions.terms.map(term => <label className="ps-checkbox" key={term.term_id}>
          <input className="form-check-input" type="checkbox" disabled={locked} checked={selectedTerms.includes(term.term_id)} onChange={event => setSelectedTerms(previous => event.target.checked ? [...previous, term.term_id] : previous.filter(id => id !== term.term_id))} />{term.label} ({term.kind})
        </label>)}</div>
        {!termOptions.pending && !termOptions.problem && !termOptions.terms.length && <p>No categories or tags in this locale.</p>}
        {(termOptions.next || termOptions.problem) && <button type="button" disabled={termOptions.pending} onClick={termOptions.more}>Load categories and tags</button>}
        <button type="button" disabled={locked || !selectedTerms.length || total + selectedTerms.length > maxEntries} onClick={() => {
          setItems(previous => [...previous, ...termOptions.terms.filter(term => selectedTerms.includes(term.term_id)).map(term => ({...emptyEntry(), kind: "term" as const, label: term.label, termID: term.term_id}))]); setSelectedTerms([]);
        }}>{t("Add terms to menu")}</button>
      </details>
      <details><summary>{t("Custom links")}</summary>
        <label>URL<input className="form-control" value={customURL} placeholder="https:// or /page" onChange={event => setCustomURL(event.target.value)} /></label>
        <label>{t("Link text")}<input className="form-control" value={customLabel} onChange={event => setCustomLabel(event.target.value)} /></label>
        <button type="button" disabled={locked || total >= maxEntries || !!linkLabelError(customLabel) || !!linkURLError(customURL)} onClick={() => {
          setItems(previous => [...previous, {...emptyEntry(), label: customLabel, url: customURL}]); setCustomLabel(""); setCustomURL("");
        }}>{t("Add link to menu")}</button>
      </details>
      </aside><section id="menu-structure" aria-labelledby="menu-structure-heading" className={`ps-menu-structure${dragged ? " ps-menu-is-dragging" : ""}`}>
      <div className="ps-section-heading ps-menu-editor-heading d-flex align-items-center justify-content-between gap-3">
        <div><h2 id="menu-structure-heading">{t("Menu structure")}</h2><h3>{menu.key} <span className="ps-muted">· {menu.locale}</span></h3><span className="ps-muted small">{total} of {maxEntries} items</span><span className="ps-menu-save-state" role="status">{dirty ? t("Unsaved changes") : menu.version === 0 ? t("New menu") : t("Saved")}</span></div>
        <button type="submit" className="ps-primary btn btn-primary" disabled={locked || !dirty}>{t("Save menu")}</button>
      </div>
      <div className="ps-menu-tree">
      <p className="ps-muted">{t("Drag items to reorder. Drop below an item to nest it. Expand Edit for labels, link settings and keyboard move controls. Up to four levels.")}</p>
      {!items.length && <div className="ps-menu-empty">{t("Add articles or custom links to start building your menu.")}</div>}
      {renderEntries(items, [])}
      {!!items.length && <div className="ps-menu-drop ps-menu-drop-end" aria-hidden="true" onDragOver={event => {if (!locked && dragSource.current) event.preventDefault();}}
        onDrop={event => {event.preventDefault(); const source = dragSource.current; if (!locked) setItems(previous => moveMenuEntry(previous, source, items[items.length - 1].id, "after")); setDragged(""); dragSource.current = "";}}>{t("Drop here to move to the end")}</div>}
      </div>
      <div className="ps-actions ps-menu-tree-actions">
        <button type="button" disabled={locked || total >= maxEntries} onClick={() => setItems(previous => [...previous, emptyEntry()])}>{t("Add menu item")}</button>
        <button type="submit" className="ps-primary" disabled={locked || !dirty}>{t("Save menu changes")}</button>
      </div>
      </section></div>
    </form>}
  </section>;
}

function MenuItemDetails({initiallyOpen, children}: {initiallyOpen: boolean; children: ReactNode}) {
  const [expanded, setExpanded] = useState(initiallyOpen);
  return <details open={expanded} onToggle={event => setExpanded(event.currentTarget.open)}
    onInvalidCapture={() => setExpanded(true)}>{children}</details>;
}

function SavedEntries({entries}: {entries: Entry[]}) {
  return <ol>{entries.map((entry, index) => <li key={index}>
    {entry.label}{!entry.group && <>
      {" · "}{entry.url || entry.content_id || entry.term_id}
      {entry.title && <> · {entry.title}</>}
      {entry.rel && <> · {entry.rel}</>}
      {entry.new_tab && " · Opens in a new tab"}
    </>}
    {!!entry.children?.length && <SavedEntries entries={entry.children} />}
  </li>)}</ol>;
}
