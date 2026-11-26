import {useEffect, useState} from "react";
import {api, APIError, errorText} from "./api";

const states = {
  queued: "Queued",
  leased: "In progress",
  accepted: "Accepted",
  failed: "Failed",
  unknown: "Unknown",
};

type MailState = keyof typeof states;
type Outcome = "accepted" | "failed" | "resend";
interface MailStatus {
  mail_id: string;
  state: MailState;
  attempts: number;
  outcome_code?: string;
  created_at: string;
  available_at: string;
  retain_until: string;
}
interface MailAttempt {
  number: number;
  started_at: string;
  finished_at?: string;
  outcome: MailState | "transient" | "started";
  outcome_code?: string;
  connection_key?: string;
}
interface MailDecision {
  resolution: Outcome;
  attempt: number;
  decided_at: string;
  actor_id?: string;
}
interface MailDetail extends MailStatus {history: MailAttempt[]; decisions?: MailDecision[];}
interface MailPage {items: MailStatus[]; next?: string;}

function Time({value}: {value: string}) {
  return <time dateTime={value}>{new Date(value).toLocaleString()}</time>;
}

export function MailDesk() {
  const [filter, setFilter] = useState<MailState | "">("");
  const [cursor, setCursor] = useState("");
  const [selection, setSelection] = useState("");
  const [revision, setRevision] = useState(0);
  const [result, setResult] = useState<{query: string; revision: number; page?: MailPage; error?: string}>();
  const [detailResult, setDetailResult] = useState<{selection: string; revision: number; detail?: MailDetail; error?: string}>();
  const [reconciling, setReconciling] = useState(false);
  const [acceptDuplicate, setAcceptDuplicate] = useState(false);
  const [notice, setNotice] = useState("");
  const [problem, setProblem] = useState("");
  const params = new URLSearchParams({limit: "50"});
  if (filter) params.set("state", filter);
  if (cursor) params.set("after", cursor);
  const query = params.toString();
  const current = result?.query === query && result.revision === revision ? result : undefined;
  const next = current?.page?.next;
  const currentDetail = detailResult?.selection === selection && detailResult.revision === revision ? detailResult : undefined;
  const detail = currentDetail?.detail;

  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(10_000)]);
    api<MailPage>(`/mail?${query}`, "GET", undefined, undefined, signal).then(page => {
      if (!request.signal.aborted) setResult({query, revision, page});
    }, error => {
      if (!request.signal.aborted) setResult({query, revision, error: errorText(error)});
    });
    return () => request.abort();
  }, [query, revision]);

  useEffect(() => {
    if (!selection) return;
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(10_000)]);
    api<MailDetail>(`/mail/${encodeURIComponent(selection)}`, "GET", undefined, undefined, signal).then(detail => {
      if (!request.signal.aborted) setDetailResult({selection, revision, detail});
    }, error => {
      if (!request.signal.aborted) setDetailResult({selection, revision, error: errorText(error)});
    });
    return () => request.abort();
  }, [selection, revision]);

  const select = (id: string) => {
    if (id !== selection) setDetailResult(undefined);
    setSelection(id);
    setAcceptDuplicate(false);
    setProblem("");
    setNotice("");
  };
  const refresh = () => {
    setCursor("");
    setAcceptDuplicate(false);
    setRevision(value => value + 1);
  };
  const reconcile = async (outcome: Outcome) => {
    if (!detail || detail.state !== "unknown" || reconciling || (outcome === "resend" && !acceptDuplicate)) return;
    setReconciling(true);
    setProblem("");
    setNotice("");
    try {
      await api<MailStatus>(`/mail/${encodeURIComponent(detail.mail_id)}/reconcile`, "POST", {
        outcome,
        expected_attempt: detail.attempts,
        accept_duplicate: outcome === "resend" && acceptDuplicate,
      });
      setNotice(outcome === "resend" ? "Queued for resend." : `Recorded as ${outcome}.`);
      refresh();
    } catch (error) {
      if (error instanceof APIError && error.status === 409) {
        setProblem("Mail status changed. Review the latest status before taking another action.");
        refresh();
      } else {
        setProblem(errorText(error));
      }
    } finally {
      setReconciling(false);
    }
  };

  return <main id="main" className="ps-workspace">
    <aside className="ps-sidebar" aria-label="Mail queue">
      <div className="ps-section-heading">
        <h1>Mail</h1>
        <button type="button" disabled={reconciling} onClick={() => {
          setNotice(""); setProblem(""); refresh();
        }}>Refresh</button>
      </div>
      <label htmlFor="mail-state">Delivery state</label>
      <select id="mail-state" value={filter} disabled={reconciling} onChange={event => {
        setFilter(event.target.value as MailState | "");
        select("");
        refresh();
      }}>
        <option value="">All states</option>
        {Object.entries(states).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      {!current && <p role="status">Loading mail…</p>}
      {current?.error && <p className="ps-notice" role="alert">{current.error}</p>}
      {current?.page?.items.length === 0 && <p role="status">No mail in this view.</p>}
      {current?.page && current.page.items.length > 0 && <ul aria-label="Mail messages">
        {current.page.items.map(item => <li key={item.mail_id}>
          <button type="button" className="ps-list-item" disabled={reconciling}
            aria-current={item.mail_id === selection ? true : undefined} onClick={() => select(item.mail_id)}>
            <strong>{item.mail_id}</strong>
            <span>{states[item.state]} · <Time value={item.created_at}/></span>
          </button>
        </li>)}
      </ul>}
      <div className="ps-actions">
        {cursor && <button type="button" disabled={reconciling} onClick={() => setCursor("")}>First page</button>}
        {next && <button type="button" disabled={reconciling} onClick={() => {
          setResult(undefined);
          setCursor(next);
        }}>Next page</button>}
      </div>
    </aside>
    <section className="ps-main" aria-label="Mail details">
      {notice && <p className="ps-notice ps-success" role="status">{notice}</p>}
      {problem && <p className="ps-notice" role="alert">{problem}</p>}
      {!selection && <p className="ps-muted">Select mail to inspect its delivery attempts.</p>}
      {selection && !currentDetail && <p role="status">Loading delivery history…</p>}
      {currentDetail?.error && <p className="ps-notice" role="alert">{currentDetail.error}</p>}
      {detail && <>
        <div className="ps-panel">
          <h2>Delivery status</h2>
          <dl>
            <dt>Mail ID</dt><dd><code>{detail.mail_id}</code></dd>
            <dt>State</dt><dd>{states[detail.state]}</dd>
            <dt>Attempts</dt><dd>{detail.attempts}</dd>
            {detail.outcome_code && <><dt>Outcome code</dt><dd><code>{detail.outcome_code}</code></dd></>}
            <dt>Queued</dt><dd><Time value={detail.created_at}/></dd>
            {detail.state === "queued" && <><dt>Available</dt><dd><Time value={detail.available_at}/></dd></>}
            <dt>Retained until</dt><dd><Time value={detail.retain_until}/></dd>
          </dl>
          {detail.state === "unknown" && <fieldset disabled={reconciling}>
            <legend>Resolve unknown delivery</legend>
            <p>Confirm the outcome with the relay before marking this delivery accepted or failed.</p>
            <div className="ps-actions">
              <button type="button" onClick={() => void reconcile("accepted")}>Mark accepted</button>
              <button type="button" onClick={() => void reconcile("failed")}>Mark failed</button>
            </div>
            <label className="ps-checkbox"><input type="checkbox" checked={acceptDuplicate}
              onChange={event => setAcceptDuplicate(event.target.checked)}/>I accept that resending may deliver a duplicate.</label>
            <button type="button" disabled={!acceptDuplicate} onClick={() => void reconcile("resend")}>Queue resend</button>
          </fieldset>}
        </div>
        <h2>Attempt history</h2>
        {detail.history.length === 0 ? <p>No delivery attempts yet.</p> : <ul className="ps-not-found-list" aria-label="Delivery attempts">
          {detail.history.map(attempt => <li key={attempt.number} className="ps-panel">
            <h3>Attempt {attempt.number}</h3>
            <p>{attempt.outcome === "transient" ? "Retryable failure" : attempt.outcome === "started" ? "Started" : states[attempt.outcome]}
              {attempt.outcome_code && <> · <code>{attempt.outcome_code}</code></>}</p>
            {attempt.connection_key && <p>SMTP connection <code>{attempt.connection_key}</code></p>}
            <p>Started <Time value={attempt.started_at}/>
              {attempt.finished_at && <> · Finished <Time value={attempt.finished_at}/></>}</p>
          </li>)}
        </ul>}
        {!!detail.decisions?.length && <>
          <h2>Operator decisions</h2>
          <ul className="ps-not-found-list" aria-label="Operator decisions">
            {detail.decisions.map(decision => <li key={decision.attempt} className="ps-panel">
              <h3>{decision.resolution === "resend" ? "Queued for resend" : `Marked ${decision.resolution}`}</h3>
              <p>Attempt {decision.attempt} · <Time value={decision.decided_at}/></p>
              <p>{decision.actor_id ? <>Operator <code>{decision.actor_id}</code></> : "Local operator"}</p>
            </li>)}
          </ul>
        </>}
      </>}
    </section>
  </main>;
}
