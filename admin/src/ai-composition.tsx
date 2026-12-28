// New-form composition shares a brief, then stages explicitly chosen text locally.
import {useEffect, useMemo, useRef, useState} from "react";
import {api, can} from "./api";
import {useMessages} from "./desk-language";
import {aiWritingMessages} from "./ai-writing-messages";
import type {AIWritingMessage} from "./ai-writing-messages";
import {writingError, WritingProblem} from "./ai-writing-notice";
import type {WritingError} from "./ai-writing-notice";
import type {Session, TypeSchema} from "./api";
import {newID} from "./blocks";
import {useItemGarden} from "./hooks/use-item-garden";
import {recoveryAccount} from "./draft-recovery-store";
import {isReusableSectionType} from "./sections";
import {useWritingGuide} from "./writing-guides";
import {usePhraseReview} from "./ai-phrase-review";
import {applyComposition, compositionBodyProblem, readCompositionProposal} from "./ai-composition-values";
import type {CompositionDraft, CompositionProposal, CompositionScope} from "./ai-composition-values";

interface CompositionProps {
  scope: CompositionScope; session: Session; draft: CompositionDraft; disabled: boolean; pendingBodySource: boolean; apply: (draft: CompositionDraft) => void;
}

export function AIComposition(props: CompositionProps) {
  const t = useMessages(aiWritingMessages);
  const [opened, setOpened] = useState(false);
  const {scope, session} = props;
  const key = JSON.stringify([scope.draft_id, scope.type_id, scope.locale, recoveryAccount(session), session.role, session.locale]);
  return <details className="ps-ai-suggestions" onToggle={event => {if (event.currentTarget.open) setOpened(true);}}>
    <summary>{t("Compose with AI")}</summary>
    {opened && <CompositionReview key={key} {...props}/>}
  </details>;
}

function CompositionReview({scope, session, draft, disabled, pendingBodySource, apply}: CompositionProps) {
  const t = useMessages(aiWritingMessages);
  const garden = useItemGarden();
  const [brief, setBrief] = useState("");
  const [proposal, setProposal] = useState<{value:CompositionProposal; originalTitle:string}>();
  const [selectedTitle, setSelectedTitle] = useState(false);
  const [selectedBlocks, setSelectedBlocks] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<WritingError>();
  const [message, setMessage] = useState<AIWritingMessage>();
  const writingGuide = useWritingGuide(scope.locale,session,disabled || busy);
  const phraseReview = usePhraseReview(proposal ? scope.draft_id : undefined, scope.locale);
  const pending = useRef(false);
  const accepted = useRef(false);
  const request = useRef<AbortController | undefined>(undefined);
  const live = useRef({draft, disabled, pendingBodySource, apply, generation:0});
  live.current = {draft, disabled, pendingBodySource, apply, generation:live.current.generation + (disabled !== live.current.disabled ? 1 : 0)};
  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => {
    if (disabled) {
      request.current?.abort(); pending.current = false; setBusy(false); setProposal(undefined);
    }
  }, [disabled]);
  const tooLong = new TextEncoder().encode(brief.trim()).length > 4096;
  const bodyProblem = useMemo(() => selectedBlocks.length && proposal ?
    compositionBodyProblem(draft.body, proposal.value.blocks.filter((_block, index) => selectedBlocks.includes(index))) : "",
    [draft.body, selectedBlocks, proposal]);
  const titleConflict = !!proposal && draft.title !== proposal.originalTitle;
  const selected = (selectedTitle && !titleConflict) || selectedBlocks.length > 0;
  const begin = () => {
    request.current?.abort();
    const controller = new AbortController(); request.current = controller;
    pending.current = true; setBusy(true); setProblem(undefined); setMessage(undefined);
    return {controller, generation:live.current.generation};
  };
  const fresh = (operation:ReturnType<typeof begin>) => !operation.controller.signal.aborted &&
    !live.current.disabled && operation.generation === live.current.generation;
  const compose = async () => {
    if (disabled || pending.current || !brief.trim() || tooLong || !scope.type_id || !scope.locale.trim()) return;
    const operation = begin();
    const originalTitle = live.current.draft.title;
    try {
      const payload = await api<unknown>("/content/ai-compose", "POST",
        {...scope, ...(garden ? {garden_id:garden} : {}), brief:brief.trim(), writing_guide_version:writingGuide.version}, undefined,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(130_000)]));
      if (!fresh(operation)) throw new Error("The new article form changed. Request a new proposal.");
      setProposal({value:readCompositionProposal(payload, scope), originalTitle});
      accepted.current = false; setSelectedTitle(false); setSelectedBlocks([]);
    } catch (error) {
      if (!operation.controller.signal.aborted && !writingGuide.handleProposalError(error)) setProblem(writingError(error));
    }
    finally { if (!operation.controller.signal.aborted) {pending.current = false; setBusy(false);} }
  };
  const accept = async () => {
    if (!proposal || disabled || pending.current || accepted.current || !selected || bodyProblem || (selectedBlocks.length > 0 && pendingBodySource)) return;
    const operation = begin();
    const choice = {title:selectedTitle, blocks:[...selectedBlocks]};
    try {
      const current = await api<Session>("/session", "GET", undefined, undefined,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(10_000)]));
      const account = recoveryAccount(session);
      if (!account || recoveryAccount(current) !== account || current.role !== session.role || !can(current, "content") || !current.ai_composition ||
        (current.locale && current.locale !== proposal.value.locale)) {
        throw new Error("Your editing session changed. Sign in again and request a new proposal.");
      }
      const type = await api<TypeSchema>(`/types/${scope.type_id}`, "GET", undefined, undefined,
        AbortSignal.any([operation.controller.signal, AbortSignal.timeout(10_000)]));
      if (!fresh(operation) || type.definition?.type_id !== scope.type_id || isReusableSectionType(type.definition)) {
        throw new Error("The new article type or form changed. Request a new proposal.");
      }
      if (choice.blocks.length && live.current.pendingBodySource) return;
      const result = applyComposition(live.current.draft, proposal.value, choice, proposal.originalTitle, newID);
      const keptTitle = result.titleConflict || live.current.draft.title !== proposal.originalTitle;
      accepted.current = true;
      live.current.apply(result.draft);
      setProposal(undefined); setSelectedTitle(false); setSelectedBlocks([]);
      setMessage(keptTitle ? choice.blocks.length ? "Selected blocks added. Your edited title was kept. Review the form and use Create draft to save." :
        "Your edited title was kept. No proposed text was added." :
        "Selected text added to the form. Review it and use Create draft to save.");
    } catch (error) { if (!operation.controller.signal.aborted) setProblem(writingError(error)); }
    finally { if (!operation.controller.signal.aborted) {pending.current = false; setBusy(false);} }
  };
  const stop = () => { request.current?.abort(); pending.current = false; setBusy(false); };
  return <div onKeyDown={event => { if (busy && event.key === "Escape") { event.stopPropagation(); stop(); } }}>
    <p>{t("The local model receives your brief and the article language. Pressprout uses the form ID and content type to match its reply to this draft. Your current inputs are not shared.")}</p>
    <label>{t("Composition brief")}<textarea lang={scope.locale || undefined} value={brief} maxLength={4096} disabled={disabled || busy}
      onChange={event => setBrief(event.target.value)}/></label>
    {tooLong && <p role="alert">{t("Use at most 4096 UTF-8 bytes in the composition brief.")}</p>}
    {writingGuide.control}
    <button type="button" disabled={disabled || busy || !brief.trim() || tooLong || !scope.type_id || !scope.locale.trim()}
      onClick={() => void compose()}>{t(busy ? "Waiting for composition review…" : "Share brief and compose proposal")}</button>
    {busy && <button type="button" onClick={stop}>{t("Stop")}</button>}
    {problem && <p className="ps-notice" role="alert"><WritingProblem problem={problem}/></p>}
    {message && <p role="status">{t(message)}</p>}
    {proposal && <section aria-label={t("Review composition proposal")}>
      <p>{t("Select the title and blocks you want. Selected blocks are appended in this order; your other inputs remain in the form.")}</p>
      {phraseReview.control}
      <label className="ps-checkbox"><input type="checkbox" checked={selectedTitle} disabled={disabled || busy || titleConflict}
        onChange={event => setSelectedTitle(event.target.checked)}/> {t("Use proposed title")}</label>
      <p className="ps-ai-text" lang={scope.locale || undefined}>{proposal.value.title}</p>
      {phraseReview.compare(proposal.value.title)}
      {titleConflict && <p role="status">{t("Your title changed after this request. Your current title will be kept.")}</p>}
      <ol>{proposal.value.blocks.map((block, index) => <li key={index}>
        <label className="ps-checkbox"><input type="checkbox" checked={selectedBlocks.includes(index)} disabled={disabled || busy}
          onChange={event => setSelectedBlocks(previous => event.target.checked ? [...previous, index] : previous.filter(item => item !== index))}/>
          {t(block.kind === "paragraph" ? "Use proposed paragraph {number}" : "Use proposed heading {number}", {number:index + 1})}</label>
        <p className="ps-ai-text" lang={scope.locale || undefined}>{block.text}</p>
        {phraseReview.compare(block.text)}
      </li>)}</ol>
      {selectedBlocks.length > 0 && pendingBodySource && <p role="status">{t("Fix the body HTML or revert your code changes before adding text to the body.")}</p>}
      {bodyProblem && <p role="alert"><WritingProblem problem={bodyProblem}/></p>}
      <div className="ps-actions">
        <button type="button" disabled={disabled || busy || !selected || !!bodyProblem || (selectedBlocks.length > 0 && pendingBodySource)}
          onClick={() => void accept()}>{t("Add selected text to form")}</button>
        <button type="button" disabled={busy} onClick={() => {setProposal(undefined); setSelectedTitle(false); setSelectedBlocks([]);}}>{t("Dismiss composition proposal")}</button>
      </div>
    </section>}
  </div>;
}
