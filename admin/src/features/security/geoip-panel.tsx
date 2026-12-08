import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, Notice, PostBox} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useDeskLanguage} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {checkGeoIP, deleteGeoIPLicenseKey, readGeoIP, saveGeoIP, saveGeoIPLicenseKey, type GeoIPResponse} from "./security-api";
import {RelativeTime, StatusPill, useNow} from "./ui/parts";

const EDITIONS = ["GeoLite2-City", "GeoIP2-City"];
const INTERVALS = [
  {hours: 6, label: "Every 6 hours (recommended)"},
  {hours: 12, label: "Every 12 hours"},
  {hours: 24, label: "Every 24 hours"},
  {hours: 48, label: "Every 48 hours"},
  {hours: 168, label: "Every 7 days"},
];

export function GeoIPPanel() {
  const {locale} = useDeskLanguage();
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
      setNotice({tone: "success", text: "GeoIP settings saved."});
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
        setNotice({tone: "success", text: "Downloaded and loaded a newer MaxMind GeoIP database."});
      } else {
        setNotice({tone: "info", text: "MaxMind GeoIP database is already up to date."});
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
      setNotice({tone: "success", text: "MaxMind license key saved to private 0600 file."});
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
      setNotice({tone: "info", text: "Managed MaxMind license key removed."});
    } catch (err) {
      setNotice({tone: "error", text: errorText(err)});
    } finally {
      setBusy(false);
    }
  };

  const updater = data?.updater;
  const db = data?.database;
  const keyReady = Boolean(updater?.license_key_configured);

  return <PostBox title="MaxMind GeoIP geolocation">
    {loading && <p role="status" lang="en">Loading GeoIP status…</p>}
    {notice && <Notice tone={notice.tone} dismissLabel={labels.dismiss} onDismiss={() => setNotice(undefined)}><span lang="en">{notice.text}</span></Notice>}
    {updater?.last_error && !notice && <Notice tone="error"><span lang="en">Last update check failed: {updater.last_error}</span></Notice>}
    {data && <>
      {!db?.configured && <Notice tone="warning">
        <span lang="en">No GeoIP storage path is configured. Mount <code>PRESSPROUT_PRIVATE_FILES_DIR</code> or set <code>PRESSPROUT_GEOIP_CITY_DB</code> to enable offline geolocation.</span>
      </Notice>}
      <dl className="ps-security-facts" lang="en">
        <dt>Database</dt>
        <dd>
          {db?.loaded
            ? <><StatusPill tone="ok">Loaded</StatusPill>{" "}
                {db.database_type || data.settings.edition}
                {db.built_at && <> · built <RelativeTime value={db.built_at} now={now} locale={locale}/></>}</>
            : <><StatusPill tone="neutral">Not downloaded</StatusPill>{" "}
                No local MMDB file is loaded yet.</>}
        </dd>
        <dt>License key</dt>
        <dd>
          {data.license_key_source === "server_file" && <><StatusPill tone="ok">Server secret file</StatusPill> Loaded from <code>PRESSPROUT_MAXMIND_LICENSE_KEY_FILE</code>.</>}
          {data.license_key_source === "managed_file" && <><StatusPill tone="ok">Saved in private file</StatusPill> Stored as a <code>0600</code> file outside the database.</>}
          {data.license_key_source === "none" && <><StatusPill tone="warn">Not configured</StatusPill> Mount <code>PRESSPROUT_MAXMIND_LICENSE_KEY_FILE</code> or save a key below.</>}
        </dd>
        <dt>Auto-update</dt>
        <dd>
          {updater?.enabled
            ? <><StatusPill tone="ok">Active</StatusPill> Checks via HEAD every {Math.round(updater.interval_seconds / 3600)}h
                {updater.last_check && <> · last check <RelativeTime value={updater.last_check} now={now} locale={locale}/></>}
                {updater.next_check && <> · next <RelativeTime value={updater.next_check} now={now} locale={locale}/></>}</>
            : <StatusPill tone="neutral">Off</StatusPill>}
        </dd>
      </dl>

      <form lang="en" onSubmit={e => { e.preventDefault(); void onSave(); }}>
        <FormTable>
          <FormTableRow label="Automatic updates" description="Checks MaxMind via HEAD and downloads only when a newer release is published (SHA-256 verified)." group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={autoUpdate} disabled={busy || !db?.configured}
                onChange={e => setAutoUpdate(e.target.checked)}/>
              <span>Automatically keep MaxMind GeoIP database up to date</span>
            </label>}
          </FormTableRow>
          <FormTableRow label="MaxMind Account ID" description="Your numeric MaxMind Account ID (non-secret).">
            {control => <input {...control} type="text" inputMode="numeric" className="form-control" style={{maxWidth: "16rem"}}
              placeholder="e.g. 123456" value={accountID} disabled={busy}
              onChange={e => setAccountID(e.target.value)}/>}
          </FormTableRow>
          <FormTableRow label="Database edition" description="GeoLite2-City is free with a MaxMind account; GeoIP2-City is the commercial edition.">
            {control => <select {...control} className="form-select" style={{maxWidth: "16rem"}} value={edition} disabled={busy}
              onChange={e => setEdition(e.target.value)}>
              {EDITIONS.map(id => <option key={id} value={id}>{id}</option>)}
            </select>}
          </FormTableRow>
          <FormTableRow label="Check interval" description="Uses a lightweight HEAD check so unchanged releases never count against daily download limits.">
            {control => <select {...control} className="form-select" style={{maxWidth: "18rem"}} value={intervalHours} disabled={busy}
              onChange={e => setIntervalHours(Number(e.target.value))}>
              {INTERVALS.map(opt => <option key={opt.hours} value={opt.hours}>{opt.label}</option>)}
            </select>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={busy || !dirty}>Save GeoIP settings</button>
          <button type="button" className="rc-button" disabled={checking || busy || !db?.configured || !keyReady || !data.settings.account_id}
            onClick={() => void onCheckNow()}>
            {checking ? "Checking MaxMind…" : "Check & download now"}
          </button>
        </FormActions>
      </form>

      {data.license_key_writable && <form lang="en" style={{marginTop: "1.25rem", paddingTop: "1rem", borderTop: "1px solid var(--rc-border, #dcdcde)"}}
        onSubmit={e => { e.preventDefault(); void onSaveLicenseKey(); }}>
        <FormTable>
          <FormTableRow label="MaxMind License Key" description="Write-only secret stored as a private 0600 file on disk (never saved in SQL or shown again).">
            {control => <div style={{display: "flex", gap: "0.5rem", flexWrap: "wrap", alignItems: "center"}}>
              <input {...control} type="password" autoComplete="new-password" className="form-control" style={{maxWidth: "22rem"}}
                placeholder={data.license_key_source === "managed_file" ? "Enter new key to replace saved key" : "Paste MaxMind license key"}
                value={licenseKeyInput} disabled={busy}
                onChange={e => setLicenseKeyInput(e.target.value)}/>
              <button type="submit" className="rc-button" disabled={busy || !licenseKeyInput.trim()}>Save key</button>
              {data.license_key_source === "managed_file" &&
                <button type="button" className="rc-button" disabled={busy} onClick={() => void onDeleteLicenseKey()}>Remove</button>}
            </div>}
          </FormTableRow>
        </FormTable>
      </form>}
    </>}
  </PostBox>;
}
