import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useCallback, useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText, writeJSON, can} from "./api";
import type {Article, Session} from "./api";
import {useRevision} from "./history";
import {newID} from "./blocks";
import {formatDeskDateTime} from "./desk-time";

const messages = defineMessages("editorial-review", [
  "The current draft differs from the one shown here. Reload before reviewing.",
  "Reload draft",
  "Decision recorded",
  "Decision recorded by {username}",
  "Once you request review, this revision and every future revision of this article will need independent approval before publication.",
  "No independent publisher is available for this language.",
  "Update reviewer",
  "Reviewer updated.",
  "Loading saved revision…",
  "Retry revision",
  "Create revision preview",
  "Open revision preview ↗",
  "Saved blocks and fields",
  "Editorial reviews",
  "Pending only",
  "Assigned to me",
  "Refresh reviews",
  "Loading reviews…",
  "No reviews match these filters.",
  "Load more reviews",
  "Reviewer",
  "Unassigned",
  "Retry reviewers",
  "More reviewers",
  "Review note",
  "The note exceeds 4,000 UTF-8 bytes.",
  "Request review",
  "Refresh comments",
  "More comments",
  "No comments on this revision.",
  "Comment on this revision",
  "The comment exceeds 4,000 UTF-8 bytes.",
  "Add comment",
  "Review comments",
  "Decision note",
  "Request changes",
  "Editorial review",
  "Refresh review history",
  "Loading review history…",
  "Save your changes before requesting review.",
  "Earlier reviews",
  "Inspect revision",
  "Comments on revision",
  "Approve revision",
  "Draft revision",
  "Requested by",
  "Current draft",
  "Review decision",
  "Untitled article",
  "Assigned reviewer",
  "Superseded review",
  "Pending review",
  "Approved",
  "Changes requested",
  "Revision",
  "Assigned to {username}",
  "Review of revision {revision}",
  "Comment added.",
  "Review requested.",
  "Review decision saved.",
  "The preview server returned an invalid URL.",
]);

type ReviewState = "pending" | "approved" | "changes_requested";
interface Review {
  id: string; content_id: string; revision: number; current_revision: number; locale: string; title: string;
  state: ReviewState; version: number; requester_id: string; reviewer_id?: string;
  requester_username?: string; reviewer_username?: string; request_note?: string; decision_note?: string;
  requested_at: string; decided_at?: string; decided_by_username?: string; can_decide: boolean; can_comment: boolean;
}
interface Reviewer {id: string; username: string;}
interface ReviewComment {id: string; author_id: string; author_username: string; body: string; created_at: string;}
interface Page<T> {items: T[]; next?: string;}
const labels = {pending: "Pending review", approved: "Approved", changes_requested: "Changes requested"} as const;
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
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  return <div className="ps-review-summary">
    <p className="ps-review-status"><strong>{review.state === "pending" && String(review.current_revision) !== String(review.revision)
      ? t("Superseded review") : t(labels[review.state])}</strong> · {review.locale} · {t("Revision")} {String(review.revision)}
      {String(review.current_revision) !== String(review.revision) && <> · {t("Current draft")} {String(review.current_revision)}</>}</p>
    <p className="ps-muted">{review.requester_username && <>{t("Requested by")} {review.requester_username} · </>}
      {review.reviewer_username ? t("Assigned to {username}", {username:review.reviewer_username}) : review.reviewer_id ? t("Assigned reviewer") : t("Unassigned")} ·{" "}
      <time dateTime={review.requested_at}>{formatDeskDateTime(review.requested_at, locale)}</time></p>
    {review.request_note && <p className="ps-review-note" lang={review.locale} dir="auto">{review.request_note}</p>}
    {review.decision_note && <p className="ps-review-note" lang={review.locale} dir="auto">{review.decision_note}</p>}
    {review.decided_at && <p className="ps-muted">{review.decided_by_username ? t("Decision recorded by {username}", {username:review.decided_by_username}) : t("Decision recorded")} <time dateTime={review.decided_at}>{formatDeskDateTime(review.decided_at, locale)}</time></p>}
  </div>;
}

// A queue entry can outlive the current draft. Fetch the immutable snapshot
// only when opened and pin the theme preview to the same revision number.
function ReviewSnapshot({review}: {review: Review}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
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
    <summary>{t("Inspect revision")} {String(review.revision)}</summary>
    {loading && <p role="status">{t("Loading saved revision…")}</p>}
    {error && <p role="alert">{error} <button type="button" onClick={retry}>{t("Retry revision")}</button></p>}
    {detail && <div>
      <div className="ps-review-snapshot-heading">
        <div><h3 lang={detail.title ? review.locale : locale}>{detail.title || t("Untitled article")}</h3><p lang={review.locale}>{detail.slug}</p></div>
        <div className="ps-review-preview-actions">
          <button type="button" disabled={creating} onClick={() => void preview()}>{t("Create revision preview")}</button>
          {link && <a href={link} target="_blank" rel="noreferrer">{t("Open revision preview ↗")}</a>}
        </div>
      </div>
      <details><summary>{t("Saved blocks and fields")}</summary>
        <pre className="ps-code">{writeJSON({body: detail.body, values: detail.values}, true)}</pre>
      </details>
      {problem && <p role="alert">{problem === "The preview server returned an invalid URL." ? t(problem) : <span lang="en">{problem}</span>}</p>}
    </div>}
  </details>;
}

export function EditorialQueue({open}: {open: (id: string) => void}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const [pending, setPending] = useState(true);
  const [mine, setMine] = useState(false);
  const query = new URLSearchParams();
  query.set("pending", String(pending));
  if (mine) query.set("assigned_to_me", "true");
  const list = useReviewPages<Review>("/reviews?" + query.toString());
  return <main className="ps-main" id="main" lang={locale}>
    <h1>{t("Editorial reviews")}</h1>
    <div className="ps-actions ps-list-controls">
      <label><input type="checkbox" checked={pending} onChange={e => setPending(e.target.checked)} /> {t("Pending only")}</label>
      <label><input type="checkbox" checked={mine} onChange={e => setMine(e.target.checked)} /> {t("Assigned to me")}</label>
      <button type="button" disabled={list.busy} onClick={() => void list.load()}>{t("Refresh reviews")}</button>
    </div>
    {list.problem && <p role="alert" className="ps-notice">{list.problem}</p>}
    <ul className="ps-record-list">{list.items.map(review => <li key={review.id}>
      <button type="button" lang={review.title ? review.locale : locale} onClick={() => open(review.content_id)}>{review.title || t("Untitled article")}</button>
      <ReviewSummary review={review} />
      <ReviewSnapshot review={review} />
    </li>)}</ul>
    {list.busy ? <p role="status">{t("Loading reviews…")}</p> : !list.problem && !list.items.length && <p>{t("No reviews match these filters.")}</p>}
    {list.next && <button type="button" disabled={list.busy} onClick={() => void list.load(list.next)}>{t("Load more reviews")}</button>}
  </main>;
}

function RequestReview({article, submitted, onStale, review}: {article: Article; review?: Review; submitted: () => void; onStale: () => Promise<void>}) {
  const t = useMessages(messages);
  const reviewers = useReviewPages<Reviewer>(`/content/${article.content_id}/reviewers`);
  const [assignee, setAssignee] = useState(review?.reviewer_id || "");
  const unavailable = !reviewers.busy && !reviewers.problem && !reviewers.items.length;
  const unchanged = review && assignee === (review.reviewer_id || "");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const submit = async (event: FormEvent) => {
    event.preventDefault(); setBusy(true); setProblem("");
    try {
      if (review) {
        await api(`/content/${article.content_id}/reviews/${review.revision}/assignment`, "POST", {
          reviewer_id: assignee || undefined,
        }, review.version);
      } else await api(`/content/${article.content_id}/reviews`, "POST", {
        revision: article.draft_revision, reviewer_id: assignee || undefined, note: note.trim() || undefined,
      }, article.version);
      submitted();
    } catch (error) {
      setProblem(errorText(error));
      if (error instanceof APIError && error.status === 412) await onStale().catch(e => setProblem(errorText(e)));
    } finally { setBusy(false); }
  };
  return <form className="ps-review-request" onSubmit={e => void submit(e)}>
    {problem && <p role="alert" className="ps-notice">{problem === "The preview server returned an invalid URL." ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {!review && <p>{t("Once you request review, this revision and every future revision of this article will need independent approval before publication.")}</p>}
    {unavailable && <p role="status">{t("No independent publisher is available for this language.")} <button type="button" onClick={() => void reviewers.load()}>{t("Retry reviewers")}</button></p>}
    <div className="ps-review-request-fields"><label>{t("Reviewer")}<select aria-label={t("Reviewer")} value={assignee} onChange={e => setAssignee(e.target.value)} disabled={busy}>
      <option value="">{t("Unassigned")}</option>
      {review?.reviewer_id && !reviewers.items.some(person => person.id === review.reviewer_id) &&
        <option disabled value={review.reviewer_id}>{review.reviewer_username || t("Assigned reviewer")}</option>}
      {reviewers.items.map(person => <option value={person.id} key={person.id}>{person.username}</option>)}
    </select></label>
    {reviewers.problem && <p role="alert">{reviewers.problem} <button type="button" onClick={() => void reviewers.load()}>{t("Retry reviewers")}</button></p>}
    {reviewers.next && <button type="button" disabled={reviewers.busy} onClick={() => void reviewers.load(reviewers.next)}>{t("More reviewers")}</button>}
    {!review && <label>{t("Review note")}<textarea rows={3} value={note} onChange={e => setNote(e.target.value)} disabled={busy} /></label>}</div>
    {noteTooLong(note) && <p role="alert">{t("The note exceeds 4,000 UTF-8 bytes.")}</p>}
    <div className="ps-review-request-actions"><button type="submit" className="ps-primary" disabled={busy || !reviewers.items.length || unchanged || noteTooLong(note)}>{review ? t("Update reviewer") : t("Request review")}</button></div>
  </form>;
}

interface CommentDraft {body: string; id: string;}
interface DiscussionProps {
  review: Review;
  draft?: CommentDraft;
  change: (body: string) => void;
  sent: (draft: CommentDraft) => void;
}

function ReviewDiscussion({review, draft, change, sent}: DiscussionProps) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const path = `/content/${review.content_id}/reviews/${review.revision}/comments`;
  const list = useReviewPages<ReviewComment>(path);
  const body = draft?.body || "";
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const value = body.trim();
    if (!draft || !value || busy || noteTooLong(value)) return;
    setBusy(true); setProblem(""); setNotice("");
    try {
      await api<ReviewComment>(path, "POST", {body: value, request_id: draft.id});
      sent(draft);
      setNotice("Comment added.");
      await list.load();
    } catch (err) {setProblem(errorText(err));}
    finally {setBusy(false);}
  };
  return <div className="ps-review-discussion">
    {list.problem && <p role="alert">{list.problem}</p>}
    <div className="ps-workflow-toolbar"><h4>{t("Comments on revision")} {String(review.revision)}</h4>
      <button type="button" disabled={list.busy} onClick={() => void list.load()}>{t("Refresh comments")}</button></div>
    <ul className="ps-review-comments">{list.items.map(comment => <li key={comment.id}>
      <div className="ps-review-comment-meta"><strong>{comment.author_username}</strong>{" · "}
      <time dateTime={comment.created_at}>{formatDeskDateTime(comment.created_at, locale)}</time></div><p lang={review.locale} dir="auto">{comment.body}</p>
    </li>)}</ul>
    {list.next && <button type="button" disabled={list.busy} onClick={() => void list.load(list.next)}>{t("More comments")}</button>}
    {!list.busy && !list.problem && !list.items.length && <p>{t("No comments on this revision.")}</p>}
    {notice && <p role="status">{t(notice as keyof typeof messages)}</p>}
    {review.can_comment && <form className="ps-review-comment-form" onSubmit={e => void submit(e)}>
      <label>{t("Comment on this revision")}<textarea rows={3} value={body} disabled={busy} onChange={e => change(e.target.value)} /></label>
      {problem && <p role="alert">{problem === "The preview server returned an invalid URL." ? t(problem) : <span lang="en">{problem}</span>}</p>}
      {noteTooLong(body) && <p role="alert">{t("The comment exceeds 4,000 UTF-8 bytes.")}</p>}
      <button type="submit" className="ps-primary" disabled={busy || !body.trim() || noteTooLong(body)}>{t("Add comment")}</button>
    </form>}
  </div>;
}

function DiscussionPanel(props: DiscussionProps) {
  const t = useMessages(messages);
  const [open, setOpen] = useState(false);
  return <details className="ps-review-comments-panel" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t("Review comments")}</summary>
    {open && <ReviewDiscussion {...props} />}
  </details>;
}

function ReviewDecision({review, note, setNote, updated}: {review: Review; note: string; setNote: (value: string) => void; updated: () => void}) {
  const t = useMessages(messages);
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
  return <div className="ps-review-decision" role="group" aria-label={t("Review decision")}>
    {problem && <p role="alert" className="ps-notice">{problem === "The preview server returned an invalid URL." ? t(problem) : <span lang="en">{problem}</span>}</p>}
    <label>{t("Decision note")}<textarea rows={3} value={note} onChange={e => setNote(e.target.value)} disabled={busy} /></label>
    <div className="ps-actions">
      {noteTooLong(note) && <p role="alert">{t("The note exceeds 4,000 UTF-8 bytes.")}</p>}
      <button type="button" className="ps-primary" disabled={busy || noteTooLong(note)} onClick={() => void decide("approved")}>{t("Approve revision")} {String(review.revision)}</button>
      <button type="button" disabled={busy || !note.trim() || noteTooLong(note)} onClick={() => void decide("changes_requested")}>{t("Request changes")}</button>
    </div>
  </div>;
}

export function ArticleReviews(props: {article: Article; session: Session; blocked: boolean; initiallyOpen: boolean; openSignal?: number; onStale: () => Promise<void>; onChanged?: () => void}) {
  const t = useMessages(messages);
  const [expanded, setExpanded] = useState(props.initiallyOpen);
  const [opened, setOpened] = useState(props.initiallyOpen);
  useEffect(() => {
    if (props.openSignal && props.openSignal > 0) {
      setExpanded(true);
      setOpened(true);
    }
  }, [props.openSignal]);
  return <details className="ps-article-reviews" open={expanded} onToggle={event => {
    setExpanded(event.currentTarget.open);
    if (event.currentTarget.open) setOpened(true);
  }}>
    <summary>{t("Editorial review")}</summary>
    {opened && <ReviewHistory key={props.article.content_id} {...props} />}
  </details>;
}

function ReviewHistory({article, session, blocked, onStale, onChanged}: {article: Article; session: Session; blocked: boolean; onStale: () => Promise<void>; onChanged?: () => void}) {
  const t = useMessages(messages);
  const history = useReviewPages<Review>(`/content/${article.content_id}/reviews`);
  const [notice, setNotice] = useState("");
  // History refreshes can unmount a discussion while its author is typing.
  // Keep the request ID with the text so a retry cannot duplicate a committed comment.
  const [drafts, setDrafts] = useState<Record<string, CommentDraft | undefined>>({});
  const [notes, setNotes] = useState<Record<string, string>>({});
  const [reloadProblem, setReloadProblem] = useState("");
  const changeDraft = (id: string, body: string) => {
    const draft = body ? {body, id: newID()} : undefined;
    setDrafts(previous => ({...previous, [id]: draft}));
  };
  const revision = String(article.draft_revision);
  const shown = useRef(revision);
  useEffect(() => {
    if (shown.current === revision) return;
    shown.current = revision;
    setNotice("");
    void history.load();
  }, [revision]);
  const mismatch = history.items.some(review => String(review.current_revision) !== revision);
  const current = history.items.find(review => String(review.revision) === String(article.draft_revision));
  return <div className="ps-review-history">
    {notice && <p role="status">{t(notice as keyof typeof messages)}</p>}
    {history.problem && <p role="alert" className="ps-notice">{history.problem}</p>}
    <div className="ps-workflow-toolbar">
      <p className="ps-workflow-status"><strong>{t("Draft revision")} {String(article.draft_revision)}</strong>{current && <> · {t(labels[current.state])}</>}</p>
      <button type="button" disabled={history.busy} onClick={() => void history.load()}>{t("Refresh review history")}</button>
    </div>
    {history.busy && <p role="status">{t("Loading review history…")}</p>}
    {mismatch && <p role="alert">{t("The current draft differs from the one shown here. Reload before reviewing.")}{" "}
      <button type="button" disabled={blocked} onClick={() => {
        setReloadProblem("");
        void onStale().catch(error => setReloadProblem(errorText(error)));
      }}>{t("Reload draft")}</button> {reloadProblem}</p>}
    {!mismatch && !current && !history.busy && !history.problem && can(session, "content") &&
      (blocked ? <p>{t("Save your changes before requesting review.")}</p> : <RequestReview article={article} onStale={onStale}
        submitted={() => {setNotice("Review requested."); void history.load(); onChanged?.();}} />)}
    {history.items.map(review => <section key={review.id} id={`review-${review.revision}`} className="ps-review-record" aria-label={t("Review of revision {revision}", {revision:review.revision})}>
      <ReviewSummary review={review} />
      <ReviewSnapshot review={review} />
      <DiscussionPanel review={review} draft={drafts[review.id]} change={body => changeDraft(review.id, body)}
        sent={draft => setDrafts(previous => previous[review.id] === draft ? {...previous, [review.id]: undefined} : previous)} />
      {!mismatch && review === current && review.state === "pending" && session.user_id && review.requester_id === session.user_id &&
        !blocked && can(session, "content") && <RequestReview article={article} review={review}
          onStale={() => history.load()} submitted={() => {setNotice("Reviewer updated."); void history.load(); onChanged?.();}} />}
      {!mismatch && review === current && review.state === "pending" && review.can_decide && !blocked && <ReviewDecision review={review}
        note={notes[review.id] ?? ""} setNote={note => setNotes(previous => ({...previous, [review.id]:note}))}
        updated={() => {
          setNotes(previous => ({...previous, [review.id]:""}));
          setNotice("Review decision saved.");
          void history.load();
          onChanged?.();
        }} />}
    </section>)}
    {history.next && <button type="button" disabled={history.busy} onClick={() => void history.load(history.next)}>{t("Earlier reviews")}</button>}
  </div>;
}
