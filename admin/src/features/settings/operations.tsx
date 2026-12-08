import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText, type Session} from "../../api";
import {useDeskLanguage} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";

interface OperationalSettings {
  trusted_proxies: string;
  client_ip_header: string;
  news_publication_name: string;
  search_fallback_locale: string;
  content_fallback_locale: string;
  trace_every: number;
  trace_retention_minutes: number;
  backup_allow_download: boolean;
  version: number;
  updated_at?: string;
}

interface OperationalResponse {
  settings: OperationalSettings;
  env_defaults: OperationalSettings;
  backup_dir_configured: boolean;
}

const CLIENT_IP_HEADERS = [
  {value: "", label: "X-Forwarded-For (default)"},
  {value: "x-real-ip", label: "X-Real-IP"},
  {value: "cf-connecting-ip", label: "CF-Connecting-IP (Cloudflare)"},
];

export function OperationsSettings({session, onDirty, onBusy}: {
  session: Session;
  onDirty: (dirty: boolean) => void;
  onBusy: (busy: boolean) => void;
}) {
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [data, setData] = useState<OperationalResponse>();
  const [draft, setDraft] = useState<OperationalSettings>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [conflict, setConflict] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: string}>();
  const [attempt, setAttempt] = useState(0);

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
    data.settings.backup_allow_download !== draft.backup_allow_download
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
      });
      setData(saved);
      setDraft(saved.settings);
      setNotice({tone: "success", text: "Operational settings saved and applied live."});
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
    <ScreenHeader title="Operations settings">
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}><span lang="en">{notice.text}</span></Notice>}
      {conflict && <Notice tone="warning">
        <p lang="en">Operational settings changed elsewhere. Reload to review the latest saved values.</p>
        <button type="button" className="rc-button" onClick={() => setAttempt(v => v + 1)}>Reload settings</button>
      </Notice>}
    </ScreenHeader>

    {loading && !draft && <p role="status" lang="en">Loading operational settings…</p>}

    {data && draft && <form lang="en" onSubmit={e => { e.preventDefault(); void save(); }}>
      <PostBox title="Reverse proxy & client IP detection">
        <FormTable>
          <FormTableRow label="Trusted proxies" description="One IP address, CIDR prefix, or preset (private, docker) per line. Requests from these peers trust forwarding headers for IP lists, rate limits, GeoIP, and Aegrail Gate.">
            {control => <div>
              <textarea {...control} className="form-control" rows={3} style={{maxWidth: "28rem", fontFamily: "monospace"}}
                placeholder={"private\n10.0.0.1"} value={draft.trusted_proxies} disabled={busy}
                onChange={e => update({trusted_proxies: e.target.value})}/>
              <div style={{display: "flex", gap: "0.5rem", marginTop: "0.5rem", flexWrap: "wrap"}}>
                <button type="button" className="rc-button" disabled={busy} onClick={() => update({trusted_proxies: "private"})}>Use private / Docker networks</button>
                <button type="button" className="rc-button" disabled={busy} onClick={() => update({trusted_proxies: ""})}>Clear (direct TCP peer only)</button>
              </div>
            </div>}
          </FormTableRow>
          <FormTableRow label="Client IP header" description="Optional single-IP header read from trusted proxies before falling back to X-Forwarded-For.">
            {control => <select {...control} className="form-select" style={{maxWidth: "20rem"}} value={draft.client_ip_header} disabled={busy}
              onChange={e => update({client_ip_header: e.target.value})}>
              {CLIENT_IP_HEADERS.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
            </select>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <PostBox title="Publishing & language fallbacks">
        <FormTable>
          <FormTableRow label="Google News publication name" description="When set, serves the Google News sitemap for core Posts under this exact publication name. Leave empty to keep it off.">
            {control => <input {...control} type="text" maxLength={120} className="form-control" style={{maxWidth: "24rem"}}
              placeholder="e.g. Example Daily" value={draft.news_publication_name} disabled={busy}
              onChange={e => update({news_publication_name: e.target.value})}/>}
          </FormTableRow>
          <FormTableRow label="Search fallback language" description="Offer a link to search this language when a reader's search returns no matches in another language.">
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={draft.search_fallback_locale} disabled={busy}
              onChange={e => update({search_fallback_locale: e.target.value})}>
              <option value="">None</option>
              {siteLanguages.map(lang => <option key={lang} value={lang}>{lang}</option>)}
              {draft.search_fallback_locale && !siteLanguages.includes(draft.search_fallback_locale) &&
                <option value={draft.search_fallback_locale}>{draft.search_fallback_locale}</option>}
            </select>}
          </FormTableRow>
          <FormTableRow label="Content fallback language" description="Offer this published language edition when a requested article translation does not exist.">
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={draft.content_fallback_locale} disabled={busy}
              onChange={e => update({content_fallback_locale: e.target.value})}>
              <option value="">None</option>
              {siteLanguages.map(lang => <option key={lang} value={lang}>{lang}</option>)}
              {draft.content_fallback_locale && !siteLanguages.includes(draft.content_fallback_locale) &&
                <option value={draft.content_fallback_locale}>{draft.content_fallback_locale}</option>}
            </select>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <PostBox title="Request diagnostics & backups">
        <FormTable>
          <FormTableRow label="Trace sampling interval" description="Record one public request trace every N requests (1 = every request, 16 = default, 0 = disabled).">
            {control => <input {...control} type="number" min={0} max={10000} step={1} className="form-control" style={{maxWidth: "10rem"}}
              value={draft.trace_every} disabled={busy}
              onChange={e => update({trace_every: Number(e.target.value)})}/>}
          </FormTableRow>
          <FormTableRow label="Trace retention (minutes)" description="How long sampled request traces stay available in Tools › Diagnostics (1 to 1440 minutes).">
            {control => <input {...control} type="number" min={1} max={1440} step={1} className="form-control" style={{maxWidth: "10rem"}}
              value={draft.trace_retention_minutes} disabled={busy}
              onChange={e => update({trace_retention_minutes: Number(e.target.value)})}/>}
          </FormTableRow>
          <FormTableRow label="Backup archive downloads" description={data.backup_dir_configured
            ? "Allow site operators to download backup bundles as .tar.gz archives directly from Tools › Backups."
            : "Mount --backup-dir (PRESSPROUT_BACKUP_DIR) to enable backup bundles."} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={draft.backup_allow_download} disabled={busy || !data.backup_dir_configured}
                onChange={e => update({backup_allow_download: e.target.checked})}/>
              <span>Allow downloading backup bundles (.tar.gz) from the desk</span>
            </label>}
          </FormTableRow>
        </FormTable>
      </PostBox>

      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={busy || !dirty || conflict}>Save operational settings</button>
      </FormActions>
    </form>}
  </main>;
}
