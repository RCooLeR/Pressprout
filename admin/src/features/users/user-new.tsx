import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {useRecoveryEnabled} from "../../account-recovery";
import {APIError, errorText} from "../../api";
import type {ContentType, GardenSummary, Session, SiteUserGrant} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref, navigate} from "../../desk/router";
import {listGardens} from "../settings/gardens-api";
import {accessLost, createUser, listGrantTypes, problemType} from "./api";
import {MultiGrantEditor} from "./grant-fields";
import {
  defaultSiteGrant,
  generatePassword,
  normalizeSiteGrants,
  passwordUsable,
  sameSiteGrants,
  siteGrantProblem,
  validUsername,
} from "./roles-model";
import type {SiteGrantProblem} from "./roles-model";
import {PasswordField} from "./ui/password-field";
import {useCustomRoles} from "./use-roles";
import {usersMessages} from "./users-messages";

type Field = "" | "username" | "username-taken" | "password" | "email";
type Access = "invite" | "password";

const mailboxShape = /^[^\s@]+@[^\s@]+$/;
const initialGrants = [defaultSiteGrant("editor")];

// Add user: a login, either an invitation mailed to the teammate or a first password the operator
// hands over, and the account's access grants. The new account opens on its Edit screen.
export function UserNew({session, onDirty, onBusy, close}: {
  session?: Session; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const canInvite = useRecoveryEnabled(true);
  const [chosen, setChosen] = useState<Access>();
  const access: Access = chosen ?? (canInvite ? "invite" : "password");
  const [email, setEmail] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [grants, setGrants] = useState<SiteUserGrant[]>(() => [defaultSiteGrant("editor")]);
  const [gardens, setGardens] = useState<GardenSummary[]>(() => session?.gardens ?? []);
  const [types, setTypes] = useState<ContentType[]>([]);
  const [field, setField] = useState<Field>("");
  const [problems, setProblems] = useState<SiteGrantProblem[]>([]);
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const dirty = !!(username || password || email || !sameSiteGrants(grants, initialGrants));
  useEffect(() => {
    const request = new AbortController();
    listGrantTypes(request.signal).then(items => { if (!request.signal.aborted) setTypes(items); }).catch(() => {});
    if (!session?.gardens?.length) {
      listGardens(request.signal).then(items => { if (!request.signal.aborted) setGardens(items); }).catch(() => {});
    }
    return () => request.abort();
  }, []);
  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const name = username.trim();
    const inviting = access === "invite";
    const wrong: Field = !validUsername(name) ? "username"
      : inviting ? (mailboxShape.test(email.trim()) ? "" : "email")
      : !passwordUsable(password) ? "password" : "";
    const found = grants.map(siteGrantProblem);
    setField(wrong);
    setProblems(found);
    setFailure("");
    if (wrong || found.some(Boolean)) return;
    setSaving(true);
    try {
      const normalized = normalizeSiteGrants(grants);
      const account = await createUser(inviting
        ? {username: name, invite_email: email.trim(), grants: normalized}
        : {username: name, password, grants: normalized}, locale);
      onDirty(false);
      navigate(deskHref("users/" + account.user_id, inviting ? {added: 1, invited: 1} : {added: 1}), {force: true});
    } catch (error) {
      if (deny(error)) return;
      const type = problemType(error);
      if (type === "username-taken") setField("username-taken");
      else if (type === "username") setField("username");
      else if (type === "password") setField("password");
      else if (type === "email") setField("email");
      else if (type === "recovery-disabled") { setChosen("password"); setFailure(t("This server does not send account mail, so set a first password instead.")); }
      else if (error instanceof APIError && error.status === 422) setFailure(t("Use a role of this site and a language or article it has."));
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <main className="ps-main ps-users ps-users-new" id="main">
    <ScreenHeader title={t("Add user")}>
      <p className="ps-users-lead">{t(canInvite
        ? "Create an account for a teammate. Invite them by email to choose their own password, or set a first password and give it to them through a private channel."
        : "Create an account for a teammate. Give them the password through a private channel; they can change it on their profile.")}</p>
      {failure && <Notice tone="error"><p>{t("Could not add the user.")} <span lang="en">{failure}</span></p></Notice>}
    </ScreenHeader>
    <form onSubmit={event => void submit(event)} noValidate>
      <FormTable>
        <FormTableRow label={t("Username (required)")}
          description={t("Letters, digits, dots, hyphens and underscores, up to 64. Stored in lower case.")}
          error={field === "username" ? t("Enter a valid username.") : field === "username-taken" ? t("Another account uses this username. Choose another one.") : undefined}>
          {control => <input {...control} className="form-control ps-users-short" autoComplete="off" autoCapitalize="none" spellCheck={false}
            maxLength={64} required value={username} disabled={saving} onChange={event => { setUsername(event.target.value); setField(""); }}/>}
        </FormTableRow>
        {canInvite && <FormTableRow label={t("First sign-in")}>
          {() => <div className="ps-users-stack" role="radiogroup" aria-label={t("First sign-in")}>
            <label className="form-check"><input className="form-check-input" type="radio" name="ps-user-access" checked={access === "invite"}
              disabled={saving} onChange={() => { setChosen("invite"); setField(""); }}/> {t("Email an invitation to choose a password")}</label>
            <label className="form-check"><input className="form-check-input" type="radio" name="ps-user-access" checked={access === "password"}
              disabled={saving} onChange={() => { setChosen("password"); setField(""); }}/> {t("Set a first password now")}</label>
          </div>}
        </FormTableRow>}
        {access === "invite"
          ? <FormTableRow label={t("Email (required)")}
            description={t("The invitation link works for 72 hours. This address also receives password reset links.")}
            error={field === "email" ? t("Enter one email address such as name@example.org.") : undefined}>
            {control => <input {...control} type="email" className="form-control" autoComplete="off" required maxLength={254} value={email}
              disabled={saving} onChange={event => { setEmail(event.target.value); if (field === "email") setField(""); }}/>}
          </FormTableRow>
          : <FormTableRow label={t("Password (required)")} description={t("Use at least 15 characters and at most 1024 UTF-8 bytes.")}
            error={field === "password" ? t("The password is too short or too long.") : undefined}>
            {control => <PasswordField {...control} autoComplete="new-password" required value={password} disabled={saving}
              onChange={value => { setPassword(value); if (field === "password") setField(""); }}
              onGenerate={() => generatePassword()} labels={{show: t("Show"), hide: t("Hide"), generate: t("Generate password")}}/>}
          </FormTableRow>}
      </FormTable>
      <h2>{t("Access grants")}</h2>
      <MultiGrantEditor grants={grants} onChange={next => { setGrants(next); setProblems([]); }} roles={custom.roles}
        gardens={gardens} types={types} timeZone={session?.site_dates?.time_zone} disabled={saving} problems={problems}/>
      {custom.problem && <p role="alert">{t("Could not load the custom roles.")}{" "}
        <button type="button" className="rc-button" onClick={custom.retry}>{t("Retry")}</button></p>}
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t(saving ? "Adding…" : access === "invite" ? "Add user and send invitation" : "Add user")}</button>
      </FormActions>
    </form>
  </main>;
}
