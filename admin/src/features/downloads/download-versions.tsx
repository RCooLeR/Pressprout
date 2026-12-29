import {Fragment, useCallback, useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {ConfirmDialog} from "../content/ui/confirm-dialog";
import {MediaPicker} from "../media";
import type {MediaPick} from "../media";
import {downloadState, formatBytes, formatCount, formatDownloadDate, isZero} from "./download-format";
import {VersionNotes} from "./download-notes";
import type {NotesFlags} from "./download-notes";
import {addDownloadVersion, problemCode, removeVersion} from "./downloads-api";
import type {DownloadDetail, DownloadVersion, NotesState} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";

const defaultMaxFiles = 50;

// Versions and files: every immutable file version the download binds, newest upload first, with
// its own grants and completed downloads. New versions come from the media library; ones with only
// historical grants can be archived and restored, others without grants unbound. Each carries
// the notes recipients read on the terms page.
export function DownloadVersions({detail, session, deny, onBusy, onDirty, onChanged, onNotes, onRemoved}: {
  detail: DownloadDetail; session: Session; deny: (error: unknown) => boolean;
  onBusy: (busy: boolean) => void; onDirty: (dirty: boolean) => void; onChanged: (detail: DownloadDetail, added: number) => void;
  onNotes: (state: NotesState) => void; onRemoved: (detail: DownloadDetail, name: string) => void;
}) {
  const t = useMessages(downloadsMessages);
  const maxFiles = session.limits?.max_download_package_files ?? defaultMaxFiles;
  const {locale} = useDeskLanguage();
  const [picking, setPicking] = useState(false);
  const [adding, setAdding] = useState(false);
  const [problem, setProblem] = useState("");
  const [removing, setRemoving] = useState<DownloadVersion>();
  const [removeFailed, setRemoveFailed] = useState(false);
  const [removeBusy, setRemoveBusy] = useState(false);
  const [flags, setFlags] = useState<Record<string, NotesFlags>>({});
  const closed = downloadState(detail) !== "active";
  const full = detail.versions.length >= maxFiles;
  const noteFlags = useCallback((versionID: string, next?: NotesFlags) => setFlags(previous => {
    if (!next) {
      if (!(versionID in previous)) return previous;
      const {[versionID]: _gone, ...rest} = previous;
      return rest;
    }
    const known = previous[versionID];
    return known && known.dirty === next.dirty && known.busy === next.busy ? previous : {...previous, [versionID]: next};
  }), []);
  const anyNotes = Object.values(flags);
  const notesBusy = anyNotes.some(flag => flag.busy);
  const notesDirty = anyNotes.some(flag => flag.dirty);
  useEffect(() => { onBusy(adding || removeBusy || notesBusy); }, [adding, removeBusy, notesBusy, onBusy]);
  useEffect(() => { onDirty(notesDirty); }, [notesDirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  const remove = async (file: DownloadVersion) => {
    setRemoveBusy(true);
    setRemoveFailed(true);
    setProblem("");
    try {
      onRemoved(await removeVersion(detail.package_id, file.version_id), file.name);
    } catch (error) {
      if (deny(error)) return;
      const code = problemCode(error);
      setProblem(code === "download-version-granted" ? t("Grants were issued for this version, so it stays bound.")
        : code === "download-last-version" ? t("A download keeps at least one version.") : errorText(error));
    } finally {
      setRemoveBusy(false);
      setRemoving(undefined);
    }
  };

  const add = async (picks: MediaPick[]) => {
    setPicking(false);
    const chosen = picks.map(pick => pick.version.version_id).filter(id => !detail.versions.some(file => file.version_id === id));
    if (!chosen.length) return;
    setAdding(true);
    setRemoveFailed(false);
    setProblem("");
    let latest: DownloadDetail | undefined;
    let added = 0;
    for (const id of chosen) {
      try {
        latest = await addDownloadVersion(detail.package_id, id);
        added++;
      } catch (error) {
        if (deny(error)) return;
        setProblem(errorText(error));
        break;
      }
    }
    setAdding(false);
    if (latest) onChanged(latest, added);
  };

  return <div className="ps-dl-box">
    {problem && <Notice tone="error" inline><p>{(removeFailed ? t("Could not remove the version.") : t("Could not add the version."))} <span lang="en">{problem}</span></p></Notice>}
    <div className="ps-dl-scroll" role="region" aria-label={t("Bound file versions")} tabIndex={0}>
      <table className="ps-dl-grid">
        <thead><tr>
          <th scope="col">{t("File")}</th>
          <th scope="col" className="ps-dl-number">{t("Size")}</th>
          <th scope="col">{t("Uploaded")}</th>
          <th scope="col" className="ps-dl-number">{t("Grants")}</th>
          <th scope="col" className="ps-dl-number">{t("Downloads")}</th>
          <th scope="col"><span className="visually-hidden">{t("Actions")}</span></th>
        </tr></thead>
        <tbody>{detail.versions.map((file, index) => {
          const granted = !isZero(file.grants_issued);
          const only = detail.versions.length < 2;
          const reason = detail.public_version_id === file.version_id ? t("Public URL") : granted && !file.archivable ? t("Cannot remove {name}: grants were issued for this version.", {name: file.name})
            : only ? t("Cannot remove {name}: a download keeps at least one version.", {name: file.name}) : "";
          return <Fragment key={file.version_id}>
            <tr>
              <th scope="row">
                <a href={deskHref("media", {item: file.file_id, version: file.version_id, tab: "versions"})}><bdi>{file.name}</bdi></a>
                {detail.public_version_id === file.version_id && !detail.publication_unavailable && downloadState(detail) === "active" && <> <Badge tone="ok">{t("Public")}</Badge></>}
                {index === 0 && detail.versions.length > 1 && <> <Badge>{t("Newest")}</Badge></>}
                <div className="ps-dl-meta">{file.detected_type} · <code title={file.sha256}>SHA-256 {file.sha256.slice(0, 12)}…</code></div>
              </th>
              <td className="ps-dl-number">{formatBytes(file.bytes, locale)}</td>
              <td><time dateTime={file.uploaded_at}>{formatDownloadDate(file.uploaded_at, locale)}</time></td>
              <td className="ps-dl-number">{formatCount(file.grants_issued, locale)}</td>
              <td className="ps-dl-number">{formatCount(file.transfers, locale)}</td>
              <td><button type="button" className="ps-dl-danger-link" disabled={!!reason || removeBusy} title={reason || undefined}
                aria-label={reason || t("Remove {name}", {name: file.name})} onClick={() => setRemoving(file)}>{t("Remove")}</button></td>
            </tr>
            <tr className="ps-dl-notes-row"><td colSpan={6}>
              <VersionNotes packageID={detail.package_id} file={file} deny={deny} onSaved={onNotes} onFlags={noteFlags}/>
            </td></tr>
          </Fragment>;
        })}</tbody>
      </table>
    </div>
    <div className="ps-dl-box-actions">
      <button type="button" className="rc-button" disabled={closed || full || adding} onClick={() => setPicking(true)}>
        {adding ? t("Adding…") : t("Add version from the media library")}
      </button>
    </div>
    <p className="ps-dl-help">{closed ? t("This download is revoked or expired and takes no new versions.")
      : full ? t("A download holds at most {limit} file versions.", {limit: maxFiles})
        : t("Each grant names one version. Added versions stay bound, and existing grants keep theirs.")}</p>
    <p className="ps-dl-help">{t("Recipients see each version’s notes on the download’s terms page.")}</p>
    {removing && <ConfirmDialog title={t("Remove this version?")} confirmLabel={t("Remove version")} cancelLabel={t("Cancel")} busy={removeBusy}
      busyLabel={t("Removing…")} tone="danger" onConfirm={() => void remove(removing)} onCancel={() => setRemoving(undefined)}>
      <p>{removing.archivable ? t("Archive {name}? Historical grants, notes and downloads stay on record. Add the version again to restore it.", {name: removing.name})
        : t("Remove {name} from “{label}”? No grant names it, so nobody loses access. The file stays in the media library.", {name: removing.name, label: detail.label})}</p>
    </ConfirmDialog>}
    {picking && <MediaPicker session={session} kind="file" multiple limit={maxFiles - detail.versions.length} reviewExcess title={t("Add versions to “{label}”", {label: detail.label})}
      confirmLabel={t("Add to download")} disabledIDs={new Set(detail.versions.map(file => file.version_id))}
      onSelect={picks => void add(picks)} onClose={() => setPicking(false)}/>}
  </div>;
}
