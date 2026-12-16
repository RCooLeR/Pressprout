import {useCallback, useEffect, useMemo, useState} from "react";
import {FormTable, FormTableRow, NavTabs, Notice, ScreenHeader} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {readDisplayName, saveDisplayName} from "./api";
import type {Session} from "../../api";
import {AccountFieldExports} from "../../account-field-exports";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {ProfileAuthenticator} from "./profile-authenticator";
import {ProfileLinkedSignIn} from "./profile-linked-sign-in";
import {ProfileNotifications} from "./profile-notifications";
import type {LinkOutcome} from "./profile-linked-sign-in";
import {ProfilePassword} from "./profile-password";
import {ProfileRecoveryEmail} from "./profile-recovery-email";
import {ProfileToolbar} from "./profile-toolbar";
import {moduleOn} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {integrationKeyMessages} from "../integration-keys/messages";
import {ProfileSessions} from "./profile-sessions";
import {useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

type Section = "displayName" | "password" | "authenticator" | "linked" | "sessions" | "recovery" | "notifications";
type ProfileTab = "account" | "security" | "sessions" | "notifications";
const sections = ["displayName", "password", "authenticator", "linked", "sessions", "recovery", "notifications"] as const;
const noCustomRoles: never[] = [];

// Profile: the signed-in account's own settings, for every role. Each part saves on its own; a
// change to how the account signs in ends every session and returns to sign-in with a notice.
export function Profile({session, linkOutcome, onDirty, onBusy, close}: {
  session: Session; linkOutcome: LinkOutcome; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const keys = useMessages(integrationKeyMessages);
  const labels = useAdminPatternLabels();
  const roleLabel = useRoleLabel(noCustomRoles);
  const [dirty, setDirty] = useState<Partial<Record<Section, boolean>>>({});
  const [busy, setBusy] = useState<Partial<Record<Section, boolean>>>({});
  const [notice, setNotice] = useState("");
  const [tab, setTab] = useState<ProfileTab>(() => {
    if (linkOutcome) return "security";
    const raw = window.location.hash.replace(/^#profile-/, "") as ProfileTab;
    return raw === "security" || raw === "sessions" || raw === "notifications" ? raw : "account";
  });
  const selectTab = (next: ProfileTab) => {
    setTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#profile-${next}`);
  };
  const anyDirty = Object.values(dirty).some(Boolean);
  const anyBusy = Object.values(busy).some(Boolean);
  useEffect(() => { onDirty(anyDirty); return () => onDirty(false); }, [anyDirty, onDirty]);
  useEffect(() => { onBusy(anyBusy); return () => onBusy(false); }, [anyBusy, onBusy]);
  const dirtyFor = useMemo(() => Object.fromEntries(sections.map(section =>
    [section, (value: boolean) => setDirty(previous => previous[section] === value ? previous : {...previous, [section]: value})])) as Record<Section, (value: boolean) => void>, []);
  const busyFor = useMemo(() => Object.fromEntries(sections.map(section =>
    [section, (value: boolean) => setBusy(previous => previous[section] === value ? previous : {...previous, [section]: value})])) as Record<Section, (value: boolean) => void>, []);
  const mayLeave = useCallback(() => !anyDirty || window.confirm(t("Leave this page without saving your changes?")), [anyDirty, t]);
  const scope = [roleLabel(session.role), session.locale || t("All languages")].join(" · ");

  return <main className="ps-main ps-users ps-users-profile" id="main">
    <ScreenHeader title={t("Profile")}>
      <p className="ps-users-lead"><bdi>{session.username}</bdi> · {scope}</p>
      {notice && <Notice tone="success" onDismiss={() => setNotice("")} dismissLabel={labels.dismiss}><p>{notice}</p></Notice>}
    </ScreenHeader>
    <NavTabs label={t("Profile sections")} items={[
      {key: "account", label: t("Account & data"), current: tab === "account", onSelect: () => selectTab("account")},
      {key: "security", label: t("Password & 2FA"), current: tab === "security", onSelect: () => selectTab("security")},
      {key: "sessions", label: t("Sessions & keys"), current: tab === "sessions", onSelect: () => selectTab("sessions")},
      {key: "notifications", label: t("Notifications"), current: tab === "notifications", onSelect: () => selectTab("notifications")},
    ]}/>
    <div hidden={tab !== "account"}>
      <section className="ps-users-section" aria-labelledby="ps-profile-account">
        <h2 id="ps-profile-account">{t("Account")}</h2>
        <FormTable>
          <FormTableRow label={t("Username")} description={t("Usernames cannot be changed.")}>
            {control => <input {...control} className="form-control ps-users-short" value={session.username} readOnly/>}
          </FormTableRow>
          <FormTableRow label={t("Role")} description={t("An administrator changes roles on the Users screen.")}>
            {() => <span>{scope}</span>}
          </FormTableRow>
          <FormTableRow label={t("Your data")}>
            {() => <div className="ps-users-stack">
              <div><a className="rc-button" href="/api/v1/session/export" download>{t("Export my account")}</a></div>
              <AccountFieldExports key={`${session.site_id ?? ""}:${session.user_id ?? session.username}`}/>
            </div>}
          </FormTableRow>
        </FormTable>
      </section>
      <StaffDisplayName onDirty={dirtyFor.displayName} onBusy={busyFor.displayName}/>
      <ProfileToolbar/>
      <ProfileRecoveryEmail onDirty={dirtyFor.recovery} onBusy={busyFor.recovery} close={close}/>
    </div>
    <div hidden={tab !== "security"}>
      <ProfilePassword onDirty={dirtyFor.password} onBusy={busyFor.password} close={close}/>
      <ProfileAuthenticator mayLeave={mayLeave} onDirty={dirtyFor.authenticator} onBusy={busyFor.authenticator} close={close}/>
      {moduleOn(session, "sso") && <ProfileLinkedSignIn outcome={linkOutcome} onDirty={dirtyFor.linked} onBusy={busyFor.linked} close={close}/>}
    </div>
    <div hidden={tab !== "sessions"}>
      <ProfileSessions onBusy={busyFor.sessions} onNotice={setNotice} close={close}/>
      {moduleOn(session, "api-keys") && <section className="ps-users-section" aria-labelledby="ps-profile-keys">
        <h2 id="ps-profile-keys">{keys("Integration keys")}</h2>
        <p><a className="rc-button" href={deskHref("integration-keys")}>{keys("Integration keys")}</a></p>
      </section>}
    </div>
    <div hidden={tab !== "notifications"}>
      <ProfileNotifications onDirty={dirtyFor.notifications} onBusy={busyFor.notifications} close={close}/>
    </div>
  </main>;
}

function StaffDisplayName({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const t = useMessages(usersMessages);
  const [status, setStatus] = useState<Awaited<ReturnType<typeof readDisplayName>>>();
  const [name, setName] = useState("");
  const [problem, setProblem] = useState("");
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const dirty = !!status && name.trim() !== status.display_name;
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);
  async function update() {
    if (saving) return;
    setSaving(true);
    setProblem("");
    try {
      const result = status ? await saveDisplayName(name.trim(), status.version) : await readDisplayName();
      setStatus(result);
      setName(result.display_name);
      setSaved(!!status);
    } catch (error) { setProblem(errorText(error)); }
    finally { setSaving(false); }
  }
  return <details className="ps-users-section" onToggle={event => {
    if (event.currentTarget.open && !status) void update();
  }}>
    <summary>{t("Staff display name")}</summary>
    {status && <form onSubmit={event => { event.preventDefault(); if (dirty) void update(); }}>
      <label>{t("Staff display name")}
        <input className="form-control ps-users-short" maxLength={128} value={name} disabled={saving}
          onChange={event => { setName(event.target.value); setSaved(false); }}/>
      </label>
      <p>{t("Leave blank to use your username in the staff directory.")}</p>
      <button className="rc-button" disabled={!dirty || saving}>{t("Save display name")}</button>
    </form>}
    {saved && <p role="status">{t("Display name saved.")}</p>}
    {problem && <p role="alert"><span lang="en">{problem}</span> {!status &&
      <button type="button" className="rc-button" onClick={() => void update()}>{t("Retry")}</button>}</p>}
  </details>;
}
