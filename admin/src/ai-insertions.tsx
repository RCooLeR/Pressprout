// Saved-draft proposals insert reviewed plain text at an explicitly pinned boundary.
import {useEffect, useMemo, useRef, useState} from "react";
import {api, can} from "./api";
import {useMessages} from "./desk-language";
import {aiWritingMessages} from "./ai-writing-messages";
import type {AIWritingMessage} from "./ai-writing-messages";
import {writingError, WritingProblem} from "./ai-writing-notice";
import type {WritingError} from "./ai-writing-notice";
import type {Article, Session} from "./api";
import {newID} from "./blocks";
import {recoveryAccount} from "./draft-recovery-store";
import {useWritingGuide} from "./writing-guides";
import {usePhraseReview} from "./ai-phrase-review";
import {applyInsertions, captureInsertionBoundary, insertionBoundaryProblem, prepareInsertionBody, readInsertionProposal} from "./ai-insertion-values";
import type {InsertionBoundary, InsertionProposal} from "./ai-insertion-values";

interface InsertionProps {
  article: Article;
  session: Session;
  body: string;
  disabled: boolean; pendingBodySource: boolean;
  apply: (body: string) => void;
}

export function AIInsertions(props: InsertionProps) {
  const t = useMessages(aiWritingMessages);
  const [opened, setOpened] = useState(false);
  return <details onToggle={event => {if (event.currentTarget.open) setOpened(true);}}>
    <summary>{t("Insert text with AI")}</summary>
    {opened && <InsertionReview {...props}/>}
  </details>;
}

function InsertionReview({article, session, body, disabled, pendingBodySource, apply}: InsertionProps) {
  const t = useMessages(aiWritingMessages);
  const [brief, setBrief] = useState("");
  const [position, setPosition] = useState("");
  const [review, setReview] = useState<{proposal: InsertionProposal; boundary: InsertionBoundary}>();
  const [selected, setSelected] = useState<number[]>([]);
  const [dismissed, setDismissed] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<WritingError>();
  const [message, setMessage] = useState<AIWritingMessage>();
  const writingGuide = useWritingGuide(article.locale,session,disabled || busy);
  const hasChoices = !!review && dismissed.length < review.proposal.blocks.length;
  const phraseReview = usePhraseReview(hasChoices ? article.content_id : undefined, article.locale);
  const pending = useRef(false);
  const request = useRef<AbortController | undefined>(undefined);
  const live = useRef({article, body, disabled, pendingBodySource, apply, generation: 0});
  live.current = {
    article, body, disabled, pendingBodySource, apply,
    generation: live.current.generation + (live.current.disabled !== disabled ? 1 : 0),
  };
  const prepared = useMemo(() => {
    try {
      return {value: prepareInsertionBody(body), error: ""};
    } catch (error) {
      return {value: undefined, error: writingError(error).detail};
    }
  }, [body]);
  const conflict = useMemo(() => review && prepared.value ?
    insertionBoundaryProblem(prepared.value, review.boundary) : prepared.error, [prepared, review]);
  const tooLong = new TextEncoder().encode(brief.trim()).length > 4096;

  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => {
    if (disabled) {
      request.current?.abort();
      pending.current = false;
      setBusy(false);
      setReview(undefined);
    }
  }, [disabled]);

  const begin = () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    pending.current = true;
    setBusy(true);
    setProblem(undefined);
    setMessage(undefined);
    return {controller, generation: live.current.generation, version: article.version};
  };
  const fresh = (operation: ReturnType<typeof begin>) => !operation.controller.signal.aborted &&
    !live.current.disabled && operation.generation === live.current.generation &&
    String(operation.version) === String(live.current.article.version);
  const signal = (operation: ReturnType<typeof begin>, milliseconds: number) =>
    AbortSignal.any([operation.controller.signal, AbortSignal.timeout(milliseconds)]);

  const propose = async () => {
    if (disabled || pending.current || !brief.trim() || tooLong || !position || !prepared.value) return;
    let boundary: InsertionBoundary;
    try {
      boundary = captureInsertionBoundary(prepared.value, position);
    } catch (error) {
      setProblem(writingError(error));
      return;
    }
    const operation = begin();
    try {
      const response = await api<unknown>(`/content/${article.content_id}/ai-insertions`, "POST",
        {brief:brief.trim(), writing_guide_version:writingGuide.version}, article.version, signal(operation, 130_000));
      if (!fresh(operation)) {
        throw new Error("The saved article changed. Request a new insertion proposal.");
      }
      setReview({proposal: readInsertionProposal(response, article.draft_revision), boundary});
      setSelected([]);
      setDismissed([]);
    } catch (error) {
      if (!operation.controller.signal.aborted && !writingGuide.handleProposalError(error)) setProblem(writingError(error));
    } finally {
      if (!operation.controller.signal.aborted) {
        pending.current = false;
        setBusy(false);
      }
    }
  };

  const accept = async () => {
    if (!review || disabled || pending.current || !selected.length || conflict || pendingBodySource) return;
    const operation = begin();
    try {
      // Permission and the saved revision may have changed during model review.
      const current = await api<Session>("/session", "GET", undefined, undefined, signal(operation, 10_000));
      const account = recoveryAccount(session);
      if (!account || recoveryAccount(current) !== account || current.role !== session.role ||
          !can(current, "content") || !current.ai_insertions || (current.locale && current.locale !== article.locale)) {
        setReview(undefined);
        throw new Error("Your editing session changed. Sign in again and request a new proposal.");
      }
      const latest = await api<Article>(`/content/${article.content_id}`, "GET", undefined, undefined, signal(operation, 10_000));
      if (!fresh(operation) || String(latest.version) !== String(article.version) ||
          String(latest.draft_revision) !== String(article.draft_revision)) {
        setReview(undefined);
        throw new Error("The saved draft changed. Reload it and request a new proposal.");
      }
      if (live.current.pendingBodySource) return;
      // One fresh parse protects edits made during the asynchronous rechecks.
      const currentBody = prepareInsertionBody(live.current.body);
      const next = applyInsertions(currentBody, review.boundary, review.proposal, selected, newID);
      live.current.apply(next);
      setReview(undefined);
      setSelected([]);
      setDismissed([]);
      setMessage("Selected text inserted into your working body. Review it and use Save draft to keep it.");
    } catch (error) {
      if (!operation.controller.signal.aborted) setProblem(writingError(error));
    } finally {
      if (!operation.controller.signal.aborted) {
        pending.current = false;
        setBusy(false);
      }
    }
  };

  const stop = () => { request.current?.abort(); pending.current = false; setBusy(false); };
  return <div onKeyDown={event => { if (busy && event.key === "Escape") { event.stopPropagation(); stop(); } }}>
    <p>{t("The local model receives your brief and the saved article language.")}</p>
    <label>{t("Insertion point")}<select aria-label={t("Insertion point")} value={position} disabled={disabled || busy || !prepared.value}
      onChange={event => {
        setPosition(event.target.value);
        setReview(undefined);
        setSelected([]);
        setDismissed([]);
        setMessage(undefined);
      }}>
      <option value="">{t("Choose insertion point")}</option>
      <option value="beginning">{t("Beginning of body")}</option>
      {prepared.value?.blocks.map((raw, index) => {
        const block = raw as {id: string};
        return <option key={block.id} value={`after:${block.id.toLowerCase()}`}>{t("After block {number}", {number:index + 1})}</option>;
      })}
      <option value="end">{t("End of body")}</option>
    </select></label>
    <label>{t("Insertion brief")}<textarea lang={article.locale} aria-label={t("Insertion brief")} value={brief} disabled={disabled || busy} maxLength={4096}
      onChange={event => setBrief(event.target.value)}/></label>
    {tooLong && <p role="alert">{t("Use at most 4096 UTF-8 bytes in the insertion brief.")}</p>}
    {writingGuide.control}
    {prepared.error && <p role="status"><WritingProblem problem={prepared.error}/></p>}
    <button type="button" disabled={disabled || busy || !brief.trim() || tooLong || !position || !prepared.value}
      onClick={() => void propose()}>{t("Share brief and propose inserted text")}</button>
    {busy && <button type="button" onClick={stop}>{t("Stop")}</button>}
    {problem && <p role="alert"><WritingProblem problem={problem}/></p>}
    {message && <p role="status">{t(message)}</p>}
    {review && <section aria-label={t("Review insertion proposal")}>
      <p>{t("Selected blocks will appear in the order shown.")}</p>
      {hasChoices && phraseReview.control}
      {review.proposal.blocks.map((block, index) => dismissed.includes(index) ? null :
        <section key={index} aria-label={t("Proposed insertion {number}", {number:index + 1})}>
          <label><input type="checkbox" disabled={disabled || busy || !!conflict} checked={selected.includes(index)}
            onChange={event => setSelected(previous => event.target.checked ? [...previous, index] : previous.filter(value => value !== index))}/>
            {t(block.kind === "paragraph" ? "Use proposed paragraph {number}" : "Use proposed heading {number}", {number:index + 1})}</label>
          <p className="ps-ai-text" lang={article.locale}>{block.text}</p>
          {phraseReview.compare(block.text)}
          <button type="button" disabled={busy} onClick={() => {
            setDismissed(previous => [...previous, index]);
            setSelected(previous => previous.filter(value => value !== index));
          }}>{t(block.kind === "paragraph" ? "Dismiss proposed paragraph {number}" : "Dismiss proposed heading {number}", {number:index + 1})}</button>
        </section>)}
      {pendingBodySource && <p role="status">{t("Fix the body HTML or revert your code changes before adding text to the body.")}</p>}
      {conflict && <p role="status"><WritingProblem problem={conflict}/></p>}
      <button type="button" disabled={disabled || busy || !selected.length || !!conflict || pendingBodySource}
        onClick={() => void accept()}>{t("Insert selected text into form")}</button>
      <button type="button" disabled={busy} onClick={() => {
        setReview(undefined);
        setSelected([]);
        setDismissed([]);
      }}>{t("Dismiss insertion proposal")}</button>
    </section>}
  </div>;
}
