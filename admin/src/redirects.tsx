import {useEffect, useEffectEvent, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("redirects#screen", [
  "Redirects",
  "Current destination",
  "Retry redirects",
  "Loading redirects…",
  "No redirects.",
  "Article redirects",
  "Edit",
  "Remove",
  "Previous redirects",
  "More redirects",
  "Redirect path",
  "Redirect status",
  "Save redirect",
  "Add redirect",
  "Cancel redirect edit",
  "Cancel new redirect",
  "301 Permanent redirect",
  "302 Temporary redirect",
  "307 Temporary redirect, preserve method",
  "308 Permanent redirect, preserve method",
  "The article version changed. Review the latest version before editing redirects.",
  "Remove the redirect from {path}?",
  "Edit redirect {path}",
  "Remove redirect {path}",
]);


interface ArticleRedirect {path: string; status: number;}
interface RedirectPage {items: ArticleRedirect[]; next?: string; version: number;}

export type RedirectChange = {method: "PUT"; path: string; status: number; editing: boolean} | {method: "DELETE"; path: string};

const statuses = [
  [301, "301 Permanent redirect"],
  [302, "302 Temporary redirect"],
  [307, "307 Temporary redirect, preserve method"],
  [308, "308 Permanent redirect, preserve method"],
] as const;
const firstPage = [""];

export function Redirects({articleID, version, locale, canonicalPath, canOperate, blocked, change, onStale, initialPath, onFinish}: {
  articleID: string; version: number; locale: string; canonicalPath: string; canOperate: boolean; blocked: boolean;
  change: (redirect: RedirectChange) => Promise<boolean>; onStale: () => Promise<void>;
  initialPath: string; onFinish: () => void;
}) {
  const t = useMessages(screenMessages);
  const [open, setOpen] = useState(!!initialPath);
  const [position, setPosition] = useState({version: "", cursors: firstPage});
  const [attempt, setAttempt] = useState(0);
  const [loaded, setLoaded] = useState<{key: string; page?: RedirectPage; problem?: string}>();
  const [path, setPath] = useState(initialPath);
  const input = useRef<HTMLInputElement>(null);
  const focusInitialPath = useRef(!!initialPath);
  const [status, setStatus] = useState(301);
  const [editing, setEditing] = useState(false);
  const current = String(version);
  const cursors = position.version === current ? position.cursors : firstPage;
  const after = cursors[cursors.length - 1];
  const requestKey = JSON.stringify([articleID, current, after, attempt]);
  const result = loaded?.key === requestKey ? loaded : undefined;
  const page = result?.page;
  const next = page?.next;
  const disabled = blocked || !page;
  const loadStale = useEffectEvent(onStale);

  useEffect(() => {
    if (focusInitialPath.current && !disabled && input.current) {
      focusInitialPath.current = false;
      input.current.focus();
    }
  }, [disabled]);

  useEffect(() => {
    if (!open) return;
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(10_000)]);
    const query = new URLSearchParams({limit:"10"});
    if (after) query.set("after", after);
    const load = async () => {
      try {
        const page = await api<RedirectPage>(`/content/${articleID}/redirects?${query}`, "GET", undefined, undefined, signal);
        if (request.signal.aborted) return;
        if (String(page.version) !== current) {
          await loadStale();
          if (!request.signal.aborted) setLoaded({key:requestKey, problem:t("The article version changed. Review the latest version before editing redirects.")});
        } else {
          setLoaded({key:requestKey, page});
        }
      } catch (error) {
        if (!request.signal.aborted) setLoaded({key:requestKey, problem:errorText(error)});
      }
    };
    void load();
    return () => request.abort();
  }, [open, requestKey, articleID, after, current]);

  const reset = () => { setEditing(false); setPath(""); setStatus(301); };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (disabled) return;
    if (await change({method:"PUT", path, status, editing})) {reset(); onFinish();}
  };
  const remove = async (redirect: ArticleRedirect) => {
    if (disabled || !window.confirm(t("Remove the redirect from {path}?", {path: redirect.path}))) return;
    if (await change({method:"DELETE", path:redirect.path}) && editing && path === redirect.path) reset();
  };
  return <details className="ps-redirects" open={open} onToggle={event => {
    const expanded = event.currentTarget.open;
    setOpen(expanded);
    if (expanded) setAttempt(previous => previous + 1);
  }}>
    <summary>{t("Redirects")}</summary>
    {open && <>
      <p className="ps-muted">{t("Current destination")} <code>{canonicalPath}</code></p>
      {result?.problem && <div className="ps-notice">
        <p role="alert">{result.problem}</p>
        <button type="button" disabled={blocked} onClick={() => setAttempt(attempt + 1)}>{t("Retry redirects")}</button>
      </div>}
      {!result && <p role="status">{t("Loading redirects…")}</p>}
      {page && <>
        {!page.items.length && <p className="ps-muted">{t("No redirects.")}</p>}
        {page.items.length > 0 && <ul aria-label={t("Article redirects")}>
          {page.items.map(redirect => <li key={redirect.path}>
            <p>{redirect.path} · {redirect.status}</p>
            <div className="ps-actions">
              <button type="button" disabled={disabled} aria-label={t("Edit redirect {path}", {path: redirect.path})}
                onClick={() => {setPath(redirect.path); setStatus(redirect.status); setEditing(true);}}>{t("Edit")}</button>
              <button type="button" className="ps-danger" disabled={disabled} aria-label={t("Remove redirect {path}", {path: redirect.path})}
                onClick={() => void remove(redirect)}>{t("Remove")}</button>
            </div>
          </li>)}
        </ul>}
        {(after || next) && <div className="ps-actions">
          {after && <button type="button" disabled={blocked} onClick={() => setPosition({version:current, cursors:cursors.slice(0,-1)})}>{t("Previous redirects")}</button>}
          {next && <button type="button" disabled={blocked} onClick={() => setPosition({version:current, cursors:[...cursors, next]})}>{t("More redirects")}</button>}
        </div>}
      </>}
      <form onSubmit={event => void submit(event)}>
        <label>{t("Redirect path")}<input ref={input} value={path} onChange={event => setPath(event.target.value)} readOnly={editing} disabled={disabled}
          placeholder={canOperate ? "/previous-guide" : `/${locale}/old-article`} maxLength={1536} required /></label>
        <label>{t("Redirect status")}<select aria-label={t("Redirect status")} value={status} disabled={disabled} onChange={event => setStatus(Number(event.target.value))}>
          {statuses.map(([code, label]) => <option key={code} value={code}>{t(label)}</option>)}
        </select></label>
        <div className="ps-actions">
          <button type="submit" disabled={disabled}>{editing ? t("Save redirect") : t("Add redirect")}</button>
          {editing && <button type="button" disabled={blocked} onClick={reset}>{t("Cancel redirect edit")}</button>}
          {initialPath && !editing && <button type="button" disabled={blocked} onClick={() => {reset(); onFinish();}}>{t("Cancel new redirect")}</button>}
        </div>
      </form>
    </>}
  </details>;
}
