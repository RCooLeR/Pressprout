import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "./api";
import type {MediaVersion, Session} from "./api";
import {MediaExpiryReport, MediaRightsEditor} from "./media-rights";
import type {RightsSelection} from "./media-rights";
import {MediaDescriptionEditor} from "./media-description";
import {ReferenceUsage} from "./reference-usage";
import {MediaPreview} from "./media-preview";
import {EditorialTools} from "./editorial-tools";
import {useDeskLanguage, useMessages} from "./desk-language";
import {downloadTermsMessages, termsWithinLimit} from "./download-terms";
import {packageLimitKeys, packageLimitMessages, packageLimits, parsePackageLimit} from "./download-limits";
import type {PackageLimit} from "./download-limits";

const packageMessages = {
  ...downloadTermsMessages,
  ...packageLimitMessages,
  "Prepare download package": "Підготувати пакет завантаження",
  "Download package": "Пакет завантаження",
  "Selected version of {name}. Grant issuance is a separate operator action.": "Вибрана версія файлу {name}. Оператор надає доступ окремо.",
  "Package ID": "Ідентифікатор пакета",
  "Package label": "Назва пакета",
  "Create package": "Створити пакет",
  "Close package": "Закрити пакет",
} as const;

interface MediaPage {items: MediaVersion[]; next?: string;}
const uploadLimit = 128 * 1024 * 1024;
const renditionImageTypes = new Set(["image/jpeg", "image/png", "image/gif", "image/webp"]);
const renditionKinds = ["featured", "inline"] as const;
type RenditionKind = typeof renditionKinds[number];
type MediaPanel = "rights" | "usage" | "package";

async function uploadMedia(file: File, logicalFile: string): Promise<MediaVersion> {
  const path = logicalFile ? `/api/v1/media/files/${logicalFile}/versions` : "/api/v1/media/files";
  const response = await fetch(`${path}?name=${encodeURIComponent(file.name)}`, {
    method: "POST", headers: {"Content-Type": "application/octet-stream", Accept: "application/json"},
    credentials: "same-origin", body: file,
  });
  const payload = await response.json().catch(() => null);
  if (!response.ok) throw new APIError(response.status, payload?.title ?? `Upload failed (${response.status}).`);
  if (!payload) throw new Error("The server returned an invalid upload receipt.");
  return payload;
}

export function Media({onOpen, session, onDirty}: {onOpen: (id: string) => void; session?:Session; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(packageMessages);
  const {locale} = useDeskLanguage();
  const [page, setPage] = useState<MediaPage>({items: []});
  const [logicalFile, setLogicalFile] = useState<MediaVersion>();
  const [source, setSource] = useState<File>();
  const [packageVersion, setPackageVersion] = useState<MediaVersion>();
  const [packageLabel, setPackageLabel] = useState("");
  const [packageTerms, setPackageTerms] = useState("");
  const [limits, setLimits] = useState<Partial<Record<PackageLimit,string>>>({});
  const [packageID, setPackageID] = useState("");
  const [rights, setRights] = useState<RightsSelection>();
  const [usage, setUsage] = useState<Pick<MediaVersion, "version_id" | "name">>();
  const [preview, setPreview] = useState<MediaVersion>();
  const [descriptionVersion, setDescriptionVersion] = useState("");
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const pageRequest = useRef(0);
  const panelTriggers = useRef<Partial<Record<MediaPanel, HTMLElement>>>({});
  function focusPanel(panel: MediaPanel) {
    if (document.activeElement instanceof HTMLElement) panelTriggers.current[panel] = document.activeElement;
    requestAnimationFrame(() => document.getElementById("media-panel-" + panel)?.focus());
  }
  function closePanel(panel: MediaPanel) {
    if (panel === "package" && !mayLeavePackage()) return;
    if (panel === "package") setPackageVersion(undefined);
    if (panel === "usage") setUsage(undefined);
    if (panel === "rights") setRights(undefined);
    panelTriggers.current[panel]?.focus();
  }
  const base = logicalFile ? `/media/files/${logicalFile.file_id}/versions` : "/media/files";
  const packageDirty = !!packageVersion && !packageID && (packageLabel !== packageVersion.name || packageTerms !== "" || Object.values(limits).some(Boolean));
  const packageTermsTooLong = !termsWithinLimit(packageTerms);
  const limitsInvalid = packageLimitKeys.some(key => parsePackageLimit(limits[key] ?? "") === undefined);
  const mayLeavePackage = () => !packageDirty || window.confirm(t("Leave without saving your changes?"));

  useEffect(() => {onDirty(packageDirty);return () => onDirty(false);}, [packageDirty,onDirty]);

  async function readPage(path: string, before?: string) {
    const request = ++pageRequest.current;
    setLoading(true); setProblem("");
    try {
      const result = await api<MediaPage>(path + (before ? `?before=${encodeURIComponent(before)}` : ""));
      if (request === pageRequest.current) {
        setPage(previous => before ? {items: [...previous.items, ...result.items], next: result.next} : result);
      }
    } catch (error) {
      if (request === pageRequest.current) setProblem(errorText(error));
    } finally {
      if (request === pageRequest.current) setLoading(false);
    }
  }

  useEffect(() => {
    setPreview(undefined);
    setDescriptionVersion("");
    setPage({items: []});
    void readPage(base);
    return () => {pageRequest.current++;};
  }, [base]);

  const files = new Map<string, MediaVersion>();
  for (const version of page.items) {
    if (!files.has(version.file_id)) files.set(version.file_id, version);
  }

  async function upload(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!source) return;
    if (source.size > uploadLimit) {setProblem("The private file exceeds the 128 MiB upload limit."); return;}
    const form = event.currentTarget;
    const payload = source;
    setBusy(true); setProblem(""); setMessage("");
    try {
      await uploadMedia(payload, logicalFile?.file_id ?? "");
      setMessage(logicalFile ? "Replacement version uploaded." : "Private file uploaded.");
      setSource(undefined); form.reset();
      await readPage(base);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  async function registerPackage(event: FormEvent) {
    event.preventDefault();
    if (!packageVersion || packageTermsTooLong || limitsInvalid || busy || !packageLabel.trim()) return;
    const configured = Object.fromEntries(packageLimitKeys.map(key => [key, parsePackageLimit(limits[key] ?? "") || undefined]));
    setBusy(true); setProblem(""); setPackageID("");
    try {
      const receipt = await api<{package_id: string}>("/media/packages", "POST",
        {version_id: packageVersion.version_id, label: packageLabel, terms: packageTerms.trim() ? packageTerms : undefined, ...configured});
      setPackageID(receipt.package_id);
      setPackageTerms("");
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  async function changeEditorial(version: MediaVersion) {
    setBusy(true); setProblem(""); setMessage("");
    try {
      const receipt = await api<{editorial: boolean}>(`/media/versions/${version.version_id}/editorial`, "PUT", {editorial: !version.editorial});
      setPage(current => ({...current, items: current.items.map(item => item.version_id === version.version_id
        ? {...item, editorial: receipt.editorial} : item)}));
      setMessage(receipt.editorial ? "Version shared with editors." : "Version retracted from editors.");
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  async function changeRendition(version: MediaVersion, kind: RenditionKind) {
    const status = `${kind}_rendition` as const;
    setBusy(true); setProblem(""); setMessage("");
    try {
      const receipt = await api<Pick<MediaVersion, "featured_rendition" | "inline_rendition">>(
        `/media/versions/${version.version_id}/${kind}-rendition`, "PUT", {enabled: !version[status]});
      setPage(current => ({...current, items: current.items.map(item => item.version_id === version.version_id
        ? {...item, ...receipt} : item)}));
      setMessage(`Public ${kind} image ${receipt[status] ? "prepared" : "revoked"}.`);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  return <main className="ps-main ps-media-desk" id="main">
    <h1>Media</h1>
    {problem && <p className="ps-notice" role="alert">{problem}</p>}
    {message && <p className="ps-notice ps-success" role="status">{message}</p>}
    {session?.can_operate && session.ai_image_generation && <EditorialTools>{({ImageGenerations}) => <ImageGenerations session={session} onCompleted={()=> {
      if (logicalFile) setLogicalFile(undefined);else void readPage(base);
    }}/>}</EditorialTools>}
    <section className="ps-panel" aria-label="Private file upload">
      <h2>{logicalFile ? `Versions of ${logicalFile.name}` : "Private files"}</h2>
      {logicalFile && <button type="button" disabled={busy} onClick={() => {
        if (!mayLeavePackage()) return;
        setLogicalFile(undefined); setSource(undefined); setPackageVersion(undefined); setPackageID(""); setPackageTerms(""); setLimits({}); setMessage("");
      }}>All private files</button>}
      <form className="ps-lookup-form" onSubmit={event => void upload(event)}>
        <label>{logicalFile ? "Replacement file" : "New file"}<input key={base} type="file" required disabled={busy}
          onChange={event => setSource(event.target.files?.[0])} /></label>
        <button className="ps-primary" type="submit" disabled={busy || !source}>{logicalFile ? "Upload new version" : "Upload private file"}</button>
      </form>
    </section>
    <div className="ps-media-workspace">
      <section className="ps-panel ps-media-records" aria-label={logicalFile ? "Version history" : "Media library"}>
        {loading && <p role="status">Loading private files…</p>}
        {!loading && !problem && page.items.length === 0 && <p>No private files found.</p>}
        <ul className="ps-record-list">{(logicalFile ? page.items : [...files.values()]).map(item => <li key={item.version_id}>
          <strong>{item.name}</strong>
          <span> · {item.bytes.toLocaleString()} bytes · {item.detected_type}</span>
          <p className="ps-muted"><span>{item.editorial ? "Shared with editors" : "Operator only"}</span> · Version <code>{item.version_id}</code></p>
          {item.featured_rendition && <p className="ps-muted">Public featured image prepared</p>}
          {item.inline_rendition && <p className="ps-muted">Public inline image prepared</p>}
          {item.created_at && <p className="ps-muted">{new Date(item.created_at).toLocaleString()}</p>}
          <div className="ps-actions">
            {session?.can_operate && renditionImageTypes.has(item.detected_type) && <button type="button"
              aria-label={`${descriptionVersion === item.version_id ? "Hide description" : "Edit description"} for ${item.name}, version ${item.version_id}`}
              aria-expanded={descriptionVersion === item.version_id}
              aria-controls={`media-description-${item.version_id}`}
              onClick={() => setDescriptionVersion(previous => previous === item.version_id ? "" : item.version_id)}>
              {descriptionVersion === item.version_id ? "Hide description" : "Edit description"}
            </button>}
            {renditionImageTypes.has(item.detected_type) && <button type="button"
              aria-label={`${preview?.version_id === item.version_id ? "Hide preview" : "Preview image"} ${item.name}, version ${item.version_id}`}
              aria-expanded={preview?.version_id === item.version_id}
              aria-controls={`media-preview-${item.version_id}`}
              onClick={() => setPreview(previous => previous?.version_id === item.version_id ? undefined : item)}>
              {preview?.version_id === item.version_id ? "Hide preview" : "Preview image"}
            </button>}
            {!logicalFile && <button type="button" disabled={busy} onClick={() => {
              if (!mayLeavePackage()) return;
              setLogicalFile(item); setSource(undefined); setPackageVersion(undefined); setPackageID(""); setPackageTerms(""); setLimits({});
            }}>Versions and replacement</button>}
            <button type="button" disabled={busy} aria-expanded={packageVersion?.version_id === item.version_id} onClick={() => {
              if (!mayLeavePackage()) return;
              setPackageVersion(item); setPackageLabel(item.name); setPackageID(""); setPackageTerms(""); setLimits({});
              focusPanel("package");
            }} lang={locale}>{t("Prepare download package")}</button>
            <button type="button" disabled={busy} aria-expanded={rights?.version_id === item.version_id}
              onClick={() => {setRights({...item, territory:"GLOBAL"}); focusPanel("rights");}}>Media rights</button>
            <button type="button" disabled={busy} aria-expanded={usage?.version_id === item.version_id}
              onClick={() => {setUsage(item); focusPanel("usage");}}>View usage</button>
            <button type="button" disabled={busy || loading} onClick={() => void changeEditorial(item)}>
              {item.editorial ? "Retract from editors" : "Share with editors"}
            </button>
            {renditionKinds.map(kind => {
              const approved = item[`${kind}_rendition`];
              return (approved || renditionImageTypes.has(item.detected_type)) &&
                <button key={kind} type="button" disabled={busy || loading} onClick={() => void changeRendition(item, kind)}>
                  {`${approved ? "Revoke" : "Prepare"} public ${kind} image`}
                </button>;
            })}
          </div>
          {descriptionVersion === item.version_id && <div id={`media-description-${item.version_id}`}>
            <MediaDescriptionEditor key={item.version_id} versionID={item.version_id}/>
          </div>}
          {preview?.version_id === item.version_id && <MediaPreview key={item.version_id} version={item}/>}
        </li>)}</ul>
        {page.next && <button type="button" disabled={busy || loading} onClick={() => void readPage(base, page.next)}>Older entries</button>}
      </section>
      {(usage || rights || packageVersion) && <div className="ps-media-inspector">
        {usage && <section className="ps-panel" id="media-panel-usage" tabIndex={-1} aria-label="Media reference usage">
          <h2>{usage.name}</h2>
          <button type="button" onClick={() => closePanel("usage")}>Close usage</button>
          <ReferenceUsage key={usage.version_id} initiallyOpen endpoint={`/media/versions/${usage.version_id}/usage`} onOpen={onOpen}
            change={{kind:"media", id:usage.version_id}}/>
        </section>}
        {rights && <MediaRightsEditor key={rights.version_id+":"+rights.territory}
          selection={rights} close={()=>closePanel("rights")} select={setRights}/>}
        {packageVersion && <section className="ps-panel" id="media-panel-package" tabIndex={-1} lang={locale} aria-labelledby="media-package-title">
          <div className="ps-section-heading"><h2 id="media-package-title">{t("Download package")}</h2>
            <button type="button" className="ps-quiet" disabled={busy} onClick={()=>closePanel("package")}>{t("Close package")}</button>
          </div>
          <p>{t("Selected version of {name}. Grant issuance is a separate operator action.", {name:packageVersion.name})}</p>
          {packageID ? <p role="status">{t("Package ID")} <code>{packageID}</code></p> : <form onSubmit={event => void registerPackage(event)}>
            <label>{t("Package label")}<input required maxLength={255} value={packageLabel} disabled={busy}
              onChange={event => setPackageLabel(event.target.value)} /></label>
            <label>{t("Download terms (optional)")}<textarea rows={6} value={packageTerms} disabled={busy}
              onChange={event => setPackageTerms(event.target.value)}/></label>
            <p className="ps-muted">{t("Leave blank to allow downloads without accepting terms.")}</p>
            {packageTermsTooLong && <p role="alert">{t("Terms must be at most 16 KiB in UTF-8.")}</p>}
            <p id="package-limits-help" className="ps-muted">{t("Each limit is optional. Leave blank or enter 0 for unlimited. The account limit is shared across grants for the same account.")}</p>
            <div className="ps-form-row">{packageLimitKeys.map(key => {
              const invalid = parsePackageLimit(limits[key] ?? "") === undefined;
              return <label key={key}>{t(packageLimits[key])}
                <input type="text" inputMode="numeric" value={limits[key] ?? ""} disabled={busy}
                  aria-invalid={invalid} aria-describedby={invalid ? "package-limits-help package-limits-error" : "package-limits-help"}
                  onChange={event => setLimits(previous => ({...previous, [key]:event.target.value}))}/>
              </label>;
            })}</div>
            {limitsInvalid && <p id="package-limits-error" role="alert">{t("Enter a whole number from 0 to 9223372036854775807.")}</p>}
            <button type="submit" disabled={busy || !packageLabel.trim() || packageTermsTooLong || limitsInvalid}>{t("Create package")}</button>
          </form>}
        </section>}
      </div>}
    </div>
    <MediaExpiryReport open={item=>{setRights(item);focusPanel("rights");}} usage={item=>{setUsage(item);focusPanel("usage");}}/>
  </main>;
}
