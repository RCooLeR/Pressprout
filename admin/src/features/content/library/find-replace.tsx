import {useId, useState} from "react";
import type {FormEvent, KeyboardEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {api, errorText} from "../../../api";
import {useMessages} from "../../../desk-language";
import {libraryMessages} from "./library-messages";

export interface ReplacePreviewItem {
  content_id: string;
  title?: string;
  locale?: string;
  version: number;
  matches?: number;
  match_count?: number;
  snippets?: string[];
  snippet?: string;
}

export interface ReplacePreviewResponse {
  items: ReplacePreviewItem[];
  total_matches?: number;
  truncated?: boolean;
}

export interface ReplaceFailure {
  content_id?: string;
  title?: string;
  error?: string;
  reason?: string;
}

export interface ReplaceApplyItem {
  content_id: string;
  new_version?: number;
  replacements?: number;
  status?: string;
  error?: string;
}

export interface ReplaceApplyResponse {
  updated: unknown[] | number;
  unchanged: unknown[] | number;
  failed: ReplaceFailure[] | number;
  items?: ReplaceApplyItem[];
}

function responseCount(value: unknown): number {
  if (Array.isArray(value)) return value.length;
  return typeof value === "number" && Number.isFinite(value) ? value : 0;
}

function itemMatchCount(item: ReplacePreviewItem): number {
  return item.matches ?? item.match_count ?? 0;
}

function itemSnippets(item: ReplacePreviewItem): string[] {
  if (Array.isArray(item.snippets) && item.snippets.length) return item.snippets;
  return item.snippet ? [item.snippet] : [];
}

export function FindReplacePanel({garden, typeID, locale, onApplied, onCancel}: {
  garden?: string;
  typeID?: string;
  locale?: string;
  onApplied: () => void;
  onCancel: () => void;
}) {
  const t = useMessages(libraryMessages);
  const headingID = useId();
  const [find, setFind] = useState("");
  const [replace, setReplace] = useState("");
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [preview, setPreview] = useState<ReplacePreviewResponse | null>(null);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState<"preview" | "apply" | false>(false);
  const [problem, setProblem] = useState("");
  const [result, setResult] = useState<{updated: number; unchanged: number; failed: number; failures: ReplaceFailure[]} | null>(null);

  const previewMatches = async (event: FormEvent) => {
    event.preventDefault();
    if (!find || busy) return;
    setBusy("preview");
    setProblem("");
    setResult(null);
    try {
      const payload: Record<string, unknown> = {find, replace, case_sensitive: caseSensitive};
      if (garden) payload.garden = garden;
      if (typeID) payload.type_id = typeID;
      if (locale) payload.locale = locale;
      const response = await api<ReplacePreviewResponse>("/content/replace/preview", "POST", payload);
      const items = Array.isArray(response?.items) ? response.items : [];
      setPreview({...response, items});
      setSelected(new Set(items.map(item => item.content_id)));
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const applyReplace = async () => {
    if (!preview || !selected.size || busy) return;
    const targets = preview.items
      .filter(item => selected.has(item.content_id))
      .map(item => ({content_id: item.content_id, expected_version: item.version}));
    if (!targets.length) return;
    setBusy("apply");
    setProblem("");
    try {
      const response = await api<ReplaceApplyResponse>("/content/replace", "POST", {
        find,
        replace,
        case_sensitive: caseSensitive,
        targets,
      });
      const updated = responseCount(response?.updated);
      const unchanged = responseCount(response?.unchanged);
      const failed = responseCount(response?.failed);
      const titleByID = new Map(preview.items.map(item => [item.content_id, item.title]));
      const failures: ReplaceFailure[] = Array.isArray(response?.failed)
        ? response.failed
        : (response?.items ?? [])
          .filter(item => item.status === "failed" || Boolean(item.error))
          .map(item => ({content_id: item.content_id, title: titleByID.get(item.content_id), error: item.error}));
      setResult({updated, unchanged, failed, failures});
      setPreview(null);
      setSelected(new Set());
      if (updated > 0) onApplied();
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setBusy(false);
    }
  };

  const toggleItem = (id: string, checked: boolean) => {
    setSelected(previous => {
      const next = new Set(previous);
      if (checked) next.add(id); else next.delete(id);
      return next;
    });
  };

  const keyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape" && !busy) {
      event.preventDefault();
      onCancel();
    }
  };

  return <form className="ps-bulk-edit ps-find-replace" aria-labelledby={headingID} onSubmit={event => void previewMatches(event)} onKeyDown={keyDown}>
    <fieldset disabled={Boolean(busy)}>
      <legend id={headingID}>{t("Find & replace")}</legend>
      <div className="ps-form-row">
        <label>{t("Find")}
          <input className="form-control" required value={find} onChange={event => { setFind(event.target.value); setPreview(null); }}/>
        </label>
        <label>{t("Replace with")}
          <input className="form-control" value={replace} onChange={event => { setReplace(event.target.value); setPreview(null); }}/>
        </label>
      </div>
      <label className="ps-checkbox">
        <input type="checkbox" checked={caseSensitive} onChange={event => { setCaseSensitive(event.target.checked); setPreview(null); }}/>
        {t("Case sensitive")}
      </label>
      <div className="ps-actions">
        <button type="submit" className="rc-button" disabled={!find || Boolean(busy)}>{t("Preview matches")}</button>
        {preview && preview.items.length > 0 && <button type="button" className="ps-primary btn btn-primary"
          disabled={!selected.size || Boolean(busy)} onClick={() => void applyReplace()}>
          {t("Replace in {count} selected", {count: selected.size})}
        </button>}
        <button type="button" className="rc-button" disabled={Boolean(busy)} onClick={onCancel}>{t("Cancel")}</button>
      </div>
    </fieldset>
    {problem && <Notice tone="error"><p><span lang="en">{problem}</span></p></Notice>}
    {result && <Notice tone={result.failed > 0 ? "warning" : "success"}>
      <p>{t("Updated: {updated}, unchanged: {unchanged}, failed: {failed}.", {
        updated: result.updated,
        unchanged: result.unchanged,
        failed: result.failed,
      })}</p>
      {result.failures.length > 0 && <ul>
        {result.failures.map((failure, index) => <li key={failure.content_id ?? index}>
          {failure.title || failure.content_id || t("Untitled article")} — <span lang="en">{failure.error || failure.reason || ""}</span>
        </li>)}
      </ul>}
    </Notice>}
    {preview && (preview.items.length === 0 ? <p className="ps-muted">{t("No matching articles found.")}</p> : <div className="ps-find-replace-results">
      <ul className="ps-bulk-edit-items" aria-label={t("Matching articles")}>
        {preview.items.map(item => {
          const snippets = itemSnippets(item);
          const count = itemMatchCount(item);
          return <li key={item.content_id}>
            <label className="ps-checkbox">
              <input type="checkbox" checked={selected.has(item.content_id)} disabled={Boolean(busy)}
                onChange={event => toggleItem(item.content_id, event.target.checked)}/>
              <span lang={item.title ? item.locale : undefined}>{item.title || t("Untitled article")}</span>
              {" "}
              <small className="ps-muted">({t("{count} matches", {count})})</small>
            </label>
            {snippets.length > 0 && <ul>
              {snippets.slice(0, 3).map((snippet, index) => <li key={index}><small lang={item.locale}>{snippet}</small></li>)}
            </ul>}
          </li>;
        })}
      </ul>
    </div>)}
  </form>;
}
