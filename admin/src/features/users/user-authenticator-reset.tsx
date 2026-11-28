import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskHref} from "../../desk/router";
import {problemType, readAuthenticator, resetAuthenticator} from "./api";
import type {ManagedUser} from "./api";
import {identityMessages} from "./identity-messages";
import {PasswordField} from "./ui/password-field";
import {usersMessages} from "./users-messages";

type Problem = "" | "check" | "rate" | "missing" | "own" | "operator" | "unavailable";

// Reset another account's authenticator (a lost phone). The operator confirms with their own
// password and a fresh code from their own authenticator; an operator without one sets it up
// first. The account's sessions end, and it is told by mail when it has a recovery address.
export function UserAuthenticatorReset({user, disabled, onReset, deny}: {
  user: ManagedUser; disabled: boolean; onReset: (notified: boolean) => void; deny: (error: unknown) => boolean;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const {locale} = useDeskLanguage();
  const id = useId();
  const [own, setOwn] = useState<"checking" | "on" | "off" | "unknown">("checking");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState<Problem>("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    readAuthenticator(request.signal).then(status => {
      if (!request.signal.aborted) setOwn(status.enabled ? "on" : "off");
    }).catch(() => { if (!request.signal.aborted) setOwn("unknown"); });
    return () => request.abort();
  }, []);

  const reset = async (event: FormEvent) => {
    event.preventDefault();
    if (saving || disabled || !password || !/^\d{6}$/.test(code)) return;
    setSaving(true);
    setProblem("");
    setFailure("");
    try {
      const {notified} = await resetAuthenticator(user, password, code, locale);
      setPassword("");
      setCode("");
      onReset(notified);
    } catch (error) {
      if (deny(error)) return;
      setCode("");
      const type = problemType(error);
      if (type === "password-check") setProblem("check");
      else if (type === "not-enrolled") setProblem("missing");
      else if (type === "own-account") setProblem("own");
      else if (type === "operator-authenticator") { setProblem("operator"); setOwn("off"); }
      else if (type === "authenticator-unavailable") setProblem("unavailable");
      else if (error instanceof APIError && error.status === 429) setProblem("rate");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  return <details className="ps-users-danger-zone ps-users-reset">
    <summary>{ti("Reset authenticator")}</summary>
    <p className="ps-muted">{ti("For a lost or replaced phone. {username} signs in with the password only until they set up an authenticator again, and all their sessions end.", {username: user.username})}</p>
    {own === "off" && <Notice tone="warning" inline>
      <p>{ti("Set up an authenticator on your own profile first. Only an operator who has one can reset another account's.")}</p>
      <a href={deskHref("profile")}>{t("Open your profile")}</a>
    </Notice>}
    {own !== "off" && <form onSubmit={event => void reset(event)} noValidate>
      {problem === "check" && <Notice tone="error" inline><p>{t("Check your password and authenticator code and try again.")}</p></Notice>}
      {problem === "missing" && <Notice tone="warning" inline><p>{ti("This account has no authenticator any more. Reload the page.")}</p></Notice>}
      {problem === "own" && <Notice tone="error" inline><p>{ti("Turn off your own authenticator on your profile.")}</p></Notice>}
      {problem === "unavailable" && <Notice tone="error" inline><p>{t("Authenticator apps are not available on this site.")}</p></Notice>}
      {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
      {failure && <Notice tone="error" inline><p>{ti("Could not reset the authenticator.")} <span lang="en">{failure}</span></p></Notice>}
      <label htmlFor={id + "-password"}>{ti("Your password")}</label>
      <PasswordField id={id + "-password"} autoComplete="current-password" value={password} disabled={saving || disabled}
        labels={{show: t("Show"), hide: t("Hide")}} onChange={setPassword}/>
      <label htmlFor={id + "-code"}>{ti("Code from your authenticator")}</label>
      <input id={id + "-code"} className="form-control ps-users-code" autoComplete="one-time-code" inputMode="numeric"
        pattern="[0-9]{6}" maxLength={6} value={code} disabled={saving || disabled} onChange={event => setCode(event.target.value.replace(/\D/g, ""))}/>
      <div><button type="submit" className="btn btn-outline-danger" disabled={saving || disabled || !password || code.length !== 6}>{ti("Reset authenticator")}</button></div>
    </form>}
  </details>;
}
