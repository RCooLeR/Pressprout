import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import type {MediaVersion, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {GardenSelect, useNewItemGarden} from "../../desk/garden-switcher";
import {deskHref, navigate} from "../../desk/router";
import {ItemGardenProvider} from "../../hooks/use-item-garden";
import {gardensMessages} from "../settings/gardens-messages";
import {downloadTermsMessages, termsWithinLimit} from "../../download-terms";
import {packageLimitKeys, packageLimitMessages, packageLimits, parsePackageLimit} from "../../download-limits";
import type {PackageLimit} from "../../download-limits";
import {deskTimeZone} from "../../desk-time";
import {MediaPicker} from "../media";
import {dayOf, expiryAfterDay, formatBytes} from "./download-format";
import {accessLost, createDownload} from "./downloads-api";
import type {NewDownload} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";

const defaultMaxFiles = 50;

// Add new download: a label, one or more file versions from the media library, optional terms,
// limits and an optional last day. Public access is a separate decision on the edit screen.
export function DownloadNew({session, onDirty, onBusy, close}: {
  session: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(downloadsMessages);
  const maxFiles = session.limits?.max_download_package_files ?? defaultMaxFiles;
  const tt = useMessages(downloadTermsMessages);
  const tl = useMessages(packageLimitMessages);
  const tg = useMessages(gardensMessages);
  const item = useNewItemGarden(session);
  const gardenID = item.garden?.garden_id;
  const {locale} = useDeskLanguage();
  const help = useId();
  const [label, setLabel] = useState("");
  const [files, setFiles] = useState<MediaVersion[]>([]);
  const [terms, setTerms] = useState("");
  const [limits, setLimits] = useState<Partial<Record<PackageLimit, string>>>({});
  const [through, setThrough] = useState("");
  const [picking, setPicking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const termsTooLong = !termsWithinLimit(terms);
  const limitsInvalid = packageLimitKeys.some(key => parsePackageLimit(limits[key] ?? "") === undefined);
  const timeZone = session.site_dates?.time_zone || deskTimeZone();
  const today = dayOf(Date.now(), timeZone);
  const expiryInvalid = through !== "" && (!expiryAfterDay(through, timeZone) || through < today);
  const dirty = label !== "" || files.length > 0 || terms !== "" || Object.values(limits).some(Boolean) || through !== "";
  // A download holds files of its garden or shared ones, so another garden starts without files.
  useEffect(() => { setFiles([]); }, [gardenID]);
  const ready = (item.gardens.length < 2 || !!gardenID) && label.trim() !== "" && files.length > 0 && !termsTooLong && !limitsInvalid && !expiryInvalid;
  useEffect(() => { onDirty(dirty && !busy); }, [dirty, busy, onDirty]);
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !ready) return;
    const input: NewDownload = {label: label.trim(), garden_id: gardenID, version_ids: files.map(file => file.version_id), terms: terms.trim() ? terms : undefined,
      expires_at: through ? expiryAfterDay(through, timeZone) : undefined};
    for (const key of packageLimitKeys) {
      const value = parsePackageLimit(limits[key] ?? "");
      if (value !== undefined && String(value) !== "0") input[key] = value;
    }
    setBusy(true);
    setProblem("");
    try {
      const created = await createDownload(input);
      onDirty(false);
      navigate(deskHref("downloads/" + created.package_id, {created: "1"}), {force: true});
    } catch (error) {
      if (accessLost(error)) { close(t("Your access to downloads changed. Sign in again.")); return; }
      setProblem(errorText(error));
      setBusy(false);
    }
  };

  return <main className="ps-main ps-download-new" id="main">
    <ScreenHeader title={t("Add new download")}>
      {problem && <Notice tone="error"><p>{t("Could not create the download.")} <span lang="en">{problem}</span></p></Notice>}
    </ScreenHeader>
    <form onSubmit={event => void submit(event)}>
      <FormTable>
        <FormTableRow label={t("Title")} description={t("Shown in the desk and the log; readers see the file name.")}>
          {control => <input {...control} type="text" required maxLength={255} value={label} disabled={busy} onChange={event => setLabel(event.target.value)}/>}
        </FormTableRow>
        {item.gardens.length > 1 && <FormTableRow label={tg("Garden")}>
          {() => <GardenSelect item={item} disabled={busy}/>}
        </FormTableRow>}
        <FormTableRow label={t("Files")} group description={t("Each file version becomes a version of this download. Grants name one of them.")}>
          {() => <div className="ps-dl-picked">
            {files.length > 0 && <ul>{files.map(file => <li key={file.version_id}>
              <bdi>{file.name}</bdi> <span className="ps-dl-meta">{file.detected_type} · {formatBytes(file.bytes, locale)}</span>
              <button type="button" className="ps-dl-danger-link" disabled={busy}
                aria-label={t("Remove {name}", {name: file.name})} onClick={() => setFiles(previous => previous.filter(item => item.version_id !== file.version_id))}>
                {t("Remove")}</button>
            </li>)}</ul>}
            <button type="button" className="rc-button" disabled={busy || files.length >= maxFiles || (item.gardens.length > 1 && !gardenID)} onClick={() => setPicking(true)}>
              {files.length ? t("Add more files") : t("Choose files from the media library")}</button>
          </div>}
        </FormTableRow>
        <FormTableRow label={tt("Download terms (optional)")} description={tt("Leave blank to allow downloads without accepting terms.")}
          error={termsTooLong ? tt("Terms must be at most 16 KiB in UTF-8.") : undefined}>
          {control => <textarea {...control} rows={5} value={terms} disabled={busy} onChange={event => setTerms(event.target.value)}/>}
        </FormTableRow>
        {packageLimitKeys.map(key => {
          const invalid = parsePackageLimit(limits[key] ?? "") === undefined;
          return <FormTableRow key={key} label={tl(packageLimits[key])} description={key === "quota" ? <span id={help}>{tl("Each limit is optional. Leave blank or enter 0 for unlimited. The account limit is shared across grants for the same account.")}</span> : undefined}
            error={invalid ? tl("Enter 0 for unlimited, or a positive whole number.") : undefined}>
            {control => <input {...control} type="text" inputMode="numeric" className="ps-dl-short" value={limits[key] ?? ""} disabled={busy}
              onChange={event => setLimits(previous => ({...previous, [key]: event.target.value}))}/>}
          </FormTableRow>;
        })}
        <FormTableRow label={t("Available through ({zone})", {zone: timeZone})} description={t("Optional. The download expires at the end of this day ({zone}).", {zone: timeZone})}
          error={expiryInvalid ? t("Choose today or a later day.") : undefined}>
          {control => <input {...control} type="date" className="ps-dl-short" min={today} max="9999-12-30" value={through} disabled={busy} onChange={event => setThrough(event.target.value)}/>}
        </FormTableRow>
      </FormTable>
      <p className="ps-dl-help">{t("Limits, expiry, terms, a password and more versions can be changed afterwards on the edit screen.")}</p>
      <FormActions>
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || !ready}>{busy ? t("Creating…") : t("Create download")}</button>
        <a className="rc-button" href={deskHref("downloads")}>{t("Cancel")}</a>
      </FormActions>
    </form>
    {picking && <ItemGardenProvider gardenID={gardenID}><MediaPicker session={session} kind="file" multiple limit={maxFiles - files.length} reviewExcess title={t("Files for the download")} confirmLabel={t("Use these files")}
      disabledIDs={new Set(files.map(file => file.version_id))}
      onSelect={picks => {
        setPicking(false);
        setFiles(previous => [...previous, ...picks.map(pick => pick.version).filter(version => !previous.some(file => file.version_id === version.version_id))]);
        setLabel(previous => previous || picks[0]?.version.name || "");
      }} onClose={() => setPicking(false)}/></ItemGardenProvider>}
  </main>;
}
