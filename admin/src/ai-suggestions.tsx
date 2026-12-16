// Each suggestion is reviewed and applied to working inputs before the normal save.
import {useEffect, useMemo, useRef, useState} from "react";
import {api, writeJSON, can} from "./api";
import {translateMessage, useDeskLanguage, useMessages} from "./desk-language";
import {aiWritingMessages} from "./ai-writing-messages";
import type {AIWritingMessage, AIWritingTranslator} from "./ai-writing-messages";
import {writingError, WritingProblem} from "./ai-writing-notice";
import type {WritingError} from "./ai-writing-notice";
import type {Article, Session} from "./api";
import {recoveryAccount} from "./draft-recovery-store";
import {useWritingGuide} from "./writing-guides";
import {usePhraseReview} from "./ai-phrase-review";
import {applySuggestion, isSEOSuggestion, matchingSuggestionField, readSuggestionChanges, suggestionFields, suggestionByteLimit, suggestionSourceTooLong, sameSuggestionField} from "./ai-suggestion-values";
import {rebaseRichReview} from "./ai-rich-values";
import type {SuggestionChange, SuggestionDraft, SuggestionField} from "./ai-suggestion-values";

interface SuggestionProps {
  article: Article; session: Session; draft: SuggestionDraft; disabled: boolean; pendingBodySource: boolean; apply: (draft: SuggestionDraft) => void;
}

export function AISuggestions(props: SuggestionProps) {
  const t = useMessages(aiWritingMessages);
  const [opened, setOpened] = useState(false);
  return <details className="ps-ai-suggestions" onToggle={event => {if (event.currentTarget.open) setOpened(true);}}>
    <summary>{t("AI writing suggestions")}</summary>
    {opened && <SuggestionReview {...props}/>}
  </details>;
}

function SuggestionReview({article, session, draft, disabled, pendingBodySource, apply}: SuggestionProps) {
  const t = useMessages(aiWritingMessages);
  const {locale:deskLocale} = useDeskLanguage();
  const [brief, setBrief] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [fieldQuery,setFieldQuery]=useState("");
  const [fieldPage,setFieldPage]=useState(0);
  const [review, setReview] = useState<{fields:SuggestionField[]; changes:SuggestionChange[]; omitted:string[]}>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<WritingError>();
  const [message, setMessage] = useState<{key:AIWritingMessage; field?:SuggestionField}>();
  const writingGuide = useWritingGuide(article.locale,session,disabled || busy);
  const phraseReview = usePhraseReview(review?.changes.length ? article.content_id : undefined, article.locale);
  const briefTooLong = new TextEncoder().encode(brief.trim()).length > 4096;
  const request = useRef<AbortController | undefined>(undefined);
  const live = useRef({article, draft, disabled, pendingBodySource, apply, generation:0});
  // A save attempt invalidates pending responses even if that save later fails.
  live.current = {article, draft, disabled, pendingBodySource, apply, generation:live.current.generation + (live.current.disabled !== disabled ? 1 : 0)};
  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => {
    if (disabled) {
      request.current?.abort();
      setBusy(false); setReview(undefined); setMessage(undefined);
    }
  }, [disabled]);
  const fields = useMemo(() => {
    const writing: AIWritingTranslator = (key, values) => translateMessage(deskLocale, aiWritingMessages, key, values);
    // Whoever edits SEO edits all SEO fields: without seo the overrides are not offered.
    return suggestionFields({title:article.title, body:writeJSON(article.body, true)}, writing)
      .filter(field => can(session, "seo") || !isSEOSuggestion(field.field));
  }, [article.title, article.body, deskLocale, can(session, "seo")]);
  const label = (field: SuggestionField) => deskLocale === "en" ? field.label : field.localizedLabel ?? field.label;
  const currentFields = useMemo(() => new Map(suggestionFields({title:"", body:draft.body}).map(field => [field.field, field])), [draft.body]);
  const filteredFields=useMemo(()=> {
    const query=fieldQuery.trim().toLowerCase();
    return query ? fields.filter(field=>[field.label, field.localizedLabel, field.value]
      .some(value => value?.toLowerCase().includes(query))) : fields;
  },[fields,fieldQuery]);
  const currentPage=Math.min(fieldPage,Math.max(0,Math.ceil(filteredFields.length/40)-1));
  const visibleFields=useMemo(()=>filteredFields.slice(currentPage*40,currentPage*40+40),[filteredFields,currentPage]);
  const selectionInputs = <fieldset disabled={disabled || busy}><legend>{t("Saved text to share (choose up to 8)")}</legend>
    {visibleFields.map(field => {
      const tooLong = suggestionSourceTooLong(field);
      return <div key={field.field}>
        <label className="ps-checkbox"><input type="checkbox" checked={selected.includes(field.field)}
          disabled={tooLong || (!selected.includes(field.field) && selected.length >= 8)}
          onChange={event => setSelected(previous => event.target.checked ? [...previous, field.field] : previous.filter(key => key !== field.field))}/>{label(field)}</label>
        <p className="ps-ai-text">{field.value ? <span lang={article.locale}>{field.value}</span> : t("Empty field. The model will receive an empty string.")}</p>
        {tooLong && <p>{t("Too long to share. Shorten this field to {limit} UTF-8 bytes and save it first.", {limit:suggestionByteLimit(field.field)})}</p>}
      </div>;
    })}
  </fieldset>;
  const begin = () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    return {controller, generation:live.current.generation, version:article.version};
  };
  const fresh = (operation:ReturnType<typeof begin>) => !operation.controller.signal.aborted &&
    !live.current.disabled && operation.generation === live.current.generation && String(operation.version) === String(live.current.article.version);
  const suggest = async () => {
    if (busy || disabled || !brief.trim() || briefTooLong || !selected.length || selected.length > 8) return;
    const operation = begin();
    const shared = fields.filter(field => selected.includes(field.field) && !suggestionSourceTooLong(field));
    if (!shared.length) return;
    setBusy(true); setProblem(undefined); setMessage(undefined);
    try {
      const response = await api<unknown>(`/content/${article.content_id}/ai-suggestions`, "POST",
        {brief:brief.trim(), fields:shared.map(field => field.field), writing_guide_version:writingGuide.version}, article.version,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(130_000)]));
      if (!fresh(operation)) throw new Error("The editor changed during this request. Request suggestions again.");
      const changes = readSuggestionChanges(response, article.draft_revision, shared);
      const proposed = new Set(changes.map(change => change.field));
      const requested = new Set(shared.map(field => field.field));
      setReview(previous => ({
        fields:[...(previous?.fields ?? []).filter(field => !requested.has(field.field)), ...shared],
        changes:[...(previous?.changes ?? []).filter(change => !requested.has(change.field)), ...changes],
        omitted:[...(previous?.omitted ?? []).filter(field => !requested.has(field)),
          ...(changes.length ? shared.filter(field => !proposed.has(field.field)).map(field => field.field) : [])],
      }));
      if (!changes.length) setMessage({key:"No changes suggested."});
    } catch (error) {
      if (!operation.controller.signal.aborted && !writingGuide.handleProposalError(error)) setProblem(writingError(error));
    }
    finally { if (!operation.controller.signal.aborted) setBusy(false); }
  };
  const useChange = async (change:SuggestionChange, saved:SuggestionField) => {
    if (busy || disabled || (pendingBodySource && change.field !== "title") || !matchingSuggestionField(live.current.draft, saved)) return;
    const operation = begin();
    setBusy(true); setProblem(undefined); setMessage(undefined);
    try {
      const account = recoveryAccount(session);
      const currentSession = await api<Session>("/session", "GET", undefined, undefined,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(10_000)]));
      if (!account || recoveryAccount(currentSession) !== account || !can(currentSession, "content") || !currentSession.ai_assistance ||
        (currentSession.locale && currentSession.locale !== article.locale)) {
        setReview(undefined);
        throw new Error("Your editing session changed. Sign in again and request new suggestions.");
      }
      const latest = await api<Article>(`/content/${article.content_id}`, "GET", undefined, undefined,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(10_000)]));
      if (!fresh(operation) || String(latest.version) !== String(article.version) ||
        String(latest.draft_revision) !== String(article.draft_revision)) {
        setReview(undefined);
        throw new Error("The saved draft changed. Reload and review it before requesting new suggestions.");
      }
      const current = live.current;
      if (current.pendingBodySource && change.field !== "title") return;
      current.apply(applySuggestion(current.draft, saved, change.value));
      setReview(previous => previous ? {...previous,fields:rebaseRichReview(previous.fields,saved,change.value),changes:previous.changes.filter(item => item.field !== change.field)} : undefined);
      setMessage({key:"{field} suggestion added to the working draft. Use Save draft to keep it.", field:saved});
    } catch (error) { if (!operation.controller.signal.aborted) setProblem(writingError(error)); }
    finally { if (!operation.controller.signal.aborted) setBusy(false); }
  };
  const stop = () => { request.current?.abort(); setBusy(false); };
  return <div onKeyDown={event => { if (busy && event.key === "Escape") { event.stopPropagation(); stop(); } }}>
    <p>{t("The local model receives your brief, the article language and the names and saved text of the fields you check. Review each suggestion before saving your draft.")}</p>
    <label>{t("Writing brief")}<textarea lang={article.locale} aria-label={t("Writing brief")} value={brief} maxLength={4096} disabled={disabled || busy}
      onChange={event => setBrief(event.target.value)} placeholder={t("Describe the audience, tone and changes you want.")}/></label>
    {fields.some(field=>field.field.endsWith(":alt") || field.field.endsWith(":caption")) &&
      <p>{t("For image alt text or captions, describe only visual details you have observed in the writing brief. Image pixels are never sent to the model.")}</p>}
    {fields.some(field=>field.rich) && <p>{t("Check the rich-text segments you want to share. Formatting, links and line breaks are kept.")}</p>}
    {briefTooLong && <p role="alert">{t("Use at most 4096 UTF-8 bytes in the writing brief.")}</p>}
    {writingGuide.control}
    {fields.length>40 && <label>{t("Find saved text fields")}<input value={fieldQuery} disabled={disabled || busy}
      onChange={event=>{setFieldQuery(event.target.value);setFieldPage(0);}}/></label>}
    {selectionInputs}
    {fields.length>40 && <div className="ps-actions">
      <button type="button" disabled={disabled || busy || currentPage===0} onClick={()=>setFieldPage(currentPage-1)}>{t("Previous saved fields")}</button>
      <p role="status">{filteredFields.length ? t("Showing fields {start}–{end} of {total}.", {start:currentPage*40+1, end:Math.min(currentPage*40+40,filteredFields.length), total:filteredFields.length}) : t("No saved fields match.")} {t("{count} selected.", {count:selected.length})}</p>
      <button type="button" disabled={disabled || busy || (currentPage+1)*40>=filteredFields.length} onClick={()=>setFieldPage(currentPage+1)}>{t("Next saved fields")}</button>
    </div>}
    <button type="button" disabled={disabled || busy || !brief.trim() || briefTooLong || !selected.length}
      onClick={() => void suggest()}>{t(busy ? "Waiting for AI review…" : "Share selected text and request suggestions")}</button>
    {busy && <button type="button" onClick={stop}>{t("Stop")}</button>}
    {problem && <p className="ps-notice" role="alert"><WritingProblem problem={problem}/></p>}
    {message && <p role="status">{t(message.key, message.field ? {field:label(message.field)} : undefined)}</p>}
    {!!review?.omitted.length && <p role="status">{t("No proposal for: {fields}. You can request suggestions for these fields separately.", {
      fields:review.fields.filter(field => review.omitted.includes(field.field)).map(label).join(", "),
    })}</p>}
    {review && review.changes.length > 0 && <section aria-label={t("Review AI suggestions")}>
      <p>{t("Review each proposed change against your current inputs. Changed fields cannot be overwritten.")}</p>
      {phraseReview.control}
      {review.changes.map(change => {
        const saved = review.fields.find(field => field.field === change.field)!;
        const current = change.field === "title" ? {field:"title",label:"Title",value:draft.title} : currentFields.get(change.field);
        const conflict = !sameSuggestionField(current,saved);
        const fieldLabel = label(saved);
        return <section className="ps-block" key={change.field} aria-label={t("{field} suggestion", {field:fieldLabel})}>
          <h3>{fieldLabel}</h3>
          <dl><dt>{t("Current input")}</dt><dd className="ps-ai-text">{current ? <span lang={article.locale}>{current.value}</span> : t("Field unavailable")}</dd>
            <dt>{t("Suggested text")}</dt><dd className="ps-ai-text">{change.value ? <span lang={article.locale}>{change.value}</span> : t("Empty text")}</dd></dl>
          {phraseReview.compare(change.value)}
          {pendingBodySource && change.field !== "title" && <p role="status">{t("Fix the body HTML or revert your code changes before adding text to the body.")}</p>}
          {conflict && <p role="status">{t("This field changed in your editor. Save your edits and request new suggestions to review this field.")}</p>}
          <div className="ps-actions">
            <button type="button" disabled={disabled || busy || conflict || (pendingBodySource && change.field !== "title")} onClick={() => void useChange(change, saved)}>{t("Use {field} suggestion", {field:fieldLabel})}</button>
            <button type="button" disabled={busy} onClick={() => setReview(previous => previous ?
              {...previous, changes:previous.changes.filter(item => item.field !== change.field)} : undefined)}>{t("Dismiss {field} suggestion", {field:fieldLabel})}</button>
          </div>
        </section>;
      })}
    </section>}
  </div>;
}
