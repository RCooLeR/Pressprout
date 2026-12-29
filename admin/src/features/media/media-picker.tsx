// The media picker: a dialog the editors open to choose library versions (featured image,
// image fields, images in the classic editor). It lists the versions the reader may pick
// (operators: every version; editors: versions shared with them), searches by filename,
// shows the focused version's details and its library alt text and caption for the article's
// language, and lets operators upload new files. For an item it offers the files of the item's
// garden and those shared with every garden, and uploads go into that garden. The editor
// receives each picked version with those texts as defaults; the article keeps its own copy.
import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText, can} from "../../api";
import type {MediaVersion, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useItemGarden} from "../../hooks/use-item-garden";
import {fileSize, isImage, isVideo, rasterImageTypes, readTexts, readVersions, uploadLimit, uploadMediaFile} from "./media-api";
import type {LibraryItem} from "./media-api";
import {mediaMessages} from "./media-messages";
import {MediaThumbnail} from "./media-thumbnail";
import {useUploadLabels} from "./upload-labels";
import {Modal} from "./ui/modal";
import {TileGrid} from "./ui/tile-grid";
import {DropZone, UploadList, useUploadQueue} from "./ui/uploader";

/** A picked version with its library alt text and caption for the requested language. */
export interface MediaPick {
  version: MediaVersion;
  /** Present when `locale` was given and the texts could be read; empty strings when none are saved. */
  texts?: {locale: string; alt: string; caption: string};
}

export interface MediaPickerProps {
  session: Session;
  /** The dialog title, such as "Featured image". */
  title: string;
  /** The confirm button, such as "Set featured image"; "Select" by default. */
  confirmLabel?: string;
  /** "image" lists images only (default), "file" every type and "video" the MP4s allowed to play in public. */
  kind?: "image" | "file" | "video";
  /** Restrict image picks to originals that produce JPEG renditions. */
  rasterOnly?: boolean;
  multiple?: boolean;
  limit?: number;
  reviewExcess?: boolean;
  /** The article's content language: picks carry the library alt text and caption in it. */
  locale?: string;
  /** Versions that cannot be picked here, such as images already in the gallery. */
  disabledIDs?: ReadonlySet<string>;
  /** Version IDs selected when the dialog opens. */
  initialSelection?: readonly string[];
  onSelect: (picks: MediaPick[]) => void;
  onClose: () => void;
}

interface SelectionPage {items: MediaVersion[]; next?: string}
type PickerTab = "library" | "upload";

export function MediaPicker({session, title, confirmLabel, kind = "image", multiple = false, limit, reviewExcess, rasterOnly = false, locale, disabledIDs, initialSelection,
  onSelect, onClose}: MediaPickerProps) {
  const t = useMessages(mediaMessages);
  const {locale: deskLocale} = useDeskLanguage();
  const garden = useItemGarden();
  const id = useId();
  const supported = (item: MediaVersion) => !rasterOnly || rasterImageTypes.has(item.detected_type.toLowerCase());
  const canUpload = kind !== "video" && can(session, "media");
  const [tab, setTab] = useState<PickerTab>("library");
  const [items, setItems] = useState<MediaVersion[]>([]);
  const [next, setNext] = useState("");
  const [query, setQuery] = useState("");
  const [submitted, setSubmitted] = useState("");
  const [loading, setLoading] = useState(true);
  const [problem, setProblem] = useState("");
  const [selected, setSelected] = useState<string[]>(() => [...(initialSelection ?? [])]);
  const cache = useRef(new Map<string, MediaVersion>());
  const [withdrawn, setWithdrawn] = useState(false);
  const [focused, setFocused] = useState<string>(initialSelection?.[0] ?? "");
  const [texts, setTexts] = useState<{alt: string; caption: string} | "loading" | "failed">();
  const [confirming, setConfirming] = useState(false);
  const request = useRef<AbortController | null>(null);

  const confirmation = useRef<AbortController | null>(null);
  const [missingDefaults, setMissingDefaults] = useState(false);
  useEffect(() => () => confirmation.current?.abort(), []);
  const close = () => {
    confirmation.current?.abort();
    onClose();
  };
  const add = (previous: string[], id: string, manual = false) => {
    if (previous.includes(id) || disabledIDs?.has(id) || (limit !== undefined && previous.length >= limit && !(manual && reviewExcess))) return previous;
    return multiple ? [...previous, id] : [id];
  };

  async function load(prefix: string, before?: string) {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true); setProblem("");
    const params = new URLSearchParams({limit: "40", kind});
    if (garden) params.set("garden_id", garden);
    if (prefix) params.set("q", prefix);
    if (before) params.set("before", before);
    try {
      const page = await api<SelectionPage>(`/media/selections?${params}`, "GET", undefined, undefined, controller.signal);
      if (controller.signal.aborted) return;
      setItems(previous => before ? [...previous, ...page.items] : page.items);
      setNext(page.next ?? "");
    } catch (error) {
      if (!controller.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }
  useEffect(() => {
    void load(submitted);
    return () => request.current?.abort();
  }, [submitted, kind, garden]);

  const focusedItem = items.find(item => item.version_id === focused) ?? cache.current.get(focused);
  useEffect(() => {
    if (!locale || !focusedItem) { setTexts(undefined); return; }
    const controller = new AbortController();
    setTexts("loading");
    readTexts(focusedItem.version_id, locale, controller.signal).then(result => {
      if (!controller.signal.aborted) setTexts({alt: result.alt, caption: result.caption});
    }, () => { if (!controller.signal.aborted) setTexts("failed"); });
    return () => controller.abort();
  }, [focusedItem?.version_id, locale]);

  const maxUploadMiB = session.limits?.max_upload_mib ?? Math.round(uploadLimit / (1024 * 1024));
  const maxUploadBytes = maxUploadMiB * 1024 * 1024;
  const uploads = useUploadQueue((file, onProgress, signal) => uploadMediaFile(file, {gardenID: garden, ready: kind === "image", onProgress, signal}), {
    concurrency: 2, maxBytes: maxUploadBytes,
    tooLarge: () => t("This file is larger than the {limit} MiB upload limit.", {limit: maxUploadMiB}),
    errorText: error => errorText(error),
    onUploaded: version => {
      if (kind === "image" && !isImage(version)) return;
      setItems(previous => [version, ...previous.filter(item => item.version_id !== version.version_id)]);
      cache.current.set(version.version_id, version);
      if (supported(version) && !confirmation.current) {
        setMissingDefaults(false);
        setSelected(previous => add(previous, version.version_id));
      }
      setFocused(version.version_id);
      setTab("library");
    },
  });
  const uploadLabels = useUploadLabels();

  const toggle = (item: MediaVersion) => {
    cache.current.set(item.version_id, item);
    setFocused(item.version_id);
    setMissingDefaults(false);
    setSelected(previous => previous.includes(item.version_id)
      ? previous.filter(value => value !== item.version_id)
      : add(previous, item.version_id, true));
  };

  async function confirm(allowMissing = false) {
    if (!selected.length || confirmation.current || (limit !== undefined && selected.length > limit)) return;
    const controller = new AbortController();
    const {signal} = controller;
    confirmation.current = controller;
    setConfirming(true);
    setMissingDefaults(false);
    setWithdrawn(false);
    setProblem("");
    try {
      // Recheck hidden picks in case their availability changed between searches.
      const available = new Map(items.map(item => [item.version_id, item]));
      const hidden = selected.filter(id => !available.has(id));
      for (let i = 0; i < hidden.length; i += 100) {
        const versions = await readVersions(hidden.slice(i, i + 100), signal);
        if (signal.aborted) return;
        for (const item of versions) {
          if (kind === "image" && !isImage(item)) continue;
          if (kind === "video" && (!isVideo(item) || !item.public_video)) continue;
          available.set(item.version_id, item);
        }
      }
      const picks = selected.map(id => available.get(id)).filter((item): item is MediaVersion => !!item && supported(item));
      if (picks.length !== selected.length) {
        setSelected(picks.map(item => item.version_id));
        setFocused(picks[0]?.version_id ?? "");
        setWithdrawn(true);
        return;
      }
      const result: MediaPick[] = await Promise.all(picks.map(async version => {
        if (!locale) return {version};
        try {
          const saved = await readTexts(version.version_id, locale, signal);
          return {version, texts: {locale: saved.locale, alt: saved.alt, caption: saved.caption}};
        } catch {
          return {version};
        }
      }));
      if (signal.aborted) return;
      if (locale && !allowMissing && result.some(pick => !pick.texts)) {
        setMissingDefaults(true);
        return;
      }
      onSelect(result);
    } catch (error) {
      if (!signal.aborted) setProblem(errorText(error));
    } finally {
      confirmation.current = null;
      if (!signal.aborted) setConfirming(false);
    }
  }

  const languageName = (tag: string) => {
    try { return new Intl.DisplayNames([deskLocale], {type: "language"}).of(tag) ?? tag; } catch { return tag; }
  };
  const excess = limit !== undefined && selected.length > limit;
  const selectedSet = new Set(selected);
  return <Modal title={title} closeLabel={t("Close dialog")} onClose={close} className="ps-media-picker" footer={<>
    <span role="status">{limit === undefined ? t("{count} selected", {count: selected.length})
      : t("{count} of {limit} selected", {count: selected.length, limit})}</span>
    {excess && <span role="alert">{t("Deselect extra files before continuing.")}</span>}
    {missingDefaults && <>
      <span role="alert">{t("The library alt text and caption could not be loaded.")}</span>
      <button type="button" className="rc-button" onClick={() => void confirm(true)}>{t("Continue without unavailable defaults")}</button>
    </>}
    <span className="ps-media-grow"/>
    <button type="button" className="rc-button" onClick={close}>{t("Cancel")}</button>
    <button type="button" className="rc-button rc-button-primary" disabled={!selected.length || confirming || excess} onClick={() => void confirm()}>
      {confirmLabel ?? t("Select")}</button>
  </>}>
    <div lang={deskLocale} className="ps-media-picker-body">
      {rasterOnly && <p className="ps-muted">{t("SEO images must be JPEG, PNG, GIF or WebP. SVG is unavailable.")}</p>}
      {canUpload && <div className="ps-media-tabs" role="tablist" aria-label={t("Picker sections")}>
        {(["upload", "library"] as const).map(entry => <button key={entry} type="button" role="tab" id={`${id}-${entry}-tab`}
          aria-selected={tab === entry} aria-controls={`${id}-${entry}`} onClick={() => setTab(entry)}>
          {entry === "upload" ? t("Upload files") : t("Media Library")}</button>)}
      </div>}
      {tab === "upload" && canUpload ? <div id={`${id}-upload`} role="tabpanel" aria-labelledby={`${id}-upload-tab`} className="ps-media-picker-upload">
        <DropZone onFiles={files => uploads.add(files)} accept={rasterOnly ? [...rasterImageTypes].join(",") : kind === "image" ? "image/*" : undefined} labels={{region: t("Upload files"),
          title: t("Drop files to upload"), or: t("or"), select: t("Select files"), input: t("New file"),
          hint: kind === "image"
            ? t("Maximum upload file size: {limit} MiB. Images are shared with editors and prepared for public pages automatically.", {limit: maxUploadMiB})
            : t("Maximum upload file size: {limit} MiB. Files stay private until you share them with editors.", {limit: maxUploadMiB})}}/>
        <UploadList items={uploads.items} labels={uploadLabels} onRetry={uploads.retry} onDismiss={uploads.dismiss}/>
      </div> : <div id={`${id}-library`} role={canUpload ? "tabpanel" : undefined} aria-labelledby={canUpload ? `${id}-library-tab` : undefined}
        className="ps-media-picker-library">
        <div className="ps-media-picker-main">
          <form className="ps-media-search" role="search" onSubmit={(event: FormEvent) => { event.preventDefault(); setSubmitted(query.trim()); }}>
            <label className="rc-visually-hidden" htmlFor={`${id}-search`}>{t("Search media")}</label>
            <input id={`${id}-search`} type="search" value={query} maxLength={255} placeholder={t("Search by file name, alt text, or caption…")}
              onChange={event => setQuery(event.target.value.replace(/[/\\]/g, ""))}/>
            <button type="submit" className="rc-button">{t("Search")}</button>
          </form>
          {withdrawn && <p className="ps-notice" role="alert">{t("Some selected files are no longer available. Review your selection and try again.")}</p>}
          {problem && <p className="ps-notice" role="alert">{t("Could not load the media library.")} <span lang="en">{problem}</span></p>}
          {items.length > 0 && <TileGrid label={t("Media items")} items={items} itemKey={item => item.version_id} itemLabel={item => item.name}
            renderTile={item => <MediaThumbnail item={item as LibraryItem} withPreview={can(session, "media")} showName={false}/>} showName
            selected={selectedSet} onOpen={toggle} disabled={item => confirming || !supported(item) || (!selectedSet.has(item.version_id) && (!!disabledIDs?.has(item.version_id) || (!reviewExcess && limit !== undefined && selected.length >= limit)))}
            current={focused}/>}
          {!loading && !problem && items.length === 0 && <p className="ps-media-empty">{submitted
            ? t("No media files match these filters.") : kind === "video" ? t("Upload an MP4 in Media and allow public playback to list it here.")
              : kind === "image" ? t("No images you can choose yet.") : t("No files you can choose yet.")}</p>}
          <div className="ps-media-more">
            {loading && <p role="status">{t("Loading media…")}</p>}
            {next && !loading && <button type="button" className="rc-button" onClick={() => void load(submitted, next)}>{t("Load more")}</button>}
          </div>
        </div>
        <aside className="ps-media-picker-side" aria-label={t("Attachment details")}>
          {focusedItem ? <>
            <h3>{t("Attachment details")}</h3>
            <span className="ps-media-picker-thumb"><MediaThumbnail item={focusedItem as LibraryItem} withPreview={can(session, "media")}/></span>
            <dl className="ps-media-facts">
              <dt>{t("File name")}</dt><dd>{focusedItem.name}</dd>
              <dt>{t("File type")}</dt><dd>{focusedItem.detected_type} · {fileSize(focusedItem.bytes, deskLocale)}</dd>
              {isImage(focusedItem) && <><dt>{t("Public images")}</dt><dd>
                {focusedItem.featured_rendition && focusedItem.inline_rendition ? t("Ready for public pages")
                  : !focusedItem.featured_rendition && !focusedItem.inline_rendition ? t("Not prepared for public pages")
                    : `${focusedItem.featured_rendition ? t("Featured image prepared") : t("Featured image not prepared")} · ${focusedItem.inline_rendition ? t("Inline image prepared") : t("Inline image not prepared")}`}</dd></>}
            </dl>
            <details className="ps-muted"><summary>{t("Technical details")}</summary>
              <dl className="ps-media-facts"><dt>{t("Version")}</dt><dd><code>{focusedItem.version_id}</code></dd></dl>
            </details>
            {locale && <>
              <h3>{t("Library defaults · {language}", {language: languageName(locale)})}</h3>
              {texts === "loading" && <p role="status">{t("Loading alt text and caption…")}</p>}
              {texts === "failed" && <p className="ps-muted">{t("The library alt text and caption could not be loaded.")}</p>}
              {texts && typeof texts === "object" && <dl className="ps-media-facts">
                {isImage(focusedItem) && <><dt>{t("Alternative text")}</dt><dd lang={locale}>{texts.alt || "—"}</dd></>}
                <dt>{t("Caption")}</dt><dd lang={locale}>{texts.caption || "—"}</dd>
              </dl>}
              <p className="ps-muted">{t("The article keeps its own copy; edit it there.")}</p>
            </>}
          </> : <p className="ps-muted">{t("Select a file to see its details.")}</p>}
        </aside>
      </div>}
    </div>
  </Modal>;
}
