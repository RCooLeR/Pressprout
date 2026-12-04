import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { PublicAPIError } from "./api";
import { isRightToLeft } from "./locale";
import { characterCount, commandURL, loadDiscussion, loadForm, prepareDiscussion, prepareForm, VisitorDraft, VisitorValidationError } from "./visitors";
import type { PreparedVisitorCommand, PublicControl, PublicDiscussion, PublicForm, VisitorState } from "./visitors";

export type VisitorDrafts = Map<string, VisitorDraft>;
function draftFor(drafts: VisitorDrafts, key: string): VisitorDraft {
  const current = drafts.get(key); if (current) return current;
  const draft = new VisitorDraft(); drafts.set(key, draft); return draft;
}
function useDelivery(draft: VisitorDraft) {
  const [, render] = useState(0), [error, setError] = useState("");
  const controller = useRef<AbortController | null>(null), mounted = useRef(true);
  const status = useRef<HTMLParagraphElement>(null);
  const state = draft.state;
  const update = () => { if (mounted.current) render((n) => n + 1) };
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; controller.current?.abort(); draft.interrupt() };
  }, [draft]);
  useEffect(() => { if (state.kind !== "editing" || error) status.current?.focus() }, [state, error]);
  useEffect(() => {
    if (state.kind !== "limited" || state.retryAt <= Date.now()) return;
    const timer = setTimeout(update, Math.min(600000, state.retryAt - Date.now()) + 25);
    return () => clearTimeout(timer);
  }, [state]);
  async function deliver(build: () => PreparedVisitorCommand) {
    if (draft.busy) return;
    setError(""); const abort = new AbortController(); controller.current = abort;
    try { const sending = draft.deliver(build, abort.signal); update(); await sending }
    catch (error) { if (mounted.current) setError(error instanceof VisitorValidationError ? error.message : "Check the response and try again.") }
    finally { if (controller.current === abort) controller.current = null; update() }
  }
  function change(field: string, value: string | string[] | undefined) { draft.change(field, value); setError(""); update() }
  function restart() { draft.restart(); setError(""); update() }
  const limited = state.kind === "limited" && state.retryAt > Date.now();
  return { state, status, error, deliver, change, restart, limited };
}

function deliveryText(state: VisitorState, comment: boolean): string {
  switch (state.kind) {
    case "editing": return "";
    case "sending": return comment ? "Sending comment…" : "Sending response…";
    case "received": return comment ? "Your comment was accepted." : "Your response was received.";
    case "uncertain": return "Delivery could not be confirmed. Your original response is preserved. Retry it without changing the answers.";
    case "invalid": return state.status === 413 ? "This response is too large. Check the answers and try again." : "Check the values and complete the required fields. Some answers depend on other fields, and a reply target may have changed.";
    case "blocked": return "This response cannot be sent here. Open the original site to continue.";
    case "limited": return "Too many responses. Wait before submitting again; your answers are preserved.";
    case "restart": return "The form or response changed. An earlier attempt may have been accepted. Start again deliberately with the current form.";
    case "unavailable": return "This form or discussion is unavailable. An earlier attempt may have been accepted. Your original response is preserved.";
  }
}
function HostedLink({ url, children }: { url: string; children: string }) {
  return <a href={url} target="_blank" rel="noopener noreferrer">{children} ↗</a>;
}
function Control({ field, value, change }: { field: PublicControl; value: string | string[] | undefined; change: (value: string | string[] | undefined) => void }) {
  const id = "response-" + field.id;
  let input;
  if (field.options.length && field.multiple) {
    input = <select id={id} multiple required={field.required}
      value={Array.isArray(value) ? value : []}
      onChange={(event) => change([...event.currentTarget.selectedOptions].map((option) => option.value))}>
      {field.options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>;
  } else if (field.options.length) {
    // Presentation indexes distinguish unanswered from a real empty token.
    const selected = typeof value === "string" ? field.options.findIndex((option) => option.value === value) : -1;
    input = <select id={id} required={field.required} value={selected < 0 ? "" : String(selected)}
      onChange={(event) => { const index = event.currentTarget.value; change(index === "" ? undefined : field.options[Number(index)]?.value) }}>
      <option value="" disabled={field.required}>Select an answer</option>
      {field.options.map((option, index) => <option key={option.value} value={String(index)}>{option.label}</option>)}
    </select>;
  } else if (field.kind === "boolean") {
    input = <select id={id} required={field.required} value={typeof value === "string" ? value : ""} onChange={(event) => change(event.currentTarget.value)}>
      <option value="">Select an answer</option><option value="true">Yes</option><option value="false">No</option>
    </select>;
  } else {
    input = <input id={id} type={field.kind === "date" ? "date" : "text"}
      inputMode={field.kind === "integer" ? "numeric" : field.kind === "decimal" ? "decimal" : "text"}
      placeholder={field.kind === "color" ? "#336699" : undefined}
      required={field.required} value={typeof value === "string" ? value : ""}
      onChange={(event) => change(event.currentTarget.value)} />;
  }
  return <div className="visitor-field">
    <label htmlFor={id}>{field.label}{field.required ? " (required)" : field.conditional ? " (required for some answers)" : ""}</label>
    {input}
    {field.max_length !== undefined && <small>{field.multiple ? `Each selected answer: at most ${field.max_length} characters.` : `${typeof value === "string" ? characterCount(value) : 0} / ${field.max_length} characters`}</small>}
  </div>;
}

export function PublicFormPanel({ base, formKey, drafts }: { base: string; formKey: string; drafts: VisitorDrafts }) {
  const draft = draftFor(drafts, base + "/form/" + formKey), delivery = useDelivery(draft);
  const [form, setForm] = useState<PublicForm | null>(null), [loading, setLoading] = useState(true), [failed, setFailed] = useState(false);
  const [reload, setReload] = useState(0);
  let hosted = ""; try { hosted = commandURL(base, "form", formKey) } catch { /* refuse an invalid configured key */ }
  useEffect(() => {
    const abort = new AbortController(); setLoading(true); setFailed(false);
    loadForm(base, formKey, AbortSignal.any([abort.signal, AbortSignal.timeout(15000)]))
      .then((value) => { if (!abort.signal.aborted) setForm(value) })
      .catch(() => { if (!abort.signal.aborted) { setForm(null); setFailed(true) } })
      .finally(() => { if (!abort.signal.aborted) setLoading(false) });
    return () => abort.abort();
  }, [base, formKey, reload]);
  function restart() { delivery.restart(); setLoading(true); setForm(null); setReload((n) => n + 1) }
  function submit(event: FormEvent) {
    event.preventDefault(); if (!form) return;
    void delivery.deliver(() => prepareForm(base, form, draft.id, draft.values));
  }
  const terminal = ["received", "restart", "unavailable", "blocked"].includes(delivery.state.kind);
  return <section className="visitor-panel" aria-labelledby="response-title" lang="en">
    <div className="visitor-heading"><div><p className="eyebrow">Your voice</p><h2 id="response-title">{form?.title || "Send a response"}</h2></div>
      {hosted && <HostedLink url={hosted}>Open hosted form</HostedLink>}</div>
    {loading && <p role="status">Loading the current form…</p>}
    {failed && <div className="visitor-notice"><p role="alert">The current form could not be loaded. Your saved response, if any, is still preserved in this page.</p><button type="button" onClick={() => setReload((n) => n + 1)}>Reload form</button></div>}
    <p ref={delivery.status} tabIndex={-1} role={delivery.error || delivery.state.kind === "invalid" || delivery.state.kind === "uncertain" ? "alert" : "status"} className="visitor-status">{delivery.error || deliveryText(delivery.state, false)}</p>
    {delivery.state.kind === "uncertain" && (!form || loading) && <button type="button" onClick={() => void delivery.deliver(() => { throw new VisitorValidationError("The original response is unavailable.") })}>Retry original response</button>}
    {delivery.state.kind === "received" && <p>Receipt <code>{delivery.state.receipt}</code></p>}
    {form && !loading && !terminal && <form aria-label={form.title} onSubmit={submit}>
      <fieldset disabled={!draft.editable} lang={form.locale} dir={isRightToLeft(form.locale) ? "rtl" : "ltr"}>
        <legend className="sr-only">Response fields</legend>
        <div className="visitor-controls">{form.fields.map((field) => <Control key={field.id} field={field} value={draft.values[field.id]} change={(value) => delivery.change(field.id, value)} />)}</div>
      </fieldset>
      {delivery.state.kind === "uncertain" ? <button type="button" onClick={() => void delivery.deliver(() => prepareForm(base, form, draft.id, draft.values))}>Retry original response</button>
        : <button type="submit" disabled={draft.busy || delivery.limited}>{draft.busy ? "Sending response…" : "Submit response"}</button>}
      {delivery.limited && <p>Try again after the waiting period. Sending again is always your choice.</p>}
    </form>}
    {terminal && <button type="button" onClick={restart}>{delivery.state.kind === "received" ? "Submit another response" : "Load current form and start again"}</button>}
    <p className="visitor-help">Responses stay private. Some fields are required for particular answers. Keep this page open while delivery is uncertain.</p>
  </section>;
}

export function DiscussionPanel({ base, contentID, drafts }: { base: string; contentID: string; drafts: VisitorDrafts }) {
  const draft = draftFor(drafts, base + "/discussion/" + contentID), delivery = useDelivery(draft);
  const [thread, setThread] = useState<PublicDiscussion | null>(null), [loading, setLoading] = useState(true), [failed, setFailed] = useState("");
  const [reload, setReload] = useState(0), [moreBusy, setMoreBusy] = useState(false);
  const moreController = useRef<AbortController | null>(null), comment = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const abort = new AbortController(); setLoading(true); setFailed(""); setThread(null); moreController.current?.abort(); setMoreBusy(false);
    loadDiscussion(base, contentID, AbortSignal.any([abort.signal, AbortSignal.timeout(15000)]))
      .then((value) => { if (!abort.signal.aborted) setThread(value) })
      .catch((error) => { if (!abort.signal.aborted) setFailed(error instanceof PublicAPIError && error.status === 404 ? "There is no public discussion available for this story." : "The discussion could not be loaded. Try refreshing it.") })
      .finally(() => { if (!abort.signal.aborted) setLoading(false) });
    return () => { abort.abort(); moreController.current?.abort() };
  }, [base, contentID, reload]);
  async function more() {
    if (!thread?.next_cursor || moreBusy) return;
    const abort = new AbortController(); moreController.current = abort; setMoreBusy(true);
    try {
      const page = await loadDiscussion(base, contentID, AbortSignal.any([abort.signal, AbortSignal.timeout(15000)]), thread.next_cursor);
      if (!abort.signal.aborted) setThread((current) => current ? { ...page, items: [...current.items, ...page.items.filter((item) => !current.items.some((old) => old.id === item.id))] } : page);
    } catch { if (!abort.signal.aborted) { setThread(null); setFailed("The discussion changed or could not be confirmed. Refresh to read the current page.") } }
    finally { if (!abort.signal.aborted) setMoreBusy(false); if (moreController.current === abort) moreController.current = null }
  }
  function selectReply(id: string) { delivery.change("parent_id", id); comment.current?.focus() }
  function submit(event: FormEvent) { event.preventDefault(); if (thread) void delivery.deliver(() => prepareDiscussion(base, thread, draft.id, draft.values)) }
  const terminal = ["received", "restart", "unavailable", "blocked"].includes(delivery.state.kind);
  const parent = thread?.items.find((item) => item.id === draft.values.parent_id);
  return <section className="visitor-panel" aria-labelledby={"discussion-" + contentID} lang="en">
    <div className="visitor-heading"><div><p className="eyebrow">Conversation</p><h2 id={"discussion-" + contentID}>Discussion</h2></div>
      <button type="button" disabled={loading} onClick={() => setReload((n) => n + 1)}>Refresh discussion</button></div>
    {loading && <p role="status">Loading approved comments…</p>}
    {failed && <p role="alert">{failed}</p>}
    {thread && <>
      <div className="visitor-links"><HostedLink url={thread.hosted_url}>Open hosted discussion</HostedLink><a href={thread.feed_url}>Discussion RSS feed</a></div>
      {thread.items.length === 0 ? <p>No approved comments yet.</p> : <ol className="visitor-comments">{thread.items.map((item) => <li key={item.id}>
        <div className="visitor-comment-heading"><strong>{item.author_name || "Reader"}</strong><a href={item.url}><time dateTime={item.created_at}>{new Date(item.created_at).toLocaleDateString("en", { year: "numeric", month: "short", day: "numeric" })}</time></a></div>
        {item.parent_id && <p className="visitor-parent">In reply to {item.parent_author || "an approved comment"}</p>}
        <p className="visitor-comment-body">{item.body}</p>
        {thread.open && draft.editable && <button type="button" onClick={() => selectReply(item.id)}>Reply to {item.author_name || "this comment"}</button>}
      </li>)}</ol>}
      {thread.next_cursor && <button type="button" disabled={moreBusy} onClick={() => void more()}>{moreBusy ? "Loading comments…" : "More approved comments"}</button>}
      {!thread.open && <p className="visitor-notice">This discussion is closed. Its approved history remains available.</p>}
    </>}
    <p ref={delivery.status} tabIndex={-1} role={delivery.error || delivery.state.kind === "invalid" || delivery.state.kind === "uncertain" ? "alert" : "status"} className="visitor-status">{delivery.error || deliveryText(delivery.state, true)}</p>
    {delivery.state.kind === "uncertain" && (!thread || loading) && <button type="button" onClick={() => void delivery.deliver(() => { throw new VisitorValidationError("The original comment is unavailable.") })}>Retry original comment</button>}
    {thread && !loading && !terminal && (thread.open || delivery.state.kind === "uncertain") && <form aria-label="Comment on this story" onSubmit={submit}>
      <fieldset disabled={!draft.editable || !thread.open}>
        <legend>Leave a comment</legend>
        {draft.values.parent_id && <p className="visitor-reply">Replying to {parent ? parent.author_name || "an approved comment" : "a selected comment not shown on this page"} <button type="button" onClick={() => { delivery.change("parent_id", "") }}>Cancel reply</button></p>}
        <label htmlFor={"comment-name-" + contentID}>Display name (required)</label>
        <input id={"comment-name-" + contentID} required value={typeof draft.values.author_name === "string" ? draft.values.author_name : ""} onChange={(event) => delivery.change("author_name", event.currentTarget.value)} />
        <label htmlFor={"comment-body-" + contentID}>Comment (required)</label>
        <textarea id={"comment-body-" + contentID} ref={comment} required rows={5} value={typeof draft.values.body === "string" ? draft.values.body : ""} onChange={(event) => delivery.change("body", event.currentTarget.value)} />
      </fieldset>
      {delivery.state.kind === "uncertain" ? <button type="button" onClick={() => void delivery.deliver(() => prepareDiscussion(base, thread, draft.id, draft.values))}>Retry original comment</button>
        : <button type="submit" disabled={draft.busy || delivery.limited || !thread.open}>{draft.busy ? "Sending comment…" : "Submit comment"}</button>}
      {delivery.limited && <p>Try again after the waiting period. Sending again is always your choice.</p>}
    </form>}
    {terminal && thread && <button type="button" disabled={!thread.open} onClick={() => { delivery.restart(); setLoading(true); setThread(null); setReload((n) => n + 1) }}>{delivery.state.kind === "received" ? "Write another comment" : "Refresh and start a new comment"}</button>}
    <p className="visitor-help">Comments appear after review. Keep this page open while delivery is uncertain.</p>
  </section>;
}
