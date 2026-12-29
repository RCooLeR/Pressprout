// The media library in the familiar layout: grid mode (tiles, "Load more", bulk select) and
// list mode (list table with pagination and bulk actions), filters by type, month and
// attachment, a filename search, drag-and-drop upload with per-file progress, and attachment
// details in a dialog. The view state lives in the address, so the screen reloads as it was.
import {useCallback, useEffect, useMemo, useRef, useState} from "react";
import type {FormEvent} from "react";
import {ListTable, Notice, ScreenHeader, useListSelection} from "@rcooler/react-admin";
import type {ListColumn, RowAction} from "@rcooler/react-admin";
import {APIError, errorText, can} from "../../api";
import type {GardenSummary, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref, navigate} from "../../desk/router";
import type {DeskScreenContext} from "../../desk/registry";
import {EditorialTools} from "../../editorial-tools";
import {AttachmentDetails} from "./attachment-details";
import {defaultLibraryQuery, libraryParams, parseLibraryQuery, sameListing} from "./library-query";
import type {LibraryQuery} from "./library-query";
import {deleteMediaFile, fileSize, mediaTypes, monthLabel, readLibrary, readMonths, uploadLimit, uploadMediaFile} from "./media-api";
import type {LibraryItem, LibraryMonth, MediaType} from "./media-api";
import {mediaMessages} from "./media-messages";
import {MediaThumbnail} from "./media-thumbnail";
import {useUploadLabels} from "./upload-labels";
import {TileGrid} from "./ui/tile-grid";
import {DropZone, UploadList, useFileDrop, useUploadQueue} from "./ui/uploader";

const gridPage = 40;
const listPage = 20;
const typeLabels: Record<MediaType, "Images" | "Audio" | "Video" | "Documents" | "Archives" | "Other files"> = {
  image: "Images", audio: "Audio", video: "Video", document: "Documents", archive: "Archives", other: "Other files",
};

export interface MediaLibraryProps {
  session: Session;
  activeGarden?: GardenSummary;
  query: LibraryQuery;
  onQuery: (next: LibraryQuery, options?: {replace?: boolean}) => void;
  hrefFor: (next: LibraryQuery) => string;
  /** Opened from "Add new media file": the uploader starts open. */
  openUploader?: boolean;
  onOpenArticle: (id: string) => void;
  onDirty: (dirty: boolean) => void;
}

interface DeleteReport {deleted: string[]; inUse: string[]; failed: {name: string; error: string}[]}

export function MediaLibrary({session, activeGarden, query, onQuery, hrefFor, openUploader, onOpenArticle, onDirty}: MediaLibraryProps) {
  const t = useMessages(mediaMessages);
  const labels = useAdminPatternLabels();
  const {locale} = useDeskLanguage();
  const gardenKey = activeGarden?.key;
  const [items, setItems] = useState<LibraryItem[]>([]);
  const [next, setNext] = useState("");
  const [cursors, setCursors] = useState<string[]>([""]);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [problem, setProblem] = useState("");
  const [months, setMonths] = useState<LibraryMonth[]>([]);
  const [showUploader, setShowUploader] = useState(!!openUploader);
  const [keepPrivate, setKeepPrivate] = useState(false);
  const [uploadWarning, setUploadWarning] = useState("");
  const [selecting, setSelecting] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [report, setReport] = useState<DeleteReport>();
  const [search, setSearch] = useState(query.search);
  const [refresh, setRefresh] = useState(0);
  const main = useRef<HTMLElement>(null);
  const request = useRef<AbortController | null>(null);
  const listingKey = `${gardenKey ?? ""}|${query.type}|${query.month}|${query.unattached}|${query.search}|${query.mode}|${refresh}`;
  const selection = useListSelection(items.map(item => item.file_id));
  const limit = query.mode === "list" ? listPage : gridPage;

  useEffect(() => setSearch(query.search), [query.search]);
  useEffect(() => { if (openUploader) setShowUploader(true); }, [openUploader]);

  const load = useCallback(async (target: "reset" | "more" | number, known: string[] = [""]) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    setProblem("");
    const before = target === "more" ? next : target === "reset" ? "" : known[target - 1] ?? "";
    try {
      const result = await readLibrary({garden: gardenKey, type: query.type, month: query.month, unattached: query.unattached, search: query.search},
        {before: before || undefined, limit}, controller.signal);
      if (controller.signal.aborted) return;
      setItems(previous => target === "more" ? [...previous, ...result.items] : result.items);
      setNext(result.next ?? "");
      if (typeof target === "number") {
        setPage(target);
        if (result.next) setCursors([...known.slice(0, target), result.next]);
      } else if (target === "reset") {
        setPage(1);
        setCursors(result.next ? ["", result.next] : [""]);
      }
    } catch (error) {
      if (!controller.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [next, gardenKey, query.type, query.month, query.unattached, query.search, limit]);

  useEffect(() => {
    void load("reset");
    return () => request.current?.abort();
  }, [listingKey]);

  const monthsRequest = useRef<AbortController | undefined>(undefined);
  const loadMonths = useCallback(() => {
    monthsRequest.current?.abort();
    const controller = new AbortController();
    monthsRequest.current = controller;
    readMonths(controller.signal, gardenKey).then(
      result => { if (!controller.signal.aborted) setMonths(result); },
      () => { if (!controller.signal.aborted) setMonths([]); },
    );
  }, [gardenKey]);
  useEffect(() => {
    loadMonths();
    return () => monthsRequest.current?.abort();
  }, [loadMonths]);

  const filtered = !!(query.type || query.month || query.unattached || query.search);
  const maxUploadMiB = session.limits?.max_upload_mib ?? Math.round(uploadLimit / (1024 * 1024));
  const maxUploadBytes = maxUploadMiB * 1024 * 1024;
  const uploads = useUploadQueue((file, onProgress, signal) => uploadMediaFile(file, {garden: gardenKey, ready: !keepPrivate, onProgress, signal}), {
    concurrency: 2, maxBytes: maxUploadBytes,
    tooLarge: () => t("This file is larger than the {limit} MiB upload limit.", {limit: maxUploadMiB}),
    errorText: error => errorText(error),
    onUploaded: version => {
      if (version.ready_warning) setUploadWarning(`${version.name}: ${version.ready_warning}`);
      if (!filtered) setItems(previous => [{...version, attached: false, version_count: 1}, ...previous.filter(item => item.file_id !== version.file_id)]);
    },
  });
  const uploadLabels = useUploadLabels();
  const wasBusy = useRef(false);
  useEffect(() => {
    // Refresh the date filter, and a filtered list, once a batch of uploads settles.
    if (wasBusy.current && !uploads.busy) {
      loadMonths();
      if (filtered) setRefresh(value => value + 1);
    }
    wasBusy.current = uploads.busy;
  }, [uploads.busy, filtered, loadMonths]);
  const [attachmentDirty, setAttachmentDirty] = useState(false);
  useEffect(() => {
    onDirty(uploads.busy || attachmentDirty);
  }, [uploads.busy, attachmentDirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  const addFiles = (files: File[]) => {
    setShowUploader(true);
    uploads.add(files);
  };
  const dragging = useFileDrop(main, addFiles);

  const change = (patch: Partial<LibraryQuery>, options?: {replace?: boolean}) => {
    selection.clear();
    onQuery({...query, ...patch}, options);
  };
  const open = (item: LibraryItem, tab: LibraryQuery["tab"] = "details") => onQuery({...query, item: item.file_id, version: "", tab});

  async function remove(chosen: LibraryItem[]) {
    if (!chosen.length || deleting) return;
    const confirmation = chosen.length === 1
      ? t("You are about to permanently delete {name} and all its versions. This cannot be undone.", {name: chosen[0].name})
      : t("You are about to permanently delete {count} media files and all their versions. This cannot be undone.", {count: chosen.length});
    if (!window.confirm(confirmation)) return;
    setDeleting(true);
    setReport(undefined);
    const result: DeleteReport = {deleted: [], inUse: [], failed: []};
    const removed = new Set<string>();
    for (const item of chosen) {
      try {
        await deleteMediaFile(item.file_id);
        result.deleted.push(item.name);
        removed.add(item.file_id);
      } catch (error) {
        if (error instanceof APIError && error.status === 409) result.inUse.push(item.name);
        else if (error instanceof APIError && error.status === 404) removed.add(item.file_id);
        else result.failed.push({name: item.name, error: errorText(error)});
      }
    }
    setItems(previous => previous.filter(item => !removed.has(item.file_id)));
    selection.clear();
    setReport(result);
    setDeleting(false);
    if (!result.inUse.length && !result.failed.length) setSelecting(false);
    if (removed.size) loadMonths();
  }

  const selectedItems = items.filter(item => selection.selected.has(item.file_id));
  const index = query.item ? items.findIndex(item => item.file_id === query.item) : -1;
  const multiGarden = (session.gardens?.length ?? 0) > 1;
  const gardenName = (id?: string) => session.gardens?.find(g => g.garden_id === id)?.name ?? "";
  const sharing = (item: LibraryItem) => {
    const base = item.editorial ? t("Shared with editors") : t("Private");
    if (!multiGarden) return base;
    const scope = item.all_gardens ? t("All gardens") : gardenName(item.garden_id);
    return scope ? `${base} · ${scope}` : base;
  };
  const date = (value?: string) => value ? new Intl.DateTimeFormat(locale, {dateStyle: "medium"}).format(new Date(value)) : "—";

  const columns: ListColumn<LibraryItem>[] = useMemo(() => [
    {key: "file", header: t("File"), primary: true, render: item => <span className="ps-media-list-file">
      <span className="ps-media-list-thumb"><MediaThumbnail item={item} withPreview showName={false}/></span>
      <span><a className="ps-media-list-name" href={hrefFor({...query, item: item.file_id, version: "", tab: "details"})}
        onClick={event => {
          if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
          event.preventDefault();
          open(item);
        }}>{item.name}</a>
        {(item.version_count ?? 1) > 1 && <span className="ps-muted"> · {t("{count} versions", {count: item.version_count ?? 1})}</span>}</span>
    </span>},
    {key: "type", header: t("Type"), className: "ps-media-col-type", render: item => item.detected_type},
    {key: "size", header: t("Size"), className: "ps-media-col-nowrap", render: item => fileSize(item.bytes, locale)},
    {key: "sharing", header: t("Sharing"), className: "ps-media-col-sharing", render: sharing},
    {key: "usage", header: t("Usage"), className: "ps-media-col-nowrap", render: item => item.attached ? t("Used") : t("Unattached")},
    {key: "date", header: t("Date"), className: "ps-media-col-nowrap", render: item => date(item.created_at)},
  ], [t, locale, query, hrefFor]);
  const rowActions = (item: LibraryItem): RowAction[] => [
    {key: "edit", label: t("Edit"), ariaLabel: t("Edit {name}", {name: item.name}), href: hrefFor({...query, item: item.file_id, version: "", tab: "details"}),
      onSelect: () => open(item)},
    {key: "versions", label: t("Versions"), ariaLabel: t("Versions of {name}", {name: item.name}),
      href: hrefFor({...query, item: item.file_id, version: "", tab: "versions"}), onSelect: () => open(item, "versions")},
    {key: "delete", label: t("Delete permanently"), ariaLabel: t("Delete {name} permanently", {name: item.name}), tone: "danger",
      disabled: deleting, onSelect: () => void remove([item])},
  ];

  const typeFilter = <select aria-label={t("Filter by type")} value={query.type} onChange={event => change({type: event.target.value as MediaType | "", item: ""})}>
    <option value="">{t("All media items")}</option>
    {mediaTypes.map(type => <option key={type} value={type}>{t(typeLabels[type])}</option>)}
  </select>;
  const monthOptions = query.month && !months.some(entry => entry.month === query.month) ? [{month: query.month, files: 0}, ...months] : months;
  const monthFilter = <select aria-label={t("Filter by date")} value={query.month} onChange={event => change({month: event.target.value, item: ""})}>
    <option value="">{t("All dates")}</option>
    {monthOptions.map(entry => <option key={entry.month} value={entry.month}>
      {entry.files ? t("{month} ({count})", {month: monthLabel(entry.month, locale), count: entry.files}) : monthLabel(entry.month, locale)}</option>)}
  </select>;
  const unattachedFilter = <label className="ps-media-check">
    <input type="checkbox" checked={query.unattached} onChange={event => change({unattached: event.target.checked, item: ""})}/>
    {t("Unattached only")}
  </label>;
  const searchForm = <form className="ps-media-search" role="search" onSubmit={(event: FormEvent) => {
    event.preventDefault();
    change({search: search.trim(), item: ""});
  }}>
    <label className="rc-visually-hidden" htmlFor="media-search">{t("Search media")}</label>
    <input id="media-search" type="search" value={search} maxLength={255} placeholder={t("Search by file name, alt text, or caption…")}
      onChange={event => setSearch(event.target.value.replace(/[/\\]/g, ""))}/>
    <button type="submit" className="rc-button">{t("Search media")}</button>
  </form>;
  const modeSwitch = <div className="ps-media-mode" role="group" aria-label={t("View mode")}>
    {(["grid", "list"] as const).map(mode => <a key={mode} href={hrefFor({...query, mode, item: ""})} aria-label={mode === "grid" ? t("Grid view") : t("List view")}
      aria-current={query.mode === mode ? "true" : undefined} onClick={event => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        setSelecting(false);
        change({mode, item: ""});
      }}>
      <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
        <path d={mode === "grid" ? "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z" : "M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01"}/>
      </svg>
    </a>)}
  </div>;

  const empty = filtered ? t("No media files match these filters.") : t("No media files yet. Drop files here or select them to upload.");
  return <main className="ps-main ps-media-library" id="main" ref={main} lang={locale}>
    <ScreenHeader title={t("Media Library")} action={{label: t("Add new media file"), onSelect: () => setShowUploader(value => !value)}}>
      {report && report.deleted.length > 0 && <Notice tone="success" onDismiss={() => setReport(undefined)} dismissLabel={labels.dismiss}>
        <p>{report.deleted.length === 1 ? t("{name} was permanently deleted.", {name: report.deleted[0]})
          : t("{count} media files were permanently deleted.", {count: report.deleted.length})}</p>
      </Notice>}
      {report && report.inUse.length > 0 && <Notice tone="warning" onDismiss={() => setReport(undefined)} dismissLabel={labels.dismiss}>
        <p>{t("An article, a download package or a video uses these files, so they were kept: {names}.", {names: report.inUse.join(", ")})}</p>
      </Notice>}
      {report && report.failed.length > 0 && <Notice tone="error">
        <p>{t("Could not delete {names}.", {names: report.failed.map(entry => entry.name).join(", ")})} <span lang="en">{report.failed[0].error}</span></p>
      </Notice>}
      {uploadWarning && <Notice tone="warning" onDismiss={() => setUploadWarning("")} dismissLabel={labels.dismiss}>
        <p>{t("Uploaded privately because public image preparation did not finish:")} <span lang="en">{uploadWarning}</span></p>
      </Notice>}
      {problem && <Notice tone="error">
        <p>{t("Could not load the media library.")} <span lang="en">{problem}</span></p>
        <button type="button" className="rc-button" onClick={() => setRefresh(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    {can(session, "media") && session.ai_image_generation && <EditorialTools>{({ImageGenerations}) =>
      <ImageGenerations session={session} onCompleted={() => { setRefresh(value => value + 1); loadMonths(); }}/>}</EditorialTools>}
    {(showUploader || uploads.items.length > 0) && <div className="ps-media-uploader">
      <DropZone onFiles={addFiles} labels={{region: t("Upload files"), title: t("Drop files to upload"), or: t("or"), select: t("Select files"),
        input: t("New file"), hint: keepPrivate
          ? t("Maximum upload file size: {limit} MiB. Files stay private until you share them with editors.", {limit: maxUploadMiB})
          : t("Maximum upload file size: {limit} MiB. Images are shared with editors and prepared for public pages automatically.", {limit: maxUploadMiB})}}/>
      <label className="ps-media-check" style={{marginTop: "0.5rem"}}>
        <input type="checkbox" checked={keepPrivate} onChange={event => setKeepPrivate(event.target.checked)}/>
        {t("Keep uploaded files private (do not share or prepare for public pages)")}
      </label>
      <UploadList items={uploads.items} labels={uploadLabels} onRetry={uploads.retry} onDismiss={uploads.dismiss}/>
      {uploads.items.some(item => item.state === "done" || item.state === "failed") && !uploads.busy &&
        <button type="button" className="rc-button" onClick={uploads.clearFinished}>{t("Clear finished uploads")}</button>}
    </div>}
    {query.mode === "grid" ? <section className="ps-media-browser" aria-label={t("Media items")}>
      <div className="ps-media-toolbar" role="group" aria-label={t("Library filters")}>
        {modeSwitch}{typeFilter}{monthFilter}{unattachedFilter}
        <button type="button" className="rc-button" aria-pressed={selecting} onClick={() => { setSelecting(value => !value); selection.clear(); }}>
          {t("Bulk select")}</button>
        <span className="ps-media-grow"/>
        {searchForm}
      </div>
      {selecting && <div className="ps-media-bulkbar" role="group" aria-label={t("Bulk actions")}>
        <span role="status">{t("{count} selected", {count: selectedItems.length})}</span>
        <button type="button" className="rc-button ps-media-danger" disabled={!selectedItems.length || deleting} onClick={() => void remove(selectedItems)}>
          {t("Delete permanently")}</button>
        <button type="button" className="rc-button" onClick={() => { setSelecting(false); selection.clear(); }}>{t("Cancel")}</button>
        <span className="ps-muted">{t("Files used by an article, a download package or a video cannot be deleted.")}</span>
      </div>}
      {items.length > 0 && <TileGrid label={t("Media items")} items={items} itemKey={item => item.file_id} itemLabel={item => item.name}
        renderTile={item => <MediaThumbnail item={item} withPreview/>} selecting={selecting} selected={selection.selected}
        onToggle={(key, on) => {
          const chosen = new Set(selection.selected);
          if (on) chosen.add(key); else chosen.delete(key);
          selection.onChange(chosen);
        }}
        href={item => hrefFor({...query, item: item.file_id, version: "", tab: "details"})} onOpen={item => open(item)} current={query.item}/>}
      {!loading && !problem && items.length === 0 && <p className="ps-media-empty">{empty}</p>}
      <div className="ps-media-more">
        {loading && <p role="status">{t("Loading media…")}</p>}
        {!loading && items.length > 0 && <span>{t("Showing {count} media items", {count: items.length})}</span>}
        {next && !loading && <button type="button" className="rc-button" onClick={() => void load("more")}>{t("Load more")}</button>}
      </div>
    </section> : <ListTable label={t("Media items")} rows={items} rowKey={item => item.file_id} rowLabel={item => item.name} columns={columns}
      rowActions={rowActions} selection={selection} loading={loading} empty={empty}
      labels={{...labels.listTable, loading: t("Loading media…")}}
      bulkActions={{actions: [{value: "delete", label: t("Delete permanently")}], label: labels.bulkActions, applyLabel: labels.apply,
        disabled: deleting || loading, onApply: () => void remove(selectedItems)}}
      filters={<span className="ps-media-filters">{modeSwitch}{typeFilter}{monthFilter}{unattachedFilter}</span>}
      search={{label: t("Search media"), value: search, buttonLabel: t("Search media"),
        onChange: value => setSearch(value.replace(/[/\\]/g, "")), onSubmit: value => change({search: value.trim(), item: ""})}}
      pagination={{page, hasNext: !!next, disabled: loading || deleting, labels: labels.paginationLabels, onPage: target => void load(target, cursors)}}/>}
    {dragging && <div className="ps-media-drop-overlay" aria-hidden="true"><p>{t("Drop files to upload")}</p></div>}
    {query.item && <AttachmentDetails key={query.item} session={session} fileID={query.item} versionID={query.version} tab={query.tab}
      territory={query.territory ?? "GLOBAL"} onTerritory={territory => onQuery({...query, territory}, {replace: true})}
      onReplaced={() => { setRefresh(value => value + 1); loadMonths(); }}
      initial={index >= 0 ? items[index] : undefined}
      hrefFor={({tab, version}) => hrefFor({...query, tab: tab ?? query.tab, version: version ?? query.version})}
      onTab={tab => onQuery({...query, tab}, {replace: true})}
      onVersion={version => onQuery({...query, version, tab: "details"}, {replace: true})}
      onShow={(version, tab) => onQuery({...query, version, tab}, {replace: true})}
      onPrevious={index > 0 ? () => open(items[index - 1], query.tab) : undefined}
      onNext={index >= 0 && index < items.length - 1 ? () => open(items[index + 1], query.tab) : undefined}
      onClose={() => onQuery({...query, item: "", version: "", territory: undefined, tab: "details"})}
      onChanged={changed => setItems(previous => previous.map(item => item.file_id === changed.file_id ? {...item, ...changed} : item))}
      onDeleted={(fileID, name) => {
        setItems(previous => previous.filter(item => item.file_id !== fileID));
        setReport({deleted: [name], inUse: [], failed: []});
        loadMonths();
        onQuery({...query, item: "", version: "", territory: undefined, tab: "details"});
      }}
      onOpenArticle={onOpenArticle} onDirty={setAttachmentDirty}/>}
  </main>;
}

/** The library with its view state in the component, for tests and embedding outside the desk. */
export function Media({session, onOpen, onDirty}: {session: Session; onOpen: (id: string) => void; onDirty: (dirty: boolean) => void}) {
  const [query, setQuery] = useState<LibraryQuery>(defaultLibraryQuery);
  const t = useMessages(mediaMessages);
  const dirty = useRef(false);
  const reportDirty = useCallback((value: boolean) => { dirty.current = value; onDirty(value); }, [onDirty]);
  const hrefFor = useCallback((next: LibraryQuery) => {
    const params = new URLSearchParams(libraryParams(next)).toString();
    return params ? `?${params}` : window.location.pathname;
  }, []);
  return <MediaLibrary session={session} query={query} onQuery={next => {
    if (!dirty.current || window.confirm(t("Leave without saving your changes?"))) setQuery(next);
  }} hrefFor={hrefFor} onOpenArticle={onOpen} onDirty={reportDirty}/>;
}

/** The Library screen at /admin/media (and /admin/media/new, which opens the uploader). */
export function MediaLibraryScreen({session, activeGarden, location, articles, setDirty}: DeskScreenContext) {
  const query = useMemo(() => parseLibraryQuery(location.query), [location.query]);
  const previous = useRef(query);
  const hrefFor = useCallback((next: LibraryQuery) => deskHref("media", libraryParams(next)), []);
  const onQuery = useCallback((next: LibraryQuery, options?: {replace?: boolean}) => {
    // Opening an attachment adds a history entry; filters and tabs replace the current one.
    const replace = options?.replace ?? (sameListing(previous.current, next) && !!previous.current.item === !!next.item);
    navigate(deskHref("media", libraryParams(next)), {replace});
  }, []);
  useEffect(() => { previous.current = query; }, [query]);
  return <MediaLibrary session={session} activeGarden={activeGarden} query={query} onQuery={onQuery} hrefFor={hrefFor} openUploader={location.path === "media/new"}
    onOpenArticle={id => articles.open(id)} onDirty={setDirty}/>;
}
