import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {can, errorText, type Session} from "../../api";
import {moduleOn} from "../../desk/modules";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {
  managesVisitorTags,
  providerCatalog,
  readGenericProviderDashboard,
  saveProviderConnection,
  type GenericProviderDashboardData,
  type ProviderID,
} from "./provider-api";
import {providerMessages} from "./provider-messages";
import {DeltaBadge, DonutBreakdown, formatCompact, formatPercent, TrendLineChart} from "./ui/provider-charts";

export function GenericProviderDashboard({
  provider,
  session,
  refreshSession,
}: {
  provider: Exclude<ProviderID, "google" | "microsoft">;
  session: Session;
  refreshSession: () => Promise<void>;
}) {
  const meta = providerCatalog[provider];
  const t = useMessages(providerMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const canManage = can(session, "settings");
  const managesTags = managesVisitorTags(session);
  const tagsRun = moduleOn(session, "consent");
  const pct = (value: number) => formatPercent(value, locale);

  const [days, setDays] = useState<7 | 28 | 90>(28);
  const [data, setData] = useState<GenericProviderDashboardData>();
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>();

  // API config state
  const [adAccountID, setAdAccountID] = useState("");
  const [apiHost, setAPIHost] = useState("");
  const [secretInput, setSecretInput] = useState("");
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: string}>();

  const load = (force = false) => {
    const controller = new AbortController();
    if (force) setRefreshing(true);
    else setLoading(true);
    readGenericProviderDashboard(provider, days, force, controller.signal).then(res => {
      if (controller.signal.aborted) return;
      setData(res);
      setError(undefined);
      setAdAccountID(String(res.connection.config.ad_account_id ?? ""));
      setAPIHost(String(res.connection.config.api_host ?? ""));
    }, err => {
      if (!controller.signal.aborted) setError(err);
    }).finally(() => {
      if (!controller.signal.aborted) { setLoading(false); setRefreshing(false); }
    });
    return () => controller.abort();
  };

  useEffect(() => load(false), [provider, days]);

  const saveConn = async () => {
    if (!data || saving) return;
    setSaving(true);
    setNotice(undefined);
    try {
      const secrets: Record<string, string> = {};
      if (secretInput.trim()) {
        if (meta.apiKind === "meta") secrets.access_token = secretInput.trim();
        else secrets.api_key = secretInput.trim();
      }
      await saveProviderConnection(provider, data.connection.version, {
        enabled: true,
        config: {
          ...(adAccountID.trim() ? {ad_account_id: adAccountID.trim()} : {}),
          ...(apiHost.trim() ? {api_host: apiHost.trim()} : {}),
        },
        ...(Object.keys(secrets).length ? {secrets} : {}),
      });
      setSecretInput("");
      setNotice({tone: "success", text: t("Connection saved.")});
      load(true);
      await refreshSession();
    } catch (problem) {
      setNotice({tone: "error", text: errorText(problem)});
    } finally {
      setSaving(false);
    }
  };

  const refChange = data && data.first_party.previous_views > 0
    ? ((data.first_party.referred_views - data.first_party.previous_views) / data.first_party.previous_views) * 100
    : undefined;

  return <main id="main" className="ps-main ps-provider-dash" lang={locale}>
    <ScreenHeader
      title={<span className="ps-pd-title"><span className="ps-consent-logo" aria-hidden="true" style={{background: meta.badgeBg, color: meta.badgeColor}}>{meta.badge}</span> {meta.name}</span>}
      actions={<div className="ps-pd-actions">
        <select className="form-select ps-pd-range" aria-label={t("Date range")} value={days} onChange={e => setDays(Number(e.target.value) as 7 | 28 | 90)}>
          <option value={7}>{t("Last 7 days")}</option>
          <option value={28}>{t("Last 28 days")}</option>
          <option value={90}>{t("Last 90 days")}</option>
        </select>
        {meta.supportsLiveAPI && <button type="button" className="rc-button" disabled={loading || refreshing} onClick={() => load(true)}>
          {refreshing ? t("Refreshing…") : t("Refresh data")}
        </button>}
        <a className="rc-button" href={meta.consoleURL} target="_blank" rel="noreferrer">{meta.consoleLabel}</a>
        {managesTags && <a className="rc-button" href={deskHref("analytics/consent")}>{t("Manage services")}</a>}
      </div>}
    >
      {error !== undefined && <Notice tone="error">{t("Could not load dashboard.")} <span lang="en">{errorText(error)}</span>{" "}
        <button type="button" className="rc-button" onClick={() => load(false)}>{t("Retry")}</button></Notice>}
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
    </ScreenHeader>

    {loading && !data && <p role="status">{t("Loading dashboard…")}</p>}

    {data && <>
      <div className="ps-pd-kpi-grid">
        <div className="ps-pd-kpi-card">
          <h3>{t("Tag status & consent")}</h3>
          <div className="ps-pd-kpi-big is-text">{!data.connection.linked_services?.length ? t("Not linked") : tagsRun ? t("Active") : t("Paused")}</div>
          <p className="ps-muted" lang="en">{data.connection.linked_services?.[0]?.tag_id || "—"}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Visitor consent acceptance")}</h3>
          <div className="ps-pd-kpi-big">{data.first_party.consent_total > 0 ? pct(data.first_party.consent_accept_rate) : "—"}</div>
          <p className="ps-muted">{t(data.first_party.consent_category === "marketing" ? "Marketing allowed in {accepted} of {total} choices" : "Analytics allowed in {accepted} of {total} choices",
            {accepted: data.first_party.consent_accepted, total: data.first_party.consent_total})}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("First-party platform referrals")}</h3>
          <div className="ps-pd-kpi-big">{data.first_party.referrals_unavailable ? t("Referral counts are unavailable.") : formatCompact(data.first_party.referred_views, locale)}</div>
          <p className="ps-muted">{t("Views referred in the last {days} days", {days})}</p>
          <DeltaBadge change={refChange}/>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("API connection")}</h3>
          <div className="ps-pd-kpi-big is-text">{data.connection.connected ? t("Connected") : meta.supportsLiveAPI ? t("Not connected") : t("Tag only")}</div>
          <p className="ps-muted">{meta.supportsLiveAPI ? t("Live reports are available.") : t("Open the vendor's console for campaign reports.")}</p>
        </div>
      </div>

      {data.live?.error && <Notice tone="warning">{data.live.source}: <span lang="en">{data.live.error}</span></Notice>}

      {data.live && !data.live.error && <>
        {data.live.metrics?.length > 0 && <PostBox title={t("Live metrics from {source}", {source: data.live.source})} className="ps-pd-box">
          <div className="ps-an-tiles">
            {data.live.metrics.map(m => <div key={m.key} className="ps-an-tile">
              <p className="ps-an-tile-label">{m.label}</p>
              <p className="ps-an-tile-value">{m.value}</p>
              {m.change !== undefined && <p className="ps-an-tile-detail"><DeltaBadge change={m.change}/></p>}
            </div>)}
          </div>
          {data.live.series && data.live.series.length > 0 && <TrendLineChart series={data.live.series} label={t("Visitors")} color={meta.badgeColor} locale={locale}/>}
        </PostBox>}

        <div className="ps-an-columns">
          {data.live.top_pages && data.live.top_pages.length > 0 && <PostBox title={t("Top pages")} className="ps-an-box">
            <table className="ps-an-table">
              <thead><tr><th>{t("Page")}</th><th className="ps-an-number">{t("Views")}</th></tr></thead>
              <tbody>{data.live.top_pages.map(p => <tr key={p.path}><td className="ps-an-path" lang="en">{p.path}</td><td className="ps-an-number">{formatCompact(p.views, locale)}</td></tr>)}</tbody>
            </table>
          </PostBox>}
          {data.live.breakdowns && data.live.breakdowns.length > 0 && <PostBox title={t("Event breakdown")} className="ps-an-box">
            <DonutBreakdown locale={locale} tabs={[{key: "events", label: t("Events"), items: data.live.breakdowns}]}/>
          </PostBox>}
        </div>
      </>}

      {data.first_party.matched_hosts && data.first_party.matched_hosts.length > 0 && <PostBox title={t("First-party platform referrals")} className="ps-an-box">
        <table className="ps-an-table">
          <thead><tr><th>{t("Referring host")}</th><th className="ps-an-number">{t("Views")}</th><th className="ps-an-number">{t("Share")}</th></tr></thead>
          <tbody>{data.first_party.matched_hosts.map(h => <tr key={h.label}>
            <td><code lang="en">{h.label}</code></td>
            <td className="ps-an-number">{formatCompact(h.value, locale)}</td>
            <td className="ps-an-number">{pct(h.share)}</td>
          </tr>)}</tbody>
        </table>
      </PostBox>}

      {canManage && meta.supportsLiveAPI && <PostBox title={t("{provider} API connection", {provider: meta.name})}>
        {meta.apiHelp && <p className="ps-muted">{t(meta.apiHelp as Parameters<typeof t>[0])}</p>}
        <FormTable>
          {meta.apiKind === "meta" && <FormTableRow label={t("Meta ad account ID (optional)")} description={t("An act_123456789 ID for Ad Insights: impressions, reach, clicks and spend.")}>
            {control => <input {...control} className="form-control" lang="en" value={adAccountID} placeholder="act_123456789" onChange={e => setAdAccountID(e.target.value)}/>}
          </FormTableRow>}
          {(meta.apiKind === "plausible" || meta.apiKind === "matomo" || meta.apiKind === "umami") && <FormTableRow label={t("API base address (optional)")} description={t("Leave blank for the cloud service, or enter the address of your own instance.")}>
            {control => <input {...control} className="form-control" lang="en" value={apiHost} placeholder="https://analytics.example.com" onChange={e => setAPIHost(e.target.value)}/>}
          </FormTableRow>}
          <FormTableRow
            label={meta.apiKind === "meta" ? t("Access token") : meta.apiKind === "matomo" ? "Matomo token_auth" : t("API key or token")}
            description={(data.connection.has_secrets.access_token || data.connection.has_secrets.api_key) ? t("A credential is stored. Leave blank to keep it.") : t("Stored encrypted.")}>
            {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={secretInput} onChange={e => setSecretInput(e.target.value)}/>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="button" className="ps-primary btn btn-primary" disabled={saving} onClick={() => void saveConn()}>{t("Save connection")}</button>
        </FormActions>
      </PostBox>}
    </>}
  </main>;
}
