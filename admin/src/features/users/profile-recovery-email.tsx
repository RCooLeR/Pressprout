import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {accessLost, cancelRecoveryEmailChange, problemType, readRecoveryEmail, removeRecoveryEmail, requestRecoveryEmail} from "./api";
import type {RecoveryEmailStatus} from "./api";
import {identityMessages} from "./identity-messages";
import {PasswordField} from "./ui/password-field";
import {StatusBadge} from "./ui/status-badge";
import {usersMessages} from "./users-messages";

type Problem = "" | "check" | "rate" | "email" | "unchanged" | "no-pending" | "missing" | "disabled";

// Account recovery: the address that receives password reset links. A new address is used only
// after the holder opens the confirmation link mailed to it; removing it needs the password too.
// Neither ends a session.
export function ProfileRecoveryEmail({onDirty, onBusy, close}: {
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const {locale} = useDeskLanguage();
  const id = useId();
  const [status, setStatus] = useState<RecoveryEmailStatus>();
  const [readProblem, setReadProblem] = useState(false);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [removePassword, setRemovePassword] = useState("");
  const [problem, setProblem] = useState<Problem>("");
  const [failure, setFailure] = useState("");
  const [sent, setSent] = useState("");
  const [cancelPassword, setCancelPassword] = useState("");
  const [removed, setRemoved] = useState<"" | "pending" | "all">("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    readRecoveryEmail(request.signal).then(result => { if (!request.signal.aborted) setStatus(result); })
      .catch(error => { if (!request.signal.aborted && !accessLost(error)) setReadProblem(true); });
    return () => request.abort();
  }, []);
  useEffect(() => { onDirty(!!(email || password || cancelPassword || removePassword)); }, [email, password, cancelPassword, removePassword, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);

  const refused = (error: unknown) => {
    if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
    const type = problemType(error);
    if (type === "password-check") setProblem("check");
    else if (type === "email") setProblem("email");
    else if (type === "unchanged") setProblem("unchanged");
    else if (type === "not-enrolled") setProblem("missing");
    else if (type === "recovery-disabled") setProblem("disabled");
    else if (error instanceof APIError && error.status === 429) setProblem("rate");
    else setFailure(errorText(error));
  };
  const begin = () => { setSaving(true); setProblem(""); setFailure(""); setSent(""); setRemoved(""); };
  const request = async (event: FormEvent) => {
    event.preventDefault();
    const address = email.trim();
    if (saving || !address || !password) return;
    begin();
    try {
      const {pending} = await requestRecoveryEmail(password, address, locale);
      setStatus(previous => previous && {...previous, pending});
      setSent(pending.email);
      setEmail("");
    } catch (error) {
      refused(error);
    } finally {
      setPassword("");
      setSaving(false);
    }
  };
  const remove = async (event: FormEvent, scope: "pending" | "all") => {
    event.preventDefault();
    const pending = scope === "pending";
    if (saving || !(pending ? cancelPassword : removePassword)) return;
    begin();
    try {
      if (pending) {
        await cancelRecoveryEmailChange(cancelPassword);
        setStatus(previous => previous && {...previous, pending: undefined});
      } else {
        await removeRecoveryEmail(removePassword);
        setStatus(previous => previous && {available: previous.available});
      }
      setRemoved(scope);
    } catch (error) {
      if (pending && problemType(error) === "not-enrolled") setProblem("no-pending");
      else refused(error);
    } finally {
      setCancelPassword("");
      setRemovePassword("");
      setSaving(false);
    }
  };

  const time = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"});
  const problems = <>
    {problem === "check" && <Notice tone="error" inline><p>{t("Check your current password and try again.")}</p></Notice>}
    {problem === "email" && <Notice tone="error" inline><p>{ti("Enter one email address such as name@example.org.")}</p></Notice>}
    {problem === "unchanged" && <Notice tone="warning" inline><p>{ti("This is already your recovery address.")}</p></Notice>}
    {problem === "no-pending" && <Notice tone="warning" inline><p>{ti("There is no pending change. Reload the page.")}</p></Notice>}
    {problem === "missing" && <Notice tone="warning" inline><p>{ti("Your account has no recovery address any more. Reload the page.")}</p></Notice>}
    {problem === "disabled" && <Notice tone="error" inline><p>{ti("Password recovery by email is not set up on this site.")}</p></Notice>}
    {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
    {failure && <Notice tone="error" inline><p>{ti("Could not change the recovery address.")} <span lang="en">{failure}</span></p></Notice>}
  </>;
  return <section className="ps-users-section" aria-labelledby="ps-profile-recovery">
    <h2 id="ps-profile-recovery">{ti("Account recovery")}</h2>
    {sent && <Notice tone="success"><p>{ti("We sent a confirmation link to {email}. The address is used once you open the link.", {email: sent})}</p></Notice>}
    {removed && <Notice tone="success"><p>{ti(removed === "pending" ? "Pending change canceled." : "Recovery address removed.")}</p></Notice>}
    {problems}
    <FormTable>
      <FormTableRow label={ti("Recovery email")}>
        {() => <div className="ps-users-stack">
          {!status && !readProblem && <p role="status">{ti("Checking your recovery address…")}</p>}
          {readProblem && <p>{ti("Could not check your recovery address.")}</p>}
          {status && <>
            <p><StatusBadge on={!!status.email}>{status.email ? ti("Set") : ti("Not set")}</StatusBadge>{" "}
              {status.email ? <bdi className="ps-users-address">{status.email}</bdi> : ti("Without one, only a site administrator can restore your access.")}</p>
            {status.pending && <p className="ps-users-pending">
              {ti("Waiting for confirmation: {email}. Open the link in that mailbox before {time}.",
                {email: status.pending.email, time: time.format(new Date(status.pending.expires_at))})}
            </p>}
            {!status.available && <p className="ps-muted">{ti("Password recovery by email is not set up on this site.")}</p>}
          </>}
          {status?.pending && <details className="ps-users-danger-zone">
            <summary>{ti("Cancel pending change")}</summary>
            <form onSubmit={event => void remove(event, "pending")} noValidate>
              <label htmlFor={id + "-cancel"}>{t("Password")}</label>
              <PasswordField id={id + "-cancel"} autoComplete="current-password" value={cancelPassword} disabled={saving}
                labels={{show: t("Show"), hide: t("Hide")}} onChange={setCancelPassword}/>
              <div><button type="submit" className="btn btn-outline-danger" disabled={saving || !cancelPassword}>{ti("Cancel pending change")}</button></div>
            </form>
          </details>}
          {status?.available && <details className="ps-users-danger-zone ps-users-link-zone" open={!!problem || !!failure || !status.email}>
            <summary>{status.email ? ti("Change the recovery address") : ti("Add a recovery address")}</summary>
            <form onSubmit={event => void request(event)} noValidate>
              <label htmlFor={id + "-email"}>{ti("New address")}</label>
              <input id={id + "-email"} className="form-control" type="email" autoComplete="email" inputMode="email" maxLength={254}
                value={email} disabled={saving} onChange={event => setEmail(event.target.value)}/>
              <label htmlFor={id + "-password"}>{t("Password")}</label>
              <PasswordField id={id + "-password"} autoComplete="current-password" value={password} disabled={saving}
                labels={{show: t("Show"), hide: t("Hide")}} onChange={setPassword}/>
              <div><button type="submit" className="ps-primary btn btn-primary" disabled={saving || !email.trim() || !password}>{ti("Send confirmation link")}</button></div>
              <p className="ps-muted">{ti("The link works once, for 24 hours. Until then your current address stays in use.")}</p>
            </form>
          </details>}
          {status?.email && <details className="ps-users-danger-zone">
            <summary>{ti("Remove the recovery address")}</summary>
            <form onSubmit={event => void remove(event, "all")} noValidate>
              <label htmlFor={id + "-remove"}>{t("Password")}</label>
              <PasswordField id={id + "-remove"} autoComplete="current-password" value={removePassword} disabled={saving}
                labels={{show: t("Show"), hide: t("Hide")}} onChange={setRemovePassword}/>
              <div><button type="submit" className="btn btn-outline-danger" disabled={saving || !removePassword}>{ti("Remove address")}</button></div>
              <p className="ps-muted">{ti("A password reset link you already received stops working.")}</p>
            </form>
          </details>}
        </div>}
      </FormTableRow>
    </FormTable>
  </section>;
}
