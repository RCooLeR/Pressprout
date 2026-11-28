import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {MediaPicker} from "../media";
import type {MediaPick} from "../media";
import {downloadState, formatBytes, formatCount, formatUTC} from "./download-format";
import {addDownloadVersion} from "./downloads-api";
import type {DownloadDetail} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";

const maxFiles = 50;

// Versions and files: every immutable file version the download binds, newest upload first, with
// its own grants and completed downloads. New versions come from the media library; bound ones
// stay, because grants name one version and keep it.
export function DownloadVersions({detail, session, deny, onBusy, onChanged}: {
  detail: DownloadDetail; session: Session; deny: (error: unknown) => boolean;
  onBusy: (busy: boolean) => void; onChanged: (detail: DownloadDetail, added: number) => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const [picking, setPicking] = useState(false);
  const [adding, setAdding] = useState(false);
  const [problem, setProblem] = useState("");
  const closed = downloadState(detail) !== "active";
  const full = detail.versions.length >= maxFiles;
  useEffect(() => { onBusy(adding); }, [adding, onBusy]);

  const add = async (picks: MediaPick[]) => {
    setPicking(false);
    const chosen = picks.map(pick => pick.version.version_id).filter(id => !detail.versions.some(file => file.version_id === id));
    if (!chosen.length) return;
    setAdding(true);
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
    {problem && <Notice tone="error" inline><p>{t("Could not add the version.")} <span lang="en">{problem}</span></p></Notice>}
    <div className="ps-dl-scroll" role="region" aria-label={t("Bound file versions")} tabIndex={0}>
      <table className="ps-dl-grid">
        <thead><tr>
          <th scope="col">{t("File")}</th>
          <th scope="col" className="ps-dl-number">{t("Size")}</th>
          <th scope="col">{t("Uploaded (UTC)")}</th>
          <th scope="col" className="ps-dl-number">{t("Grants")}</th>
          <th scope="col" className="ps-dl-number">{t("Downloads")}</th>
        </tr></thead>
        <tbody>{detail.versions.map((file, index) => <tr key={file.version_id}>
          <th scope="row">
            <a href={deskHref("media", {item: file.file_id, version: file.version_id, tab: "versions"})}><bdi>{file.name}</bdi></a>
            {index === 0 && detail.versions.length > 1 && <> <Badge>{t("Newest")}</Badge></>}
            <div className="ps-dl-meta">{file.detected_type} · <code title={file.sha256}>SHA-256 {file.sha256.slice(0, 12)}…</code></div>
          </th>
          <td className="ps-dl-number">{formatBytes(file.bytes, locale)}</td>
          <td><time dateTime={file.uploaded_at}>{formatUTC(file.uploaded_at, locale)}</time></td>
          <td className="ps-dl-number">{formatCount(file.grants_issued, locale)}</td>
          <td className="ps-dl-number">{formatCount(file.transfers, locale)}</td>
        </tr>)}</tbody>
      </table>
    </div>
    <div className="ps-dl-box-actions">
      <button type="button" className="rc-button" disabled={closed || full || adding} onClick={() => setPicking(true)}>
        {adding ? t("Adding…") : t("Add version from the media library")}
      </button>
    </div>
    <p className="ps-dl-help">{closed ? t("This download is revoked or expired and takes no new versions.")
      : full ? t("A download holds at most 50 file versions.")
        : t("Each grant names one version. Added versions stay bound, and existing grants keep theirs.")}</p>
    {picking && <MediaPicker session={session} kind="file" multiple title={t("Add versions to “{label}”", {label: detail.label})}
      confirmLabel={t("Add to download")} disabledIDs={new Set(detail.versions.map(file => file.version_id))}
      onSelect={picks => void add(picks.slice(0, maxFiles - detail.versions.length))} onClose={() => setPicking(false)}/>}
  </div>;
}
