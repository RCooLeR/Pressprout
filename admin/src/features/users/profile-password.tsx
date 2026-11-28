import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormActions, FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {accessLost, changePassword, problemType} from "./api";
import {generatePassword, passwordUsable} from "./roles-model";
import {PasswordField} from "./ui/password-field";
import {usersMessages} from "./users-messages";

type Problem = "" | "current" | "new" | "confirm" | "rate";

// Change password: the current password, then the new one twice. The server ends every session,
// this one included, so the desk returns to sign-in with a notice.
export function ProfilePassword({onDirty, onBusy, close}: {
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [problem, setProblem] = useState<Problem>("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => { onDirty(!!(current || next || confirmation)); }, [current, next, confirmation, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);
  const labels = {show: t("Show"), hide: t("Hide"), generate: t("Generate password")};

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const found: Problem = !current ? "current" : !passwordUsable(next) ? "new" : next !== confirmation ? "confirm" : "";
    setProblem(found);
    setFailure("");
    if (found) return;
    setSaving(true);
    try {
      await changePassword(current, next);
      onDirty(false);
      close("", t("Password changed. Sign in with your new password."));
    } catch (error) {
      if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
      const type = problemType(error);
      if (type === "password-check") { setProblem("current"); setCurrent(""); }
      else if (type === "password") setProblem("new");
      else if (error instanceof APIError && error.status === 429) setProblem("rate");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <form className="ps-users-section" aria-labelledby="ps-profile-password" onSubmit={event => void submit(event)} noValidate>
    <h2 id="ps-profile-password">{t("Password")}</h2>
    <p className="ps-users-lead">{t("Changing your password signs you out everywhere, this browser included.")}</p>
    {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
    {failure && <Notice tone="error" inline><p>{t("Could not change the password.")} <span lang="en">{failure}</span></p></Notice>}
    <FormTable>
      <FormTableRow label={t("Current password")} error={problem === "current" ? t("Enter your current password.") : undefined}>
        {control => <PasswordField {...control} autoComplete="current-password" value={current} disabled={saving} labels={labels}
          onChange={value => { setCurrent(value); if (problem === "current") setProblem(""); }}/>}
      </FormTableRow>
      <FormTableRow label={t("New password")} description={t("Use at least 15 characters and at most 1024 UTF-8 bytes.")}
        error={problem === "new" ? t("The password is too short or too long.") : undefined}>
        {control => <PasswordField {...control} autoComplete="new-password" value={next} disabled={saving} labels={labels}
          onGenerate={() => generatePassword()} onChange={value => { setNext(value); if (problem === "new") setProblem(""); }}/>}
      </FormTableRow>
      <FormTableRow label={t("Confirm new password")} error={problem === "confirm" ? t("The passwords do not match.") : undefined}>
        {control => <PasswordField {...control} autoComplete="new-password" value={confirmation} disabled={saving} labels={labels}
          onChange={value => { setConfirmation(value); if (problem === "confirm") setProblem(""); }}/>}
      </FormTableRow>
    </FormTable>
    <FormActions>
      <button type="submit" className="ps-primary btn btn-primary" disabled={saving}>{t(saving ? "Changing…" : "Change password")}</button>
    </FormActions>
  </form>;
}
