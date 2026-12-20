import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {FormTable, FormTableRow, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "../../api";
import {catalogResponses} from "../../desk/catalog-pages";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {defineMessages} from "../../desk-language-packs";

const webhooksMessages = defineMessages("webhooks#screen", [
  "Webhooks",
  "Send signed HTTP POST notifications through the durable job queue when site events occur.",
  "Refresh",
  "Add webhook",
  "Edit",
  "Edit webhook",
  "Save changes",
  "Webhook updated.",
  "This webhook changed. Refresh the list and choose Edit again.",
  "Leave blank to keep the current signing secret.",
  "Enable the webhook before sending a test.",
  "Delivery reference",
  "Name",
  "Target URL",
  "Public HTTPS URL only.",
  "Signing secret (HMAC-SHA256)",
  "Optional shared secret",
  "Events",
  "Create webhook",
  "Configured webhooks",
  "No outbound webhooks configured yet.",
  "Status",
  "Actions",
  "Active",
  "Disabled",
  "Send test",
  "Deliveries",
  "Delete",
  "Confirm delete",
  "Cancel",
  "Deleting a webhook also permanently removes its delivery history.",
  "Webhook deleted.",
  "Disable",
  "Enable",
  "Webhook created.",
  "Test webhook enqueued.",
  "Recent deliveries",
  "No delivery attempts recorded yet.",
  "Time",
  "Event",
  "Duration",
  "Outcome",
  "Error",
  "Close",
]);

interface Webhook {
  webhook_id: string; name: string; target_url: string; events: string[];
  has_secret: boolean; enabled: boolean; updated_at: string;
}
interface WebhookDelivery {
  delivery_id: string; job_id?: string; event_name: string; status_code: number; duration_ms: number;
  outcome: string; error_detail?: string; created_at: string;
}

export function WebhooksScreen() {
  const t = useMessages(webhooksMessages);
  const {locale} = useDeskLanguage();
  const [hooks, setHooks] = useState<Webhook[]>([]);
  const [supported, setSupported] = useState<string[]>(["content.published", "content.unpublished", "form.submitted", "comment.created"]);
  const [editingId, setEditingId] = useState("");
  const [revision, setRevision] = useState("");
  const editing = hooks.find(h => h.webhook_id === editingId);
  const form = useRef<HTMLFormElement>(null);
  const [name, setName] = useState("");
  const [targetURL, setTargetURL] = useState("");
  const [secret, setSecret] = useState("");
  const [events, setEvents] = useState<string[]>(["content.published"]);
  const [logId, setLogId] = useState("");
  const logHook = hooks.find(h => h.webhook_id === logId);
  const [deliveries, setDeliveries] = useState<{hook: Webhook; items: WebhookDelivery[]} | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState("");
  const [busyId, setBusyId] = useState("");
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const loadSeq = useRef(0);

  const load = useCallback(async () => {
    const seq = ++loadSeq.current;
    setError("");
    try {
      const items: Webhook[] = [];
      for await (const page of catalogResponses<{supported_events: string[]; items: Webhook[]}>("/webhooks")) {
        if (seq !== loadSeq.current) return;
        items.push(...page.items);
        if (page.supported_events?.length) setSupported(page.supported_events);
      }
      if (seq === loadSeq.current) setHooks(items);
    } catch (e) {
      if (seq === loadSeq.current) setError(errorText(e));
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const toggleEvent = (ev: string) => {
    setEvents(prev => prev.includes(ev) ? prev.filter(x => x !== ev) : [...prev, ev]);
  };

  const edit = (hook?: Webhook) => {
    setEditingId(hook?.webhook_id ?? "");
    setRevision(hook?.updated_at ?? "");
    setName(hook?.name ?? "");
    setTargetURL(hook?.target_url ?? "");
    setSecret("");
    setEvents(hook?.events ?? ["content.published"]);
    setConfirmDeleteId("");
    if (hook) form.current?.querySelector("input")?.focus();
  };

  useEffect(() => {
    if (editingId && !editing) edit();
  }, [editingId, editing]);

  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || busyId || (editingId && !editing)) return;
    setSaving(true);
    setError(""); setNotice("");
    try {
      const body = {name, target_url: targetURL, events, secret: secret || undefined, enabled: editing?.enabled ?? true};
      if (editing) await api(`/webhooks/${encodeURIComponent(editing.webhook_id)}`, "PUT", {...body, expected_updated_at: revision});
      else await api("/webhooks", "POST", body);
      edit();
      setNotice(editing ? t("Webhook updated.") : t("Webhook created."));
      await load();
    } catch (err) {
      setError(err instanceof APIError && err.status === 409 ? t("This webhook changed. Refresh the list and choose Edit again.") : errorText(err));
    } finally {
      setSaving(false);
    }
  };

  const toggleEnabled = async (h: Webhook) => {
    if (busyId) return;
    setBusyId(h.webhook_id);
    setError(""); setNotice("");
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}/enabled`, "PUT", {
        enabled: !h.enabled,
      });
      await load();
    } catch (err) { setError(errorText(err)); }
    finally { setBusyId(""); }
  };

  const remove = async (h: Webhook) => {
    if (busyId) return;
    setBusyId(h.webhook_id);
    setError(""); setNotice("");
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}`, "DELETE");
      setConfirmDeleteId("");
      setNotice(t("Webhook deleted."));
      await load();
    } catch (err) { setError(errorText(err)); }
    finally { setBusyId(""); }
  };

  const sendTest = async (h: Webhook) => {
    if (busyId) return;
    setBusyId(h.webhook_id);
    setNotice(""); setError("");
    try {
      await api(`/webhooks/${encodeURIComponent(h.webhook_id)}/test`, "POST");
      setNotice(t("Test webhook enqueued."));
    } catch (err) { setError(errorText(err)); }
    finally { setBusyId(""); }
  };

  useEffect(() => {
    if (!logHook) {
      setLogId("");
      setDeliveries(null);
      return;
    }
    let current = true;
    setError("");
    void api<{items: WebhookDelivery[]}>(`/webhooks/${encodeURIComponent(logHook.webhook_id)}/deliveries`)
      .then(res => { if (current) setDeliveries({hook: logHook, items: res.items ?? []}); })
      .catch(err => { if (current) setError(errorText(err)); });
    return () => { current = false; };
  }, [logHook]);

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader title={t("Webhooks")} actions={<button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>}>
      <p>{t("Send signed HTTP POST notifications through the durable job queue when site events occur.")}</p>
      {notice && <Notice tone="success"><p>{notice}</p></Notice>}
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <PostBox title={editing ? t("Edit webhook") : t("Add webhook")}>
      <form ref={form} onSubmit={e => void save(e)}>
        <FormTable>
          <FormTableRow label={t("Name")}>
            {c => <input {...c} className="form-control" required value={name} onChange={e => setName(e.target.value)} placeholder="Cloudflare / Slack / CI"/>}
          </FormTableRow>
          <FormTableRow label={t("Target URL")}>
            {c => <>
              <input {...c} type="url" className="form-control" required value={targetURL} onChange={e => setTargetURL(e.target.value)} placeholder="https://example.com/webhook"/>
              <p className="ps-settings-note">{t("Public HTTPS URL only.")}</p>
            </>}
          </FormTableRow>
          <FormTableRow label={t("Signing secret (HMAC-SHA256)")}>
            {c => <input {...c} type="password" className="form-control" value={secret} onChange={e => setSecret(e.target.value)} autoComplete="new-password" placeholder={editing?.has_secret ? t("Leave blank to keep the current signing secret.") : t("Optional shared secret")}/>}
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
        <p style={{marginTop: "10px"}}><button type="submit" className="rc-button rc-button-primary" disabled={saving || Boolean(busyId)}>{editing ? t("Save changes") : t("Create webhook")}</button>
          {editing && <button type="button" className="rc-button" disabled={saving} onClick={() => edit()}>{t("Cancel")}</button>}
        </p>
      </form>
    </PostBox>

    <PostBox title={t("Configured webhooks")}>
      {confirmDeleteId && <Notice tone="warning"><p>{t("Deleting a webhook also permanently removes its delivery history.")}</p></Notice>}
      {hooks.length === 0 ? <p>{t("No outbound webhooks configured yet.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Name")}</th><th>{t("Target URL")}</th><th>{t("Events")}</th>
              <th>{t("Status")}</th><th>{t("Actions")}</th>
            </tr></thead>
            <tbody>{hooks.map(h => {
              const rowBusy = saving || Boolean(busyId);
              return <tr key={h.webhook_id}>
                <td><strong>{h.name}</strong>{h.has_secret ? " (HMAC)" : ""}</td>
                <td><code className="ps-url-code">{h.target_url}</code></td>
                <td>{h.events.map(ev => <code key={ev} style={{marginRight: "4px"}}>{ev}</code>)}</td>
                <td>{h.enabled ? t("Active") : t("Disabled")}</td>
                <td>
                  <div style={{display: "flex", gap: "6px", flexWrap: "wrap"}}>
                    <button type="button" className="rc-button" disabled={rowBusy} aria-label={`${t("Edit")}: ${h.name}`} onClick={() => edit(h)}>{t("Edit")}</button>
                    <button type="button" className="rc-button" disabled={rowBusy || !h.enabled} aria-label={`${t("Send test")}: ${h.name}`} onClick={() => void sendTest(h)}>{t("Send test")}</button>
                    <button type="button" className="rc-button" disabled={rowBusy} aria-label={`${t("Deliveries")}: ${h.name}`} onClick={() => logId === h.webhook_id ? void load() : setLogId(h.webhook_id)}>{t("Deliveries")}</button>
                    <button type="button" className="rc-button" disabled={rowBusy} aria-label={`${h.enabled ? t("Disable") : t("Enable")}: ${h.name}`} onClick={() => void toggleEnabled(h)}>{h.enabled ? t("Disable") : t("Enable")}</button>
                    {confirmDeleteId === h.webhook_id ? <>
                      <button type="button" className="rc-button" disabled={rowBusy} aria-label={`${t("Confirm delete")}: ${h.name}`} onClick={() => void remove(h)}>{t("Confirm delete")}</button>
                      <button type="button" className="rc-button" disabled={rowBusy} onClick={() => setConfirmDeleteId("")}>{t("Cancel")}</button>
                    </> : <button type="button" className="rc-button" disabled={rowBusy} aria-label={`${t("Delete")}: ${h.name}`} onClick={() => setConfirmDeleteId(h.webhook_id)}>{t("Delete")}</button>}
                  </div>
                  {!h.enabled && <p className="ps-settings-note">{t("Enable the webhook before sending a test.")}</p>}
                </td>
              </tr>;
            })}</tbody>
          </table>
        </div>}
    </PostBox>

    {deliveries && deliveries.hook.webhook_id === logId && <PostBox title={`${t("Recent deliveries")}: ${deliveries.hook.name}`}>
      {deliveries.items.length === 0 ? <p>{t("No delivery attempts recorded yet.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Time")}</th><th>{t("Event")}</th><th>{t("Delivery reference")}</th><th>{t("Status")}</th>
              <th>{t("Duration")}</th><th>{t("Outcome")}</th><th>{t("Error")}</th>
            </tr></thead>
            <tbody>{deliveries.items.map(d => <tr key={d.delivery_id}>
              <td><time dateTime={d.created_at}>{formatDeskDateTime(d.created_at, locale)}</time></td>
              <td><code>{d.event_name}</code></td>
              <td><code style={{userSelect: "all"}}>{d.job_id || "\u2014"}</code></td>
              <td>{d.status_code || "—"}</td>
              <td>{d.duration_ms} ms</td>
              <td>{d.outcome}</td>
              <td>{d.error_detail || "—"}</td>
            </tr>)}</tbody>
          </table>
        </div>}
      <p style={{marginTop: "10px"}}><button type="button" className="rc-button" onClick={() => setLogId("")}>{t("Close")}</button></p>
    </PostBox>}
  </main>;
}
