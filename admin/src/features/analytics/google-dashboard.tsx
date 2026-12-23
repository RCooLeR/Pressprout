import {useEffect, useRef, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, can, errorText, type Session} from "../../api";
import {moduleOn} from "../../desk/modules";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {
  deleteProviderConnection,
  discoverGoogleProperties,
  managesVisitorTags,
  readGoogleDashboard,
  runGooglePageSpeed,
  saveProviderConnection,
  startGoogleOAuth,
  type GoogleDashboardData,
  type GoogleDiscoveryResult,
  type PageSpeedReport,
  type PageSpeedStrategyReport,
} from "./provider-api";
import {providerMessages} from "./provider-messages";
import {DeltaBadge, DonutBreakdown, formatCompact, formatDuration, formatPercent, ScoreGauge, TrendLineChart} from "./ui/provider-charts";

type GoogleTab = "metrics" | "traffic" | "content" | "speed" | "services";
type MeasurementSetting = {enabled: boolean; measurement_id: string; version: number; default_article_slot: "present" | "missing" | "unknown"};

export function GoogleDashboard({session, refreshSession}: {session: Session; refreshSession: () => Promise<void>}) {
  const t = useMessages(providerMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const canManage = can(session, "settings");
  const managesTags = managesVisitorTags(session);
  const tagsRun = moduleOn(session, "consent");
  const pct = (value: number) => formatPercent(value, locale);
  const decimal = (value: number) => new Intl.NumberFormat(locale, {maximumFractionDigits: 1}).format(value);

  const [tab, setTab] = useState<GoogleTab>(() => {
    const raw = window.location.hash.replace(/^#google-/, "") as GoogleTab;
    return raw === "traffic" || raw === "content" || raw === "speed" || raw === "services" ? raw : "metrics";
  });
  const selectTab = (next: GoogleTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#google-${next}`);
  };

  const [days, setDays] = useState<7 | 28 | 90>(28);
  const [data, setData] = useState<GoogleDashboardData>();
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>();

  // PageSpeed on-demand state
  const [psStrategy, setPsStrategy] = useState<"mobile" | "desktop">("mobile");
  const [psURL, setPsURL] = useState(session.public_origin || "");
  const [psRunning, setPsRunning] = useState(false);
  const [psOverride, setPsOverride] = useState<PageSpeedReport>();
  const [psError, setPsError] = useState<string>();

  // Connected services & Auth wizard state
  const [authMode, setAuthMode] = useState<"oauth" | "service_account">("oauth");
  const [clientID, setClientID] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [saJSON, setSaJSON] = useState("");
  const [ga4PropertyID, setGA4PropertyID] = useState("");
  const [ga4PropertyName, setGA4PropertyName] = useState("");
  const [gscSite, setGscSite] = useState("");
  const [psiEnabled, setPsiEnabled] = useState(true);
  const [psiKey, setPsiKey] = useState("");
  const [savingConn, setSavingConn] = useState(false);
  const [connNotice, setConnNotice] = useState<{tone: "success" | "error"; text: string}>();
  const [discovering, setDiscovering] = useState(false);
  const [discovered, setDiscovered] = useState<GoogleDiscoveryResult>();

  // Inline GA4 measurement setting
  const [gaSaved, setGASaved] = useState<MeasurementSetting>();
  const [gaEnabled, setGAEnabled] = useState(false);
  const [gaID, setGAID] = useState("");
  const [gaSaving, setGASaving] = useState(false);

  const oauthParams = new URLSearchParams(window.location.search);
  const oauthConnected = oauthParams.get("connected") === "1";
  const oauthError = oauthParams.get("oauth_error");
  const redirectURI = `${window.location.origin}/api/v1/analytics/integrations/google/oauth/callback`;

  const activeReport = useRef<AbortController | null>(null);
  const initialized = useRef(false);
  const range = useRef(days);
  const load = (force = false) => {
    activeReport.current?.abort();
    const controller = new AbortController();
    activeReport.current = controller;
    setRefreshing(force);
    setLoading(!force);
    setError(undefined);
    readGoogleDashboard(range.current, force, controller.signal).then(res => {
      if (controller.signal.aborted) return;
      setData(res);
      setError(undefined);
      if (initialized.current) return;
      initialized.current = true;
      const cfg = res.connection.config;
      setAuthMode(cfg.auth_mode === "service_account" ? "service_account" : "oauth");
      setClientID(String(cfg.oauth_client_id ?? ""));
      setGA4PropertyID(String(cfg.ga4_property_id ?? ""));
      setGA4PropertyName(String(cfg.ga4_property_name ?? ""));
      setGscSite(String(cfg.search_console_site ?? ""));
      setPsiEnabled(cfg.pagespeed_enabled !== false);
      setPsOverride(undefined);
      setPsURL(String(cfg.pagespeed_url || session.public_origin || ""));
    }, err => {
      if (!controller.signal.aborted) setError(err);
    }).finally(() => {
      if (!controller.signal.aborted) { setLoading(false); setRefreshing(false); }
    });
  };

  useEffect(() => {
    range.current = days;
    load();
    return () => activeReport.current?.abort();
  }, [days]);
  useEffect(() => {
    if (!managesTags) return;
    const controller = new AbortController();
    api<MeasurementSetting>("/measurement/settings", "GET", undefined, undefined, controller.signal).then(m => {
      if (!controller.signal.aborted) { setGASaved(m); setGAEnabled(m.enabled); setGAID(m.measurement_id); }
    }, () => {});
    return () => controller.abort();
  }, [managesTags]);

  const saveGoogleConn = async (startOAuthAfter = false) => {
    if (!data || savingConn) return;
    setSavingConn(true);
    setConnNotice(undefined);
    try {
      const secrets: Record<string, string> = {};
      if (clientSecret.trim()) secrets.oauth_client_secret = clientSecret.trim();
      if (saJSON.trim()) secrets.service_account_json = saJSON.trim();
      if (psiKey.trim()) secrets.pagespeed_api_key = psiKey.trim();
      await saveProviderConnection("google", data.connection.version, {
        enabled: true,
        config: {
          auth_mode: authMode,
          oauth_client_id: clientID.trim(),
          ga4_property_id: ga4PropertyID.trim(),
          ga4_property_name: ga4PropertyName.trim(),
          search_console_enabled: Boolean(gscSite.trim()),
          search_console_site: gscSite.trim(),
          pagespeed_enabled: psiEnabled,
        },
        ...(Object.keys(secrets).length ? {secrets} : {}),
      });
      setClientSecret("");
      setSaJSON("");
      setPsiKey("");
      if (startOAuthAfter) {
        const res = await startGoogleOAuth();
        window.location.assign(res.auth_url);
        return;
      }
      setConnNotice({tone: "success", text: t("Connection saved.")});
      load(true);
      await refreshSession();
    } catch (problem) {
      setConnNotice({tone: "error", text: errorText(problem)});
    } finally {
      setSavingConn(false);
    }
  };

  const disconnectGoogle = async () => {
    if (savingConn || !window.confirm(t("Disconnect Google and remove saved credentials and cached reports? Measurement tags on this site will stay in place."))) return;
    setSavingConn(true);
    setConnNotice(undefined);
    try {
      await deleteProviderConnection("google");
      initialized.current = false;
      setData(undefined);
      setClientSecret("");
      setSaJSON("");
      setPsiKey("");
      setDiscovered(undefined);
      setPsError(undefined);
      setConnNotice({tone: "success", text: t("Google disconnected.")});
      load();
      await refreshSession();
    } catch (problem) {
      setConnNotice({tone: "error", text: errorText(problem)});
    } finally {
      setSavingConn(false);
    }
  };

  const runDiscover = async () => {
    setDiscovering(true);
    setConnNotice(undefined);
    try {
      const res = await discoverGoogleProperties();
      setDiscovered(res);
      if (!ga4PropertyID && res.properties[0]) {
        setGA4PropertyID(res.properties[0].property_id);
        setGA4PropertyName(res.properties[0].display_name);
      }
      if (!gscSite && res.sites[0]) {
        setGscSite(res.sites[0].site_url);
      }
    } catch (problem) {
      setConnNotice({tone: "error", text: errorText(problem)});
    } finally {
      setDiscovering(false);
    }
  };

  const triggerPageSpeed = async () => {
    setPsRunning(true);
    setPsError(undefined);
    try {
      const res = await runGooglePageSpeed(psURL.trim() || undefined);
      setPsOverride(res);
    } catch (problem) {
      setPsError(errorText(problem));
    } finally {
      setPsRunning(false);
    }
  };

  const saveGA4Tag = async () => {
    if (!gaSaved || gaSaving) return;
    setGASaving(true);
    setConnNotice(undefined);
    try {
      const next = await api<MeasurementSetting>("/measurement/settings", "PUT", {enabled: gaEnabled, measurement_id: gaID.trim()}, gaSaved.version);
      setGASaved(next); setGAEnabled(next.enabled); setGAID(next.measurement_id);
      setConnNotice({tone: "success", text: t("Google Analytics 4 tag saved.")});
      load(false);
      await refreshSession();
    } catch (problem) {
      setConnNotice({tone: "error", text: errorText(problem)});
    } finally {
      setGASaving(false);
    }
  };

  const ga4 = data?.ga4;
  const gsc = data?.search_console;
  const ps = [psOverride, data?.pagespeed].find(report => report?.url === psURL.trim());
  const activePS: PageSpeedStrategyReport | undefined = psStrategy === "mobile" ? ps?.mobile : ps?.desktop;
  const connected = Boolean(data?.connection.connected);
  const connectedEmail = String(data?.connection.config.connected_email ?? "");
  // A saved connection whose API calls fail (403, revoked access) is not a working connection.
  const connectionFailing = connected && Boolean(data?.auth_failed || ga4?.error || gsc?.error);
  const connectionLabel = !connected ? t("Not connected") : connectionFailing ? t("Connected with errors") : t("Connected");

  return <main id="main" className="ps-main ps-provider-dash" lang={locale}>
    <ScreenHeader
      title={<span className="ps-pd-title"><span className="ps-consent-logo" aria-hidden="true" style={{background: "#e8f0fe", color: "#1a73e8"}}>G</span> {t("Google")}</span>}
      actions={<div className="ps-pd-actions">
        <select className="form-select ps-pd-range" aria-label={t("Date range")} value={days} onChange={e => setDays(Number(e.target.value) as 7 | 28 | 90)}>
          <option value={7}>{t("Last 7 days")}</option>
          <option value={28}>{t("Last 28 days")}</option>
          <option value={90}>{t("Last 90 days")}</option>
        </select>
        <button type="button" className="rc-button" disabled={loading || refreshing} onClick={() => load(true)}>
          {refreshing ? t("Refreshing…") : t("Refresh data")}
        </button>
        {managesTags && <a className="rc-button" href={deskHref("analytics/consent")}>{t("Manage services")}</a>}
      </div>}
    >
      {oauthConnected && connected && !data?.auth_failed && <Notice tone="success" dismissLabel={labels.dismiss}>{t("Google account connected. Choose “Discover properties & sites” below to pick your GA4 property and Search Console site.")}</Notice>}
      {oauthError && <Notice tone="error">{t("Google sign-in failed:")} <code lang="en">{oauthError}</code></Notice>}
      {data && (error !== undefined || data.days !== days) && <Notice tone="warning">{t("Showing the previous report for {days} days.", {days: data.days})}</Notice>}
      {error !== undefined && <Notice tone="error">{t("Could not load dashboard.")} <span lang="en">{errorText(error)}</span>{" "}
        <button type="button" className="rc-button" onClick={() => load(false)}>{t("Retry")}</button></Notice>}
    </ScreenHeader>

    <div className="ps-pd-pills" role="tablist" aria-label={t("Dashboard sections")}>
      {([
        ["metrics", t("Key metrics")],
        ["traffic", t("Traffic")],
        ["content", t("Content")],
        ["speed", t("Speed")],
        ["services", t("Connected services")],
      ] as const).map(([key, label]) => <button key={key} type="button" role="tab" aria-selected={tab === key}
        className={`ps-pd-pill ${tab === key ? "is-active" : ""}`} onClick={() => selectTab(key)}>
        {label}
      </button>)}
      {data && <span className={`ps-pd-status-pill${connectionFailing ? " is-warn" : connected ? " is-on" : ""}`}
        title={connected && connectedEmail ? connectedEmail : undefined}>
        {connected && connectedEmail ? `${connectionLabel} · ${connectedEmail}` : connectionLabel}
      </span>}
    </div>

    {data?.auth_failed && <Notice tone="warning">
      {t("Google authentication failed.")}{" "}
      {canManage && tab !== "services" && <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Reconnect Google")}</button>}
    </Notice>}

    {loading && !data && <p role="status">{t("Loading dashboard…")}</p>}

    {data && tab === "metrics" && <>
      {!connected && tagsRun && <Notice tone="info">
        {t("Your Google tags are active on the site, and Pressprout tracks consent and Google referrals below. Connect your Google account to see full GA4 and Search Console reports.")}{" "}
        <button type="button" className="rc-button" onClick={() => selectTab("services")}>{t("Connected services")}</button>
      </Notice>}

      {ga4?.error && <Notice tone="warning">GA4 Data API: <span lang="en">{ga4.error}</span></Notice>}
      {gsc?.error && <Notice tone="warning">Search Console API: <span lang="en">{gsc.error}</span></Notice>}

      <section className="ps-pd-section">
        <div className="ps-pd-section-head">
          <h2>{t("Key metrics")}</h2>
          <p className="ps-muted">{t("Track progress toward your goals with GA4, Search Console and Pressprout consent data.")}</p>
        </div>

        <div className="ps-pd-kpi-grid">
          <div className="ps-pd-kpi-card">
            <h3>{t("Most popular content by pageviews")}</h3>
            {ga4?.top_content?.length
              ? <ul className="ps-pd-mini-list">{ga4.top_content.slice(0, 3).map(p => <li key={p.path}>
                <span className="ps-pd-ellipsis" title={p.title || p.path}>{p.title || p.path}</span>
                <strong>{formatCompact(p.views, locale)}</strong>
              </li>)}</ul>
              : <p className="ps-muted">{t("Connect a GA4 property to see top pages.")}</p>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("New visitors")}</h3>
            {ga4 && !ga4.error
              ? <>
                <div className="ps-pd-kpi-big">{formatCompact(ga4.new_visitors.current, locale)}</div>
                <p className="ps-muted">{t("{total} visitors in total", {total: formatCompact(ga4.visitors.current, locale)})}</p>
                <DeltaBadge change={ga4.new_visitors.change}/>
              </>
              : <p className="ps-muted">—</p>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Returning visitors")}</h3>
            {ga4 && !ga4.error
              ? <>
                <div className="ps-pd-kpi-big">{pct(ga4.returning_share)}</div>
                <p className="ps-muted">{t("Returning: {count}", {count: formatCompact(ga4.returning_visitors.current, locale)})}</p>
                <DeltaBadge change={ga4.returning_visitors.change}/>
              </>
              : <p className="ps-muted">—</p>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Top performing keywords")}</h3>
            {gsc?.top_queries?.length
              ? <ul className="ps-pd-mini-list">{gsc.top_queries.slice(0, 3).map(q => <li key={q.query}>
                <span className="ps-pd-ellipsis" title={q.query}>{q.query}</span>
                <strong>{t("CTR {rate}", {rate: pct(q.ctr)})}</strong>
              </li>)}</ul>
              : <p className="ps-muted">{t("Connect Search Console to see top search queries.")}</p>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Top traffic source")}</h3>
            {ga4?.top_traffic_source
              ? <>
                <div className="ps-pd-kpi-big is-text">{ga4.top_traffic_source.label}</div>
                <p className="ps-muted">{t("{share} of active users summed across channels", {share: pct(ga4.top_traffic_source.share)})}</p>
              </>
              : <>
                <div className="ps-pd-kpi-big">{data.first_party.referrals_unavailable ? "—" : formatCompact(data.first_party.referred_views, locale)}</div>
                <p className="ps-muted">{t("Google referrals recorded by this site, last {days} days", {days: data.days})}</p>
              </>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Most engaged traffic source")}</h3>
            {ga4?.most_engaged_source
              ? <>
                <div className="ps-pd-kpi-big is-text">{ga4.most_engaged_source.label}</div>
                <p className="ps-muted">{t("{share} of {sessions} engaged sessions", {share: pct(ga4.most_engaged_source.share), sessions: formatCompact(ga4.most_engaged_source.secondary ?? 0, locale)})}</p>
              </>
              : <p className="ps-muted">{t("Engagement rate: {rate}", {rate: ga4 ? pct(ga4.engagement_rate.current) : "—"})}</p>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Top converting traffic source")}</h3>
            {ga4?.top_converting_source
              ? <>
                <div className="ps-pd-kpi-big is-text">{ga4.top_converting_source.label}</div>
                <p className="ps-muted">{t("{share} of key events", {share: pct(ga4.top_converting_source.share)})}</p>
              </>
              : <>
                <div className="ps-pd-kpi-big">{ga4 ? formatCompact(ga4.key_events.current, locale) : "—"}</div>
                <p className="ps-muted">{t("Key events in this period")}</p>
              </>}
          </div>

          <div className="ps-pd-kpi-card">
            <h3>{t("Visitor consent acceptance")}</h3>
            <div className="ps-pd-kpi-big">{data.first_party.consent_total > 0 ? pct(data.first_party.consent_accept_rate) : "—"}</div>
            <p className="ps-muted">{t("Analytics allowed in {accepted} of {total} choices", {accepted: data.first_party.consent_accepted, total: data.first_party.consent_total})}</p>
          </div>
        </div>
      </section>

      {ga4 && !ga4.error && <PostBox title={t("Find out how your audience is growing")} className="ps-pd-box">
        <div className="ps-pd-audience-grid">
          <div className="ps-pd-audience-chart">
            <div className="ps-pd-headline">
              <span className="ps-muted">{t("All Visitors")}</span>
              <div className="ps-pd-headline-row">
                <strong>{formatCompact(ga4.visitors.current, locale)}</strong>
                <DeltaBadge change={ga4.visitors.change}/>
                <span className="ps-muted">{t("compared with the previous {days} days", {days: data.days})}</span>
              </div>
            </div>
            <TrendLineChart series={ga4.series} label={t("Visitors")} locale={locale}/>
          </div>
          <DonutBreakdown locale={locale} tabs={[
            {key: "channels", label: t("Channels"), items: ga4.channels},
            {key: "locations", label: t("Locations"), items: ga4.locations},
            {key: "devices", label: t("Devices"), items: ga4.devices},
          ]}/>
        </div>
      </PostBox>}

      {gsc && !gsc.error && <PostBox title={t("Search Console")} className="ps-pd-box">
        <div className="ps-an-tiles">
          <div className="ps-an-tile">
            <p className="ps-an-tile-label">{t("Impressions")}</p>
            <p className="ps-an-tile-value">{formatCompact(gsc.impressions.current, locale)}</p>
            <p className="ps-an-tile-detail"><DeltaBadge change={gsc.impressions.change}/></p>
          </div>
          <div className="ps-an-tile">
            <p className="ps-an-tile-label">{t("Clicks")}</p>
            <p className="ps-an-tile-value">{formatCompact(gsc.clicks.current, locale)}</p>
            <p className="ps-an-tile-detail"><DeltaBadge change={gsc.clicks.change}/></p>
          </div>
          <div className="ps-an-tile">
            <p className="ps-an-tile-label">{t("Average CTR")}</p>
            <p className="ps-an-tile-value">{pct(gsc.ctr.current)}</p>
            <p className="ps-an-tile-detail"><DeltaBadge change={gsc.ctr.change}/></p>
          </div>
          <div className="ps-an-tile">
            <p className="ps-an-tile-label">{t("Average position")}</p>
            <p className="ps-an-tile-value">{decimal(gsc.position.current)}</p>
            <p className="ps-an-tile-detail"><DeltaBadge change={gsc.position.change} inverse/></p>
          </div>
        </div>
        <TrendLineChart series={gsc.series} label={t("Impressions")} color="#3b6cb7" locale={locale}/>
      </PostBox>}

      {ga4?.visitor_groups && ga4.visitor_groups.length > 0 && <section className="ps-pd-section">
        <div className="ps-pd-section-head">
          <h2>{t("Understand how different visitor groups interact with your site")}</h2>
        </div>
        <div className="ps-pd-groups-grid">
          {ga4.visitor_groups.map(grp => <div key={grp.name} className="ps-pd-group-card">
            <h3>{grp.name}</h3>
            <div className="ps-pd-group-row">
              <div><strong>{formatCompact(grp.visitors.current, locale)}</strong><span>{t("Visitors")}</span></div>
              <DeltaBadge change={grp.visitors.change}/>
            </div>
            <div className="ps-pd-group-row">
              <div><strong>{Math.round(grp.visits_per_user.current * 100) / 100}</strong><span>{t("Visits per visitor")}</span></div>
              <DeltaBadge change={grp.visits_per_user.change}/>
            </div>
            <div className="ps-pd-group-row">
              <div><strong>{Math.round(grp.pages_per_visit.current * 100) / 100}</strong><span>{t("Pages per visit")}</span></div>
              <DeltaBadge change={grp.pages_per_visit.change}/>
            </div>
            <div className="ps-pd-group-row">
              <div><strong>{formatCompact(grp.pageviews.current, locale)}</strong><span>{t("{share} of all pageviews", {share: pct(grp.pageviews_share)})}</span></div>
              <DeltaBadge change={grp.pageviews.change}/>
            </div>
            {grp.top_cities && grp.top_cities.length > 0 && <div className="ps-pd-group-sub">
              <div className="ps-muted">{t("Cities with most visitors")}</div>
              <div className="ps-pd-city-row">{grp.top_cities.map(c => <div key={c.label}><strong>{c.label}</strong><span>{pct(c.share)}</span></div>)}</div>
            </div>}
            {grp.top_content && grp.top_content.length > 0 && <div className="ps-pd-group-sub">
              <div className="ps-muted">{t("Top content by pageviews")}</div>
              <ul className="ps-pd-mini-list">{grp.top_content.map(p => <li key={p.path}>
                <span className="ps-pd-ellipsis">{p.title || p.path}</span>
                <strong>{formatCompact(p.views, locale)}</strong>
              </li>)}</ul>
            </div>}
          </div>)}
        </div>
      </section>}
    </>}

    {data && tab === "traffic" && <div className="ps-an-columns">
      <PostBox title={t("Channels")} className="ps-an-box">
        {ga4?.channels?.length ? <table className="ps-an-table">
          <thead><tr><th>{t("Channel")}</th><th className="ps-an-number">{t("Users")}</th><th className="ps-an-number">{t("Share")}</th></tr></thead>
          <tbody>{ga4.channels.map(c => <tr key={c.label}><td>{c.label}</td><td className="ps-an-number">{formatCompact(c.value, locale)}</td><td className="ps-an-number">{pct(c.share)}</td></tr>)}</tbody>
        </table> : <p className="ps-an-empty">{t("Connect a GA4 property to see where visitors come from.")}</p>}
      </PostBox>
      <PostBox title={t("Top search queries")} className="ps-an-box">
        {gsc?.top_queries?.length ? <table className="ps-an-table">
          <thead><tr><th>{t("Query")}</th><th className="ps-an-number">{t("Clicks")}</th><th className="ps-an-number">{t("Impressions")}</th><th className="ps-an-number">{t("CTR")}</th><th className="ps-an-number">{t("Position")}</th></tr></thead>
          <tbody>{gsc.top_queries.map(q => <tr key={q.query}>
            <td>{q.query}</td>
            <td className="ps-an-number">{formatCompact(q.clicks, locale)}</td>
            <td className="ps-an-number">{formatCompact(q.impressions, locale)}</td>
            <td className="ps-an-number">{pct(q.ctr)}</td>
            <td className="ps-an-number">{decimal(q.position)}</td>
          </tr>)}</tbody>
        </table> : <p className="ps-an-empty">{t("Connect Search Console to see search queries.")}</p>}
      </PostBox>
      <PostBox title={t("First-party platform referrals")} className="ps-an-box">
        {data.first_party.referrals_unavailable ? <p>{t("Referral counts are unavailable.")}</p> : data.first_party.matched_hosts?.length ? <table className="ps-an-table">
          <thead><tr><th>{t("Host")}</th><th className="ps-an-number">{t("Views")}</th><th className="ps-an-number">{t("Share")}</th></tr></thead>
          <tbody>{data.first_party.matched_hosts.map(h => <tr key={h.label}>
            <td><code lang="en">{h.label}</code></td>
            <td className="ps-an-number">{formatCompact(h.value, locale)}</td>
            <td className="ps-an-number">{pct(h.share)}</td>
          </tr>)}</tbody>
        </table> : <p className="ps-an-empty">{t("This site recorded no Google referrals in this period.")}</p>}
      </PostBox>
    </div>}

    {data && tab === "content" && <div className="ps-an-columns">
      <PostBox title={t("Most popular content by pageviews")} className="ps-an-box">
        {ga4?.top_content?.length ? <table className="ps-an-table">
          <thead><tr><th>{t("Page")}</th><th className="ps-an-number">{t("Views")}</th><th className="ps-an-number">{t("Users")}</th><th className="ps-an-number">{t("Engaged")}</th></tr></thead>
          <tbody>{ga4.top_content.map(p => <tr key={p.path}>
            <td><strong>{p.title || p.path}</strong><span className="ps-an-row-note" lang="en">{p.path}</span></td>
            <td className="ps-an-number">{formatCompact(p.views, locale)}</td>
            <td className="ps-an-number">{formatCompact(p.users ?? 0, locale)}</td>
            <td className="ps-an-number">{pct(p.engagement_rate ?? 0)}</td>
          </tr>)}</tbody>
        </table> : <p className="ps-an-empty">{t("Connect a GA4 property to see top content.")}</p>}
      </PostBox>
      <PostBox title={t("Top pages in Search")} className="ps-an-box">
        {gsc?.top_pages?.length ? <table className="ps-an-table">
          <thead><tr><th>{t("Address")}</th><th className="ps-an-number">{t("Clicks")}</th><th className="ps-an-number">{t("Impressions")}</th><th className="ps-an-number">{t("Position")}</th></tr></thead>
          <tbody>{gsc.top_pages.map(p => <tr key={p.path}>
            <td className="ps-an-path" lang="en">{p.path}</td>
            <td className="ps-an-number">{formatCompact(p.clicks ?? 0, locale)}</td>
            <td className="ps-an-number">{formatCompact(p.impressions ?? 0, locale)}</td>
            <td className="ps-an-number">{decimal(p.position ?? 0)}</td>
          </tr>)}</tbody>
        </table> : <p className="ps-an-empty">{t("Connect Search Console to see top pages in Google Search.")}</p>}
      </PostBox>
    </div>}

    {data && tab === "speed" && <PostBox title={t("PageSpeed Insights & Core Web Vitals")} className="ps-pd-box">
      <div className="ps-pd-ps-toolbar">
        <input type="url" className="form-control" lang="en" aria-label={t("Address to test")} value={psURL} onChange={e => setPsURL(e.target.value)} placeholder={session.public_origin || "https://example.com"}/>
        <div className="ps-consent-segmented" role="group" aria-label={t("Device")}>
          <button type="button" className={psStrategy === "mobile" ? "is-active" : ""} onClick={() => setPsStrategy("mobile")}>{t("Mobile")}</button>
          <button type="button" className={psStrategy === "desktop" ? "is-active" : ""} onClick={() => setPsStrategy("desktop")}>{t("Desktop")}</button>
        </div>
        <button type="button" className="ps-primary btn btn-primary" disabled={psRunning || !psURL.trim()} onClick={() => void triggerPageSpeed()}>
          {psRunning ? t("Running test…") : t("Run PageSpeed test")}
        </button>
      </div>
      {psError && <Notice tone="error">{psError}</Notice>}
      {activePS?.error && <Notice tone="warning">{activePS.error}</Notice>}
      {activePS && !activePS.error ? <>
        <div className="ps-pd-gauges">
          <ScoreGauge label={t("Performance")} score={activePS.performance}/>
          <ScoreGauge label={t("Accessibility")} score={activePS.accessibility}/>
          <ScoreGauge label={t("Best Practices")} score={activePS.best_practices}/>
          <ScoreGauge label={t("SEO")} score={activePS.seo}/>
        </div>
        {activePS.vitals?.length > 0 && <>
          <h3>{t("Core Web Vitals")}</h3>
          <div className="ps-pd-vitals-grid">
            {activePS.vitals.map(v => <div key={v.id} className={`ps-pd-vital is-${v.rating}`}>
              <span className="ps-pd-vital-label">{v.label}</span>
              <strong>{v.display_value}</strong>
            </div>)}
          </div>
        </>}
        {activePS.opportunities?.length > 0 && <>
          <h3>{t("Opportunities & diagnostics")}</h3>
          <table className="ps-an-table">
            <thead><tr><th>{t("Audit")}</th><th className="ps-an-number">{t("Impact")}</th><th className="ps-an-number">{t("Score")}</th></tr></thead>
            <tbody>{activePS.opportunities.map(o => <tr key={o.id}>
              <td>{o.title}</td>
              <td className="ps-an-number">{o.display_value || "—"}</td>
              <td className="ps-an-number">{o.score}</td>
            </tr>)}</tbody>
          </table>
        </>}
      </> : <p className="ps-an-empty">{psURL ? t("Choose “Run PageSpeed test” to measure Core Web Vitals for {address}.", {address: psURL}) : t("Choose “Run PageSpeed test” to measure Core Web Vitals for your site.")}</p>}
    </PostBox>}

    {data && tab === "services" && <div className="ps-pd-services-stack">
      {connNotice && <Notice tone={connNotice.tone} dismissLabel={labels.dismiss} onDismiss={() => setConnNotice(undefined)}>{connNotice.text}</Notice>}

      <PostBox title={t("Google tags on this site")}>
        {data.connection.linked_services?.length ? <ul className="ps-pd-tag-list">
          {data.connection.linked_services.map(tag => <li key={tag.id}>
            <strong>{tag.name}</strong>
            <code lang="en">{tag.tag_id || "—"}</code>
            <span className={`ps-consent-chip ${tag.enabled && tagsRun ? "is-on" : "is-off"}`}>{tag.enabled && tagsRun ? t("Enabled") : t("Paused")}</span>
          </li>)}
        </ul> : <p className="ps-muted">{t("No Google tags declared yet.")}</p>}
        {managesTags && gaSaved && <FormTable>
          <FormTableRow label="Google Analytics 4">
            {control => <label className="ps-an-switch">
              <input {...control} type="checkbox" className="form-check-input" checked={gaEnabled} disabled={gaSaving} onChange={e => setGAEnabled(e.target.checked)}/>
              <span>{t("Enable Google Analytics 4 on eligible public pages")}</span>
            </label>}
          </FormTableRow>
          <FormTableRow label={t("Measurement ID")} description="G-XXXXXXXXXX">
            {control => <input {...control} className="form-control" lang="en" value={gaID} disabled={gaSaving} placeholder="G-XXXXXXXXXX" onChange={e => setGAID(e.target.value)}/>}
          </FormTableRow>
        </FormTable>}
        {managesTags && gaSaved && <FormActions>
          <button type="button" className="rc-button" disabled={gaSaving} onClick={() => void saveGA4Tag()}>{t("Save GA4 tag")}</button>
          <a className="rc-button" href={deskHref("analytics/consent")}>{t("Open services & consent")}</a>
        </FormActions>}
      </PostBox>

      {canManage && <PostBox title={t("Google API connection")}>
        <p className="ps-muted">{t("Connect Google APIs to pull live GA4, Search Console and PageSpeed Insights reports into this dashboard. Credentials are stored encrypted.")}</p>
        <div className="ps-consent-segmented" role="group" aria-label={t("Authentication method")}>
          <button type="button" className={authMode === "oauth" ? "is-active" : ""} onClick={() => setAuthMode("oauth")}>{t("OAuth 2.0 (Sign in with Google)")}</button>
          <button type="button" className={authMode === "service_account" ? "is-active" : ""} onClick={() => setAuthMode("service_account")}>{t("Service Account JSON")}</button>
        </div>

        <FormTable>
          {authMode === "oauth" ? <>
            <FormTableRow label={t("Authorized redirect URI")} description={t("Add this exact address to your Google Cloud OAuth 2.0 web client.")}>
              {() => <code className="ps-pd-code-block" lang="en">{redirectURI}</code>}
            </FormTableRow>
            <FormTableRow label={t("OAuth client ID")}>
              {control => <input {...control} className="form-control" lang="en" autoComplete="off" value={clientID} onChange={e => setClientID(e.target.value)} placeholder="xxxx.apps.googleusercontent.com"/>}
            </FormTableRow>
            <FormTableRow label={t("OAuth client secret")} description={data.connection.has_secrets.oauth_client_secret ? t("A client secret is stored. Leave blank to keep it.") : t("Paste your Google Cloud OAuth client secret.")}>
              {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={clientSecret} onChange={e => setClientSecret(e.target.value)}/>}
            </FormTableRow>
          </> : <FormTableRow label={t("Service Account JSON")} description={data.connection.has_secrets.service_account_json
            ? t("Stored ({email}). Give this address Viewer access in GA4 and Search Console.", {email: connectedEmail})
            : t("Paste the JSON key file from Google Cloud IAM › Service accounts, then give its client_email Viewer access in GA4 and Search Console.")}>
            {control => <textarea {...control} className="form-control" rows={5} lang="en" spellCheck={false} value={saJSON} onChange={e => setSaJSON(e.target.value)} placeholder='{"type": "service_account", "client_email": "...", "private_key": "..."}'/> }
          </FormTableRow>}

          <FormTableRow label={t("GA4 property ID")} description={t("The numeric GA4 property ID, such as 412345678. After connecting, use “Discover properties & sites” to pick it from a list.")}>
            {control => discovered?.properties?.length
              ? <select {...control} className="form-select" value={ga4PropertyID} onChange={e => {
                const chosen = discovered.properties.find(p => p.property_id === e.target.value);
                setGA4PropertyID(e.target.value);
                setGA4PropertyName(chosen?.display_name ?? "");
              }}>
                <option value="">{t("Select GA4 property…")}</option>
                {discovered.properties.map(p => <option key={p.property_id} value={p.property_id}>{p.display_name} ({p.property_id}){p.account_name ? ` — ${p.account_name}` : ""}</option>)}
              </select>
              : <input {...control} className="form-control" lang="en" value={ga4PropertyID} onChange={e => setGA4PropertyID(e.target.value)} placeholder="412345678"/>}
          </FormTableRow>

          <FormTableRow label={t("Search Console property")} description={t("The exact property, such as https://example.org/ or sc-domain:example.org.")}>
            {control => discovered?.sites?.length
              ? <select {...control} className="form-select" value={gscSite} onChange={e => setGscSite(e.target.value)}>
                <option value="">{t("Select Search Console property…")}</option>
                {discovered.sites.map(s => <option key={s.site_url} value={s.site_url}>{s.site_url} ({s.permission_level})</option>)}
              </select>
              : <input {...control} className="form-control" lang="en" value={gscSite} onChange={e => setGscSite(e.target.value)} placeholder={session.public_origin || "https://example.com/"}/>}
          </FormTableRow>

          <FormTableRow label={t("PageSpeed Insights API key (optional)")} description={data.connection.has_secrets.pagespeed_api_key ? t("API key stored.") : t("Optional. Raises the daily PageSpeed quota.")}>
            {control => <input {...control} type="password" className="form-control" lang="en" autoComplete="new-password" value={psiKey} onChange={e => setPsiKey(e.target.value)}/>}
          </FormTableRow>
        </FormTable>

        {discovered?.errors?.length ? <Notice tone="warning">{discovered.errors.join(" · ")}</Notice> : null}

        <FormActions>
          <button type="button" className="ps-primary btn btn-primary" disabled={savingConn} onClick={() => void saveGoogleConn(false)}>{t("Save connection")}</button>
          {authMode === "oauth" && <button type="button" className="rc-button" disabled={savingConn || !clientID.trim() || (!clientSecret.trim() && !data.connection.has_secrets.oauth_client_secret)} onClick={() => void saveGoogleConn(true)}>
            {t("Sign in with Google")}
          </button>}
          {connected && <button type="button" className="rc-button" disabled={savingConn || discovering} onClick={() => void runDiscover()}>
            {discovering ? t("Discovering…") : t("Discover properties & sites")}
          </button>}
          {connected && <button type="button" className="rc-button" disabled={savingConn || discovering || loading || refreshing || psRunning || gaSaving} onClick={() => void disconnectGoogle()}>
            {t("Disconnect Google")}
          </button>}
        </FormActions>
      </PostBox>}
    </div>}

    {ga4 && !ga4.error && tab === "metrics" && <p className="ps-an-note">
      {t("Average session duration: {duration}", {duration: formatDuration(ga4.avg_session_duration.current, locale)})} · {t("Engagement rate: {rate}", {rate: pct(ga4.engagement_rate.current)})}{ga4.cached ? ` · ${t("Cached")}` : ""}
    </p>}
  </main>;
}
