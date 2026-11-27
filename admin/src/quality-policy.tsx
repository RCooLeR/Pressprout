import {useCallback, useEffect, useRef, useState} from "react";
import {api, APIError, errorText, writeJSON} from "./api";
import type {ArticleSummary} from "./api";
import {useRevision} from "./history";

interface Policy {
  version: number; review_due_at?: string; translation_stale: boolean;
  source_content_id?: string; source_revision?: number; current_source_revision?: number;
}

export function QualityPolicy({articleID, editable}: {articleID: string; editable: boolean}) {
  const [opened, setOpened] = useState(false);
  return <details className="ps-quality-policy" onToggle={e => {if (e.currentTarget.open) setOpened(true);}}>
    <summary>Review date and translation source</summary>
    {opened && <PolicyEditor key={articleID} articleID={articleID} editable={editable}/>}
  </details>;
}

function PolicyEditor({articleID, editable}: {articleID: string; editable: boolean}) {
  const path = `/content/${articleID}/quality/policy`;
  const [policy, setPolicy] = useState<Policy>();
  const [deadline, setDeadline] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [stale, setStale] = useState(false);
  const [siblings, setSiblings] = useState<ArticleSummary[]>([]);
  const [next, setNext] = useState("");
  const [candidate, setCandidate] = useState("");
  const [showSource, setShowSource] = useState(false);
  const active = useRef<AbortController | null>(null);
  const apply = useCallback((value: Policy) => {
    setPolicy(value); setDeadline(value.review_due_at ? new Date(value.review_due_at).toISOString().slice(0,16) : "");
    setCandidate(""); setShowSource(false); setStale(false);
  }, []);
  const load = useCallback(async () => {
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setBusy(true); setProblem(""); setNotice("");
    try {
      const value = await api<Policy>(path, "GET", undefined, undefined, request.signal);
      if (!request.signal.aborted) apply(value);
    } catch (err) {if (!request.signal.aborted) setProblem(errorText(err));}
    finally {if (!request.signal.aborted) setBusy(false);}
  }, [apply, path]);
  useEffect(() => {void load(); return () => active.current?.abort();}, [load]);
  const editions = async (cursor = "") => {
    setBusy(true); setProblem("");
    try {
      const page = await api<{items: ArticleSummary[]; next?: string}>(`/content/${articleID}/translations` +
        (cursor ? "?" + new URLSearchParams({after: cursor}) : ""));
      setSiblings(old => cursor ? [...old, ...page.items] : page.items);
      setNext(page.next || "");
      if (!cursor && !page.items.length) setNotice("No visible sibling editions.");
    } catch (err) {setProblem(errorText(err));}
    finally {setBusy(false);}
  };
  const id = policy?.source_content_id || candidate;
  const rev = policy?.source_content_id ? policy.current_source_revision : siblings.find(item => item.content_id === id)?.draft_revision;
  const snapshot = useRevision(`/content/${id}/revisions`, showSource && id ? rev : undefined);
  const save = async (confirmSource: boolean) => {
    if (!policy || (confirmSource && (!id || !snapshot.detail))) return;
    setBusy(true); setProblem(""); setNotice("");
    try {
      // Preserve seconds and subsecond precision when only the source changed.
      const original = policy.review_due_at ? new Date(policy.review_due_at).toISOString().slice(0,16) : "";
      const due = deadline === original ? policy.review_due_at : deadline ? new Date(deadline + "Z").toISOString() : undefined;
      const updated = await api<Policy>(path, "PUT", {review_due_at: due,
        source_content_id: confirmSource ? id : undefined, source_revision: confirmSource ? rev : undefined}, policy.version);
      apply(updated); setNotice(confirmSource ? "Source revision acknowledged." : "Review date saved.");
    } catch (err) {
      setProblem(errorText(err)); setStale(err instanceof APIError && err.status === 412);
    } finally {setBusy(false);}
  };
  return <div className="ps-policy-editor">
    {problem && <p role="alert">{problem}</p>}
    {notice && <p role="status">{notice}</p>}
    {(!policy || stale) && <button type="button" disabled={busy} onClick={() => void load()}>Reload review policy</button>}
    {policy && <>
      <div className="ps-policy-deadline"><label>Next review due (UTC)<input type="datetime-local" disabled={!editable || busy} value={deadline} onChange={e => setDeadline(e.target.value)}/></label>
      {editable && <button type="button" disabled={busy || stale} onClick={() => void save(false)}>Save review date</button>}</div>
      {policy.translation_stale && <p role="status">The source edition has changed since this translation was reviewed.</p>}
      {policy.source_revision && <p>Translation based on source revision {String(policy.source_revision)}.</p>}
      <div className="ps-policy-source-actions">{!policy.source_content_id && editable && <>
        <button type="button" disabled={busy} onClick={() => void editions()}>Find source editions</button>
        {siblings.length > 0 && <label>Source edition<select aria-label="Source edition" value={candidate} onChange={e => {setCandidate(e.target.value); setShowSource(false);}}>
          <option value="">Choose a sibling edition</option>
          {siblings.map(item => <option value={item.content_id} key={item.content_id}>{item.locale} В· {item.title}</option>)}
        </select></label>}
        {next && <button type="button" disabled={busy} onClick={() => void editions(next)}>More source editions</button>}
      </>}
      {id && rev && <button type="button" disabled={busy} onClick={() => setShowSource(true)}>Inspect source revision {String(rev)}</button>}</div>
      {snapshot.error && <p role="alert">{snapshot.error} <button type="button" onClick={snapshot.retry}>Retry source revision</button></p>}
      {snapshot.detail && <div className="ps-policy-snapshot">
        <h3>{snapshot.detail.title}</h3>
        <details><summary>Source blocks and fields</summary><pre className="ps-code">{writeJSON({body:snapshot.detail.body, values:snapshot.detail.values}, true)}</pre></details>
        {editable && <button type="button" disabled={busy || stale} onClick={() => void save(true)}>Acknowledge this source revision</button>}
      </div>}
    </>}
  </div>;
}
