import {useEffect, useState} from "react";
import {api, errorText} from "../../api";
import type {ArticleSummary} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {remoteMCPMessages} from "./messages";
import {articleHistoryMessages} from "../article-history/messages";
import {overviewMessages} from "../overview/overview-messages";
import {adminOperationMessages} from "../admin-operations/messages";
import {operationLabel, selectableAdminOperations, adminOperationSelectionValid, supportedOperation, translationCreationOperation} from "../admin-operations/model";
import type {OperationCatalog, OperationReference} from "../admin-operations/model";

type Pending = {
  kind?: "site_operations";
  requested_operations?: OperationReference[];
  eligible_operations?: OperationReference[];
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
  kind?: "site_operations"; operations?: OperationReference[];
  scope?: {share_text: boolean; share_seo: boolean; share_media: boolean; share_full_read?: boolean; share_save?: boolean; share_history?: boolean};
};

export function RemoteMCPScreen({rest}: {rest: string}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(remoteMCPMessages);
  const historyText = useMessages(articleHistoryMessages);
  const operationText = useMessages(adminOperationMessages);
  const permissionLabel = (id: string) => { const label = operationLabel(id); return label ? operationText(label) : id; };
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
  const [fullRead, setFullRead] = useState(false);
  const [save, setSave] = useState(false);
  const [history, setHistory] = useState(false);
  const [operations, setOperations] = useState<string[]>([]);
  const [catalog, setCatalog] = useState<OperationCatalog>();
  const [catalogProblem, setCatalogProblem] = useState(false);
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
    setOperations([]);
    api<Pending>("/remote-mcp/pending", "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setPending(result); setPendingLoading(false); } },
      error => { if (!controller.signal.aborted) { setProblem(errorText(error)); setPendingLoading(false); } },
    );
    return () => controller.abort();
  }, [consent]);

  useEffect(() => {
    if (!consent || !pending || pending.kind === "site_operations") return;
    const controller = new AbortController();
    setSelected("");
    setArticles([]);
    api<{items?: ArticleSummary[]; total?: number}>(`/content?page=${page}&per_page=50`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setArticles(result.items ?? []); setTotal(result.total ?? 0); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); },
    );
    return () => controller.abort();
  }, [consent, page, pending]);

  useEffect(() => {
    if (!consent || pending?.kind !== "site_operations") return;
    const controller = new AbortController();
    setCatalog(undefined); setCatalogProblem(false);
    api<OperationCatalog>("/session/integration-keys/operations", "GET", undefined, undefined, controller.signal).then(value => {
      if (!Array.isArray(value.operations) || !Array.isArray(value.presets)) throw new Error("Invalid operation catalog");
      if (!controller.signal.aborted) setCatalog(value);
    }).catch(() => { if (!controller.signal.aborted) setCatalogProblem(true); });
    return () => controller.abort();
  }, [consent, pending]);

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
  const siteRequest = pending?.kind === "site_operations";
  const selectable = selectableAdminOperations(pending?.requested_operations ?? [], pending?.eligible_operations ?? [], catalog);
  const hasSelection = siteRequest ? adminOperationSelectionValid(operations, selectable) :
    !!chosen && ((canText && text) || (canSEO && seo) || (canMedia && media) || (canFullRead && fullRead));
  const respond = async (approve: boolean) => {
    if (!pending || busy || (approve && !hasSelection)) return;
    const reviewed = pending;
    setBusy(true);
    setProblem("");
    try {
      const body = approve && siteRequest ? {pending_id: reviewed.pending_id, review_context: reviewed.review_context, operations}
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
      setOperations([]);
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
      {siteRequest ? <>
        <p>{operationText("Choose the individual operations this client may perform. Nothing is selected automatically.")}</p>
        {catalogProblem && <p role="alert">{operationText("Could not load available permissions. Reload before creating a key or approving site access.")}</p>}
        <fieldset disabled={busy}>
          <legend>{operationText("CMS operations")}</legend>
          {(pending.requested_operations ?? []).map(operation => <div key={operation.id}>
            <label><input type="checkbox" checked={operations.includes(operation.id)} disabled={!selectable.has(operation.id)}
              onChange={event => setOperations(selected => event.target.checked ? [...selected, operation.id] : selected.filter(id => id !== operation.id))}/>
              {permissionLabel(operation.id)}</label>
            {operation.id === "moderateDiscussion" && <p>{operationText("Approving a comment can make it public. This permission also allows moving comments to pending, spam or trash.")}</p>}
            {translationCreationOperation(operation.id) && <p>{operationText("Creates an unpublished linked edition and copies eligible source fields. Language and article restrictions cannot be used; a content type restriction is allowed.")}</p>}
            {!supportedOperation(operation) ? <p>{operationText("This Desk cannot approve this operation. Reload to check for an updated version.")}</p> :
              catalog && !selectable.has(operation.id) && <p>{operationText("This permission is not available to your current account.")}</p>}
          </div>)}
        </fieldset>
        <p>{operationText("Only the selected operations are granted. Future operations require new consent.")}</p>
        <p>{operationText("Your current account permissions are checked for each content item.")}</p>
      </> : <>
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
      <button type="button" disabled={busy || !hasSelection} onClick={() => void respond(true)}>{t("Allow access")}</button>{" "}
      <button type="button" disabled={busy} onClick={() => void respond(false)}>{t("Deny access")}</button>
    </section>}
    {!consent && <section>
      <h2>{t("Connections")}</h2>
      {connections.length === 0 ? <p>{t("No connections found.")}</p> : <ul>{connections.map(item =>
        <li key={item.id}><bdi>{item.client_id}</bdi> - {item.kind === "site_operations" ? operationText("CMS operations") : item.content_id} - {t("Expires")}: {item.expires_at}{" "}
          {item.kind === "site_operations" && <div>{t("Granted access")}: <ul>{item.operations?.map(operation => <li key={operation.id}>{permissionLabel(operation.id)}</li>)}</ul></div>}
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
