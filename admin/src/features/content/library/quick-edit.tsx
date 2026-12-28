import {useEffect, useId, useMemo, useRef, useState} from "react";
import type {FormEvent, KeyboardEvent} from "react";
import {Notice} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {chooseInstant, ScheduleOccurrence} from "../../../scheduling";
import {localScheduleInstants} from "../../../scheduling-time";
import {conflictMessage, failureReason, lastPathTakenMessage, pendingMessage, quickEditArticle} from "./library-actions";
import type {PartialEdit, StatusTarget} from "./library-actions";
import {hasUnpublishedChanges, libraryState} from "./library-api";
import type {LibraryItem, PathContext} from "./library-api";
import {libraryMessages} from "./library-messages";
import type {LibraryMessage} from "./library-messages";
import {browserTimeZone as browserZone} from "../../../desk-time";

// Quick edit: title, slug, status and the publication time of one article, in place of its row.
// Escape or Cancel closes it without saving. Everything else about the article stays in Edit.

/** An instant as the value of a datetime-local field in this browser's time zone. */
function localMinute(value: string | undefined) {
  if (!value) return "";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export function QuickEdit({item, paths, canPublish, onCancel, onSaved}: {
  item: LibraryItem;
  paths: PathContext;
  canPublish: boolean;
  onCancel: () => void;
  onSaved: (title: string, partial?: PartialEdit, missesPictures?: boolean) => void;
}) {
  const t = useMessages(libraryMessages);
  const legend = useId();
  const titleField = useRef<HTMLInputElement>(null);
  const initialState = libraryState(item);
  const [title, setTitle] = useState(item.title);
  const [slug, setSlug] = useState(item.slug ?? "");
  const [status, setStatus] = useState<StatusTarget | "scheduled">(initialState);
  // A published article shows when it went live until another time is scheduled.
  const [due, setDue] = useState(localMinute(item.scheduled_at ?? item.published_at));
  const [occurrence, setOccurrence] = useState("");
  const live = !!item.published_revision;
  const [publishDraft, setPublishDraft] = useState(live && !hasUnpublishedChanges(item));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const instants = useMemo(() => localScheduleInstants(due), [due]);
  const canChangeStatus = canPublish && !item.scheduled_at;
  const scheduled = canChangeStatus && status === "scheduled";
  const edited = title !== item.title || slug !== (item.slug ?? "");
  const offerPublish = canChangeStatus && live && (status === "published" || status === "private") && (edited || hasUnpublishedChanges(item));

  useEffect(() => { titleField.current?.focus(); }, []);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    let dueAt: Date | undefined;
    if (scheduled) {
      dueAt = chooseInstant(instants, occurrence);
      if (instants.length > 1 && !dueAt) { setProblem("Choose which occurrence of this local time to schedule."); return; }
      if (!dueAt || dueAt <= new Date()) { setProblem("Choose a valid future time in your local time zone."); return; }
    }
    setBusy(true);
    setProblem("");
    try {
      let missesPictures = false;
      const partial = await quickEditArticle(item, {title, slug, status: canChangeStatus ? status : "unchanged", dueAt, timezone: browserZone,
        publishDraft: offerPublish && publishDraft}, paths, () => { missesPictures = true; });
      onSaved(title || t("Untitled article"), partial, missesPictures);
    } catch (error) {
      setProblem(failureReason(error));
      setBusy(false);
    }
  };
  const keyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape" && !busy) {
      event.preventDefault();
      onCancel();
    }
  };
  const known = problem === pendingMessage || problem === conflictMessage || problem === "Choose which occurrence of this local time to schedule." ||
    problem === "Choose a valid future time in your local time zone.";
  const stateLabels = {published: t("Published"), private: t("Private"), draft: t("Draft"), scheduled: t("Scheduled")};

  return <form className="ps-quick-edit" aria-labelledby={legend} onSubmit={event => void submit(event)} onKeyDown={keyDown}>
    <fieldset disabled={busy}>
      <legend id={legend}>{t("Quick edit · {title}", {title: item.title || t("Untitled article")})}</legend>
      {problem && <Notice tone="error" inline>
        <p>{problem === lastPathTakenMessage ? t("Its previous address {path} is now used by another page. Open Edit to choose a new path.", {path: item.last_path ?? ""}) :
          known ? t(problem as LibraryMessage) : <>{t("Could not update “{title}”.", {title: item.title || t("Untitled article")})} <span lang="en">{problem}</span></>}</p>
      </Notice>}
      <div className="ps-quick-edit-grid">
        <label className="ps-quick-field ps-quick-title">{t("Title")}
          <input ref={titleField} className="rc-input" lang={item.locale} value={title} maxLength={1024}
            onChange={event => setTitle(event.target.value)}/>
        </label>
        <label className="ps-quick-field">{t("Slug")}
          <input className="rc-input" lang={item.locale} value={slug} maxLength={512} onChange={event => setSlug(event.target.value)}/>
        </label>
        {canChangeStatus ? <label className="ps-quick-field">{t("Status")}
          <select className="rc-input" value={status} onChange={event => { setStatus(event.target.value as StatusTarget | "scheduled"); setProblem(""); }}>
            {(["published", "private", "draft", "scheduled"] as const).map(value => <option key={value} value={value}>{stateLabels[value]}</option>)}
          </select>
        </label> : <p className="ps-quick-field">{t("Status")}<span className="ps-quick-value">{stateLabels[initialState]}</span></p>}
        {canPublish && item.scheduled_at && <p className="ps-muted">{t(pendingMessage)}</p>}
        {canChangeStatus && <div className="ps-quick-field">
          <label htmlFor={`${legend}-due`}>{t("Publish on")}</label>
          <input id={`${legend}-due`} className="rc-input" type="datetime-local" value={due} disabled={!scheduled} required={scheduled}
            aria-describedby={`${legend}-zone`} onChange={event => { setDue(event.target.value); setOccurrence(""); setProblem(""); }}/>
          <small id={`${legend}-zone`} className="ps-muted">{t("Time zone {zone}. Only for Scheduled.", {zone: browserZone})}</small>
        </div>}
        {scheduled && <div className="ps-quick-field">
          <ScheduleOccurrence label={t("Occurrence")} instants={instants} value={occurrence} disabled={busy} onChange={setOccurrence}/>
        </div>}
      </div>
      {offerPublish && <div className="ps-quick-check">
        <input id={`${legend}-publish`} type="checkbox" checked={publishDraft} aria-describedby={`${legend}-publish-help`}
          onChange={event => setPublishDraft(event.target.checked)}/>
        <span><label htmlFor={`${legend}-publish`}>{t("Publish the updated draft")}</label>
          <small id={`${legend}-publish-help`} className="ps-muted">{t("The draft goes live at its current path. Leave this off to keep the live version as it is.")}</small></span>
      </div>}
      <div className="ps-quick-actions">
        <button type="submit" className="rc-button rc-button-primary">{t("Update")}</button>
        <button type="button" className="rc-button" onClick={onCancel}>{t("Cancel")}</button>
        <span className="ps-muted">{t("Body, fields and categories change in Edit.")}</span>
      </div>
    </fieldset>
  </form>;
}
