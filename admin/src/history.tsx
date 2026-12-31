import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {Fragment, useEffect, useMemo, useRef, useState} from "react";
import type {ReactElement} from "react";
import {api, errorText, writeJSON} from "./api";
import type {Article, Field, WordPressAttribution} from "./api";
import {referenceID, useReferenceSummaries} from "./reference-picker";
import {blockText, object} from "./features/editor/blocks/block-model";
import {formatDeskDateTime} from "./desk-time";

const messages = defineMessages("history", [
  "Revision history",
  "Selected historical shared edition",
  "Comparison historical shared edition",
  "Saved draft shared edition",
  "The shared editions differ.",
  "Text changes from the selected revision",
  "Custom field changes from the selected revision",
  "Block {number}",
  "Removed",
  "Added",
  "None",
  "Loading image…",
  "Could not load image details",
  "Image unavailable",
  "Untitled article",
  "Revision {revision} · {title} · {date}",
  "Revision {revision} · {title} · {date} · {actor}",
  "{agent}, on behalf of {editor}",
  "{agent}, on behalf of a removed account",
  "Selected revision",
  "Compare with saved draft",
  "Saved draft",
  "Could not load revision history.",
  "Retry revision history",
  "Loading revision history…",
  "Select a revision",
  "Compare against",
  "Older revisions",
  "Loading selected revision…",
  "Loading comparison revision…",
  "Could not load selected revision.",
  "Retry selected revision",
  "Could not load comparison revision.",
  "Retry comparison revision",
  "Selected title",
  "Comparison title",
  "Saved draft title",
  "Selected mapped author ID",
  "Comparison mapped author ID",
  "Saved draft mapped author ID",
  "Unmapped",
  "Selected WordPress publication date",
  "Comparison WordPress publication date",
  "Saved draft WordPress publication date",
  "Unavailable",
  "Selected slug",
  "Comparison slug",
  "Saved draft slug",
  "Selected layout",
  "Comparison layout",
  "Saved draft layout",
  "Selected featured image",
  "Comparison featured image",
  "Saved draft featured image",
  "Selected schema version",
  "Comparison schema version",
  "Saved schema version",
  "Retry revision image details",
  "Article body",
  "Assigned term IDs",
  "Revision {revision} cannot be restored because a reusable block was permanently deleted.",
  "Custom field values",
  "Module projection overrides",
  "Restore revision {revision} as new draft",
  "Matches comparison revision",
  "Matches saved draft",
  "Changed",
  "Comparison revision",
  "{label}, selected revision",
  "{label}, comparison revision",
  "{label}, saved draft",
  "Unchanged details"
]);

interface RevisionSummary {
  revision: number;
  schema_version: number;
  title: string;
  created_at: string;
  shared_edition_id?: string;
  featured_image_version_id?: string | null;
  /** The account that saved the revision; absent once the account is erased. */
  editor?: string;
  /** The agent that saved it for the editor, shown as "Claude, on behalf of Olena". */
  agent_name?: string;
}

interface Revision extends RevisionSummary {
  wordpress_attribution?: WordPressAttribution;
  content_id: string;
  slug: string;
  body: unknown;
  values: unknown;
  term_ids?: string[] | null;
  purged_section?: boolean;
  layout_key?: string;
  module_overrides?: Record<string, number>;
}

interface RevisionPage {items: RevisionSummary[]; next?: number;}

interface HistoryProps {
  article: Article; fields?: readonly Field[]; blocked: boolean; canRestore: boolean; layoutName: (key?: string) => string; restore: (revision: number) => void;
  referenceScope: string;
}

// The Revisions box is itself collapsible, so the history sits in it directly.
export function History(props: HistoryProps) {
  return <RevisionComparison key={props.article.content_id} {...props} />;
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

function RevisionComparison({article, fields, blocked, canRestore, layoutName, referenceScope, restore}: HistoryProps) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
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
    if (!id) return t("None");
    const summary = media.lookup(id);
    if (typeof summary === "object") return summary.label;
    if (summary === undefined) return t("Loading image…");
    return <>{summary === "failed" ? t("Could not load image details") : t("Image unavailable")} · <code>{id}</code></>;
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
  const actor = (item: RevisionSummary) => item.agent_name
    ? (item.editor ? t("{agent}, on behalf of {editor}", {agent: item.agent_name, editor: item.editor}) : t("{agent}, on behalf of a removed account", {agent: item.agent_name}))
    : item.editor ?? "";
  const options = [...revisions].map(([id, item]) => <option key={id} value={id}>
    {actor(item)
      ? t("Revision {revision} · {title} · {date} · {actor}", {revision: id, title: item.title || t("Untitled article"), date: formatDeskDateTime(item.created_at, locale), actor: actor(item)})
      : t("Revision {revision} · {title} · {date}", {revision: id, title: item.title || t("Untitled article"), date: formatDeskDateTime(item.created_at, locale)})}
  </option>);
  const firstLabel = compared ? t("Selected revision") : t("Compare with saved draft");
  const restoreTargets = compared && !sameSelection ? [first.detail, second.detail] : [first.detail];
  return <>
      {pageError && <div className="ps-notice">
        <p role="alert">{t("Could not load revision history.")} <span lang="en">{pageError}</span></p>
        <button type="button" onClick={() => void load(page.next)}>{t("Retry revision history")}</button>
      </div>}
      {loadingPage && <p role="status">{t("Loading revision history…")}</p>}
      <div className="ps-revision-selectors"><label>{firstLabel}<select aria-label={firstLabel} value={selected ? String(selected.revision) : ""}
        onChange={event => setSelected(revisions.get(event.target.value))}>
        <option value="">{t("Select a revision")}</option>{options}
      </select></label>
      <label>{t("Compare against")}<select aria-label={t("Compare against")} value={compared ? String(compared.revision) : ""}
        onChange={event => setCompared(revisions.get(event.target.value))}>
        <option value="">{t("Saved draft")}</option>{options}
      </select></label>
      {page.next !== undefined && !pageError &&
        <button type="button" disabled={loadingPage} onClick={() => void load(page.next)}>{t("Older revisions")}</button>}
      </div>
      {first.loading && <p role="status">{t("Loading selected revision…")}</p>}
      {second.loading && <p role="status">{t("Loading comparison revision…")}</p>}
      {first.error && <div className="ps-notice">
        <p role="alert">{t("Could not load selected revision.")} <span lang="en">{first.error}</span></p>
        <button type="button" onClick={first.retry}>{t("Retry selected revision")}</button>
      </div>}
      {second.error && <div className="ps-notice">
        <p role="alert">{t("Could not load comparison revision.")} <span lang="en">{second.error}</span></p>
        <button type="button" onClick={second.retry}>{t("Retry comparison revision")}</button>
      </div>}
      {first.detail && comparison && (() => {
        const earlierTerms = [...(first.detail.term_ids ?? [])].sort();
        const otherTerms = [...(comparison.term_ids ?? [])].sort();
        const meta = classifyRevisionMetadata(first.detail, comparison, selectedImage, comparedImage);
        const rows: Record<MetadataKey, ReactElement> = {
          title: <>
            <div><dt>{t("Selected title")}</dt><dd>{first.detail.title || t("Untitled article")}</dd></div>
            <div><dt>{t(compared ? "Comparison title" : "Saved draft title")}</dt><dd>{comparison.title || t("Untitled article")}</dd></div>
          </>,
          wpAuthor: <>
            <div><dt>{t("Selected mapped author ID")}</dt><dd>{first.detail.wordpress_attribution?.author_id ?? t("Unmapped")}</dd></div>
            <div><dt>{t(compared ? "Comparison mapped author ID" : "Saved draft mapped author ID")}</dt><dd>{comparison.wordpress_attribution?.author_id ?? t("Unmapped")}</dd></div>
          </>,
          wpPublished: <>
            <div><dt>{t("Selected WordPress publication date")}</dt><dd>{first.detail.wordpress_attribution?.published_at ?? t("Unavailable")}</dd></div>
            <div><dt>{t(compared ? "Comparison WordPress publication date" : "Saved draft WordPress publication date")}</dt><dd>{comparison.wordpress_attribution?.published_at ?? t("Unavailable")}</dd></div>
          </>,
          slug: <>
            <div><dt>{t("Selected slug")}</dt><dd>{first.detail.slug || t("None")}</dd></div>
            <div><dt>{t(compared ? "Comparison slug" : "Saved draft slug")}</dt><dd>{comparison.slug || t("None")}</dd></div>
          </>,
          layout: <>
            <div><dt>{t("Selected layout")}</dt><dd>{layoutName(first.detail.layout_key)}</dd></div>
            <div><dt>{t(compared ? "Comparison layout" : "Saved draft layout")}</dt><dd>{layoutName(comparison.layout_key)}</dd></div>
          </>,
          featuredImage: <>
            <div><dt>{t("Selected featured image")}</dt><dd>{imageName(selectedImage)}</dd></div>
            <div><dt>{t(compared ? "Comparison featured image" : "Saved draft featured image")}</dt><dd>{imageName(comparedImage)}</dd></div>
          </>,
          sharedEdition: <>
            <div><dt>{t("Selected historical shared edition")}</dt><dd>{first.detail.shared_edition_id ?? t("None")}</dd></div>
            <div><dt>{t(compared ? "Comparison historical shared edition" : "Saved draft shared edition")}</dt>
              <dd>{comparison.shared_edition_id ?? t("None")}{first.detail.shared_edition_id !== comparison.shared_edition_id &&
                <> · <strong>{t("The shared editions differ.")}</strong></>}</dd></div>
          </>,
          schemaVersion: <>
            <div><dt>{t("Selected schema version")}</dt><dd>{String(first.detail.schema_version)}</dd></div>
            <div><dt>{compared ? t("Comparison schema version") : t("Saved schema version")}</dt><dd>{String(comparison.schema_version)}</dd></div>
          </>,
        };
        const termsChanged = !sameJSON(earlierTerms, otherTerms);
        return <div>
          <BodyChanges earlier={first.detail.body} other={comparison.body}/>
          <FieldChanges earlier={first.detail.values} other={comparison.values} fields={fields}/>
          {meta.changed.length > 0 && <dl>{meta.changed.map(key => <Fragment key={key}>{rows[key]}</Fragment>)}</dl>}
          {termsChanged && <CompareJSON label={t("Assigned term IDs")} earlier={earlierTerms} other={otherTerms} historical={!!compared} />}
          {(meta.unchanged.length > 0 || !termsChanged) && <details className="ps-history-unchanged">
            <summary>{t("Unchanged details")}</summary>
            {meta.unchanged.length > 0 && <dl>{meta.unchanged.map(key => <Fragment key={key}>{rows[key]}</Fragment>)}</dl>}
            {!termsChanged && <CompareJSON label={t("Assigned term IDs")} earlier={earlierTerms} other={otherTerms} historical={!!compared} />}
          </details>}
          {media.failed && <button type="button" onClick={media.retry}>{t("Retry revision image details")}</button>}
          <CompareJSON label={t("Article body")} earlier={first.detail.body} other={comparison.body} historical={!!compared} />
          <CompareJSON label={t("Custom field values")} earlier={first.detail.values ?? []} other={comparison.values ?? []} historical={!!compared} />
          {(first.detail.module_overrides || comparison.module_overrides) && <CompareJSON label={t("Module projection overrides")}
            earlier={first.detail.module_overrides ?? {}} other={comparison.module_overrides ?? {}} historical={!!compared} />}
          {restoreTargets.map(detail => detail?.purged_section && <p key={String(detail.revision)} role="alert">
            {t("Revision {revision} cannot be restored because a reusable block was permanently deleted.", {revision: String(detail.revision)})}
          </p>)}
          {canRestore && restoreTargets.map(detail => detail && !detail.purged_section && String(detail.revision) !== String(article.draft_revision) &&
            <button type="button" key={String(detail.revision)} disabled={blocked} onClick={() => restore(detail.revision)}>
              {t("Restore revision {revision} as new draft", {revision: String(detail.revision)})}
            </button>)}
        </div>;
      })()}
  </>;
}

export type MetadataKey = "title" | "wpAuthor" | "wpPublished" | "slug" | "layout" | "featuredImage" | "sharedEdition" | "schemaVersion";

export function classifyRevisionMetadata(
  earlier: Pick<Revision, "title" | "slug" | "layout_key" | "shared_edition_id" | "schema_version" | "wordpress_attribution">,
  other: Pick<Article, "title" | "slug" | "layout_key" | "shared_edition_id" | "schema_version" | "wordpress_attribution">,
  selectedImage: string,
  comparedImage: string,
): {changed: MetadataKey[]; unchanged: MetadataKey[]} {
  const changed: MetadataKey[] = [];
  const unchanged: MetadataKey[] = [];
  const add = (key: MetadataKey, differs: boolean) => { (differs ? changed : unchanged).push(key); };
  add("title", (earlier.title || "") !== (other.title || ""));
  if (earlier.wordpress_attribution?.author_id || other.wordpress_attribution?.author_id) {
    add("wpAuthor", (earlier.wordpress_attribution?.author_id ?? "") !== (other.wordpress_attribution?.author_id ?? ""));
  }
  if (earlier.wordpress_attribution?.published_at || other.wordpress_attribution?.published_at) {
    add("wpPublished", (earlier.wordpress_attribution?.published_at ?? "") !== (other.wordpress_attribution?.published_at ?? ""));
  }
  add("slug", (earlier.slug || "") !== (other.slug || ""));
  add("layout", (earlier.layout_key ?? "") !== (other.layout_key ?? ""));
  add("featuredImage", selectedImage !== comparedImage);
  if (earlier.shared_edition_id || other.shared_edition_id) {
    add("sharedEdition", (earlier.shared_edition_id ?? "") !== (other.shared_edition_id ?? ""));
  }
  add("schemaVersion", String(earlier.schema_version) !== String(other.schema_version));
  return {changed, unchanged};
}

function textBlocks(body: unknown) {
  const result = new Map<string, {number: number; text: string}>();
  const blocks = object(body)?.blocks;
  if (Array.isArray(blocks)) blocks.forEach((value, index) => {
    const block = object(value);
    if (!block || typeof block.id !== "string") return;
    const kind = block.type === "core.paragraph" ? "paragraph" : block.type === "core.heading" ? "heading" :
      block.type === "core.rich-text" ? "rich-text" : undefined;
    if (kind) result.set(block.id, {number:index + 1, text:blockText(block, kind)});
  });
  return result;
}

// Trim unchanged words independently per block. This keeps the comparison
// linear even for a single long paragraph and preserves punctuation.
function changedText(earlier: string, other: string) {
  const words = (value: string) => value.match(/[\p{L}\p{M}\p{N}]+|\s+|[^\s]/gu) ?? [];
  const left = words(earlier), right = words(other);
  let start = 0, end = 0;
  const limit = Math.min(left.length, right.length);
  while (start < limit && left[start] === right[start]) start++;
  while (start + end < limit && left[left.length - end - 1] === right[right.length - end - 1]) end++;
  return {removed:left.slice(start, left.length - end).join(""), added:right.slice(start, right.length - end).join("")};
}

function BodyChanges({earlier, other}: {earlier: unknown; other: unknown}) {
  const t = useMessages(messages);
  const changes = useMemo(() => {
    const before = textBlocks(earlier), after = textBlocks(other);
    return [...new Set([...before.keys(), ...after.keys()])].flatMap(id => {
      const left = before.get(id), right = after.get(id);
      if (left?.text === right?.text) return [];
      const diff = changedText(left?.text ?? "", right?.text ?? "");
      return diff.removed || diff.added ? [{id, number:right?.number ?? left?.number, ...diff}] : [];
    });
  }, [earlier, other]);
  if (!changes.length) return null;
  return <section>
    <h3>{t("Text changes from the selected revision")}</h3>
    {changes.map(change => <details key={change.id}>
      <summary>{t("Block {number}", {number:String(change.number)})}</summary>
      {change.removed && <p><strong>{t("Removed")}</strong> <del>{change.removed}</del></p>}
      {change.added && <p><strong>{t("Added")}</strong> <ins>{change.added}</ins></p>}
    </details>)}
  </section>;
}

interface StoredFieldValue {
  value_id?: string;
  field_id?: string;
  parent_value_id?: string;
  ordinal?: number;
  state?: string;
  kind?: string;
  layout?: string;
  text_value?: string;
  integer_value?: unknown;
  decimal_value?: string;
  boolean_value?: boolean;
  date_value?: string;
  instant_value?: string;
  reference_value?: string;
  json_value?: unknown;
  currency?: string;
}

function readableFieldValue(v: StoredFieldValue | undefined): string {
  if (!v || v.state === "null") return "";
  if (typeof v.text_value === "string") {
    return v.text_value.includes("<") && v.text_value.includes(">")
      ? v.text_value.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim()
      : v.text_value;
  }
  if (v.integer_value !== undefined) return String(v.integer_value);
  if (v.decimal_value !== undefined) return v.currency ? `${v.decimal_value} ${v.currency}` : String(v.decimal_value);
  if (typeof v.boolean_value === "boolean") return v.boolean_value ? "true" : "false";
  if (typeof v.date_value === "string") return v.date_value;
  if (typeof v.instant_value === "string") return v.instant_value;
  if (typeof v.reference_value === "string") return v.reference_value;
  if (v.json_value !== undefined) return writeJSON(v.json_value, false);
  return "";
}

function indexReadableFields(raw: unknown, fieldDefs: ReadonlyMap<string, Field>) {
  const list = Array.isArray(raw) ? raw as StoredFieldValue[] : [];
  const byValueID = new Map<string, StoredFieldValue>();
  const rowIndex = new Map<string, number>();
  const siblingCounts = new Map<string, number>();
  for (const v of list) {
    if (v?.value_id) byValueID.set(v.value_id, v);
    if (v?.state === "container" && v.value_id) {
      const bucket = `${v.parent_value_id ?? "root"}:${v.field_id ?? ""}`;
      const n = (siblingCounts.get(bucket) ?? 0) + 1;
      siblingCounts.set(bucket, n);
      rowIndex.set(v.value_id, n);
    }
  }
  const pathOf = (v: StoredFieldValue): string => {
    const parts: string[] = [];
    let cur: StoredFieldValue | undefined = v;
    const seen = new Set<string>();
    while (cur && parts.length < 10) {
      const def = cur.field_id ? fieldDefs.get(cur.field_id) : undefined;
      const base = def?.label || def?.key || cur.layout || cur.field_id?.slice(0, 8) || "Field";
      const idx = cur.state === "container" && cur.value_id ? rowIndex.get(cur.value_id) : undefined;
      parts.unshift(idx && idx > 1 ? `${base} #${idx}` : base);
      if (!cur.parent_value_id || seen.has(cur.parent_value_id)) break;
      seen.add(cur.parent_value_id);
      cur = byValueID.get(cur.parent_value_id);
    }
    return parts.join(" → ");
  };
  const out = new Map<string, {label: string; text: string}>();
  for (const v of list) {
    if (!v || v.state === "container" || !v.value_id) continue;
    out.set(v.value_id, {label: pathOf(v), text: readableFieldValue(v)});
  }
  return out;
}

export function diffReadableFields(earlier: unknown, other: unknown, fields?: readonly Field[]) {
  const fieldDefs = new Map((fields ?? []).map(f => [f.id, f]));
  const before = indexReadableFields(earlier, fieldDefs);
  const after = indexReadableFields(other, fieldDefs);
  return [...new Set([...before.keys(), ...after.keys()])].flatMap(id => {
    const left = before.get(id), right = after.get(id);
    if ((left?.text ?? "") === (right?.text ?? "")) return [];
    const diff = changedText(left?.text ?? "", right?.text ?? "");
    return diff.removed || diff.added ? [{id, label: right?.label ?? left?.label ?? id, ...diff}] : [];
  });
}

function FieldChanges({earlier, other, fields}: {earlier: unknown; other: unknown; fields?: readonly Field[]}) {
  const t = useMessages(messages);
  const changes = useMemo(() => diffReadableFields(earlier, other, fields), [earlier, other, fields]);
  if (!changes.length) return null;
  return <section>
    <h3>{t("Custom field changes from the selected revision")}</h3>
    {changes.map(change => <details key={change.id} open={changes.length <= 6}>
      <summary>{change.label}</summary>
      {change.removed && <p><strong>{t("Removed")}</strong> <del>{change.removed}</del></p>}
      {change.added && <p><strong>{t("Added")}</strong> <ins>{change.added}</ins></p>}
    </details>)}
  </section>;
}

function CompareJSON({label, earlier, other, historical}: {label: string; earlier: unknown; other: unknown; historical: boolean}) {
  const t = useMessages(messages);
  const [open, setOpen] = useState(false);
  const matches = useMemo(() => sameJSON(earlier, other), [earlier, other]);
  const earlierText = useMemo(() => open ? writeJSON(earlier, true) : "", [open, earlier]);
  const otherText = useMemo(() => open ? writeJSON(other, true) : "", [open, other]);
  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{label} · {matches ? (historical ? t("Matches comparison revision") : t("Matches saved draft")) : t("Changed")}</summary>
    {open && <div className="ps-form-row">
      <label>{t("Selected revision")}<textarea aria-label={t("{label}, selected revision", {label})} className="ps-code" lang="en" dir="ltr" readOnly value={earlierText} /></label>
      <label>{historical ? t("Comparison revision") : t("Saved draft")}<textarea aria-label={t(historical ? "{label}, comparison revision" : "{label}, saved draft", {label})} className="ps-code" lang="en" dir="ltr" readOnly value={otherText} /></label>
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
