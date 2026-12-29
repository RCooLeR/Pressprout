import {useEffect, useState} from "react";
import {FormActions, FormTable, FormTableRow, ListTable, NavTabs, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, can, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
import {deskHref} from "../../desk/router";
import {useCapabilityLabel} from "../users/use-roles";
import {PublicationCanceled, useUnpreparedPictures} from "../editor/unprepared-pictures";
import {agentMessages} from "./agent-messages";
import {ArticleShareClientsPanel} from "./screen";

type AgentConnection = {
  id: string; actor_id: string; account?: string; client_id: string; client_name: string; redirect_uri: string; scopes: string[];
  direct_publication: boolean; status: "active" | "pending" | "expired" | "revoked"; approved_at: string; expires_at: string; last_used_at?: string;
};

type AgentRequest = {
  id: string; account: string; client_name: string; operation: string; content_id: string; locale: string; title?: string;
  arguments: unknown; status: "pending" | "unconfirmed" | "approved" | "rejected" | "failed" | "expired"; created_at: string; expires_at: string;
  decided_at?: string; decided_by?: string; outcome?: string; can_decide: boolean;
};

type AgentSettings = {any_client: boolean; allow_loopback_dcr: boolean; client_domains: string[]; connection_lifetime_hours: number; version: number};

function useDate() {
  const {locale} = useDeskLanguage();
  return (value?: string) => formatDeskDateTime(value, locale);
}

const commonAgentHosts = ["claude.ai", "chatgpt.com", "cursor.com", "vscode.dev"] as const;

const mcpClientTabs = ["claude-code", "json", "vscode", "key"] as const;
type MCPClientTab = typeof mcpClientTabs[number];

function initialMCPClientTab(): MCPClientTab {
  const raw = window.location.hash.replace(/^#mcp-/, "") as MCPClientTab;
  return mcpClientTabs.includes(raw) ? raw : "claude-code";
}

// The connection snippets live on Connected agents; the other agent screens point there instead
// of repeating the whole card.
function SetupCardLink() {
  const t = useMessages(agentMessages);
  return <p className="ps-muted"><a href={deskHref("agents")}>{t("Connect an AI client on the Connected agents screen.")}</a></p>;
}

function MCPSetupCard() {
  const t = useMessages(agentMessages);
  const [clientTab, setClientTab] = useState<MCPClientTab>(initialMCPClientTab);
  const selectClientTab = (next: MCPClientTab) => {
    setClientTab(next);
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${window.location.search}#mcp-${next}`);
  };
  const [copied, setCopied] = useState(false);
  const [probe, setProbe] = useState<"idle" | "ok" | "fail">("idle");
  const complete = `${window.location.origin}/mcp`;
  const endpoint = `${complete}?profile=start`;

  const snippet = (() => {
    switch (clientTab) {
      case "claude-code":
        return `claude mcp add --transport http pressprout "${endpoint}"`;
      case "vscode":
        return JSON.stringify({servers: {pressprout: {type: "http", url: endpoint}}}, null, 2);
      case "key":
        return JSON.stringify({mcpServers: {pressprout: {url: endpoint, headers: {Authorization: "Bearer ppk1_<your-personal-key>"}}}}, null, 2);
      default:
        return JSON.stringify({mcpServers: {pressprout: {url: endpoint}}}, null, 2);
    }
  })();

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(snippet);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch { /* ignore */ }
  };

  const testDiscovery = async () => {
    try {
      const res = await fetch(`${window.location.origin}/.well-known/oauth-protected-resource/mcp`);
      setProbe(res.ok ? "ok" : "fail");
    } catch {
      setProbe("fail");
    }
  };

  return <PostBox title={t("Quick-connect an AI client")}>
    <NavTabs label={t("Quick-connect an AI client")} items={[
      {key: "claude-code", label: "Claude Code", current: clientTab === "claude-code", onSelect: () => selectClientTab("claude-code")},
      {key: "json", label: "Claude / Cursor / Antigravity", current: clientTab === "json", onSelect: () => selectClientTab("json")},
      {key: "vscode", label: "VS Code Copilot", current: clientTab === "vscode", onSelect: () => selectClientTab("vscode")},
      {key: "key", label: "Personal Key (ppk1)", current: clientTab === "key", onSelect: () => selectClientTab("key")},
    ]}/>
    <pre style={{padding: "10px 12px", borderRadius: "6px", overflowX: "auto", marginTop: "8px"}}><code>{snippet}</code></pre>
    <p className="ps-muted">{t("With this address the agent first sees the most used tools and finds all others when it needs them. For the complete list at once, use {address}.", {address: complete})}</p>
    <div style={{display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap"}}>
      <button type="button" className="rc-button" onClick={() => void copy()}>{copied ? t("Copied") : t("Copy snippet")}</button>
      <button type="button" className="rc-button" onClick={() => void testDiscovery()}>{t("Test discovery")}</button>
      {probe === "ok" && <span className="ps-badge">{t("Discovery ready")}</span>}
      {probe === "fail" && <span className="ps-badge is-pending">{t("Discovery unavailable")}</span>}
    </div>
  </PostBox>;
}

/** The connections of the signed-in user and, for a user manager, every connection on the site. */
export function AgentsScreen({session, tab = "agents"}: {session: Session; tab?: "agents" | "clients"}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
  const labels = useAdminPatternLabels();
  const capability = useCapabilityLabel();
  const date = useDate();
  const manager = can(session, "users");
  const manageApproval = manager && !session.locale && can(session, "publish");
  const [all, setAll] = useState(false);
  const [items, setItems] = useState<AgentConnection[]>([]);
  const [next, setNext] = useState<string>();
  const [before, setBefore] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({limit: "50"});
    if (all) query.set("all", "1");
    if (before) query.set("before", before);
    api<{items: AgentConnection[]; next?: string}>(`/agents/connections?${query}`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setItems(result.items); setNext(result.next); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); });
    return () => controller.abort();
  }, [all, before, reload]);

  const act = async (path: string, method: string, body: unknown) => {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      await api(path, method, body);
      setReload(value => value + 1);
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const statusLabel = (item: AgentConnection) => ({active: t("Active"), pending: t("Waiting for the agent"), expired: t("Expired"), revoked: t("Revoked")})[item.status];
  return <main id="main" className="ps-main ps-users ps-agents" lang={locale}>
    <ScreenHeader title={t("Connected agents")}>
      {problem && <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setProblem("")}>{problem}</Notice>}
    </ScreenHeader>
    <NavTabs label={t("Connected agents")} items={[
      {key: "agents", label: t("Connected agents"), href: deskHref("agents"), current: tab === "agents"},
      {key: "clients", label: t("Article-share clients"), href: deskHref("agents", {tab: "clients"}), current: tab === "clients"},
    ]}/>
    {tab === "clients" ? <ArticleShareClientsPanel/> : <>
    <ListTable<AgentConnection> label={all ? t("All connections on this site") : t("Your connections")} rows={items} rowKey={item => item.id}
      labels={labels.listTable} empty={t("No agent is connected.")}
      filters={manager ? <label style={{display: "inline-flex", alignItems: "center", gap: "0.45rem"}}>
        <input type="checkbox" className="form-check-input" checked={all} disabled={busy} onChange={event => { setAll(event.target.checked); setBefore(undefined); }}/>
        <span>{t("All connections on this site")}</span>
      </label> : undefined}
      columns={[
        {key: "agent", header: t("Agent"), primary: true, render: item => <>
          <strong><bdi>{item.client_name}</bdi></strong>
          <div className="ps-muted"><small><bdi>{item.client_id}</bdi></small></div>
          {item.direct_publication && <span className="ps-badge">{t("Changes without approval")}</span>}
        </>},
        ...(all ? [{key: "account", header: t("Account"), render: (item: AgentConnection) => <bdi>{item.account || "—"}</bdi>}] : []),
        {key: "access", header: t("Access"), render: item => <>
          {item.scopes.map(capability).join(", ") || "—"}
          {item.status === "active" && (manageApproval || item.direct_publication) &&
            <div className="ps-muted"><small>{t("Within its existing permissions, this agent can skip approval for publishing, unpublishing, scheduling, canceling schedules, trashing articles, creating content types, updating schemas, saving designs and purging caches.")}</small></div>}
        </>},
        {key: "status", header: t("Status"), render: item => <span className={item.status === "active" ? "ps-badge" : "ps-badge is-pending"}>{statusLabel(item)}</span>},
        {key: "connected", header: t("Connected"), render: item => date(item.approved_at)},
        {key: "ends", header: t("Ends"), render: item => date(item.expires_at)},
        {key: "last", header: t("Last used"), render: item => date(item.last_used_at)},
        {key: "actions", header: t("Actions"), render: item => (item.status === "active" || item.status === "pending") ? <div className="ps-users-actions">
          <button type="button" className="rc-button" disabled={busy} onClick={() => void act(`/agents/connections/${encodeURIComponent(item.id)}/revoke`, "POST", {})}>{t("Revoke")}</button>
          {manageApproval && item.status === "active" && <button type="button" className="rc-button" disabled={busy}
            onClick={() => void act(`/agents/connections/${encodeURIComponent(item.id)}/direct-publication`, "PUT", {direct: !item.direct_publication})}>
            {item.direct_publication ? t("Require approval for changes") : t("Allow changes without approval")}
          </button>}
        </div> : "—"},
      ]}/>
    {next && <FormActions><button type="button" className="rc-button" disabled={busy} onClick={() => setBefore(next)}>{t("Next page")}</button></FormActions>}
    <MCPSetupCard/>
    </>}
  </main>;
}

/** Proposed campaigns wait for a person as requests do, so the inbox leads to them. */
function WaitingCampaigns() {
  const t = useMessages(agentMessages);
  const date = useDate();
  const [items, setItems] = useState<{campaign_id: string; title: string; proposed_at: string; authorized_at?: string}[]>([]);
  useEffect(() => {
    const controller = new AbortController();
    // Somebody who may not read drafts has no campaigns; the inbox works without them.
    api<{items: typeof items}>("/editorial-campaigns", "GET", undefined, undefined, controller.signal).then(
      page => { if (!controller.signal.aborted) setItems(page.items.filter(item => !item.authorized_at)); }, () => undefined);
    return () => controller.abort();
  }, []);
  if (!items.length) return null;
  return <PostBox title={t("Campaigns waiting for a decision")}>
    <ul className="ps-list">{items.map(item => <li key={item.campaign_id}>
      <a href={deskHref("calendar", {campaign: item.campaign_id})}>{item.title}</a> · {date(item.proposed_at)}
    </li>)}</ul>
  </PostBox>;
}

/** The revision that the request would make public. */
function publishedRevision(item: AgentRequest): number | undefined {
  if (item.operation !== "publish" && item.operation !== "schedule") return undefined;
  const {revision, action} = (item.arguments ?? {}) as {revision?: unknown; action?: unknown};
  return typeof revision === "number" && action !== "withdraw" ? revision : undefined;
}

/** Publication, scheduling and trashing that agents asked for, waiting for a person. */
export function AgentRequestsScreen() {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
  const labels = useAdminPatternLabels();
  const date = useDate();
  const [pendingOnly, setPendingOnly] = useState(true);
  const [items, setItems] = useState<AgentRequest[]>([]);
  const [next, setNext] = useState<string>();
  const [before, setBefore] = useState<string>();
  const [reasons, setReasons] = useState<Record<string, string>>({});
  const pictures = useUnpreparedPictures();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({limit: "50"});
    if (pendingOnly) query.set("status", "pending");
    if (before) query.set("before", before);
    api<{items: AgentRequest[]; next?: string}>(`/agents/requests?${query}`, "GET", undefined, undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) { setItems(result.items); setNext(result.next); } },
      error => { if (!controller.signal.aborted) setProblem(errorText(error)); });
    return () => controller.abort();
  }, [pendingOnly, before, reload]);

  const decide = async (item: AgentRequest, approve: boolean) => {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      const revision = publishedRevision(item);
      if (approve && revision) await pictures.check(item.content_id, revision);
      const result = await api<{status: string; outcome?: string}>(`/agents/requests/${encodeURIComponent(item.id)}/${approve ? "approve" : "reject"}`, "POST",
        approve ? {} : {reason: reasons[item.id] ?? ""});
      if (result.status === "unconfirmed") setProblem(t("Publication may have changed. Check the article before retrying."));
      if (result.status === "failed") setProblem(`${t("Failed")}: ${result.outcome ?? ""}`);
      setReload(value => value + 1);
    } catch (error) {
      if (!(error instanceof PublicationCanceled)) setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const operation = (id: string) => ({
    publish: t("Publish"),
    unpublish: t("Unpublish"),
    schedule: t("Schedule"),
    cancelSchedule: t("Cancel schedule"),
    trashArticle: t("Move to trash"),
    purgeCache: t("Purge HTML cache"),
    saveSiteDesign: t("Save site design"),
    createContentType: t("Create content type"),
    updateContentTypeSchema: t("Update content type schema"),
  })[id] ?? id;
  const statusLabel = (id: AgentRequest["status"]) => ({pending: t("Pending"), unconfirmed: t("Result unconfirmed"), approved: t("Approved"), rejected: t("Rejected"), failed: t("Failed"), expired: t("Expired")})[id];

  return <main id="main" className="ps-main ps-users ps-agent-requests" lang={locale}>
    {pictures.dialog}
    <ScreenHeader title={t("Approval inbox")}>
      {problem && <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setProblem("")}>{problem}</Notice>}
    </ScreenHeader>
    <p className="ps-muted">{t("Approving runs the operation with your own account, with these exact arguments. If the article changed since the request, the approval fails and the agent must ask again.")}</p>
    <p><label style={{display: "inline-flex", alignItems: "center", gap: "0.45rem"}}>
      <input type="checkbox" className="form-check-input" checked={pendingOnly} disabled={busy} onChange={event => { setPendingOnly(event.target.checked); setBefore(undefined); }}/>
      <span>{t("Show waiting requests only")}</span>
    </label></p>
    <WaitingCampaigns/>
    {items.length === 0 ? <PostBox title={t("Approval inbox")}><p className="ps-muted">{t("No request is waiting.")}</p></PostBox>
      : <div style={{display: "flex", flexDirection: "column", gap: "1rem"}}>{items.map(item => {
        const isSiteWide = !item.content_id || item.content_id === "00000000-0000-0000-0000-000000000000";
        return <PostBox key={item.id} title={`${operation(item.operation)}: ${isSiteWide ? t("Site-wide") : (item.title || item.content_id)}`}>
        <dl className="ps-facts">
          <dt>{t("Requested by")}</dt><dd>{t("{agent}, on behalf of {account}", {agent: item.client_name, account: item.account})}</dd>
          {!isSiteWide && <><dt>{t("Language")}</dt><dd>{item.locale}</dd></>}
          <dt>{t("Requested")}</dt><dd>{date(item.created_at)}</dd>
          <dt>{t("Status")}</dt><dd><span className={item.status === "approved" ? "ps-badge" : "ps-badge is-pending"}>{statusLabel(item.status)}</span></dd>
          {item.decided_by && <><dt>{t("Decided by")}</dt><dd><bdi>{item.decided_by}</bdi> · {date(item.decided_at)}</dd></>}
          {item.outcome && <><dt>{t("Outcome")}</dt><dd>{item.status === "unconfirmed" && (item.operation === "publish" || item.operation === "unpublish") ? t("Publication may have changed. Check the article before retrying.") : <code>{item.outcome}</code>}</dd></>}
        </dl>
        <dl className="ps-agent-request-arguments">{Object.entries(item.arguments && typeof item.arguments === "object" ? item.arguments as Record<string, unknown> : {})
          .filter(([key]) => !hiddenArguments.has(key)).map(([key, value]) => {
            const label = Object.hasOwn(argumentLabels, key) ? argumentLabels[key as keyof typeof argumentLabels] : undefined;
            const text = key === "visibility" && (value === "public" || value === "private") ? t(value === "public" ? "Public" : "Private")
              : typeof value === "string" ? value : JSON.stringify(value);
            const full = label ? <bdi>{text}</bdi> : <code>{text}</code>;
            return <div key={key} style={{minWidth:0, overflowWrap:"anywhere"}}><dt>{label ? t(label) : <code>{key}</code>}</dt>
              <dd>{key !== "path" && text.length > 160
                ? <details><summary>{t("Show full value")}</summary>{full}</details>
                : full}</dd></div>;
          })}</dl>
        {item.can_decide && <FormActions>
          <button type="button" className="ps-primary btn btn-primary" disabled={busy} onClick={() => void decide(item, true)}>{t("Approve")}</button>
          <input className="form-control" style={{maxWidth: "20rem"}} type="text" maxLength={500} placeholder={t("Reason for rejecting (optional)")} value={reasons[item.id] ?? ""} disabled={busy}
            onChange={event => setReasons(current => ({...current, [item.id]: event.target.value}))}/>
          <button type="button" className="rc-button" disabled={busy} onClick={() => void decide(item, false)}>{t("Reject")}</button>
        </FormActions>}
      </PostBox>;
      })}</div>}
    {next && <FormActions><button type="button" className="rc-button" disabled={busy} onClick={() => setBefore(next)}>{t("Next page")}</button></FormActions>}
    <SetupCardLink/>
  </main>;
}

// Readable names for the arguments agents send most. if_match only guards against an article
// that changed after the request, so it is not shown; long values are cut short.
const argumentLabels = {revision: "Revision", path: "Public address", visibility: "Visibility"} as const;
const hiddenArguments = new Set(["content_id", "if_match"]);

/** The hosts allowed to register and how long an agent connection lives. */
export function AgentSettingsScreen({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
  const labels = useAdminPatternLabels();
  const [settings, setSettings] = useState<AgentSettings>();
  const [domains, setDomains] = useState("");
  const [hours, setHours] = useState("");
  const [remote, setRemote] = useState(true);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    api<{settings: AgentSettings; remote_mcp: boolean}>("/agents/settings", "GET", undefined, undefined, controller.signal).then(result => {
      if (controller.signal.aborted) return;
      setSettings(result.settings);
      setDomains(result.settings.client_domains.join("\n"));
      setHours(String(result.settings.connection_lifetime_hours));
      setRemote(result.remote_mcp);
    }, error => { if (!controller.signal.aborted) setProblem(errorText(error)); });
    return () => controller.abort();
  }, []);

  const change = (value: Partial<AgentSettings>) => { setSettings(current => current && {...current, ...value}); setSaved(false); onDirty(true); };
  const save = async () => {
    if (!settings || busy) return;
    setBusy(true);
    onBusy(true);
    setProblem("");
    try {
      const client_domains = domains.split(/\s+/).map(value => value.trim()).filter(Boolean);
      const result = await api<{settings: AgentSettings}>("/agents/settings", "PUT",
        {any_client: settings.any_client, allow_loopback_dcr: settings.allow_loopback_dcr, client_domains, connection_lifetime_hours: Number(hours), version: settings.version});
      setSettings(result.settings);
      setDomains(result.settings.client_domains.join("\n"));
      setHours(String(result.settings.connection_lifetime_hours));
      setSaved(true);
      onDirty(false);
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
      onBusy(false);
    }
  };

  return <main id="main" className="ps-main ps-agent-settings" lang={locale}>
    <ScreenHeader title={t("Agent settings")}>
      {problem && <Notice tone="error" dismissLabel={labels.dismiss} onDismiss={() => setProblem("")}>{problem}</Notice>}
      {saved && <Notice tone="success" dismissLabel={labels.dismiss} onDismiss={() => setSaved(false)}>{t("Saved.")}</Notice>}
      {!remote && <Notice tone="warning">{t("Remote MCP is not configured for this site. Agents connect once an operator configures it.")}</Notice>}
    </ScreenHeader>
    {remote && <Notice tone="info">{t("Agents connect over remote MCP at {address}. See the guide Connect your agent.", {address: `${window.location.origin}/mcp`})}</Notice>}
    {settings && <PostBox title={t("Agent settings")}>
      <form onSubmit={event => { event.preventDefault(); void save(); }}>
        <p>{t("Agents connect while the Agents module is on (Settings › Modules). Turning it off ends every connection.")}</p>
        <FormTable>
          <FormTableRow label={t("Allowed agent hosts")} description={t("One host name per line, such as claude.ai. An agent that identifies itself with a client ID metadata document is allowed only if the document's host is listed. Agents in the operator's remote MCP file need no entry.")}>
            {control => <>
              <textarea {...control} className="form-control" rows={6} value={domains} spellCheck={false} disabled={busy}
                onChange={event => { setDomains(event.target.value); setSaved(false); onDirty(true); }}/>
              <div style={{display: "flex", gap: "6px", flexWrap: "wrap", marginTop: "6px", alignItems: "center"}}>
                <small className="ps-muted">{t("Add common hosts")}:</small>
                {commonAgentHosts.map(host => <button key={host} type="button" className="rc-button" disabled={busy} onClick={() => {
                  const list = domains.split(/\s+/).map(v => v.trim()).filter(Boolean);
                  if (!list.includes(host)) {
                    setDomains([...list, host].join("\n"));
                    setSaved(false);
                    onDirty(true);
                  }
                }}>+ {host}</button>)}
              </div>
            </>}
          </FormTableRow>
          <FormTableRow label={t("Local client registration")} description={t("Public PKCE-only clients with localhost/127.0.0.1 callbacks only. Every connection still requires user approval in the consent screen.")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={settings.allow_loopback_dcr} disabled={busy} onChange={event => change({allow_loopback_dcr: event.target.checked})}/>
              <span>{t("Allow native desktop and CLI agents on localhost to register automatically (RFC 7591)")}</span>
            </label>}
          </FormTableRow>
          <FormTableRow label={t("Open registration")} description={t("Not recommended: any website could then present itself as an agent to your users.")} group>
            {() => <label style={{display: "inline-flex", alignItems: "center", gap: "0.5rem"}}>
              <input type="checkbox" className="form-check-input" checked={settings.any_client} disabled={busy} onChange={event => change({any_client: event.target.checked})}/>
              <span>{t("Allow any agent with an https client ID metadata document")}</span>
            </label>}
          </FormTableRow>
          <FormTableRow label={t("Connection lifetime in hours")} description={t("An agent connection ends this long after approval, refreshes included: 1 to 8760 hours (365 days). A shorter lifetime also ends live connections sooner. Signing out of the desk keeps agent connections; signing out everywhere else ends them.")}>
            {control => <input {...control} className="form-control" style={{maxWidth: "10rem"}} type="number" inputMode="numeric" min={1} max={8760} step={1} required value={hours} disabled={busy}
              onChange={event => { setHours(event.target.value); setSaved(false); onDirty(true); }}/>}
          </FormTableRow>
        </FormTable>
        <FormActions>
          <button type="submit" className="ps-primary btn btn-primary" disabled={busy}>{t("Save")}</button>
        </FormActions>
      </form>
    </PostBox>}
    {remote && <SetupCardLink/>}
  </main>;
}
