import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {readBrowserExclusion, readSetting, saveBrowserExclusion, saveSetting} from "./analytics-api";
import type {BrowserExclusionStatus, CollectionSetting} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";

type Outcome = {saved: true} | {saved: false; error: unknown};

function hasIPToken(raw: string, ip: string): boolean {
  if (!ip) return false;
  return raw.split(/[\s,]+/).some(token => token.trim() === ip);
}

// Analytics › Settings (operators): whether the public server counts missing pages for the 404
// report, on by default, and which IP addresses or browsers are excluded from statistics, 404
// counts and optional vendor tags. Changes reach every serving process within 15 seconds.
export function AnalyticsSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(analyticsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [saved, setSaved] = useState<CollectionSetting>();
  const [monitor, setMonitor] = useState(true);
  const [excludedIPs, setExcludedIPs] = useState("");
  const [browserStatus, setBrowserStatus] = useState<BrowserExclusionStatus>();
  const [browserPending, setBrowserPending] = useState(false);
  const [browserError, setBrowserError] = useState<unknown>();
  const [failed, setFailed] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>();
  const dirty = saved !== undefined && (monitor !== saved.not_found_monitor || excludedIPs !== (saved.excluded_ips ?? ""));

  useEffect(() => {
    const request = new AbortController();
    setFailed(undefined);
    readSetting(request.signal).then(setting => {
      if (request.signal.aborted) return;
      setSaved(setting);
      setMonitor(setting.not_found_monitor);
      setExcludedIPs(setting.excluded_ips ?? "");
    }, error => { if (!request.signal.aborted) setFailed(error); });
    readBrowserExclusion(request.signal).then(status => {
      if (!request.signal.aborted) setBrowserStatus(status);
    }, () => { /* Non-fatal if unavailable. */ });
    return () => request.abort();
  }, [attempt]);
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => () => onDirty(false), [onDirty]);

  const save = async () => {
    if (!saved) return;
    setPending(true);
    onBusy(true);
    setOutcome(undefined);
    try {
      const next = await saveSetting(monitor, excludedIPs, saved.version);
      setSaved(next);
      setMonitor(next.not_found_monitor);
      setExcludedIPs(next.excluded_ips ?? "");
      setOutcome({saved: true});
      readBrowserExclusion().then(setBrowserStatus, () => { /* Keep prior status if refresh fails. */ });
    } catch (error) {
      setOutcome({saved: false, error});
      if (error instanceof APIError && error.status === 409) setAttempt(value => value + 1);
    } finally {
      setPending(false);
      onBusy(false);
    }
  };

  const toggleBrowserExclusion = async (excluded: boolean) => {
    setBrowserPending(true);
    setBrowserError(undefined);
    try {
      const next = await saveBrowserExclusion(excluded);
      setBrowserStatus(next);
    } catch (error) {
      setBrowserError(error);
    } finally {
      setBrowserPending(false);
    }
  };

  const addCurrentIP = () => {
    const ip = browserStatus?.client_address;
    if (!ip || hasIPToken(excludedIPs, ip)) return;
    const trimmed = excludedIPs.trim();
    setExcludedIPs(trimmed ? `${trimmed}\n${ip}` : ip);
  };

  const conflict = outcome && !outcome.saved && outcome.error instanceof APIError && outcome.error.status === 409;
  const currentIP = browserStatus?.client_address ?? "";
  const currentIPListed = hasIPToken(excludedIPs, currentIP);

  return <main id="main" className="ps-main ps-analytics ps-analytics-settings" lang={locale}>
    <ScreenHeader title={t("Analytics settings")}>
      {outcome?.saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setOutcome(undefined)}>{t("Settings saved.")}</Notice>}
      {conflict && <Notice tone="warning">{t("The setting changed elsewhere and was reloaded. Choose again and save.")}</Notice>}
      {outcome && !outcome.saved && !conflict && <Notice tone="error">{t("Could not save the setting.")} <span lang="en">{errorText(outcome.error)}</span></Notice>}
      {failed !== undefined && <Notice tone="error">
        <p>{t("Could not load the setting.")} <span lang="en">{errorText(failed)}</span></p>
        <button type="button" className="rc-button" onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </Notice>}
    </ScreenHeader>
    {!saved && failed === undefined && <p role="status">{t("Loading settings…")}</p>}
    {saved && <form onSubmit={event => { event.preventDefault(); if (dirty) void save(); }}>
      <FormTable>
        <FormTableRow label={t("Statistics")}>
          {() => <p className="ps-settings-fact">{t("Article views and site searches are counted while the Analytics module is on. Turning it off in Settings › Modules keeps the statistics already counted.")}</p>}
        </FormTableRow>
        <FormTableRow label={t("404 monitor")} description={t("Missing public pages are counted per path for 30 days, bots included, so you see which old addresses still get requests. Changes reach every server within 15 seconds.")}>
          {control => <label className="ps-an-switch">
            <input {...control} type="checkbox" className="form-check-input" checked={monitor} disabled={pending}
              onChange={event => setMonitor(event.target.checked)}/>
            {t("Count missing pages for the 404 report")}
          </label>}
        </FormTableRow>
        <FormTableRow label={t("Excluded IP addresses")} description={t("One IPv4/IPv6 address or CIDR range per line. Matching requests skip first-party statistics, 404 counts, anonymous HTML caching and optional vendor tags (GA4, Clarity, Cloudflare). Changes reach every server within 15 seconds.")}>
          {control => <div>
            <textarea {...control} className="form-control" rows={4} style={{maxWidth: "28rem", fontFamily: "monospace"}}
              lang="en" placeholder={"203.0.113.10\n2001:db8::/32"} value={excludedIPs} disabled={pending}
              onChange={event => setExcludedIPs(event.target.value)}/>
            {currentIP && <div style={{display: "flex", gap: "0.75rem", marginTop: "0.5rem", alignItems: "center", flexWrap: "wrap"}}>
              <button type="button" className="rc-button" disabled={pending || currentIPListed} onClick={addCurrentIP}>
                {t("Add my current IP ({ip})", {ip: currentIP})}
              </button>
              <span className="ps-settings-fact">
                {browserStatus?.client_ip_excluded
                  ? t("Your current IP ({ip}) is excluded.", {ip: currentIP})
                  : t("Your current IP: {ip}", {ip: currentIP})}
              </span>
            </div>}
            {browserStatus?.env_excluded_ips && <p className="ps-settings-fact" style={{marginTop: "0.5rem"}}>
              {t("Server-wide exclusions (PRESSPROUT_ANALYTICS_EXCLUDE_IPS):")} <code lang="en">{browserStatus.env_excluded_ips.replace(/\n/g, ", ")}</code>
            </p>}
          </div>}
        </FormTableRow>
        <FormTableRow label={t("Exclude this browser")} description={t("Sets a long-lived first-party cookie in this browser so your visits stay excluded even after signing out or when your IP address changes.")}>
          {control => <div>
            <label className="ps-an-switch">
              <input {...control} type="checkbox" className="form-check-input" checked={browserStatus?.excluded ?? false}
                disabled={!browserStatus || browserPending}
                onChange={event => void toggleBrowserExclusion(event.target.checked)}/>
              {t("Do not count visits from this browser")}
            </label>
            {browserStatus?.excluded && <p className="ps-settings-fact" style={{marginTop: "0.35rem"}}>
              {t("This browser carries the exclusion cookie ({cookie}).", {cookie: browserStatus.cookie_name})}
            </p>}
            {browserStatus && !browserStatus.shared_origin && <p className="ps-settings-fact" style={{marginTop: "0.35rem"}}>
              {t("The Desk runs on a separate host from the public site, so this cookie applies only to the Desk origin. Use Excluded IP addresses for the public site.")}
            </p>}
            {browserError !== undefined && <p className="ps-settings-fact" role="alert" style={{marginTop: "0.35rem"}}>
              {t("Could not update browser exclusion.")} <span lang="en">{errorText(browserError)}</span>
            </p>}
          </div>}
        </FormTableRow>
        <FormTableRow label={t("What is counted")}>
          {() => <ul className="ps-an-facts-list">
            <li>{t("Views of published articles and listing pages per day and language, including pages served from the cache. Days follow the site time zone.")}</li>
            <li>{t("The host name of the referring site, such as news.example.org.")}</li>
            <li>{t("Site search terms, kept for 90 days and shown from 3 searches.")}</li>
            <li>{t("Daily totals, kept for two years.")}</li>
          </ul>}
        </FormTableRow>
        <FormTableRow label={t("Never stored")}>
          {() => <ul className="ps-an-facts-list">
            <li>{t("IP addresses, browsers and devices, cookies or visitor identifiers.")}</li>
            <li>{t("Full referring addresses, query strings and campaign parameters.")}</li>
            <li>{t("Search terms with an @ sign or six or more digits in a row.")}</li>
            <li>{t("Anything from bots, prefetches, previews, or visitors who send Do Not Track or Global Privacy Control.")}</li>
            <li>{t("Visits from signed-in staff, excluded IP addresses or excluded browsers.")}</li>
          </ul>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty}>{t("Save changes")}</button>
      </FormActions>
    </form>}
  </main>;
}
