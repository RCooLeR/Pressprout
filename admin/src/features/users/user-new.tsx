import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, Notice, ScreenHeader} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {deskHref, navigate} from "../../desk/router";
import {accessLost, createUser, problemType} from "./api";
import type {Grant} from "./api";
import {GrantFields} from "./grant-fields";
import {generatePassword, grantBody, grantProblem, passwordUsable, validUsername} from "./roles-model";
import type {GrantProblem} from "./roles-model";
import {PasswordField} from "./ui/password-field";
import {useCustomRoles} from "./use-roles";
import {usersMessages} from "./users-messages";

type Field = "" | "username" | "username-taken" | "password";

// Add user: a login, a first password the operator hands over, and the account's grant. The new
// account opens on its Edit screen.
export function UserNew({onDirty, onBusy, close}: {
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [grant, setGrant] = useState<Grant>({role: "editor", locale: "", content_id: ""});
  const [field, setField] = useState<Field>("");
  const [problem, setProblem] = useState<GrantProblem>("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  const deny = (error: unknown) => {
    if (!accessLost(error)) return false;
    close(t("Your access to manage users changed. Sign in again."));
    return true;
  };
  const custom = useCustomRoles(deny);
  const dirty = !!(username || password || grant.locale || grant.content_id || grant.role !== "editor");
  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);
  useEffect(() => { onBusy(saving); return () => onBusy(false); }, [saving, onBusy]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const name = username.trim();
    const wrong: Field = !validUsername(name) ? "username" : !passwordUsable(password) ? "password" : "";
    const scope = grantProblem(grant);
    setField(wrong);
    setProblem(scope);
    setFailure("");
    if (wrong || scope) return;
    setSaving(true);
    try {
      const account = await createUser({username: name, password, ...grantBody(grant)});
      onDirty(false);
      navigate(deskHref("users/" + account.user_id, {added: 1}), {force: true});
    } catch (error) {
      if (deny(error)) return;
      const type = problemType(error);
      if (type === "username-taken") setField("username-taken");
      else if (type === "username") setField("username");
      else if (type === "password") setField("password");
      else if (error instanceof APIError && error.status === 422) setFailure(t("Use a role of this site and a language or article it has."));
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <main className="ps-main ps-users ps-users-new" id="main">
    <ScreenHeader title={t("Add user")}>
      <p className="ps-users-lead">{t("Create an account for a teammate. Give them the password through a private channel; they can change it on their profile.")}</p>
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
        <FormTableRow label={t("Password (required)")} description={t("Use at least 15 characters and at most 1024 UTF-8 bytes.")}
          error={field === "password" ? t("The password is too short or too long.") : undefined}>
          {control => <PasswordField {...control} autoComplete="new-password" required value={password} disabled={saving}
            onChange={value => { setPassword(value); if (field === "password") setField(""); }}
            onGenerate={() => generatePassword()} labels={{show: t("Show"), hide: t("Hide"), generate: t("Generate password")}}/>}
        </FormTableRow>
        <GrantFields grant={grant} onChange={next => { setGrant(next); setProblem(""); }} roles={custom.roles} disabled={saving} problem={problem}/>
      </FormTable>
      {custom.problem && <p role="alert">{t("Could not load the custom roles.")}{" "}
        <button type="button" className="rc-button" onClick={custom.retry}>{t("Retry")}</button></p>}
      <FormActions>
        <button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t(saving ? "Adding…" : "Add user")}</button>
      </FormActions>
    </form>
  </main>;
}
