import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText, writeJSON} from "./api";
import type {ArticleSummary} from "./api";
import {move, newID} from "./blocks";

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
const hasTermLink = (items: EditableEntry[]): boolean => items.some(entry => entry.kind === "term" || hasTermLink(entry.children));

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
  const [locale, setLocale] = useState("en");
  const [key, setKey] = useState("primary");
  const [address, setAddress] = useState<MenuAddress>({locale, key});
  const [listedLocale, setListedLocale] = useState(locale);
  const [listRevisions, setListRevisions] = useState(() => new Map<string, number>());
  const [dirty, setDirty] = useState(false);
  const localeInput = useRef<HTMLInputElement>(null);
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
  return <main className="ps-main ps-types" id="main">
    <div className="ps-page-heading"><h1>Navigation</h1></div>
    <form className="ps-panel" onSubmit={event => {event.preventDefault(); openMenu({locale, key});}}>
      <div className="ps-form-row">
        <label>Locale<input required ref={localeInput} value={locale} maxLength={35} onChange={event => setLocale(event.target.value)} /></label>
        <label>Menu key<input required value={key} maxLength={48} pattern="[a-z][a-z0-9]*(?:-[a-z0-9]+)*" onChange={event => setKey(event.target.value)} /></label>
      </div>
      <div className="ps-actions">
        <button type="submit">Load menu</button>
        <button type="button" onClick={() => {
          if (localeInput.current?.reportValidity()) {setListedLocale(locale); refreshLists(locale);}
        }}>Show saved menus</button>
      </div>
    </form>
    <SavedMenus key={listedLocale} locale={listedLocale} revision={listRevisions.get(listedLocale) ?? 0}
      currentKey={address.locale === listedLocale ? address.key : ""} onOpen={menuKey => openMenu({locale: listedLocale, key: menuKey})} />
    <MenuEditor key={`${address.locale}/${address.key}`} address={address} onDirty={setDirty} onCreated={refreshLists} />
  </main>;
}

function SavedMenus({locale, revision, currentKey, onOpen}: {
  locale: string; revision: number; currentKey: string; onOpen: (key: string) => void;
}) {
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

  return <section className="ps-panel" aria-labelledby="saved-menus-heading">
    <h2 id="saved-menus-heading">Saved menus</h2>
    <p className="ps-muted">Locale {locale}</p>
    {pending && <p role="status">Loading saved menus…</p>}
    {problem && <p className="ps-notice" role="alert">{problem}</p>}
    {!pending && !problem && !items.length && <p>No saved menus for this locale.</p>}
    {items.length > 0 && <ul>{items.map(item => <li key={item.key}>
      <button type="button" aria-current={item.key === currentKey ? "true" : undefined} onClick={() => onOpen(item.key)}>Open menu {item.key}</button>
    </li>)}</ul>}
    {problem
      ? <button type="button" onClick={() => void load(next)}>Retry loading saved menus</button>
      : next && <button type="button" disabled={pending} onClick={() => void load(next)}>More menus</button>}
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
  const endpoint = `/navigation/${encodeURIComponent(address.locale)}/${encodeURIComponent(address.key)}`;
  const dirty = !!menu && writeJSON(serialize(items)) !== baseline;
  const locked = busy || review;
  const total = entryCount(items);
  const options = useArticleOptions(menu?.locale);
  const termsEnabled = hasTermLink(items);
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
    return <fieldset className="ps-field" key={item.id} disabled={locked}>
      <legend>Menu item {number}</legend>
      <div className="ps-form-row">
        <label>{item.kind === "group" ? "Group label" : "Link label"}<input required value={item.label} onChange={event => patch({label: event.target.value})}
          ref={control => control?.setCustomValidity(linkLabelError(item.label))} /></label>
        <label>Link type<select aria-label="Link type" value={item.kind} aria-describedby={groupError ? groupHelp : undefined}
          ref={control => control?.setCustomValidity(groupError)}
          onChange={event => {
            const kind = event.target.value;
            if (kind === "article" || kind === "term" || kind === "url" || kind === "group") {
              patch({kind, contentID: "", termID: "", url: ""});
            }
          }}>
          <option value="url">URL</option><option value="article">Article</option>
          <option value="term">Category or tag</option>
          <option value="group" disabled={depth >= maxDepth}>Group</option>
        </select></label>
        {item.kind === "url" && <label>Link URL<input required maxLength={2048} value={item.url} placeholder="/about or https://example.com"
          onChange={event => patch({url: event.target.value})} ref={control => control?.setCustomValidity(linkURLError(item.url))} /></label>}
        {item.kind === "article" && <label>Article<select aria-label="Article" required value={item.contentID} onChange={event => patch({contentID: event.target.value})}>
            <option value="">Select an article</option>
            {item.contentID && !options.articles.some(article => article.content_id === item.contentID) &&
              <option value={item.contentID}>Current article ({item.contentID})</option>}
            {options.articles.map(article => <option key={article.content_id} value={article.content_id}>{article.title || "Untitled article"}</option>)}
          </select></label>}
        {item.kind === "term" && <label>Category or tag<select aria-label="Category or tag" required value={item.termID} onChange={event => patch({termID: event.target.value})}>
          <option value="">Select a category or tag</option>
          {item.termID && !termOptions.terms.some(term => term.term_id === item.termID) &&
              <option value={item.termID}>Current term ({item.termID})</option>}
          {termOptions.terms.map(term => <option key={term.term_id} value={term.term_id}>
            {term.label} ({term.kind}) · {term.slug}
          </option>)}
        </select></label>}
        {item.kind !== "group" && <>
          <label>Link title<input value={item.title} onChange={event => patch({title: event.target.value})}
            ref={control => control?.setCustomValidity(linkTitleError(item.title))} /></label>
          <label>Link relation<input value={item.rel} onChange={event => patch({rel: event.target.value})}
            ref={control => control?.setCustomValidity(hasOpener ? "Remove opener to open this link in a new tab." : "")} /></label>
          <label className="ps-checkbox"><input type="checkbox" checked={item.newTab} onChange={event => patch({newTab: event.target.checked})} />
            Open in new tab</label>
        </>}
      </div>
      {groupError && <p className="ps-muted" id={groupHelp}>{groupError}</p>}
      <div className="ps-actions">
        <button type="button" disabled={index === 0} onClick={() => changeAt(parent, entries => move(entries, index, index - 1))}>Move item up</button>
        <button type="button" disabled={index === siblings.length - 1} onClick={() => changeAt(parent, entries => move(entries, index, index + 1))}>Move item down</button>
        <button type="button" disabled={index === 0 || depth + treeDepth([item]) > maxDepth} onClick={indent}>Indent item</button>
        {depth > 1 && <button type="button" onClick={outdent}>Outdent item</button>}
        <button type="button" disabled={depth >= maxDepth || total >= maxEntries}
          onClick={() => changeAt(path, entries => [...entries, emptyEntry()])}>Add submenu item</button>
        <button type="button" className="ps-danger" onClick={() => changeAt(parent, entries => entries.filter((_, offset) => offset !== index))}>Remove item</button>
      </div>
      {renderEntries(item.children, path)}
    </fieldset>;
  });

  return <section className="ps-panel" aria-label="Menu editor">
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
      <div className="ps-section-heading"><h2>{menu.key} · {menu.locale}</h2><p className="ps-muted">{total} of {maxEntries} items</p></div>
      <div role="search" aria-label="Article links">
        <label>Search link targets<input type="search" value={articleSearch} onChange={event => setArticleSearch(event.target.value)}
          onKeyDown={event => {
            if (event.key === "Enter" && !event.nativeEvent.isComposing) {
              event.preventDefault();
              options.search(articleSearch);
            }
          }} /></label>
        <div className="ps-actions">
          <button type="button" onClick={() => options.search(articleSearch)}>Find articles</button>
          <button type="button" disabled={!articleSearch && !options.filter}
            onClick={() => { setArticleSearch(""); options.search(""); }}>Clear article search</button>
        </div>
      </div>
      {options.pending && <p role="status">Loading articles…</p>}
      {options.problem && <p className="ps-notice" role="alert">Could not load articles. {options.problem}</p>}
      {options.filter && !options.pending && !options.problem && !options.articles.length && <p role="status">No matching articles.</p>}
      {termsEnabled && termOptions.pending && <p role="status">Loading categories and tags…</p>}
      {termsEnabled && termOptions.problem && <p className="ps-notice" role="alert">Could not load categories and tags. {termOptions.problem}</p>}
      {termsEnabled && !termOptions.pending && !termOptions.problem && !termOptions.terms.length && <p>No categories or tags in this locale.</p>}
      {renderEntries(items, [])}
      <div className="ps-actions">
        {options.problem && <button type="button" disabled={options.pending} onClick={options.more}>Retry loading articles</button>}
        {options.next && !options.problem && <button type="button" disabled={options.pending} onClick={options.more}>Load more articles</button>}
        {termsEnabled && termOptions.problem && <button type="button" disabled={termOptions.pending} onClick={termOptions.more}>Retry loading categories and tags</button>}
        {termsEnabled && termOptions.next && !termOptions.problem && <button type="button" disabled={termOptions.pending} onClick={termOptions.more}>Load more categories and tags</button>}
        <button type="button" disabled={locked || total >= maxEntries} onClick={() => setItems(previous => [...previous, emptyEntry()])}>Add menu item</button>
        <button type="submit" className="ps-primary" disabled={locked || !dirty}>Save menu</button>
      </div>
    </form>}
  </section>;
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
