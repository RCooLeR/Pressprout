import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";

const messages = defineMessages("article-password", [
  "Publication password",
  "Setting or changing the password requires readers to unlock this private edition with the new password. After republishing, set a password again to allow readers into the new edition.",
  "Could not load password status.",
  "Retry password status",
  "The published edition changed.",
  "Refresh publication details",
  "Password enabled.",
  "Password disabled.",
  "Loading password status…",
  "Open reader link ↗",
  "New publication password",
  "Change password",
  "Set password",
  "Remove password"
]);

interface PasswordStatus {enabled: boolean;}

export function ArticlePassword({article, publicOrigin, disabled, refresh, change}: {
  article: Article; publicOrigin: string; disabled: boolean; refresh: () => Promise<void>;
  change: (password: string | undefined, saved: () => void, signal: AbortSignal) => void;
}) {
  const t = useMessages(messages);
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
    let tag: string | null = null;
    api<PasswordStatus>(path, "GET", undefined, undefined, request.signal, {onETag: value => { tag = value; }}).then(result => {
      if (!request.signal.aborted) setStatus({version:tag ?? "", enabled: result.enabled});
    }).catch(error => {
      if (!request.signal.aborted) setProblem(errorText(error));
    });
    return () => request.abort();
  }, [path, version, attempt]);
  const loaded = status?.version === `"${version}"`;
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
  const readerLink = enabled
    ? (article.public_url && /^https?:\/\//i.test(article.public_url)
      ? article.public_url
      : article.path?.startsWith("/") && !article.path.startsWith("//")
        ? new URL(article.path.split("/").map(encodeURIComponent).join("/"), publicOrigin).href : "")
    : "";
  return <section aria-labelledby="publication-password-title">
    <h3 id="publication-password-title">{t("Publication password")}</h3>
    <p>{t("Setting or changing the password requires readers to unlock this private edition with the new password. After republishing, set a password again to allow readers into the new edition.")}</p>
    {problem ? <><p className="ps-notice" role="alert">{t("Could not load password status.")} <span lang="en">{problem}</span></p>
      <button type="button" disabled={disabled} onClick={() => setAttempt(previous => previous + 1)}>{t("Retry password status")}</button></> :
      status && !loaded ? <p role="alert">{t("The published edition changed.")}{" "}
        <button type="button" disabled={disabled} onClick={() => void refresh().catch(error => setProblem(errorText(error)))}>{t("Refresh publication details")}</button>
      </p> : <p role="status">{loaded ? enabled ? t("Password enabled.") : t("Password disabled.") : t("Loading password status…")}</p>}
    {readerLink && <p><a href={readerLink} target="_blank" rel="noreferrer">{t("Open reader link ↗")}</a></p>}
    {loaded && <form onSubmit={submit}>
      <label>{t("New publication password")}<input ref={input} type="password" autoComplete="new-password" minLength={15} maxLength={1024}
        required disabled={disabled} /></label>
      <div className="ps-actions">
        <button type="submit" disabled={disabled}>{enabled ? t("Change password") : t("Set password")}</button>
        {enabled && <button type="button" disabled={disabled} onClick={() => update()}>{t("Remove password")}</button>}
      </div>
    </form>}
  </section>;
}
