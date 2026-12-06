import {useEffect, useMemo, useState} from "react";
import {FormActions, Notice, ScreenHeader} from "@rcooler/react-admin";
import {ConsentPreview, ConsentSettingsEditor, validSettings, type ConsentSettingsValue} from "@rcooler/consent-react";
import type {Policy, RegionSelection, PrivacyRestrictions, PrivacySignals} from "@rcooler/consent";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {consentMessages} from "./consent-messages";

type Settings = Omit<ConsentSettingsValue, "enabled"> & {version: number; policy: Policy; default_article_slot: "present" | "missing" | "unknown"};
type Receipt = {region?:RegionSelection;restrictions?:PrivacyRestrictions;privacy_signals?:PrivacySignals;receipt_id:string; policy_version:number; locale:string; received_at:string; choices:{preferences:boolean;analytics:boolean;marketing:boolean}};
// The editor's "Enable consent controls" switch is the consent module: the screen shows only while
// it is on, and saving with the switch off turns the module off (Settings › Modules).
const editable = (setting: Settings): ConsentSettingsValue => ({
  enabled: true, notices: setting.notices, choice_ttl_days: setting.choice_ttl_days,
  receipt_retention_days: setting.receipt_retention_days, services: setting.services,
  ...(setting.regional ? {regional: setting.regional} : {}),
  // Tag manager and advertising options: without them preview and validation
  // would read GTM beside GA4 as invalid, and a save would drop them.
  ...(setting.vendors ? {vendors: setting.vendors} : {}),
});

export function ConsentSettings({onDirty, onBusy, refreshSession}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  refreshSession: () => Promise<void>}) {
  const t = useMessages(consentMessages);
  const {locale} = useDeskLanguage();
  const [saved, setSaved] = useState<Settings>();
  const [draft, setDraft] = useState<ConsentSettingsValue>();
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [error, setError] = useState<unknown>();
  const [success, setSuccess] = useState(false);
  const [history, setHistory] = useState<Policy[]>();
  const [receipts, setReceipts] = useState<Receipt[]>();
  const [historyError, setHistoryError] = useState(false);
  const managed = useMemo(() => saved?.policy.services.filter(service => service.id === "ga4") ?? [], [saved]);
  const dirty = Boolean(saved && draft && JSON.stringify(editable(saved)) !== JSON.stringify(draft));
  const valid = Boolean(draft && validSettings(draft, managed));
  useEffect(() => {
    const controller = new AbortController();
    api<Settings>("/consent/settings", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) {
        setSaved(value); setDraft(editable(value)); setError(undefined); setConflict(false);
      }
    }, problem => {if (!controller.signal.aborted) setError(problem);});
    return () => controller.abort();
  }, [attempt]);
  useEffect(() => {onDirty(dirty);}, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    if (!saved) return;
    const controller = new AbortController();
    api<{policies: Policy[]}>("/consent/policies", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) {setHistory(value.policies); setHistoryError(false);}
    }, () => {if (!controller.signal.aborted) setHistoryError(true);});
    api<{receipts:Receipt[]}>("/consent/receipts", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) setReceipts(value.receipts ?? []);
    }, () => {if (!controller.signal.aborted) setHistoryError(true);});
    return () => controller.abort();
  }, [saved]);
  const save = async () => {
    if (!saved || !draft || !valid || pending || conflict) return;
    setPending(true); onBusy(true); setError(undefined); setSuccess(false);
    try {
      const {enabled, ...settings} = draft;
      const value = await api<Settings>("/consent/settings", "PUT", settings, saved.version);
      setSaved(value); setDraft(editable(value)); setSuccess(true);
      if (!enabled) {
        await api("/site/modules/consent", "PUT", {on: false});
        onDirty(false);
        await refreshSession();
      }
    } catch (problem) {
      if (problem instanceof APIError && problem.status === 409) {setError(undefined); setConflict(true);}
      else setError(problem);
    } finally {setPending(false); onBusy(false);}
  };
  return <main id="main" className="ps-main ps-consent" lang={locale}>
    <ScreenHeader title={t("Consent")}>
      {success && <Notice tone="success">{t("Settings saved.")}</Notice>}
      {conflict && <Notice tone="warning"><p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        <button type="button" className="rc-button" disabled={pending} onClick={() => {setAttempt(value => value + 1); setSuccess(false);}}>{t("Reload settings")}</button></Notice>}
      {error !== undefined && <Notice tone="error">{t(saved ? "Could not save consent settings." : "Could not load consent settings.")} <span lang="en">{errorText(error)}</span>
        {!saved && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>}</Notice>}
    </ScreenHeader>
    {!saved && error === undefined && <p role="status">{t("Loading consent settings…")}</p>}
    {saved && draft && <>
      <Notice tone={saved.default_article_slot === "present" ? "info" : "warning"}>{t(saved.default_article_slot === "present"
        ? "The sample article includes consent controls. Other templates may differ."
        : saved.default_article_slot === "missing" ? "The sample article has no consent slot. Add .Consent to your theme."
        : "Could not check the default article template.")}</Notice>
      <p><a href="/admin/analytics/measurement">{t("Google Analytics remains configured in Analytics → Google Analytics.")}</a></p>
      <form onSubmit={event => {event.preventDefault(); if (dirty) void save();}}>
        <ConsentSettingsEditor value={draft} onChange={value => {setDraft(value); setSuccess(false);}} locale={locale} disabled={pending} managedServices={managed}/>
        <FormActions><button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || !valid || pending || conflict}>{t("Save changes")}</button></FormActions>
      </form>
      <ConsentPreview value={draft} locale={locale} managedServices={managed}/>

      <section><h2>{t("Consent history")}</h2>
        {receipts?.length === 0 && <p>{t("No consent records yet.")}</p>}
        {receipts && receipts.length > 0 && <table className="table"><thead><tr><th>{t("Received")}</th><th>{t("Policy version")}</th><th>{t("Choices")}</th><th>{t("Language")}</th><th>{t("Region")}</th><th>{t("Privacy restrictions")}</th></tr></thead>
          <tbody>{receipts.map(receipt => <tr key={receipt.receipt_id}><td><time dateTime={receipt.received_at}>{new Intl.DateTimeFormat(locale, {dateStyle:"medium",timeStyle:"short"}).format(new Date(receipt.received_at))}</time></td><td>{receipt.policy_version}</td>
            <td>{[receipt.choices.preferences && t("Preferences"),receipt.choices.analytics && t("Analytics"),receipt.choices.marketing && t("Marketing")].filter(Boolean).join(", ") || t("Rejected optional")}</td><td>{receipt.locale}</td><td>{receipt.region?.subdivision ?? receipt.region?.country ?? t("Unknown")}</td><td>{[receipt.privacy_signals?.gpc && t("Global Privacy Control"), receipt.restrictions?.sale && t("Sale"), receipt.restrictions?.sharing && t("Sharing"), receipt.restrictions?.targeted_advertising && t("Targeted advertising"), receipt.restrictions?.sensitive_data && t("Sensitive data")].filter(Boolean).join(", ") || "—"}</td></tr>)}</tbody></table>}
      </section>
      <section><h2>{t("Policy history")}</h2>
        {historyError && <Notice tone="warning">{t("Could not load consent history.")}</Notice>}
        {history?.length === 0 && <p>{t("No policy history yet.")}</p>}
        {history && history.length > 0 && <table className="table"><thead><tr><th>{t("Policy version")}</th><th>{t("Services")}</th></tr></thead>
          <tbody>{history.map(policy => <tr key={policy.epoch + ":" + policy.version}><td>{policy.version}</td><td>{policy.services.map(service => service.name).join(", ") || "—"}</td></tr>)}</tbody></table>}
      </section>
    </>}
  </main>;
}
