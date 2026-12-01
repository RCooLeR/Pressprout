import {useEffect, useState} from "react";
import {api, errorText} from "../../api";
import type {ArticleSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {remoteMCPMessages} from "./messages";
import {overviewMessages} from "../overview/overview-messages";

type Pending = {
  pending_id: string;
  review_context: string;
  account: string;
  client_name: string;
  client_id: string;
  redirect_uri: string;
  resource: string;
  requested_scopes: string[];
  expires_at: string;
};
type Connection = {id: string; content_id: string; client_id: string; expires_at: string; revoked: boolean};

export function RemoteMCPScreen({rest}: {rest: string}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(remoteMCPMessages);
  const common = useMessages(overviewMessages);
  const consent = rest === "consent";
  const [pending, setPending] = useState<Pending>();
  const [pendingLoading, setPendingLoading] = useState(true);
  const [articles, setArticles] = useState<ArticleSummary[]>([]);
  const [selected, setSelected] = useState("");
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const [text, setText] = useState(false);
  const [seo, setSEO] = useState(false);
  const [media, setMedia] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [connections, setConnections] = useState<Connection[]>([]);
  const [next, setNext] = useState<string>();
  const [after, setAfter] = useState<string>();

  useEffect(() => {
    if (!consent) return;
    const controller = new AbortController();
    setPendingLoading(true);
    setPending(undefined);
    setSelected("");
    setText(false);
    setSEO(false);
    setMedia(false);
    api<Pending>("/remote-mcp/pending", "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setPending(result); setPendingLoading(false); } },
      error => { if (!controller.signal.aborted) { setProblem(errorText(error)); setPendingLoading(false); } },
    );
    return () => controller.abort();
  }, [consent]);

  useEffect(() => {
    if (!consent) return;
    const controller = new AbortController();
    setSelected("");
    setArticles([]);
    api<{items?: ArticleSummary[]; total?: number}>(`/content?page=${page}&per_page=50`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setArticles(result.items ?? []); setTotal(result.total ?? 0); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); },
    );
    return () => controller.abort();
  }, [consent, page]);

  useEffect(() => {
    if (consent) return;
    const controller = new AbortController();
    const query = new URLSearchParams({limit: "20"});
    if (after) query.set("after", after);
    api<{items: Connection[]; next?: string}>(`/remote-mcp/connections?${query}`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setConnections(result.items); setNext(result.next); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); },
    );
    return () => controller.abort();
  }, [consent, after]);

  const chosen = articles.find(article => article.content_id === selected);
  const respond = async (approve: boolean) => {
    if (!pending || busy || (approve && (!chosen || (!text && !seo && !media)))) return;
    const reviewed = pending;
    setBusy(true);
    setProblem("");
    try {
      const body = approve && chosen
        ? {pending_id: reviewed.pending_id, review_context: reviewed.review_context, content_id: chosen.content_id, version: chosen.version, revision: chosen.draft_revision, text, seo, media}
        : {pending_id: reviewed.pending_id, review_context: reviewed.review_context};
      const result = await api<{redirect: string}>(`/remote-mcp/pending/${approve ? "approve" : "deny"}`, "POST", body);
      const target = new URL(result.redirect);
      const registered = new URL(reviewed.redirect_uri);
      if (target.origin !== registered.origin || target.pathname !== registered.pathname || !["https:", "http:"].includes(target.protocol)) {
        throw new Error(t("Request unavailable"));
      }
      window.location.assign(target.href);
    } catch (error) {
      setPending(undefined);
      setSelected("");
      setText(false);
      setSEO(false);
      setMedia(false);
      setProblem(errorText(error));
      setBusy(false);
    }
  };

  const revoke = async (id: string) => {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      await api(`/remote-mcp/connections/${encodeURIComponent(id)}/revoke`, "POST", {});
      setConnections(items => items.map(item => item.id === id ? {...item, revoked: true} : item));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  return <main id="main" className="ps-main" lang={locale}>
    <h1>{t(consent ? "Review client request" : "Connected clients")}</h1>
    {problem && <p role="alert">{problem}</p>}
    {consent && pendingLoading && <p role="status">{common("Loading…")}</p>}
    {consent && !pending && !problem && !pendingLoading && <p role="status">{t("No client request is waiting.")}</p>}
    {consent && pending && <section>
      <dl>
        <dt>{t("Account")}</dt><dd>{pending.account}</dd>
        <dt>{t("Client")}</dt><dd>{pending.client_name} ({pending.client_id})</dd>
        <dt>{t("Redirect address")}</dt><dd><code>{pending.redirect_uri}</code></dd>
        <dt>{t("Resource")}</dt><dd><code>{pending.resource}</code></dd>
        <dt>{t("Requested access")}</dt><dd>{pending.requested_scopes.join(", ")}</dd>
        <dt>{t("Expires")}</dt><dd>{pending.expires_at}</dd>
      </dl>
      <p>{t("A granted connection expires within 15 minutes and ends when your desk session ends.")}</p>
      <label htmlFor="remote-mcp-article">{t("Choose a saved article")}</label>
      <select id="remote-mcp-article" value={selected} disabled={busy} onChange={event => setSelected(event.target.value)}>
        <option value="">--</option>
        {articles.filter(item => item.draft_revision > 0 && !item.trashed).map(item =>
          <option key={item.content_id} value={item.content_id}>{item.title} ({item.locale})</option>)}
      </select>
      {articles.length === 0 && <p>{t("No saved articles on this page.")}</p>}
      <p>{t("Page")} {page}</p>
      <button type="button" disabled={page <= 1 || busy} onClick={() => setPage(page - 1)}>{t("Previous")}</button>
      <button type="button" disabled={page * 50 >= total || busy} onClick={() => setPage(page + 1)}>{t("Next")}</button>
      <fieldset disabled={busy}>
        <legend>{t("Requested access")}</legend>
        {pending.requested_scopes.includes("article:text") && <label><input type="checkbox" checked={text} onChange={event => setText(event.target.checked)}/>{t("Article text")}</label>}
        {pending.requested_scopes.includes("article:seo") && <label><input type="checkbox" checked={seo} onChange={event => setSEO(event.target.checked)}/>{t("Search description")}</label>}
        {pending.requested_scopes.includes("article:media") && <label><input type="checkbox" checked={media} onChange={event => setMedia(event.target.checked)}/>{t("Eligible cover images")}</label>}
      </fieldset>
      <button type="button" disabled={busy || !chosen || (!text && !seo && !media)} onClick={() => void respond(true)}>{t("Allow access")}</button>{" "}
      <button type="button" disabled={busy} onClick={() => void respond(false)}>{t("Deny access")}</button>
    </section>}
    {!consent && <section>
      <h2>{t("Connections")}</h2>
      {connections.length === 0 ? <p>{t("No connections found.")}</p> : <ul>{connections.map(item =>
        <li key={item.id}>{item.client_id} - {item.content_id} - {t("Expires")}: {item.expires_at}{" "}
          {item.revoked ? <span>{t("Revoked")}</span> : <button type="button" disabled={busy} onClick={() => void revoke(item.id)}>{t("Revoke")}</button>}
        </li>)}</ul>}
      {next && <button type="button" disabled={busy} onClick={() => setAfter(next)}>{t("Next")}</button>}
    </section>}
  </main>;
}
