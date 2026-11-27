import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText, writeJSON} from "./api";
import type {Article, Session} from "./api";
import {useRevision} from "./history";
import {newID} from "./blocks";

type ReviewState = "pending" | "approved" | "changes_requested";
interface Review {
  id: string; content_id: string; revision: number; current_revision: number; locale: string; title: string;
  state: ReviewState; version: number; requester_id: string; reviewer_id?: string;
  requester_username?: string; reviewer_username?: string; request_note?: string; decision_note?: string;
  requested_at: string; decided_at?: string; can_decide: boolean; can_comment: boolean;
}
interface Reviewer {id: string; username: string;}
interface ReviewComment {id: string; author_id: string; author_username: string; body: string; created_at: string;}
interface Page<T> {items: T[]; next?: string;}
const labels: Record<ReviewState, string> = {pending: "Pending review", approved: "Approved", changes_requested: "Changes requested"};
const noteTooLong = (note: string) => new TextEncoder().encode(note.trim()).byteLength > 4000;

// Cursors and outstanding requests belong to one query. A slow response for
// an earlier filter or article must not repopulate the currently visible queue.
function useReviewPages<T>(path: string) {
  const [items, setItems] = useState<T[]>([]);
  const [next, setNext] = useState("");
  const [busy, setBusy] = useState(true);
  const [problem, setProblem] = useState("");
  const current = useRef<AbortController | null>(null);
  const load = useCallback(async (cursor = "") => {
    current.current?.abort();
    const request = new AbortController();
    current.current = request;
    setBusy(true); setProblem("");
    if (!cursor) { setItems([]); setNext(""); }
    try {
      const separator = path.includes("?") ? "&" : "?";
      const url = cursor ? path + separator + new URLSearchParams({after: cursor}) : path;
      const page = await api<Page<T>>(url, "GET", undefined, undefined, request.signal);
      if (!request.signal.aborted) {
        setItems(previous => cursor ? [...previous, ...page.items] : page.items);
        setNext(page.next || "");
      }
    } catch (error) {
      if (!request.signal.aborted) setProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }, [path]);
  useEffect(() => {
    void load();
    return () => current.current?.abort();
  }, [load]);
  return {items, next, busy, problem, load};
}

function ReviewSummary({review}: {review: Review}) {
  return <div className="ps-review-summary">
    <p className="ps-review-status"><strong>{review.state === "pending" && String(review.current_revision) !== String(review.revision)
      ? "Superseded review" : labels[review.state]}</strong> · {review.locale} · Revision {String(review.revision)}
      {String(review.current_revision) !== String(review.revision) && <> · Current draft {String(review.current_revision)}</>}</p>
    <p className="ps-muted">{review.requester_username && <>Requested by {review.requester_username} · </>}
      {review.reviewer_username ? `Assigned to ${review.reviewer_username}` : review.reviewer_id ? "Assigned reviewer" : "Unassigned"} ·{" "}
      <time dateTime={review.requested_at}>{new Date(review.requested_at).toLocaleString()}</time></p>
    {review.request_note && <p className="ps-review-note" lang={review.locale}>{review.request_note}</p>}
    {review.decision_note && <p className="ps-review-note" lang={review.locale}>{review.decision_note}</p>}
    {review.decided_at && <p className="ps-muted">Decision recorded <time dateTime={review.decided_at}>{new Date(review.decided_at).toLocaleString()}</time></p>}
  </div>;
}

// A queue entry can outlive the current draft. Fetch the immutable snapshot
// only when opened and pin the theme preview to the same revision number.
function ReviewSnapshot({review}: {review: Review}) {
  const [open, setOpen] = useState(false);
  const base = `/content/${review.content_id}`;
  const {detail, loading, error, retry} = useRevision(base + "/revisions", open ? review.revision : undefined);
  const [link, setLink] = useState("");
  const [creating, setCreating] = useState(false);
  const [problem, setProblem] = useState("");
  const preview = async () => {
    setCreating(true); setProblem("");
    try {
      const result = await api<{url: string}>(base + "/previews", "POST", {revision: review.revision});
      const url = new URL(result.url);
      if (url.protocol !== "https:" && url.protocol !== "http:") throw new Error("The preview server returned an invalid URL.");
      setLink(url.href);
    } catch (err) {setProblem(errorText(err));}
    finally {setCreating(false);}
  };
  return <details className="ps-review-snapshot" onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>Inspect revision {String(review.revision)}</summary>
    {loading && <p role="status">Loading saved revision…</p>}
    {error && <p role="alert">{error} <button type="button" onClick={retry}>Retry revision</button></p>}
    {detail && <div>
      <div className="ps-review-snapshot-heading">
        <div><h3 lang={review.locale}>{detail.title || "Untitled article"}</h3><p lang={review.locale}>{detail.slug}</p></div>
        <div className="ps-review-preview-actions">
          <button type="button" disabled={creating} onClick={() => void preview()}>Create revision preview</button>
          {link && <a href={link} target="_blank" rel="noreferrer">Open revision preview ↗</a>}
        </div>
      </div>
      <details><summary>Saved blocks and fields</summary>
        <pre className="ps-code">{writeJSON({body: detail.body, values: detail.values}, true)}</pre>
      </details>
      {problem && <p role="alert">{problem}</p>}
    </div>}
  </details>;
}

export function EditorialQueue({open}: {open: (id: string) => void}) {
  const [pending, setPending] = useState(true);
  const [mine, setMine] = useState(false);
  const query = new URLSearchParams();
  query.set("pending", String(pending));
  if (mine) query.set("assigned_to_me", "true");
  const list = useReviewPages<Review>("/reviews?" + query.toString());
  return <main className="ps-main" id="main">
    <h1>Editorial reviews</h1>
    <div className="ps-actions ps-list-controls">
      <label><input type="checkbox" checked={pending} onChange={e => setPending(e.target.checked)} /> Pending only</label>
      <label><input type="checkbox" checked={mine} onChange={e => setMine(e.target.checked)} /> Assigned to me</label>
      <button type="button" disabled={list.busy} onClick={() => void list.load()}>Refresh reviews</button>
    </div>
    {list.problem && <p role="alert" className="ps-notice">{list.problem}</p>}
    <ul className="ps-record-list">{list.items.map(review => <li key={review.id}>
      <button type="button" onClick={() => open(review.content_id)}>{review.title || "Untitled article"}</button>
      <ReviewSummary review={review} />
      <ReviewSnapshot review={review} />
    </li>)}</ul>
    {list.busy ? <p role="status">Loading reviews…</p> : !list.problem && !list.items.length && <p>No reviews match these filters.</p>}
    {list.next && <button type="button" disabled={list.busy} onClick={() => void list.load(list.next)}>Load more reviews</button>}
  </main>;
}

function RequestReview({article, submitted, onStale}: {article: Article; submitted: () => void; onStale: () => Promise<void>}) {
  const reviewers = useReviewPages<Reviewer>(`/content/${article.content_id}/reviewers`);
  const [assignee, setAssignee] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const submit = async (event: FormEvent) => {
    event.preventDefault(); setBusy(true); setProblem("");
    try {
      await api(`/content/${article.content_id}/reviews`, "POST", {
        revision: article.draft_revision, reviewer_id: assignee || undefined, note: note.trim() || undefined,
      }, article.version);
      submitted();
    } catch (error) {
      setProblem(errorText(error));
      if (error instanceof APIError && error.status === 412) await onStale().catch(e => setProblem(errorText(e)));
    } finally { setBusy(false); }
  };
  return <form className="ps-review-request" onSubmit={e => void submit(e)}>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    <div className="ps-review-request-fields"><label>Reviewer<select aria-label="Reviewer" value={assignee} onChange={e => setAssignee(e.target.value)} disabled={busy}>
      <option value="">Unassigned</option>
      {reviewers.items.map(person => <option value={person.id} key={person.id}>{person.username}</option>)}
    </select></label>
    {reviewers.problem && <p role="alert">{reviewers.problem} <button type="button" onClick={() => void reviewers.load()}>Retry reviewers</button></p>}
    {reviewers.next && <button type="button" disabled={reviewers.busy} onClick={() => void reviewers.load(reviewers.next)}>More reviewers</button>}
    <label>Review note<textarea rows={3} value={note} onChange={e => setNote(e.target.value)} disabled={busy} /></label></div>
    {noteTooLong(note) && <p role="alert">The note exceeds 4,000 UTF-8 bytes.</p>}
    <div className="ps-review-request-actions"><button type="submit" className="ps-primary" disabled={busy || noteTooLong(note)}>Request review</button></div>
  </form>;
}

function ReviewDiscussion({review, canComment}: {review: Review; canComment: boolean}) {
  const path = `/content/${review.content_id}/reviews/${review.revision}/comments`;
  const list = useReviewPages<ReviewComment>(path);
  const [body, setBody] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  // If the POST committed just before the connection closed, retrying the same
  // note must acknowledge that comment rather than adding a second one.
  const pending = useRef<{body: string; id: string} | null>(null);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const value = body.trim();
    if (!value || busy || noteTooLong(value)) return;
    if (pending.current?.body !== value) pending.current = {body: value, id: newID()};
    setBusy(true); setProblem(""); setNotice("");
    try {
      await api<ReviewComment>(path, "POST", {body: value, request_id: pending.current.id});
      pending.current = null; setBody(""); setNotice("Comment added.");
      await list.load();
    } catch (err) {setProblem(errorText(err));}
    finally {setBusy(false);}
  };
  return <div className="ps-review-discussion">
    {list.problem && <p role="alert">{list.problem}</p>}
    <div className="ps-workflow-toolbar"><h4>Comments on revision {String(review.revision)}</h4>
      <button type="button" disabled={list.busy} onClick={() => void list.load()}>Refresh comments</button></div>
    <ul className="ps-review-comments">{list.items.map(comment => <li key={comment.id}>
      <div className="ps-review-comment-meta"><strong>{comment.author_username}</strong>{" · "}
      <time dateTime={comment.created_at}>{new Date(comment.created_at).toLocaleString()}</time></div><p lang={review.locale}>{comment.body}</p>
    </li>)}</ul>
    {list.next && <button type="button" disabled={list.busy} onClick={() => void list.load(list.next)}>More comments</button>}
    {!list.busy && !list.problem && !list.items.length && <p>No comments on this revision.</p>}
    {notice && <p role="status">{notice}</p>}
    {canComment && <form className="ps-review-comment-form" onSubmit={e => void submit(e)}>
      <label>Comment on this revision<textarea rows={3} value={body} disabled={busy} onChange={e => setBody(e.target.value)} /></label>
      {problem && <p role="alert">{problem}</p>}
      {noteTooLong(body) && <p role="alert">The comment exceeds 4,000 UTF-8 bytes.</p>}
      <button type="submit" className="ps-primary" disabled={busy || !body.trim() || noteTooLong(body)}>Add comment</button>
    </form>}
  </div>;
}

function DiscussionPanel({review, canComment}: {review: Review; canComment: boolean}) {
  const [open, setOpen] = useState(false);
  return <details className="ps-review-comments-panel" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>Review comments</summary>
    {open && <ReviewDiscussion review={review} canComment={canComment} />}
  </details>;
}

function ReviewDecision({review, updated}: {review: Review; updated: () => void}) {
  const [note, setNote] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const decide = async (decision: "approved" | "changes_requested") => {
    setBusy(true); setProblem("");
    try {
      await api(`/content/${review.content_id}/reviews/${review.revision}/decision`, "POST", {
        decision, note: note.trim() || undefined,
      }, review.version);
      updated();
    } catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  return <div className="ps-review-decision" role="group" aria-label="Review decision">
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    <label>Decision note<textarea rows={3} value={note} onChange={e => setNote(e.target.value)} disabled={busy} /></label>
    <div className="ps-actions">
      {noteTooLong(note) && <p role="alert">The note exceeds 4,000 UTF-8 bytes.</p>}
      <button type="button" className="ps-primary" disabled={busy || noteTooLong(note)} onClick={() => void decide("approved")}>Approve revision {String(review.revision)}</button>
      <button type="button" disabled={busy || !note.trim() || noteTooLong(note)} onClick={() => void decide("changes_requested")}>Request changes</button>
    </div>
  </div>;
}

export function ArticleReviews(props: {article: Article; session: Session; blocked: boolean; initiallyOpen: boolean; onStale: () => Promise<void>}) {
  const [expanded, setExpanded] = useState(props.initiallyOpen);
  return <details className="ps-article-reviews" open={expanded} onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>Editorial review</summary>
    {expanded && <ReviewHistory key={props.article.content_id + "/" + props.article.draft_revision} {...props} />}
  </details>;
}

function ReviewHistory({article, session, blocked, onStale}: {article: Article; session: Session; blocked: boolean; onStale: () => Promise<void>}) {
  const history = useReviewPages<Review>(`/content/${article.content_id}/reviews`);
  const [notice, setNotice] = useState("");
  const current = history.items.find(review => String(review.revision) === String(article.draft_revision));
  return <div className="ps-review-history">
    {notice && <p role="status">{notice}</p>}
    {history.problem && <p role="alert" className="ps-notice">{history.problem}</p>}
    <div className="ps-workflow-toolbar">
      <p className="ps-workflow-status"><strong>Draft revision {String(article.draft_revision)}</strong>{current && <> · {labels[current.state]}</>}</p>
      <button type="button" disabled={history.busy} onClick={() => void history.load()}>Refresh review history</button>
    </div>
    {history.busy && <p role="status">Loading review history…</p>}
    {!current && !history.busy && !history.problem && session.can_edit &&
      (blocked ? <p>Save your changes before requesting review.</p> : <RequestReview article={article} onStale={onStale}
        submitted={() => {setNotice("Review requested."); void history.load();}} />)}
    {history.items.map(review => <section key={review.id} className="ps-review-record" aria-label={`Review of revision ${review.revision}`}>
      <ReviewSummary review={review} />
      <ReviewSnapshot review={review} />
      <DiscussionPanel review={review} canComment={review.can_comment} />
      {review.state === "pending" && review.can_decide && !blocked && <ReviewDecision review={review}
        updated={() => {setNotice("Review decision saved."); void history.load();}} />}
    </section>)}
    {history.next && <button type="button" disabled={history.busy} onClick={() => void history.load(history.next)}>Earlier reviews</button>}
  </div>;
}
