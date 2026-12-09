import {useEffect, useState} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {usersMessages} from "./users-messages";

interface ToolbarPrefsResponse {
  version: number;
  show_admin_bar: boolean;
  collapsed: boolean;
  debug_bar_enabled: boolean;
  can_admin_bar: boolean;
  can_debug_bar: boolean;
}

export function ProfileToolbar() {
  const t = useMessages(usersMessages);
  const [prefs, setPrefs] = useState<ToolbarPrefsResponse | null>(null);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    api<ToolbarPrefsResponse>("/session/preferences/toolbar")
      .then(data => { if (active) setPrefs(data); })
      .catch(() => { /* optional if older server */ });
    return () => { active = false; };
  }, []);

  if (!prefs || (!prefs.can_admin_bar && !prefs.can_debug_bar)) return null;

  const update = async (patch: {show_admin_bar?: boolean; debug_bar_enabled?: boolean; collapsed?: boolean}) => {
    setSaving(true);
    setError("");
    setNotice("");
    try {
      const saved = await api<ToolbarPrefsResponse>("/session/preferences/toolbar", "PUT", {expected_version: prefs.version, ...patch});
      setPrefs(saved);
      setNotice(t("Toolbar preferences saved."));
    } catch (e) {
      setError(errorText(e) || t("Could not save toolbar preferences."));
    } finally {
      setSaving(false);
    }
  };

  return <section className="ps-users-section" aria-labelledby="ps-profile-toolbar">
    <h2 id="ps-profile-toolbar">{t("Public toolbar and debug bar")}</h2>
    {notice && <Notice tone="success"><p>{notice}</p></Notice>}
    {error && <Notice tone="error"><p>{error}</p></Notice>}
    <FormTable>
      {prefs.can_admin_bar && <FormTableRow
        label={t("Admin bar")}
        description={t("Show the quick-action Pressprout toolbar on public pages when you are signed in.")}
      >
        {control => <label className="ps-check">
          <input
            {...control}
            type="checkbox"
            checked={prefs.show_admin_bar}
            disabled={saving}
            onChange={e => void update({show_admin_bar: e.target.checked})}
          />
          <span>{t("Show admin bar on public pages")}</span>
        </label>}
      </FormTableRow>}
      {prefs.can_debug_bar && <FormTableRow
        label={t("Debug bar")}
        description={t("Capture request diagnostics for all of your requests and display the live Debug Bar drawer with SQL queries, cache status, templates, and warning/error logs.")}
      >
        {control => <label className="ps-check">
          <input
            {...control}
            type="checkbox"
            checked={prefs.debug_bar_enabled}
            disabled={saving}
            onChange={e => void update({debug_bar_enabled: e.target.checked})}
          />
          <span>{t("Enable debug bar on all my requests")}</span>
        </label>}
      </FormTableRow>}
    </FormTable>
  </section>;
}
