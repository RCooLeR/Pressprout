import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import {ReferencePicker, useReferenceSummaries} from "./reference-picker";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {formatDeskDateTime} from "./desk-time";

const screenMessages = defineMessages("reference-usage#screen", [
  "Where used",
  "Reference usage",
  "Revision selection",
  "Loading usage…",
  "Retry usage",
  "No references in this revision selection.",
  "Untitled article",
  "{locale} · Revision {revision}",
  "Field",
  "Featured image",
  "Block",
  "Pinned section revision {target_revision}",
  "Originating section",
  "Open originating section",
  "· Revision {revision}",
  "Public route",
  "Preview replacement",
  "Replace this occurrence",
  "Saved draft revision {revision}.",
  "Open draft for review",
  "Load more usage",
  "Read-only replacement preview",
  "Proposed reference change",
  "Revision",
  "Draft revision",
  "Pin advances from revision {target_revision} to {revision}.",
  "Proposed replacement: {name}.",
  "Replace this occurrence with {name}.",
  "This saves a draft of the originating section. After approval, advance the selected pin at each level of the section chain.",
  "Alt text retained · {alt}",
  "Caption retained · {caption}",
  "Decorative image setting retained.",
  "Original public rendition: {kind} · {size}",
  "Approval needed",
  "Replacement public rendition: {kind} · {size}",
  "Public rendition: {kind} · {width} × {height} px",
  "Prepare a public rendition ({kind}) to show this image on a public page.",
  "Download packages and grants stay bound to their original versions.",
  "Read-only preview.",
  "Save this change as a new draft for review and publication.",
  "Preview change",
  "Save changed draft",
  "Close preview",
  "Close change",
  "Current drafts",
  "Earlier revisions",
  "Scheduled revisions",
  "Public revisions",
  "Advance this pin to revision {revision}",
  "Replacement version",
  "Inline image",
  "Gallery image",
  "Publish",
  "Withdraw",
]);


interface SectionOrigin {content_id: string; revision: number; block_id: string}

interface Use {
  content_id: string;
  revision: number;
  ordinal: number;
  title: string;
  locale: string;
  location: string;
  field_key?: string;
  route?: string;
  action?: string;
  due_at?: string;
  target_revision?: number;
  section?: SectionOrigin;
}
interface UsagePage {items: Use[]; next?: string}
type ChangeTarget = {kind: "media"; id: string} | {kind: "article"; id: string; revision: number};
export const usageStages = {
  draft: "Current drafts", scheduled: "Scheduled revisions", public: "Public revisions",
} as const;
const renditionKinds = {featured: "Featured image", inline: "Inline image", gallery: "Gallery image"} as const;
export type UsageStage = keyof typeof usageStages;
type PreviewTarget = {kind: "media-preview"; id: string; scope: UsageStage};

export function ReferenceUsage({endpoint, onOpen, initiallyOpen = false, change, stage, previewMedia, summaryLabel}: {
  endpoint: string; onOpen: (id: string) => void; initiallyOpen?: boolean; change?: ChangeTarget;
  stage?: UsageStage; previewMedia?: string; summaryLabel?: string;
}) {
  const t = useMessages(screenMessages);
  const [open, setOpen] = useState(initiallyOpen);
  return <details open={open} onToggle={event => setOpen(event.currentTarget.open)}>
    <summary aria-label={summaryLabel}>{t("Where used")}</summary>
    {open && <UsageResults key={`${endpoint}:${stage ?? "all"}`} endpoint={endpoint} onOpen={onOpen} change={change} stage={stage}
      previewMedia={previewMedia}/>}
  </details>;
}

function UsageResults({endpoint, onOpen, change, stage, previewMedia}: {
  endpoint: string; onOpen: (id: string) => void; change?: ChangeTarget; stage?: UsageStage; previewMedia?: string;
}) {
  const t = useMessages(screenMessages);
  const {locale} = useDeskLanguage();
  const [selectedStage, setSelectedStage] = useState<UsageStage | "history">("draft");
  const scope = stage ?? selectedStage;
  const target: ChangeTarget | PreviewTarget | undefined = (scope === "draft" ? change : undefined) ??
    (previewMedia && scope !== "history" ? {kind:"media-preview", id:previewMedia, scope} : undefined);
  const [after, setAfter] = useState("");
  const [page, setPage] = useState<UsagePage>({items:[]});
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [retry, setRetry] = useState(0);
  const [selection, setSelection] = useState<Use>();
  const [saved, setSaved] = useState<{id: string; revision: number}>();
  useEffect(() => {
    const abort = new AbortController();
    const query = new URLSearchParams({scope});
    if (after) query.set("after", after);
    api<UsagePage>(`${endpoint}?${query}`, "GET", undefined, undefined, abort.signal).then(result => {
      if (abort.signal.aborted) return;
      setPage(previous => after ? {...result, items:[...previous.items, ...result.items]} : result);
    }).catch(error => {
      if (!abort.signal.aborted) setProblem(errorText(error));
    }).finally(() => { if (!abort.signal.aborted) setPending(false); });
    return () => abort.abort();
  }, [endpoint, scope, after, retry]);
  return <section aria-label={t("Reference usage")}>
    {stage ? <p>{t(usageStages[stage])}</p> : <label>{t("Revision selection")}<select aria-label={t("Revision selection")} value={scope} onChange={event => {
      setSelectedStage(event.target.value as UsageStage | "history"); setAfter(""); setPage({items:[]}); setPending(true); setProblem(""); setSelection(undefined);
    }}>
      {Object.entries(usageStages).map(([value, label]) => <option key={value} value={value}>{t(label)}</option>)}
      <option value="history">{t("Earlier revisions")}</option>
    </select></label>}
    {pending && <p role="status">{t("Loading usage…")}</p>}
    {problem && <div className="ps-notice"><p role="alert">{problem}</p>
      <button type="button" onClick={() => {setProblem(""); setPending(true); setRetry(value => value + 1);}}>{t("Retry usage")}</button>
    </div>}
    {!pending && !problem && !page.items.length && <p role="status">{t("No references in this revision selection.")}</p>}
    <ul className="ps-list">{page.items.map(use => <li key={`${use.content_id}:${use.revision}:${use.ordinal}`}>
      <button type="button" className="ps-quiet" onClick={() => onOpen(use.content_id)}>{use.title || t("Untitled article")}</button>
      <span className="ps-muted"> {t("{locale} · Revision {revision}", {locale: use.locale, revision: String(use.revision)})}</span>
      {/* The internal location (fields/<id>/…) stays in the tooltip for support; the line names the place. */}
      <p title={use.location}>{use.field_key ? <>{t("Field")} <code>{use.field_key}</code></> : use.location === "featured" ? t("Featured image") : t("Block")}</p>
      {use.target_revision && <p className="ps-muted">{t("Pinned section revision {target_revision}", {target_revision: String(use.target_revision)})}</p>}
      {use.section && <p>{stage ? t("Originating section") : <button type="button" className="ps-quiet" onClick={() => onOpen(use.section!.content_id)}>{t("Open originating section")}</button>} {t("· Revision {revision}", {revision: String(use.section.revision)})}</p>}
      {use.route && <p className="ps-muted">{t("Public route")} <code>{use.route}</code></p>}
      {use.due_at && <p className="ps-muted">{use.action === "publish" ? t("Publish") : use.action === "withdraw" ? t("Withdraw") : <code>{use.action}</code>} · <time dateTime={use.due_at}>{formatDeskDateTime(use.due_at, locale)}</time></p>}
      {target && (target.kind !== "article" || (!!use.target_revision && use.target_revision < target.revision)) &&
        <button type="button" onClick={() => {setSelection(use);setSaved(undefined);}}>
          {target.kind === "article" ? t("Advance this pin to revision {revision}", {revision: target.revision}) :
            target.kind === "media-preview" ? t("Preview replacement") : t("Replace this occurrence")}
        </button>}
    </li>)}</ul>
    {selection && target && <ReferenceChangeForm
      key={`${selection.content_id}:${selection.revision}:${selection.ordinal}:${target.kind}:${target.kind === "article" ? target.revision : target.id}`}
      use={selection} target={target} close={() => setSelection(undefined)} applied={(id, revision) => {
        setSaved({id, revision}); setSelection(undefined); setAfter(""); setPage({items:[]});
        setPending(true); setProblem(""); setRetry(value => value + 1);
      }}/>}
    {saved && <p role="status">{t("Saved draft revision {revision}.", {revision: String(saved.revision)})} <button type="button" onClick={() => onOpen(saved.id)}>{t("Open draft for review")}</button></p>}
    {page.next && <button type="button" disabled={pending || !!problem} onClick={() => {setPending(true); setAfter(page.next!);}}>{t("Load more usage")}</button>}
  </section>;
}

interface ChangePreview {
  version: number; location: string; alt?: string; caption?: string; decorative?: boolean; replacement_name?: string;
  rendition_kind?: string; rendition_width?: number; rendition_height?: number;
  original_rendition_width?: number; original_rendition_height?: number;
  section?: SectionOrigin;
}

function ReferenceChangeForm({use, target, close, applied}: {
  use: Use; target: ChangeTarget | PreviewTarget; close: () => void; applied: (id: string, revision: number) => void;
}) {
  const t = useMessages(screenMessages);
  const [replacement, setReplacement] = useState("");
  const [preview, setPreview] = useState<ChangePreview>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const summaries = useReferenceSummaries("media", target.id, [replacement]);
  const summary = summaries.lookup(replacement);
  const previewOnly = target.kind === "media-preview";
  const renditionKind = preview?.rendition_kind ?? "";
  const renditionLabel = Object.hasOwn(renditionKinds, renditionKind)
    ? t(renditionKinds[renditionKind as keyof typeof renditionKinds]) : renditionKind;
  const endpoint = `/content/${use.content_id}/reference-change`;
  const occurrence = {target_id:target.id, source_revision:use.revision, ordinal:use.ordinal};
  const change = {...occurrence, kind:target.kind,
    ...(target.kind === "article" ? {section_revision:target.revision} : {replacement_id:replacement})};
  const plan = async () => {
    setBusy(true); setProblem("");
    try {
      const result = previewOnly
        ? await api<ChangePreview>(`/content/${use.content_id}/media-replacement-preview`, "POST",
          {...occurrence, scope:target.scope, replacement_id:replacement})
        : await api<ChangePreview>(`${endpoint}/preview`, "POST", change);
      setPreview(result);
    }
    catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  };
  const apply = async () => {
    if (!preview || previewOnly) return;
    setBusy(true); setProblem("");
    try {
      const result = await api<{content_id:string; draft_revision:number}>(`${endpoint}/apply`, "POST", change, preview.version);
      applied(result.content_id, result.draft_revision);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  };
  return <section className="ps-notice" aria-label={previewOnly ? t("Read-only replacement preview") : t("Proposed reference change")}>
    <h3>{use.title || t("Untitled article")} · {use.locale}</h3>
    <p>{previewOnly ? t("Revision") : t("Draft revision")} {String(use.revision)} · <code>{use.location}</code></p>
    {target.kind !== "article" && <ReferencePicker kind={use.location.startsWith("fields/") ? "file" : "image"}
      label={t("Replacement version")} value={replacement} disabled={busy} autoOpen loading={!!replacement && !summary}
      summary={typeof summary === "object" ? summary : undefined} loadFailed={summary === "failed"}
      onChange={id => {setReplacement(id ?? ""); setPreview(undefined); setProblem("");}}/>}
    {preview && <div>
      {target.kind === "article" ? <p>{t("Pin advances from revision {target_revision} to {revision}.", {target_revision: String(use.target_revision), revision: String(target.revision)})}</p> :
        <p>{previewOnly ? t("Proposed replacement: {name}.", {name: preview.replacement_name ?? ""}) :
          t("Replace this occurrence with {name}.", {name: preview.replacement_name ?? ""})} <code>{replacement}</code></p>}
      {preview.section && !previewOnly && <p>{t("This saves a draft of the originating section. After approval, advance the selected pin at each level of the section chain.")}</p>}
      {preview.alt && <p>{t("Alt text retained · {alt}", {alt: preview.alt})}</p>}
      {preview.caption && <p>{t("Caption retained · {caption}", {caption: preview.caption})}</p>}
      {preview.decorative && <p>{t("Decorative image setting retained.")}</p>}
      {preview.rendition_kind && previewOnly && <>
        <p>{t("Original public rendition: {kind} · {size}", {kind: renditionLabel, size: preview.original_rendition_width && preview.original_rendition_height
          ? `${preview.original_rendition_width} × ${preview.original_rendition_height} px` : t("Approval needed")})}</p>
        <p>{t("Replacement public rendition: {kind} · {size}", {kind: renditionLabel, size: preview.rendition_width && preview.rendition_height
          ? `${preview.rendition_width} × ${preview.rendition_height} px` : t("Approval needed")})}</p>
      </>}
      {preview.rendition_kind && !previewOnly && (preview.rendition_width && preview.rendition_height
        ? <p>{t("Public rendition: {kind} · {width} × {height} px", {kind: renditionLabel, width: preview.rendition_width, height: preview.rendition_height})}</p>
        : <p>{t("Prepare a public rendition ({kind}) to show this image on a public page.", {kind: renditionLabel})}</p>)}
      {target.kind !== "article" && <p>{t("Download packages and grants stay bound to their original versions.")}</p>}
      <p>{previewOnly ? t("Read-only preview.") : t("Save this change as a new draft for review and publication.")}</p>
    </div>}
    {problem && <p role="alert">{problem}</p>}
    <div className="ps-actions">
      {!preview && <button type="button" disabled={busy || (target.kind !== "article" && (!replacement || replacement === target.id))}
        onClick={() => void plan()}>{t("Preview change")}</button>}
      {preview && !previewOnly && <button type="button" disabled={busy} onClick={() => void apply()}>{t("Save changed draft")}</button>}
      <button type="button" disabled={busy} onClick={close}>{previewOnly ? t("Close preview") : t("Close change")}</button>
    </div>
  </section>;
}
