import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {can, errorText, type Session} from "../../api";
import {moduleOn} from "../../desk/modules";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {
  readMicrosoftDashboard,
  saveProviderConnection,
  managesVisitorTags,
  type MicrosoftDashboardData,
} from "./provider-api";
import {providerMessages} from "./provider-messages";
import {DeltaBadge, DonutBreakdown, formatCompact, formatDuration, formatPercent, TrendLineChart} from "./ui/provider-charts";

type MicrosoftTab = "overview" | "clarity" | "bing" | "services";

// Clarity reports friction signals by metric name; the desk names them in its own language.
const signalLabels = {
  DeadClickCount: "Dead clicks",
  RageClickCount: "Rage clicks",
  QuickbackClick: "Quick backs",
  ExcessiveScroll: "Excessive scrolling",
  ScriptErrorCount: "JavaScript errors",
  ErrorClickCount: "Error clicks",
} as const;

export function MicrosoftDashboard({session, refreshSession}: {session: Session; refreshSession: () => Promise<void>}) {
  const t = useMessages(providerMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const canManage = can(session, "settings");
  const managesTags = managesVisitorTags(session);
  const tagsRun = moduleOn(session, "consent");
  const pct = (value: number) => formatPercent(value, locale);
  const decimal = (value: number, digits = 1) => new Intl.NumberFormat(locale, {maximumFractionDigits: digits}).format(value);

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
      title={<span className="ps-pd-title"><span className="ps-consent-logo" aria-hidden="true" style={{background: "#e6f4fb", color: "#0a7ab8"}}>MS</span> {t("Microsoft")}</span>}
      actions={<div className="ps-pd-actions">
        <select className="form-select ps-pd-range" aria-label={t("Date range")} value={days} onChange={e => setDays(Number(e.target.value) as 7 | 28 | 90)}>
          <option value={7}>{t("Last 7 days")}</option>
          <option value={28}>{t("Last 28 days")}</option>
          <option value={90}>{t("Last 90 days")}</option>
        </select>
        <button type="button" className="rc-button" disabled={loading || refreshing} onClick={() => load(true)}>
          {refreshing ? t("Refreshing…") : t("Refresh data")}
        </button>
        <a className="rc-button" href={clarityConsoleURL} target="_blank" rel="noreferrer">{t("Open in Clarity")}</a>
        {managesTags && <a className="rc-button" href={deskHref("analytics/consent")}>{t("Manage services")}</a>}
      </div>}
    >
      {error !== undefined && <Notice tone="error">{t("Could not load dashboard.")} <span lang="en">{errorText(error)}</span>{" "}
        <button type="button" className="rc-button" onClick={() => load(false)}>{t("Retry")}</button></Notice>}
    </ScreenHeader>

    <div className="ps-pd-pills" role="tablist" aria-label={t("Dashboard sections")}>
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
        {t("Your Microsoft tags are active. Add a Clarity Data Export API token or a Bing Webmaster Tools API key to see Clarity and Bing reports here.")}{" "}
        <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button>
      </Notice>}
      {clarity?.error && <Notice tone="warning">Microsoft Clarity API: <span lang="en">{clarity.error}</span></Notice>}
      {bing?.error && <Notice tone="warning">Bing Webmaster API: <span lang="en">{bing.error}</span></Notice>}

      <div className="ps-pd-kpi-grid">
        <div className="ps-pd-kpi-card">
          <h3>{t("Clarity sessions, last {days} days", {days: clarity?.days ?? 3})}</h3>
          <div className="ps-pd-kpi-big">{clarity && !clarity.error ? formatCompact(clarity.sessions, locale) : "—"}</div>
          <p className="ps-muted">{clarity && !clarity.error ? t("Distinct users: {count}", {count: formatCompact(clarity.distinct_users, locale)}) : t("Connect the Clarity Data Export API.")}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Active time")}</h3>
          <div className="ps-pd-kpi-big">{clarity && !clarity.error ? formatDuration(clarity.active_time_sec, locale) : "—"}</div>
          <p className="ps-muted">{clarity && !clarity.error ? t("Average scroll depth: {depth}", {depth: pct(clarity.avg_scroll_depth)}) : t("Engagement and scroll depth")}</p>
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Bing impressions, last {days} days", {days})}</h3>
          <div className="ps-pd-kpi-big">{bing && !bing.error ? formatCompact(bing.impressions.current, locale) : "—"}</div>
          <p className="ps-muted">{bing && !bing.error ? t("Clicks: {count}", {count: formatCompact(bing.clicks.current, locale)}) : t("Connect the Bing Webmaster API.")}</p>
          {bing && !bing.error && <DeltaBadge change={bing.impressions.change}/>}
        </div>
        <div className="ps-pd-kpi-card">
          <h3>{t("Visitor consent acceptance")}</h3>
          <div className="ps-pd-kpi-big">{data.first_party.consent_total > 0 ? pct(data.first_party.consent_accept_rate) : "—"}</div>
          <p className="ps-muted">{t("Analytics allowed in {accepted} of {total} choices", {accepted: data.first_party.consent_accepted, total: data.first_party.consent_total})}</p>
        </div>
      </div>

      {clarity && !clarity.error && clarity.ux_signals?.length > 0 && <PostBox title={t("UX friction signals")} className="ps-pd-box">
        <div className="ps-pd-vitals-grid">
          {clarity.ux_signals.map(sig => <div key={sig.key} className={`ps-pd-vital ${sig.session_rate > 10 ? "is-poor" : sig.session_rate > 4 ? "is-needs-improvement" : "is-good"}`}>
            <span className="ps-pd-vital-label">{sig.key in signalLabels ? t(signalLabels[sig.key as keyof typeof signalLabels]) : sig.label}</span>
            <strong>{formatCompact(sig.count, locale)}</strong>
            <span className="ps-muted">{t("{share} of sessions", {share: pct(sig.session_rate)})}</span>
          </div>)}
        </div>
        <p className="ps-an-note">
          {t("Clarity reports cover the last {days} days and are cached for 6 hours, because Clarity allows 10 requests a day.", {days: clarity.days})}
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
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Pages per session")}</p><p className="ps-an-tile-value">{decimal(clarity.pages_per_session, 2)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Active time")}</p><p className="ps-an-tile-value">{formatDuration(clarity.active_time_sec, locale)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Avg scroll depth")}</p><p className="ps-an-tile-value">{pct(clarity.avg_scroll_depth)}</p></div>
        </div>
        <div className="ps-an-columns">
          <PostBox title={t("Top pages")} className="ps-an-box">
            {clarity.top_pages?.length ? <table className="ps-an-table">
              <thead><tr><th>{t("Address")}</th><th className="ps-an-number">{t("Visits")}</th></tr></thead>
              <tbody>{clarity.top_pages.map(p => <tr key={p.path}><td className="ps-an-path" lang="en">{p.path}</td><td className="ps-an-number">{formatCompact(p.views, locale)}</td></tr>)}</tbody>
            </table> : <p className="ps-an-empty">{t("Clarity returned no popular pages.")}</p>}
          </PostBox>
          <PostBox title={t("Audience breakdown")} className="ps-an-box">
            <DonutBreakdown locale={locale} tabs={[
              {key: "devices", label: t("Devices"), items: clarity.devices ?? []},
              {key: "countries", label: t("Locations"), items: clarity.countries ?? []},
              {key: "browsers", label: t("Browsers"), items: clarity.browsers ?? []},
              {key: "os", label: t("Operating systems"), items: clarity.operating_systems ?? []},
            ]}/>
          </PostBox>
        </div>
      </> : <Notice tone="info">{t("Add your Microsoft Clarity Data Export API token to see Clarity sessions, scroll depth and friction reports.")}{" "}<button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button></Notice>}
    </>}

    {data && tab === "bing" && <>
      {bing && !bing.error ? <>
        <div className="ps-an-tiles">
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Impressions")}</p><p className="ps-an-tile-value">{formatCompact(bing.impressions.current, locale)}</p><p className="ps-an-tile-detail"><DeltaBadge change={bing.impressions.change}/></p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Clicks")}</p><p className="ps-an-tile-value">{formatCompact(bing.clicks.current, locale)}</p><p className="ps-an-tile-detail"><DeltaBadge change={bing.clicks.change}/></p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Average CTR")}</p><p className="ps-an-tile-value">{pct(bing.ctr.current)}</p></div>
          <div className="ps-an-tile"><p className="ps-an-tile-label">{t("Indexed pages")}</p><p className="ps-an-tile-value">{formatCompact(bing.indexed_pages, locale)}</p><p className="ps-an-tile-detail">{t("Crawl errors: {count}", {count: bing.crawl_errors})}</p></div>
        </div>
        <PostBox title={t("Bing Webmaster Tools")} className="ps-pd-box">
          <TrendLineChart series={bing.series} label={t("Impressions")} color="#0a7ab8" locale={locale}/>
        </PostBox>
        <div className="ps-an-columns">
          <PostBox title={t("Top search queries")} className="ps-an-box">
            {bing.top_queries?.length ? <table className="ps-an-table">
              <thead><tr><th>{t("Query")}</th><th className="ps-an-number">{t("Clicks")}</th><th className="ps-an-number">{t("Impressions")}</th><th className="ps-an-number">{t("Position")}</th></tr></thead>
              <tbody>{bing.top_queries.map(q => <tr key={q.query}>
                <td>{q.query}</td>
                <td className="ps-an-number">{formatCompact(q.clicks, locale)}</td>
                <td className="ps-an-number">{formatCompact(q.impressions, locale)}</td>
                <td className="ps-an-number">{decimal(q.position)}</td>
              </tr>)}</tbody>
            </table> : <p className="ps-an-empty">{t("No Bing search queries yet.")}</p>}
          </PostBox>
          <PostBox title={t("Top pages in Search")} className="ps-an-box">
            {bing.top_pages?.length ? <table className="ps-an-table">
              <thead><tr><th>{t("Address")}</th><th className="ps-an-number">{t("Clicks")}</th><th className="ps-an-number">{t("Impressions")}</th></tr></thead>
              <tbody>{bing.top_pages.map(p => <tr key={p.path}>
                <td className="ps-an-path" lang="en">{p.path}</td>
                <td className="ps-an-number">{formatCompact(p.clicks ?? 0, locale)}</td>
                <td className="ps-an-number">{formatCompact(p.impressions ?? 0, locale)}</td>
              </tr>)}</tbody>
            </table> : <p className="ps-an-empty">{t("No Bing page statistics yet.")}</p>}
          </PostBox>
        </div>
      </> : <Notice tone="info">{t("Add your Bing Webmaster Tools API key to see Bing search queries, impressions and crawl health.")}{" "}<button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button></Notice>}
    </>}

    {data && tab === "services" && <div className="ps-pd-services-stack">
      {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
      <PostBox title={t("Microsoft tags on this site")}>
        {data.connection.linked_services?.length ? <ul className="ps-pd-tag-list">
          {data.connection.linked_services.map(tag => <li key={tag.id}>
            <strong>{tag.name}</strong>
            <code lang="en">{tag.tag_id || "—"}</code>
            <span className={`ps-consent-chip ${tag.enabled && tagsRun ? "is-on" : "is-off"}`}>{tag.enabled && tagsRun ? t("Enabled") : t("Paused")}</span>
          </li>)}
        </ul> : <p className="ps-muted">{t("No Microsoft tags declared yet.")}</p>}
      </PostBox>
      {canManage && <PostBox title={t("Microsoft API credentials")}>
        <FormTable>
          <FormTableRow label={t("Clarity Data Export API token")} description={data.connection.has_secrets.clarity_api_token
            ? t("A token is stored. Leave blank to keep it. Generate one in Microsoft Clarity › Settings › Data Export.")
            : t("Generate a token in Microsoft Clarity › Settings › Data Export.")}>
            {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={clarityToken} onChange={e => setClarityToken(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label={t("Bing Webmaster site address")}>
            {control => <input {...control} className="form-control" lang="en" value={bingSiteURL} placeholder={session.public_origin || "https://example.com/"} onChange={e => setBingSiteURL(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label={t("Bing Webmaster API key")} description={data.connection.has_secrets.bing_api_key
            ? t("An API key is stored. Leave blank to keep it. It is in Bing Webmaster Tools › Settings › API Access.")
            : t("Generate an API key in Bing Webmaster Tools › Settings › API Access.")}>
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
