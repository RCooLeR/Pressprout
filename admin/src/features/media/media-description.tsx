import {useEffect, useState} from "react";
import type {FormEvent} from "react";
import {api, APIError, errorText} from "../../api";
import {mediaDescriptionLimit} from "../../ai-media-values";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {mediaRightsMessages} from "./media-rights-messages";

interface MediaDescription {description: string; revision: number;}

const bytes = new TextEncoder();

export function MediaDescriptionEditor({versionID, onDirty}: {onDirty: (value: boolean) => void; versionID: string}) {
  const t = useMessages(mediaRightsMessages);
  const {locale} = useDeskLanguage();
  const [saved, setSaved] = useState<MediaDescription>();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(true);
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [conflict, setConflict] = useState(false);
  const [retainedEdit, setRetainedEdit] = useState(false);
  const [load, setLoad] = useState({attempt: 0, preserveEdit: false});
  const endpoint = `/media/versions/${versionID}/description`;
  const inputID = `media-description-input-${versionID}`;

  useEffect(() => {
    const request = new AbortController();
    setBusy(true);
    setMessage("");
    setProblem("");
    async function read() {
      try {
        const current = await api<MediaDescription>(endpoint, "GET", undefined, undefined, request.signal);
        if (request.signal.aborted) return;
        setSaved(current);
        if (!load.preserveEdit) setText(current.description);
        setRetainedEdit(load.preserveEdit);
        setConflict(false);
      } catch (error) {
        if (!request.signal.aborted) setProblem(errorText(error));
      } finally {
        if (!request.signal.aborted) setBusy(false);
      }
    }
    void read();
    return () => request.abort();
  }, [endpoint, load]);

  const description = text.trim();
  const dirty = !!saved && description !== saved.description;
  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);
  const overLimit = bytes.encode(description).length > mediaDescriptionLimit;

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!saved || busy || conflict || overLimit || description === saved.description) return;
    setBusy(true);
    setProblem("");
    setMessage("");
    try {
      const result = await api<MediaDescription>(endpoint, "PUT", {description}, saved.revision);
      setSaved(result);
      setText(result.description);
      setRetainedEdit(false);
      setMessage(result.description ? t("Media description saved.") : t("Media description cleared."));
    } catch (error) {
      if (error instanceof APIError && (error.status === 409 || error.status === 412)) {
        setConflict(true);
        setProblem(t("The saved description changed. Load the latest description and compare it with your edit before saving."));
      } else {
        setProblem(errorText(error));
      }
    } finally {
      setBusy(false);
    }
  }

  return <form className="ps-media-description" lang={locale} onSubmit={event => void save(event)}>
    <p className="ps-muted">{t("Describe what you see in this version. The description can be sent to the local AI model when an editor searches by description words. Leave it empty to clear it.")}</p>
    {busy && !saved && <p role="status">{t("Loading media description…")}</p>}
    {saved && <>
      <label htmlFor={inputID}>{t("Version description")}</label>
      <textarea id={inputID} value={text} maxLength={mediaDescriptionLimit} disabled={busy}
        onChange={event => {setText(event.target.value); setMessage("");}} />
      {retainedEdit && saved.description !== text && <p>{t("Saved description: {description}", {description: saved.description || t("(empty)")})}</p>}
      {overLimit && <p role="alert">{t("Use at most {limit} UTF-8 bytes in the version description.", {limit: mediaDescriptionLimit})}</p>}
      <button type="submit" disabled={busy || conflict || overLimit || description === saved.description} className="rc-button">{t("Save media description")}</button>
    </>}
    {problem && <p role="alert">{conflict ? problem : <span lang="en">{problem}</span>}</p>}
    {!busy && (!saved || conflict) && <button type="button"
      onClick={() => setLoad(previous => ({attempt: previous.attempt+1, preserveEdit: conflict}))}>
      {conflict ? t("Load latest description") : t("Retry loading description")}
    </button>}
    {message && <p role="status">{message}</p>}
  </form>;
}
