import {useEffect, useState} from "react";
import {api, errorText} from "../../api";
import type {ArticleSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {deskHref} from "../../desk/router";
import {remoteMCPMessages} from "./messages";
import {articleHistoryMessages} from "../article-history/messages";
import {overviewMessages} from "../overview/overview-messages";
import {useCapabilityLabel} from "../users/use-roles";
import {agentMessages} from "./agent-messages";

type Pending = {
  kind?: "agent";
  eligible_scopes?: string[];
  can_connect?: boolean;
  connections_enabled?: boolean;
  native?: boolean;
  metadata_document?: boolean;
  redirect_host?: string;
  locale?: string;
  lifetime_hours?: number;
  pending_id: string;
  review_context: string;
  account: string;
  client_name: string;
  client_id: string;
  redirect_uri: string;
  resource: string;
  requested_scopes: string[];
  expires_at: string;
  can_share_legacy: boolean;
  can_full_read: boolean;
  can_save: boolean;
  can_history: boolean;
};
type Connection = {
  id: string; content_id?: string; client_id: string; expires_at: string; revoked: boolean;
  scope?: {share_text: boolean; share_seo: boolean; share_media: boolean; share_full_read?: boolean; share_save?: boolean; share_history?: boolean};
};

export function RemoteMCPScreen({rest}: {rest: string}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(remoteMCPMessages);
  const historyText = useMessages(articleHistoryMessages);
  const agentText = useMessages(agentMessages);
  const capabilityLabel = useCapabilityLabel();
  const common = useMessages(overviewMessages);
  const consent = rest === "consent";
  const [pending, setPending] = useState<Pending>();
  const [pendingLoading, setPendingLoading] = useState(true);
  const [articles, setArticles] = useState<ArticleSummary[]>([]);
  const [selected, setSelected] = useState("");
  const [articleCursors, setArticleCursors] = useState([""]);
  const [articleNext, setArticleNext] = useState("");
  const [text, setText] = useState(false);
  const [seo, setSEO] = useState(false);
  const [media, setMedia] = useState(false);
  const [fullRead, setFullRead] = useState(false);
  const [save, setSave] = useState(false);
  const [history, setHistory] = useState(false);
  const [scopes, setScopes] = useState<string[]>([]);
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
    setFullRead(false);
    setSave(false);
    setHistory(false);
    setScopes([]);
    api<Pending>("/remote-mcp/pending", "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setPending(result); setPendingLoading(false); } },
      error => { if (!controller.signal.aborted) { setProblem(errorText(error)); setPendingLoading(false); } },
    );
    return () => controller.abort();
  }, [consent]);

  useEffect(() => {
    if (!consent || !pending || pending.kind === "agent") return;
    const controller = new AbortController();
    setSelected("");
    setArticles([]);
    setArticleNext("");
    const query = new URLSearchParams({limit: "50"});
    const cursor = articleCursors[articleCursors.length - 1];
    if (cursor) query.set("after", cursor);
    api<{items?: ArticleSummary[]; next?: string}>(`/content?${query}`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setArticles(result.items ?? []); setArticleNext(result.next ?? ""); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); },
    );
    return () => controller.abort();
  }, [consent, articleCursors, pending]);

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
  const canText = !!pending?.can_share_legacy && pending.requested_scopes.includes("article:text");
  const canSEO = !!pending?.can_share_legacy && pending.requested_scopes.includes("article:seo");
  const canMedia = !!pending?.can_share_legacy && pending.requested_scopes.includes("article:media");
  const canFullRead = !!pending?.can_full_read && pending.requested_scopes.includes("article:full-read");
  const canSave = canFullRead && !!pending?.can_save && pending.requested_scopes.includes("article:save");
  const canHistory = canFullRead && !!pending?.can_history && pending.requested_scopes.includes("article:history");
  const agentRequest = pending?.kind === "agent";
  const eligible = new Set(pending?.eligible_scopes ?? []);
  const canConnect = agentRequest && !!pending?.can_connect && !!pending?.connections_enabled;
  const hasSelection = agentRequest ? canConnect && scopes.length > 0 && scopes.every(scope => eligible.has(scope)) :
    !!chosen && ((canText && text) || (canSEO && seo) || (canMedia && media) || (canFullRead && fullRead));
  const respond = async (approve: boolean) => {
    if (!pending || busy || (approve && !hasSelection)) return;
    const reviewed = pending;
    setBusy(true);
    setProblem("");
    try {
      const body = approve && agentRequest ? {pending_id: reviewed.pending_id, review_context: reviewed.review_context, scopes}
        : approve && chosen
        ? {pending_id: reviewed.pending_id, review_context: reviewed.review_context, content_id: chosen.content_id, version: chosen.version, revision: chosen.draft_revision, text: canText && text, seo: canSEO && seo, media: canMedia && media, full_read: canFullRead && fullRead, save: canSave && fullRead && save,
          ...(reviewed.requested_scopes.includes("article:history") ? {history: canHistory && fullRead && history} : {})}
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
      setFullRead(false);
      setSave(false);
      setHistory(false);
      setScopes([]);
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

  return <main id="main" className="ps-main ps-remote-mcp" lang={locale}>
    <h1>{consent && agentRequest ? agentText("Connect an AI agent") : t(consent ? "Review client request" : "Connected clients")}</h1>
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
      {!agentRequest && <p>{t("A granted connection expires within 15 minutes and ends when your desk session ends.")}</p>}
      {agentRequest ? <>
        <p>{agentText("This agent asks to act for you with your current role.")}</p>
        {pending.native && <p>{agentText("This agent runs on your own computer: it receives the result on a local address.")}</p>}
        {!pending.connections_enabled && <p role="alert">{agentText("Agent connections are turned off on this site. An administrator can turn on the Agents module under Settings › Modules.")}</p>}
        {pending.connections_enabled && !pending.can_connect && <p role="alert">{agentText("Your account cannot connect agents. An administrator can give your role the Connect AI agents capability.")}</p>}
        <p>{agentText("Choose what the agent may do. It can never do more than your role allows, and a change to your role applies at once.")}</p>
        <fieldset disabled={busy || !canConnect}>
          <legend>{t("Requested access")}</legend>
          {pending.requested_scopes.map(scope => <div key={scope}>
            <label><input type="checkbox" checked={scopes.includes(scope)} disabled={!eligible.has(scope)}
              onChange={event => setScopes(selected => event.target.checked ? [...selected, scope] : selected.filter(item => item !== scope))}/>
              {capabilityLabel(scope)}</label>
            {!eligible.has(scope) && <p>{agentText("Your role cannot give this.")}</p>}
          </div>)}
        </fieldset>
        {pending.locale && <p>{agentText("Your language limit ({locale}) also applies to the agent.", {locale: pending.locale})}</p>}
        <p>{agentText("The connection ends no later than {time}, or earlier if you sign out everywhere else or revoke it. Publishing, unpublishing, scheduling and trashing wait for approval in the approval inbox.", {time: new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short"}).format(Date.now() + (pending.lifetime_hours ?? 8) * 3_600_000)})}</p>
      </> : <>
      <label htmlFor="remote-mcp-article">{t("Choose a saved article")}</label>
      <select id="remote-mcp-article" value={selected} disabled={busy} onChange={event => setSelected(event.target.value)}>
        <option value="">--</option>
        {articles.filter(item => item.draft_revision > 0 && !item.trashed).map(item =>
          <option key={item.content_id} value={item.content_id}>{item.title} ({item.locale})</option>)}
      </select>
      {articles.length === 0 && <p>{t("No saved articles on this page.")}</p>}
      <p>{t("Page")} {articleCursors.length}</p>
      <button type="button" disabled={articleCursors.length === 1 || busy} onClick={() => setArticleCursors(articleCursors.slice(0, -1))}>{t("Previous")}</button>
      <button type="button" disabled={!articleNext || busy} onClick={() => setArticleCursors([...articleCursors, articleNext])}>{t("Next")}</button>
      <fieldset disabled={busy}>
        <legend>{t("Requested access")}</legend>
        {pending.requested_scopes.includes("article:text") && <label><input type="checkbox" checked={text} disabled={!canText} onChange={event => setText(event.target.checked)}/>{t("Article text")}</label>}
        {pending.requested_scopes.includes("article:seo") && <label><input type="checkbox" checked={seo} disabled={!canSEO} onChange={event => setSEO(event.target.checked)}/>{t("Search description")}</label>}
        {pending.requested_scopes.includes("article:media") && <label><input type="checkbox" checked={media} disabled={!canMedia} onChange={event => setMedia(event.target.checked)}/>{t("Eligible cover images")}</label>}
        {pending.requested_scopes.includes("article:full-read") && <>
          <label><input type="checkbox" checked={fullRead} disabled={!canFullRead} onChange={event => {
            setFullRead(event.target.checked);
            if (!event.target.checked) { setSave(false); setHistory(false); }
          }}/>{t("Read saved article and fields")}</label>
          <p>{t("Full read includes the saved body and custom fields you can access.")}</p>
        </>}
        {pending.requested_scopes.includes("article:save") && <>
          <label><input type="checkbox" checked={save} disabled={!canSave || !fullRead} onChange={event => setSave(event.target.checked)}/>{t("Save changes to this article")}</label>
          <p>{t("Saving requires full read. This permission does not allow publishing.")}</p>
        </>}
        {pending.requested_scopes.includes("article:history") && <>
          <label><input type="checkbox" checked={history} disabled={!canHistory || !fullRead} onChange={event => setHistory(event.target.checked)}/>{historyText("Read revision history")}</label>
          <p>{historyText("History access requires full read and applies only to this article.")}</p>
          <p>{historyText("History includes earlier titles, bodies and fields you can currently access. It does not allow restoring or publishing.")}</p>
        </>}
        {((pending.requested_scopes.some(scope => ["article:text", "article:seo", "article:media"].includes(scope)) && !pending.can_share_legacy) ||
          (pending.requested_scopes.includes("article:full-read") && !canFullRead) ||
          (pending.requested_scopes.includes("article:save") && !canSave) ||
          (pending.requested_scopes.includes("article:history") && !canHistory)) && <p>{t("Your current permissions do not allow this access.")}</p>}
      </fieldset>
      <p>{t("Only this article is shared. Changes made outside this connection require new consent.")}</p>
      </>}
      <button type="button" disabled={busy || !hasSelection} onClick={() => void respond(true)}>{agentRequest ? agentText("Connect") : t("Allow access")}</button>{" "}
      <button type="button" disabled={busy} onClick={() => void respond(false)}>{agentRequest ? agentText("Do not connect") : t("Deny access")}</button>
    </section>}
    {!consent && <section>
      <h2>{t("Connections")}</h2>
      <p className="ps-muted">{t("Here are the AI clients you allowed into a single article. Clients connected to the whole site are on")}{" "}
        <a href={deskHref("agents")}>{agentText("Connected agents")}</a>.</p>
      {connections.length === 0 ? <p>{t("No article connections yet. When an AI client asks to open one article, you approve it here.")}</p> : <ul>{connections.map(item =>
        <li key={item.id}><bdi>{item.client_id}</bdi> - {item.content_id} - {t("Expires")}: {formatDeskDateTime(item.expires_at, locale)}{" "}
          {item.scope && <div>{t("Granted access")}: <ul>
            {item.scope.share_text && <li>{t("Article text")}</li>}
            {item.scope.share_seo && <li>{t("Search description")}</li>}
            {item.scope.share_media && <li>{t("Eligible cover images")}</li>}
            {item.scope.share_full_read && <li>{t("Read saved article and fields")}</li>}
            {item.scope.share_save && <li>{t("Save changes to this article")}</li>}
            {item.scope.share_history && <li>{historyText("Read revision history")}</li>}
          </ul></div>}
          {item.revoked ? <span>{t("Revoked")}</span> : <button type="button" disabled={busy} onClick={() => void revoke(item.id)}>{t("Revoke")}</button>}
        </li>)}</ul>}
      {next && <button type="button" disabled={busy} onClick={() => setAfter(next)}>{t("Next")}</button>}
    </section>}
  </main>;
}

/** Legacy per-article MCP client connections embedded as a secondary tab inside Connected agents. */
export function ArticleShareClientsPanel() {
  const {locale} = useDeskLanguage();
  const t = useMessages(remoteMCPMessages);
  const historyText = useMessages(articleHistoryMessages);
  const [connections, setConnections] = useState<Connection[]>([]);
  const [next, setNext] = useState<string>();
  const [after, setAfter] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({limit: "20"});
    if (after) query.set("after", after);
    api<{items: Connection[]; next?: string}>(`/remote-mcp/connections?${query}`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setConnections(result.items); setNext(result.next); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); },
    );
    return () => controller.abort();
  }, [after]);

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

  return <section className="ps-remote-mcp">
    {problem && <p role="alert">{problem}</p>}
    {connections.length === 0 ? <p>{t("No article connections yet. When an AI client asks to open one article, you approve it here.")}</p> : <ul>{connections.map(item =>
      <li key={item.id}><bdi>{item.client_id}</bdi> - {item.content_id} - {t("Expires")}: {formatDeskDateTime(item.expires_at, locale)}{" "}
        {item.scope && <div>{t("Granted access")}: <ul>
          {item.scope.share_text && <li>{t("Article text")}</li>}
          {item.scope.share_seo && <li>{t("Search description")}</li>}
          {item.scope.share_media && <li>{t("Eligible cover images")}</li>}
          {item.scope.share_full_read && <li>{t("Read saved article and fields")}</li>}
          {item.scope.share_save && <li>{t("Save changes to this article")}</li>}
          {item.scope.share_history && <li>{historyText("Read revision history")}</li>}
        </ul></div>}
        {item.revoked ? <span>{t("Revoked")}</span> : <button type="button" disabled={busy} onClick={() => void revoke(item.id)}>{t("Revoke")}</button>}
      </li>)}</ul>}
    {next && <button type="button" disabled={busy} onClick={() => setAfter(next)}>{t("Next")}</button>}
  </section>;
}
