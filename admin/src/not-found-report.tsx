import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {NotFoundReport as Report} from "./api";
import {ReferencePicker} from "./reference-picker";

export function NotFoundReport({canPublish, onChoose}: {canPublish: boolean; onChoose: (id: string, path: string) => void}) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{attempt: number; report?: Report; error?: string}>();
  const [source, setSource] = useState("");
  const current = result?.attempt === attempt ? result : undefined;
  const report = current?.report;

  useEffect(() => {
    const request = new AbortController();
    const signal = AbortSignal.any([request.signal, AbortSignal.timeout(10_000)]);
    api<Report>("/reports/not-found", "GET", undefined, undefined, signal).then(report => {
      if (!request.signal.aborted) setResult({attempt, report});
    }, error => {
      if (!request.signal.aborted) setResult({attempt, error:errorText(error)});
    });
    return () => request.abort();
  }, [attempt]);

  return <main id="main" className="ps-main ps-types">
    <div className="ps-context-heading">
      <h1>404 report</h1>
      <div className="ps-actions">
        <button type="button" disabled={!current} onClick={() => setAttempt(value => value + 1)}>Refresh report</button>
        <a href="/api/v1/reports/not-found.csv">Download CSV</a>
      </div>
    </div>
    <p className="ps-muted">Up to 100 of the most requested missing paths on this public host over the last 30 UTC calendar days. The CSV includes all retained paths.
      The monitor records paths, counts and timestamps and keeps up to 2,048 distinct paths per day. Query strings and visitor details are excluded.</p>
    {current?.error && <p className="ps-notice" role="alert">{current.error}</p>}
    {!current && <p role="status">Loading missing paths…</p>}
    {report && !report.enabled && <p>Collection is disabled on this instance. Set <code>PRESSPROUT_NOT_FOUND_MONITOR=true</code> when starting the server to collect new misses.</p>}
    {report && report.items.length === 0 && <p role="status">No missing paths recorded in this period.</p>}
    {report && report.items.length > 0 && <ul className="ps-not-found-list" aria-label="Missing paths">
      {report.items.map(item => <li key={item.path} className="ps-panel">
        <div className="ps-context-heading">
          <code>{item.path}</code>
          {canPublish && <button type="button" aria-label={`Create redirect for ${item.path}`}
            aria-expanded={source === item.path} onClick={() => setSource(source === item.path ? "" : item.path)}>Create redirect</button>}
        </div>
        <p className="ps-muted">{Number(item.hits).toLocaleString()} {Number(item.hits) === 1 ? "hit" : "hits"} · Last seen{" "}
          <time dateTime={item.last_seen}>{new Date(item.last_seen).toLocaleString()}</time></p>
        {source === item.path && <ReferencePicker kind="article" label="Redirect destination" value="" disabled={false}
          autoOpen publishedOnly loading={false} loadFailed={false} onCancel={() => setSource("")}
          onChange={id => {if (id) onChoose(id, item.path);}} />}
      </li>)}
    </ul>}
  </main>;
}
