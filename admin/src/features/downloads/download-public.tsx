import {useEffect, useId, useRef, useState} from "react";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {downloadState, formatDownloadDate, isZero} from "./download-format";
import {setPublicDownload, staleState} from "./downloads-api";
import type {DownloadDetail} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";

export function DownloadPublic({detail, deny, disabled, onBusy, onSaved, onStale}: {
  detail: DownloadDetail; deny: (error: unknown) => boolean; disabled: boolean; onBusy: (busy: boolean) => void;
  onSaved: (detail: DownloadDetail) => void; onStale: (detail: DownloadDetail) => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const field = useId();
  const link = useRef<HTMLInputElement>(null);
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [copied, setCopied] = useState(false);
  const restricted = detail.terms_required || detail.password_protected || !isZero(detail.grant_quota)
    || !isZero(detail.download_limit) || !isZero(detail.account_download_limit);
  const active = !detail.publication_unavailable && downloadState(detail) === "active";
  const current = detail.public_version_id;
  const version = detail.versions.some(file => file.version_id === selected) ? selected
    : current ?? (detail.versions.length === 1 ? detail.versions[0].version_id : "");
  useEffect(() => { onBusy(busy); return () => onBusy(false); }, [busy, onBusy]);

  const save = async (versionID?: string) => {
    if (busy || (versionID && disabled)) return;
    setBusy(true);
    setProblem("");
    try {
      onSaved(await setPublicDownload(detail.package_id, detail.revision, versionID));
      setSelected("");
      setCopied(false);
    } catch (error) {
      const fresh = staleState<DownloadDetail>(error);
      if (fresh) { setSelected(""); onStale(fresh); }
      else if (!deny(error)) setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const copy = async () => {
    if (!detail.public_url) return;
    try {
      await navigator.clipboard.writeText(detail.public_url);
      setCopied(true);
    } catch {
      link.current?.select();
      setCopied(false);
    }
  };

  return <div className="ps-dl-box">
    {problem && <p role="alert" className="ps-dl-error">{problem}</p>}
    {detail.publication_unavailable && <p role="alert" className="ps-dl-error">{t("The linked article changed or is no longer public. Create a new download for the current public revision and replace the old links and grants.")}</p>}
    <p className="ps-dl-help">{t("Anyone can download the published version. Adding a password, terms or quotas disables the public link.")}</p>
    {active && !restricted && <div className="ps-dl-field">
      <label htmlFor={field}>{t("Version")}</label>
      <select id={field} value={version} disabled={busy} onChange={event => setSelected(event.target.value)}>
        {!current && detail.versions.length > 1 && <option value="">—</option>}
        {detail.versions.map(file => <option key={file.version_id} value={file.version_id}>
          {file.version_id === current ? t("Public") + " · " : ""}{file.name} · {formatDownloadDate(file.uploaded_at, locale)} · {file.sha256.slice(0, 12)}
        </option>)}
      </select>
    </div>}
    {active && detail.public_url && <div className="ps-dl-field">
      <div className="ps-dl-copy">
        <input ref={link} type="text" readOnly aria-label={t("Public URL")} value={detail.public_url} onFocus={event => event.currentTarget.select()}/>
        <button type="button" className="rc-button" onClick={() => void copy()}>{t("Copy")}</button>
      </div>
      {copied && <p role="status" className="ps-dl-help">{t("Copied")}</p>}
    </div>}
    <div className="ps-dl-box-actions">
      {active && !restricted && <button type="button" className="rc-button rc-button-primary"
        disabled={disabled || busy || !version || version === current} onClick={() => void save(version)}>{t("Publish")}</button>}
      {current && <button type="button" className="ps-dl-danger-link" disabled={busy} onClick={() => void save()}>{t("Unpublish")}</button>}
      {!current && <span className="ps-dl-help">{t("Off")}</span>}
    </div>
  </div>;
}
