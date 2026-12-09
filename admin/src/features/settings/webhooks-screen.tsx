import {useCallback, useEffect, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";

const webhooksMessages = defineMessages("webhooks#screen", [
  "Webhooks",
  "Send signed HTTP POST notifications through the durable job queue when site events occur.",
  "Refresh",
  "Add webhook",
  "Name",
  "Target URL",
  "Signing secret (HMAC-SHA256)",
  "Events",
  "Create webhook",
  "Configured webhooks",
  "No outbound webhooks configured yet.",
  "Send test",
  "Deliveries",
  "Delete",
  "Disable",
  "Enable",
  "Webhook created.",
  "Test webhook enqueued.",
  "Recent deliveries",
  "No delivery attempts recorded yet.",
  "Close",
]);

interface Webhook {
  webhook_id: string; name: string; target_url: string; events: string[];
  has_secret: boolean; enabled: boolean; updated_at: string;
}
interface WebhookDelivery {
  delivery_id: string; event_name: string; status_code: number; duration_ms: number;
  outcome: string; error_detail?: string; created_at: string;
}

export function WebhooksScreen() {
  const t = useMessages(webhooksMessages);
  const [hooks, setHooks] = useState<Webhook[]>([]);
  const [supported, setSupported] = useState<string[]>(["content.published", "content.unpublished", "form.submitted", "comment.created"]);
  const [name, setName] = useState("");
  const [targetURL, setTargetURL] = useState("");
  const [secret, setSecret] = useState("");
  const [events, setEvents] = useState<string[]>(["content.published"]);
  const [deliveries, setDeliveries] = useState<{hook: Webhook; items: WebhookDelivery[]} | null>(null);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const res = await api<{supported_events: string[]; items: Webhook[]}>("/webhooks");
      setHooks(res.items ?? []);
      if (res.supported_events?.length) setSupported(res.supported_events);
    } catch (e) {
      setError(errorText(e));
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const toggleEvent = (ev: string) => {
    setEvents(prev => prev.includes(ev) ? prev.filter(x => x !== ev) : [...prev, ev]);
  };

  const create = async (e: FormEvent) => {
    e.preventDefault();
    setError(""); setNotice("");
    try {
      await api("/webhooks", "POST", {name, target_url: targetURL, secret, events, enabled: true});
      setName(""); setTargetURL(""); setSecret("");
      setNotice(t("Webhook created."));
      await load();
    } catch (err) {
      setError(errorText(err));
    }
  };

  const toggleEnabled = async (h: Webhook) => {
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}`, "PUT", {
        name: h.name, target_url: h.target_url, events: h.events, enabled: !h.enabled,
      });
      await load();
    } catch (err) { setError(errorText(err)); }
  };

  const remove = async (h: Webhook) => {
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}`, "DELETE");
      await load();
    } catch (err) { setError(errorText(err)); }
  };

  const sendTest = async (h: Webhook) => {
    setNotice(""); setError("");
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}/test`, "POST");
      setNotice(t("Test webhook enqueued."));
    } catch (err) { setError(errorText(err)); }
  };

  const showDeliveries = async (h: Webhook) => {
    try {
      const res = await api<{items: WebhookDelivery[]}>(`/webhooks/${encodeURIComponent(h.webhook_id)}/deliveries`);
      setDeliveries({hook: h, items: res.items ?? []});
    } catch (err) { setError(errorText(err)); }
  };

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader title={t("Webhooks")} actions={<button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>}>
      <p>{t("Send signed HTTP POST notifications through the durable job queue when site events occur.")}</p>
      {notice && <Notice tone="success"><p>{notice}</p></Notice>}
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <PostBox title={t("Add webhook")}>
      <form onSubmit={e => void create(e)}>
        <FormTable>
          <FormTableRow label={t("Name")}>
            {c => <input {...c} className="form-control" required value={name} onChange={e => setName(e.target.value)} placeholder="Cloudflare / Slack / CI"/>}
          </FormTableRow>
          <FormTableRow label={t("Target URL")}>
            {c => <input {...c} type="url" className="form-control" required value={targetURL} onChange={e => setTargetURL(e.target.value)} placeholder="https://example.com/webhook"/>}
          </FormTableRow>
          <FormTableRow label={t("Signing secret (HMAC-SHA256)")}>
            {c => <input {...c} type="password" className="form-control" value={secret} onChange={e => setSecret(e.target.value)} placeholder="Optional shared secret"/>}
          </FormTableRow>
          <FormTableRow label={t("Events")}>
            {() => <div style={{display: "flex", gap: "12px", flexWrap: "wrap"}}>
              {supported.filter(ev => ev !== "webhook.test").map(ev => <label key={ev} className="ps-check">
                <input type="checkbox" checked={events.includes(ev)} onChange={() => toggleEvent(ev)}/>
                <span><code>{ev}</code></span>
              </label>)}
            </div>}
          </FormTableRow>
        </FormTable>
        <p style={{marginTop: "10px"}}><button type="submit" className="rc-button rc-button-primary">{t("Create webhook")}</button></p>
      </form>
    </PostBox>

    <PostBox title={t("Configured webhooks")}>
      {hooks.length === 0 ? <p>{t("No outbound webhooks configured yet.")}</p> :
        <table className="widefat striped">
          <thead><tr><th>{t("Name")}</th><th>{t("Target URL")}</th><th>{t("Events")}</th><th>Status</th><th>Actions</th></tr></thead>
          <tbody>{hooks.map(h => <tr key={h.webhook_id}>
            <td><strong>{h.name}</strong>{h.has_secret ? " (HMAC)" : ""}</td>
            <td><code>{h.target_url}</code></td>
            <td>{h.events.map(ev => <code key={ev} style={{marginRight: "4px"}}>{ev}</code>)}</td>
            <td>{h.enabled ? "Active" : "Disabled"}</td>
            <td>
              <div style={{display: "flex", gap: "6px", flexWrap: "wrap"}}>
                <button type="button" className="rc-button" onClick={() => void sendTest(h)}>{t("Send test")}</button>
                <button type="button" className="rc-button" onClick={() => void showDeliveries(h)}>{t("Deliveries")}</button>
                <button type="button" className="rc-button" onClick={() => void toggleEnabled(h)}>{h.enabled ? t("Disable") : t("Enable")}</button>
                <button type="button" className="rc-button" onClick={() => void remove(h)}>{t("Delete")}</button>
              </div>
            </td>
          </tr>)}</tbody>
        </table>}
    </PostBox>

    {deliveries && <PostBox title={`${t("Recent deliveries")}: ${deliveries.hook.name}`}>
      {deliveries.items.length === 0 ? <p>{t("No delivery attempts recorded yet.")}</p> :
        <table className="widefat striped">
          <thead><tr><th>Time</th><th>Event</th><th>Status</th><th>Duration</th><th>Outcome</th><th>Error</th></tr></thead>
          <tbody>{deliveries.items.map(d => <tr key={d.delivery_id}>
            <td>{new Date(d.created_at).toLocaleString()}</td>
            <td><code>{d.event_name}</code></td>
            <td>{d.status_code || "—"}</td>
            <td>{d.duration_ms} ms</td>
            <td>{d.outcome}</td>
            <td>{d.error_detail || "—"}</td>
          </tr>)}</tbody>
        </table>}
      <p style={{marginTop: "10px"}}><button type="button" className="rc-button" onClick={() => setDeliveries(null)}>{t("Close")}</button></p>
    </PostBox>}
  </main>;
}
