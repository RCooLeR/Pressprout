import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {createRoot} from "react-dom/client";
import {api, APIError, errorText} from "./api";
import type {Session} from "./api";
import {RecoveryRequest, ResetPassword, takeResetLink, useRecoveryEnabled} from "./account-recovery";
import {accountMessages, isAccountMessage} from "./account-messages";
import {DeskLanguageProvider, DeskLanguageSelect, useDeskLanguage, useMessages} from "./desk-language";
import {Brand} from "./desk-brand";
import {DeskThemeProvider, DeskThemeToggle} from "./desk-theme";

const brand = <>
  <Brand/>
  <div className="ps-login-tools"><DeskLanguageSelect/><DeskThemeToggle/></div>
</>;

function Login({start, initialError, notice, recoveryEnabled}: {
  start: (session: Session) => void; initialError: string; notice: boolean; recoveryEnabled: boolean;
}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(accountMessages);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState(initialError);
  const [busy, setBusy] = useState(false);
  const [requestRecovery, setRequestRecovery] = useState(false);
  const [sharedLogin, setSharedLogin] = useState(false);
  useEffect(() => {
    const request = new AbortController();
    api<{enabled:boolean}>("/federation", "GET", undefined, undefined, request.signal)
      .then(result => { if (!request.signal.aborted) setSharedLogin(result.enabled === true); })
      .catch(() => { /* Local sign-in remains available when discovery is disabled. */ });
    return () => request.abort();
  }, []);
  const startSharedLogin = async () => {
    setBusy(true); setProblem("");
    try {
      const result = await api<{authorization_url:string}>("/federation/start", "POST", {});
      window.location.assign(result.authorization_url);
    } catch (error) {
      setProblem(errorText(error));
      setBusy(false);
    }
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault(); setBusy(true); setProblem("");
    try { start(await api<Session>("/session", "POST", {username, password})); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  return <main className="ps-login">
    {brand}
    {requestRecovery ? <RecoveryRequest username={username} close={() => setRequestRecovery(false)} /> :
    <form className="ps-panel" onSubmit={event => void submit(event)}>
      <h1>{t("Publishing desk")}</h1>
      {notice && <p role="status" className="ps-notice ps-success">{t("Password reset. Sign in with your new password.")}</p>}
      {problem && <p role="alert" className="ps-notice">
        {isAccountMessage(problem) ? t(problem) : locale === "en" ? problem :
          <>{t("The request could not be completed.")} <span lang="en">{problem}</span></>}
      </p>}
      <label>{t("Username")}<input autoComplete="username" autoCapitalize="none" required value={username} onChange={event => setUsername(event.target.value)} /></label>
      <label>{t("Password")}<input autoComplete="current-password" required type="password" value={password} onChange={event => setPassword(event.target.value)} /></label>
      <button className="ps-primary" type="submit" disabled={busy}>{t(busy ? "Signing in…" : "Sign in")}</button>
      {sharedLogin && <button type="button" disabled={busy} onClick={() => void startSharedLogin()}>{t("Sign in with your organization")}</button>}
      {recoveryEnabled && <button className="ps-quiet" type="button" disabled={busy} onClick={() => {
        setPassword("");
        setRequestRecovery(true);
      }}>{t("Forgot your password?")}</button>}
    </form>}
  </main>;
}

function App({initialResetLink, initialProblem}: {initialResetLink: ReturnType<typeof takeResetLink>; initialProblem: string}) {
  const t = useMessages(accountMessages);
  const [session, setSession] = useState<Session | null>();
  const [problem, setProblem] = useState(initialProblem);
  const [workspace, setWorkspace] = useState<typeof import("./workspace") | null>();
  const [reset, setReset] = useState({link: initialResetLink, revision: 0});
  const {link: resetLink, revision: resetRevision} = reset;
  const [resetComplete, setResetComplete] = useState(false);
  const recoveryEnabled = useRecoveryEnabled(session === null && !resetLink);
  useEffect(() => {
    const openResetLink = () => {
      const link = takeResetLink();
      if (!link) return;
      setSession(undefined);
      setProblem("");
      setResetComplete(false);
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
  if (resetLink) return <main className="ps-login">
    {brand}
    <ResetPassword key={resetRevision} link={resetLink} close={() => setReset({...reset, link: null})} complete={() => {
      setSession(null);
      setResetComplete(true);
      setReset({...reset, link: null});
    }} />
  </main>;
  if (session === undefined) return <main className="ps-login">{brand}
    <p role="status">{t("Opening publishing desk…")}</p>
  </main>;
  if (!session) return <Login start={authenticated => { setResetComplete(false); setSession(authenticated); }}
    initialError={problem} recoveryEnabled={recoveryEnabled}
    notice={resetComplete} />;
  if (!workspace) return <main className="ps-login">{brand}
    {workspace === undefined ? <p role="status">{t("Opening publishing desk…")}</p> :
      <div className="ps-panel">
        <p role="alert">{t("The workspace could not load.")}</p>
        <button type="button" onClick={() => window.location.reload()}>{t("Reload page")}</button>
      </div>}
  </main>;
  const {Workspace} = workspace;
  return <Workspace session={session} close={(message = "") => { setProblem(message); setSession(null); }} />;
}

const root = document.getElementById("pressprout-admin");
if (root) {
  const url = new URL(window.location.href);
  const failed = url.searchParams.get("signin") === "failed";
  if (failed) {
    url.searchParams.delete("signin");
    window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
  }
  createRoot(root).render(<DeskLanguageProvider><DeskThemeProvider><App initialResetLink={takeResetLink()}
    initialProblem={failed ? "Shared sign-in could not be completed. Try again or contact the site operator." : ""} /></DeskThemeProvider></DeskLanguageProvider>);
}
