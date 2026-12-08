import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {geoipMessages} from "./geoip-messages";
import {checkGeoIP, deleteGeoIPLicenseKey, readGeoIP, saveGeoIP, saveGeoIPLicenseKey, type GeoIPResponse} from "./security-api";
import {RelativeTime, StatusPill, useNow} from "./ui/parts";

const EDITIONS = ["GeoLite2-City", "GeoIP2-City"];

export function GeoIPPanel() {
  const {locale} = useDeskLanguage();
  const t = useMessages(geoipMessages);
  const labels = useAdminPatternLabels();
  const now = useNow();
  const [data, setData] = useState<GeoIPResponse>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [notice, setNotice] = useState<{tone: "success" | "error" | "info"; text: string}>();

  const [autoUpdate, setAutoUpdate] = useState(false);
  const [accountID, setAccountID] = useState("");
  const [edition, setEdition] = useState("GeoLite2-City");
  const [intervalHours, setIntervalHours] = useState(6);
  const [licenseKeyInput, setLicenseKeyInput] = useState("");

  const intervals = [
    {hours: 6, label: t("Every 6 hours (recommended)")},
    {hours: 12, label: t("Every 12 hours")},
    {hours: 24, label: t("Every 24 hours")},
    {hours: 48, label: t("Every 48 hours")},
    {hours: 168, label: t("Every 7 days")},
  ];

  const applyResponse = (resp: GeoIPResponse) => {
    setData(resp);
    setAutoUpdate(resp.settings.auto_update);
    setAccountID(resp.settings.account_id);
    setEdition(resp.settings.edition || "GeoLite2-City");
    setIntervalHours(resp.settings.interval_hours || 6);
  };

  useEffect(() => {
    const controller = new AbortController();
    readGeoIP(controller.signal).then(resp => {
      if (!controller.signal.aborted) {
        applyResponse(resp);
        setLoading(false);
      }
    }, err => {
      if (!controller.signal.aborted) {
        setNotice({tone: "error", text: errorText(err)});
        setLoading(false);
      }
    });
    return () => controller.abort();
  }, []);

  const dirty = Boolean(data && (
    data.settings.auto_update !== autoUpdate ||
    data.settings.account_id !== accountID.trim() ||
    data.settings.edition !== edition ||
    data.settings.interval_hours !== intervalHours
  ));

  const onSave = async () => {
    if (!data || busy) return;
    setBusy(true);
    setNotice(undefined);
    try {
      const saved = await saveGeoIP({
        expected_version: data.settings.version,
        auto_update: autoUpdate,
        account_id: accountID.trim(),
        edition,
        interval_hours: intervalHours,
      });
      applyResponse(saved);
      setNotice({tone: "success", text: t("GeoIP settings saved.")});
    } catch (err) {
      setNotice({tone: "error", text: errorText(err)});
    } finally {
      setBusy(false);
    }
  };

  const onCheckNow = async () => {
    if (checking || busy) return;
    setChecking(true);
    setNotice(undefined);
    try {
      const resp = await checkGeoIP();
      applyResponse(resp);
      if (resp.error) {
        setNotice({tone: "error", text: resp.error});
      } else if (resp.updated) {
        setNotice({tone: "success", text: t("Downloaded and loaded a newer MaxMind GeoIP database.")});
      } else {
        setNotice({tone: "info", text: t("MaxMind GeoIP database is already up to date.")});
      }
    } catch (err) {
      setNotice({tone: "error", text: errorText(err)});
    } finally {
      setChecking(false);
    }
  };

  const onSaveLicenseKey = async () => {
    const trimmed = licenseKeyInput.trim();
    if (!trimmed || busy) return;
    setBusy(true);
    setNotice(undefined);
    try {
      const resp = await saveGeoIPLicenseKey(trimmed);
      applyResponse(resp);
      setLicenseKeyInput("");
      setNotice({tone: "success", text: t("MaxMind license key saved to private 0600 file.")});
    } catch (err) {
      setNotice({tone: "error", text: errorText(err)});
    } finally {
      setBusy(false);
    }
  };

  const onDeleteLicenseKey = async () => {
    if (busy) return;
    setBusy(true);
    setNotice(undefined);
    try {
      const resp = await deleteGeoIPLicenseKey();
      applyResponse(resp);
      setNotice({tone: "info", text: t("Managed MaxMind license key removed.")});
    } catch (err) {
      setNotice({tone: "error", text: errorText(err)});
    } finally {
      setBusy(false);
    }
  };

  const updater = data?.updater;
  const db = data?.database;
  const keyReady = Boolean(updater?.license_key_configured);

  return <PostBox title={t("MaxMind GeoIP geolocation")}>
    {loading && <p role="status">{t("Loading GeoIP status…")}</p>}
    {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}>{notice.text}</Notice>}
    {updater?.last_error && !notice && <Notice tone="error">{t("Last update check failed: {error}", {error: updater.last_error})}</Notice>}
    {data && <>
      {!db?.configured && <Notice tone="warning">
        {t("No GeoIP storage path is configured. Mount PRESSPROUT_PRIVATE_FILES_DIR or set PRESSPROUT_GEOIP_CITY_DB to enable offline geolocation.")}
      </Notice>}
      <dl className="ps-security-facts">
        <dt>{t("Database")}</dt>
        <dd>
          {db?.loaded
            ? <><StatusPill tone="ok">{t("Loaded")}</StatusPill>{" "}
                <span lang="en">{db.database_type || data.settings.edition}</span>
                {db.built_at && <> · <RelativeTime value={db.built_at} now={now} locale={locale}/></>}</>
            : <><StatusPill tone="neutral">{t("Not downloaded")}</StatusPill>{" "}
                {t("No local MMDB file is loaded yet.")}</>}
        </dd>
        <dt>{t("License key")}</dt>
        <dd>
          {data.license_key_source === "server_file" && <><StatusPill tone="ok">{t("Server secret file")}</StatusPill> {t("Loaded from PRESSPROUT_MAXMIND_LICENSE_KEY_FILE.")}</>}
          {data.license_key_source === "managed_file" && <><StatusPill tone="ok">{t("Saved in private file")}</StatusPill> {t("Stored as a 0600 file outside the database.")}</>}
          {data.license_key_source === "none" && <><StatusPill tone="warn">{t("Not configured")}</StatusPill> {t("Mount PRESSPROUT_MAXMIND_LICENSE_KEY_FILE or save a key below.")}</>}
        </dd>
        <dt>{t("Auto-update")}</dt>
        <dd>
          {updater?.enabled
            ? <><StatusPill tone="ok">{t("Active")}</StatusPill> {t("Checks via HEAD every {hours}h", {hours: String(Math.round(updater.interval_seconds / 3600))})}
                {updater.last_check && <> · <RelativeTime value={updater.last_check} now={now} locale={locale}/></>}
                {updater.next_check && <> · <RelativeTime value={updater.next_check} now={now} locale={locale}/></>}</>
            : <StatusPill tone="neutral">{t("Off")}</StatusPill>}
        </dd>
      </dl>

      <form onSubmit={e => { e.preventDefault(); void onSave(); }}>
        <FormTable>
          <FormTableRow label={t("Automatic updates")} description={t("Checks MaxMind via HEAD and downloads only when a newer release is published (SHA-256 verified).")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={autoUpdate} disabled={busy || !db?.configured}
                onChange={e => setAutoUpdate(e.target.checked)}/>
              <span>{t("Automatically keep MaxMind GeoIP database up to date")}</span>
            </label>}
          </FormTableRow>
          <FormTableRow label={t("MaxMind Account ID")} description={t("Your numeric MaxMind Account ID (non-secret).")}>
            {control => <input {...control} type="text" inputMode="numeric" className="form-control" style={{maxWidth: "16rem"}}
              placeholder="123456" value={accountID} disabled={busy}
              onChange={e => setAccountID(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label={t("Database edition")} description={t("GeoLite2-City is free with a MaxMind account; GeoIP2-City is the commercial edition.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={edition} disabled={busy}
              onChange={e => setEdition(e.target.value)}>
              {EDITIONS.map(id => <option key={id} value={id}>{id}</option>)}
            </select>}
          </FormTableRow>
          <FormTableRow label={t("Check interval")} description={t("Uses a lightweight HEAD check so unchanged releases never count against daily download limits.")}>
            {control => <select {...control} className="form-select" style={{maxWidth: "18rem"}} value={intervalHours} disabled={busy}
              onChange={e => setIntervalHours(Number(e.target.value))}>
              {intervals.map(opt => <option key={opt.hours} value={opt.hours}>{opt.label}</option>)}
            </select>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={busy || !dirty}>{t("Save GeoIP settings")}</button>
          <button type="button" className="rc-button" disabled={checking || busy || !db?.configured || !keyReady || !data.settings.account_id}
            onClick={() => void onCheckNow()}>
            {checking ? t("Checking MaxMind…") : t("Check & download now")}
          </button>
        </FormActions>
      </form>

      {data.license_key_writable && <form style={{marginTop: "1.25rem", paddingTop: "1rem", borderTop: "1px solid var(--rc-border, #dcdcde)"}}
        onSubmit={e => { e.preventDefault(); void onSaveLicenseKey(); }}>
        <FormTable>
          <FormTableRow label={t("MaxMind License Key")} description={t("Write-only secret stored as a private 0600 file on disk (never saved in SQL or shown again).")}>
            {control => <div style={{display: "flex", gap: "0.5rem", flexWrap: "wrap", alignItems: "center"}}>
              <input {...control} type="password" autoComplete="new-password" className="form-control" style={{maxWidth: "22rem"}}
                placeholder={data.license_key_source === "managed_file" ? t("Enter new key to replace saved key") : t("Paste MaxMind license key")}
                value={licenseKeyInput} disabled={busy}
                onChange={e => setLicenseKeyInput(e.target.value)}/>
              <button type="submit" className="rc-button" disabled={busy || !licenseKeyInput.trim()}>{t("Save key")}</button>
              {data.license_key_source === "managed_file" &&
                <button type="button" className="rc-button" disabled={busy} onClick={() => void onDeleteLicenseKey()}>{t("Remove")}</button>}
            </div>}
          </FormTableRow>
        </FormTable>
      </form>}
    </>}
  </PostBox>;
}
