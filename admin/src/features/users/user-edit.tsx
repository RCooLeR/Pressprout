import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import type {ContentType, GardenSummary, Session, SiteUserGrant} from "../../api";
import {useMessages} from "../../desk-language";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {moduleOn} from "../../desk/modules";
import {deskHref} from "../../desk/router";
import {UserFields} from "../../site-options";
import {integrationKeyMessages} from "../integration-keys/messages";
import {listGardens} from "../settings/gardens-api";
import {AccountActivity} from "./account-activity";
import {accessLost, listGrantTypes, readUser, saveGrant} from "./api";
import type {ManagedUser} from "./api";
import {CheckAccessPanel} from "./check-access";
import {MultiGrantEditor} from "./grant-fields";
import {GrantHistory} from "./grant-history";
import {identityMessages} from "./identity-messages";
import {grantsPreserveExisting, normalizeSiteGrants, sameSiteGrants, siteGrantProblem, siteGrantsFromUser} from "./roles-model";
import type {SiteGrantProblem} from "./roles-model";
import {StatusBadge} from "./ui/status-badge";
import {UserAuthenticatorReset} from "./user-authenticator-reset";
import {UserPasswordReset} from "./user-password-reset";
import {useCustomRoles, useRoleLabel} from "./use-roles";
import {usersMessages} from "./users-messages";

type Outcome = "" | "saved" | "reloaded" | "conflict" | "last-admin" | "invalid" | "reset-notified" | "reset-quiet";

// Edit user: the account's grant (role, language, article), its sign-in factors, the site's
// private profile fields and the grant history. A grant saved over a newer one is refused and
// the reader reloads it before deciding again.
export function UserEdit({id, session, added, invited = false, onDirty, onBusy, close}: {
  id: string; session: Session; added: boolean; invited?: boolean;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const keys = useMessages(integrationKeyMessages);
  const ti = useMessages(identityMessages);
  const labels = useAdminPatternLabels();
  const [user, setUser] = useState<ManagedUser>();
  const [activityRevision, setActivityRevision] = useState(0);
  const [grants, setGrants] = useState<SiteUserGrant[]>([]);
  const [gardens, setGardens] = useState<GardenSummary[]>(() => session.gardens ?? []);
  const [types, setTypes] = useState<ContentType[]>([]);
  const [readProblem, setReadProblem] = useState("");
  const [missing, setMissing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [fieldsBusy, setFieldsBusy] = useState(false);
  const [fieldsDirty, setFieldsDirty] = useState(false);
  const [problems, setProblems] = useState<SiteGrantProblem[]>([]);
  const [outcome, setOutcome] = useState<Outcome>("");
  const [savedPreserved, setSavedPreserved] = useState(false);
  const [forceRevoke, setForceRevoke] = useState(false);
  const [failure, setFailure] = useState("");
  const [showAdded, setShowAdded] = useState(added);
  const heading = useRef<HTMLHeadingElement>(null);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const roleLabel = useRoleLabel(custom.roles);
  const baselineGrants = user ? siteGrantsFromUser(user) : [];
  const dirty = !!user && !sameSiteGrants(baselineGrants, grants);
  const wideningOnly = dirty && grantsPreserveExisting(grants, baselineGrants);
  const locked = saving || fieldsBusy;
  const self = user?.user_id === session.user_id;
  const timeZone = session.site_dates?.time_zone;

  const adopt = (account: ManagedUser) => {
    setUser(account);
    setGrants(siteGrantsFromUser(account));
    setProblems([]);
    setForceRevoke(false);
  };
  useEffect(() => {
    const request = new AbortController();
    readUser(id, request.signal).then(account => { if (!request.signal.aborted) adopt(account); }).catch(error => {
      if (request.signal.aborted || deny(error)) return;
      if (error instanceof APIError && (error.status === 404 || error.status === 400)) setMissing(true);
      else setReadProblem(errorText(error));
    });
    listGrantTypes(request.signal).then(items => { if (!request.signal.aborted) setTypes(items); }).catch(() => {});
    if (!session.gardens?.length) {
      listGardens(request.signal).then(items => { if (!request.signal.aborted) setGardens(items); }).catch(() => {});
    }
    return () => request.abort();
  }, [id]);
  useEffect(() => { onDirty(dirty || fieldsDirty); return () => onDirty(false); }, [dirty, fieldsDirty, onDirty]);
  useEffect(() => { onBusy(locked); return () => onBusy(false); }, [locked, onBusy]);

  const reload = async () => {
    if (!user || locked) return;
    setSaving(true);
    setFailure("");
    try {
      adopt(await readUser(user.user_id));
      setOutcome("reloaded");
    } catch (error) {
      if (!deny(error)) setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!user || locked || !dirty || outcome === "conflict") return;
    const found = grants.map(siteGrantProblem);
    setProblems(found);
    if (found.some(Boolean)) return;
    setSaving(true);
    setOutcome("");
    setFailure("");
    try {
      const saved = await saveGrant(user, {grants: normalizeSiteGrants(grants), ...(forceRevoke ? {revoke_credentials: true} : {})});
      if (saved.user_id !== user.user_id) throw new Error(t("The server returned another account. Reload this page before editing again."));
      const revoked = saved.credentials_revoked !== false;
      adopt({
        ...user,
        ...saved,
        locale: saved.locale,
        grants: saved.grants,
        ...(revoked ? {active_sessions: 0, active_personal_keys: 0, active_agent_connections: 0} : {}),
      });
      if (self && revoked) {
        close(t("Your grant was saved. Sign in again with your updated access."));
        return;
      }
      setSavedPreserved(!revoked);
      setOutcome("saved");
    } catch (error) {
      if (deny(error)) return;
      if (error instanceof APIError && error.status === 412) setOutcome("conflict");
      else if (error instanceof APIError && error.status === 409) setOutcome("last-admin");
      else if (error instanceof APIError && error.status === 422) setOutcome("invalid");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };
  // A reset changes the account's credential version, which is also its grant version: read it again.
  const afterReset = async (notified: boolean) => {
    if (!user) return;
    setOutcome(notified ? "reset-notified" : "reset-quiet");
    setActivityRevision(previous => previous + 1);
    try {
      adopt(await readUser(user.user_id));
    } catch (error) {
      if (!deny(error)) setFailure(errorText(error));
    }
  };
  useEffect(() => { if (outcome === "saved" || outcome === "reloaded" || outcome.startsWith("reset-")) heading.current?.focus(); }, [outcome]);

  if (missing) return <main className="ps-main ps-users" id="main">
    <ScreenHeader title={t("Edit user")}>
      <Notice tone="error"><p>{t("This account does not exist on this site.")}</p><a href={deskHref("users")}>{t("Back to all users")}</a></Notice>
    </ScreenHeader>
  </main>;
  return <main className="ps-main ps-users ps-users-edit" id="main">
    <ScreenHeader title={user ? t("Edit user {username}", {username: user.username}) : t("Edit user")}
      action={{label: t("Add user"), href: deskHref("users/new")}}>
      {showAdded && <Notice tone="success" onDismiss={() => setShowAdded(false)} dismissLabel={labels.dismiss}>
        <p>{t(invited ? "User added. The invitation email is on its way; its link works for 72 hours." : "User added.")}</p>
        <a href={deskHref("users")}>{t("Back to all users")}</a>
      </Notice>}
      {self && <Notice tone="info"><p>{t("This is your account. Your password, authenticator and sessions are on your profile.")}</p>
        <a href={deskHref("profile")}>{t("Open your profile")}</a></Notice>}
      {readProblem && <Notice tone="error"><p>{t("Could not load this account.")} <span lang="en">{readProblem}</span></p></Notice>}
    </ScreenHeader>
    {!user && !readProblem && <p role="status">{t("Loading the account…")}</p>}
    {user && <>
      <form className="ps-users-grant" aria-labelledby="ps-users-grant-heading" onSubmit={event => void save(event)} noValidate>
        <h2 id="ps-users-grant-heading" tabIndex={-1} ref={heading}>{t("Access grants")}</h2>
        {outcome === "saved" && <Notice tone="success" inline><p>{t(savedPreserved
          ? "Access saved. Active sessions, personal keys, and AI connections stayed active."
          : "Access saved. Active sessions, personal keys, and AI connections were revoked.")}</p></Notice>}
        {outcome.startsWith("reset-") && <Notice tone="success" inline>
          <p>{ti("Authenticator turned off for {username}. All their sessions ended.", {username: user.username})}</p>
          <p>{outcome === "reset-notified" ? ti("A notice went to their recovery address.") : ti("They have no recovery address: tell them yourself.")}</p>
        </Notice>}
        {outcome === "reloaded" && <Notice tone="info" inline><p>{t("Current grant loaded. Review it before making changes.")}</p></Notice>}
        {outcome === "conflict" && <Notice tone="error" inline>
          <p>{t("This grant changed since you opened it. Reload the current grant and review it before saving.")}</p>
          <button type="button" className="rc-button" disabled={locked} onClick={() => void reload()}>{t("Reload current grant")}</button>
        </Notice>}
        {outcome === "last-admin" && <Notice tone="error" inline><p>{t("The site must keep a site-wide administrator. Give that access to another account first.")}</p></Notice>}
        {outcome === "invalid" && <Notice tone="error" inline><p>{t("Use a role of this site and a language or article it has.")}</p></Notice>}
        {failure && <Notice tone="error" inline><p>{t("Could not save the grant.")} <span lang="en">{failure}</span></p></Notice>}
        <FormTable>
          {user.display_name && <FormTableRow label={t("Staff display name")}>
            {() => <bdi>{user.display_name}</bdi>}
          </FormTableRow>}
          <FormTableRow label={t("Username")} description={t("Usernames cannot be changed.")}>
            {control => <input {...control} className="form-control ps-users-short" value={user.username} readOnly/>}
          </FormTableRow>
          <FormTableRow label={t("Sign-in")}>
            {() => <div className="ps-users-stack">
              <span className="ps-users-badges">
                <StatusBadge on={!!user.authenticator}>{user.authenticator ? t("Authenticator on") : t("No authenticator")}</StatusBadge>
                <StatusBadge on={!!user.linked_sign_in}>{user.linked_sign_in ? t("Linked sign-in") : t("No linked sign-in")}</StatusBadge>
              </span>
            </div>}
          </FormTableRow>
        </FormTable>
        <MultiGrantEditor grants={grants} onChange={next => { setGrants(next); setProblems([]); }} roles={custom.roles}
          gardens={gardens} types={types} timeZone={timeZone} disabled={locked || outcome === "conflict"} problems={problems}/>
        {custom.problem && <p role="alert">{t("Could not load the custom roles.")}{" "}
          <button type="button" className="rc-button" onClick={custom.retry}>{t("Retry")}</button></p>}
        {(() => {
          const sessions = user.active_sessions ?? 0;
          const personalKeys = user.active_personal_keys ?? 0;
          const agents = user.active_agent_connections ?? 0;
          const hasCounts = user.active_sessions !== undefined || user.active_personal_keys !== undefined || user.active_agent_connections !== undefined;
          const willRevoke = !wideningOnly || forceRevoke;
          return <Notice tone={willRevoke ? "warning" : "info"} inline>
            <p>{willRevoke
              ? (hasCounts
                ? t("Removing or narrowing access revokes credentials immediately: {sessions} active session(s), {keys} personal key(s), {agents} AI connection(s).",
                  {sessions: String(sessions), keys: String(personalKeys), agents: String(agents)})
                : t("Saving access changes signs this person out immediately and revokes their personal keys and AI connections."))
              : (hasCounts
                ? t("Adding or widening access keeps existing credentials active ({sessions} active session(s), {keys} personal key(s), {agents} AI connection(s)).",
                  {sessions: String(sessions), keys: String(personalKeys), agents: String(agents)})
                : t("Adding or widening access keeps existing sessions, personal keys, and AI connections active."))}</p>
            {wideningOnly && <label className="form-check" style={{marginTop: "0.35rem"}}>
              <input className="form-check-input" type="checkbox" checked={forceRevoke} disabled={locked}
                onChange={event => setForceRevoke(event.target.checked)}/>{" "}
              {t("Also sign out and revoke existing keys and AI connections")}
            </label>}
          </Notice>;
        })()}
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={!dirty || locked || outcome === "conflict"}>{t("Save access")}</button>
        </FormActions>
      </form>
      {!self && <UserPasswordReset user={user} disabled={locked} deny={deny} onSent={() => setActivityRevision(previous => previous + 1)}/>}
      {user.authenticator && !self && <section className="ps-users-section" aria-labelledby="ps-users-reset-heading">
        <h2 id="ps-users-reset-heading">{t("Two-step sign-in")}</h2>
        {dirty && <p role="status">{ti("Save or undo your grant changes before resetting the authenticator.")}</p>}
        <UserAuthenticatorReset user={user} disabled={locked || dirty} onBusy={setSaving} onReset={afterReset} deny={deny}/>
      </section>}
      <UserFields userID={user.user_id} username={user.username} disabled={saving}
        onDirty={setFieldsDirty} onBusy={setFieldsBusy} onDenied={deny}/>
      {moduleOn(session, "api-keys") && <section className="ps-users-section" aria-labelledby="ps-user-keys">
        <h2 id="ps-user-keys">{keys("Integration keys")}</h2>
        <p><a className="rc-button" href={deskHref(self ? "integration-keys" : `user-integration-keys/${user.user_id}`)}>{keys("Integration keys")}</a></p>
      </section>}
      <CheckAccessPanel key={"check-" + user.user_id + "-" + user.version} userID={user.user_id} username={user.username} deny={deny}/>
      <GrantHistory key={user.user_id} user={user} timeZone={timeZone} roleLabel={roleLabel} deny={deny}/>
      <AccountActivity key={"activity-" + user.user_id} title={ti("Account activity")} filter={{user: user.user_id}} revision={activityRevision} deny={deny}/>
    </>}
  </main>;
}
