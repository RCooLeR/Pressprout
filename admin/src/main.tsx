import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {createRoot} from "react-dom/client";
import {api, APIError, errorText} from "./api";
import type {Session} from "./api";
import {ConfirmRecoveryEmail, RecoveryRequest, ResetPassword, takeRecoveryEmailLink, takeResetLink, useRecoveryEnabled} from "./account-recovery";
import {accountMessages, isAccountMessage} from "./account-messages";
import {DeskLanguageProvider, DeskLanguageSelect, initialDeskLocale, useDeskLanguage, useMessages} from "./desk-language";
import {loadDeskLocale} from "./desk-language-packs";
import {Brand} from "./desk-brand";
import {DeskThemeProvider, DeskThemeToggle} from "./desk-theme";
import {openAuthorizationURL, reservePassiveSignIn} from "./passive-sign-in";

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
type SocialProvider = keyof typeof socialSignInLabels;

function isSocialProvider(value: unknown): value is SocialProvider {
  return typeof value === "string" && Object.hasOwn(socialSignInLabels, value);
}

function Login({start, initialError, notice, recoveryEnabled, allowPassive}: {
  start: (session: Session) => void; initialError: string; notice: string; recoveryEnabled: boolean; allowPassive: boolean;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(accountMessages);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [requiresCode, setRequiresCode] = useState(false);
  const [code, setCode] = useState("");
  const [problem, setProblem] = useState(initialError);
  const [busy, setBusy] = useState(false);
  const [requestRecovery, setRequestRecovery] = useState(false);
  const [sharedLogin, setSharedLogin] = useState(false);
  const [socialProviders, setSocialProviders] = useState<SocialProvider[]>([]);
  const [passivePending, setPassivePending] = useState(false);
  const localChoice = useRef(false);
  const codeInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (requiresCode) codeInput.current?.focus();
  }, [requiresCode]);
  useEffect(() => {
    const request = new AbortController();
    api<{enabled: boolean; passive?: boolean; social_providers?: unknown}>("/federation", "GET", undefined, undefined, request.signal)
      .then(async result => {
        if (request.signal.aborted) return;
        setSharedLogin(result.enabled === true);
        setSocialProviders(result.enabled === true && Array.isArray(result.social_providers)
          ? [...new Set(result.social_providers.filter(isSocialProvider))] : []);
        if (result.enabled !== true || result.passive !== true || !allowPassive || localChoice.current ||
            !reservePassiveSignIn()) return;
        setPassivePending(true);
        try {
          const {authorization_url} = await api<{authorization_url: string}>(
            "/federation/start", "POST", {passive: true}, undefined, request.signal);
          if (!request.signal.aborted && !localChoice.current) openAuthorizationURL(authorization_url);
        } finally {
          if (!request.signal.aborted) setPassivePending(false);
        }
      })
      .catch(() => { /* Local sign-in remains available when the issuer cannot be reached. */ });
    return () => request.abort();
  }, [allowPassive]);
  const startSharedLogin = async (provider?: SocialProvider) => {
    if (busy || passivePending) return;
    localChoice.current = true;
    reservePassiveSignIn();
    setBusy(true); setProblem("");
    try {
      const result = await api<{authorization_url: string}>("/federation/start", "POST", provider ? {provider} : {});
      openAuthorizationURL(result.authorization_url);
    } catch (error) {
      setProblem(errorText(error));
      setBusy(false);
    }
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    localChoice.current = true;
    reservePassiveSignIn();
    setBusy(true); setProblem("");
    try { start(await api<Session>("/session", "POST", {username, password, code: requiresCode ? code : undefined})); }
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
    finally { setBusy(false); }
  };
  return <main className="ps-login">
    {brand}
    {requestRecovery ? <RecoveryRequest username={username} close={() => setRequestRecovery(false)} /> :
    <form className="ps-panel" onFocus={() => { localChoice.current = true; }} onSubmit={event => void submit(event)}>
      <h1>{t("Publishing desk")}</h1>
      {notice && <p role="status" className="ps-notice ps-success">{isAccountMessage(notice) ? t(notice) : notice}</p>}
      {problem && <p role="alert" className="ps-notice">
        {isAccountMessage(problem) ? t(problem) : locale === "en" ? problem :
          <>{t("The request could not be completed.")} <span lang="en">{problem}</span></>}
      </p>}
      <label>{t("Username")}<input autoComplete="username" autoCapitalize="none" required value={username} onChange={event => {
        setUsername(event.target.value);
        setRequiresCode(false);
        setCode("");
      }} /></label>
      <label>{t("Password")}<input autoComplete="current-password" required type="password" value={password} onChange={event => setPassword(event.target.value)} /></label>
      {requiresCode && <label>{t("Authenticator code")}<input ref={codeInput} autoComplete="one-time-code"
        inputMode="numeric" pattern="[0-9]{6}" maxLength={6} required value={code} onChange={event => setCode(event.target.value)} /></label>}
      <button className="ps-primary" type="submit" disabled={busy}>{t(busy ? "Signing in…" : "Sign in")}</button>
      {sharedLogin && <button type="button" aria-disabled={busy || passivePending} onClick={() => void startSharedLogin()}>{t("Sign in with your organization")}</button>}
      {socialProviders.map(provider =>
        <button key={provider} type="button" className="ps-social-button" data-provider={provider}
          aria-disabled={busy || passivePending} onClick={() => void startSharedLogin(provider)}>
          {provider === "google" && <img src="/admin/social/google.png" alt="" width={18} height={18} />}
          {/* Apple supplies the button artwork per language; a language without its own uses English. */}
          {provider === "apple" && <img src={`/admin/social/apple-${locale.split("-")[0]}.png`} alt="" width={232} height={40}
            onError={event => { if (!event.currentTarget.src.endsWith("/apple-en.png")) event.currentTarget.src = "/admin/social/apple-en.png"; }} />}
          <span>{t(socialSignInLabels[provider])}</span>
        </button>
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

function App({initialResetLink, initialConfirmLink, initialProblem, initialNotice, localSignIn}: {
  initialResetLink: ReturnType<typeof takeResetLink>; initialConfirmLink: ReturnType<typeof takeRecoveryEmailLink>;
  initialProblem: string; initialNotice: string; localSignIn: boolean;
}) {
  const t = useMessages(accountMessages);
  const [session, setSession] = useState<Session | null>();
  const [problem, setProblem] = useState(initialProblem);
  const [workspace, setWorkspace] = useState<typeof import("./workspace") | null>();
  const [reset, setReset] = useState({link: initialResetLink, revision: 0});
  const {link: resetLink, revision: resetRevision} = reset;
  const [notice, setNotice] = useState(initialNotice);
  const [confirm, setConfirm] = useState({link: initialConfirmLink, revision: 0});
  const confirmLink = confirm.link;
  const [allowPassive, setAllowPassive] = useState(!localSignIn && !initialResetLink && !initialConfirmLink);
  const recoveryEnabled = useRecoveryEnabled(session === null && !resetLink);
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
      setNotice("Password reset. Sign in with your new password.");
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
  return <Workspace session={session} close={(message = "", success = "") => {
    reservePassiveSignIn();
    setAllowPassive(false);
    setNotice(success);
    setProblem(message);
    setSession(null);
  }} />;
}

const root = document.getElementById("pressprout-admin");
if (root) {
  const url = new URL(window.location.href);
  const failed = url.searchParams.get("signin") === "failed";
  const linked = url.searchParams.get("signin") === "linked";
  const localSignIn = failed || linked || url.searchParams.get("signin") === "local";
  const initialConfirmLink = takeRecoveryEmailLink();
  const initialResetLink = initialConfirmLink ? null : takeResetLink();
  if (initialResetLink || initialConfirmLink || localSignIn) reservePassiveSignIn();
  if (localSignIn) {
    url.searchParams.delete("signin");
    window.history.replaceState(window.history.state, "", url.pathname + url.search + window.location.hash);
  }
  // Render once the catalogs of the opening language are in, so the first screen is already translated.
  await loadDeskLocale(initialDeskLocale()).catch(() => undefined);
  createRoot(root).render(<DeskLanguageProvider><DeskThemeProvider><App initialResetLink={initialResetLink} initialConfirmLink={initialConfirmLink} localSignIn={localSignIn}
    initialNotice={linked ? "Linked sign-in added. Sign in again with your password or your organization." : ""}
    initialProblem={failed ? "Shared sign-in could not be completed. Try again or contact the site operator." : ""} /></DeskThemeProvider></DeskLanguageProvider>);
}
