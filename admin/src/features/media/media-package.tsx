// A download package for one immutable version: label, optional terms and limits. Grants are
// issued separately on the Downloads screen.
import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "../../api";
import type {MediaVersion} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {downloadTermsMessages, termsWithinLimit} from "../../download-terms";
import {packageLimitKeys, packageLimitMessages, packageLimits, parsePackageLimit} from "../../download-limits";
import type {PackageLimit} from "../../download-limits";
import {mediaMessages} from "./media-messages";
import {defineMessages} from "../../desk-language-packs";

const packageMessages = defineMessages("features/media/media-package", [

], [downloadTermsMessages, packageLimitMessages]);

export function MediaPackageForm({version, onDirty}: {version: Pick<MediaVersion, "version_id" | "name">; onDirty: (dirty: boolean) => void}) {
  const t = useMessages(mediaMessages);
  const tp = useMessages(packageMessages);
  const {locale} = useDeskLanguage();
  const [label, setLabel] = useState(version.name);
  const [terms, setTerms] = useState("");
  const [limits, setLimits] = useState<Partial<Record<PackageLimit, string>>>({});
  const [packageID, setPackageID] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const termsTooLong = !termsWithinLimit(terms);
  const limitsInvalid = packageLimitKeys.some(key => parsePackageLimit(limits[key] ?? "") === undefined);
  const dirty = !packageID && (label !== version.name || terms !== "" || Object.values(limits).some(Boolean));
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  async function create(event: FormEvent) {
    event.preventDefault();
    if (busy || termsTooLong || limitsInvalid || !label.trim()) return;
    const configured = Object.fromEntries(packageLimitKeys.map(key => [key, parsePackageLimit(limits[key] ?? "") || undefined]));
    setBusy(true); setProblem("");
    try {
      const receipt = await api<{package_id: string}>("/media/packages", "POST",
        {version_id: version.version_id, label, terms: terms.trim() ? terms : undefined, ...configured});
      setPackageID(receipt.package_id);
      setTerms("");
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  }

  return <section className="ps-media-package" lang={locale} aria-labelledby="media-package-title">
    <h3 id="media-package-title">{t("Download package")}</h3>
    <p>{t("Selected version of {name}. Grant issuance is a separate operator action.", {name: version.name})}</p>
    {problem && <p role="alert" lang="en">{problem}</p>}
    {packageID ? <p role="status">{t("Package ID")} <code>{packageID}</code></p> : <form onSubmit={event => void create(event)}>
      <label>{t("Package label")}<input required maxLength={255} value={label} disabled={busy} onChange={event => setLabel(event.target.value)}/></label>
      <label>{tp("Download terms (optional)")}<textarea rows={5} value={terms} disabled={busy} onChange={event => setTerms(event.target.value)}/></label>
      <p className="ps-muted">{tp("Leave blank to allow downloads without accepting terms.")}</p>
      {termsTooLong && <p role="alert">{tp("Terms must be at most 16 KiB in UTF-8.")}</p>}
      <p id="package-limits-help" className="ps-muted">{tp("Each limit is optional. Leave blank or enter 0 for unlimited. The account limit is shared across grants for the same account.")}</p>
      <div className="ps-form-row">{packageLimitKeys.map(key => {
        const invalid = parsePackageLimit(limits[key] ?? "") === undefined;
        return <label key={key}>{tp(packageLimits[key])}
          <input type="text" inputMode="numeric" value={limits[key] ?? ""} disabled={busy} aria-invalid={invalid}
            aria-describedby={invalid ? "package-limits-help package-limits-error" : "package-limits-help"}
            onChange={event => setLimits(previous => ({...previous, [key]: event.target.value}))}/>
        </label>;
      })}</div>
      {limitsInvalid && <p id="package-limits-error" role="alert">{tp("Enter a whole number from 0 to 9223372036854775807.")}</p>}
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || !label.trim() || termsTooLong || limitsInvalid}>{t("Create package")}</button>
    </form>}
  </section>;
}
