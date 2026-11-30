import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {readSetting, saveSetting} from "./analytics-api";
import type {CollectionSetting} from "./analytics-api";
import {analyticsMessages} from "./analytics-messages";

type Outcome = {saved: true} | {saved: false; error: unknown};

// Analytics › Settings (operators): whether the public server counts views and searches, and
// whether it counts missing pages for the 404 report. Both are on by default and save together; the change reaches every serving process within 15 seconds. What is counted, and what
// never is, is listed beside the switch.
export function AnalyticsSettings({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(analyticsMessages);
  const {locale} = useDeskLanguage();
  const labels = useAdminPatternLabels();
  const [saved, setSaved] = useState<CollectionSetting>();
  const [enabled, setEnabled] = useState(true);
  const [monitor, setMonitor] = useState(true);
  const [failed, setFailed] = useState<unknown>();
  const [attempt, setAttempt] = useState(0);
  const [pending, setPending] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>();
  const dirty = saved !== undefined && (enabled !== saved.enabled || monitor !== saved.not_found_monitor);

  useEffect(() => {
    const request = new AbortController();
    setFailed(undefined);
    readSetting(request.signal).then(setting => {
      if (request.signal.aborted) return;
      setSaved(setting);
      setEnabled(setting.enabled);
      setMonitor(setting.not_found_monitor);
    }, error => { if (!request.signal.aborted) setFailed(error); });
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
      const next = await saveSetting(enabled, monitor, saved.version);
      setSaved(next);
      setEnabled(next.enabled);
      setMonitor(next.not_found_monitor);
      setOutcome({saved: true});
    } catch (error) {
      setOutcome({saved: false, error});
      if (error instanceof APIError && error.status === 409) setAttempt(value => value + 1);
    } finally {
      setPending(false);
      onBusy(false);
    }
  };
  const conflict = outcome && !outcome.saved && outcome.error instanceof APIError && outcome.error.status === 409;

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
        <FormTableRow label={t("Statistics")} description={t("Changes reach every server within 15 seconds. Turning collection off keeps the statistics already counted.")}>
          {control => <label className="ps-an-switch">
            <input {...control} type="checkbox" className="form-check-input" checked={enabled} disabled={pending}
              onChange={event => setEnabled(event.target.checked)}/>
            {t("Count article views and site searches")}
          </label>}
        </FormTableRow>
        <FormTableRow label={t("404 monitor")} description={t("Missing public pages are counted per path for 30 days. Changes reach every server within 15 seconds.")}>
          {control => <label className="ps-an-switch">
            <input {...control} type="checkbox" className="form-check-input" checked={monitor} disabled={pending}
              onChange={event => setMonitor(event.target.checked)}/>
            {t("Count missing pages for the 404 report")}
          </label>}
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
          </ul>}
        </FormTableRow>
      </FormTable>
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={pending || !dirty}>{t("Save changes")}</button>
      </FormActions>
    </form>}
  </main>;
}
