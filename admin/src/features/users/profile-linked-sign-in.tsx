import {useEffect, useId, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {deskHref} from "../../desk/router";
import {useMessages} from "../../desk-language";
import {openAuthorizationURL} from "../../passive-sign-in";
import {accessLost, problemType, readFederation, startFederationLink, unlinkFederation} from "./api";
import type {AccountFederation} from "./api";
import {identityMessages} from "./identity-messages";
import {PasswordField} from "./ui/password-field";
import {StatusBadge} from "./ui/status-badge";
import {usersMessages} from "./users-messages";

const providerNames: Readonly<Record<string, string>> = {google: "Google", apple: "Apple", facebook: "Facebook", github: "GitHub"};

/** How a link that went to the provider came back: "failed" or "taken" (another account holds the identity). */
export type LinkOutcome = "" | "failed" | "taken";

// Linked sign-in: whether the account can sign in through the organization's identity provider or
// a social account. The holder links one after confirming the password: the browser goes to the
// provider and comes back to sign-in (the link ends every session) or, if it failed, here. The
// link keeps only a digest of the provider identity, so the provider is not named.
export function ProfileLinkedSignIn({outcome, onDirty, onBusy, close}: {
  outcome: LinkOutcome; onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
  close: (message?: string, notice?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const ti = useMessages(identityMessages);
  const id = useId();
  const [status, setStatus] = useState<AccountFederation>();
  const [readProblem, setReadProblem] = useState(false);
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState<"" | "check" | "rate" | "missing" | "linked" | "provider">("");
  const [failure, setFailure] = useState("");
  const [saving, setSaving] = useState(false);
  const [shownOutcome, setShownOutcome] = useState(outcome);
  const [selection, setSelectedProvider] = useState<string | null>(null);
  const [linkingOpen, setLinkingOpen] = useState(outcome !== "");
  useEffect(() => {
    const request = new AbortController();
    readFederation(request.signal).then(result => { if (!request.signal.aborted) setStatus(result); })
      .catch(error => { if (!request.signal.aborted && !accessLost(error)) setReadProblem(true); });
    return () => request.abort();
  }, []);
  useEffect(() => { onDirty(!!password); }, [password, onDirty]);
  useEffect(() => { onBusy(saving); }, [saving, onBusy]);

  const refused = (error: unknown) => {
    if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
    setPassword("");
    const type = problemType(error);
    if (type === "password-check") setProblem("check");
    else if (type === "not-enrolled") setProblem("missing");
    else if (type === "already-linked") setProblem("linked");
    else if (type === "provider-unavailable") setProblem("provider");
    else if (error instanceof APIError && error.status === 429) setProblem("rate");
    else setFailure(errorText(error));
  };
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
      refused(error);
    } finally {
      setSaving(false);
    }
  };
  // The provider's page replaces the desk, so the busy state stays until the browser leaves.
  const link = async (provider?: string) => {
    if (saving || !password) return;
    setSaving(true);
    setProblem("");
    setFailure("");
    setShownOutcome("");
    try {
      const {authorization_url} = await startFederationLink(password, provider);
      onDirty(false);
      setPassword("");
      openAuthorizationURL(authorization_url);
    } catch (error) {
      refused(error);
      setSaving(false);
    }
  };

  const social = status?.social_providers ?? [];
  const direct = status?.direct_provider;
  const selectedProvider = selection ?? direct;
  const providers = status ? [...(status.enabled && !direct ? [t("organization")] : []), ...social.map(name => providerNames[name] ?? name)] : [];
  const problems = <>
    {problem === "check" && <Notice tone="error" inline><p>{t("Check your current password and try again.")}</p></Notice>}
    {problem === "missing" && <Notice tone="warning" inline><p>{t("Your account is not linked any more. Reload the page.")}</p></Notice>}
    {problem === "linked" && <Notice tone="warning" inline><p>{ti("Your account is linked already. Reload the page.")}</p></Notice>}
    {problem === "provider" && <Notice tone="error" inline><p>{ti("This sign-in method is not offered on this site any more. Reload the page.")}</p></Notice>}
    {problem === "rate" && <Notice tone="error" inline><p>{t("Too many attempts. Wait a while and try again.")}</p></Notice>}
  </>;
  return <section className="ps-users-section" aria-labelledby="ps-profile-linked">
    <h2 id="ps-profile-linked">{t("Linked sign-in")}</h2>
    {shownOutcome === "failed" && <Notice tone="error"><p>{ti("The account was not linked. Start again and finish at the provider within five minutes.")}</p></Notice>}
    {shownOutcome === "taken" && <Notice tone="error"><p>{ti("That identity is already linked to another account on this site. Sign in at the provider with another identity, or ask a site administrator.")}</p></Notice>}
    <FormTable>
      <FormTableRow label={t("Organization or social account")}>
        {() => <div className="ps-users-stack">
          {!status && !readProblem && <p role="status">{t("Checking linked sign-in…")}</p>}
          {readProblem && <p>{t("Could not check linked sign-in.")}</p>}
          {status && !status.enabled && !status.linked && <>
            <p>{t("Organization and social sign-in are not set up on this site.")}</p>
            <p className="ps-muted">Site administrators can configure Google or OpenID Connect sign-in using the guide in <a href={deskHref("security/login")}>Security › Login security</a>.</p>
          </>}
          {status && (status.enabled || status.linked) && <>
            <p><StatusBadge on={status.enabled && status.linked}>
              {!status.enabled ? ti("Linked, provider unavailable") : status.linked ? t("Linked") : t("Not linked")}
            </StatusBadge>{" "}
              {status.enabled && status.linked ? t("You can sign in with your organization or a social account.") : t("You sign in with your username and password.")}</p>
            {!!providers.length && <p className="ps-muted">{t("Available on this site: {providers}.", {providers: providers.join(", ")})}</p>}
          </>}
          {status?.enabled && !status.linked && <div className="ps-users-link-zone">
            {!linkingOpen && !problem && !failure ? (
              <div className="ps-users-actions">
                {!direct && <button type="button" className="ps-primary btn btn-primary" disabled={saving}
                  onClick={() => { setSelectedProvider(null); setLinkingOpen(true); }}>{ti("Link your organization account")}</button>}
                {social.map(provider => <button key={provider} type="button" className={direct === provider ? "ps-primary btn btn-primary" : "rc-button"} data-provider={provider} disabled={saving}
                  onClick={() => { setSelectedProvider(provider); setLinkingOpen(true); }}>{ti("Link a {provider} account", {provider: providerNames[provider] ?? provider})}</button>)}
              </div>
            ) : (
              <form className="ps-users-danger-zone" onSubmit={event => { event.preventDefault(); void link(selectedProvider ?? undefined); }} noValidate>
                {problems}
                {failure && <Notice tone="error" inline><p>{ti("Could not start linking.")} <span lang="en">{failure}</span></p></Notice>}
                <p className="ps-muted">{ti("Confirm your password, then sign in at the provider. Linking signs you out everywhere; sign in again afterwards.")}</p>
                <label htmlFor={id + "-link"}>{t("Password")}</label>
                <PasswordField id={id + "-link"} autoComplete="current-password" value={password} disabled={saving}
                  labels={{show: t("Show"), hide: t("Hide")}} onChange={setPassword}/>
                <div className="ps-users-actions">
                  {selectedProvider ? (
                    <button type="submit" className="ps-primary btn btn-primary" data-provider={selectedProvider} disabled={saving || !password}>
                      {ti("Link a {provider} account", {provider: providerNames[selectedProvider] ?? selectedProvider})}
                    </button>
                  ) : (
                    <>
                      <button type="submit" className="ps-primary btn btn-primary" disabled={saving || !password}>{ti("Link your organization account")}</button>
                      {social.map(provider => <button key={provider} type="button" className="rc-button" data-provider={provider} disabled={saving || !password}
                        onClick={() => void link(provider)}>{ti("Link a {provider} account", {provider: providerNames[provider] ?? provider})}</button>)}
                    </>
                  )}
                  <button type="button" className="rc-button" disabled={saving} onClick={() => { setLinkingOpen(false); setSelectedProvider(null); setPassword(""); setProblem(""); setFailure(""); }}>
                    {ti("Cancel")}
                  </button>
                </div>
              </form>
            )}
          </div>}
          {status?.linked && <details className="ps-users-danger-zone">
            <summary>{t("Unlink the account")}</summary>
            <form onSubmit={event => void unlink(event)} noValidate>
              {problems}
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
