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
      await api(endpoint, "POST", {password, setup_token: enrollment.setup_token, code});
      setEnrollment(undefined);
      setPassword("");
      setCode("");
      onEnabled();
    } catch (error) {
      setCode("");
      if (error instanceof APIError && error.status === 401) setPassword("");
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  return <dialog ref={dialog} className="ps-panel ps-authenticator" aria-labelledby={headingID}
    onCancel={event => { event.preventDefault(); if (!busy) close(); }}>
    <h2 id={headingID}>{t("Authenticator app")}</h2>
    {problem && <p role="alert" className="ps-notice">{isAccountMessage(problem) ? t(problem) : problem}</p>}
    {enabled ? <p>{t("Your authenticator app is enabled.")}</p> : enrollment ?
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
    <button type="button" className="ps-quiet" disabled={busy} onClick={close}>{t("Close")}</button>
  </dialog>;
}
