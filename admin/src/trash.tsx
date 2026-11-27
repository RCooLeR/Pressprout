import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText} from "./api";
import type {Article, ArticleSummary} from "./api";

export function Trash({revision, onRestored, onOpen}: {
  revision: number; onRestored: () => void; onOpen: (id: string) => void;
}) {
  const [items, setItems] = useState<ArticleSummary[]>([]);
  const [next, setNext] = useState("");
  const [pending, setPending] = useState(true);
  const [readProblem, setReadProblem] = useState("");
  const [restoreProblem, setRestoreProblem] = useState("");
  const [restoring, setRestoring] = useState("");
  const [restored, setRestored] = useState("");
  const [retry, setRetry] = useState(0);
  const read = useRef<AbortController | null>(null);

  const load = async (after = "") => {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setPending(true); setReadProblem("");
    if (!after) setNext("");
    try {
      const result = await api<{items: ArticleSummary[]; next?: string}>(
        `/content?state=trash${after ? `&after=${encodeURIComponent(after)}` : ""}`, "GET", undefined, undefined, request.signal);
      if (request.signal.aborted) return;
      const page = result.items ?? [];
      setItems(previous => after ? [...previous, ...page.filter(row => !previous.some(item => item.content_id === row.content_id))] : page);
      setNext(result.next ?? "");
    } catch (error) {
      if (!request.signal.aborted) setReadProblem(errorText(error));
    } finally {
      if (!request.signal.aborted) setPending(false);
    }
  };
  useEffect(() => {
    void load();
    return () => read.current?.abort();
  }, [revision, retry]);

  const restore = async (item: ArticleSummary) => {
    if (restoring || pending) return;
    setRestoring(item.content_id); setRestoreProblem(""); setRestored("");
    try {
      const draft = await api<Article>(`/content/${item.content_id}/trash`, "DELETE", undefined, item.version);
      setItems(previous => previous.filter(row => row.content_id !== item.content_id));
      setRestored(draft.content_id);
      onRestored();
    } catch (error) {
      if (error instanceof APIError && [404, 409, 412].includes(error.status)) {
        setRestoreProblem("The article changed. Review the refreshed Trash list before restoring it.");
        setRetry(previous => previous + 1);
      } else setRestoreProblem(errorText(error));
    } finally { setRestoring(""); }
  };

  return <main className="ps-main ps-types" id="main">
    <div className="ps-page-heading"><h1>Trash</h1></div>
    {restoreProblem && <p className="ps-notice" role="alert">{restoreProblem}</p>}
    {restored && <div className="ps-notice ps-success ps-actions">
      <p role="status">Article restored as an unpublished draft.</p>
      <button type="button" onClick={() => onOpen(restored)}>Open restored draft</button>
    </div>}
    {readProblem && <div className="ps-notice">
      <p role="alert">{readProblem}</p>
      <button type="button" onClick={() => void load(next)}>Retry</button>
    </div>}
    {pending && <p role="status">Loading Trash…</p>}
    {!items.length && !pending && !readProblem && <p className="ps-muted">Trash is empty.</p>}
    {items.length > 0 && <ul className="ps-record-list">
      {items.map(item => <li key={item.content_id}>
        <article aria-labelledby={`trashed-${item.content_id}`}>
          <h2 id={`trashed-${item.content_id}`}>{item.title || "Untitled article"}</h2>
          <p className="ps-muted">{item.locale} · Draft revision {String(item.draft_revision)}</p>
          <button type="button" disabled={!!restoring || pending || !!readProblem} onClick={() => void restore(item)}>Restore as draft</button>
        </article>
      </li>)}
    </ul>}
    {next && !readProblem && <button type="button" disabled={pending || !!restoring} onClick={() => void load(next)}>Load more</button>}
  </main>;
}
