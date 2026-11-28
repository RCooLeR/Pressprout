import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {accessLost, problemType, readFederation, unlinkFederation} from "./api";
import type {AccountFederation} from "./api";
import {PasswordField} from "./ui/password-field";
import {StatusBadge} from "./ui/status-badge";
import {usersMessages} from "./users-messages";

const providerNames: Readonly<Record<string, string>> = {google: "Google", apple: "Apple", facebook: "Facebook", github: "GitHub"};

// Linked sign-in: whether the account can sign in through the organization's identity provider or
// a social account, and a way to remove the link. Links are made by a site operator (the link
// keeps only a digest of the provider identity, so the provider is not named here).
export function ProfileLinkedSignIn({onDirty, onBusy, close}: {
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void; close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const id = useId();
  const [status, setStatus] = useState<AccountFederation>();
  const [readProblem, setReadProblem] = useState(false);
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState<"" | "check" | "rate" | "missing">("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    readFederation(request.signal).then(result => { if (!request.signal.aborted) setStatus(result); })
      .catch(error => { if (!request.signal.aborted && !accessLost(error)) setReadProblem(true); });
    return () => request.abort();
  }, []);
  useEffect(() => { onDirty(!!password); }, [password, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);

  const unlink = async (event: FormEvent) => {
    event.preventDefault();
    if (saving || !password) return;
    setSaving(true);
    setProblem("");
    setFailure("");
    try {
      await unlinkFederation(password);
      onDirty(false);
      close("", t("Linked sign-in removed. Sign in with your password."));
    } catch (error) {
      if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
      setPassword("");
      const type = problemType(error);
      if (type === "password-check") setProblem("check");
      else if (type === "not-enrolled") setProblem("missing");
      else if (error instanceof APIError && error.status === 429) setProblem("rate");
      else setFailure(errorText(error));
    } finally {
      setSaving(false);
    }
  };

  const providers = status ? [...(status.enabled ? [t("organization")] : []), ...(status.social_providers ?? []).map(name => providerNames[name] ?? name)] : [];
  return <section className="ps-users-section" aria-labelledby="ps-profile-linked">
    <h2 id="ps-profile-linked">{t("Linked sign-in")}</h2>
    <FormTable>
      <FormTableRow label={t("Organization or social account")}>
        {() => <div className="ps-users-stack">
          {!status && !readProblem && <p role="status">{t("Checking linked sign-in…")}</p>}
          {readProblem && <p>{t("Could not check linked sign-in.")}</p>}
          {status && !status.enabled && !status.linked && <p>{t("Organization and social sign-in are not set up on this site.")}</p>}
          {status && (status.enabled || status.linked) && <>
            <p><StatusBadge on={status.linked}>{status.linked ? t("Linked") : t("Not linked")}</StatusBadge>{" "}
              {status.linked ? t("You can sign in with your organization or a social account.") : t("You sign in with your username and password.")}</p>
            {!!providers.length && <p className="ps-muted">{t("Available on this site: {providers}.", {providers: providers.join(", ")})}</p>}
            <p className="ps-muted">{t("A site administrator links an account to a provider identity.")}</p>
          </>}
          {status?.linked && <details className="ps-users-danger-zone">
            <summary>{t("Unlink the account")}</summary>
            <form onSubmit={event => void unlink(event)} noValidate>
              {problem === "check" && <Notice tone="error" inline><p>{t("Check your current password and try again.")}</p></Notice>}
              {problem === "missing" && <Notice tone="warning" inline><p>{t("Your account is not linked any more. Reload the page.")}</p></Notice>}
              {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
              {failure && <Notice tone="error" inline><p>{t("Could not unlink the account.")} <span lang="en">{failure}</span></p></Notice>}
              <label htmlFor={id}>{t("Password")}</label>
              <PasswordField id={id} autoComplete="current-password" value={password} disabled={saving}
                labels={{show: t("Show"), hide: t("Hide")}} onChange={setPassword}/>
              <div><button type="submit" className="btn btn-outline-danger" disabled={saving || !password}>{t("Unlink")}</button></div>
              <p className="ps-muted">{t("Unlinking signs you out everywhere.")}</p>
            </form>
          </details>}
        </div>}
      </FormTableRow>
    </FormTable>
  </section>;
}
