import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";

export const reusableSectionType = "reusable-section";

export interface SectionPin {section_id: string; revision: number}
interface SectionChoice {
  content_id: string; revision: number; title: string; approved: boolean;
}
interface SectionChoices {items: SectionChoice[]; next?: string}
interface SectionBody {blocks: unknown[]; list_blocks?: string[]}

export function SectionControl({locale, pinned, disabled, link, copy}: {
  locale: string; pinned?: SectionPin; disabled: boolean; link: (pin: SectionPin) => void; copy?: (body: SectionBody) => void;
}) {
  const [open, setOpen] = useState(false);
  const [after, setAfter] = useState("");
  const [page, setPage] = useState<SectionChoices>({items:[]});
  const [chosen, setChosen] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState("");
  useEffect(() => {
    if (!open || !locale.trim()) return;
    const abort = new AbortController();
    const query = new URLSearchParams({locale});
    if (after) query.set("after", after);
    setPending(true); setProblem("");
    api<SectionChoices>(`/sections?${query}`, "GET", undefined, undefined, abort.signal).then(result => {
      if (abort.signal.aborted) return;
      setPage(previous => after ? {...result, items:[...previous.items, ...result.items]} : result);
    }).catch(error => {
      if (!abort.signal.aborted) setProblem(errorText(error));
    }).finally(() => {if (!abort.signal.aborted) setPending(false);});
    return () => abort.abort();
  }, [open, locale, after]);
  const selected = page.items.find(item => item.content_id === chosen);
  const pin = selected ? {section_id:selected.content_id, revision:selected.revision} : undefined;
  const detach = async (use: SectionPin) => {
    setPending(true); setProblem("");
    try {
      const result = await api<{body:SectionBody}>(`/sections/${use.section_id}/revisions/${use.revision}/copy?locale=${encodeURIComponent(locale)}`);
      copy?.(result.body);
    } catch (error) { setProblem(errorText(error)); }
    finally { setPending(false); }
  };
  return <>
    {pinned && <p>Linked revision {String(pinned.revision)} · <code>{pinned.section_id}</code></p>}
    <div className="ps-actions">
      <button type="button" disabled={disabled || !locale.trim()} onClick={() => {
        setOpen(!open); setAfter(""); setPage({items:[]}); setChosen(""); setProblem("");
      }}>{open ? "Close section chooser" : "Choose reusable section"}</button>
      {pinned && copy && <button type="button" disabled={disabled || pending || !locale.trim()} onClick={() => void detach(pinned)}>Detach section</button>}
    </div>
    {open && <>
      <label>Saved section<select aria-label="Saved section" value={chosen} disabled={disabled || pending} onChange={event => setChosen(event.target.value)}>
        <option value="">Choose a section</option>
        {page.items.map(item => <option key={item.content_id} value={item.content_id}>
          {item.title || "Untitled section"} · Revision {String(item.revision)}{item.approved ? " · Approved" : ""}
        </option>)}
      </select></label>
      {!pending && !problem && !page.items.length && <p role="status">No sections are available in this locale.</p>}
      <div className="ps-actions">
        <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) {link(pin); setOpen(false);}}}>Link to saved revision</button>
        {copy && <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) void detach(pin);}}>Copy section blocks</button>}
        {page.next && <button type="button" disabled={pending} onClick={() => setAfter(page.next ?? "")}>Load more sections</button>}
      </div>
    </>}
    {pending && <p role="status">Loading reusable section…</p>}
    {problem && <p role="alert">{problem}</p>}
  </>;
}

export function SectionApproval({article, allowed, blocked}: {article: Article; allowed: boolean; blocked: boolean}) {
  const [approved, setApproved] = useState<boolean>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const endpoint = `/content/${article.content_id}/section-approval`;
  useEffect(() => {
    const abort = new AbortController();
    api<{approved: boolean}>(endpoint, "GET", undefined, undefined, abort.signal).then(result => {
      if (!abort.signal.aborted) setApproved(result.approved);
    }).catch(error => {if (!abort.signal.aborted) setProblem(errorText(error));});
    return () => abort.abort();
  }, [endpoint, article.draft_revision, article.version]);
  const approve = async () => {
    setBusy(true); setProblem("");
    try {
      const result = await api<{approved:boolean}>(endpoint, "PUT", undefined, article.version);
      setApproved(result.approved);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  };
  return <div>
    <p role="status">{approved === undefined ? "Checking section approval…" : approved
      ? "This revision is approved for public reuse." : "Approve this revision before publishing articles that link to it."}</p>
    {allowed && !approved && <button type="button" disabled={blocked || busy || approved === undefined} onClick={() => void approve()}>Approve for public reuse</button>}
    {problem && <p role="alert">{problem}</p>}
  </div>;
}
