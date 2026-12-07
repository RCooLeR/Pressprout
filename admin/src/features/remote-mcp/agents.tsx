import {useEffect, useState} from "react";
import {api, can, errorText} from "../../api";
import type {Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {useCapabilityLabel} from "../users/use-roles";
import {agentMessages} from "./agent-messages";

type AgentConnection = {
  id: string; actor_id: string; account?: string; client_id: string; client_name: string; redirect_uri: string; scopes: string[];
  direct_publication: boolean; status: "active" | "pending" | "expired" | "revoked"; approved_at: string; expires_at: string; last_used_at?: string;
};

type AgentRequest = {
  id: string; account: string; client_name: string; operation: string; content_id: string; locale: string; title?: string;
  arguments: unknown; status: "pending" | "approved" | "rejected" | "failed" | "expired"; created_at: string; expires_at: string;
  decided_at?: string; decided_by?: string; outcome?: string; can_decide: boolean;
};

type AgentSettings = {any_client: boolean; client_domains: string[]; connection_lifetime_hours: number; version: number};

function useDate() {
  const {locale} = useDeskLanguage();
  return (value?: string) => value ? new Date(value).toLocaleString(locale) : "";
}

/** The connections of the signed-in user and, for a user manager, every connection on the site. */
export function AgentsScreen({session}: {session: Session}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
  const capability = useCapabilityLabel();
  const date = useDate();
  const manager = can(session, "users");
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
  const status = (item: AgentConnection) => ({active: t("Active"), pending: t("Waiting for the agent"), expired: t("Expired"), revoked: t("Revoked")})[item.status];
  return <main id="main" className="ps-main ps-users ps-agents" lang={locale}>
    <h1>{t("Connected agents")}</h1>
    {problem && <p role="alert">{problem}</p>}
    {manager && <p><label><input type="checkbox" checked={all} disabled={busy} onChange={event => { setAll(event.target.checked); setBefore(undefined); }}/> {t("All connections on this site")}</label></p>}
    <h2>{all ? t("All connections on this site") : t("Your connections")}</h2>
    {items.length === 0 ? <p>{t("No agent is connected.")}</p> : <table className="ps-table">
      <thead><tr>
        <th>{t("Agent")}</th>{all && <th>{t("Account")}</th>}<th>{t("Access")}</th><th>{t("Status")}</th><th>{t("Connected")}</th><th>{t("Ends")}</th><th>{t("Last used")}</th><th/>
      </tr></thead>
      <tbody>{items.map(item => <tr key={item.id}>
        <td><bdi>{item.client_name}</bdi><br/><small><bdi>{item.client_id}</bdi></small>{item.direct_publication && <><br/><strong>{t("Publishes without approval")}</strong></>}</td>
        {all && <td><bdi>{item.account}</bdi></td>}
        <td>{item.scopes.map(capability).join(", ")}</td>
        <td>{status(item)}</td>
        <td>{date(item.approved_at)}</td>
        <td>{date(item.expires_at)}</td>
        <td>{date(item.last_used_at)}</td>
        <td>{(item.status === "active" || item.status === "pending") && <>
          <button type="button" className="rc-button" disabled={busy} onClick={() => void act(`/agents/connections/${encodeURIComponent(item.id)}/revoke`, "POST", {})}>{t("Revoke")}</button>
          {manager && item.status === "active" && <button type="button" className="rc-button" disabled={busy}
            onClick={() => void act(`/agents/connections/${encodeURIComponent(item.id)}/direct-publication`, "PUT", {direct: !item.direct_publication})}>
            {item.direct_publication ? t("Require approval for publishing") : t("Allow publishing without approval")}</button>}
        </>}</td>
      </tr>)}</tbody>
    </table>}
    {next && <button type="button" className="rc-button" disabled={busy} onClick={() => setBefore(next)}>{t("Next page")}</button>}
  </main>;
}

/** Publication, scheduling and trashing that agents asked for, waiting for a person. */
export function AgentRequestsScreen() {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
  const date = useDate();
  const [pendingOnly, setPendingOnly] = useState(true);
  const [items, setItems] = useState<AgentRequest[]>([]);
  const [next, setNext] = useState<string>();
  const [before, setBefore] = useState<string>();
  const [reasons, setReasons] = useState<Record<string, string>>({});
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
      const result = await api<{status: string; outcome?: string}>(`/agents/requests/${encodeURIComponent(item.id)}/${approve ? "approve" : "reject"}`, "POST",
        approve ? {} : {reason: reasons[item.id] ?? ""});
      if (result.status === "failed") setProblem(`${t("Failed")}: ${result.outcome ?? ""}`);
      setReload(value => value + 1);
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };
  const operation = (id: string) => ({publish: t("Publish"), unpublish: t("Unpublish"), schedule: t("Schedule"), cancelSchedule: t("Cancel schedule"), trashArticle: t("Move to trash")})[id] ?? id;
  const status = (id: AgentRequest["status"]) => ({pending: t("Pending"), approved: t("Approved"), rejected: t("Rejected"), failed: t("Failed"), expired: t("Expired")})[id];
  return <main id="main" className="ps-main ps-users ps-agent-requests" lang={locale}>
    <h1>{t("Approval inbox")}</h1>
    {problem && <p role="alert">{problem}</p>}
    <p>{t("Approving runs the operation with your own account, with these exact arguments. If the article changed since the request, the approval fails and the agent must ask again.")}</p>
    <p><label><input type="checkbox" checked={pendingOnly} disabled={busy} onChange={event => { setPendingOnly(event.target.checked); setBefore(undefined); }}/> {t("Show waiting requests only")}</label></p>
    {items.length === 0 ? <p>{t("No request is waiting.")}</p> : <ul className="ps-agent-request-list">{items.map(item => <li key={item.id} className="ps-panel">
      <h2>{operation(item.operation)}: <bdi>{item.title || item.content_id}</bdi></h2>
      <dl>
        <dt>{t("Requested by")}</dt><dd>{t("{agent}, on behalf of {account}", {agent: item.client_name, account: item.account})}</dd>
        <dt>{t("Language")}</dt><dd>{item.locale}</dd>
        <dt>{t("Requested")}</dt><dd>{date(item.created_at)}</dd>
        <dt>{t("Status")}</dt><dd>{status(item.status)}</dd>
        {item.decided_by && <><dt>{t("Decided by")}</dt><dd><bdi>{item.decided_by}</bdi> · {date(item.decided_at)}</dd></>}
        {item.outcome && <><dt>{t("Outcome")}</dt><dd><code>{item.outcome}</code></dd></>}
      </dl>
      <h3>{t("Operation")}</h3>
      <dl className="ps-agent-request-arguments">{Object.entries(item.arguments && typeof item.arguments === "object" ? item.arguments as Record<string, unknown> : {})
        .filter(([key]) => key !== "content_id").map(([key, value]) => <div key={key}><dt><code>{key}</code></dt><dd><code>{typeof value === "string" ? value : JSON.stringify(value)}</code></dd></div>)}</dl>
      {item.can_decide && <div className="ps-users-actions">
        <button type="button" className="rc-button" disabled={busy} onClick={() => void decide(item, true)}>{t("Approve")}</button>
        <label>{t("Reason for rejecting (optional)")} <input type="text" maxLength={500} value={reasons[item.id] ?? ""} disabled={busy}
          onChange={event => setReasons(current => ({...current, [item.id]: event.target.value}))}/></label>
        <button type="button" className="rc-button" disabled={busy} onClick={() => void decide(item, false)}>{t("Reject")}</button>
      </div>}
    </li>)}</ul>}
    {next && <button type="button" className="rc-button" disabled={busy} onClick={() => setBefore(next)}>{t("Next page")}</button>}
  </main>;
}

/** The hosts allowed to register and how long an agent connection lives. */
export function AgentSettingsScreen({onDirty, onBusy}: {onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(agentMessages);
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
        {any_client: settings.any_client, client_domains, connection_lifetime_hours: Number(hours), version: settings.version});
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
    <h1>{t("Agent settings")}</h1>
    {problem && <p role="alert">{problem}</p>}
    {!remote && <p className="ps-notice">{t("Remote MCP is not configured for this site. Agents connect once an operator configures it.")}</p>}
    {remote && <p>{t("Agents connect over remote MCP at {address}. See the guide Connect your agent.", {address: `${window.location.origin}/mcp`})}</p>}
    {settings && <form onSubmit={event => { event.preventDefault(); void save(); }}>
      <fieldset disabled={busy}>
        <p>{t("Agents connect while the Agents module is on (Settings › Modules). Turning it off ends every connection.")}</p>
        <label htmlFor="ps-agent-domains">{t("Allowed agent hosts")}</label>
        <textarea id="ps-agent-domains" rows={6} value={domains} spellCheck={false} onChange={event => { setDomains(event.target.value); setSaved(false); onDirty(true); }}/>
        <p>{t("One host name per line, such as claude.ai. An agent that identifies itself with a client ID metadata document is allowed only if the document's host is listed. Agents in the operator's remote MCP file need no entry.")}</p>
        <label><input type="checkbox" checked={settings.any_client} onChange={event => change({any_client: event.target.checked})}/> {t("Allow any agent with an https client ID metadata document")}</label>
        <p>{t("Not recommended: any website could then present itself as an agent to your users.")}</p>
        <label htmlFor="ps-agent-lifetime">{t("Connection lifetime in hours")}</label>
        <input id="ps-agent-lifetime" type="number" inputMode="numeric" min={1} max={720} step={1} required value={hours}
          onChange={event => { setHours(event.target.value); setSaved(false); onDirty(true); }}/>
        <p>{t("An agent connection ends this long after approval, refreshes included: 1 to 720 hours (30 days). A shorter lifetime also ends live connections sooner. Signing out of the desk keeps agent connections; signing out everywhere else ends them.")}</p>
        <button type="submit" className="rc-button">{t("Save")}</button>{saved && <span role="status"> {t("Saved.")}</span>}
      </fieldset>
    </form>}
  </main>;
}
