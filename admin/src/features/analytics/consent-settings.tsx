import {useEffect, useMemo, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {ConsentPreview, ConsentSettingsEditor, validSettings, type ConsentSettingsValue} from "@rcooler/consent-react";
import type {Policy, RegionSelection, PrivacyRestrictions, PrivacySignals} from "@rcooler/consent";
import {api, APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {consentMessages} from "./consent-messages";

type Settings = Omit<ConsentSettingsValue, "enabled"> & {version: number; policy: Policy; default_article_slot: "present" | "missing" | "unknown"};
type MeasurementSetting = {enabled: boolean; measurement_id: string; version: number; default_article_slot: "present" | "missing" | "unknown"};
type Receipt = {region?: RegionSelection; restrictions?: PrivacyRestrictions; privacy_signals?: PrivacySignals; receipt_id: string; policy_version: number; locale: string; received_at: string; choices: {preferences: boolean; analytics: boolean; marketing: boolean}};
type TabID = "setup" | "preview" | "log";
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
  const labels = useAdminPatternLabels();
  const [tab, setTab] = useState<TabID>("setup");
  const [previewTheme, setPreviewTheme] = useState<"light" | "dark">("light");
  const [previewWidth, setPreviewWidth] = useState<"desktop" | "phone">("desktop");
  const [saved, setSaved] = useState<Settings>();
  const [draft, setDraft] = useState<ConsentSettingsValue>();
  const [gaSaved, setGASaved] = useState<MeasurementSetting>();
  const [gaEnabled, setGAEnabled] = useState(false);
  const [gaID, setGAID] = useState("");
  const [gaPending, setGAPending] = useState(false);
  const [gaNotice, setGANotice] = useState<{tone: "success" | "error"; text: string}>();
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
  const gaDirty = Boolean(gaSaved && (gaSaved.enabled !== gaEnabled || gaSaved.measurement_id !== gaID));
  const gaValid = (!gaEnabled && gaID === "") || /^G-[A-Z0-9]{1,32}$/.test(gaID);
  const valid = Boolean(draft && validSettings(draft, managed));

  useEffect(() => {
    const controller = new AbortController();
    api<Settings>("/consent/settings", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) {
        setSaved(value); setDraft(editable(value)); setError(undefined); setConflict(false);
      }
    }, problem => { if (!controller.signal.aborted) setError(problem); });
    api<MeasurementSetting>("/measurement/settings", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) {
        setGASaved(value); setGAEnabled(value.enabled); setGAID(value.measurement_id);
      }
    }, () => {});
    return () => controller.abort();
  }, [attempt]);
  useEffect(() => { onDirty(dirty || gaDirty); }, [dirty, gaDirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => () => onBusy(false), [onBusy]);
  useEffect(() => {
    if (!saved) return;
    const controller = new AbortController();
    api<{policies: Policy[]}>("/consent/policies", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) { setHistory(value.policies); setHistoryError(false); }
    }, () => { if (!controller.signal.aborted) setHistoryError(true); });
    api<{receipts: Receipt[]}>("/consent/receipts", "GET", undefined, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) { setReceipts(value.receipts ?? []); }
    }, () => { if (!controller.signal.aborted) setHistoryError(true); });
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
      if (problem instanceof APIError && problem.status === 409) { setError(undefined); setConflict(true); }
      else setError(problem);
    } finally { setPending(false); onBusy(false); }
  };

  const saveGA = async () => {
    if (!gaSaved || !gaValid || gaPending || !gaDirty) return;
    setGAPending(true); onBusy(true); setGANotice(undefined);
    try {
      const next = await api<MeasurementSetting>("/measurement/settings", "PUT", {enabled: gaEnabled, measurement_id: gaID.trim()}, gaSaved.version);
      setGASaved(next); setGAEnabled(next.enabled); setGAID(next.measurement_id);
      setGANotice({tone: "success", text: "Google Analytics settings saved."});
      setAttempt(v => v + 1);
    } catch (problem) {
      setGANotice({tone: "error", text: errorText(problem)});
    } finally { setGAPending(false); onBusy(false); }
  };

  const activeServicesCount = (draft?.services?.length ?? 0) + (gaEnabled && gaID ? 1 : 0);
  const formatDate = (value: string) => new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(new Date(value));

  return <main id="main" className="ps-main ps-consent" lang={locale}>
    <ScreenHeader title={t("Consent")} actions={<a className="rc-button" href={deskHref("menus")}>Footer menus</a>}>
      {success && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setSuccess(false)}>{t("Settings saved.")}</Notice>}
      {conflict && <Notice tone="warning"><p>{t("These settings changed elsewhere. Your edits are still here.")}</p>
        <button type="button" className="rc-button" disabled={pending} onClick={() => { setAttempt(value => value + 1); setSuccess(false); }}>{t("Reload settings")}</button></Notice>}
      {error !== undefined && <Notice tone="error">{t(saved ? "Could not save consent settings." : "Could not load consent settings.")} <span lang="en">{errorText(error)}</span>
        {!saved && <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>}</Notice>}
    </ScreenHeader>

    {!saved && error === undefined && <p role="status">{t("Loading consent settings…")}</p>}

    {saved && draft && <>
      <ul className="ps-consent-tiles" aria-label="Consent overview">
        <li className={`ps-consent-tile ${draft.enabled ? "is-ok" : ""}`}>
          <strong>{draft.enabled ? "Active" : "Paused"}</strong>
          <span>Consent prompt</span>
        </li>
        <li className="ps-consent-tile">
          <strong>{activeServicesCount}</strong>
          <span>Configured services</span>
        </li>
        <li className="ps-consent-tile">
          <strong>v{saved.policy.version}</strong>
          <span>Published policy</span>
        </li>
        <li className={`ps-consent-tile ${saved.default_article_slot === "present" ? "is-ok" : "is-warn"}`}>
          <strong>{saved.default_article_slot === "present" ? "Ready" : saved.default_article_slot === "missing" ? "Missing slot" : "Unknown"}</strong>
          <span>Theme consent slot</span>
        </li>
      </ul>

      <NavTabs label="Consent sections" items={[
        {key: "setup", label: "Services & Banner Setup", href: "#consent-setup", current: tab === "setup", onSelect: () => setTab("setup")},
        {key: "preview", label: "Live Preview", href: "#consent-preview", current: tab === "preview", onSelect: () => setTab("preview")},
        {key: "log", label: `Consent Log (${receipts?.length ?? 0})`, href: "#consent-log", current: tab === "log", onSelect: () => setTab("log")},
      ]}/>

      {tab === "setup" && <div className="ps-consent-columns">
        <div className="ps-consent-main">
          <Notice tone={saved.default_article_slot === "present" ? "info" : "warning"}>{t(saved.default_article_slot === "present"
            ? "The sample article includes consent controls. Other templates may differ."
            : saved.default_article_slot === "missing" ? "The sample article has no consent slot. Add .Consent to your theme."
            : "Could not check the default article template.")}</Notice>

          {gaSaved && <PostBox title="Google Analytics (GA4)">
            <p className="ps-muted">Enable first-party gated Google Analytics 4. Visitors choose whether to allow analytics; advertising stays denied unless explicitly enabled.</p>
            {gaNotice && <Notice tone={gaNotice.tone} inline dismissLabel={labels.dismiss} onDismiss={() => setGANotice(undefined)}>{gaNotice.text}</Notice>}
            <form onSubmit={event => { event.preventDefault(); void saveGA(); }}>
              <FormTable>
                <FormTableRow label="Google Analytics 4">
                  {control => <label className="ps-an-switch">
                    <input {...control} type="checkbox" className="form-check-input" checked={gaEnabled} disabled={gaPending} onChange={e => setGAEnabled(e.target.checked)}/>
                    <span>Enable Google Analytics on eligible public pages</span>
                  </label>}
                </FormTableRow>
                <FormTableRow label="Measurement ID" description="Format: G-XXXXXXXXXX. Leave empty when disabled.">
                  {control => <input {...control} className="form-control" lang="en" autoComplete="off" spellCheck={false} maxLength={34} placeholder="G-XXXXXXXXXX"
                    value={gaID} disabled={gaPending} onChange={e => setGAID(e.target.value)}/>}
                </FormTableRow>
              </FormTable>
              <FormActions>
                <button type="submit" className="rc-button" disabled={!gaDirty || !gaValid || gaPending}>Save Google Analytics</button>
                <a className="rc-button" href={deskHref("analytics/measurement")}>Open full GA4 screen</a>
              </FormActions>
            </form>
          </PostBox>}

          <PostBox title="Consent policy, services & notices">
            <form onSubmit={event => { event.preventDefault(); if (dirty) void save(); }}>
              <ConsentSettingsEditor value={draft} onChange={value => { setDraft(value); setSuccess(false); }} locale={locale} disabled={pending} managedServices={managed}/>
              <FormActions>
                <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || !valid || pending || conflict}>{t("Save changes")}</button>
              </FormActions>
            </form>
          </PostBox>
        </div>

        <aside className="ps-consent-aside">
          <PostBox title="Footer privacy links">
            <p className="ps-muted">Add a native privacy link directly to your site footer menu so visitors never see an extra bar:</p>
            <ol className="ps-consent-steps">
              <li>Open <a href={deskHref("menus")}>Appearance › Menus</a> and edit your footer menu.</li>
              <li>Add a custom link with URL <code>#privacy-preferences</code> (e.g. “Privacy preferences”).</li>
              <li>Optionally add <code>#do-not-sell</code> for US opt-out regions (auto-hidden elsewhere).</li>
            </ol>
            <p className="ps-muted">If no footer link is present on a page, Pressprout automatically appends a slim, non-overlapping static privacy bar at the bottom of the page.</p>
          </PostBox>
        </aside>
      </div>}

      {tab === "preview" && <PostBox title="Public banner & privacy bar preview">
        <div className="ps-consent-preview-toolbar">
          <div className="ps-consent-segmented" role="group" aria-label="Color scheme">
            <button type="button" className={previewTheme === "light" ? "is-active" : ""} onClick={() => setPreviewTheme("light")}>Light</button>
            <button type="button" className={previewTheme === "dark" ? "is-active" : ""} onClick={() => setPreviewTheme("dark")}>Dark</button>
          </div>
          <div className="ps-consent-segmented" role="group" aria-label="Viewport width">
            <button type="button" className={previewWidth === "desktop" ? "is-active" : ""} onClick={() => setPreviewWidth("desktop")}>Desktop</button>
            <button type="button" className={previewWidth === "phone" ? "is-active" : ""} onClick={() => setPreviewWidth("phone")}>Phone</button>
          </div>
        </div>
        <div className={`ps-consent-stage is-${previewTheme} is-${previewWidth}`}>
          <ConsentPreview value={draft} locale={locale} managedServices={managed}/>
        </div>
      </PostBox>}

      {tab === "log" && <div className="ps-consent-log">
        {historyError && <Notice tone="warning">{t("Could not load consent history.")}</Notice>}
        <ListTable<Receipt> label={t("Consent history")} rows={receipts ?? []} rowKey={r => r.receipt_id} labels={labels.listTable}
          empty={t("No consent records yet.")}
          columns={[
            {key: "received", header: t("Received"), primary: true, render: r => <time dateTime={r.received_at}>{formatDate(r.received_at)}</time>},
            {key: "version", header: t("Policy version"), render: r => <code lang="en">v{r.policy_version}</code>},
            {key: "choices", header: t("Choices"), render: r => [
              r.choices.preferences && t("Preferences"),
              r.choices.analytics && t("Analytics"),
              r.choices.marketing && t("Marketing"),
            ].filter(Boolean).join(", ") || t("Rejected optional")},
            {key: "locale", header: t("Language"), render: r => <code lang="en">{r.locale}</code>},
            {key: "region", header: t("Region"), render: r => r.region?.subdivision ?? r.region?.country ?? t("Unknown")},
            {key: "restrictions", header: t("Privacy restrictions"), render: r => [
              r.privacy_signals?.gpc && t("Global Privacy Control"),
              r.restrictions?.sale && t("Sale"),
              r.restrictions?.sharing && t("Sharing"),
              r.restrictions?.targeted_advertising && t("Targeted advertising"),
              r.restrictions?.sensitive_data && t("Sensitive data"),
            ].filter(Boolean).join(", ") || "—"},
          ]}/>
        <ListTable<Policy> label={t("Policy history")} rows={history ?? []} rowKey={p => `${p.epoch}:${p.version}`} labels={labels.listTable}
          empty={t("No policy history yet.")}
          columns={[
            {key: "version", header: t("Policy version"), primary: true, render: p => <code lang="en">v{p.version}</code>},
            {key: "services", header: t("Services"), render: p => p.services.map(s => s.name).join(", ") || "—"},
          ]}/>
      </div>}
    </>}
  </main>;
}
