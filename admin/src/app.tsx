import {Fragment, useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, can, errorText, sessionExpired} from "./api";
import type {Session} from "./api";
import {ConfirmRecoveryEmail, RecoveryRequest, ResetPassword, takeRecoveryEmailLink, takeResetLink, useRecoveryEnabled} from "./account-recovery";
import {accountMessages, isAccountMessage} from "./account-messages";
import {DeskLanguageSelect, useDeskLanguage, useDocumentTitle, useMessages} from "./desk-language";
import {Brand} from "./desk-brand";
import {DeskThemeToggle} from "./desk-theme";
import {setDeskTimeZone} from "./desk-time";
import {setSiteLocalesReadable} from "./hooks/use-site-locales";
import {openSignInURL, reservePassiveSignIn} from "./passive-sign-in";

const brand = <>
  <Brand/>
  <div className="ps-login-tools"><DeskLanguageSelect/><DeskThemeToggle/></div>
</>;

const socialSignInLabels = {
  google: "Sign in with Google",
  apple: "Sign in with Apple",
  facebook: "Sign in with Facebook",
  github: "Sign in with GitHub",
} as const;
const socialProviderNames = {google: "Google", apple: "Apple", facebook: "Facebook", github: "GitHub"};
type SocialProvider = keyof typeof socialSignInLabels;

function isSocialProvider(value: unknown): value is SocialProvider {
  return typeof value === "string" && Object.hasOwn(socialSignInLabels, value);
}

function Login({start, initialError, notice, recoveryEnabled, allowPassive, account = ""}: {
  account?: string;
  start: (session: Session) => void; initialError: string; notice: string; recoveryEnabled: boolean; allowPassive: boolean;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(accountMessages);
  const host = window.location.host;
  useDocumentTitle(`${t("Publishing desk")} · ${host}`);
  const [username, setUsername] = useState(account);
  const [password, setPassword] = useState("");
  const [requiresCode, setRequiresCode] = useState(false);
  const [code, setCode] = useState("");
  // A recovery code stands in for the authenticator code once.
  const [useRecoveryCode, setUseRecoveryCode] = useState(false);
  const [problem, setProblem] = useState(initialError);
  const [submitting, setSubmitting] = useState<"local" | "organization" | SocialProvider>();
  const busy = submitting !== undefined;
  const [loadingChoices, setLoadingChoices] = useState(true);
  const [choicesFailed, setChoicesFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [failedArtwork, setFailedArtwork] = useState("");
  const appleLocale = locale.split("-")[0];
  const [requestRecovery, setRequestRecovery] = useState(false);
  const [sharedLogin, setSharedLogin] = useState(false);
  const [socialProviders, setSocialProviders] = useState<SocialProvider[]>([]);
  const [passivePending, setPassivePending] = useState(false);
  const localChoice = useRef(false);
  const codeInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (requiresCode) codeInput.current?.focus();
  }, [requiresCode, useRecoveryCode]);
  useEffect(() => {
    const request = new AbortController();
    setLoadingChoices(true);
    setChoicesFailed(false);
    api<{enabled: boolean; passive?: boolean; direct_provider?: string; social_providers?: unknown}>("/federation", "GET", undefined, undefined, request.signal)
      .then(async result => {
        if (request.signal.aborted) return;
        setLoadingChoices(false);
        const direct = isSocialProvider(result.direct_provider) ? result.direct_provider : undefined;
        setSharedLogin(result.enabled === true && !direct);
        const providers = direct ? [direct] : Array.isArray(result.social_providers) ? result.social_providers.filter(isSocialProvider) : [];
        setSocialProviders(result.enabled === true ? [...new Set(providers)] : []);
        if (result.enabled !== true || result.passive !== true || !allowPassive || localChoice.current ||
            !reservePassiveSignIn()) return;
        setPassivePending(true);
        try {
          const {authorization_url} = await api<{authorization_url: string}>(
            "/federation/start", "POST", {passive: true}, undefined, request.signal);
          if (!request.signal.aborted && !localChoice.current) openSignInURL(authorization_url);
        } catch {
          // Explicit choices remain available after passive sign-in fails.
        } finally {
          if (!request.signal.aborted) setPassivePending(false);
        }
      })
      .catch(() => {
        if (request.signal.aborted) return;
        setLoadingChoices(false);
        setChoicesFailed(true);
      });
    return () => request.abort();
  }, [allowPassive, attempt]);
  const startSharedLogin = async (provider?: SocialProvider) => {
    if (busy || passivePending) return;
    localChoice.current = true;
    reservePassiveSignIn();
    setSubmitting(provider ?? "organization"); setProblem("");
    try {
      const result = await api<{authorization_url: string}>("/federation/start", "POST", provider ? {provider} : {});
      openSignInURL(result.authorization_url);
    } catch (error) {
      setProblem(errorText(error));
      setSubmitting(undefined);
    }
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    localChoice.current = true;
    reservePassiveSignIn();
    setSubmitting("local"); setProblem("");
    const factor = !requiresCode ? {} : useRecoveryCode ? {recovery_code: code} : {code};
    try { start(await api<Session>("/session", "POST", {username, password, ...factor})); }
    catch (error) {
      const payload = error instanceof APIError ? error.payload as {type?: string} | null : null;
      if (error instanceof APIError && error.status === 401 && payload?.type === "urn:pressprout:problem:authenticator-required") {
        setRequiresCode(true);
        setProblem("Enter your authenticator code.");
      } else {
        setProblem(errorText(error));
      }
      setCode("");
    }
    finally { setSubmitting(undefined); }
  };
  return <main className="ps-login">
    {brand}
    {requestRecovery ? <RecoveryRequest username={username} close={() => setRequestRecovery(false)} /> :
    <form className="ps-panel" onFocus={() => { localChoice.current = true; }} onSubmit={event => void submit(event)}>
      <h1>{t("Publishing desk")}</h1>
      <bdi className="ps-muted text-break">{host}</bdi>
      <span role="status" className="visually-hidden">{submitting === "local" ? t("Signing in…") : ""}</span>
      {notice && <p role="status" className="ps-notice ps-success">{isAccountMessage(notice) ? t(notice) : notice}</p>}
      {problem && <p role="alert" className="ps-notice">
        {isAccountMessage(problem) ? t(problem) : locale === "en" ? problem :
          <>{t("The request could not be completed.")} <span lang="en">{problem}</span></>}
      </p>}
      <label>{t("Username")}<input autoComplete="username" autoCapitalize="none" required value={username} onChange={event => {
        setUsername(event.target.value);
        setRequiresCode(false);
        setUseRecoveryCode(false);
        setCode("");
      }} /></label>
      <label>{t("Password")}<input autoComplete="current-password" required type="password" value={password} onChange={event => setPassword(event.target.value)} /></label>
      {requiresCode && !useRecoveryCode && <label>{t("Authenticator code")}<input ref={codeInput} autoComplete="one-time-code"
        inputMode="numeric" pattern="[0-9]{6}" maxLength={6} required value={code} onChange={event => setCode(event.target.value)} /></label>}
      {requiresCode && useRecoveryCode && <label>{t("Recovery code")}<input ref={codeInput} autoComplete="off" autoCapitalize="none"
        spellCheck={false} maxLength={16} required value={code} onChange={event => setCode(event.target.value)} /></label>}
      {requiresCode && <button type="button" className="ps-quiet" disabled={busy} onClick={() => {
        setUseRecoveryCode(!useRecoveryCode);
        setCode("");
      }}>{t(useRecoveryCode ? "Use your authenticator app" : "Use a recovery code")}</button>}
      <button className="ps-primary" type="submit" disabled={busy}>{t(submitting === "local" ? "Signing in…" : "Sign in")}</button>
      {loadingChoices && <p role="status">{t("Loading sign-in options…")}</p>}
      {choicesFailed && <div role="alert">
        <p>{t("Could not load sign-in options.")}</p>
        <button type="button" disabled={busy} onClick={() => setAttempt(value => value + 1)}>{t("Retry")}</button>
      </div>}
      {sharedLogin && <button type="button" aria-disabled={busy || passivePending} onClick={() => void startSharedLogin()}>{t("Sign in with your organization")}</button>}
      {submitting === "organization" && <p role="status">{t("Opening organization sign-in…")}</p>}
      {socialProviders.map(provider =>
        <Fragment key={provider}>
          <button type="button" className="ps-social-button" data-provider={provider}
            aria-disabled={busy || passivePending} onClick={() => void startSharedLogin(provider)}>
            {provider === "google" && <img src="/admin/social/google.png" alt="" width={18} height={18} />}
            {provider === "apple" && ["en", "pl", "uk"].includes(appleLocale) && failedArtwork !== appleLocale &&
              <img key={appleLocale} src={`/admin/social/apple-${appleLocale}.png`} alt="" width={232} height={40}
                onError={() => setFailedArtwork(appleLocale)}/>}
            <span>{t(socialSignInLabels[provider])}</span>
          </button>
          {submitting === provider && <p role="status">{t("Opening {provider}…", {provider: socialProviderNames[provider]})}</p>}
        </Fragment>
      )}
      {recoveryEnabled && <button className="ps-quiet" type="button" disabled={busy} onClick={() => {
        reservePassiveSignIn();
        localChoice.current = true;
        setPassword("");
        setRequiresCode(false);
        setCode("");
        setRequestRecovery(true);
      }}>{t("Forgot your password?")}</button>}
    </form>}
  </main>;
}

export function App({initialResetLink, initialConfirmLink, initialProblem, initialNotice, localSignIn}: {
  initialResetLink: ReturnType<typeof takeResetLink>; initialConfirmLink: ReturnType<typeof takeRecoveryEmailLink>;
  initialProblem: string; initialNotice: string; localSignIn: boolean;
}) {
  const t = useMessages(accountMessages);
  const [session, setSession] = useState<Session | null>();
  // Every screen shows times in the site's zone from General settings.
  setDeskTimeZone(session?.site_dates?.time_zone);
  setSiteLocalesReadable(can(session, "settings"));
  const [problem, setProblem] = useState(initialProblem);
  const [workspace, setWorkspace] = useState<typeof import("./workspace") | null>();
  const [reset, setReset] = useState({link: initialResetLink, revision: 0});
  const {link: resetLink, revision: resetRevision} = reset;
  const [notice, setNotice] = useState(initialNotice);
  const [confirm, setConfirm] = useState({link: initialConfirmLink, revision: 0});
  const confirmLink = confirm.link;
  const [allowPassive, setAllowPassive] = useState(!localSignIn && !initialResetLink && !initialConfirmLink);
  const [expired, setExpired] = useState(false);
  const recoveryEnabled = useRecoveryEnabled((session === null || expired) && !resetLink);
  useEffect(() => {
    if (!session) { setExpired(false); return; }
    const expire = () => setExpired(true);
    window.addEventListener(sessionExpired, expire);
    return () => window.removeEventListener(sessionExpired, expire);
  }, [session]);
  // Settings › Modules reads the session again so screens and menus follow a module change.
  const refreshSession = useCallback(async () => { setSession(await api<Session>("/session")); }, []);
  useEffect(() => {
    const openResetLink = () => {
      const confirmation = takeRecoveryEmailLink();
      if (confirmation) {
        reservePassiveSignIn();
        setAllowPassive(false);
        setConfirm(previous => ({link: confirmation, revision: previous.revision + 1}));
        return;
      }
      const link = takeResetLink();
      if (!link) return;
      setSession(undefined);
      setProblem("");
      reservePassiveSignIn();
      setAllowPassive(false);
      setNotice("");
      setReset(previous => ({link, revision: previous.revision + 1}));
    };
    window.addEventListener("hashchange", openResetLink);
    openResetLink();
    return () => window.removeEventListener("hashchange", openResetLink);
  }, []);
  useEffect(() => {
    if (resetLink || session !== undefined) return;
    const request = new AbortController();
    api<Session>("/session", "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) setSession(result);
    }, error => {
      if (request.signal.aborted) return;
      if (!(error instanceof APIError && error.status === 401)) setProblem(errorText(error));
      setSession(null);
    });
    return () => request.abort();
  }, [resetLink, session]);
  const showWorkspace = !!session && !resetLink;
  useEffect(() => {
    if (!showWorkspace || workspace !== undefined) return;
    let active = true;
    void import("./workspace").then(module => {
      if (active) setWorkspace(module);
    }, () => {
      if (active) setWorkspace(null);
    });
    return () => { active = false; };
  }, [showWorkspace, workspace]);
  if (confirmLink) return <main className="ps-login">
    {brand}
    <ConfirmRecoveryEmail key={confirm.revision} link={confirmLink} close={() => setConfirm(previous => ({...previous, link: null}))} />
  </main>;
  if (resetLink) return <main className="ps-login">
    {brand}
    <ResetPassword key={resetRevision} link={resetLink} close={() => setReset({...reset, link: null})} complete={() => {
      setSession(null);
      setNotice(resetLink.invitation ? "Password saved. Sign in with your username and new password." : "Password reset. Sign in with your new password.");
      setReset({...reset, link: null});
    }} />
  </main>;
  if (session === undefined) return <main className="ps-login">{brand}
    <p role="status">{t("Opening publishing desk…")}</p>
  </main>;
  if (!session) return <Login start={authenticated => { setNotice(""); setSession(authenticated); }}
    initialError={problem} recoveryEnabled={recoveryEnabled}
    allowPassive={allowPassive && !problem} notice={notice} />;
  if (!workspace) return <main className="ps-login">{brand}
    {workspace === undefined ? <p role="status">{t("Opening publishing desk…")}</p> :
      <div className="ps-panel">
        <p role="alert">{t("The workspace could not load.")}</p>
        <button type="button" onClick={() => window.location.reload()}>{t("Reload page")}</button>
      </div>}
  </main>;
  const {Workspace} = workspace;
  // Keep the editor mounted during local sign-in. A different account gets a
  // fresh workspace and cannot accidentally submit the previous user's edits.
  return <>
    {expired && <Login account={session.username} initialError="Sign in with a valid account." notice=""
      allowPassive={false} recoveryEnabled={recoveryEnabled} start={authenticated => {
        setSession(authenticated);
        setExpired(false);
      }}/>}
    <div style={{display: expired ? "none" : "contents"}}>
      <Workspace key={`${session.site_id}:${session.user_id}`} session={session} refreshSession={refreshSession} close={(message = "", success = "") => {
        reservePassiveSignIn();
        setAllowPassive(false);
        setNotice(success);
        setProblem(message);
        setSession(null);
      }} />
    </div>
  </>;
}
