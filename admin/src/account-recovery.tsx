import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError} from "./api";
import {accountMessages} from "./account-messages";
import type {AccountMessage} from "./account-messages";
import {useDeskLanguage, useMessages} from "./desk-language";

/** A password link from mail. An invitation is redeemed like a reset; only its wording differs. */
type ResetLink = {token: string | null; invitation?: boolean};

/** Takes a reset (#reset-password=…) or invitation (#accept-invitation=…) link out of the address bar. */
export function takeResetLink(): ResetLink | null {
  const {hash, pathname, search} = window.location;
  const kind = /^#(reset-password|accept-invitation)(?:=|$)/.exec(hash)?.[1];
  if (!kind) return null;
  window.history.replaceState(window.history.state, "", pathname + search);
  const token = /^#(?:reset-password|accept-invitation)=([A-Za-z0-9_-]{42}[AEIMQUYcgkosw048])$/.exec(hash)?.[1];
  return {token: token ?? null, invitation: kind === "accept-invitation"};
}

export type RecoveryEmailLink = {token: string | null};

/** Takes a recovery address confirmation link (#confirm-recovery-email=…) out of the address bar. */
export function takeRecoveryEmailLink(): RecoveryEmailLink | null {
  const {hash, pathname, search} = window.location;
  if (hash !== "#confirm-recovery-email" && !hash.startsWith("#confirm-recovery-email=")) return null;
  window.history.replaceState(window.history.state, "", pathname + search);
  const token = /^#confirm-recovery-email=([A-Za-z0-9_-]{42}[AEIMQUYcgkosw048])$/.exec(hash)?.[1];
  return {token: token ?? null};
}

// Confirms a recovery address from the link mailed to it. It needs no session, and it asks for a
// click so that a mail scanner opening the link does not confirm the address on its own.
export function ConfirmRecoveryEmail({link, close}: {link: RecoveryEmailLink; close: () => void}) {
  const t = useMessages(accountMessages);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [invalid, setInvalid] = useState(link.token === null);
  const [problem, setProblem] = useState<AccountMessage | "">("");
  const confirm = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || done || invalid || !link.token) return;
    setBusy(true);
    setProblem("");
    try {
      await api("/account-recovery/email/confirm", "POST", {token: link.token});
      setDone(true);
    } catch (error) {
      const status = error instanceof APIError ? error.status : 0;
      if (status === 400) setInvalid(true);
      else if (status === 429) setProblem("Too many attempts. Wait a while and try again.");
      else if (status === 404) setProblem("Password recovery is unavailable. Contact the site operator to recover access.");
      else setProblem("The address could not be confirmed. Try again later.");
    } finally {
      setBusy(false);
    }
  };
  return <form className="ps-panel" onSubmit={event => void confirm(event)}>
    <h1>{t("Confirm your recovery address")}</h1>
    {invalid
      ? <p role="alert" className="ps-notice">{t("This confirmation link is invalid or has expired. Enter the address on your profile again.")}</p>
      : done
        ? <p role="status" className="ps-notice ps-success">{t("Recovery address confirmed. Password reset links go to it from now on.")}</p>
        : <>
          <p className="ps-muted">{t("Use the address this link was sent to for password reset links.")}</p>
          {problem && <p role="alert" className="ps-notice">{t(problem)}</p>}
          <button className="ps-primary" type="submit" disabled={busy}>{t(busy ? "Confirming…" : "Confirm this address")}</button>
        </>}
    <button className="ps-quiet" type="button" disabled={busy} onClick={close}>{t("Back to publishing desk")}</button>
  </form>;
}

export function useRecoveryEnabled(active: boolean) {
  const [enabled, setEnabled] = useState(false);
  useEffect(() => {
    if (!active) return;
    const request = new AbortController();
    api<{enabled: boolean}>("/account-recovery", "GET", undefined, undefined, request.signal)
      .then(result => { if (!request.signal.aborted) setEnabled(result.enabled === true); })
      .catch(() => { if (!request.signal.aborted) setEnabled(false); });
    return () => request.abort();
  }, [active]);
  return enabled;
}

export function RecoveryRequest({username, close}: {username: string; close: () => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(accountMessages);
  const [value, setValue] = useState(username);
  const [busy, setBusy] = useState(false);
  const [accepted, setAccepted] = useState(false);
  const [problem, setProblem] = useState<AccountMessage | "">("");
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || accepted || !value.trim()) return;
    setBusy(true);
    setProblem("");
    try {
      await api("/account-recovery/request", "POST", {username: value.trim()}, undefined, undefined, {acceptLanguage: locale});
      setValue("");
      setAccepted(true);
    } catch (error) {
      const status = error instanceof APIError ? error.status : 0;
      if (status === 429) setProblem("Too many recovery requests. Wait a while and try again.");
      else if (status === 404) setProblem("Password recovery is unavailable. Contact the site operator to recover access.");
      else setProblem("The recovery request could not be sent. Try again later.");
    } finally {
      setBusy(false);
    }
  };
  return <form className="ps-panel" onSubmit={event => void submit(event)}>
    <h1>{t("Reset your password")}</h1>
    {problem && <p role="alert" className="ps-notice">{t(problem)}</p>}
    {accepted
      ? <p role="status" className="ps-notice ps-success">{t("If this account can receive password reset email, a link will be sent.")}</p>
      : <>
        <label>{t("Username")}<input autoComplete="username" autoCapitalize="none" required value={value}
          onChange={event => setValue(event.target.value)} /></label>
        <button className="ps-primary" type="submit" disabled={busy || !value.trim()}>
          {t(busy ? "Sending…" : "Send reset link")}
        </button>
      </>}
    <button className="ps-quiet" type="button" disabled={busy} onClick={close}>{t("Back to sign in")}</button>
  </form>;
}

export function ResetPassword({link, close, complete}: {link: ResetLink; close: () => void; complete: () => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(accountMessages);
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [busy, setBusy] = useState(false);
  const [invalid, setInvalid] = useState(link.token === null);
  const [problem, setProblem] = useState<AccountMessage | "">("");
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !link.token || invalid) return;
    if (password !== confirmation) {
      setProblem("The passwords do not match.");
      return;
    }
    setBusy(true);
    setProblem("");
    try {
      await api("/account-recovery/reset", "POST", {token: link.token, password}, undefined, undefined, {acceptLanguage: locale});
      complete();
    } catch (error) {
      const status = error instanceof APIError ? error.status : 0;
      if (status === 400) {
        setInvalid(true);
        setPassword("");
        setConfirmation("");
      } else if (status === 422) {
        setProblem("Use at least 15 characters and at most 1024 UTF-8 bytes.");
      } else if (status === 429) {
        setProblem("Too many attempts. Wait a while and try again.");
      } else if (status === 404) {
        setProblem("Password recovery is unavailable. Contact the site operator to recover access.");
      } else {
        setProblem("The password could not be reset. Try again later.");
      }
    } finally {
      setBusy(false);
    }
  };
  return <form className="ps-panel" onSubmit={event => void submit(event)}>
    <h1>{t(link.invitation ? "Choose your password" : "Choose a new password")}</h1>
    {invalid
      ? <p role="alert" className="ps-notice">{t(link.invitation
        ? "This invitation link is invalid or has expired. Request a password reset with your username on the sign-in page or ask the site administrator to send a reset link."
        : "This reset link is invalid or has expired. Request a new link from the sign-in page.")}</p>
      : <>
        {link.invitation && <p>{t("Welcome! Choose the password for the account you were invited to, then sign in with the username from the email.")}</p>}
        <p className="ps-muted" id="ps-reset-password-help">{t("Use at least 15 characters and at most 1024 UTF-8 bytes.")}</p>
        {problem && <p role="alert" className="ps-notice">{t(problem)}</p>}
        <label>{t("New password")}<input type="password" autoComplete="new-password" required value={password}
          aria-describedby="ps-reset-password-help" onChange={event => setPassword(event.target.value)} /></label>
        <label>{t("Confirm new password")}<input type="password" autoComplete="new-password" required value={confirmation}
          onChange={event => setConfirmation(event.target.value)} /></label>
        <button className="ps-primary" type="submit" disabled={busy}>{t(link.invitation ? (busy ? "Saving…" : "Save password") : (busy ? "Resetting…" : "Reset password"))}</button>
      </>}
    <button className="ps-quiet" type="button" disabled={busy} onClick={close}>{t("Back to publishing desk")}</button>
  </form>;
}
