import {useEffect, useId, useRef, useState} from "react";
import type {FormEvent} from "react";
import {accountMessages, isAccountMessage} from "./account-messages";
import {api, APIError, errorText} from "./api";
import {useMessages} from "./desk-language";

const endpoint = "/session/authenticator";
type AuthenticatorStatus = {available: boolean; enabled: boolean};
type AuthenticatorSetup = {secret: string; setup_token: string};

export function AccountAuthenticator({mayLeave, onEnabled}: {mayLeave: () => boolean; onEnabled: () => void}) {
  const t = useMessages(accountMessages);
  const [status, setStatus] = useState<AuthenticatorStatus>();
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    void api<AuthenticatorStatus>(endpoint, "GET", undefined, undefined, request.signal)
      .then(result => { if (!request.signal.aborted) setStatus(result); })
      .catch(() => { /* Some deployments and account types have no authenticator setup. */ });
    return () => request.abort();
  }, []);
  if (!status?.available) return null;
  return <>
    <button type="button" className="ps-quiet" onClick={() => setOpen(true)}>{t("Authenticator app")}</button>
    {open && <AuthenticatorDialog enabled={status.enabled} mayLeave={mayLeave} onEnabled={onEnabled}
      close={() => setOpen(false)} />}
  </>;
}

export function AuthenticatorDialog({enabled, mayLeave, onEnabled, close}: {
  enabled: boolean; mayLeave: () => boolean; onEnabled: () => void; close: () => void;
}) {
  const t = useMessages(accountMessages);
  const headingID = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [enrollment, setEnrollment] = useState<AuthenticatorSetup>();
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [codes, setCodes] = useState<string[]>();
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, []);
  const setup = async () => {
    setBusy(true);
    setProblem("");
    try {
      const {secret, setup_token} = await api<AuthenticatorSetup>(endpoint + "/setup", "POST", {});
      setEnrollment({secret, setup_token});
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const enable = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !enrollment || !mayLeave()) return;
    setBusy(true);
    setProblem("");
    try {
      const {recovery_codes} = await api<{recovery_codes: string[]}>(endpoint, "POST", {password, setup_token: enrollment.setup_token, code});
      setEnrollment(undefined);
      setPassword("");
      setCode("");
      // The account signs in again afterwards; the codes show once, before that.
      setCodes(recovery_codes);
    } catch (error) {
      setCode("");
      const payload = error instanceof APIError ? error.payload as {type?: string} | null : null;
      if (payload?.type === "urn:pressprout:problem:authenticator-setup-expired") {
        setEnrollment(undefined);
        setPassword("");
        setProblem("This setup key expired. Start setup again and replace the old entry in your authenticator app.");
        return;
      }
      if (error instanceof APIError && (error.status === 401 || error.status === 403)) setPassword("");
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  return <dialog ref={dialog} className="ps-panel ps-authenticator" aria-labelledby={headingID}
    onCancel={event => { event.preventDefault(); if (!busy && !codes) close(); }}>
    <h2 id={headingID}>{t("Authenticator app")}</h2>
    {problem && <p role="alert" className="ps-notice">{isAccountMessage(problem) ? t(problem) : problem}</p>}
    {codes ? <>
      <RecoveryCodes codes={codes}/>
      <button type="button" className="ps-primary" onClick={onEnabled}>{t("I saved my recovery codes")}</button>
    </> : enabled ? <p>{t("Your authenticator app is enabled.")}</p> : enrollment ?
      <form onSubmit={event => void enable(event)}>
        <p>{t("Add a time-based account in your authenticator app and enter this setup key.")}</p>
        <p><code className="ps-authenticator-key">{enrollment.secret}</code></p>
        <label>{t("Password")}<input type="password" autoComplete="current-password" required value={password}
          onChange={event => setPassword(event.target.value)} /></label>
        <label>{t("Authenticator code")}<input autoComplete="one-time-code" inputMode="numeric" pattern="[0-9]{6}"
          maxLength={6} required value={code} onChange={event => setCode(event.target.value)} /></label>
        <button type="submit" className="ps-primary" disabled={busy}>{t("Enable authenticator")}</button>
      </form> : <>
        <p>{t("Add a second step to password sign-in using a code from an authenticator app.")}</p>
        <button type="button" className="ps-primary" disabled={busy} onClick={() => void setup()}>{t("Set up authenticator")}</button>
      </>}
    {!codes && <button type="button" className="ps-quiet" disabled={busy} onClick={close}>{t("Close")}</button>}
  </dialog>;
}

/** Recovery codes shown once, with ways to keep them: copy and a text file. */
export function RecoveryCodes({codes}: {codes: readonly string[]}) {
  const t = useMessages(accountMessages);
  const headingID = useId();
  const [copied, setCopied] = useState(false);
  const text = [t("Pressprout recovery codes"), "", ...codes, ""].join("\n");
  return <section className="ps-recovery-codes" aria-labelledby={headingID}>
    <h3 id={headingID}>{t("Save your recovery codes")}</h3>
    <p>{t("Each code signs you in once when you cannot use your authenticator app. Keep them somewhere safe, apart from your device.")}</p>
    <ol className="ps-recovery-code-list">{codes.map(code => <li key={code}><code>{code}</code></li>)}</ol>
    <div className="ps-actions">
      <button type="button" className="rc-button" onClick={() => void navigator.clipboard?.writeText(text).then(() => setCopied(true), () => setCopied(false))}>
        {t("Copy codes")}</button>
      <a className="rc-button" download="pressprout-recovery-codes.txt" href={"data:text/plain;charset=utf-8," + encodeURIComponent(text)}>{t("Download codes")}</a>
    </div>
    {copied && <p role="status">{t("Codes copied.")}</p>}
  </section>;
}
