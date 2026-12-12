import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {can, errorText, type Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {
  readMicrosoftDashboard,
  saveProviderConnection,
  type MicrosoftDashboardData,
} from "./provider-api";
import {providerMessages} from "./provider-messages";
import {DeltaBadge, DonutBreakdown, formatCompact, formatDuration, TrendLineChart} from "./ui/provider-charts";

type MicrosoftTab = "overview" | "clarity" | "bing" | "services";

export function MicrosoftDashboard({session, refreshSession}: {session: Session; refreshSession: () => Promise<void>}) {
  const t = useMessages(providerMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const canManage = can(session, "settings");

  const [tab, setTab] = useState<MicrosoftTab>(() => {
    const raw = window.location.hash.replace(/^#microsoft-/, "") as MicrosoftTab;
    return raw === "clarity" || raw === "bing" || raw === "services" ? raw : "overview";
  });
  const selectTab = (next: MicrosoftTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#microsoft-${next}`);
  };

  const [days, setDays] = useState<7 | 28 | 90>(28);
  const [data, setData] = useState<MicrosoftDashboardData>();
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>();

  // Settings form
  const [clarityToken, setClarityToken] = useState("");
  const [bingSiteURL, setBingSiteURL] = useState(session.public_origin || "");
  const [bingKey, setBingKey] = useState("");
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error"; text: string}>();

  const load = (force = false) => {
    const controller = new AbortController();
    if (force) setRefreshing(true);
    else setLoading(true);
    readMicrosoftDashboard(days, force, controller.signal).then(res => {
      if (controller.signal.aborted) return;
      setData(res);
      setError(undefined);
      if (res.connection.config.bing_site_url) setBingSiteURL(String(res.connection.config.bing_site_url));
    }, err => {
      if (!controller.signal.aborted) setError(err);
    }).finally(() => {
      if (!controller.signal.aborted) { setLoading(false); setRefreshing(false); }
    });
    return () => controller.abort();
  };

  useEffect(() => load(false), [days]);

  const saveConn = async () => {
    if (!data || saving) return;
    setSaving(true);
    setNotice(undefined);
    try {
      const secrets: Record<string, string> = {};
      if (clarityToken.trim()) secrets.clarity_api_token = clarityToken.trim();
      if (bingKey.trim()) secrets.bing_api_key = bingKey.trim();
      await saveProviderConnection("microsoft", data.connection.version, {
        enabled: true,
        config: {
          bing_enabled: Boolean(bingSiteURL.trim() && (bingKey.trim() || data.connection.has_secrets.bing_api_key)),
          bing_site_url: bingSiteURL.trim(),
        },
        ...(Object.keys(secrets).length ? {secrets} : {}),
      });
      setClarityToken("");
      setBingKey("");
      setNotice({tone: "success", text: t("Connection saved.")});
      load(true);
      await refreshSession();
    } catch (problem) {
      setNotice({tone: "error", text: errorText(problem)});
    } finally {
      setSaving(false);
    }
  };

  const clarity = data?.clarity;
  const bing = data?.bing;
  const clarityTag = data?.connection.linked_services?.find(s => s.kind === "clarity");
  const clarityProjectID = clarity?.project_id || clarityTag?.tag_id || "";
  const clarityConsoleURL = clarityProjectID
    ? `https://clarity.microsoft.com/projects/view/${encodeURIComponent(clarityProjectID)}/dashboard`
    : "https://clarity.microsoft.com/";
  const connected = Boolean(data?.connection.connected);
  // A saved connection whose API calls fail (bad token, revoked access) is not a working connection.
  const connectionFailing = connected && Boolean(clarity?.error || bing?.error);

  return <main id="main" className="ps-main ps-provider-dash" lang={locale}>
    <ScreenHeader
      title={<span className="ps-pd-title"><span className="ps-consent-logo" style={{background: "#e6f4fb", color: "#0a7ab8"}}>MS</span> {t("Microsoft")}</span>}
      actions={<div className="ps-pd-actions">
        <select className="form-select ps-pd-range" aria-label="Date range" value={days} onChange={e => setDays(Number(e.target.value) as 7 | 28 | 90)}>
          <option value={7}>{t("Last 7 days")}</option>
          <option value={28}>{t("Last 28 days")}</option>
          <option value={90}>{t("Last 90 days")}</option>
        </select>
        <button type="button" className="rc-button" disabled={loading || refreshing} onClick={() => load(true)}>
          {refreshing ? t("Refreshing…") : t("Refresh data")}
        </button>
        <a className="rc-button" href={clarityConsoleURL} target="_blank" rel="noreferrer">{t("Open in Clarity")}</a>
        <a className="rc-button" href={deskHref("analytics/consent")}>{t("Manage services")}</a>
      </div>}
    >
      {error !== undefined && <Notice tone="error">{t("Could not load dashboard.")} <span lang="en">{errorText(error)}</span>{" "}
        <button type="button" className="rc-button" onClick={() => load(false)}>{t("Retry")}</button></Notice>}
    </ScreenHeader>

    <div className="ps-pd-pills" role="tablist" aria-label="Microsoft dashboard sections">
      {([
        ["overview", t("Overview")],
        ["clarity", t("Clarity UX")],
        ["bing", t("Bing Search")],
        ["services", t("Connected services")],
      ] as const).map(([key, label]) => <button key={key} type="button" role="tab" aria-selected={tab === key}
        className={`ps-pd-pill ${tab === key ? "is-active" : ""}`} onClick={() => selectTab(key)}>
        {label}
      </button>)}
      {data && <span className={`ps-pd-status-pill${connectionFailing ? " is-warn" : connected ? " is-on" : ""}`}>
        {!connected ? t("Not connected") : connectionFailing ? t("Connected with errors") : t("Connected")}
      </span>}
    </div>

    {loading && !data && <p role="status">{t("Loading dashboard…")}</p>}

    {data && tab === "overview" && <>
      {!connected && <Notice tone="info">
        Your Microsoft tags are active. Add your Clarity Data Export API token and/or Bing Webmaster Tools API key in{" "}
        <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button> to view live UX heatmaps metrics and Bing search performance here.
      </Notice>}
      {clarity?.error && <Notice tone="warning">Microsoft Clarity API: <span lang="en">{clarity.error}</span></Notice>}
      {bing?.error && <Notice tone="warning">Bing Webmaster API: <span lang="en">{bing.error}</span></Notice>}

      <div className="ps-pd-kpi-grid">
        <div className="ps-pd-kpi-card">
          <h3>{t("Sessions")} (Clarity 3d)</h3>
          <div className="ps-pd-kpi-big">{clarity && !clarity.error ? formatCompact(clarity.sessions, locale) : "—"}</div>
          <p className="ps-muted">{clarity && !clarity.error ? `${formatCompact(clarity.distinct_users, locale)} distinct users` : "Connect Clarity Export API"}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Active time")}</h3>
          <div className="ps-pd-kpi-big">{clarity && !clarity.error ? formatDuration(clarity.active_time_sec) : "—"}</div>
          <p className="ps-muted">{clarity && !clarity.error ? `Avg scroll depth: ${Math.round(clarity.avg_scroll_depth)}%` : "Engagement & scroll depth"}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>Bing {t("Impressions")} ({days}d)</h3>
          <div className="ps-pd-kpi-big">{bing && !bing.error ? formatCompact(bing.impressions.current, locale) : "—"}</div>
          <p className="ps-muted">{bing && !bing.error ? `${formatCompact(bing.clicks.current, locale)} clicks` : "Connect Bing Webmaster API"}</p>
          {bing && !bing.error && <DeltaBadge change={bing.impressions.change}/>}
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Visitor consent acceptance")}</h3>
          <div className="ps-pd-kpi-big">{data.first_party.consent_total > 0 ? `${Math.round(data.first_party.consent_accept_rate * 10) / 10}%` : "—"}</div>
          <p className="ps-muted">{data.first_party.consent_accepted} of {data.first_party.consent_total} analytics choices granted</p>
        </div>
      </div>

      {clarity && !clarity.error && clarity.ux_signals?.length > 0 && <PostBox title={t("UX friction signals")} className="ps-pd-box">
        <div className="ps-pd-vitals-grid">
          {clarity.ux_signals.map(sig => <div key={sig.key} className={`ps-pd-vital ${sig.session_rate > 10 ? "is-poor" : sig.session_rate > 4 ? "is-needs-improvement" : "is-good"}`}>
            <span className="ps-pd-vital-label">{sig.label}</span>
            <strong>{formatCompact(sig.count, locale)}</strong>
            <span className="ps-muted">{Math.round(sig.session_rate * 10) / 10}% of sessions</span>
          </div>)}
        </div>
        <p className="ps-an-note">
          Clarity Live Insights covers the last {clarity.days} days and is cached for 6 hours to respect Clarity’s 10 calls/day quota.
        </p>
      </PostBox>}

      {bing && !bing.error && <PostBox title={t("Bing Webmaster Tools")} className="ps-pd-box">
        <TrendLineChart series={bing.series} label={t("Impressions")} color="#0a7ab8" locale={locale}/>
      </PostBox>}
    </>}

    {data && tab === "clarity" && <>
      {clarity && !clarity.error ? <>
        <div className="ps-an-tiles">
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Sessions")}</p><p className="ps-an-tile-value">{formatCompact(clarity.sessions, locale)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Distinct users")}</p><p className="ps-an-tile-value">{formatCompact(clarity.distinct_users, locale)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Pages per session")}</p><p className="ps-an-tile-value">{Math.round(clarity.pages_per_session * 100) / 100}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Active time")}</p><p className="ps-an-tile-value">{formatDuration(clarity.active_time_sec)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Avg scroll depth")}</p><p className="ps-an-tile-value">{Math.round(clarity.avg_scroll_depth)}%</p></div>
        </div>
        <div className="ps-an-columns">
          <PostBox title={t("Top pages")} className="ps-an-box">
            {clarity.top_pages?.length ? <table className="ps-an-table">
              <thead><tr><th>URL</th><th className="ps-an-number">Visits</th></tr></thead>
              <tbody>{clarity.top_pages.map(p => <tr key={p.path}><td className="ps-an-path" lang="en">{p.path}</td><td className="ps-an-number">{formatCompact(p.views, locale)}</td></tr>)}</tbody>
            </table> : <p className="ps-an-empty">No popular pages returned.</p>}
          </PostBox>
          <PostBox title="Audience breakdown" className="ps-an-box">
            <DonutBreakdown locale={locale} tabs={[
              {key: "devices", label: t("Devices"), items: clarity.devices ?? []},
              {key: "countries", label: t("Locations"), items: clarity.countries ?? []},
              {key: "browsers", label: t("Browsers"), items: clarity.browsers ?? []},
              {key: "os", label: t("Operating systems"), items: clarity.operating_systems ?? []},
            ]}/>
          </PostBox>
        </div>
      </> : <Notice tone="info">Connect your Microsoft Clarity Data Export API token in <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button> to see Clarity session, scroll depth, and UX friction reports.</Notice>}
    </>}

    {data && tab === "bing" && <>
      {bing && !bing.error ? <>
        <div className="ps-an-tiles">
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Impressions")}</p><p className="ps-an-tile-value">{formatCompact(bing.impressions.current, locale)}</p><p className="ps-an-tile-detail"><DeltaBadge change={bing.impressions.change}/></p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Clicks")}</p><p className="ps-an-tile-value">{formatCompact(bing.clicks.current, locale)}</p><p className="ps-an-tile-detail"><DeltaBadge change={bing.clicks.change}/></p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Average CTR")}</p><p className="ps-an-tile-value">{Math.round(bing.ctr.current * 10) / 10}%</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Indexed pages")}</p><p className="ps-an-tile-value">{formatCompact(bing.indexed_pages, locale)}</p><p className="ps-an-tile-detail">{bing.crawl_errors} {t("Crawl errors").toLowerCase()}</p></div>
        </div>
        <PostBox title={t("Bing Webmaster Tools")} className="ps-pd-box">
          <TrendLineChart series={bing.series} label={t("Impressions")} color="#0a7ab8" locale={locale}/>
        </PostBox>
        <div className="ps-an-columns">
          <PostBox title={t("Top search queries")} className="ps-an-box">
            {bing.top_queries?.length ? <table className="ps-an-table">
              <thead><tr><th>Query</th><th className="ps-an-number">Clicks</th><th className="ps-an-number">Impr.</th><th className="ps-an-number">Pos.</th></tr></thead>
              <tbody>{bing.top_queries.map(q => <tr key={q.query}>
                <td>{q.query}</td>
                <td className="ps-an-number">{formatCompact(q.clicks, locale)}</td>
                <td className="ps-an-number">{formatCompact(q.impressions, locale)}</td>
                <td className="ps-an-number">{Math.round(q.position * 10) / 10}</td>
              </tr>)}</tbody>
            </table> : <p className="ps-an-empty">No Bing search queries yet.</p>}
          </PostBox>
          <PostBox title={t("Top pages in Search")} className="ps-an-box">
            {bing.top_pages?.length ? <table className="ps-an-table">
              <thead><tr><th>URL</th><th className="ps-an-number">Clicks</th><th className="ps-an-number">Impr.</th></tr></thead>
              <tbody>{bing.top_pages.map(p => <tr key={p.path}>
                <td className="ps-an-path" lang="en">{p.path}</td>
                <td className="ps-an-number">{formatCompact(p.clicks ?? 0, locale)}</td>
                <td className="ps-an-number">{formatCompact(p.impressions ?? 0, locale)}</td>
              </tr>)}</tbody>
            </table> : <p className="ps-an-empty">No Bing page stats yet.</p>}
          </PostBox>
        </div>
      </> : <Notice tone="info">Add your Bing Webmaster Tools API key in <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button> to see Bing search queries, impressions, and crawl health.</Notice>}
    </>}

    {data && tab === "services" && <div className="ps-pd-services-stack">
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
      <PostBox title="Microsoft Tags on This Site">
        {data.connection.linked_services?.length ? <ul className="ps-pd-tag-list">
          {data.connection.linked_services.map(tag => <li key={tag.id}>
            <strong>{tag.name}</strong>
            <code lang="en">{tag.tag_id || "—"}</code>
            <span className={`ps-consent-chip ${tag.enabled ? "is-on" : "is-off"}`}>{tag.enabled ? "Enabled" : "Paused"}</span>
          </li>)}
        </ul> : <p className="ps-muted">No Microsoft tags declared yet.</p>}
      </PostBox>
      {canManage && <PostBox title="Microsoft API Credentials">
        <FormTable>
          <FormTableRow label="Clarity Data Export API Token" description={data.connection.has_secrets.clarity_api_token
            ? "Token stored (leave blank to keep it). Generate in Microsoft Clarity › Settings › Data Export."
            : "Generate a Bearer Token in Microsoft Clarity › Settings › Data Export."}>
            {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={clarityToken} onChange={e => setClarityToken(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label="Bing Webmaster Site URL">
            {control => <input {...control} className="form-control" lang="en" value={bingSiteURL} placeholder={session.public_origin || "https://example.com/"} onChange={e => setBingSiteURL(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label="Bing Webmaster API Key" description={data.connection.has_secrets.bing_api_key
            ? "API key stored (leave blank to keep it). Found in Bing Webmaster Tools › Settings › API Access."
            : "Generate an API Key in Bing Webmaster Tools › Settings › API Access."}>
            {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={bingKey} onChange={e => setBingKey(e.target.value)}/>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="button" className="ps-primary btn btn-primary" disabled={saving} onClick={() => void saveConn()}>{t("Save connection")}</button>
        </FormActions>
      </PostBox>}
    </div>}
  </main>;
}
