// Attachment details: one logical file in a dialog over the library, with its preview on the
// left and tabs on the right (details, versions, rights, usage, download package). The file's
// newest version is shown unless the address names another; alt text and caption, the
// description and rights belong to the shown version.
import {useEffect, useRef, useState} from "react";
import {APIError, errorText, can} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {ReferenceUsage} from "../../reference-usage";
import {MediaDescriptionEditor} from "./media-description";
import {MediaRightsEditor} from "./media-rights";
import {MediaTextsEditor} from "./media-texts";
import {MediaPackageForm} from "./media-package";
import {useThumbnail} from "./media-thumbnail";
import {MediaThumbnail} from "./media-thumbnail";
import {VideoCompanionsEditor} from "./video-companions";
import {deleteMediaFile, fileSize, isImage, isVideo, readFileVersions, renditionImageTypes, setEditorial, setPublicVideo, setRendition, uploadLimit, uploadMediaFile} from "./media-api";
import type {LibraryItem, RenditionKind} from "./media-api";
import {detailTabs} from "./library-query";
import type {DetailTab} from "./library-query";
import {mediaMessages} from "./media-messages";
import {Modal, ModalIconButton} from "./ui/modal";
import {DropZone, UploadList, useUploadQueue} from "./ui/uploader";
import {useUploadLabels} from "./upload-labels";

export interface AttachmentDetailsProps {
  session: Session;
  fileID: string;
  versionID: string;
  tab: DetailTab;
  /** The library row, shown while the versions load. */
  initial?: LibraryItem;
  hrefFor: (change: {tab?: DetailTab; version?: string}) => string;
  onTab: (tab: DetailTab) => void;
  onVersion: (versionID: string) => void;
  /** Shows a version on another tab: its rights or usage. */
  onShow: (versionID: string, tab: DetailTab) => void;
  onPrevious?: () => void;
  onNext?: () => void;
  onClose: () => void;
  /** The file's newest version changed (sharing, renditions, a new version). */
  onChanged: (item: LibraryItem) => void;
  onDeleted: (fileID: string, name: string) => void;
  onOpenArticle: (id: string) => void;
  onDirty: (dirty: boolean) => void;
}

const tabLabels = {details: "Details", versions: "Versions", rights: "Rights", usage: "Usage", package: "Download package"} as const;

function DetailsPreview({item, label}: {item: LibraryItem; label: string}) {
  const box = useRef<HTMLDivElement>(null);
  const {image, unavailable} = useThumbnail(item.version_id, renditionImageTypes.has(item.detected_type.toLowerCase()), box);
  return <div ref={box} className="ps-media-details-preview">
    {isVideo(item) ? <video key={item.version_id} controls playsInline preload="metadata" aria-label={label}
      src={`/api/v1/media/versions/${encodeURIComponent(item.version_id)}/preview`}/>
      : image && !unavailable ? <figure><img src={image} alt={label}/></figure> : <MediaThumbnail item={item} withPreview={false} withRendition={false}/>}
  </div>;
}

export function AttachmentDetails(props: AttachmentDetailsProps) {
  const {session, fileID, versionID, tab, initial, onChanged} = props;
  const t = useMessages(mediaMessages);
  const {locale} = useDeskLanguage();
  const [versions, setVersions] = useState<LibraryItem[]>();
  const [loadProblem, setLoadProblem] = useState("");
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [territory, setTerritory] = useState("GLOBAL");
  const dirty = useRef(false);

  useEffect(() => {
    const request = new AbortController();
    setLoadProblem("");
    readFileVersions(fileID, request.signal).then(items => {
      if (!request.signal.aborted) setVersions(items);
    }, error => {
      if (!request.signal.aborted) setLoadProblem(error instanceof APIError && error.status === 404 ? t("This media file no longer exists.") : errorText(error));
    });
    return () => request.abort();
  }, [fileID, attempt]);

  // The newest version is the latest upload; the list is ordered by version ID.
  const newest = versions?.length ? [...versions].sort((a, b) => (b.created_at ?? "").localeCompare(a.created_at ?? "") || b.version_id.localeCompare(a.version_id))[0] : undefined;
  const item = versionID ? versions?.find(version => version.version_id === versionID)
    : newest ?? (!versions && initial?.file_id === fileID ? initial : undefined);
  const isNewest = !!item && (!newest || item.version_id === newest.version_id);
  const name = item?.name ?? "";

  function update(changed: LibraryItem) {
    setVersions(previous => previous?.map(version => version.version_id === changed.version_id ? {...version, ...changed} : version));
    if (newest && changed.version_id === newest.version_id) onChanged({...newest, ...changed, version_count: versions?.length, attached: initial?.attached});
  }

  async function act(run: () => Promise<void>) {
    setBusy(true); setProblem(""); setNotice("");
    try { await run(); } catch (error) { setProblem(errorText(error)); } finally { setBusy(false); }
  }
  const share = (target: LibraryItem) => act(async () => {
    const receipt = await setEditorial(target.version_id, !target.editorial);
    update({...target, editorial: receipt.editorial});
    setNotice(receipt.editorial ? t("Version shared with editors.") : t("Version retracted from editors."));
  });
  const playback = (target: LibraryItem) => act(async () => {
    const {public_video} = await setPublicVideo(target.version_id, !target.public_video);
    update({...target, public_video});
    setNotice(public_video ? t("Public playback allowed.") : t("Public playback revoked."));
  });
  const rendition = (target: LibraryItem, kind: RenditionKind) => act(async () => {
    const enabled = !target[`${kind}_rendition`];
    const receipt = await setRendition(target.version_id, kind, enabled);
    update({...target, ...receipt});
    const prepared = receipt[`${kind}_rendition`];
    setNotice(kind === "featured" ? (prepared ? t("Public featured image prepared.") : t("Public featured image revoked."))
      : (prepared ? t("Public inline image prepared.") : t("Public inline image revoked.")));
  });
  const remove = () => {
    if (!item || !window.confirm(t("You are about to permanently delete {name} and all its versions. This cannot be undone.", {name}))) return;
    void act(async () => {
      try {
        await deleteMediaFile(fileID);
        props.onDeleted(fileID, name);
      } catch (error) {
        if (error instanceof APIError && error.status === 409) throw new Error(t("An article, a download package or a video uses this file, so it cannot be deleted."));
        throw error;
      }
    });
  };

  const uploads = useUploadQueue((file, onProgress, signal) => uploadMediaFile(file, {fileID, onProgress, signal}), {
    concurrency: 1, maxBytes: uploadLimit,
    tooLarge: () => t("This file is larger than the 128 MiB upload limit."),
    errorText: error => errorText(error),
    onUploaded: version => {
      setNotice(t("Replacement version uploaded with the previous version's texts and rights."));
      setVersions(previous => [{...version, attached: false}, ...(previous ?? [])]);
      onChanged({...version, attached: initial?.attached, version_count: (versions?.length ?? 0) + 1});
      props.onVersion(version.version_id);
    },
  });
  const uploadLabels = useUploadLabels();

  const tabs = detailTabs.filter(entry => entry !== "package" || !!item);
  const title = t("Attachment details");
  const label = (entry: DetailTab) => entry === "versions" && versions ? t("Versions ({count})", {count: versions.length}) : t(tabLabels[entry]);
  const created = item?.created_at ? new Intl.DateTimeFormat(locale, {dateStyle: "long", timeStyle: "short"}).format(new Date(item.created_at)) : "";

  return <Modal title={title} closeLabel={t("Close dialog")} onClose={() => {
    if (dirty.current && !window.confirm(t("Leave without saving your changes?"))) return;
    props.onClose();
  }} className="ps-media-details" headerActions={<>
    <ModalIconButton direction="previous" label={t("Previous media item")} disabled={!props.onPrevious} onClick={() => props.onPrevious?.()}/>
    <ModalIconButton direction="next" label={t("Next media item")} disabled={!props.onNext} onClick={() => props.onNext?.()}/>
  </>}>
    <div className="ps-media-details-body" lang={locale}>
      {item ? <DetailsPreview item={item} label={t("Preview of {name}", {name})}/> : <div className="ps-media-details-preview"/>}
      <div className="ps-media-details-side">
        {loadProblem && <div className="ps-notice" role="alert"><p><span lang="en">{loadProblem}</span></p>
          <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button></div>}
        {!item && !loadProblem && (versions ? <p role="alert" className="ps-notice">
          {versionID && newest ? t("This version is unavailable.") : t("This media file no longer exists.")} {newest && <a href={props.hrefFor({version: ""})}>{t("Show the newest version")}</a>}
        </p> : <p role="status">{t("Loading media file…")}</p>)}
        {item && <>
          <nav className="ps-media-tabs" aria-label={t("Attachment sections")}>
            {tabs.map(entry => <a key={entry} href={props.hrefFor({tab: entry})} aria-current={entry === tab ? "page" : undefined}
              onClick={event => {
                if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                event.preventDefault();
                props.onTab(entry);
              }}>{label(entry)}</a>)}
          </nav>
          <div className="ps-media-details-pane">
            {problem && <p className="ps-notice" role="alert"><span lang="en">{problem}</span></p>}
            {notice && <p className="ps-notice ps-success" role="status">{notice}</p>}
            {tab === "details" && <>
              {!isNewest && <p className="ps-notice">{t("You are looking at an older version.")} <a href={props.hrefFor({version: ""})}
                onClick={event => { event.preventDefault(); props.onVersion(""); }}>{t("Show the newest version")}</a></p>}
              <dl className="ps-media-facts">
                <dt>{t("Uploaded on")}</dt><dd>{created || "—"}</dd>
                <dt>{t("File name")}</dt><dd>{name}</dd>
                <dt>{t("File type")}</dt><dd>{item.detected_type}</dd>
                <dt>{t("File size")}</dt><dd>{fileSize(item.bytes, locale)}</dd>
                <dt>{t("Version")}</dt><dd><code>{item.version_id}</code></dd>
                <dt>{t("Sharing")}</dt><dd><span className={"ps-media-chip" + (item.editorial ? "" : " is-muted")}>
                  {item.editorial ? t("Shared with editors") : t("Operator only")}</span></dd>
                {renditionImageTypes.has(item.detected_type) && <><dt>{t("Public images")}</dt><dd>
                  {item.featured_rendition ? t("Featured image prepared") : t("Featured image not prepared")}
                  {" · "}{item.inline_rendition ? t("Inline image prepared") : t("Inline image not prepared")}</dd></>}
                <dt>{t("Usage")}</dt><dd>{initial?.attached ? t("Used by an article, a download package or a video") : t("Unattached")}</dd>
              </dl>
              <MediaTextsEditor key={item.version_id} versionID={item.version_id} image={isImage(item)}/>
              {isVideo(item) && <VideoCompanionsEditor key={"companions:" + item.version_id} versionID={item.version_id} session={session} locale={locale} onDirty={value => {
                dirty.current = value;
                props.onDirty(value);
              }}/>}
              {renditionImageTypes.has(item.detected_type) && <section className="ps-media-description-box">
                <h3>{t("Description")}</h3>
                <MediaDescriptionEditor key={item.version_id} versionID={item.version_id}/>
              </section>}
              <div className="ps-media-links">
                <button type="button" disabled={busy} onClick={() => void share(item)}>
                  {item.editorial ? t("Retract from editors") : t("Share with editors")}</button>
                {isVideo(item) && <button type="button" disabled={busy} onClick={() => void playback(item)}>
                  {item.public_video ? t("Revoke public playback") : t("Allow public playback")}</button>}
                {(["featured", "inline"] as const).map(kind => (item[`${kind}_rendition`] || renditionImageTypes.has(item.detected_type)) &&
                  <button key={kind} type="button" disabled={busy} onClick={() => void rendition(item, kind)}>
                    {kind === "featured" ? (item.featured_rendition ? t("Revoke public featured image") : t("Prepare public featured image"))
                      : (item.inline_rendition ? t("Revoke public inline image") : t("Prepare public inline image"))}
                  </button>)}
                <button type="button" className="is-danger" disabled={busy} onClick={remove}>{t("Delete permanently")}</button>
              </div>
              {isVideo(item) && !item.public_video && <p className="ps-muted">{t("Visitors can download the original MP4 when a public page uses this version.")}</p>}
            </>}
            {tab === "versions" && <section aria-label={t("Version history")}>
              <ul className="ps-media-versions">
                {(versions ?? []).map(version => <li key={version.version_id} aria-current={version.version_id === item.version_id ? "true" : undefined}>
                  <span><strong>{version.name}</strong> · {fileSize(version.bytes, locale)} · {version.detected_type}</span>
                  <span className="ps-muted">{version.created_at ? new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(new Date(version.created_at)) : ""}
                    {" · "}<code>{version.version_id}</code>{newest?.version_id === version.version_id ? " · " + t("Newest") : ""}</span>
                  <span className="ps-media-row">
                    <span className={"ps-media-chip" + (version.editorial ? "" : " is-muted")}>{version.editorial ? t("Shared with editors") : t("Operator only")}</span>
                    {version.version_id !== item.version_id && <button type="button" className="rc-button"
                      onClick={() => props.onVersion(version.version_id === newest?.version_id ? "" : version.version_id)}>{t("Show this version")}</button>}
                    <button type="button" className="rc-button" disabled={busy} onClick={() => void share(version)}>
                      {version.editorial ? t("Retract from editors") : t("Share with editors")}</button>
                    {isVideo(version) && <button type="button" className="rc-button" disabled={busy} onClick={() => void playback(version)}>
                      {version.public_video ? t("Revoke public playback") : t("Allow public playback")}</button>}
                    {(["featured", "inline"] as const).map(kind => (version[`${kind}_rendition`] || renditionImageTypes.has(version.detected_type)) &&
                      <button key={kind} type="button" className="rc-button" disabled={busy} onClick={() => void rendition(version, kind)}>
                        {kind === "featured" ? (version.featured_rendition ? t("Revoke public featured image") : t("Prepare public featured image"))
                          : (version.inline_rendition ? t("Revoke public inline image") : t("Prepare public inline image"))}
                      </button>)}
                    <button type="button" className="rc-button" onClick={() => props.onShow(version.version_id === newest?.version_id ? "" : version.version_id, "rights")}>
                      {t("Media rights")}</button>
                    <button type="button" className="rc-button" onClick={() => props.onShow(version.version_id === newest?.version_id ? "" : version.version_id, "usage")}>
                      {t("View usage")}</button>
                  </span>
                </li>)}
              </ul>
              <h3>{t("Upload a new version")}</h3>
              <p className="ps-muted">{t("A new version keeps this file's place in the library and starts with this version's alt text, captions, description and rights, which you can then edit. Articles keep the version they already use until an editor replaces it.")}</p>
              <DropZone multiple={false} onFiles={files => uploads.add(files.slice(0, 1))} disabled={uploads.busy} labels={{
                region: t("Upload a new version"), title: t("Drop a file to upload"), or: t("or"), select: t("Select a file"),
                input: t("Replacement file"), hint: t("Maximum upload file size: 128 MiB."),
              }}/>
              <UploadList items={uploads.items} labels={uploadLabels} onRetry={uploads.retry} onDismiss={uploads.dismiss}/>
            </section>}
            {tab === "rights" && <MediaRightsEditor key={item.version_id + ":" + territory} selection={{version_id: item.version_id, name, territory}}
              close={() => props.onTab("details")} select={selection => setTerritory(selection.territory)}/>}
            {tab === "usage" && <section className="ps-media-usage" aria-label={t("Media reference usage")}>
              <ReferenceUsage key={item.version_id} initiallyOpen endpoint={`/media/versions/${item.version_id}/usage`} onOpen={props.onOpenArticle}
                change={can(session, "content") ? {kind: "media", id: item.version_id} : undefined}/>
            </section>}
            {tab === "package" && <MediaPackageForm key={item.version_id} version={item} onDirty={value => {
              dirty.current = value;
              props.onDirty(value);
            }}/>}
          </div>
        </>}
      </div>
    </div>
  </Modal>;
}
