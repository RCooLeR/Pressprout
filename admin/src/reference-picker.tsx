import {useEffect, useId, useMemo, useRef, useState, useSyncExternalStore} from "react";
import {api, errorText} from "./api";
import type {ArticleLinkSummary, ArticleSummary, MediaVersion, ReferenceEditor} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {useItemGarden} from "./hooks/use-item-garden";
import {MediaPreview} from "./media-preview";
import {imagePickerMessages} from "./image-picker-messages";

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function referenceID(value: string) {
  return uuid.test(value) && value !== "00000000-0000-0000-0000-000000000000" ? value.toLowerCase() : "";
}

interface ReferenceOption {id: string; label: string; locale?: string; inlinePrepared?: boolean; media?: MediaVersion; article?: ArticleSummary;}
type SummaryEntry = ReferenceOption | "unavailable" | "failed";
type ReferenceCatalog = "article" | "media";

function articleOption(article: ArticleLinkSummary): ReferenceOption {
  return {id: article.content_id, locale: article.locale, label: `${article.title.trim() ? article.title : "Untitled article"} (${article.locale})`};
}

function mediaOption(version: MediaVersion): ReferenceOption {
  return {id: version.version_id, inlinePrepared: version.inline_rendition, media:version,
    label: `${version.name} · ${version.detected_type} · ${version.bytes.toLocaleString()} bytes · Version ${version.version_id}`};
}

async function summaries(catalog: ReferenceCatalog, query: URLSearchParams, signal: AbortSignal): Promise<ReferenceOption[]> {
  if (catalog === "article") {
    const page = await api<{items: ArticleLinkSummary[]}>(`/content/summaries?${query}`, "GET", undefined, undefined, signal);
    return page.items.map(articleOption);
  }
  const page = await api<{items: MediaVersion[]}>(`/media/selections/summaries?${query}`, "GET", undefined, undefined, signal);
  return page.items.map(mediaOption);
}

function createSummaryCache() {
  let version = 0;
  const listeners = new Set<() => void>();
  return {
    scope: "",
    entries: new Map<string, SummaryEntry>(),
    failed: new Set<string>(),
    subscribe(callback: () => void) {
      listeners.add(callback);
      return () => {listeners.delete(callback);};
    },
    snapshot: () => version,
    publish() {
      version++;
      for (const callback of listeners) callback();
    },
  };
}

export function useReferenceSummaries(catalog: ReferenceCatalog, scope: string, values: readonly string[]) {
  const ids = useMemo(() => [...new Set(values.map(referenceID).filter(Boolean))].sort().join(","), [values]);
  const [cache] = useState(createSummaryCache);
  const [retry, setRetry] = useState(0);
  useSyncExternalStore(cache.subscribe, cache.snapshot);

  useEffect(() => {
    const keys = ids ? ids.split(",") : [];
    const wanted = new Set(keys);
    let changed = false;
    if (cache.scope !== scope) {
      cache.scope = scope;
      cache.entries.clear();
      cache.failed.clear();
      changed = true;
    }
    for (const id of cache.entries.keys()) {
      if (wanted.has(id)) continue;
      cache.entries.delete(id);
      cache.failed.delete(id);
      changed = true;
    }
    if (changed) cache.publish();

    const pending = keys.filter(id => !cache.entries.has(id));
    if (!pending.length) return;
    const request = new AbortController();
    async function load() {
      // Cached entries already settled in this editor remain visible while
      // newly referenced IDs are fetched. Only this batch is materialized.
      for (let index = 0; index < pending.length && !request.signal.aborted; index += 100) {
        const batch = pending.slice(index, index + 100);
        const query = new URLSearchParams({ids: batch.join(",")});
        try {
          const page = await summaries(catalog, query, request.signal);
          if (request.signal.aborted) return;
          const found = new Map(page.map(item => [item.id.toLowerCase(), item]));
          for (const id of batch) cache.entries.set(id, found.get(id) ?? "unavailable");
        } catch {
          if (request.signal.aborted) return;
          for (const id of batch) {
            cache.entries.set(id, "failed");
            cache.failed.add(id);
          }
        }
        cache.publish();
      }
    }
    void load();
    return () => request.abort();
  }, [cache, catalog, scope, ids, retry]);

  return {
    lookup: (id: string) => cache.scope === scope ? cache.entries.get(id) : undefined,
    failed: cache.scope === scope && cache.failed.size > 0,
    retry: () => {
      if (cache.scope !== scope || !cache.failed.size) return;
      for (const id of cache.failed) cache.entries.delete(id);
      cache.failed.clear();
      cache.publish();
      setRetry(value => value + 1);
    },
  };
}

type Results<T = ReferenceOption> = {items: T[]; next?: string};
type ArticleFilter = {typeKey?: string; typeKeys?: readonly string[]; locale?: string};

async function searchReferences(kind: ReferenceEditor, term: string, cursor: string | undefined, signal: AbortSignal,
  publishedOnly: boolean, articleFilter?: ArticleFilter, garden = ""): Promise<Results> {
  const params = new URLSearchParams({limit: "20"});
  if (kind === "article") {
    if (publishedOnly) params.set("state", "redirect-destinations");
    if (articleFilter) {
      if (articleFilter.typeKeys?.length) params.set("type_keys", articleFilter.typeKeys.join(","));
      else if (articleFilter.typeKey) params.set("type_key", articleFilter.typeKey);
      if (articleFilter.locale) params.set("locale", articleFilter.locale);
    }
    if (term) params.set("q", term);
    if (cursor) params.set("after", cursor);
    const page = await api<Results<ArticleSummary>>(`/content?${params}`, "GET", undefined, undefined, signal);
    return {items: page.items.map(article => ({...articleOption(article), article})), next: page.next};
  }
  params.set("kind", kind);
  if (garden) params.set("garden_id", garden);
  if (term) params.set("prefix", term);
  if (cursor) params.set("before", cursor);
  const page = await api<Results<MediaVersion>>(`/media/selections?${params}`, "GET", undefined, undefined, signal);
  return {items: page.items.map(mediaOption), next: page.next};
}

export function ReferencePicker({kind, label, value, summary, disabled, required, removable, autoOpen, loading, loadFailed, onChange, onCancel,
  publishedOnly = false, articleFilter, articleLocale, fallbackDefaultLocale = false, selectedIDs, missingMessage, chooseLabel, imagePreview = false}: {
  kind: ReferenceEditor; label: string; value: string; summary?: ReferenceOption; disabled: boolean; required?: boolean; removable?: boolean; autoOpen: boolean;
  loading: boolean; loadFailed: boolean; onChange: (id?: string, article?: ArticleSummary) => void; publishedOnly?: boolean;
  onCancel?: () => void;
  selectedIDs?: ReadonlySet<string>;
  missingMessage?: string;
  chooseLabel?: string;
  imagePreview?: boolean;
  articleFilter?: ArticleFilter;
  articleLocale?: string;
  fallbackDefaultLocale?: boolean;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(imagePickerMessages);
  const garden = useItemGarden();
  const imagePicker = kind === "image";
  const searchID = useId();
  const [open, setOpen] = useState(autoOpen);
  const [previewID, setPreviewID] = useState("");
  const [query, setQuery] = useState("");
  const [submitted, setSubmitted] = useState("");
  const [results, setResults] = useState<Results>();
  const [error, setError] = useState("");
  const [tooLong, setTooLong] = useState(false);
  const [busy, setBusy] = useState(false);
  const [picked, setPicked] = useState<ReferenceOption>();
  const active = useRef<AbortController | undefined>(undefined);
  const input = useRef<HTMLInputElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const choose = !disabled && (open || (!!required && !value));
  const selection = summary ?? (loading && picked?.id === value ? picked : undefined);
  const byKind = (article: keyof typeof imagePickerMessages, image: keyof typeof imagePickerMessages, file: keyof typeof imagePickerMessages) =>
    t(kind === "article" ? article : imagePicker ? image : file);
  const maxBytes = kind === "article" ? 256 : 255;
  const requiredMessage = missingMessage ?? byKind("Choose an article.", "Choose an image version.", "Choose a file version.");
  const resultLabelCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of results?.items ?? []) {
      const label = item.label;
      counts.set(label, (counts.get(label) ?? 0) + 1);
    }
    return counts;
  }, [results]);
  useEffect(() => {
    setResults(undefined);
    setError("");
    setTooLong(false);
    setBusy(false);
    return () => active.current?.abort();
  }, [disabled, value]);
  useEffect(() => {
    input.current?.setCustomValidity(required && !value ? requiredMessage : "");
  }, [choose, required, value, requiredMessage]);

  function reset() {
    active.current?.abort();
    setQuery("");
    setSubmitted("");
    setResults(undefined);
    setError("");
    setTooLong(false);
    setBusy(false);
  }
  function close() {
    reset();
    setOpen(false);
    requestAnimationFrame(() => toggle.current?.focus());
  }
  async function search(term: string, after?: string) {
    active.current?.abort();
    setError("");
    setTooLong(false);
    if (!after) {
      setResults(undefined);
      setSubmitted(term);
    }
    if (new TextEncoder().encode(term).length > maxBytes) {
      setTooLong(true);
      setBusy(false);
      return;
    }
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    try {
      const page = await searchReferences(kind, term, after, request.signal, publishedOnly, articleFilter, garden);
      if (request.signal.aborted) return;
      setResults(previous => ({
        items: after ? [...(previous?.items ?? []), ...page.items] : page.items,
        next: page.next,
      }));
    } catch (failure) {
      if (!request.signal.aborted) setError(errorText(failure));
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }
  const optionLabel = (option: ReferenceOption) => {
    const media = option.media;
    if (locale === "en" || !media) return option.label;
    return t("{name} · {type} · {bytes} bytes · Version {id}", {name:media.name, type:media.detected_type,
      bytes:new Intl.NumberFormat(locale).format(media.bytes), id:media.version_id});
  };
  const unavailable = loading ? byKind("Loading article…", "Loading image version…", "Loading file version…")
    : loadFailed ? byKind("Could not load article details", "Could not load image version details", "Could not load file version details")
    : byKind("Article unavailable", "Image version unavailable", "File version unavailable");
  const crossLocale = kind === "article" && !!value && !!articleLocale && !!selection?.locale &&
    selection.locale.toLowerCase() !== articleLocale.toLowerCase();
  return <div className="ps-reference-picker" role="group" lang={locale} aria-label={label}>
    <p className="ps-reference-selection">{value ? selection ? optionLabel(selection)
      : <>{unavailable} · <code>{value}</code></>
      : byKind("No article selected", "No image version selected", "No file version selected")}</p>
    {crossLocale && selection?.locale && articleLocale && <p className={fallbackDefaultLocale ? "ps-muted" : "ps-warning"} role={fallbackDefaultLocale ? undefined : "status"}>
      {t(fallbackDefaultLocale
        ? "Linked article is in {target}; public pages will use the {current} translation when published or fall back to the default language."
        : "Linked article is in {target}, not {current}. Without default-language fallback, it will not appear on public {current} pages.",
      {target: selection.locale, current: articleLocale})}
    </p>}
    <div className="ps-reference-actions">
    {imagePreview && imagePicker && selection?.media && <button type="button" aria-expanded={previewID===value} onClick={() => setPreviewID(previewID===value ? "" : value)}>{t(previewID===value ? "Hide preview" : "Preview image")}</button>}
    {!disabled && !choose && <button type="button" ref={toggle} onClick={() => {
      setOpen(true);
      requestAnimationFrame(() => input.current?.focus());
    }}>{chooseLabel ?? (value ? byKind("Replace article", "Replace image version", "Replace file version")
      : byKind("Choose article", "Choose image version", "Choose file version"))}</button>}
    {!disabled && value && (!required || removable) && <button type="button" onClick={() => {close(); setPicked(undefined); onChange();}}>
      {byKind("Clear article", "Clear image version", "Clear file version")}
    </button>}
    </div>
    {imagePreview && imagePicker && selection?.media && previewID===value && <MediaPreview key={value} version={selection.media}/>}
    {choose && <div className="ps-reference-search">
      <label htmlFor={searchID}>{byKind("Search articles", "Search image versions", "Search file versions")}</label>
      <input id={searchID} type="search" ref={input} value={query} placeholder={kind === "article" ? undefined : t("Filename prefix")}
        onChange={event => {
        active.current?.abort();
        setQuery(event.target.value);
        setResults(undefined);
        setError("");
        setTooLong(false);
        setBusy(false);
      }}
        onKeyDown={event => {
          if (event.key === "Enter" && !event.nativeEvent.isComposing) {
            event.preventDefault();
            void search(query);
          }
        }}/>
      <button type="button" disabled={busy} onClick={() => void search(query)}>{t("Search")}</button>
      {(value || !required) && <button type="button" onClick={onCancel ?? close}>{t("Cancel")}</button>}
      {busy && <p role="status">{byKind("Searching articles…", "Searching image versions…", "Searching file versions…")}</p>}
      {error && <p role="alert" lang="en">{error}</p>}
      {tooLong && <p role="alert">{t("Search text must be at most {limit} UTF-8 bytes.", {limit:maxBytes})}</p>}
      {results && (results.items.length === 0 ? <p role="status">{publishedOnly
        ? byKind("No matching public articles.", "No matching public image versions.", "No matching public file versions.")
        : byKind("No matching articles.", "No matching image versions.", "No matching file versions.")}</p> : <ul className="ps-reference-results">
        {results.items.map(item => {
          const label = optionLabel(item);
          return <li key={item.id}>
            <button type="button" disabled={item.id !== value && selectedIDs?.has(referenceID(item.id))} onClick={() => {
              setPicked(item);
              onChange(item.id, item.article);
              close();
            }}>{t(kind === "article" ? "Select {label}" : imagePicker ? "Select image version {label}" : "Select file version {label}", {label})}
              {kind === "article" && (resultLabelCounts.get(label) ?? 0) > 1 && " · " + item.id}</button>
          </li>;
        })}
      </ul>)}
      {results?.next && <button type="button" disabled={busy} onClick={() => void search(submitted, results.next)}>
        {byKind("More articles", "More image versions", "More file versions")}
      </button>}
    </div>}
  </div>;
}
