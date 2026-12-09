import {useCallback, useEffect, useState} from "react";
import {Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";

const auditMessages = defineMessages("audit#screen", [
  "Audit Log",
  "Immutable record of publication and editorial actions on this site.",
  "Refresh",
  "Export CSV",
  "All actions",
  "No audit entries recorded yet.",
  "Time",
  "Action",
  "Actor",
  "Content ID",
  "Revision",
  "Generation",
]);

interface AuditEntry {
  audit_id: string; content_id: string; actor_id: string; actor_username?: string;
  action: string; revision: number; publication_generation: number; created_at: string;
}

export function AuditLogScreen() {
  const t = useMessages(auditMessages);
  const [action, setAction] = useState("all");
  const [items, setItems] = useState<AuditEntry[]>([]);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setError("");
    try {
      const res = await api<{items: AuditEntry[]}>(`/audit?action=${encodeURIComponent(action)}&limit=200`);
      setItems(res.items ?? []);
    } catch (e) {
      setError(errorText(e));
    }
  }, [action]);

  useEffect(() => { void load(); }, [load]);

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader
      title={t("Audit Log")}
      actions={<div style={{display: "flex", gap: "8px"}}>
        <button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>
        <a className="rc-button" href={`/api/v1/audit.csv?action=${encodeURIComponent(action)}`} download>{t("Export CSV")}</a>
      </div>}
    >
      <p>{t("Immutable record of publication and editorial actions on this site.")}</p>
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <div style={{marginBottom: "12px"}}>
      <select value={action} onChange={e => setAction(e.target.value)}>
        <option value="all">{t("All actions")}</option>
        <option value="publish">publish</option>
        <option value="replace">replace</option>
        <option value="withdraw">withdraw</option>
      </select>
    </div>

    <PostBox title={t("Audit Log")}>
      {items.length === 0 ? <p>{t("No audit entries recorded yet.")}</p> :
        <table className="widefat striped">
          <thead><tr>
            <th>{t("Time")}</th><th>{t("Action")}</th><th>{t("Actor")}</th>
            <th>{t("Content ID")}</th><th>{t("Revision")}</th><th>{t("Generation")}</th>
          </tr></thead>
          <tbody>{items.map(e => <tr key={e.audit_id}>
            <td>{new Date(e.created_at).toLocaleString()}</td>
            <td><code>{e.action}</code></td>
            <td>{e.actor_username || <code>{e.actor_id.slice(0, 8)}</code>}</td>
            <td><code>{e.content_id}</code></td>
            <td>{e.revision}</td>
            <td>{e.publication_generation}</td>
          </tr>)}</tbody>
        </table>}
    </PostBox>
  </main>;
}
