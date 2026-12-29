import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText, type Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {operationsMessages} from "./operations-messages";

interface OperationalSettings {
  trusted_proxies: string;
  client_ip_header: string;
  news_publication_name: string;
  search_fallback_locale: string;
  content_fallback_locale: string;
  trace_every: number;
  trace_retention_minutes: number;
  backup_allow_download: boolean;
  maintenance_mode?: boolean;
  maintenance_message?: string;
  public_content_security_policy?: string;
  version: number;
  updated_at?: string;
}

interface OperationalResponse {
  settings: OperationalSettings;
  env_defaults: OperationalSettings;
  backup_dir_configured: boolean;
}

export function OperationsSettings({session, onDirty, onBusy}: {
  session: Session;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(operationsMessages);
  const labels = useAdminPatternLabels();
  const [data, setData] = useState<OperationalResponse>();
  const [draft, setDraft] = useState<OperationalSettings>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: string}>();
  const [attempt, setAttempt] = useState(0);

  const clientIPHeaders = [
    {value: "", label: t("X-Forwarded-For (default)")},
    {value: "x-real-ip", label: "X-Real-IP"},
    {value: "cf-connecting-ip", label: "CF-Connecting-IP (Cloudflare)"},
  ];

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    api<OperationalResponse>("/settings/operations", "GET", undefined, undefined, controller.signal).then(resp => {
      if (!controller.signal.aborted) {
        setData(resp);
        setDraft(resp.settings);
        setConflict(false);
        setLoading(false);
      }
    }, err => {
      if (!controller.signal.aborted) {
        setNotice({tone: "error", text: errorText(err)});
        setLoading(false);
      }
    });
    return () => controller.abort();
  }, [attempt]);

  const dirty = Boolean(data && draft && (
    data.settings.trusted_proxies !== draft.trusted_proxies ||
    data.settings.client_ip_header !== draft.client_ip_header ||
    data.settings.news_publication_name !== draft.news_publication_name ||
    data.settings.search_fallback_locale !== draft.search_fallback_locale ||
    data.settings.content_fallback_locale !== draft.content_fallback_locale ||
    data.settings.trace_every !== draft.trace_every ||
    data.settings.trace_retention_minutes !== draft.trace_retention_minutes ||
    data.settings.backup_allow_download !== draft.backup_allow_download ||
    Boolean(data.settings.maintenance_mode) !== Boolean(draft.maintenance_mode) ||
    (data.settings.maintenance_message ?? "") !== (draft.maintenance_message ?? "") ||
    (data.settings.public_content_security_policy ?? "") !== (draft.public_content_security_policy ?? "")
  ));

  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);
  useEffect(() => () => onBusy(false), [onBusy]);

  const update = (patch: Partial<OperationalSettings>) => {
    setDraft(current => current ? {...current, ...patch} : current);
    setNotice(undefined);
  };

  const save = async () => {
    if (!data || !draft || busy || conflict) return;
    if (Array.from((draft.maintenance_message ?? "").trim()).length > 500) {
      setNotice({tone: "error", text: t("The maintenance message cannot exceed 500 characters.")});
      return;
    }
    setBusy(true);
    onBusy(true);
    setNotice(undefined);
    try {
      const saved = await api<OperationalResponse>("/settings/operations", "PUT", {
        expected_version: data.settings.version,
        trusted_proxies: draft.trusted_proxies,
        client_ip_header: draft.client_ip_header,
        news_publication_name: draft.news_publication_name,
        search_fallback_locale: draft.search_fallback_locale,
        content_fallback_locale: draft.content_fallback_locale,
        trace_every: draft.trace_every,
        trace_retention_minutes: draft.trace_retention_minutes,
        backup_allow_download: draft.backup_allow_download,
        maintenance_mode: Boolean(draft.maintenance_mode),
        maintenance_message: draft.maintenance_message ?? "",
        public_content_security_policy: draft.public_content_security_policy ?? "",
      });
      setData(saved);
      setDraft(saved.settings);
      setNotice({tone: "success", text: t("Operational settings saved and applied live.")});
      onDirty(false);
    } catch (err) {
      if (err instanceof APIError && err.status === 409) {
        setConflict(true);
      } else {
        setNotice({tone: "error", text: errorText(err)});
      }
    } finally {
      setBusy(false);
      onBusy(false);
    }
  };

  const siteLanguages = session.site_languages?.locales ?? [];

  return <main id="main" className="ps-main" lang={locale}>
    <ScreenHeader title={t("Operations settings")}>
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
      {conflict && <Notice tone="warning">
        <p>{t("Operational settings changed elsewhere. Reload to review the latest saved values.")}</p>
        <button type="button" className="rc-button" onClick={() => setAttempt(v => v + 1)}>{t("Reload settings")}</button>
      </Notice>}
    </ScreenHeader>

    {loading && !draft && <p role="status">{t("Loading operational settings…")}</p>}

    {data && draft && <form onSubmit={e => { e.preventDefault(); void save(); }}>
      <PostBox title={t("Reverse proxy & client IP detection")}>
        <FormTable>
          <FormTableRow label={t("Trusted proxies")} description={t("One IP address, CIDR prefix, or preset (private, docker) per line. Requests from these peers trust forwarding headers for IP lists, rate limits, GeoIP, and Aegrail Gate.")}>
            {control => <div>
              <textarea {...control} className="form-control" rows={3} style={{maxWidth: "28rem", fontFamily: "monospace"}}
                lang="en" placeholder={"private\n10.0.0.1"} value={draft.trusted_proxies} disabled={busy}
                onChange={e => update({trusted_proxies: e.target.value})}/>
              <div style={{display: "flex", gap: "0.5rem", marginTop: "0.5rem", flexWrap: "wrap"}}>
                <button type="button" className="rc-button" disabled={busy} onClick={() => update({trusted_proxies: "private"})}>{t("Use private / Docker networks")}</button>
                <button type="button" className="rc-button" disabled={busy} onClick={() => update({trusted_proxies: ""})}>{t("Clear (direct TCP peer only)")}</button>
              </div>
            </div>}
          </FormTableRow>
          <FormTableRow label={t("Client IP header")} description={t("Optional single-IP header read from trusted proxies before falling back to X-Forwarded-For.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "20rem"}} value={draft.client_ip_header} disabled={busy}
              onChange={e => update({client_ip_header: e.target.value})}>
              {clientIPHeaders.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
            </select>}
          </FormTableRow>
          <FormTableRow label={t("Public Content-Security-Policy")} description={t("Optional Content-Security-Policy header sent on ordinary public pages (up to 4096 characters). Leave empty to omit the header.")}>
            {control => <textarea {...control} className="form-control" rows={2} maxLength={4096} style={{fontFamily: "monospace"}}
              lang="en" value={draft.public_content_security_policy ?? ""} disabled={busy}
              onChange={e => update({public_content_security_policy: e.target.value})}/>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <PostBox title={t("Publishing & language fallbacks")}>
        <FormTable>
          <FormTableRow label={t("Google News publication name")} description={t("When set, serves the Google News sitemap for core Posts under this exact publication name. Leave empty to keep it off.")}>
            {control => <input {...control} type="text" maxLength={120} className="form-control" style={{maxWidth: "24rem"}}
              placeholder="Example Daily" value={draft.news_publication_name} disabled={busy}
              onChange={e => update({news_publication_name: e.target.value})}/>}
          </FormTableRow>
          <FormTableRow label={t("Search fallback language")} description={t("Offer a link to search this language when a reader's search returns no matches in another language.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={draft.search_fallback_locale} disabled={busy}
              onChange={e => update({search_fallback_locale: e.target.value})}>
              <option value="">{t("None")}</option>
              {siteLanguages.map(lang => <option key={lang} value={lang}>{lang}</option>)}
              {draft.search_fallback_locale && !siteLanguages.includes(draft.search_fallback_locale) &&
                <option value={draft.search_fallback_locale}>{draft.search_fallback_locale}</option>}
            </select>}
          </FormTableRow>
          <FormTableRow label={t("Content fallback language")} description={t("Offer this published language edition when a requested article translation does not exist.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={draft.content_fallback_locale} disabled={busy}
              onChange={e => update({content_fallback_locale: e.target.value})}>
              <option value="">{t("None")}</option>
              {siteLanguages.map(lang => <option key={lang} value={lang}>{lang}</option>)}
              {draft.content_fallback_locale && !siteLanguages.includes(draft.content_fallback_locale) &&
                <option value={draft.content_fallback_locale}>{draft.content_fallback_locale}</option>}
            </select>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <PostBox title={t("Request diagnostics & backups")}>
        <FormTable>
          <FormTableRow label={t("Trace sampling interval")} description={t("Record one public request trace every N requests (1 = every request, 16 = default, 0 = disabled).")}>
            {control => <input {...control} type="number" min={0} max={10000} step={1} className="form-control" style={{maxWidth: "10rem"}}
              value={draft.trace_every} disabled={busy}
              onChange={e => update({trace_every: Number(e.target.value)})}/>}
          </FormTableRow>
          <FormTableRow label={t("Trace retention (minutes)")} description={t("How long sampled request traces stay available in Tools › Diagnostics (1 to 1440 minutes).")}>
            {control => <input {...control} type="number" min={1} max={1440} step={1} className="form-control" style={{maxWidth: "10rem"}}
              value={draft.trace_retention_minutes} disabled={busy}
              onChange={e => update({trace_retention_minutes: Number(e.target.value)})}/>}
          </FormTableRow>
          <FormTableRow label={t("Backup archive downloads")} description={data.backup_dir_configured
            ? t("Allow site operators to download backup bundles as .tar.gz archives directly from Tools › Backups.")
            : t("Mount --backup-dir (PRESSPROUT_BACKUP_DIR) to enable backup bundles.")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={draft.backup_allow_download} disabled={busy || !data.backup_dir_configured}
                onChange={e => update({backup_allow_download: e.target.checked})}/>
              <span>{t("Allow downloading backup bundles (.tar.gz) from the desk")}</span>
            </label>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <PostBox title={t("Maintenance mode")}>
        <FormTable>
          <FormTableRow label={t("Maintenance mode")} description={t("Visitors receive a maintenance notice (HTTP 503). Staff can still edit in the Desk. Signed-in staff can bypass the notice only when the Desk and public site share a hostname.")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={Boolean(draft.maintenance_mode)} disabled={busy}
                onChange={e => update({maintenance_mode: e.target.checked})}/>
              <span>{t("Enable maintenance mode for anonymous visitors")}</span>
            </label>}
          </FormTableRow>
          <FormTableRow label={t("Maintenance message")} description={t("Optional message shown on the 503 maintenance page (up to 500 characters).")}>
            {control => <textarea {...control} className="form-control" rows={3} value={draft.maintenance_message ?? ""} disabled={busy}
              onChange={e => update({maintenance_message: e.target.value})}/>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={busy || !dirty || conflict}>{t("Save operational settings")}</button>
      </FormActions>
    </form>}
  </main>;
}
