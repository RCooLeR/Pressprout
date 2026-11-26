import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";

interface PasswordStatus {enabled: boolean;}

export function ArticlePassword({article, publicOrigin, disabled, change}: {
  article: Article; publicOrigin: string; disabled: boolean;
  change: (password: string | undefined, saved: () => void, signal: AbortSignal) => void;
}) {
  const path = `/content/${article.content_id}/publication/password`;
  const version = String(article.version);
  const input = useRef<HTMLInputElement>(null);
  const edition = useRef<AbortController>(null);
  const [status, setStatus] = useState<{version: string; enabled: boolean}>();
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    edition.current = request;
    return () => request.abort();
  }, []);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    api<PasswordStatus>(path, "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) setStatus({version, enabled: result.enabled});
    }).catch(error => {
      if (!request.signal.aborted) setProblem(errorText(error));
    });
    return () => request.abort();
  }, [path, version, attempt]);
  const loaded = status?.version === version;
  const enabled = loaded && status.enabled;
  const saved = () => {
    if (input.current) input.current.value = "";
    setStatus(undefined);
    setAttempt(previous => previous + 1);
  };
  const update = (password?: string) => {
    if (disabled || !loaded || !edition.current) return;
    change(password, saved, edition.current.signal);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (input.current?.value) update(input.current.value);
  };
  const readerLink = enabled && article.path?.startsWith("/") && !article.path.startsWith("//")
    ? new URL(article.path.split("/").map(encodeURIComponent).join("/"), publicOrigin).href : "";
  return <section aria-labelledby="publication-password-title">
    <h3 id="publication-password-title">Publication password</h3>
    <p>Setting or changing the password requires readers to unlock this private edition with the new password. After republishing, set a password again to allow readers into the new edition.</p>
    {problem ? <><p className="ps-notice" role="alert">{problem}</p>
      <button type="button" disabled={disabled} onClick={() => setAttempt(previous => previous + 1)}>Retry password status</button></> :
      <p role="status">{loaded ? enabled ? "Password enabled." : "Password disabled." : "Loading password status…"}</p>}
    {readerLink && <p><a href={readerLink} target="_blank" rel="noreferrer">Open reader link ↗</a></p>}
    {loaded && <form onSubmit={submit}>
      <label>New publication password<input ref={input} type="password" autoComplete="new-password" minLength={15} maxLength={1024}
        required disabled={disabled} /></label>
      <div className="ps-actions">
        <button type="submit" disabled={disabled}>{enabled ? "Change password" : "Set password"}</button>
        {enabled && <button type="button" disabled={disabled} onClick={() => update()}>Remove password</button>}
      </div>
    </form>}
  </section>;
}
