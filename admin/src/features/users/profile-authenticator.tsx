import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {AuthenticatorDialog} from "../../account-authenticator";
import {useMessages} from "../../desk-language";
import {accessLost, disableAuthenticator, problemType, readAuthenticator} from "./api";
import type {AuthenticatorStatus} from "./api";
import {PasswordField} from "./ui/password-field";
import {StatusBadge} from "./ui/status-badge";
import {usersMessages} from "./users-messages";

// Two-step sign-in: set up an authenticator app (the account menu's enrollment dialog) or turn it
// off with the password and a fresh code. Both end every session.
export function ProfileAuthenticator({mayLeave, onDirty, onBusy, close}: {
  mayLeave: () => boolean; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const [status, setStatus] = useState<AuthenticatorStatus>();
  const [readProblem, setReadProblem] = useState(false);
  const [enrolling, setEnrolling] = useState(false);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState<"" | "check" | "rate" | "missing">("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  const id = useId();
  useEffect(() => {
    const request = new AbortController();
    readAuthenticator(request.signal).then(result => { if (!request.signal.aborted) setStatus(result); })
      .catch(error => { if (!request.signal.aborted && !accessLost(error)) setReadProblem(true); });
    return () => request.abort();
  }, []);
  useEffect(() => { onDirty(!!(password || code)); }, [password, code, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);

  const turnOff = async (event: FormEvent) => {
    event.preventDefault();
    if (saving || !password || !/^\d{6}$/.test(code)) { setProblem(password && code ? "check" : ""); return; }
    setSaving(true);
    setProblem("");
    setFailure("");
    try {
      await disableAuthenticator(password, code);
      onDirty(false);
      close("", t("Authenticator turned off. Sign in with your password."));
    } catch (error) {
      if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
      setCode("");
      const type = problemType(error);
      if (type === "password-check") setProblem("check");
      else if (type === "not-enrolled") setProblem("missing");
      else if (error instanceof APIError && error.status === 429) setProblem("rate");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <section className="ps-users-section" aria-labelledby="ps-profile-authenticator">
    <h2 id="ps-profile-authenticator">{t("Two-step sign-in")}</h2>
    <FormTable>
      <FormTableRow label={t("Authenticator app")}>
        {() => <div className="ps-users-stack">
          {!status && !readProblem && <p role="status">{t("Checking your authenticator…")}</p>}
          {readProblem && <p>{t("Could not check your authenticator.")}</p>}
          {status && !status.available && <p><StatusBadge on={false}>{t("Off")}</StatusBadge> {t("Authenticator apps are not available on this site.")}</p>}
          {status?.available && !status.enabled && <>
            <p><StatusBadge on={false}>{t("Off")}</StatusBadge> {t("Add a code from an authenticator app to password sign-in.")}</p>
            <div><button type="button" className="rc-button" onClick={() => setEnrolling(true)}>{t("Set up authenticator")}</button></div>
          </>}
          {status?.available && status.enabled && <>
            <p><StatusBadge on>{t("On")}</StatusBadge> {t("A code from your authenticator app is required after your password.")}</p>
            <details className="ps-users-danger-zone">
              <summary>{t("Turn off the authenticator")}</summary>
              <form onSubmit={event => void turnOff(event)} noValidate>
                {problem === "check" && <Notice tone="error" inline><p>{t("Check your password and authenticator code and try again.")}</p></Notice>}
                {problem === "missing" && <Notice tone="warning" inline><p>{t("Your account has no authenticator any more. Reload the page.")}</p></Notice>}
                {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
                {failure && <Notice tone="error" inline><p>{t("Could not turn off the authenticator.")} <span lang="en">{failure}</span></p></Notice>}
                <label htmlFor={id + "-password"}>{t("Password")}</label>
                <PasswordField id={id + "-password"} autoComplete="current-password" value={password} disabled={saving}
                  labels={{show: t("Show"), hide: t("Hide")}} onChange={setPassword}/>
                <label htmlFor={id + "-code"}>{t("Authenticator code")}</label>
                <input id={id + "-code"} className="form-control ps-users-code" autoComplete="one-time-code" inputMode="numeric"
                  pattern="[0-9]{6}" maxLength={6} value={code} disabled={saving} onChange={event => setCode(event.target.value.replace(/\D/g, ""))}/>
                <div><button type="submit" className="btn btn-outline-danger" disabled={saving || !password || code.length !== 6}>{t("Turn off authenticator")}</button></div>
                <p className="ps-muted">{t("You will sign in again with your password only.")}</p>
              </form>
            </details>
          </>}
        </div>}
      </FormTableRow>
    </FormTable>
    {enrolling && status && <AuthenticatorDialog enabled={status.enabled} mayLeave={mayLeave}
      onEnabled={() => close("", "Authenticator enabled. Sign in with your password and a new code.")} close={() => setEnrolling(false)}/>}
  </section>;
}
