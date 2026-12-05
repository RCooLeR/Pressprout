import {useEffect, useRef, useState} from "react";
import {api, APIError, errorText, can} from "../../api";
import type {ContentType, Session} from "../../api";
import {useMessages} from "../../desk-language";
import {defineMessages} from "../../desk-language-packs";

const screenMessages = defineMessages("features/seo/seo-drafts#screen", [
  "Search title",
  "Search description",
  "Social title",
  "Social description",
  "Twitter title",
  "Twitter description",
  "No index",
  "No follow",
  "Select {title}",
  "Your session changed. Sign in again before continuing.",
  "Applied locally to {count} selected drafts. Review the changes before saving.",
  "{saved} saved · {failed} failed",
  "Untitled draft",
  "No override",
  "Select",
  "Open draft",
  "{type_key} · {locale} · Revision {draft_revision}",
  "This draft’s SEO metadata cannot be edited here.",
  "Social metadata and crawler directives",
  "Compare SEO changes",
  "Review the saved draft before deciding which of your changes to keep.",
  "Field",
  "Previous",
  "Saved now",
  "Your change",
  "Keep proposed changes for review",
  "Use saved SEO",
  "This draft changed while you were editing.",
  "This draft changed while you were editing. Copy your changes before reloading the list.",
  "SEO drafts",
  "Empty text fields use the published site’s fallback metadata. Saving creates draft changes for review.",
  "Working with SEO drafts…",
  "Filter SEO drafts",
  "Content type",
  "All content types",
  "Locale",
  "Load drafts",
  "Apply to selected drafts",
  "SEO field",
  "Choose a field",
  "Value",
  "Choose a value",
  "On",
  "Off",
  "Apply to {selectedCount} selected",
  "Clear selected override",
  "Save changed drafts",
  "Drafts with unsaved changes: {count}",
  "Unsaved changes",
  "No matching drafts.",
  "Load more drafts",
]);

const labels = {
  title: "Search title", description: "Search description",
  social_title: "Social title", social_description: "Social description",
  twitter_title: "Twitter title", twitter_description: "Twitter description",
  noindex: "No index", nofollow: "No follow",
} as const;
type Field = keyof typeof labels;
type Value = string | boolean;
type Changes = Partial<Record<Field, Value>>;
interface Draft {
  content_id: string; type_key: string; locale: string; title: string;
  version: number; draft_revision: number; seo: Changes; editable: boolean;
}
interface Page {items: Draft[]; next?: string;}
interface Row {base: Draft; changes: Changes; saved?: Draft; issue?: string; stale?: boolean;}
interface Filters {type: string; locale: string;}
const emptyFilters = {type: "", locale: ""};
const fields = Object.keys(labels) as Field[];
const isFlag = (field: Field) => field === "noindex" || field === "nofollow";
const currentValue = (draft: Draft, field: Field) => draft.seo?.[field] ?? (isFlag(field) ? false : "");
const hasChanges = (row: Row) => Object.keys(row.changes).length > 0;
const editable = (row: Row) => row.base.editable && !row.stale;

function edit(row: Row, field: Field, value: Value): Row {
  const changes = {...row.changes};
  if (value === currentValue(row.base, field)) delete changes[field];
  else changes[field] = value;
  return {...row, changes, issue: undefined};
}

function account(session: Session) {
  return [session.site_id, session.user_id, session.username, session.role, session.locale, session.content_id, can(session, "seo")];
}

function DraftRow({row, selected, onSelect, onUpdate, onOpen}: {
  row: Row; selected: boolean; onSelect: (value: boolean) => void;
  onUpdate: (row: Row) => void; onOpen: (id: string) => void;
}) {
  const t = useMessages(screenMessages);
  const displayValue = (value: Value) => typeof value === "boolean" ? t(value ? "On" : "Off") : value || t("No override");
  const {base, saved, changes} = row;
  const title = base.title || t("Untitled draft");
  const control = (field: Field) => {
    const value = changes[field] ?? currentValue(base, field);
    return <label key={field}>{t(labels[field])}
      {isFlag(field) ? <input type="checkbox" checked={Boolean(value)} disabled={!editable(row)}
        onChange={event => onUpdate(edit(row, field, event.target.checked))} /> :
        <input value={String(value)} placeholder={t("No override")} disabled={!editable(row)}
          onChange={event => onUpdate(edit(row, field, event.target.value))} />}
    </label>;
  };
  const reconcile = (keep: boolean) => {
    if (!saved) return;
    const rebased = {base: saved, changes: {}};
    onUpdate(keep ? fields.reduce((result, field) => {
      const value = changes[field];
      return value === undefined ? result : edit(result, field, value);
    }, rebased) : rebased);
  };

  return <article className="ps-panel ps-seo-row" aria-labelledby={`seo-${base.content_id}`}>
    <div className="ps-section-heading">
      <h2 id={`seo-${base.content_id}`}>{title}</h2>
      <div className="ps-actions">
        <label className="ps-seo-selection"><input type="checkbox" aria-label={t("Select {title}", {title})}
          checked={selected && editable(row)} disabled={!editable(row)} onChange={event => onSelect(event.target.checked)} /> {t("Select")}</label>
        <button type="button" onClick={() => onOpen(base.content_id)}>{t("Open draft")}</button>
      </div>
    </div>
    <p className="ps-muted">{t("{type_key} · {locale} · Revision {draft_revision}", {type_key: base.type_key, locale: base.locale, draft_revision: String(base.draft_revision)})}{hasChanges(row) && " · " + t("Unsaved changes")}</p>
    {!base.editable && <p>{t("This draft’s SEO metadata cannot be edited here.")}</p>}
    <div className="ps-seo-fields">{control("title")}{control("description")}</div>
    <details>
      <summary>{t("Social metadata and crawler directives")}</summary>
      <div className="ps-seo-fields">{fields.slice(2).map(control)}</div>
    </details>
    {row.issue && <p role="alert" className="ps-notice">{row.issue}</p>}
    {saved && <section aria-label={t("Compare SEO changes")}>
      <p>{t("Review the saved draft before deciding which of your changes to keep.")}</p>
      <table className="ps-seo-compare">
        <thead><tr><th scope="col">{t("Field")}</th><th scope="col">{t("Previous")}</th><th scope="col">{t("Saved now")}</th><th scope="col">{t("Your change")}</th></tr></thead>
        <tbody>{fields.filter(field => changes[field] !== undefined).map(field => <tr key={field}>
          <th scope="row">{t(labels[field])}</th>
          <td>{displayValue(currentValue(base, field))}</td>
          <td>{displayValue(currentValue(saved, field))}</td>
          <td>{displayValue(changes[field]!)}</td>
        </tr>)}</tbody>
      </table>
      <div className="ps-actions">
        <button type="button" disabled={!saved.editable} onClick={() => reconcile(true)}>{t("Keep proposed changes for review")}</button>
        <button type="button" onClick={() => reconcile(false)}>{t("Use saved SEO")}</button>
      </div>
    </section>}
  </article>;
}

export function SEODrafts({types, session, onOpen, onDirty, onBusy}: {
  types: ContentType[]; session: Session; onOpen: (id: string) => void;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(screenMessages);
  const [rows, setRows] = useState<Row[]>([]);
  const [next, setNext] = useState("");
  const [filters, setFilters] = useState(emptyFilters);
  const [applied, setApplied] = useState(emptyFilters);
  const [selection, setSelection] = useState<Record<string, boolean>>({});
  const [bulkField, setBulkField] = useState<Field | "">("");
  const [bulkValue, setBulkValue] = useState("");
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [sessionChanged, setSessionChanged] = useState(false);
  const active = useRef<AbortController | null>(null);
  const dirty = rows.some(hasChanges);
  const selectedCount = rows.filter(row => editable(row) && selection[row.base.content_id]).length;
  const ready = rows.filter(row => editable(row) && hasChanges(row));

  useEffect(() => {onDirty(dirty);}, [dirty, onDirty]);

  async function verifySession(signal: AbortSignal) {
    const current = await api<Session>("/session", "GET", undefined, undefined, signal);
    if (JSON.stringify(account(current)) !== JSON.stringify(account(session))) {
      throw new APIError(401, "Your account or permissions changed.");
    }
  }

  async function run(work: (signal: AbortSignal) => Promise<void>) {
    if (active.current || sessionChanged) return;
    const request = new AbortController();
    active.current = request;
    setBusy(true); onBusy(true); setProblem(""); setNotice("");
    try {
      await work(request.signal);
    } catch (error) {
      if (!request.signal.aborted) {
        if (error instanceof APIError && error.status === 401) {
          setSessionChanged(true);
          setProblem(t("Your session changed. Sign in again before continuing."));
        } else setProblem(errorText(error));
      }
    } finally {
      if (!request.signal.aborted) {
        active.current = null;
        setBusy(false); onBusy(false);
      }
    }
  }

  function load(target: Filters, after = "") {
    if (!after && dirty && !window.confirm("Discard unsaved SEO changes and reload drafts?")) return;
    void run(async signal => {
      await verifySession(signal);
      const query = new URLSearchParams({limit: "25"});
      if (target.type) query.set("type", target.type);
      if (target.locale) query.set("locale", target.locale);
      if (after) query.set("after", after);
      const page = await api<Page>(`/seo/drafts?${query}`, "GET", undefined, undefined, signal);
      if (signal.aborted) return;
      const loaded = page.items.map(base => ({base, changes: {}}));
      setRows(previous => after ? [...previous, ...loaded.filter(row =>
        !previous.some(item => item.base.content_id === row.base.content_id))] : loaded);
      setNext(page.next ?? "");
      setApplied(target);
      if (!after) setSelection({});
    });
  }

  useEffect(() => {
    load(emptyFilters);
    return () => {
      active.current?.abort();
      active.current = null;
      onBusy(false);
    };
  }, []);

  const update = (row: Row) => setRows(previous => previous.map(item => item.base.content_id === row.base.content_id ? row : item));
  const applyBulk = (clear: boolean) => {
    if (!bulkField) return;
    const value = isFlag(bulkField) ? !clear && bulkValue === "true" : clear ? "" : bulkValue;
    setRows(previous => previous.map(row => editable(row) && selection[row.base.content_id] ? edit(row, bulkField, value) : row));
    setNotice(t("Applied locally to {count} selected drafts. Review the changes before saving.", {count: selectedCount}));
  };

  function save() {
    void run(async signal => {
      let savedCount = 0;
      let failedCount = 0;
      for (const row of ready) {
        const {content_id, version} = row.base;
        try {
          // Check identity between writes so a changed login cannot continue the queue.
          await verifySession(signal);
          const base = await api<Draft>(`/content/${content_id}/seo`, "PATCH", row.changes, version, signal);
          if (signal.aborted) return;
          update({base, changes: {}});
          savedCount++;
        } catch (error) {
          if (signal.aborted) return;
          if (error instanceof APIError && error.status === 401) throw error;
          failedCount++;
          if (error instanceof APIError && error.status === 412) {
            const latest = error.payload as Draft | undefined;
            const saved = latest?.content_id === content_id && latest.version !== undefined ? latest : undefined;
            update({...row, stale: true, saved, issue: saved ? t("This draft changed while you were editing.") :
              t("This draft changed while you were editing. Copy your changes before reloading the list.")});
          } else update({...row, issue: errorText(error)});
        } finally {
          if (!signal.aborted) setNotice(t("{saved} saved · {failed} failed", {saved: savedCount, failed: failedCount}));
        }
      }
    });
  }

  return <main className="ps-main" id="main">
    <h1>{t("SEO drafts")}</h1>
    <p>{t("Empty text fields use the published site’s fallback metadata. Saving creates draft changes for review.")}</p>
    {problem && <p role="alert" className="ps-notice">{problem}</p>}
    {notice && <p role="status" className="ps-notice">{notice}</p>}
    {busy && <p role="status">{t("Working with SEO drafts…")}</p>}
    <fieldset className="ps-seo-workspace" disabled={busy || sessionChanged}>
      <form className="ps-lookup-form" aria-label={t("Filter SEO drafts")} onSubmit={event => {
        event.preventDefault(); load({type: filters.type, locale: filters.locale.trim()});
      }}>
        <label>{t("Content type")}<select value={filters.type} onChange={event => setFilters({...filters, type: event.target.value})}>
          <option value="">{t("All content types")}</option>
          {types.map(type => <option key={type.type_id} value={type.key}>{type.label}</option>)}
        </select></label>
        <label className="ps-locale-field">{t("Locale")}<input value={filters.locale} onChange={event => setFilters({...filters, locale: event.target.value})} /></label>
        <div className="ps-actions"><button type="submit">{t("Load drafts")}</button></div>
      </form>
      {rows.length > 0 && <>
        <fieldset className="ps-panel">
          <legend>{t("Apply to selected drafts")}</legend>
          <div className="ps-form-row">
            <label>{t("SEO field")}<select value={bulkField} onChange={event => {setBulkField(event.target.value as Field | ""); setBulkValue("");}}>
              <option value="">{t("Choose a field")}</option>
              {fields.map(field => <option key={field} value={field}>{t(labels[field])}</option>)}
            </select></label>
            {bulkField && <label>{t("Value")}{isFlag(bulkField) ? <select value={bulkValue} onChange={event => setBulkValue(event.target.value)}>
              <option value="">{t("Choose a value")}</option><option value="true">{t("On")}</option><option value="false">{t("Off")}</option>
            </select> : <input value={bulkValue} onChange={event => setBulkValue(event.target.value)} />}</label>}
          </div>
          <div className="ps-actions">
            <button type="button" disabled={!selectedCount || !bulkField || !bulkValue.trim()} onClick={() => applyBulk(false)}>{t("Apply to {selectedCount} selected", {selectedCount})}</button>
            <button type="button" disabled={!selectedCount || !bulkField} onClick={() => applyBulk(true)}>{t("Clear selected override")}</button>
          </div>
        </fieldset>
        {rows.map(row => <DraftRow key={row.base.content_id} row={row} selected={!!selection[row.base.content_id]}
          onSelect={value => setSelection(previous => ({...previous, [row.base.content_id]: value}))}
          onUpdate={update} onOpen={onOpen} />)}
        <div className="ps-actions ps-form-footer">
          <button type="button" className="ps-primary" disabled={!ready.length} onClick={save}>{t("Save changed drafts")}</button>
          {dirty && <span>{t("Drafts with unsaved changes: {count}", {count: rows.filter(hasChanges).length})}</span>}
        </div>
      </>}
      {!rows.length && !problem && !busy && <p>{t("No matching drafts.")}</p>}
      {next && <button type="button" onClick={() => load(applied, next)}>{t("Load more drafts")}</button>}
    </fieldset>
  </main>;
}
