import {useEffect, useMemo, useRef, useState} from "react";
import {blockText, excerpt, object} from "./features/editor/blocks/block-model";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {SiteLanguageSelect} from "./site-language-select";

const screenMessages = defineMessages("content-quality#screen", [
  "Queued for automatic check",
  "Automatic check in progress",
  "Automatic check will retry",
  "Missing image alternative text",
  "Broken internal link",
  "Overdue editorial review",
  "Translation needs an update",
  "Public address differs from baseline",
  "Needs recheck for revision {revision}",
  "{count} links unchecked",
  "{count} linked sections unchecked",
  "In a linked section",
  "Change assignment",
  "Assignee",
  "Unassigned",
  "Current assignee",
  "Save assignment",
  "More assignees",
  "Revision {revision} · {state}",
  "Finding state",
  "Open",
  "Resolved",
  "All",
  "Finding locale",
  "All accessible locales",
  "Quality rule",
  "All rules",
  "Assigned to me",
  "Refresh findings",
  "Loading quality findings…",
  "No quality findings match.",
  "Occurrence",
  "Checked revision {checked_revision}",
  "Owner:",
  "Open article",
  "More findings",
  "Content quality",
  "Quality findings",
  "Quality findings for this draft",
  "Draft findings",
  "Saved draft revision {draft_revision}",
  "Check saved draft",
  "Save the draft before checking it.",
  "Revision {revision} checked · {created} new · {reopened} reopened · {resolved} resolved",
]);

const rules = {
  missing_alt:"Missing image alternative text",
  broken_local_link:"Broken internal link",
  overdue_review:"Overdue editorial review",
  stale_translation:"Translation needs an update",
  url_baseline:"Public address differs from baseline",
} as const;

interface Finding {
  id: string; content_id: string; title: string; locale: string; rule: keyof typeof rules; path?: string;
  occurrence: string;
  state: "open" | "resolved"; version: number; checked_revision: number; current_revision: number;
  assignee_id?: string; assignee_username?: string; can_assign: boolean;
}
interface Assignee {id: string; username: string;}
interface Page<T> {items: T[]; next?: string;}
interface FindingPage extends Page<Finding> {recheck?: {revision: number; state: "queued" | "checking" | "retry"};}
const recheckState = {
  queued: "Queued for automatic check",
  checking: "Automatic check in progress",
  retry: "Automatic check will retry",
} as const;
interface Receipt {revision: number; created: number; retained: number; reopened: number; resolved: number; unchecked_links: number; unchecked_sections: number;}
const emptyPage = {items: []};

function Assignment({finding, saved}: {finding: Finding; saved: () => void}) {
  const t = useMessages(screenMessages);
  const [choices, setChoices] = useState<Page<Assignee>>();
  const [selection, setSelection] = useState(finding.assignee_id ?? "");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const endpoint = `/content/${finding.content_id}/quality`;

  async function load(after?: string) {
    setBusy(true); setProblem("");
    try {
      const page = await api<Page<Assignee>>(endpoint+"/assignees"+(after ? "?after="+encodeURIComponent(after) : ""));
      setChoices(previous=>after ? {items:[...(previous?.items ?? []),...page.items],next:page.next} : page);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true); setProblem("");
    try {
      await api<Finding>(endpoint+`/${finding.id}/assignment`, "PUT", {assignee_id:selection || null}, finding.version);
      saved();
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  return <details className="ps-finding-assignment" onToggle={event=>{if (event.currentTarget.open && !choices && !busy) void load();}}>
    <summary>{t("Change assignment")}</summary>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {choices && <form onSubmit={event=>void save(event)} className="ps-form-row ps-finding-assignment-form">
      <label>{t("Assignee")}<select value={selection} disabled={busy} onChange={event=>setSelection(event.target.value)}>
        <option value="">{t("Unassigned")}</option>
        {finding.assignee_id && !choices.items.some(choice=>choice.id===finding.assignee_id) &&
          <option value={finding.assignee_id}>{finding.assignee_username ?? t("Current assignee")}</option>}
        {choices.items.map(choice=><option key={choice.id} value={choice.id}>{choice.username}</option>)}
      </select></label>
      <button type="submit" disabled={busy || selection===(finding.assignee_id ?? "")}>{t("Save assignment")}</button>
      {choices.next && <button type="button" disabled={busy} onClick={()=>void load(choices.next)}>{t("More assignees")}</button>}
    </form>}
  </details>;
}

// Findings name a place in the draft. A place that is not one of the draft's
// own blocks or list rows comes from a section the draft links to.
function draftPlaces(body: unknown) {
  const labels = new Map<string, string>(), own = new Set<string>();
  let linked = false;
  function rows(list: unknown) {
    const items = object(list)?.items;
    if (!Array.isArray(items)) return;
    for (const item of items) {
      const row = object(item);
      if (!row) continue;
      if (typeof row.id === "string") own.add(row.id);
      if (typeof row.id === "string" && Array.isArray(row.content)) {
        const text = row.content.map(run => object(run)?.text).filter(value => typeof value === "string").join("");
        labels.set(row.id, excerpt(text, 96));
      }
      rows(row.list);
    }
  }
  const blocks = object(body)?.blocks;
  if (Array.isArray(blocks)) for (const value of blocks) {
    const block = object(value);
    if (!block || typeof block.id !== "string") continue;
    own.add(block.id);
    if (block.type === "core.section") linked = true;
    if (block.type === "core.list") rows(block.attrs);
    const kind = typeof block.type === "string" ? block.type.replace(/^core\./, "") : "";
    if (kind === "paragraph" || kind === "rich-text" || kind === "heading" || kind === "quote") {
      labels.set(block.id, excerpt(blockText(block, kind), 96));
    }
  }
  return {labels, inSection: (id: string) => linked && !own.has(id)};
}

function Findings({endpoint, refresh, openArticle, body}: {body?: unknown; endpoint: string; refresh: number; openArticle?: (id: string) => void}) {
  const t = useMessages(screenMessages);
  const [state, setState] = useState("open");
  const [rule, setRule] = useState("");
  const [locale, setLocale] = useState("");
  const [assigned, setAssigned] = useState(false);
  const [reload, setReload] = useState(0);
  const [page, setPage] = useState<FindingPage>(emptyPage);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const places = useMemo(() => draftPlaces(body), [body]);
  const place = (finding: Finding) => {
    const id = finding.occurrence.split("/")[0];
    if (finding.checked_revision===finding.current_revision && places.inSection(id)) return t("In a linked section");
    return finding.rule==="broken_local_link" && places.labels.get(id) || <>{t("Occurrence")} <code>{id}</code></>;
  };
  const generation = useRef(0);
  const query = new URLSearchParams({limit:"30"});
  if (state) query.set("state",state);
  if (rule) query.set("rule",rule);
  if (locale.trim()) query.set("locale",locale.trim());
  if (assigned) query.set("assigned_to_me","true");
  const base = endpoint+"?"+query;

  useEffect(() => {
    const controller = new AbortController();
    generation.current++;
    setPage(emptyPage); setBusy(true); setProblem("");
    api<FindingPage>(base,"GET",undefined,undefined,controller.signal).then(result=>{
      if (!controller.signal.aborted) setPage(result);
    },error=>{
      if (!controller.signal.aborted) setProblem(errorText(error));
    }).finally(()=>{if (!controller.signal.aborted) setBusy(false);});
    return ()=>controller.abort();
  }, [base,refresh,reload]);

  async function more() {
    if (!page.next) return;
    const request = generation.current;
    setBusy(true); setProblem("");
    try {
      const next = await api<FindingPage>(base+"&after="+encodeURIComponent(page.next));
      if (request===generation.current) setPage(previous=>({...next,items:[...previous.items,...next.items]}));
    } catch(error) {if (request===generation.current) setProblem(errorText(error));}
    finally {if (request===generation.current) setBusy(false);}
  }

  return <div className="ps-finding-query">
    {page.recheck && <p className="ps-workflow-status" role="status">{t("Revision {revision} · {state}", {revision: page.recheck.revision, state: t(recheckState[page.recheck.state])})}</p>}
    <div className="ps-form-row ps-finding-filters">
      <label>{t("Finding state")}<select value={state} disabled={busy} onChange={event=>setState(event.target.value)}>
        <option value="open">{t("Open")}</option><option value="resolved">{t("Resolved")}</option><option value="">{t("All")}</option>
      </select></label>
      {openArticle && <label>{t("Finding locale")}<SiteLanguageSelect value={locale} anyLabel={t("All accessible locales")} onChange={setLocale}/></label>}
      <label>{t("Quality rule")}<select value={rule} disabled={busy} onChange={event=>setRule(event.target.value)}>
        <option value="">{t("All rules")}</option>
        {Object.entries(rules).map(([value,label])=><option key={value} value={value}>{t(label)}</option>)}
      </select></label>
      <label className="ps-finding-assigned"><input type="checkbox" checked={assigned} disabled={busy} onChange={event=>setAssigned(event.target.checked)} /> {t("Assigned to me")}</label>
      <button type="button" disabled={busy} onClick={()=>setReload(value=>value+1)}>{t("Refresh findings")}</button>
    </div>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {busy && <p role="status">{t("Loading quality findings…")}</p>}
    {!busy && !problem && !page.items.length && <p>{t("No quality findings match.")}</p>}
    {!!page.items.length && <ul className="ps-record-list ps-finding-list">{page.items.map(finding=><li key={finding.id+":"+finding.version}>
      <div className="ps-finding-heading"><strong>{rules[finding.rule] ? t(rules[finding.rule]) : finding.rule}</strong>
        <span className="ps-finding-state">{finding.state==="open" ? t("Open") : t("Resolved")}</span></div>
      {openArticle && <p>{finding.title} · {finding.locale}</p>}
      {finding.path && <p><code>{finding.path}</code></p>}
      {finding.rule === "broken_local_link" && <p className="ps-muted">{place(finding)}</p>}
      {finding.rule !== "broken_local_link" && !finding.path && finding.occurrence!=="article" && finding.occurrence!=="translation" &&
        <p className="ps-muted">{place(finding)}</p>}
      <div className="ps-finding-meta"><p>{t("Checked revision {checked_revision}", {checked_revision: finding.checked_revision})}{finding.checked_revision!==finding.current_revision && " · " + t("Needs recheck for revision {revision}", {revision: finding.current_revision})}</p>
        <p>{t("Owner:")} <strong>{finding.assignee_username ?? t("Unassigned")}</strong></p></div>
      {openArticle && <button type="button" onClick={()=>openArticle(finding.content_id)}>{t("Open article")}</button>}
      {finding.can_assign && <Assignment finding={finding} saved={()=>setReload(value=>value+1)}/>}
    </li>)}</ul>}
    {page.next && <button type="button" disabled={busy} onClick={()=>void more()}>{t("More findings")}</button>}
  </div>;
}

export function ContentQualityDesk({open}: {open: (id: string) => void}) {
  const t = useMessages(screenMessages);
  return <main className="ps-main ps-types" id="main">
    <h1>{t("Content quality")}</h1>
    <section className="ps-panel" aria-label={t("Quality findings")}>
      <Findings endpoint="/quality" refresh={0} openArticle={open}/>
    </section>
  </main>;
}

export function ArticleQuality({article, canEdit, blocked, initiallyOpen}: {
  article: Article; canEdit: boolean; blocked: boolean; initiallyOpen: boolean;
}) {
  const t = useMessages(screenMessages);
  const [open, setOpen] = useState(initiallyOpen);
  const [receipt, setReceipt] = useState<Receipt>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const endpoint = `/content/${article.content_id}/quality`;

  async function check() {
    setBusy(true); setProblem(""); setReceipt(undefined);
    try {
      const result = await api<Receipt>(endpoint+"/check", "POST", {}, article.version);
      setReceipt(result); setRefresh(value=>value+1);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  return <details className="ps-article-findings" aria-label={t("Quality findings for this draft")} open={open} onToggle={event=>setOpen(event.currentTarget.open)}>
    <summary>{t("Draft findings")}</summary>
    <div className="ps-workflow-toolbar"><p className="ps-workflow-status"><strong>{t("Saved draft revision {draft_revision}", {draft_revision: String(article.draft_revision)})}</strong></p>
      {canEdit && <button type="button" disabled={busy || blocked} onClick={()=>void check()}>{t("Check saved draft")}</button>}
    </div>
    {canEdit && blocked && <p className="ps-muted">{t("Save the draft before checking it.")}</p>}
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {receipt?.revision===article.draft_revision && <p className="ps-workflow-receipt" role="status">{t("Revision {revision} checked · {created} new · {reopened} reopened · {resolved} resolved", {revision: receipt.revision, created: receipt.created, reopened: receipt.reopened, resolved: receipt.resolved})}{receipt.unchecked_links>0 && " · " + t("{count} links unchecked", {count: receipt.unchecked_links})}{receipt.unchecked_sections>0 && " · " + t("{count} linked sections unchecked", {count: receipt.unchecked_sections})}</p>}
    {open && <Findings endpoint={endpoint} body={article.body} refresh={article.version+refresh}/>}
  </details>;
}
