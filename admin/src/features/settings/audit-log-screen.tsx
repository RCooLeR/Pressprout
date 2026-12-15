import {useCallback, useEffect, useRef, useState} from "react";
import {Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {defineMessages} from "../../desk-language-packs";
import {workspaceMessages} from "../../workspace-messages";

const auditMessages = defineMessages("audit#screen", [
  "Recent entries",
  "Immutable record of publication and editorial actions on this site.",
  "Refresh",
  "Export CSV",
  "Filter by action",
  "All actions",
  "Published",
  "Unpublished",
  "Trashed",
  "Restored",
  "Article password set",
  "Article password removed",
  "SEO focus updated",
  "Load more",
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
  const tw = useMessages(workspaceMessages);
  const {locale} = useDeskLanguage();
  const [action, setAction] = useState("all");
  const [items, setItems] = useState<AuditEntry[]>([]);
  const [error, setError] = useState("");
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(false);
  const reqSeq = useRef(0);

  const load = useCallback(async (before = "") => {
    const seq = ++reqSeq.current;
    setError("");
    setPending(true);
    if (!before) { setItems([]); setNext(""); }
    try {
      const cursor = before ? "&before=" + encodeURIComponent(before) : "";
      const res = await api<{items: AuditEntry[]; next?: string}>(`/audit?action=${encodeURIComponent(action)}&limit=200${cursor}`);
      if (seq === reqSeq.current) {
        setItems(previous => before ? [...previous, ...res.items] : res.items);
        setNext(res.next ?? "");
      }
    } catch (e) {
      if (seq === reqSeq.current) {
        setError(errorText(e));
      }
    } finally {
      if (seq === reqSeq.current) setPending(false);
    }
  }, [action]);

  useEffect(() => { void load(); }, [load]);

  const actionOptions = [
    {value: "all", label: t("All actions")},
    {value: "content.published", label: `${t("Published")} (content.published)`},
    {value: "content.unpublished", label: `${t("Unpublished")} (content.unpublished)`},
    {value: "content.trashed", label: `${t("Trashed")} (content.trashed)`},
    {value: "content.restored", label: `${t("Restored")} (content.restored)`},
    {value: "content.article_password_set", label: `${t("Article password set")} (content.article_password_set)`},
    {value: "content.article_password_removed", label: `${t("Article password removed")} (content.article_password_removed)`},
    {value: "article.seo_focus.updated", label: `${t("SEO focus updated")} (article.seo_focus.updated)`},
  ];

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader
      title={tw("Audit log")}
      actions={<div style={{display: "flex", gap: "8px", flexWrap: "wrap"}}>
        <button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>
        <a className="rc-button" href={`/api/v1/audit.csv?action=${encodeURIComponent(action)}`} download>{t("Export CSV")}</a>
      </div>}
    >
      <p>{t("Immutable record of publication and editorial actions on this site.")}</p>
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <div className="ps-field-inline" style={{marginBottom: "12px"}}>
      <label htmlFor="ps-audit-action">{t("Filter by action")}</label>
      <select id="ps-audit-action" value={action} onChange={e => setAction(e.target.value)}>
        {actionOptions.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
      </select>
    </div>

    <PostBox title={t("Recent entries")}>
      {items.length === 0 ? !pending && !error && <p>{t("No audit entries recorded yet.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Time")}</th><th>{t("Action")}</th><th>{t("Actor")}</th>
              <th>{t("Content ID")}</th><th>{t("Revision")}</th><th>{t("Generation")}</th>
            </tr></thead>
            <tbody>{items.map(e => <tr key={e.audit_id}>
              <td><time dateTime={e.created_at}>{formatDeskDateTime(e.created_at, locale)}</time></td>
              <td><code>{e.action}</code></td>
              <td>{e.actor_username || <code>{e.actor_id.slice(0, 8)}</code>}</td>
              <td><code>{e.content_id}</code></td>
              <td>{e.revision}</td>
              <td>{e.publication_generation}</td>
            </tr>)}</tbody>
          </table>
        </div>}
      {next && <button type="button" className="rc-button" disabled={pending} onClick={() => void load(next)}>{t("Load more")}</button>}
    </PostBox>
  </main>;
}
