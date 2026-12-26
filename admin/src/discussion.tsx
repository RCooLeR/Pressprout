import {useEffect, useState} from "react";
import {PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText} from "./api";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {formatDeskDateTime} from "./desk-time";

export const discussionMessages = defineMessages("discussion#screen", [
  "Discussion",
  "Pending comments",
  "Visitor comments",
  "Closed",
  "Open",
  "Save discussion policy",
  "Loading discussion policy…",
  "Retry discussion policy",
  "Discussion status filter",
  "All statuses",
  "Loading discussion…",
  "Retry discussion",
  "No discussion on this page.",
  "Previous discussion page",
  "Next discussion page",
  "Unknown author",
  "Reply to",
  "Thread root",
  "Update discussion status",
  "Pending",
  "Approved",
  "Spam",
  "Trash",
  "Post trashed in WordPress",
  "Comment",
  "Pingback",
  "Trackback",
  "Moderation status for {author}",
  "Discussion policy saved.",
  "Discussion policy changed. Check the current setting and save again.",
  "Discussion status updated.",
  "Open discussion for {title}",
  "This comment changed while you were reviewing it. Check the current status before trying again.",
]);

type DiscussionNotice = {article?: DiscussionComment; text: keyof typeof discussionMessages; error?: boolean; source?: false} |
  {text: string; error: true; source: true};


const statusLabels = {
  pending: "Pending", approved: "Approved", spam: "Spam", trash: "Trash", post_trashed: "Post trashed in WordPress",
} as const;
const kindLabels = {comment: "Comment", pingback: "Pingback", trackback: "Trackback"} as const;
type Status = keyof typeof statusLabels;
type ModerationStatus = Exclude<Status, "post_trashed">;
const moderationStatuses = ["pending", "approved", "spam", "trash"] as const;

interface DiscussionComment {
  content_id?: string; title?: string;
  id: string; parent_id?: string; parent_author_name?: string; status: Status; kind: keyof typeof kindLabels;
  author_name: string; body: string; created_at: string; version: number;
}

interface DiscussionPage {items: DiscussionComment[]; next?: string;}
interface DiscussionPolicy {comments_open: boolean; version: number;}

// The Discussion box is itself collapsible, so its settings and comments sit in it directly.
export function Discussion({articleID}: {articleID: string}) {
  return <div key={articleID}>
    <DiscussionPolicyEditor articleID={articleID} />
    <DiscussionModeration articleID={articleID} />
  </div>;
}

function DiscussionPolicyEditor({articleID}: {articleID: string}) {
  const t = useMessages(discussionMessages);
  const [policy, setPolicy] = useState<DiscussionPolicy>();
  const [open, setOpen] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [loadError, setLoadError] = useState("");
  const [notice, setNotice] = useState<DiscussionNotice>();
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
        setNotice({text: errorText(error), error: true, source: true});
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
      <label>{t("Visitor comments")}<select aria-label={t("Visitor comments")} value={open ? "open" : "closed"} disabled={saving}
        onChange={event => setOpen(event.target.value === "open")}>
        <option value="closed">{t("Closed")}</option>
        <option value="open">{t("Open")}</option>
      </select></label>
      <button type="submit" disabled={saving}>{t("Save discussion policy")}</button>
    </form>}
    {notice && <p className="ps-notice" role={notice.error ? "alert" : "status"}>
      {notice.source ? <span lang="en">{notice.text}</span> : t(notice.text)}</p>}
    {!policy && !loadError && <p className="ps-muted" role="status">{t("Loading discussion policy…")}</p>}
    {loadError && <div role="alert"><p>{loadError}</p><button type="button" onClick={reload}>{t("Retry discussion policy")}</button></div>}
  </>;
}

export function PendingDiscussion({query}: {query: URLSearchParams}) {
  const articleID = query.get("article") ?? "";
  const status = query.get("status") ?? "";
  const t = useMessages(discussionMessages);
  const {locale} = useDeskLanguage();
  if (/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(articleID)) {
    return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
      <ScreenHeader title={t("Discussion")} actions={<a className="rc-button" href="/admin/pending-comments">{t("Pending comments")}</a>}>
        <p className="ps-settings-note"><code>{articleID}</code></p>
      </ScreenHeader>
      <PostBox title={t("Visitor comments")}>
        <DiscussionModeration key={articleID + status} articleID={articleID}
          initialStatus={Object.hasOwn(statusLabels, status) ? status as Status : ""}/>
      </PostBox>
    </main>;
  }
  return <main id="main" className="ps-main ps-settings-screen" lang={locale}>
    <ScreenHeader title={t("Pending comments")} />
    <PostBox title={t("Visitor comments")}>
      <DiscussionModeration />
    </PostBox>
  </main>;
}

function DiscussionModeration({articleID, initialStatus = ""}: {articleID?: string; initialStatus?: Status | ""}) {
  const t = useMessages(discussionMessages);
  const [status, setStatus] = useState<Status | "">(articleID ? initialStatus : "pending");
  const [cursors, setCursors] = useState<string[]>([]);
  const [attempt, setAttempt] = useState(0);
  const [page, setPage] = useState<DiscussionPage>();
  const [loadError, setLoadError] = useState("");
  const [notice, setNotice] = useState<DiscussionNotice>();
  const [saving, setSaving] = useState(false);
  const base = articleID ? `/content/${articleID}/discussion` : "/discussion/pending";
  const after = cursors.at(-1);
  const next = page?.next;
  const loading = !page && !loadError;

  useEffect(() => {
    const request = new AbortController();
    const query = new URLSearchParams();
    if (articleID && status) query.set("status", status);
    if (after) query.set("after", after);
    const path = query.size ? `${base}?${query}` : base;
    api<DiscussionPage>(path, "GET", undefined, undefined, request.signal).then(result => {
      if (!request.signal.aborted) setPage(result);
    }, error => {
      if (!request.signal.aborted) setLoadError(errorText(error));
    });
    return () => request.abort();
  }, [attempt, status, after, base, articleID]);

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
      const updated = await api<DiscussionComment>(`/content/${articleID ?? item.content_id}/discussion/${item.id}`, "PUT", {status: next}, item.version);
      setPage(current => current && {...current, items: current.items.flatMap(comment => {
        if (comment.id !== updated.id) return [comment];
        if (status && status !== updated.status) return [];
        return [{...updated, parent_author_name: updated.parent_author_name ?? comment.parent_author_name}];
      })});
      setNotice({text: "Discussion status updated.", article: {...item, status:updated.status}});
    } catch (error) {
      if (error instanceof APIError && (error.status === 412 || error.status === 409)) {
        setNotice({text: "This comment changed while you were reviewing it. Check the current status before trying again.", error: true, article:item});
        refresh();
      } else {
        setNotice({text: errorText(error), error: true, source: true});
      }
    } finally {
      setSaving(false);
    }
  };

  return <>
    {articleID && <label className="ps-discussion-filter">{t("Discussion status filter")}<select aria-label={t("Discussion status filter")} value={status} disabled={saving} onChange={event => {
      clearPage();
      setStatus(event.target.value as Status | "");
      setCursors([]);
      setNotice(undefined);
    }}>
      <option value="">{t("All statuses")}</option>
      {Object.entries(statusLabels).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
    </select></label>}
    {notice && <p className="ps-notice" role={notice.error ? "alert" : "status"}>
      {notice.source ? <span lang="en">{notice.text}</span> : t(notice.text)}
      {!articleID && !notice.source && notice.article?.content_id && <>{" "}
        <a href={`/admin/pending-comments?article=${notice.article.content_id}${notice.error ? "" : "&status=" + notice.article.status}`}>
          {t("Open discussion for {title}", {title:notice.article.title || notice.article.content_id})}
        </a></>}
    </p>}
    {loading && <p className="ps-muted" role="status">{t("Loading discussion…")}</p>}
    {loadError && <div role="alert"><p>{loadError}</p><button type="button" onClick={refresh}>{t("Retry discussion")}</button></div>}
    {page && page.items.length === 0 && <p className="ps-muted">{t("No discussion on this page.")}</p>}
    {page && page.items.length > 0 && <ul className="ps-discussion">
      {page.items.map(item => <DiscussionEntry key={`${item.id}:${item.version}`} item={item} saving={saving} moderate={moderate} />)}
    </ul>}
    <div className="ps-actions">
      {after && <button type="button" disabled={saving || loading} onClick={() => {
        clearPage();
        setCursors(previous => previous.slice(0, -1));
      }}>{t("Previous discussion page")}</button>}
      {next && <button type="button" disabled={saving} onClick={() => {
        clearPage();
        setCursors(previous => [...previous, next]);
      }}>{t("Next discussion page")}</button>}
    </div>
  </>;
}

function DiscussionEntry({item, saving, moderate}: {
  item: DiscussionComment; saving: boolean;
  moderate: (item: DiscussionComment, status: ModerationStatus) => Promise<void>;
}) {
  const t = useMessages(discussionMessages);
  const [next, setNext] = useState(item.status);
  const {locale} = useDeskLanguage();
  const author = item.author_name || t("Unknown author");
  const statusLabel = t("Moderation status for {author}", {author});
  return <li className="ps-panel">
    {item.content_id && <p dir="auto">{item.title || item.content_id}</p>}
    <p><strong dir="auto">{author}</strong> · {t(kindLabels[item.kind])} · {t(statusLabels[item.status])} ·{" "}
      <time dateTime={item.created_at}>{formatDeskDateTime(item.created_at, locale)}</time></p>
    <p className="ps-muted">{item.parent_id ? <>{t("Reply to")} {item.parent_author_name ? `${item.parent_author_name} · ` : ""}<code>{item.parent_id}</code></> : t("Thread root")}</p>
    <p className="ps-discussion-body" dir="auto">{item.body}</p>
    <form onSubmit={event => {
      event.preventDefault();
      if (next !== "post_trashed" && next !== item.status && !saving) void moderate(item, next);
    }}>
      <label>{statusLabel}<select aria-label={statusLabel} value={next} disabled={saving}
        onChange={event => setNext(event.target.value as Status)}>
        {item.status === "post_trashed" && <option value="post_trashed" disabled>{t(statusLabels.post_trashed)}</option>}
        {moderationStatuses.map(value => <option key={value} value={value}>{t(statusLabels[value])}</option>)}
      </select></label>
      <button type="submit" disabled={saving || next === item.status}>{t("Update discussion status")}</button>
    </form>
  </li>;
}
