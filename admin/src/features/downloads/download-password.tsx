import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatCount} from "./download-format";
import {savePassword} from "./downloads-api";
import type {DownloadDetail, PasswordState} from "./downloads-api";
import {downloadsMessages} from "./downloads-messages";
import {Badge} from "./ui/badge";

const minimumLength = 15;

type Outcome = "set" | "changed" | "cleared" | "stale" | "short" | "failed";

// The package password: readers unlock with it before any terms. The server keeps only a
// verifier; this box sends a new password or a clear request at the policy version it showed,
// and a stale edit gets the current state back to review.
export function DownloadPassword({detail, deny, onDirty, onBusy, onSaved}: {
  detail: DownloadDetail; deny: (error: unknown) => boolean;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; onSaved: (state: PasswordState) => void;
}) {
  const t = useMessages(downloadsMessages);
  const {locale} = useDeskLanguage();
  const field = useId();
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>();
  const [problem, setProblem] = useState("");
  const short = secret !== "" && [...secret].length < minimumLength;
  const closed = detail.revoked;
  useEffect(() => { onDirty(secret !== ""); }, [secret, onDirty]);
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);

  const save = async (change: {password: string} | {clear: true}) => {
    setBusy(true);
    setOutcome(undefined);
    setProblem("");
    const enabling = "password" in change;
    try {
      const state = await savePassword(detail.package_id, detail.password_version, change);
      setSecret("");
      onSaved(state);
      setOutcome(!enabling ? "cleared" : detail.password_protected ? "changed" : "set");
    } catch (error) {
      if (deny(error)) return;
      if (error instanceof APIError && error.status === 412 && error.payload && typeof error.payload === "object") {
        onSaved(error.payload as PasswordState);
        setOutcome("stale");
      } else if (error instanceof APIError && error.status === 422) setOutcome("short");
      else { setOutcome("failed"); setProblem(errorText(error)); }
    } finally {
      setBusy(false);
    }
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!busy && secret && !short) void save({password: secret});
  };
  const message: Record<Outcome, string> = {
    set: t("Password set. Readers unlock with it before downloading."),
    changed: t("Password changed. Readers unlock again with the new one."),
    cleared: t("Password removed."),
    stale: t("Someone else changed the password. Review its state and try again."),
    short: t("Use a password of at least 15 characters."),
    failed: t("Could not save the password."),
  };

  return <form className="ps-dl-box" onSubmit={submit}>
    <p className="ps-dl-inline">
      {detail.password_protected ? <Badge tone="info">{t("On")}</Badge> : <Badge tone="off">{t("Off")}</Badge>}
      <span className="ps-dl-meta">{t("Policy version {version}", {version: formatCount(detail.password_version, locale)})}</span>
    </p>
    {outcome && <Notice tone={outcome === "set" || outcome === "changed" || outcome === "cleared" ? "success" : outcome === "stale" ? "warning" : "error"} inline>
      <p>{message[outcome]} {problem && <span lang="en">{problem}</span>}</p>
    </Notice>}
    {!closed && <>
      <label htmlFor={field}>{detail.password_protected ? t("New password") : t("Password")}</label>
      <input id={field} type="password" autoComplete="new-password" value={secret} disabled={busy} aria-invalid={short}
        aria-describedby={`${field}-help`} onChange={event => setSecret(event.target.value)}/>
      <p id={`${field}-help`} className="ps-dl-help">{short ? t("Use a password of at least 15 characters.")
        : t("At least 15 characters. Readers enter it before any terms; changing it asks every reader again.")}</p>
      <div className="ps-dl-box-actions">
        <button type="submit" className="rc-button rc-button-primary" disabled={busy || !secret || short}>
          {detail.password_protected ? t("Change password") : t("Set password")}</button>
        {detail.password_protected && <button type="button" className="ps-dl-danger-link" disabled={busy}
          onClick={() => { if (window.confirm(t("Remove the password? Readers will download with their grant alone."))) void save({clear: true}); }}>
          {t("Remove password")}</button>}
      </div>
    </>}
    {closed && <p className="ps-dl-help">{t("A revoked download keeps its password state.")}</p>}
  </form>;
}
