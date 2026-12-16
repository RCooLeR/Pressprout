import {useEffect, useRef, useState} from "react";
import {FormActions, Notice, PostBox, ScreenHeader} from "@rcooler/react-admin";
import {api, APIError, errorText, can} from "../../api";
import type {ContentType, Session} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {applyPattern} from "./seo-api";
import {useAdminPatternLabels} from "../../desk/admin-pattern-labels";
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
  "Inherited",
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
  "All languages",
  "Select all ({count})",
  "SERP preview",
  "Hide preview",
  "Search engine snippet preview",
  "No custom meta description set — search engines will generate a snippet from the article content.",
  "You have unsaved SEO edits. Discard them and reload the draft list?",
  "Discard and reload",
  "Keep editing",
]);

const fieldLabels = {
  title: "Search title", description: "Search description",
  social_title: "Social title", social_description: "Social description",
  twitter_title: "Twitter title", twitter_description: "Twitter description",
  noindex: "No index", nofollow: "No follow",
} as const;
type Field = keyof typeof fieldLabels;
type Value = string | boolean;
type Changes = Partial<Record<Field, Value>>;
interface Draft {
  content_id: string; type_key: string; locale: string; title: string;
  version: number; draft_revision: number; seo: Changes; editable: boolean;
}
interface Page {items: Draft[]; next?: string;}
interface Row {base: Draft; changes: Changes; saved?: Draft; issue?: string; stale?: boolean;}
interface Filters {type: string; locale: string;}
const emptyFilters: Filters = {type: "", locale: ""};
const fields = Object.keys(fieldLabels) as Field[];
const isFlag = (field: Field) => field === "noindex" || field === "nofollow";
const currentValue = (draft: Draft, field: Field) => draft.seo?.[field] ?? (isFlag(field) ? false : "");
const hasChanges = (row: Row) => Object.keys(row.changes).length > 0;
const editable = (row: Row) => row.base.editable && !row.stale;

const recommendedLength: Partial<Record<Field, number>> = {
  title: 60,
  description: 160,
  social_title: 70,
  social_description: 200,
  twitter_title: 70,
  twitter_description: 200,
};

function edit(row: Row, field: Field, value: Value): Row {
  const changes = {...row.changes};
  if (value === currentValue(row.base, field)) delete changes[field];
  else changes[field] = value;
  return {...row, changes, issue: undefined};
}

function account(session: Session) {
  return [session.site_id, session.user_id, session.username, session.role, session.locale, can(session, "seo")];
}

function LengthBadge({value, max}: {value: string; max?: number}) {
  if (!max) return null;
  const len = value.length;
  const over = len > max;
  return <span className={`ps-seo-len ${over ? "is-over" : len > 0 ? "is-ok" : ""}`}>
    {len}/{max}
  </span>;
}

function DraftCard({row, defaults, selected, onSelect, onUpdate, onOpen}: {
  defaults?: Session["seo_preview"];
  row: Row; selected: boolean; onSelect: (value: boolean) => void;
  onUpdate: (row: Row) => void; onOpen: (id: string) => void;
}) {
  const t = useMessages(screenMessages);
  const [showSerp, setShowSerp] = useState(false);
  const displayValue = (value: Value) => typeof value === "boolean" ? t(value ? "On" : "Off") : value || t("No override");
  const {base, saved, changes} = row;
  const title = base.title || t("Untitled draft");
  const searchTitle = String(changes.title ?? currentValue(base, "title") ?? "");
  const searchDescription = String(changes.description ?? currentValue(base, "description") ?? "");
  const type = defaults?.types[base.type_key];
  const defaultTitle = applyPattern(type?.title_pattern || defaults?.title_pattern || "", title,
    defaults?.site_titles[base.locale], defaults?.title_separator);
  const defaultDescription = type?.description || defaults?.description;
  const isNoIndex = Boolean(changes.noindex ?? currentValue(base, "noindex"));
  const isNoFollow = Boolean(changes.nofollow ?? currentValue(base, "nofollow"));
  const dirty = hasChanges(row);

  const renderControl = (field: Field) => {
    const value = changes[field] ?? currentValue(base, field);
    if (isFlag(field)) {
      return <label key={field} className="ps-seo-draft-check">
        <input type="checkbox" className="form-check-input" checked={Boolean(value)} disabled={!editable(row)}
          onChange={event => onUpdate(edit(row, field, event.target.checked))}/>
        <span>{t(fieldLabels[field])}</span>
      </label>;
    }
    const text = String(value);
    const max = recommendedLength[field];
    const multiline = field === "description" || field === "social_description" || field === "twitter_description";
    return <label key={field} className="ps-seo-draft-field">
      <span className="ps-seo-draft-label">
        <span>{t(fieldLabels[field])}</span>
        <LengthBadge value={text} max={max}/>
      </span>
      {multiline
        ? <textarea className="form-control" rows={2} value={text} placeholder={t("No override")} disabled={!editable(row)}
          onChange={event => onUpdate(edit(row, field, event.target.value))}/>
        : <input className="form-control" value={text} placeholder={t("No override")} disabled={!editable(row)}
          onChange={event => onUpdate(edit(row, field, event.target.value))}/>}
    </label>;
  };

  const reconcile = (keep: boolean) => {
    if (!saved) return;
    const rebased: Row = {base: saved, changes: {}};
    onUpdate(keep ? fields.reduce((result, field) => {
      const value = changes[field];
      return value === undefined ? result : edit(result, field, value);
    }, rebased) : rebased);
  };

  return <article className={`ps-seo-draft-card ${dirty ? "is-dirty" : ""} ${selected ? "is-selected" : ""}`} aria-labelledby={`seo-${base.content_id}`}>
    <header className="ps-seo-draft-head">
      <div className="ps-seo-draft-title-group">
        <label className="ps-seo-draft-select">
          <input type="checkbox" className="form-check-input" aria-label={t("Select {title}", {title})}
            checked={selected && editable(row)} disabled={!editable(row)} onChange={event => onSelect(event.target.checked)}/>
        </label>
        <div className="ps-seo-draft-meta-block">
          <h2 id={`seo-${base.content_id}`}>{title}</h2>
          <p className="ps-seo-draft-meta">
            <span>{t("{type_key} · {locale} · Revision {draft_revision}", {type_key: base.type_key, locale: base.locale, draft_revision: String(base.draft_revision)})}</span>
            {dirty && <span className="ps-seo-tag ps-seo-tag-warn">{t("Unsaved changes")}</span>}
            {isNoIndex && <span className="ps-seo-tag ps-seo-tag-warn">noindex</span>}
            {isNoFollow && <span className="ps-seo-tag">nofollow</span>}
          </p>
        </div>
      </div>
      <div className="ps-seo-draft-actions">
        <button type="button" className="rc-button" onClick={() => setShowSerp(v => !v)}>
          {showSerp ? t("Hide preview") : t("SERP preview")}
        </button>
        <button type="button" className="rc-button" onClick={() => onOpen(base.content_id)}>{t("Open draft")}</button>
      </div>
    </header>

    {!base.editable && <Notice tone="info" inline>{t("This draft’s SEO metadata cannot be edited here.")}</Notice>}

    {showSerp && <div className="ps-seo-serp-preview" aria-label={t("Search engine snippet preview")}>
      <span className="ps-seo-serp-url">{window.location.origin}/{base.locale}/…</span>
      <strong className="ps-seo-serp-title">{searchTitle || defaultTitle}</strong>
      {!searchTitle && defaultTitle !== title && <small>{t("Inherited")}</small>}
      <p className="ps-seo-serp-desc">{searchDescription || defaultDescription || t("No custom meta description set — search engines will generate a snippet from the article content.")}</p>
      {!searchDescription && defaultDescription && <small>{t("Inherited")}</small>}
    </div>}

    <div className="ps-seo-draft-grid">
      {renderControl("title")}
      {renderControl("description")}
    </div>

    <details className="ps-seo-draft-more">
      <summary>{t("Social metadata and crawler directives")}</summary>
      <div className="ps-seo-draft-grid">{fields.slice(2, 6).map(renderControl)}</div>
      <div className="ps-seo-draft-flags">{fields.slice(6).map(renderControl)}</div>
    </details>

    {row.issue && <Notice tone="error" inline>{row.issue}</Notice>}

    {saved && <section className="ps-seo-draft-conflict" aria-label={t("Compare SEO changes")}>
      <Notice tone="warning" inline>{t("Review the saved draft before deciding which of your changes to keep.")}</Notice>
      <div className="ps-seo-table-wrap">
        <table className="ps-seo-table">
          <thead><tr><th scope="col">{t("Field")}</th><th scope="col">{t("Previous")}</th><th scope="col">{t("Saved now")}</th><th scope="col">{t("Your change")}</th></tr></thead>
          <tbody>{fields.filter(field => changes[field] !== undefined).map(field => <tr key={field}>
            <th scope="row">{t(fieldLabels[field])}</th>
            <td>{displayValue(currentValue(base, field))}</td>
            <td>{displayValue(currentValue(saved, field))}</td>
            <td>{displayValue(changes[field]!)}</td>
          </tr>)}</tbody>
        </table>
      </div>
      <div className="ps-seo-draft-actions">
        <button type="button" className="ps-primary btn btn-primary" disabled={!saved.editable} onClick={() => reconcile(true)}>{t("Keep proposed changes for review")}</button>
        <button type="button" className="rc-button" onClick={() => reconcile(false)}>{t("Use saved SEO")}</button>
      </div>
    </section>}
  </article>;
}

export function SEODrafts({types, session, onOpen, onDirty, onBusy}: {
  types: ContentType[]; session: Session; onOpen: (id: string) => void;
  onDirty: (dirty: boolean) => void; onBusy: (busy: boolean) => void;
}) {
  const t = useMessages(screenMessages);
  const {locale} = useDeskLanguage();
  const patternLabels = useAdminPatternLabels();
  const [rows, setRows] = useState<Row[]>([]);
  const [next, setNext] = useState("");
  const [filters, setFilters] = useState(emptyFilters);
  const [applied, setApplied] = useState(emptyFilters);
  const [siteLocales, setSiteLocales] = useState<string[]>([]);
  const [selection, setSelection] = useState<Record<string, boolean>>({});
  const [bulkField, setBulkField] = useState<Field | "">("");
  const [bulkValue, setBulkValue] = useState("");
  const [problem, setProblem] = useState("");
  const [notice, setNotice] = useState("");
  const [pendingReload, setPendingReload] = useState<Filters>();
  const [busy, setBusy] = useState(false);
  const [sessionChanged, setSessionChanged] = useState(false);
  const active = useRef<AbortController | null>(null);
  const dirty = rows.some(hasChanges);
  const editableRows = rows.filter(editable);
  const selectedCount = editableRows.filter(row => selection[row.base.content_id]).length;
  const allSelected = editableRows.length > 0 && selectedCount === editableRows.length;
  const ready = rows.filter(row => editable(row) && hasChanges(row));

  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => {
    const controller = new AbortController();
    api<{locales?: {locale: string}[]}>("/site/reading", "GET", undefined, undefined, controller.signal).then(res => {
      if (!controller.signal.aborted && Array.isArray(res.locales)) {
        setSiteLocales(res.locales.map(l => l.locale));
      }
    }, () => {});
    return () => controller.abort();
  }, []);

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

  function load(target: Filters, after = "", force = false) {
    if (!after && dirty && !force) {
      setPendingReload(target);
      return;
    }
    setPendingReload(undefined);
    void run(async signal => {
      await verifySession(signal);
      // Ten at a time: each draft card is tall (search preview and fields), so 25 made a 6,600 px page.
      const query = new URLSearchParams({limit: "10"});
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
    load(emptyFilters, "", true);
    return () => {
      active.current?.abort();
      active.current = null;
      onBusy(false);
    };
  }, []);

  const update = (row: Row) => setRows(previous => previous.map(item => item.base.content_id === row.base.content_id ? row : item));
  const toggleAll = (checked: boolean) => {
    const nextSel: Record<string, boolean> = {};
    if (checked) for (const row of editableRows) nextSel[row.base.content_id] = true;
    setSelection(nextSel);
  };
  const applyBulk = (clear: boolean) => {
    if (!bulkField) return;
    const value = isFlag(bulkField) ? !clear && bulkValue === "true" : clear ? "" : bulkValue;
    setRows(previous => previous.map(row => editable(row) && selection[row.base.content_id] ? edit(row, bulkField, value) : row));
    setNotice(t("Applied locally to {count} selected drafts. Review the changes before saving.", {count: selectedCount}));
  };

  function save() {
    void run(async signal => {
      await verifySession(signal);
      let savedCount = 0;
      let failedCount = 0;
      for (const row of ready) {
        const {content_id, version} = row.base;
        try {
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

  return <main className="ps-main ps-seo-screen ps-seo-drafts" id="main" lang={locale}>
    <ScreenHeader title={t("SEO drafts")} actions={ready.length > 0 ? <button type="button" className="ps-primary btn btn-primary" disabled={busy || sessionChanged} onClick={save}>
      {t("Save changed drafts")} ({ready.length})
    </button> : undefined}>
      {problem && <Notice tone="error" dismissLabel={patternLabels.dismiss} onDismiss={() => setProblem("")}>{problem}</Notice>}
      {notice && <Notice tone="success" dismissLabel={patternLabels.dismiss} onDismiss={() => setNotice("")}>{notice}</Notice>}
      {pendingReload && <Notice tone="warning">
        <p>{t("You have unsaved SEO edits. Discard them and reload the draft list?")}</p>
        <div className="ps-seo-draft-actions">
          <button type="button" className="rc-button" onClick={() => load(pendingReload, "", true)}>{t("Discard and reload")}</button>
          <button type="button" className="rc-button" onClick={() => setPendingReload(undefined)}>{t("Keep editing")}</button>
        </div>
      </Notice>}
    </ScreenHeader>

    <p className="ps-seo-note">{t("Empty text fields use the published site’s fallback metadata. Saving creates draft changes for review.")}</p>

    <PostBox title={t("Filter SEO drafts")}>
      <form className="ps-seo-draft-toolbar" aria-label={t("Filter SEO drafts")} onSubmit={event => {
        event.preventDefault(); load({type: filters.type, locale: filters.locale.trim()});
      }}>
        <label className="ps-seo-draft-filter">
          <span>{t("Content type")}</span>
          <select className="form-select" value={filters.type} disabled={busy || sessionChanged} onChange={event => setFilters({...filters, type: event.target.value})}>
            <option value="">{t("All content types")}</option>
            {types.map(type => <option key={type.type_id} value={type.key}>{type.label}</option>)}
          </select>
        </label>
        <label className="ps-seo-draft-filter">
          <span>{t("Locale")}</span>
          {siteLocales.length > 0
            ? <select className="form-select" value={filters.locale} disabled={busy || sessionChanged} onChange={event => setFilters({...filters, locale: event.target.value})}>
              <option value="">{t("All languages")}</option>
              {siteLocales.map(loc => <option key={loc} value={loc}>{loc}</option>)}
            </select>
            : <input className="form-control" value={filters.locale} disabled={busy || sessionChanged} placeholder="en" onChange={event => setFilters({...filters, locale: event.target.value})}/>}
        </label>
        <div className="ps-seo-draft-filter-actions">
          <button type="submit" className="rc-button" disabled={busy || sessionChanged}>{t("Load drafts")}</button>
          {editableRows.length > 0 && <label className="ps-seo-draft-check">
            <input type="checkbox" className="form-check-input" checked={allSelected} disabled={busy || sessionChanged} onChange={e => toggleAll(e.target.checked)}/>
            <span>{t("Select all ({count})", {count: editableRows.length})}</span>
          </label>}
        </div>
      </form>
    </PostBox>

    {busy && <p role="status">{t("Working with SEO drafts…")}</p>}

    {selectedCount > 0 && <PostBox title={`${t("Apply to selected drafts")} (${selectedCount})`} className="ps-seo-bulk-box">
      <div className="ps-seo-draft-toolbar">
        <label className="ps-seo-draft-filter">
          <span>{t("SEO field")}</span>
          <select className="form-select" value={bulkField} disabled={busy || sessionChanged} onChange={event => { setBulkField(event.target.value as Field | ""); setBulkValue(""); }}>
            <option value="">{t("Choose a field")}</option>
            {fields.map(field => <option key={field} value={field}>{t(fieldLabels[field])}</option>)}
          </select>
        </label>
        {bulkField && <label className="ps-seo-draft-filter">
          <span>{t("Value")}</span>
          {isFlag(bulkField)
            ? <select className="form-select" value={bulkValue} disabled={busy || sessionChanged} onChange={event => setBulkValue(event.target.value)}>
              <option value="">{t("Choose a value")}</option><option value="true">{t("On")}</option><option value="false">{t("Off")}</option>
            </select>
            : <input className="form-control" value={bulkValue} disabled={busy || sessionChanged} onChange={event => setBulkValue(event.target.value)}/>}
        </label>}
        <div className="ps-seo-draft-filter-actions">
          <button type="button" className="ps-primary btn btn-primary" disabled={busy || sessionChanged || !bulkField || !bulkValue.trim()} onClick={() => applyBulk(false)}>
            {t("Apply to {selectedCount} selected", {selectedCount})}
          </button>
          <button type="button" className="rc-button" disabled={busy || sessionChanged || !bulkField} onClick={() => applyBulk(true)}>
            {t("Clear selected override")}
          </button>
        </div>
      </div>
    </PostBox>}

    {rows.length > 0 && <div className="ps-seo-draft-list">
      {rows.map(row => <DraftCard defaults={session.seo_preview} key={row.base.content_id} row={row} selected={!!selection[row.base.content_id]}
        onSelect={value => setSelection(previous => ({...previous, [row.base.content_id]: value}))}
        onUpdate={update} onOpen={onOpen}/>)}
    </div>}

    {!rows.length && !problem && !busy && <PostBox title={t("SEO drafts")}><p className="ps-seo-note">{t("No matching drafts.")}</p></PostBox>}

    {(ready.length > 0 || next) && <FormActions>
      {ready.length > 0 && <button type="button" className="ps-primary btn btn-primary" disabled={busy || sessionChanged} onClick={save}>{t("Save changed drafts")} ({ready.length})</button>}
      {dirty && <span className="ps-seo-note">{t("Drafts with unsaved changes: {count}", {count: rows.filter(hasChanges).length})}</span>}
      {next && <button type="button" className="rc-button" disabled={busy || sessionChanged} onClick={() => load(applied, next)}>{t("Load more drafts")}</button>}
    </FormActions>}
  </main>;
}
