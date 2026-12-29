import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskTimeZone} from "../../desk-time";
import {packageLimitKeys, packageLimitMessages, packageLimits, parsePackageLimit} from "../../download-limits";
import type {PackageLimit} from "../../download-limits";
import {ConfirmDialog} from "../content/ui/confirm-dialog";
import {expiryFromInput, expiryInputValue, formatCount, impactLines, impactNeedsConfirmation, isZero} from "./download-format";
import type {ImpactLine} from "./download-format";
import {previewLimits, problemCode, saveLimits, staleState} from "./downloads-api";
import type {DownloadDetail, LimitsImpact, LimitsInput} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {FactList} from "./ui/fact-list";

interface Draft {revision: DownloadDetail["revision"]; values: Record<PackageLimit, string>; noExpiry: boolean; expiry: string}
const fromDetail = (detail: DownloadDetail, timeZone: string): Draft => ({
  revision: detail.revision,
  values: {quota: String(detail.grant_quota), download_limit: String(detail.download_limit ?? 0), account_download_limit: String(detail.account_download_limit ?? 0)},
  noExpiry: !detail.expires_at, expiry: expiryInputValue(detail.expires_at, timeZone),
});
const sameDraft = (left: Draft, right: Draft) => left.noExpiry === right.noExpiry && left.expiry === right.expiry
  && packageLimitKeys.every(key => left.values[key] === right.values[key]);

// The Limits box: grant quota, downloads per grant and per account, and the expiry, saved at the
// revision the screen showed. A change that would stop or shorten grants already issued, bring an
// account to its limit or fill the quota is previewed first and confirmed.
export function DownloadLimitsBox({detail, timeZone = deskTimeZone(), deny, onSaved, onStale, onDirty, onBusy}: {
  detail: DownloadDetail; timeZone?: string; deny: (error: unknown) => boolean;
  onSaved: (detail: DownloadDetail, text: string) => void; onStale: (detail: DownloadDetail) => void;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(downloadsMessages);
  const tl = useMessages(packageLimitMessages);
  const {locale} = useDeskLanguage();
  const field = useId();
  const stored = fromDetail(detail, timeZone);
  const [edits, setEdits] = useState<Draft>();
  const draft = edits ?? stored;
  const edit = (next: Draft) => setEdits(sameDraft(next, stored) ? undefined : next);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [pending, setPending] = useState<{input: LimitsInput; impact: LimitsImpact}>();
  const accountFixed = isZero(detail.account_download_limit);
  const closed = detail.revoked;

  // Preserve the revision of the first edit when a sibling panel refreshes the package.
  const changed = !sameDraft(draft, stored);
  useEffect(() => { if (!changed) setEdits(undefined); }, [changed]);
  useEffect(() => { onDirty(changed && !closed); }, [changed, closed, onDirty]);
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  useEffect(() => () => { onDirty(false); onBusy(false); }, [onDirty, onBusy]);

  const parsed = {} as Record<PackageLimit, ReturnType<typeof parsePackageLimit>>;
  const errors = {} as Record<PackageLimit, string | undefined>;
  for (const key of packageLimitKeys) {
    parsed[key] = parsePackageLimit(draft.values[key].trim());
    errors[key] = parsed[key] === undefined ? tl("Enter 0 for unlimited, or a positive whole number.") : undefined;
  }
  if (!accountFixed && parsed.account_download_limit !== undefined && isZero(parsed.account_download_limit)) {
    errors.account_download_limit = t("Enter a positive whole number (1 or more).");
  }
  const instant = draft.noExpiry ? undefined : expiryFromInput(draft.expiry, detail.expires_at, timeZone);
  const expiryError = draft.noExpiry ? undefined
    : !instant ? t("Enter a valid date and time ({zone}).", {zone: timeZone})
      : Date.parse(instant) <= Date.now() ? t("Choose a time in the future.") : undefined;
  const invalid = packageLimitKeys.some(key => errors[key]) || !!expiryError;

  const lineText = (line: ImpactLine) => line.kind === "stopped" ? t("Active grants that stop because they reached the new download limit: {count}.", {count: formatCount(line.count, locale)})
    : line.kind === "shortened" ? t("Active grants that now expire earlier: {count}.", {count: formatCount(line.count, locale)})
      : line.kind === "accounts" ? t("Accounts that reach their download limit: {count}.", {count: formatCount(line.count, locale)})
        : t("The grant quota is reached, so no new grants can be issued.");
  const body = (): LimitsInput => ({quota: parsed.quota!, download_limit: parsed.download_limit!,
    account_download_limit: parsed.account_download_limit!, expires_at: draft.noExpiry ? null : instant!});

  const fail = (error: unknown) => {
    if (deny(error)) return;
    const code = problemCode(error);
    setProblem(code === "download-account-mode" ? t("The account limit cannot change between unlimited and a number. The account requirement is fixed when the download is created.")
      : code === "download-closed" ? t("This download is revoked and keeps its limits.")
        : code === "invalid" ? t("The expiry must be in the future.") : errorText(error));
  };
  const save = async (limits: LimitsInput) => {
    if (limits.expires_at && Date.parse(limits.expires_at) <= Date.now()) {
      setPending(undefined);
      setProblem(t("Choose a time in the future."));
      return;
    }
    setBusy(true);
    setProblem("");
    try {
      const result = await saveLimits(detail.package_id, draft.revision, limits);
      setPending(undefined);
      setEdits(undefined);
      onSaved(result.package, [t("Limits saved."), ...impactLines(result.impact).map(lineText)].join(" "));
    } catch (error) {
      setPending(undefined);
      const current = staleState<DownloadDetail>(error);
      if (current) { setEdits(undefined); onStale(current); }
      else fail(error);
    } finally {
      setBusy(false);
    }
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || invalid || !changed) return;
    const limits = body();
    setBusy(true);
    setProblem("");
    try {
      const impact = await previewLimits(detail.package_id, limits);
      if (impactNeedsConfirmation(impact)) { setPending({input: limits, impact}); setBusy(false); return; }
    } catch (error) {
      fail(error);
      setBusy(false);
      return;
    }
    setBusy(false);
    await save(limits);
  };

  if (closed) return <div className="ps-dl-box">
    <FactList facts={[
      {key: "quota", term: tl(packageLimits.quota), value: isZero(detail.grant_quota)
        ? t("Unlimited, {issued} issued", {issued: formatCount(detail.grants_issued, locale)})
        : t("{issued} of {quota} issued", {issued: formatCount(detail.grants_issued, locale), quota: formatCount(detail.grant_quota, locale)})},
      {key: "grant", term: t("Per grant"), value: isZero(detail.download_limit) ? t("Unlimited") : t("{count} downloads", {count: formatCount(detail.download_limit ?? 0, locale)})},
      {key: "account", term: t("Per account"), value: isZero(detail.account_download_limit) ? t("Unlimited") : t("{count} downloads", {count: formatCount(detail.account_download_limit ?? 0, locale)})},
    ]}/>
    <p className="ps-dl-help">{t("A revoked download keeps its limits.")}</p>
  </div>;

  return <form className="ps-dl-box" onSubmit={event => void submit(event)} noValidate>
    {problem && <Notice tone="error" inline><p>{t("Could not save the limits.")} <span lang="en">{problem}</span></p></Notice>}
    {packageLimitKeys.map(key => {
      const readOnly = key === "account_download_limit" && accountFixed;
      return <div key={key} className="ps-dl-field">
        <label htmlFor={`${field}-${key}`}>{tl(packageLimits[key])}</label>
        <input id={`${field}-${key}`} type="text" inputMode="numeric" value={draft.values[key]} disabled={busy} readOnly={readOnly}
          aria-invalid={!!errors[key]} aria-describedby={`${field}-${key}-help`}
          onChange={event => edit({...draft, values: {...draft.values, [key]: event.target.value}})}/>
        <p id={`${field}-${key}-help`} className={errors[key] ? "ps-dl-error" : "ps-dl-help"}>
          {errors[key] ?? (readOnly ? t("The account requirement is fixed when the download is created, so this stays unlimited.")
            : key === "account_download_limit" ? t("At least 1. Shared across the grants of the same account.")
              : key === "quota" ? t("0 means unlimited. {issued} grants are issued so far.", {issued: formatCount(detail.grants_issued, locale)})
                : t("0 means unlimited."))}
        </p>
      </div>;
    })}
    <div className="ps-dl-field">
      <label htmlFor={`${field}-expiry`}>{t("Expiry ({zone})", {zone: timeZone})}</label>
      <label className="ps-dl-check"><input type="checkbox" checked={draft.noExpiry} disabled={busy}
        onChange={event => edit({...draft, noExpiry: event.target.checked})}/> {t("No expiry")}</label>
      <input id={`${field}-expiry`} type="datetime-local" step={1} min="1000-01-01T00:00" max="9999-12-31T23:59:59" value={draft.expiry} disabled={busy || draft.noExpiry}
        aria-invalid={!!expiryError} aria-describedby={`${field}-expiry-help`}
        onChange={event => edit({...draft, expiry: event.target.value})}/>
      <p id={`${field}-expiry-help`} className={expiryError ? "ps-dl-error" : "ps-dl-help"}>
        {expiryError ?? t("The download stops at this moment ({zone}).", {zone: timeZone})}</p>
    </div>
    <div className="ps-dl-box-actions">
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || invalid || !changed}>{busy && !pending ? t("Saving…") : t("Save limits")}</button>
      {changed && <button type="button" className="rc-button" disabled={busy} onClick={() => { setEdits(undefined); setProblem(""); }}>{t("Reset")}</button>}
    </div>
    {pending && <ConfirmDialog title={t("Save these limits?")} confirmLabel={t("Save limits")} cancelLabel={t("Cancel")} busy={busy} busyLabel={t("Saving…")}
      tone="danger" onConfirm={() => void save(pending.input)} onCancel={() => setPending(undefined)}>
      <p>{t("These limits change grants that are already issued.")}</p>
      <ul>{impactLines(pending.impact).map(line => <li key={line.kind}>{lineText(line)}</li>)}</ul>
    </ConfirmDialog>}
  </form>;
}
