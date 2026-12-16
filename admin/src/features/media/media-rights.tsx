import {useEffect, useRef, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "../../api";
import {ReferenceUsage, usageStages} from "../../reference-usage";
import type {UsageStage} from "../../reference-usage";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {mediaRightsMessages} from "./media-rights-messages";

export interface RightsSelection {version_id: string; name: string; territory: string;}

interface RightsTerms {
  creator: string; credit: string; license: string; source: string; use_scope: string;
  valid_from?: string; expires_at?: string;
}

interface Rights extends RightsTerms, RightsSelection {
  file_id: string; rights_revision: number; changed_at?: string;
}

type RightsPage<T> = {items: Rights[]; next?: T};
const territoryPattern = "GLOBAL|[A-Z]{2}";
const textFields = [
  ["creator", "Creator", 255], ["credit", "Credit", 255], ["license", "License", 255],
  ["source", "Source", 1024], ["use_scope", "Permitted uses", 1024],
] as const satisfies readonly (readonly [string, keyof typeof mediaRightsMessages, number])[];

function utcInput(value?: string) {
  return value?.slice(0, 19) ?? "";
}

function utcStamp(value: string, previous?: string) {
  if (!value) return undefined;
  // Date controls show whole seconds. Retain finer stored precision when the
  // operator saves a different field without touching this time.
  if (value === utcInput(previous) || value === utcInput(previous).slice(0, 16)) return previous;
  return new Date(value + "Z").toISOString();
}

/** A rights time in the desk language. Rights are entered in UTC, so they are shown in UTC too: "1 груд. 2026 р., 14:00 UTC". */
function displayTime(value: string | undefined, locale: string) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value
    : new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "short", timeZone: "UTC"}).format(date) + " UTC";
}

/** A territory code's region name, such as "UA" → "Україна". */
function regionName(code: string, locale: string) {
  if (!/^[A-Z]{2}$/.test(code)) return "";
  try { return new Intl.DisplayNames([locale], {type: "region"}).of(code) ?? ""; } catch { return ""; }
}

export function MediaRightsEditor({selection, close, select, onDirty}: {
  onDirty: (value: boolean) => void;
  selection: RightsSelection; close: () => void; select: (value: RightsSelection) => void;
}) {
  const t = useMessages(mediaRightsMessages);
  const {locale} = useDeskLanguage();
  const [territory, setTerritory] = useState(selection.territory);
  const [saved, setSaved] = useState<Rights>();
  const [terms, setTerms] = useState<RightsTerms>({creator:"", credit:"", license:"", source:"", use_scope:""});
  const [validFrom, setValidFrom] = useState("");
  const [expiresAt, setExpiresAt] = useState("");
  const [status, setStatus] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const [history, setHistory] = useState<RightsPage<number>>();
  const endpoint = `/media/versions/${selection.version_id}/rights`;
  const scope = `territory=${encodeURIComponent(selection.territory)}`;

  const dirty = !!saved && (textFields.some(([key]) => terms[key] !== saved[key])
    || validFrom !== utcInput(saved.valid_from) || expiresAt !== utcInput(saved.expires_at));
  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);

  function receive(rights: Rights) {
    setSaved(rights);
    setTerms({creator:rights.creator, credit:rights.credit, license:rights.license, source:rights.source, use_scope:rights.use_scope});
    setValidFrom(utcInput(rights.valid_from));
    setExpiresAt(utcInput(rights.expires_at));
    setStale(false);
  }

  useEffect(() => {
    const controller = new AbortController();
    api<Rights>(endpoint+"?"+scope, "GET", undefined, undefined, controller.signal).then(receive, error => {
      if (!controller.signal.aborted) setProblem(errorText(error));
    });
    return () => controller.abort();
  }, [endpoint, scope]);

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!saved) return;
    setBusy(true); setProblem(""); setStatus("");
    try {
      const rights = await api<Rights>(endpoint+"?"+scope, "PUT", {
        ...terms, valid_from:utcStamp(validFrom, saved.valid_from), expires_at:utcStamp(expiresAt, saved.expires_at),
      }, saved.rights_revision);
      receive(rights);
      setHistory(previous=>previous ? {...previous, items:[rights, ...previous.items]} : previous);
      setStatus(t("Rights terms saved."));
    } catch (error) {
      setProblem(errorText(error));
      setStale(error instanceof APIError && error.status === 412);
    } finally {setBusy(false);}
  }

  async function reload() {
    setBusy(true); setProblem(""); setStatus("");
    try {receive(await api<Rights>(endpoint+"?"+scope));}
    catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  async function readHistory(before?: number) {
    setBusy(true); setProblem("");
    try {
      const page = await api<RightsPage<number>>(endpoint+"/history?"+scope+(before ? `&before=${before}` : ""));
      setHistory(previous => before ? {items:[...(previous?.items ?? []), ...page.items], next:page.next} : page);
    } catch (error) {setProblem(errorText(error));}
    finally {setBusy(false);}
  }

  return <section className="ps-panel ps-media-rights" id="media-panel-rights" tabIndex={-1} aria-label={t("Media rights editor")} lang={locale}>
    <h2>{t("Rights for {name}", {name: selection.name})}</h2>
    <button type="button" className="rc-button" disabled={busy} onClick={close}>{t("Close rights")}</button>
    <form className="ps-form-row" onSubmit={event => {event.preventDefault(); select({...selection, territory});}}>
      <label>{t("Rights territory")}<input value={territory} onChange={event=>setTerritory(event.target.value.toUpperCase())}
        required pattern={territoryPattern} maxLength={6} disabled={busy} /></label>
      <button type="submit" disabled={busy || territory===selection.territory} className="rc-button">{t("Load territory")}</button>
    </form>
    {problem && <p role="alert" className="ps-notice" lang="en">{problem}</p>}
    {status && <p role="status" className="ps-notice ps-success">{status}</p>}
    {stale && <button type="button" className="rc-button" disabled={busy} onClick={()=>void reload()}>{t("Reload saved rights")}</button>}
    {!saved && !problem && <p role="status">{t("Loading media rights…")}</p>}
    {saved && <form onSubmit={event=>void save(event)} aria-label={t("Edit rights terms")}>
      <p>{saved.rights_revision ? t("Rights revision {revision}", {revision: saved.rights_revision}) : t("New rights terms")} · {selection.territory}</p>
      <div className="ps-form-row">
        {textFields.map(([key,label,max])=><label key={key}>{t(label)}<input value={terms[key]} maxLength={max} disabled={busy}
          onChange={event=>setTerms(previous=>({...previous,[key]:event.target.value}))} /></label>)}
        <label>{t("Valid from (UTC)")}<input type="datetime-local" step="1" value={validFrom} disabled={busy} onChange={event=>setValidFrom(event.target.value)} /></label>
        <label>{t("Expires at (UTC)")}<input type="datetime-local" step="1" value={expiresAt} disabled={busy} onChange={event=>setExpiresAt(event.target.value)} /></label>
      </div>
      <button type="submit" className="rc-button rc-button-primary" disabled={busy || stale}>{t("Save rights")}</button>
    </form>}
    {saved?.rights_revision ? <details onToggle={event=>{if (event.currentTarget.open && !history) void readHistory();}}>
      <summary>{t("Rights history")}</summary>
      {history && <ul>{history.items.map(item=><li key={item.rights_revision}>
        <strong>{t("Revision {revision}", {revision: item.rights_revision})}</strong> · {displayTime(item.changed_at, locale)}
        <p>{[item.credit, item.license, item.use_scope].filter(Boolean).join(" · ")}</p>
        <p>{t("{from} to {to}", {from: displayTime(item.valid_from, locale), to: displayTime(item.expires_at, locale)})}</p>
      </li>)}</ul>}
      {history?.next && <button type="button" disabled={busy} onClick={()=>void readHistory(history.next)} className="rc-button">{t("Older rights terms")}</button>}
    </details> : null}
  </section>;
}

type ExpiryItem = RightsSelection & {expires_at: string; file_id?: string};
type ExpiryPage = {items: ExpiryItem[]; next?: string};
type ExpiryReportProps = {
  open: (selection: ExpiryItem) => void;
  usage?: (asset: ExpiryItem) => void;
} | {
  onOpen: (id: string) => void;
  canEdit: boolean;
  canPublish: boolean;
};

export function MediaExpiryReport(props: ExpiryReportProps) {
  const t = useMessages(mediaRightsMessages);
  const {locale} = useDeskLanguage();
  const editorial = "onOpen" in props;
  const [from, setFrom] = useState(() => utcInput(new Date().toISOString()));
  const [to, setTo] = useState(() => utcInput(new Date(Date.now() + 30*24*60*60*1000).toISOString()));
  const [territory, setTerritory] = useState("");
  const [stage, setStage] = useState<UsageStage>("draft");
  const [report, setReport] = useState<ExpiryPage>();
  const [filter, setFilter] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const activeRequest = useRef<AbortController | null>(null);
  useEffect(() => () => activeRequest.current?.abort(), []);
  // Show the next 30 days at once instead of an empty report.
  useEffect(() => {
    const params = new URLSearchParams({from: new Date(from + "Z").toISOString(), to: new Date(to + "Z").toISOString()});
    if (editorial) params.set("scope", stage);
    void query(params.toString());
  }, []);

  function clearReport() {
    activeRequest.current?.abort();
    setReport(undefined);
    setBusy(false);
    setProblem("");
  }

  async function query(params: string, cursor?: string) {
    activeRequest.current?.abort();
    const controller = new AbortController();
    activeRequest.current = controller;
    setBusy(true); setProblem("");
    try {
      const endpoint = editorial ? "/editorial/media-rights/expiring" : "/media/rights/expiring";
      const page = await api<ExpiryPage>(endpoint+"?"+params+(cursor ? "&after="+encodeURIComponent(cursor) : ""),
        "GET", undefined, undefined, controller.signal);
      if (controller.signal.aborted) return;
      setReport(previous => cursor ? {items:[...(previous?.items ?? []), ...page.items], next:page.next} : page);
      setFilter(params);
    } catch (error) {if (!controller.signal.aborted) setProblem(errorText(error));}
    finally {if (!controller.signal.aborted) setBusy(false);}
  }

  function find(event: FormEvent) {
    event.preventDefault();
    clearReport();
    try {
      const params = new URLSearchParams({from:new Date(from+"Z").toISOString(), to:new Date(to+"Z").toISOString()});
      if (new Date(from+"Z") >= new Date(to+"Z")) {
        setProblem(t("Enter an end time after the start time."));
        return;
      }
      if (territory) params.set("territory", territory);
      if (editorial) params.set("scope", stage);
      void query(params.toString());
    } catch {setProblem(t("Enter a valid UTC start and end."));}
  }

  return <section className="ps-panel ps-media-expiry" aria-label={t("Media rights expiration")} lang={locale}>
    {editorial ? <h1>{t("Expiring media rights")}</h1> : <h2>{t("Expiring media rights")}</h2>}
    <form className="ps-form-row" onSubmit={find}>
      {editorial && <label>{t("Revision selection")}<select value={stage} onChange={event => {clearReport(); setStage(event.target.value as UsageStage);}}>
        {Object.entries(usageStages).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select></label>}
      <label>{t("From (UTC, inclusive)")}<input type="datetime-local" required step="1" value={from} disabled={!editorial && busy}
        onChange={event => {if (editorial) clearReport(); setFrom(event.target.value);}} /></label>
      <label>{t("Until (UTC, exclusive)")}<input type="datetime-local" required step="1" value={to} disabled={!editorial && busy}
        onChange={event => {if (editorial) clearReport(); setTo(event.target.value);}} /></label>
      <label>{t("Filter by territory")}<input value={territory} pattern={territoryPattern} maxLength={6} disabled={!editorial && busy}
        onChange={event => {if (editorial) clearReport(); setTerritory(event.target.value.toUpperCase());}} />
        {regionName(territory, locale) && <small className="ps-muted">{regionName(territory, locale)}</small>}</label>
      <button type="submit" className="rc-button" disabled={busy}>{t("Find expiring rights")}</button>
    </form>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {busy && <p role="status">{t("Loading expiration report…")}</p>}
    {report?.items.length === 0 && <p role="status">{t("No rights expire in this interval.")}</p>}
    {!!report?.items.length && <ul>{report.items.map(item=><li key={item.version_id+"-"+item.territory}>
      <strong>{item.name}</strong> · {item.territory} · <time dateTime={item.expires_at}>{displayTime(item.expires_at, locale)}</time>
      {editorial ? <ReferenceUsage endpoint={`/media/versions/${item.version_id}/usage`} onOpen={props.onOpen} stage={stage}
        summaryLabel={t("Where used for {name}, {territory}", {name: item.name, territory: item.territory})}
        change={props.canEdit && stage === "draft" ? {kind:"media", id:item.version_id} : undefined}
        previewMedia={props.canEdit || props.canPublish ? item.version_id : undefined}/> : <>
        <button type="button" className="rc-button" disabled={busy} onClick={()=>props.open(item)}>{t("Open rights")}</button>
        {props.usage && <button type="button" className="rc-button" disabled={busy} onClick={()=>props.usage?.(item)}>{t("View expiration usage")}</button>}
      </>}
    </li>)}</ul>}
    {report?.next && <button type="button" disabled={busy} onClick={()=>void query(filter, report.next)} className="rc-button">{t("More expirations")}</button>}
    {report && !editorial && <p className="ps-muted">{t("Review public and scheduled usage separately before choosing a replacement.")}</p>}
  </section>;
}
