import {useEffect, useState} from "react";
import {api, errorText} from "./api";
import type {Article} from "./api";
import type {Design} from "./features/editor/fields/design-model";
import {useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useItemGarden} from "./hooks/use-item-garden";

const screenMessages = defineMessages("sections#screen", [
  "Linked revision {revision}",
  "Close reusable block chooser",
  "Choose reusable block",
  "Detach reusable block",
  "Saved reusable block",
  "Choose a reusable block",
  "Untitled reusable block",
  "Revision {revision}",
  "Approved",
  "No reusable blocks are available in this locale.",
  "Link to saved revision",
  "Copy block content",
  "Load more reusable blocks",
  "Loading reusable block…",
  "Checking reusable block approval…",
  "This revision is approved for public reuse.",
  "Approve this revision before publishing articles that link to it.",
  "Approve for public reuse",
  "Share with all gardens",
  "Update garden sharing",
]);


export const reusableSectionType = "reusable-section";

/** True only for the built-in core/reusable-section type, not a custom type sharing the key. */
export function isReusableSectionType(type: {key?: string; namespace?: string} | null | undefined): boolean {
  return !!type && type.key === reusableSectionType && (type.namespace ?? "core") === "core";
}

export interface SectionPin {section_id: string; revision: number}
interface SectionChoice {
  content_id: string; revision: number; title: string; approved: boolean;
}
interface SectionChoices {items: (SectionChoice & {latest_approved?: {revision:number; title:string}})[]; next?: string}
interface SectionBody {blocks: unknown[]; list_blocks?: string[]; design?: Record<string, Design>}

export function copySection(use: SectionPin, locale: string, signal?: AbortSignal) {
  return api<{body:SectionBody}>(`/sections/${encodeURIComponent(use.section_id)}/revisions/${use.revision}/copy?locale=${encodeURIComponent(locale)}`, "GET", undefined, undefined, signal);
}

export function SectionControl({locale, pinned, disabled, link, copy}: {
  locale: string; pinned?: SectionPin; disabled: boolean; link: (pin: SectionPin) => void; copy?: (body: SectionBody) => void;
}) {
  const t = useMessages(screenMessages);
  const garden = useItemGarden();
  const [open, setOpen] = useState(false);
  const [after, setAfter] = useState("");
  const [page, setPage] = useState<SectionChoices>({items:[]});
  const [chosen, setChosen] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState("");
  // The linked section is shown by its title; its ID is for the server, not for editors.
  const [pinnedTitle, setPinnedTitle] = useState<SectionPin & {title: string}>();
  useEffect(() => {
    if (!pinned?.section_id) return;
    const abort = new AbortController();
    api<{title?: string}>(`/content/${encodeURIComponent(pinned.section_id)}/revisions/${pinned.revision}`, "GET", undefined, undefined, abort.signal).then(result => {
      if (!abort.signal.aborted) setPinnedTitle({...pinned, title: result.title ?? ""});
    }).catch(() => { if (!abort.signal.aborted) setPinnedTitle({...pinned, title: ""}); });
    return () => abort.abort();
  }, [pinned?.section_id, pinned?.revision]);
  useEffect(() => {
    if (!open || !locale.trim()) return;
    const abort = new AbortController();
    const query = new URLSearchParams({locale});
    if (garden) query.set("garden_id", garden);
    if (after) query.set("after", after);
    setPending(true); setProblem("");
    api<SectionChoices>(`/sections?${query}`, "GET", undefined, undefined, abort.signal).then(result => {
      if (abort.signal.aborted) return;
      setPage(previous => after ? {...result, items:[...previous.items, ...result.items]} : result);
    }).catch(error => {
      if (!abort.signal.aborted) setProblem(errorText(error));
    }).finally(() => {if (!abort.signal.aborted) setPending(false);});
    return () => abort.abort();
  }, [open, locale, garden, after]);
  const choices = page.items.flatMap(item => item.latest_approved
    ? [item, {...item, ...item.latest_approved, approved:true}] : [item]);
  const key = (item: SectionChoice) => `${item.content_id}:${item.revision}`;
  const selected = choices.find(item => key(item) === chosen);
  const pin = selected ? {section_id:selected.content_id, revision:selected.revision} : undefined;
  const detach = async (use: SectionPin) => {
    setPending(true); setProblem("");
    try {
      const result = await copySection(use, locale);
      copy?.(result.body);
    } catch (error) { setProblem(errorText(error)); }
    finally { setPending(false); }
  };
  return <>
    {pinned && <p className="ps-section-pin">
      <strong>{pinnedTitle?.section_id === pinned.section_id && pinnedTitle.revision === pinned.revision ? pinnedTitle.title || t("Untitled reusable block") : t("Loading reusable block…")}</strong>
      {" "}<span className="ps-muted">· {t("Linked revision {revision}", {revision: String(pinned.revision)})}</span>
    </p>}
    <div className="ps-actions">
      <button type="button" disabled={disabled || !locale.trim()} onClick={() => {
        setOpen(!open); setAfter(""); setPage({items:[]}); setChosen(""); setProblem("");
      }}>{open ? t("Close reusable block chooser") : t("Choose reusable block")}</button>
      {pinned && copy && <button type="button" disabled={disabled || pending || !locale.trim()} onClick={() => void detach(pinned)}>{t("Detach reusable block")}</button>}
    </div>
    {open && <>
      <label>{t("Saved reusable block")}<select aria-label={t("Saved reusable block")} value={chosen} disabled={disabled || pending} onChange={event => setChosen(event.target.value)}>
        <option value="">{t("Choose a reusable block")}</option>
        {choices.map(item => <option key={key(item)} value={key(item)}>
          {item.title || t("Untitled reusable block")} · {t("Revision {revision}", {revision: String(item.revision)})}{item.approved && <> · {t("Approved")}</>}
        </option>)}
      </select></label>
      {!pending && !problem && !page.items.length && <p role="status">{t("No reusable blocks are available in this locale.")}</p>}
      <div className="ps-actions">
        <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) {link(pin); setOpen(false);}}}>{t("Link to saved revision")}</button>
        {copy && <button type="button" disabled={disabled || pending || !pin} onClick={() => {if (pin) void detach(pin);}}>{t("Copy block content")}</button>}
        {page.next && <button type="button" disabled={pending} onClick={() => setAfter(page.next ?? "")}>{t("Load more reusable blocks")}</button>}
      </div>
    </>}
    {pending && <p role="status">{t("Loading reusable block…")}</p>}
    {problem && <p role="alert">{problem}</p>}
  </>;
}

export function SectionApproval({article, allowed, blocked, multiGarden}: {article: Article; allowed: boolean; blocked: boolean; multiGarden?: boolean}) {
  const t = useMessages(screenMessages);
  const [approved, setApproved] = useState<boolean>();
  const [allGardens, setAllGardens] = useState(false);
  const [savedAllGardens, setSavedAllGardens] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const endpoint = `/content/${article.content_id}/section-approval`;
  useEffect(() => {
    const abort = new AbortController();
    api<{approved: boolean; all_gardens?: boolean}>(endpoint, "GET", undefined, undefined, abort.signal).then(result => {
      if (!abort.signal.aborted) {
        setApproved(result.approved);
        setAllGardens(!!result.all_gardens);
        setSavedAllGardens(!!result.all_gardens);
      }
    }).catch(error => {if (!abort.signal.aborted) setProblem(errorText(error));});
    return () => abort.abort();
  }, [endpoint, article.draft_revision, article.version]);
  const approve = async () => {
    setBusy(true); setProblem("");
    try {
      const payload = multiGarden ? {all_gardens: allGardens} : undefined;
      const result = await api<{approved:boolean; all_gardens?: boolean}>(endpoint, "PUT", payload, article.version);
      setApproved(result.approved);
      setAllGardens(!!result.all_gardens);
      setSavedAllGardens(!!result.all_gardens);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  };
  return <div>
    <p role="status">{approved === undefined ? t("Checking reusable block approval…") : approved
      ? t("This revision is approved for public reuse.") : t("Approve this revision before publishing articles that link to it.")}</p>
    {allowed && multiGarden && approved !== undefined && <label className="ps-checkbox">
      <input type="checkbox" checked={allGardens} disabled={blocked || busy} onChange={event => setAllGardens(event.target.checked)}/>
      {" "}{t("Share with all gardens")}
    </label>}
    {allowed && (!approved || (multiGarden && allGardens !== savedAllGardens)) && <button type="button" disabled={blocked || busy || approved === undefined} onClick={() => void approve()}>
      {approved ? t("Update garden sharing") : t("Approve for public reuse")}
    </button>}
    {problem && <p role="alert">{problem}</p>}
  </div>;
}
