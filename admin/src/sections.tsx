import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";

const screenMessages = defineMessages("sections#screen", [
  "Linked revision {revision}",
  "Close section chooser",
  "Choose reusable section",
  "Detach section",
  "Saved section",
  "Choose a section",
  "Untitled section",
  "Revision {revision}",
  "Approved",
  "No sections are available in this locale.",
  "Link to saved revision",
  "Copy section blocks",
  "Load more sections",
  "Loading reusable section…",
  "Checking section approval…",
  "This revision is approved for public reuse.",
  "Approve this revision before publishing articles that link to it.",
  "Approve for public reuse",
]);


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
  const t = useMessages(screenMessages);
  const [open, setOpen] = useState(false);
  const [after, setAfter] = useState("");
  const [page, setPage] = useState<SectionChoices>({items:[]});
  const [chosen, setChosen] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState("");
  // The linked section is shown by its title; its ID is for the server, not for editors.
  const [pinnedTitle, setPinnedTitle] = useState<{id: string; title: string}>();
  useEffect(() => {
    if (!pinned?.section_id) return;
    const abort = new AbortController();
    api<{title?: string}>(`/content/${encodeURIComponent(pinned.section_id)}`, "GET", undefined, undefined, abort.signal).then(result => {
      if (!abort.signal.aborted) setPinnedTitle({id: pinned.section_id, title: result.title ?? ""});
    }).catch(() => { if (!abort.signal.aborted) setPinnedTitle({id: pinned.section_id, title: ""}); });
    return () => abort.abort();
  }, [pinned?.section_id]);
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
    {pinned && <p className="ps-section-pin">
      <strong>{pinnedTitle?.id === pinned.section_id ? pinnedTitle.title || t("Untitled section") : t("Loading reusable section…")}</strong>
      {" "}<span className="ps-muted">· {t("Linked revision {revision}", {revision: String(pinned.revision)})}</span>
    </p>}
    <div className="ps-actions">
      <button type="button" disabled={disabled || !locale.trim()} onClick={() => {
        setOpen(!open); setAfter(""); setPage({items:[]}); setChosen(""); setProblem("");
      }}>{open ? t("Close section chooser") : t("Choose reusable section")}</button>
      {pinned && copy && <button type="button" disabled={disabled || pending || !locale.trim()} onClick={() => void detach(pinned)}>{t("Detach section")}</button>}
    </div>
    {open && <>
      <label>{t("Saved section")}<select aria-label={t("Saved section")} value={chosen} disabled={disabled || pending} onChange={event => setChosen(event.target.value)}>
        <option value="">{t("Choose a section")}</option>
        {page.items.map(item => <option key={item.content_id} value={item.content_id}>
          {item.title || t("Untitled section")} · {t("Revision {revision}", {revision: String(item.revision)})}{item.approved && <> · {t("Approved")}</>}
        </option>)}
      </select></label>
      {!pending && !problem && !page.items.length && <p role="status">{t("No sections are available in this locale.")}</p>}
      <div className="ps-actions">
        <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) {link(pin); setOpen(false);}}}>{t("Link to saved revision")}</button>
        {copy && <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) void detach(pin);}}>{t("Copy section blocks")}</button>}
        {page.next && <button type="button" disabled={pending} onClick={() => setAfter(page.next ?? "")}>{t("Load more sections")}</button>}
      </div>
    </>}
    {pending && <p role="status">{t("Loading reusable section…")}</p>}
    {problem && <p role="alert">{problem}</p>}
  </>;
}

export function SectionApproval({article, allowed, blocked}: {article: Article; allowed: boolean; blocked: boolean}) {
  const t = useMessages(screenMessages);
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
    <p role="status">{approved === undefined ? t("Checking section approval…") : approved
      ? t("This revision is approved for public reuse.") : t("Approve this revision before publishing articles that link to it.")}</p>
    {allowed && !approved && <button type="button" disabled={blocked || busy || approved === undefined} onClick={() => void approve()}>{t("Approve for public reuse")}</button>}
    {problem && <p role="alert">{problem}</p>}
  </div>;
}
