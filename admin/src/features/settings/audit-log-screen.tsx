import {useCallback, useEffect, useRef, useState} from "react";
import {Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {formatDeskDateTime} from "../../desk-time";
import {defineMessages} from "../../desk-language-packs";
import {deskHref} from "../../desk/router";
import {workspaceMessages} from "../../workspace-messages";

const auditMessages = defineMessages("audit#screen", [
  "For agent requests and decisions, check the approval inbox. Cleanup can remove decided requests after seven days.",
  "Custom action",
  "Exact action",
  "From site date",
  "Before site date",
  "Recent entries",
  "Permanent deletion replaces earlier entries for that article with a single deletion record.",
  "Refresh",
  "Export CSV",
  "Filter by action",
  "All actions",
  "Published",
  "Unpublished",
  "Trashed",
  "Restored",
  "Permanently deleted",
  "Redirect set",
  "Redirect removed",
  "Host ID",
  "Deleted revisions",
  "Deleted audit entries",
  "Article password set",
  "Article password removed",
  "SEO focus updated",
  "Load more",
  "No audit entries recorded yet.",
  "Time",
  "Action",
  "Actor",
  "Article",
  "Deleted article",
  "Untitled article",
  "Revision",
  "Generation",
]);

interface AuditEntry {
  redirect?: {host_id: string; path: string; old_status: number; new_status: number};
  purged_revisions?: number; purged_audit_entries?: number;
  audit_id: string; content_id: string; content_title?: string; content_locale?: string;
  actor_id: string; actor_username?: string;
  action: string; revision: number; publication_generation: number; created_at: string;
}

export function AuditLogScreen() {
  const t = useMessages(auditMessages);
  const tw = useMessages(workspaceMessages);
  const {locale} = useDeskLanguage();
  const [action, setAction] = useState("all");
  const [custom, setCustom] = useState("");
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const params = new URLSearchParams({action: action === "custom" ? custom.trim() || "all" : action});
  if (start) params.set("start", start);
  if (end) params.set("end", end);
  const filters = params.toString();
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
      const res = await api<{items: AuditEntry[]; next?: string}>(`/audit?${filters}&limit=200${cursor}`);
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
  }, [filters]);

  useEffect(() => { void load(); }, [load]);

  const actionLabels: Record<string, string> = {
    "content.published": t("Published"),
    "content.unpublished": t("Unpublished"),
    "content.trashed": t("Trashed"),
    "content.purged": t("Permanently deleted"),
    "content.redirect_set": t("Redirect set"),
    "content.redirect_removed": t("Redirect removed"),
    "content.restored": t("Restored"),
    "content.article_password_set": t("Article password set"),
    "content.article_password_removed": t("Article password removed"),
    "article.seo_focus.updated": t("SEO focus updated"),
  };

  const actionOptions = [
    {value: "all", label: t("All actions")},
    {value: "content.published", label: t("Published")},
    {value: "content.unpublished", label: t("Unpublished")},
    {value: "content.trashed", label: t("Trashed")},
    {value: "content.purged", label: t("Permanently deleted")},
    {value: "content.redirect_set", label: t("Redirect set")},
    {value: "content.redirect_removed", label: t("Redirect removed")},
    {value: "content.restored", label: t("Restored")},
    {value: "content.article_password_set", label: t("Article password set")},
    {value: "content.article_password_removed", label: t("Article password removed")},
    {value: "article.seo_focus.updated", label: t("SEO focus updated")},
  ];

  return <main id="main" className="ps-main ps-tools-screen">
    <ScreenHeader
      title={tw("Audit log")}
      actions={<div style={{display: "flex", gap: "8px", flexWrap: "wrap"}}>
        <button type="button" className="rc-button" onClick={() => void load()}>{t("Refresh")}</button>
        <a className="rc-button" href={`/api/v1/audit.csv?${filters}`} download>{t("Export CSV")}</a>
      </div>}
    >
      <p>{t("Permanent deletion replaces earlier entries for that article with a single deletion record.")}</p>
      <p>{t("For agent requests and decisions, check the approval inbox. Cleanup can remove decided requests after seven days.")}</p>
      {error && <Notice tone="error"><p>{error}</p></Notice>}
    </ScreenHeader>

    <div className="ps-field-inline" style={{marginBottom: "12px", flexWrap: "wrap"}}>
      <label htmlFor="ps-audit-action">{t("Filter by action")}</label>
      <select id="ps-audit-action" value={action} onChange={e => setAction(e.target.value)}>
        {actionOptions.map(opt => <option key={opt.value} value={opt.value}>{opt.label}</option>)}
        <option value="custom">{t("Custom action")}</option>
      </select>
      {action === "custom" && <label>{t("Exact action")}<input value={custom} onChange={e => setCustom(e.target.value)} /></label>}
      <label>{t("From site date")}<input type="date" value={start} onChange={e => setStart(e.target.value)} /></label>
      <label>{t("Before site date")}<input type="date" value={end} onChange={e => setEnd(e.target.value)} /></label>
    </div>

    <PostBox title={t("Recent entries")}>
      {items.length === 0 ? !pending && !error && <p>{t("No audit entries recorded yet.")}</p> :
        <div className="table-responsive ps-table-scroll">
          <table className="widefat striped">
            <thead><tr>
              <th>{t("Time")}</th><th>{t("Action")}</th><th>{t("Actor")}</th>
              <th>{t("Article")}</th><th>{t("Revision")}</th><th>{t("Generation")}</th>
            </tr></thead>
            <tbody>{items.map(e => <tr key={e.audit_id}>
              <td><time dateTime={e.created_at}>{formatDeskDateTime(e.created_at, locale)}</time></td>
              <td>
                {actionLabels[e.action] ? <span title={e.action}>{actionLabels[e.action]}</span> : <code>{e.action}</code>}
                {e.redirect && <>
                  <div><code style={{overflowWrap: "anywhere"}}>{e.redirect.path}</code> {e.redirect.old_status || "\u2014"} {"\u2192"} {e.redirect.new_status || "\u2192"}</div>
                  <div>{t("Host ID")} <code>{e.redirect.host_id}</code></div>
                </>}
                {e.action === "content.purged" && <>
                  <div>{t("Deleted revisions")} {e.purged_revisions}</div>
                  <div>{t("Deleted audit entries")} {e.purged_audit_entries}</div>
                </>}
              </td>
              <td>{e.actor_username || <code>{e.actor_id.slice(0, 8)}</code>}</td>
              <td>
                {e.action === "content.purged" ? (
                  <span className="ps-muted">{t("Deleted article")} (<code>{e.content_id.slice(0, 8)}</code>)</span>
                ) : e.content_id ? (
                  <>
                    <a href={deskHref(`articles/${e.content_id}`)}>{e.content_title || t("Untitled article")}</a>
                    {e.content_locale && <> <span className="ps-muted">({e.content_locale})</span></>}
                  </>
                ) : "\u2014"}
              </td>
              <td>{e.revision || "\u2014"}</td>
              <td>{e.publication_generation}</td>
            </tr>)}</tbody>
          </table>
        </div>}
      {next && <button type="button" className="rc-button" disabled={pending} onClick={() => void load(next)}>{t("Load more")}</button>}
    </PostBox>
  </main>;
}
