import {useEffect, useMemo, useRef, useState} from "react";
import {api, errorText, writeJSON} from "./api";
import type {Article, WordPressAttribution} from "./api";
import {referenceID, useReferenceSummaries} from "./reference-picker";

interface RevisionSummary {
  revision: number;
  schema_version: number;
  title: string;
  created_at: string;
  shared_edition_id?: string;
  featured_image_version_id?: string | null;
}

interface Revision extends RevisionSummary {
  wordpress_attribution?: WordPressAttribution;
  content_id: string;
  slug: string;
  body: unknown;
  values: unknown;
  layout_key?: string;
  module_overrides?: Record<string, number>;
}

interface RevisionPage {items: RevisionSummary[]; next?: number;}

interface HistoryProps {
  article: Article; blocked: boolean; canRestore: boolean; layoutName: (key?: string) => string; restore: (revision: number) => void;
  referenceScope: string;
}

export function History(props: HistoryProps) {
  const [expanded, setExpanded] = useState(false);
  return <details onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>Revision history</summary>
    {expanded && <RevisionComparison key={props.article.content_id} {...props} />}
  </details>;
}

export function useRevision(base: string, revision?: number) {
  // Keep the lossless API identifier as a string in lookup keys and request paths.
  const path = revision && `${base}/${String(revision)}`;
  const [result, setResult] = useState<{path: string; detail?: Revision; error?: string}>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!path) {setResult(undefined); return;}
    const request = new AbortController();
    api<Revision>(path, "GET", undefined, undefined, request.signal).then(detail => {
      if (!request.signal.aborted) setResult({path, detail});
    }, error => {
      if (!request.signal.aborted) setResult({path, error: errorText(error)});
    });
    return () => request.abort();
  }, [path, attempt]);
  // A replaced selection must never render or restore a late response.
  const current = result?.path === path ? result : undefined;
  return {detail: current?.detail, error: current?.error, loading: !!path && !current,
    retry: () => {setResult(undefined); setAttempt(previous => previous + 1);}};
}

function RevisionComparison({article, blocked, canRestore, layoutName, referenceScope, restore}: HistoryProps) {
  const [page, setPage] = useState<RevisionPage>({items: []});
  const [selected, setSelected] = useState<RevisionSummary>();
  const [compared, setCompared] = useState<RevisionSummary>();
  const [loadingPage, setLoadingPage] = useState(false);
  const [pageError, setPageError] = useState("");
  const read = useRef<AbortController | null>(null);
  const base = `/content/${article.content_id}/revisions`;
  const sameSelection = selected && compared && String(selected.revision) === String(compared.revision);
  const first = useRevision(base, selected?.revision);
  const second = useRevision(base, sameSelection ? undefined : compared?.revision);
  const comparison = compared ? (sameSelection ? first.detail : second.detail) : article;
  const selectedImage = referenceID(first.detail?.featured_image_version_id ?? "");
  const comparedImage = referenceID(comparison?.featured_image_version_id ?? "");
  const media = useReferenceSummaries("media", referenceScope, [selectedImage, comparedImage]);
  const imageName = (id: string) => {
    if (!id) return "None";
    const summary = media.lookup(id);
    if (typeof summary === "object") return summary.label;
    if (summary === undefined) return "Loading image…";
    return <>{summary === "failed" ? "Could not load image details" : "Image unavailable"} · <code>{id}</code></>;
  };

  async function load(cursor?: number) {
    read.current?.abort();
    const request = new AbortController();
    read.current = request;
    setLoadingPage(true); setPageError("");
    try {
      const result = await api<RevisionPage>(cursor === undefined ? base : `${base}?before=${String(cursor)}`,
        "GET", undefined, undefined, request.signal);
      if (!request.signal.aborted) setPage(previous => cursor === undefined ? result :
        {items: [...previous.items, ...result.items], next: result.next});
    } catch (error) { if (!request.signal.aborted) setPageError(errorText(error)); }
    finally { if (!request.signal.aborted) setLoadingPage(false); }
  }
  useEffect(() => {
    setPage({items: []});
    void load();
    return () => read.current?.abort();
  }, [base, article.draft_revision]);

  // Refreshing after a save may replace paginated summaries. Keep both choices
  // in the menus until the editor picks new ones.
  const revisions = new Map(page.items.map(item => [String(item.revision), item]));
  for (const item of [selected, compared]) if (item && !revisions.has(String(item.revision))) revisions.set(String(item.revision), item);
  const options = [...revisions].map(([id, item]) => <option key={id} value={id}>
    Revision {id} · {item.title || "Untitled article"} · {new Date(item.created_at).toLocaleString()}
  </option>);
  const firstLabel = compared ? "Selected revision" : "Compare with saved draft";
  const secondLabel = compared ? "Comparison" : "Saved draft";
  const restoreTargets = compared && !sameSelection ? [first.detail, second.detail] : [first.detail];
  return <>
      {pageError && <div className="ps-notice">
        <p role="alert">{pageError}</p>
        <button type="button" onClick={() => void load(page.next)}>Retry revision history</button>
      </div>}
      {loadingPage && <p role="status">Loading revision history…</p>}
      <div className="ps-revision-selectors"><label>{firstLabel}<select aria-label={firstLabel} value={selected ? String(selected.revision) : ""}
        onChange={event => setSelected(revisions.get(event.target.value))}>
        <option value="">Select a revision</option>{options}
      </select></label>
      <label>Compare against<select aria-label="Compare against" value={compared ? String(compared.revision) : ""}
        onChange={event => setCompared(revisions.get(event.target.value))}>
        <option value="">Saved draft</option>{options}
      </select></label>
      {page.next !== undefined && !pageError &&
        <button type="button" disabled={loadingPage} onClick={() => void load(page.next)}>Older revisions</button>}
      </div>
      {first.loading && <p role="status">Loading selected revision…</p>}
      {second.loading && <p role="status">Loading comparison revision…</p>}
      {first.error && <div className="ps-notice">
        <p role="alert">{first.error}</p>
        <button type="button" onClick={first.retry}>Retry selected revision</button>
      </div>}
      {second.error && <div className="ps-notice">
        <p role="alert">Could not load comparison revision. {second.error}</p>
        <button type="button" onClick={second.retry}>Retry comparison revision</button>
      </div>}
      {first.detail && comparison && <div>
        <dl>
          <div><dt>Selected title</dt><dd>{first.detail.title || "Untitled article"}</dd></div>
          <div><dt>{secondLabel} title</dt><dd>{comparison.title || "Untitled article"}</dd></div>
          {(first.detail.wordpress_attribution?.author_id || comparison.wordpress_attribution?.author_id) && <>
            <div><dt>Selected mapped author ID</dt><dd>{first.detail.wordpress_attribution?.author_id ?? "Unmapped"}</dd></div>
            <div><dt>{secondLabel} mapped author ID</dt><dd>{comparison.wordpress_attribution?.author_id ?? "Unmapped"}</dd></div>
          </>}
          {(first.detail.wordpress_attribution?.published_at || comparison.wordpress_attribution?.published_at) && <>
            <div><dt>Selected WordPress publication date</dt><dd>{first.detail.wordpress_attribution?.published_at ?? "Unavailable"}</dd></div>
            <div><dt>{secondLabel} WordPress publication date</dt><dd>{comparison.wordpress_attribution?.published_at ?? "Unavailable"}</dd></div>
          </>}
          <div><dt>Selected slug</dt><dd>{first.detail.slug || "None"}</dd></div>
          <div><dt>{secondLabel} slug</dt><dd>{comparison.slug || "None"}</dd></div>
          <div><dt>Selected layout</dt><dd>{layoutName(first.detail.layout_key)}</dd></div>
          <div><dt>{secondLabel} layout</dt><dd>{layoutName(comparison.layout_key)}</dd></div>
          <div><dt>Selected featured image</dt><dd>{imageName(selectedImage)}</dd></div>
          <div><dt>{secondLabel} featured image</dt><dd>{imageName(comparedImage)}</dd></div>
          <div><dt>Selected schema version</dt><dd>{String(first.detail.schema_version)}</dd></div>
          <div><dt>{compared ? "Comparison schema version" : "Saved schema version"}</dt><dd>{String(comparison.schema_version)}</dd></div>
        </dl>
        {media.failed && <button type="button" onClick={media.retry}>Retry revision image details</button>}
        <CompareJSON label="Article body" earlier={first.detail.body} other={comparison.body} historical={!!compared} />
        <CompareJSON label="Custom field values" earlier={first.detail.values ?? []} other={comparison.values ?? []} historical={!!compared} />
        {(first.detail.module_overrides || comparison.module_overrides) && <CompareJSON label="Module projection overrides"
          earlier={first.detail.module_overrides ?? {}} other={comparison.module_overrides ?? {}} historical={!!compared} />}
        {canRestore && restoreTargets.map(detail => detail && String(detail.revision) !== String(article.draft_revision) &&
          <button type="button" key={String(detail.revision)} disabled={blocked} onClick={() => restore(detail.revision)}>
            Restore revision {String(detail.revision)} as new draft
          </button>)}
      </div>}
  </>;
}

function CompareJSON({label, earlier, other, historical}: {label: string; earlier: unknown; other: unknown; historical: boolean}) {
  const [open, setOpen] = useState(false);
  const matches = useMemo(() => sameJSON(earlier, other), [earlier, other]);
  const earlierText = useMemo(() => open ? writeJSON(earlier, true) : "", [open, earlier]);
  const otherText = useMemo(() => open ? writeJSON(other, true) : "", [open, other]);
  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{label} · {matches ? (historical ? "Matches comparison revision" : "Matches saved draft") : "Changed"}</summary>
    {open && <div className="ps-form-row">
      <label>Selected revision<textarea aria-label={`${label}, selected revision`} className="ps-code" readOnly value={earlierText} /></label>
      <label>{historical ? "Comparison revision" : "Saved draft"}<textarea aria-label={`${label}, ${historical ? "comparison revision" : "saved draft"}`} className="ps-code" readOnly value={otherText} /></label>
    </div>}
  </details>;
}

function sameJSON(left: unknown, right: unknown): boolean {
  if (left === right) return true;
  if (!left || !right || typeof left !== "object" || typeof right !== "object" ||
    Object.getPrototypeOf(left) !== Object.getPrototypeOf(right)) return false;
  // Database engines may reorder JSON object keys. Compare by key so a change
  // in row or block position (an array index) still counts as an editorial change.
  // Exact numbers are compared through their preserved literal on the same prototype.
  const keys = Object.keys(left);
  const otherKeys = Object.keys(right);
  const earlier = left as Record<string, unknown>;
  const other = right as Record<string, unknown>;
  return keys.length === otherKeys.length && keys.every(key => Object.hasOwn(other, key) && sameJSON(earlier[key], other[key]));
}
