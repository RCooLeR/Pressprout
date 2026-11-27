import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";

const rules = {
  missing_alt:"Missing image alternative text",
  broken_local_link:"Broken internal link",
  overdue_review:"Overdue editorial review",
  stale_translation:"Translation needs an update",
  url_baseline:"Public address differs from baseline",
};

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
};
interface Receipt {revision: number; created: number; retained: number; reopened: number; resolved: number; unchecked_links: number;}
const emptyPage = {items: []};

function Assignment({finding, saved}: {finding: Finding; saved: () => void}) {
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
    <summary>Change assignment</summary>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {choices && <form onSubmit={event=>void save(event)} className="ps-form-row ps-finding-assignment-form">
      <label>Assignee<select value={selection} disabled={busy} onChange={event=>setSelection(event.target.value)}>
        <option value="">Unassigned</option>
        {finding.assignee_id && !choices.items.some(choice=>choice.id===finding.assignee_id) &&
          <option value={finding.assignee_id}>{finding.assignee_username ?? "Current assignee"}</option>}
        {choices.items.map(choice=><option key={choice.id} value={choice.id}>{choice.username}</option>)}
      </select></label>
      <button type="submit" disabled={busy || selection===(finding.assignee_id ?? "")}>Save assignment</button>
      {choices.next && <button type="button" disabled={busy} onClick={()=>void load(choices.next)}>More assignees</button>}
    </form>}
  </details>;
}

function Findings({endpoint, refresh, openArticle}: {endpoint: string; refresh: number; openArticle?: (id: string) => void}) {
  const [state, setState] = useState("open");
  const [rule, setRule] = useState("");
  const [locale, setLocale] = useState("");
  const [assigned, setAssigned] = useState(false);
  const [reload, setReload] = useState(0);
  const [page, setPage] = useState<FindingPage>(emptyPage);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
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
    {page.recheck && <p className="ps-workflow-status" role="status">Revision {page.recheck.revision} · {recheckState[page.recheck.state]}</p>}
    <div className="ps-form-row ps-finding-filters">
      <label>Finding state<select value={state} disabled={busy} onChange={event=>setState(event.target.value)}>
        <option value="open">Open</option><option value="resolved">Resolved</option><option value="">All</option>
      </select></label>
      {openArticle && <label>Finding locale<input value={locale} maxLength={35}
        onChange={event=>setLocale(event.target.value)} placeholder="All accessible locales" /></label>}
      <label>Quality rule<select value={rule} disabled={busy} onChange={event=>setRule(event.target.value)}>
        <option value="">All rules</option>
        {Object.entries(rules).map(([value,label])=><option key={value} value={value}>{label}</option>)}
      </select></label>
      <label className="ps-finding-assigned"><input type="checkbox" checked={assigned} disabled={busy} onChange={event=>setAssigned(event.target.checked)} /> Assigned to me</label>
      <button type="button" disabled={busy} onClick={()=>setReload(value=>value+1)}>Refresh findings</button>
    </div>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {busy && <p role="status">Loading quality findings…</p>}
    {!busy && !problem && !page.items.length && <p>No quality findings match.</p>}
    {!!page.items.length && <ul className="ps-record-list ps-finding-list">{page.items.map(finding=><li key={finding.id+":"+finding.version}>
      <div className="ps-finding-heading"><strong>{rules[finding.rule] ?? finding.rule}</strong>
        <span className="ps-finding-state">{finding.state==="open" ? "Open" : "Resolved"}</span></div>
      {openArticle && <p>{finding.title} · {finding.locale}</p>}
      {finding.path && <p><code>{finding.path}</code></p>}
      {!finding.path && finding.occurrence!=="article" && finding.occurrence!=="translation" &&
        <p className="ps-muted">Occurrence <code>{finding.occurrence}</code></p>}
      <div className="ps-finding-meta"><p>Checked revision {finding.checked_revision}
        {finding.checked_revision!==finding.current_revision && ` · Needs recheck for revision ${finding.current_revision}`}</p>
        <p>Owner: <strong>{finding.assignee_username ?? "Unassigned"}</strong></p></div>
      {openArticle && <button type="button" onClick={()=>openArticle(finding.content_id)}>Open article</button>}
      {finding.can_assign && <Assignment finding={finding} saved={()=>setReload(value=>value+1)}/>}
    </li>)}</ul>}
    {page.next && <button type="button" disabled={busy} onClick={()=>void more()}>More findings</button>}
  </div>;
}

export function ContentQualityDesk({open}: {open: (id: string) => void}) {
  return <main className="ps-main ps-types" id="main">
    <h1>Content quality</h1>
    <section className="ps-panel" aria-label="Quality findings">
      <Findings endpoint="/quality" refresh={0} openArticle={open}/>
    </section>
  </main>;
}

export function ArticleQuality({article, canEdit, blocked, initiallyOpen}: {
  article: Article; canEdit: boolean; blocked: boolean; initiallyOpen: boolean;
}) {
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

  return <details className="ps-article-findings" aria-label="Quality findings for this draft" open={open} onToggle={event=>setOpen(event.currentTarget.open)}>
    <summary>Draft findings</summary>
    <div className="ps-workflow-toolbar"><p className="ps-workflow-status"><strong>Saved draft revision {String(article.draft_revision)}</strong></p>
      {canEdit && <button type="button" disabled={busy || blocked} onClick={()=>void check()}>Check saved draft</button>}
    </div>
    {canEdit && blocked && <p className="ps-muted">Save the draft before checking it.</p>}
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {receipt?.revision===article.draft_revision && <p className="ps-workflow-receipt" role="status">Revision {receipt.revision} checked · {receipt.created} new · {receipt.reopened} reopened · {receipt.resolved} resolved
      {receipt.unchecked_links>0 && ` · ${receipt.unchecked_links} links unchecked`}</p>}
    {open && <Findings endpoint={endpoint} refresh={article.version+refresh}/>}
  </details>;
}
