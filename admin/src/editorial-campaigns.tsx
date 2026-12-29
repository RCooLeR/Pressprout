import {browserTimeZone, formatDeskDateTime} from "./desk-time";
import {useDeskLanguage, useMessages} from "./desk-language";
import {defineMessages} from "./desk-language-packs";
import {useEffect, useMemo, useState} from "react";
import type {FormEvent} from "react";
import {api, errorText} from "./api";
import type {ArticleSummary} from "./api";
import {ReferencePicker} from "./reference-picker";
import {scheduleMessages, isScheduleMessage} from "./schedule-messages";
import {chooseInstant, ScheduleOccurrence, scheduleIssues} from "./scheduling";
import {localScheduleInstants, scheduleOffset} from "./scheduling-time";
import {PublicationCanceled, useUnpreparedPictures} from "./features/editor/unprepared-pictures";

const messages = defineMessages("editorial-campaigns", [
  "Publication campaigns",
  "Plan campaign",
  "Load more campaigns",
  "Proposed",
  "Ends",
  "Authorize and schedule campaign",
  "Carry out now",
  "Carry out “{title}” now? All {count} pages change together.",
  "Campaign name",
  "Propose campaign",
  "Cancel campaign plan",
  "Campaign action",
  "Revision",
  "Publication path",
  "Visibility",
  "Public",
  "Private",
  "Remove campaign article",
  "Live revision",
  "Publication campaign desk",
  "Campaign proposal",
  "Campaign article",
  "Add campaign article",
  "Due time occurrence",
  "Untitled article",
  "Authorized",
  "Schedule changed. Review this action before proposing a copy.",
  "Propose refreshed copy",
  "Superseded",
  "Published, awaiting withdrawal",
  "Publish",
  "Replace live revision",
  "Withdraw",
  "Choose a future time for every action and select the occurrence when a local time repeats.",
  "Due at ({timezone})",
  "Campaign authorized",
  "Pending action to replace",
  "Replace the pending actions shown above",
  "End at (optional)",
  "End time occurrence",
  "Choose a valid end time after publication. If the local time repeats, choose its occurrence.",
]);

type Action = "publish" | "replace" | "withdraw";
const labels = {publish:"Publish", replace:"Replace live revision", withdraw:"Withdraw"} as const;
const endpoint = "/editorial-campaigns";
const timezone = browserTimeZone;
const maxMembers = 20;
type CampaignArticle = ArticleSummary & {schedule_generation: number};
interface ProposalRow {
  article: CampaignArticle;
  action: Action;
  revision: number;
  path: string;
  visibility: string;
  due: string;
  occurrence: string;
  end: string;
  endOccurrence: string;
}
interface Summary {
  campaign_id: string;
  title: string;
  proposed_at: string;
  proposer_id: string;
  publisher_id?: string;
  authorized_at?: string;
}
interface Campaign extends Summary {
  members: {content_id: string; title: string; locale: string; action: Action; revision: number; path?: string;
    expected_version: number; expected_generation: number; expected_public_revision?: number; expected_publication_generation?: number;
    changed_generation?: number; outcome?: string; failure_reason?: string;
    pending_schedule?: {action: Action; generation: number; revision: number; due_at: string; timezone: string; end_at?: string};
    visibility?: string; due_at: string; timezone: string; end_at?: string}[];
}
interface Page {items: Summary[]; next?: string}

export function EditorialCampaigns({onOpen, onAuthorized, canEdit, canPublish, initial}: {
  onOpen: (id: string) => void; onAuthorized: () => void; canEdit: boolean; canPublish: boolean;
  /** The campaign that a link opens. */
  initial?: string;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const [open, setOpen] = useState(!!initial);
  return <details lang={locale} className="ps-panel" open={open} onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{t("Publication campaigns")}</summary>
    {open && <CampaignDesk onOpen={onOpen} onAuthorized={onAuthorized} canEdit={canEdit} canPublish={canPublish} initial={initial}/>}
  </details>;
}

function CampaignDesk({onOpen, onAuthorized, canEdit, canPublish, initial}: {
  onOpen: (id: string) => void; onAuthorized: () => void; canEdit: boolean; canPublish: boolean; initial?: string;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const ts = useMessages(scheduleMessages);
  const [page, setPage] = useState<Page>({items:[]});
  const [replace, setReplace] = useState(false);
  const [selected, setSelected] = useState<Campaign>();
  const [editing, setEditing] = useState(false);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const abort = new AbortController();
    api<Page>(endpoint, "GET", undefined, undefined, abort.signal).then(setPage, error => {
      if (!abort.signal.aborted) setProblem(errorText(error));
    });
    return () => abort.abort();
  }, [refresh]);
  const load = async (request: () => Promise<void>) => {
    setBusy(true); setProblem("");
    try { await request(); }
    catch (error) { if (!(error instanceof PublicationCanceled)) setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const pictures = useUnpreparedPictures();
  const checkPictures = (campaign: Campaign) => pictures.checkAll(campaign.members.filter(member => member.action !== "withdraw")
    .map(member => ({contentID: member.content_id, revision: member.revision})));
  const show = (id: string) => load(async () => {
    setSelected(await api<Campaign>(`${endpoint}/${id}`));
    setReplace(false); setEditing(false);
  });
  useEffect(() => { if (initial) void show(initial); }, [initial]);
  const stale = selected?.members.some(member => member.changed_generation !== undefined);
  const copy = (source: Campaign) => load(async () => {
    const actions = source.members.map(member => ({
      content_id:member.content_id, expected_version:member.expected_version, action:member.action, revision:member.revision,
      path:member.path, visibility:member.visibility, due_at:member.due_at, end_at:member.end_at, timezone:member.timezone,
      expected_public_revision:member.expected_public_revision, expected_publication_generation:member.expected_publication_generation,
      expected_generation:member.changed_generation ?? member.expected_generation,
    }));
    setSelected(await api<Campaign>(endpoint, "POST", {campaign_id:crypto.randomUUID(), title:source.title, actions}));
    setReplace(false);
    setRefresh(value => value + 1);
  });
  const displaced = selected?.members.filter(member => member.pending_schedule) ?? [];
  // Every page goes live at once or none does; the server does it in one transaction.
  const carryOut = (campaign: Campaign) => load(async () => {
    if (!window.confirm(t("Carry out “{title}” now? All {count} pages change together.", {title: campaign.title, count: campaign.members.length}))) return;
    await checkPictures(campaign);
    await api<Campaign>(`${endpoint}/${campaign.campaign_id}/launch`, "POST");
    setRefresh(value => value + 1);
    onAuthorized();
    setSelected(await api<Campaign>(`${endpoint}/${campaign.campaign_id}`));
  });
  const authorize = (id: string) => load(async () => {
    if (selected) await checkPictures(selected);
    const consent = replace ? {replace_generations:Object.fromEntries(displaced.map(member =>
      [member.content_id, member.pending_schedule?.generation]))} : undefined;
    const authorized = await api<Campaign>(`${endpoint}/${id}/authorize`, "POST", consent);
    setSelected(authorized);
    setReplace(false);
    setRefresh(value => value + 1);
    onAuthorized();
    setSelected(await api<Campaign>(`${endpoint}/${id}`));
  });
  return <section aria-label={t("Publication campaign desk")}>
    {pictures.dialog}
    {canEdit && !editing && <button type="button" onClick={() => {setSelected(undefined); setEditing(true); setProblem("");}}>
      {t("Plan campaign")}
    </button>}
    {editing && <CampaignProposal cancel={() => setEditing(false)} saved={result => {
      setSelected(result); setReplace(false); setEditing(false); setRefresh(value => value + 1);
    }}/>}
    <ul className="ps-list">{page.items.map(item => <li key={item.campaign_id}>
      <button type="button" disabled={busy} onClick={() => void show(item.campaign_id)}>{item.title}</button>
      {" · "}{item.authorized_at ? t("Authorized") : t("Proposed")}
    </li>)}</ul>
    {page.next && <button type="button" disabled={busy} onClick={() => void load(async () => {
      const next = await api<Page>(`${endpoint}?after=${page.next}`);
      setPage({items:[...page.items, ...next.items], next:next.next});
    })}>{t("Load more campaigns")}</button>}
    {problem && <p role="alert" className="ps-notice">{problem === "Choose a future time for every action and select the occurrence when a local time repeats." ? t(problem) : <span lang="en">{problem}</span>}</p>}
    {selected && <section aria-label={t("Campaign proposal")} className="ps-panel">
      <h2>{selected.title}</h2>
      <p>{t("Proposed")} <time dateTime={selected.proposed_at}>{formatDeskDateTime(selected.proposed_at, locale)}</time></p>
      {selected.authorized_at && <p role="status">{t("Campaign authorized")} <time dateTime={selected.authorized_at}>
        {formatDeskDateTime(selected.authorized_at, locale)}</time></p>}
      <ul className="ps-list">{selected.members.map(member => <li key={member.content_id}>
        <button type="button" className="ps-quiet" lang={member.title ? member.locale : locale} dir="auto" onClick={() => onOpen(member.content_id)}>{member.title || t("Untitled article")}</button>
        {" · "}{member.locale} · {t("Revision")} {String(member.revision)} · {t(labels[member.action])}
        <p><time dateTime={member.due_at}>{displayInstant(member.due_at, member.timezone, locale)}</time>{member.path && <> · <code>{member.path}</code></>}
          {member.visibility && <> · {member.visibility === "public" ? t("Public") : member.visibility === "private" ? t("Private") : member.visibility}</>}</p>
        {member.end_at && <p>{t("Ends")} <time dateTime={member.end_at}>{displayInstant(member.end_at, member.timezone, locale)}</time></p>}
        {member.changed_generation !== undefined && <p className="ps-notice">{t("Schedule changed. Review this action before proposing a copy.")}</p>}
        {member.outcome && <p><strong>{member.outcome === "superseded" ? t("Superseded") :
          member.outcome === "active" ? t("Published, awaiting withdrawal") : isScheduleMessage(member.outcome) ? ts(member.outcome) : member.outcome}</strong>
          {member.failure_reason && <> · {scheduleIssues[member.failure_reason] ? ts(scheduleIssues[member.failure_reason]) : member.failure_reason}</>}</p>}
        {member.pending_schedule && <p className="ps-notice">{t("Pending action to replace")} · {t(labels[member.pending_schedule.action])}
          {" · "}{t("Revision")} {String(member.pending_schedule.revision)} · {displayInstant(member.pending_schedule.due_at, member.pending_schedule.timezone, locale)}
          {member.pending_schedule.end_at && <> · {t("Ends")} {displayInstant(member.pending_schedule.end_at, member.pending_schedule.timezone, locale)}</>}</p>}
      </li>)}</ul>
      {canEdit && stale && <button type="button" disabled={busy} onClick={() => void copy(selected)}>{t("Propose refreshed copy")}</button>}
      {canPublish && !stale && displaced.length > 0 && <label><input type="checkbox" checked={replace} disabled={busy}
        onChange={event => setReplace(event.target.checked)}/> {t("Replace the pending actions shown above")}</label>}
      {canPublish && !stale && !selected.authorized_at && <button type="button" className="ps-primary" disabled={busy || (displaced.length > 0 && !replace)}
        onClick={() => void authorize(selected.campaign_id)}>{t("Authorize and schedule campaign")}</button>}
      {canPublish && !stale && !selected.authorized_at && displaced.length === 0 && <>{" "}<button type="button" disabled={busy}
        onClick={() => void carryOut(selected)}>{t("Carry out now")}</button></>}
    </section>}
  </section>;
}

function displayInstant(value: string, zone: string, locale: string) {
  const date = new Date(value);
  return `${new Intl.DateTimeFormat(locale, {dateStyle:"medium", timeStyle:"short", timeZone:zone}).format(date)} ${scheduleOffset(date, zone)} (${zone})`;
}

function CampaignProposal({cancel, saved}: {cancel: () => void; saved: (result: Campaign) => void}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const [title, setTitle] = useState("");
  const [rows, setRows] = useState<ProposalRow[]>([]);
  const [id, setID] = useState(() => crypto.randomUUID() as string);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const changed = () => {setID(crypto.randomUUID()); setProblem("");};
  const add = async (id?: string) => {
    if (!id) return;
    setBusy(true); changed();
    try {
      const article = await api<CampaignArticle>(`${endpoint}/article/${id}`);
      setRows(previous => [...previous, {article, action:article.published_revision ? "replace" : "publish", revision:article.draft_revision,
        path:article.path ?? (article.last_path && !article.last_path_taken ? article.last_path : `/${article.locale}/`), visibility:article.visibility ?? "public", due:"", occurrence:"", end:"", endOccurrence:""}]);
    } catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (rows.length < 2) return;
    const actions = [];
    for (const row of rows) {
      const {article, action} = row;
      const date = chooseInstant(localScheduleInstants(row.due), row.occurrence);
      if (!date || date <= new Date()) {
        setProblem("Choose a future time for every action and select the occurrence when a local time repeats.");
        return;
      }
      const end = action === "withdraw" || !row.end ? undefined : chooseInstant(localScheduleInstants(row.end), row.endOccurrence);
      if (action !== "withdraw" && row.end && (!end || end <= date)) {
        setProblem("Choose a valid end time after publication. If the local time repeats, choose its occurrence.");
        return;
      }
      actions.push({
        content_id:article.content_id, expected_version:article.version, expected_generation:article.schedule_generation,
        action, due_at:date.toISOString(), end_at:end?.toISOString(), timezone,
        ...(action === "withdraw" ? {revision:article.published_revision} : {revision:row.revision, path:row.path, visibility:row.visibility}),
        expected_public_revision:action === "publish" ? undefined : article.published_revision,
        expected_publication_generation:article.generation ?? 0,
      });
    }
    setBusy(true); setProblem("");
    try { saved(await api<Campaign>(endpoint, "POST", {campaign_id:id, title, actions})); }
    catch (error) { setProblem(errorText(error)); }
    finally { setBusy(false); }
  };
  return <form className="ps-panel" onSubmit={event => void submit(event)}>
    <label>{t("Campaign name")}<input required maxLength={255} value={title} disabled={busy} onChange={event => {setTitle(event.target.value); changed();}}/></label>
    {rows.map(row => <CampaignActionFields key={row.article.content_id} row={row} disabled={busy} change={updated => {
      setRows(previous => previous.map(item => item.article.content_id === updated.article.content_id ? updated : item)); changed();
    }} remove={() => {setRows(previous => previous.filter(item => item.article.content_id !== row.article.content_id)); changed();}}/>)}
    {rows.length < maxMembers && <ReferencePicker kind="article" label={t("Campaign article")} value="" disabled={busy} autoOpen={false}
      loading={false} loadFailed={false} chooseLabel={t("Add campaign article")} selectedIDs={new Set(rows.map(row => row.article.content_id))}
      onChange={id => void add(id)}/>}
    {problem && <p className="ps-notice" role="alert">{problem === "Choose a valid end time after publication. If the local time repeats, choose its occurrence." || problem === "Choose a future time for every action and select the occurrence when a local time repeats." ? t(problem) : <span lang="en">{problem}</span>}</p>}
    <div className="ps-actions">
      <button type="submit" className="ps-primary" disabled={busy || rows.length < 2}>{t("Propose campaign")}</button>
      <button type="button" disabled={busy} onClick={cancel}>{t("Cancel campaign plan")}</button>
    </div>
  </form>;
}

function CampaignActionFields({row, disabled, change, remove}: {
  row: ProposalRow; disabled: boolean; change: (updated: ProposalRow) => void; remove: () => void;
}) {
  const t = useMessages(messages);
  const {locale} = useDeskLanguage();
  const instants = useMemo(() => localScheduleInstants(row.due), [row.due]);
  const endInstants = useMemo(() => localScheduleInstants(row.end), [row.end]);
  const withdraw = row.action === "withdraw";
  return <fieldset disabled={disabled}>
    <legend><span lang={row.article.title ? row.article.locale : locale} dir="auto">{row.article.title || t("Untitled article")}</span> · {row.article.locale}</legend>
    {row.article.published_revision ? <label>{t("Campaign action")}<select aria-label={t("Campaign action")} value={row.action}
      onChange={event => change({...row, action:event.target.value as Action})}>
      <option value="replace">{t(labels.replace)}</option><option value="withdraw">{t(labels.withdraw)}</option>
    </select></label> : <p>{t(labels.publish)}</p>}
    {withdraw ? <p>{t("Live revision")} {String(row.article.published_revision)}</p> : <>
      <label>{t("Revision")}<input type="number" required min={1} max={row.article.draft_revision} value={row.revision || ""}
        onChange={event => change({...row, revision:Number(event.target.value)})}/></label>
      <label>{t("Publication path")}<input required value={row.path} onChange={event => change({...row, path:event.target.value})}/></label>
      <label>{t("Visibility")}<select aria-label={t("Visibility")} value={row.visibility} onChange={event => change({...row, visibility:event.target.value})}>
        <option value="public">{t("Public")}</option><option value="private">{t("Private")}</option>
      </select></label>
    </>}
    <label>{t("Due at ({timezone})", {timezone})}<input type="datetime-local" required value={row.due}
      onChange={event => change({...row, due:event.target.value, occurrence:""})}/></label>
    <ScheduleOccurrence label={t("Due time occurrence")} instants={instants} value={row.occurrence} disabled={disabled}
      onChange={occurrence => change({...row, occurrence})}/>
    {!withdraw && <>
      <label>{t("End at (optional)")}<input type="datetime-local" value={row.end}
        onChange={event => change({...row, end:event.target.value, endOccurrence:""})}/></label>
      <ScheduleOccurrence label={t("End time occurrence")} instants={endInstants} value={row.endOccurrence} disabled={disabled}
        onChange={endOccurrence => change({...row, endOccurrence})}/>
    </>}
    <button type="button" onClick={remove}>{t("Remove campaign article")}</button>
  </fieldset>;
}
