import {useEffect, useState} from "react";
import {api, APIError, errorText} from "./api";

const statusLabels = {
  pending: "Pending", approved: "Approved", spam: "Spam", trash: "Trash", post_trashed: "Post trashed in WordPress",
} as const;
const kindLabels = {comment: "Comment", pingback: "Pingback", trackback: "Trackback"} as const;
type Status = keyof typeof statusLabels;
type ModerationStatus = Exclude<Status, "post_trashed">;
const moderationStatuses = ["pending", "approved", "spam", "trash"] as const;

interface DiscussionComment {
  id: string; parent_id?: string; parent_author_name?: string; status: Status; kind: keyof typeof kindLabels;
  author_name: string; body: string; created_at: string; version: number;
}

interface DiscussionPage {items: DiscussionComment[]; next?: string;}
interface DiscussionPolicy {comments_open: boolean; version: number;}

export function Discussion({articleID}: {articleID: string}) {
  const [expanded, setExpanded] = useState(false);
  return <details onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>Discussion</summary>
    {expanded && <div key={articleID}>
      <DiscussionPolicyEditor articleID={articleID} />
      <DiscussionModeration articleID={articleID} />
    </div>}
  </details>;
}

function DiscussionPolicyEditor({articleID}: {articleID: string}) {
  const [policy, setPolicy] = useState<DiscussionPolicy>();
  const [open, setOpen] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [loadError, setLoadError] = useState("");
  const [notice, setNotice] = useState<{text: string; error?: boolean}>();
  const [saving, setSaving] = useState(false);
  const path = `/content/${articleID}/discussion/policy`;

  useEffect(() => {
    const request = new AbortController();
    api<DiscussionPolicy>(path, "GET", undefined, undefined, request.signal).then(result => {
      if (request.signal.aborted) return;
      setPolicy(result);
      setOpen(result.comments_open);
    }, error => {
      if (!request.signal.aborted) setLoadError(errorText(error));
    });
    return () => request.abort();
  }, [attempt, path]);

  const reload = () => {
    setPolicy(undefined);
    setLoadError("");
    setAttempt(previous => previous + 1);
  };
  const save = async () => {
    if (!policy || saving) return;
    setSaving(true);
    setNotice(undefined);
    try {
      const updated = await api<DiscussionPolicy>(path, "PUT", {comments_open: open}, policy.version);
      setPolicy(updated);
      setOpen(updated.comments_open);
      setNotice({text: "Discussion policy saved."});
    } catch (error) {
      if (error instanceof APIError && (error.status === 412 || error.status === 409)) {
        setNotice({text: "Discussion policy changed. Check the current setting and save again.", error: true});
        reload();
      } else {
        setNotice({text: errorText(error), error: true});
      }
    } finally {
      setSaving(false);
    }
  };

  return <>
    {policy && <form className="ps-discussion-policy" onSubmit={event => {
      event.preventDefault();
      void save();
    }}>
      <label>Visitor comments<select aria-label="Visitor comments" value={open ? "open" : "closed"} disabled={saving}
        onChange={event => setOpen(event.target.value === "open")}>
        <option value="closed">Closed</option>
        <option value="open">Open</option>
      </select></label>
      <button type="submit" disabled={saving}>Save discussion policy</button>
    </form>}
    {notice && <p className="ps-notice" role={notice.error ? "alert" : "status"}>{notice.text}</p>}
    {!policy && !loadError && <p className="ps-muted" role="status">Loading discussion policy…</p>}
    {loadError && <div role="alert"><p>{loadError}</p><button type="button" onClick={reload}>Retry discussion policy</button></div>}
  </>;
}

function DiscussionModeration({articleID}: {articleID: string}) {
  const [status, setStatus] = useState<Status | "">("");
  const [cursors, setCursors] = useState<string[]>([]);
  const [attempt, setAttempt] = useState(0);
  const [page, setPage] = useState<DiscussionPage>();
  const [loadError, setLoadError] = useState("");
  const [notice, setNotice] = useState<{text: string; error?: boolean}>();
  const [saving, setSaving] = useState(false);
  const base = `/content/${articleID}/discussion`;
  const after = cursors.at(-1);
  const next = page?.next;
  const loading = !page && !loadError;

  useEffect(() => {
    const request = new AbortController();
    const query = new URLSearchParams();
    if (status) query.set("status", status);
    if (after) query.set("after", after);
    const path = query.size ? `${base}?${query}` : base;
    api<DiscussionPage>(path, "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) setPage(result);
    }, error => {
      if (!request.signal.aborted) setLoadError(errorText(error));
    });
    return () => request.abort();
  }, [attempt, status, after, base]);

  const clearPage = () => {
    setPage(undefined);
    setLoadError("");
  };
  const refresh = () => {
    clearPage();
    setAttempt(previous => previous + 1);
  };
  const moderate = async (item: DiscussionComment, next: ModerationStatus) => {
    setSaving(true);
    setNotice(undefined);
    try {
      const updated = await api<DiscussionComment>(`${base}/${item.id}`, "PUT", {status: next}, item.version);
      setPage(current => current && {...current, items: current.items.flatMap(comment => {
        if (comment.id !== updated.id) return [comment];
        if (status && status !== updated.status) return [];
        return [{...updated, parent_author_name: updated.parent_author_name ?? comment.parent_author_name}];
      })});
      setNotice({text: "Discussion status updated."});
    } catch (error) {
      if (error instanceof APIError && (error.status === 412 || error.status === 409)) {
        setNotice({text: "This comment changed while you were reviewing it. Check the current status before trying again.", error: true});
        refresh();
      } else {
        setNotice({text: errorText(error), error: true});
      }
    } finally {
      setSaving(false);
    }
  };

  return <>
    <label className="ps-discussion-filter">Discussion status filter<select aria-label="Discussion status filter" value={status} disabled={saving} onChange={event => {
      clearPage();
      setStatus(event.target.value as Status | "");
      setCursors([]);
      setNotice(undefined);
    }}>
      <option value="">All statuses</option>
      {Object.entries(statusLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
    </select></label>
    {notice && <p className="ps-notice" role={notice.error ? "alert" : "status"}>{notice.text}</p>}
    {loading && <p className="ps-muted" role="status">Loading discussion…</p>}
    {loadError && <div role="alert"><p>{loadError}</p><button type="button" onClick={refresh}>Retry discussion</button></div>}
    {page && page.items.length === 0 && <p className="ps-muted">No discussion on this page.</p>}
    {page && page.items.length > 0 && <ul className="ps-discussion">
      {page.items.map(item => <DiscussionEntry key={`${item.id}:${item.version}`} item={item} saving={saving} moderate={moderate} />)}
    </ul>}
    <div className="ps-actions">
      {after && <button type="button" disabled={saving || loading} onClick={() => {
        clearPage();
        setCursors(previous => previous.slice(0, -1));
      }}>Previous discussion page</button>}
      {next && <button type="button" disabled={saving} onClick={() => {
        clearPage();
        setCursors(previous => [...previous, next]);
      }}>Next discussion page</button>}
    </div>
  </>;
}

function DiscussionEntry({item, saving, moderate}: {
  item: DiscussionComment; saving: boolean;
  moderate: (item: DiscussionComment, status: ModerationStatus) => Promise<void>;
}) {
  const [next, setNext] = useState(item.status);
  const author = item.author_name || "Unknown author";
  const statusLabel = `Moderation status for ${author}`;
  return <li className="ps-panel">
    <p><strong>{author}</strong> · {kindLabels[item.kind]} · {statusLabels[item.status]} ·{" "}
      <time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString()}</time></p>
    <p className="ps-muted">{item.parent_id ? <>Reply to {item.parent_author_name ? `${item.parent_author_name} · ` : ""}<code>{item.parent_id}</code></> : "Thread root"}</p>
    <p className="ps-discussion-body">{item.body}</p>
    <form onSubmit={event => {
      event.preventDefault();
      if (next !== "post_trashed" && next !== item.status && !saving) void moderate(item, next);
    }}>
      <label>{statusLabel}<select aria-label={statusLabel} value={next} disabled={saving}
        onChange={event => setNext(event.target.value as Status)}>
        {item.status === "post_trashed" && <option value="post_trashed" disabled>{statusLabels.post_trashed}</option>}
        {moderationStatuses.map(value => <option key={value} value={value}>{statusLabels[value]}</option>)}
      </select></label>
      <button type="submit" disabled={saving || next === item.status}>Update discussion status</button>
    </form>
  </li>;
}
